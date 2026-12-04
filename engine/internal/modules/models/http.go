package models

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponseBytes = 8 << 20
	maxReasonBytes   = 4 << 10
	maxReasonRunes   = 300
	maxStreamLine    = 1 << 20
	maxRetryAfter    = 300 * time.Second
)

// postJSON sends a JSON POST and returns the body of a 200 response.
func postJSON(ctx context.Context, client *http.Client, provider, endpoint string,
	headers http.Header, payload any) ([]byte, error) {
	resp, err := send(ctx, client, provider, endpoint, headers, payload)
	if err != nil {
		return nil, err
	}
	return readBody(ctx, provider, resp, maxResponseBytes)
}

// readBody reads and closes a response body of at most limit bytes.
func readBody(ctx context.Context, provider string, resp *http.Response, limit int) ([]byte, error) {
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, transportError(ctx, provider, err)
	}
	if len(body) > limit {
		return nil, providerError(CodeBadResponse, provider, "provider response is too large", 0, nil)
	}
	return body, nil
}

// streamSSE sends a streaming JSON POST and yields the data of each server-sent event line.
func streamSSE(ctx context.Context, client *http.Client, provider, endpoint string,
	headers http.Header, payload any) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		resp, err := send(ctx, client, provider, endpoint, headers, payload)
		if err != nil {
			yield("", err)
			return
		}
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64<<10), maxStreamLine)
		for scanner.Scan() {
			line := scanner.Bytes()
			data, ok := bytes.CutPrefix(line, []byte("data:"))
			if !ok {
				continue
			}
			if !yield(string(bytes.TrimSpace(data)), nil) {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			if errors.Is(err, bufio.ErrTooLong) {
				yield("", providerError(CodeBadResponse, provider, "provider stream line is too long", 0, err))
				return
			}
			yield("", transportError(ctx, provider, err))
		}
	}
}

// send encodes payload as JSON and performs the request.
func send(ctx context.Context, client *http.Client, provider, endpoint string,
	headers http.Header, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, invalidRequest("request cannot be encoded: %v", err)
	}
	return sendRaw(ctx, client, provider, http.MethodPost, endpoint, headers, "application/json", body)
}

// sendRaw performs a request with a ready body, if any, and maps failures to provider errors.
func sendRaw(ctx context.Context, client *http.Client, provider, method, endpoint string,
	headers http.Header, contentType string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, invalidRequest("provider URL is invalid")
	}
	req.Header = headers.Clone()
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, transportError(ctx, provider, err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxReasonBytes))
		resp.Body.Close()
		e := statusError(provider, resp.StatusCode, parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()))
		e.Detail = providerReason(snippet)
		return nil, e
	}
	return resp, nil
}

// transportError maps a failed connection or read.
func transportError(ctx context.Context, provider string, err error) error {
	if ctx.Err() == context.Canceled {
		return ctx.Err()
	}
	var urlErr *url.Error
	if ctx.Err() == context.DeadlineExceeded || (errors.As(err, &urlErr) && urlErr.Timeout()) {
		return providerError(CodeTimeout, provider, "provider timed out", 0, err)
	}
	return providerError(CodeUnavailable, provider, "provider is unreachable", 0, err)
}

// statusError maps a non-200 upstream status to a provider error.
func statusError(provider string, status int, retryAfter time.Duration) *Error {
	switch {
	case status == http.StatusTooManyRequests:
		return providerError(CodeRateLimited, provider, "provider rate limit reached", retryAfter, nil)
	case status == http.StatusUnauthorized || status == http.StatusPaymentRequired || status == http.StatusForbidden:
		return providerError(CodeAuthFailed, provider, "provider rejected the credential", 0, nil)
	case status == http.StatusNotFound:
		e := providerError(CodeUpstreamNotFound, provider, notOfferedMessage, 0, nil)
		e.NotOffered = true
		return e
	case status == http.StatusRequestEntityTooLarge:
		e := providerError(CodeRejected, provider, "the request is too large for this provider", 0, nil)
		e.Retryable = true
		return e
	case status == http.StatusRequestTimeout:
		return providerError(CodeTimeout, provider, "provider timed out", 0, nil)
	case status >= http.StatusInternalServerError:
		return providerError(CodeUnavailable, provider, "provider is unavailable", retryAfter, nil)
	default:
		return providerError(CodeRejected, provider, "provider rejected the request", 0, nil)
	}
}

// providerReason turns the start of a provider's error reply into one short line for the engine log.
//
// It prefers the error message inside a JSON reply and falls back to the raw text.
// The result is never sent to callers.
func providerReason(body []byte) string {
	var reply struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	text := string(body)
	if json.Unmarshal(body, &reply) == nil {
		var inner struct {
			Message string `json:"message"`
		}
		var plain string
		switch {
		case json.Unmarshal(reply.Error, &inner) == nil && inner.Message != "":
			text = inner.Message
		case json.Unmarshal(reply.Error, &plain) == nil && plain != "":
			text = plain
		case reply.Message != "":
			text = reply.Message
		}
	}
	text = strings.Join(strings.Fields(strings.ToValidUTF8(text, "")), " ")
	if runes := []rune(text); len(runes) > maxReasonRunes {
		text = string(runes[:maxReasonRunes]) + "…"
	}
	return text
}

// parseRetryAfter reads a Retry-After header given in seconds or as an HTTP date.
func parseRetryAfter(value string, now time.Time) time.Duration {
	if value == "" {
		return 0
	}
	var wait time.Duration
	if seconds, err := strconv.ParseFloat(value, 64); err == nil {
		if math.IsNaN(seconds) || seconds <= 0 {
			return 0
		}
		if seconds >= maxRetryAfter.Seconds() {
			return maxRetryAfter
		}
		wait = time.Duration(seconds * float64(time.Second))
	} else if when, err := http.ParseTime(value); err == nil {
		wait = when.Sub(now)
	}
	if wait <= 0 {
		return 0
	}
	return min(wait, maxRetryAfter)
}
