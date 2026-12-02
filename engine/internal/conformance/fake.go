// Package conformance runs the conformance scenarios against an SDK's runner: each scenario
// gets a fresh engine wired to fake providers, so results are repeatable and offline.
package conformance

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// fakeSpeech is the audio every voice… model returns.
var fakeSpeech = []byte("RIFF\x24\x00\x00\x00WAVEfmt fake")

// upstreamCall is one request a fake provider received.
type upstreamCall struct {
	Provider     string         `json:"provider"`
	Model        string         `json:"model"`
	Body         map[string]any `json:"body"`
	Disconnected bool           `json:"disconnected"`
}

// fakeProviders serves the fake and backup providers, whose models behave by name.
type fakeProviders struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []*upstreamCall
}

// newFakeProviders starts the fake providers on a local port.
func newFakeProviders() *fakeProviders {
	f := &fakeProviders{}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// baseURL returns a provider's OpenAI-compatible base URL.
func (f *fakeProviders) baseURL(provider string) string {
	return f.server.URL + "/" + provider + "/v1"
}

// close stops the server and every open stream.
func (f *fakeProviders) close() {
	f.server.CloseClientConnections()
	f.server.Close()
}

// recorded returns the requests received so far.
func (f *fakeProviders) recorded() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]any, len(f.calls))
	for i, c := range f.calls {
		raw, _ := json.Marshal(c)
		var v any
		json.Unmarshal(raw, &v)
		out[i] = v
	}
	return out
}

// record stores a request and returns it, so a stream can mark a disconnect later.
func (f *fakeProviders) record(provider, model string, body map[string]any) *upstreamCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := &upstreamCall{Provider: provider, Model: model, Body: body}
	f.calls = append(f.calls, call)
	return call
}

// serve routes /<provider>/v1/<endpoint>.
func (f *fakeProviders) serve(w http.ResponseWriter, r *http.Request) {
	provider, endpoint, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/v1/")
	switch endpoint {
	case "chat/completions":
		f.chat(w, r, provider)
	case "audio/transcriptions":
		f.transcribe(w, r, provider)
	case "audio/speech":
		f.speak(w, r, provider)
	default:
		http.NotFound(w, r)
	}
}

// chat answers one chat completion according to the model's name.
func (f *fakeProviders) chat(w http.ResponseWriter, r *http.Request, provider string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	model, _ := body["model"].(string)
	call := f.record(provider, model, body)
	stream, _ := body["stream"].(bool)
	switch {
	case strings.HasPrefix(model, "down"):
		http.Error(w, `{"error":"down"}`, http.StatusServiceUnavailable)
	case strings.HasPrefix(model, "ratelimit"):
		w.Header().Set("Retry-After", "30")
		http.Error(w, `{"error":"slow down"}`, http.StatusTooManyRequests)
	case strings.HasPrefix(model, "endless") && stream:
		f.endless(w, r, call)
	case strings.HasPrefix(model, "midway") && stream:
		sse(w, chunk("first ", nil), chunk("second ", nil))
	case strings.HasPrefix(model, "echo") && stream:
		var chunks []string
		for _, word := range strings.Fields(lastUserText(body)) {
			chunks = append(chunks, chunk(word+" ", nil))
		}
		stop := "stop"
		chunks = append(chunks, chunk("", &stop), `{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":4}}`, "[DONE]")
		sse(w, chunks...)
	case strings.HasPrefix(model, "echo"):
		reply := map[string]any{
			"id":      "fake-1",
			"model":   model,
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": lastUserText(body)}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 7, "completion_tokens": 4},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(reply)
	default:
		http.Error(w, `{"error":"no such model"}`, http.StatusNotFound)
	}
}

// endless streams ticks until the caller disconnects, then records the disconnect.
func (f *fakeProviders) endless(w http.ResponseWriter, r *http.Request, call *upstreamCall) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case <-r.Context().Done():
			f.mu.Lock()
			call.Disconnected = true
			f.mu.Unlock()
			return
		case <-deadline:
			return
		case <-ticker.C:
			fmt.Fprintf(w, "data: %s\n\n", chunk("tick ", nil))
			flusher.Flush()
		}
	}
}

// transcribe returns the same text for any audio.
func (f *fakeProviders) transcribe(w http.ResponseWriter, r *http.Request, provider string) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	model := r.FormValue("model")
	body := map[string]any{"model": model, "language": r.FormValue("language")}
	if file, header, err := r.FormFile("file"); err == nil {
		data, _ := io.ReadAll(file)
		body["media_type"] = header.Header.Get("Content-Type")
		body["audio_base64"] = base64.StdEncoding.EncodeToString(data)
	}
	f.record(provider, model, body)
	if !strings.HasPrefix(model, "whisper") {
		http.Error(w, `{"error":"no such model"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"text":" hello from the fake ","language":"en","duration":1.5}`)
}

// speak returns the same small WAV file for any text.
func (f *fakeProviders) speak(w http.ResponseWriter, r *http.Request, provider string) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	model, _ := body["model"].(string)
	f.record(provider, model, body)
	if !strings.HasPrefix(model, "voice") {
		http.Error(w, `{"error":"no such model"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Write(fakeSpeech)
}

// lastUserText returns the text of the last user message in an OpenAI-format body.
func lastUserText(body map[string]any) string {
	messages, _ := body["messages"].([]any)
	for i := len(messages) - 1; i >= 0; i-- {
		m, _ := messages[i].(map[string]any)
		if m["role"] == "user" {
			if text, ok := m["content"].(string); ok {
				return text
			}
		}
	}
	return ""
}

// chunk builds one streamed chat chunk.
func chunk(text string, finish *string) string {
	choice := map[string]any{"delta": map[string]any{"content": text}}
	if finish != nil {
		choice["finish_reason"] = *finish
	}
	raw, _ := json.Marshal(map[string]any{"choices": []any{choice}})
	return string(raw)
}

// sse writes server-sent events, flushing each.
func sse(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	for _, e := range events {
		fmt.Fprintf(w, "data: %s\n\n", e)
		flusher.Flush()
	}
}
