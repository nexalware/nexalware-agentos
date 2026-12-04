// Package driverkit builds Nexalware AgentOS drivers in Go: model drivers, which add models, and
// tool drivers, which give agents tools.
package driverkit

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ProtocolVersion is the driver protocol this package speaks.
const ProtocolVersion = "v1"

// Info identifies a driver in the engine's logs and status.
//
// Fields:
//
//	Name: The driver's own name, e.g. "acme-llm".
//	Version: The driver's own version, e.g. "1.0.0".
type Info struct {
	Name    string
	Version string
}

// Tier is a model quality level; it decides which "nexalware/<tier>" requests may use a model.
type Tier int

// Tiers. TierNone keeps a model out of tier aliases, so it is used only when named.
const (
	TierNone Tier = iota
	TierFrontier
	TierStandard
	TierSmall
)

// ChatModel is one chat model the driver serves.
//
// Fields:
//
//	Name: The driver's own name for it; the engine calls it "<driver>/<name>".
//	ContextWindow: Tokens of input and output the model can hold.
//	MinImageSide: The smallest image width or height in pixels; 0 means any.
//	MaxOutputTokens: The most tokens one reply may have; 0 means no limit beyond the context.
//	StopSequencesUnreliable: True when stop sequences do not behave as callers expect.
type ChatModel struct {
	Name                    string
	Tier                    Tier
	ContextWindow           int64
	AcceptsImages           bool
	MinImageSide            int
	MaxOutputTokens         int64
	StopSequencesUnreliable bool
}

// AudioModel is one transcription or speech model.
//
// Fields:
//
//	Voices: Speech models only; the first is the default.
//	Formats: Speech models only: any of "wav", "mp3", "flac" and "ogg".
type AudioModel struct {
	Name    string
	Voices  []string
	Formats []string
}

// Models lists what a driver serves.
type Models struct {
	Chat          []ChatModel
	Transcription []AudioModel
	Speech        []AudioModel
}

// Role is the author of a message.
type Role string

// Message roles.
const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Image is an inline image the engine has already validated.
type Image struct {
	MediaType string
	Data      []byte
	Width     int
	Height    int
}

// Part is one piece of a message: text, or an image.
type Part struct {
	Text  string
	Image *Image
}

// Message is one message of a conversation.
type Message struct {
	Role  Role
	Parts []Part
}

// Text joins the message's text parts with blank lines.
func (m Message) Text() string {
	text := ""
	for _, p := range m.Parts {
		if p.Image != nil {
			continue
		}
		if text != "" {
			text += "\n\n"
		}
		text += p.Text
	}
	return text
}

// Request is one completion.
//
// Fields:
//
//	Model: The driver's own model name, without the "<driver>/" prefix.
//	MaxTokens: Nil lets the driver choose.
//	Temperature: Nil lets the driver choose.
type Request struct {
	Model       string
	Messages    []Message
	MaxTokens   *int
	Temperature *float64
	Stop        []string
}

// FinishReason says why generation stopped.
type FinishReason string

// Finish reasons.
const (
	FinishStop          FinishReason = "stop"
	FinishLength        FinishReason = "length"
	FinishContentFilter FinishReason = "content_filter"
	FinishOther         FinishReason = "other"
)

// Usage counts tokens; cache reads and writes are part of InputTokens.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

// Reply is a whole completion.
//
// Fields:
//
//	FinishReason: Empty is reported as "stop".
//	ResponseID: The upstream's id for the reply, if any; for logs.
//	Model: The upstream's exact model name, if it differs; for logs.
type Reply struct {
	Text         string
	FinishReason FinishReason
	Usage        Usage
	ResponseID   string
	Model        string
}

// TranscribeRequest is one recording to turn into text.
//
// Fields:
//
//	Language: An ISO 639-1 code such as "en"; empty lets the model detect it.
type TranscribeRequest struct {
	Model     string
	MediaType string
	Audio     []byte
	Language  string
}

// Transcription is a recording's text.
//
// Fields:
//
//	DurationSeconds: Nil when the model does not report it.
type Transcription struct {
	Text            string
	Language        string
	DurationSeconds *float64
}

// SpeechRequest is text to speak.
type SpeechRequest struct {
	Model  string
	Text   string
	Voice  string
	Format string
}

// Speech is spoken audio.
type Speech struct {
	Audio     []byte
	MediaType string
}

// ModelDriver is what every model driver implements.
type ModelDriver interface {
	Models(ctx context.Context) (Models, error)
	Complete(ctx context.Context, req Request) (Reply, error)
}

// Streamer is a model driver that streams replies piece by piece.
type Streamer interface {
	Stream(ctx context.Context, req Request, send func(text string) error) (Reply, error)
}

// Transcriber is a model driver that turns speech into text.
type Transcriber interface {
	Transcribe(ctx context.Context, req TranscribeRequest) (Transcription, error)
}

// Synthesizer is a model driver that turns text into speech.
type Synthesizer interface {
	Synthesize(ctx context.Context, req SpeechRequest) (Speech, error)
}

// HealthChecker is a driver that can say it is not ready, e.g. while it loads a model.
type HealthChecker interface {
	Ready(ctx context.Context) error
}

// ErrorKind tells the engine how to treat a failure.
type ErrorKind int

// Error kinds.
const (
	KindUnavailable ErrorKind = iota
	KindRejected
	KindAuthFailed
	KindNotFound
	KindRateLimited
	KindTimeout
)

// Error is a failure whose message callers may see; other errors are hidden.
type Error struct {
	Kind       ErrorKind
	Message    string
	RetryAfter time.Duration
}

// Error returns the message.
func (e *Error) Error() string {
	return e.Message
}

// Rejected reports a request the model refuses as sent; the engine does not retry it.
func Rejected(format string, args ...any) error {
	return &Error{Kind: KindRejected, Message: fmt.Sprintf(format, args...)}
}

// AuthFailed reports a missing or wrong key.
func AuthFailed(format string, args ...any) error {
	return &Error{Kind: KindAuthFailed, Message: fmt.Sprintf(format, args...)}
}

// NotFound reports a model the upstream does not have.
func NotFound(format string, args ...any) error {
	return &Error{Kind: KindNotFound, Message: fmt.Sprintf(format, args...)}
}

// RateLimited reports a rate limit; the engine pauses the model for retryAfter, if set.
func RateLimited(retryAfter time.Duration, format string, args ...any) error {
	return &Error{Kind: KindRateLimited, Message: fmt.Sprintf(format, args...), RetryAfter: retryAfter}
}

// Unavailable reports an outage; the engine falls back and may open the circuit breaker.
func Unavailable(format string, args ...any) error {
	return &Error{Kind: KindUnavailable, Message: fmt.Sprintf(format, args...)}
}

// asError returns err as an *Error when it is one.
func asError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
