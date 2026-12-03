package models

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
)

// Audio limits and aliases.
const (
	MaxAudioBytes       = 25 << 20
	MaxSpeechChars      = 4000
	MaxVoicePreferences = 8
	maxSpeechBytes      = 32 << 20
	TranscribeAlias     = AliasProvider + "/transcribe"
	SpeechAlias         = AliasProvider + "/speech"
)

// SpeechFormats are the output formats a speech model may offer.
var SpeechFormats = []string{"wav", "mp3", "flac", "ogg"}

var (
	voicePattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	languagePattern = regexp.MustCompile(`^[a-z]{2}$`)
)

// audioFormat is one accepted upload type: its file extension and byte signature.
type audioFormat struct {
	extension string
	matches   func([]byte) bool
}

var audioFormats = map[string]audioFormat{
	"audio/wav":   {"wav", isWAV},
	"audio/x-wav": {"wav", isWAV},
	"audio/mpeg":  {"mp3", isMP3},
	"audio/ogg":   {"ogg", func(b []byte) bool { return bytes.HasPrefix(b, []byte("OggS")) }},
	"audio/webm":  {"webm", func(b []byte) bool { return bytes.HasPrefix(b, []byte{0x1A, 0x45, 0xDF, 0xA3}) }},
	"audio/flac":  {"flac", func(b []byte) bool { return bytes.HasPrefix(b, []byte("fLaC")) }},
	"audio/mp4":   {"m4a", isM4A},
	"audio/x-m4a": {"m4a", isM4A},
}

// isWAV matches a RIFF WAVE header.
func isWAV(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

// isMP3 matches an ID3 tag or an MPEG frame sync.
func isMP3(b []byte) bool {
	return bytes.HasPrefix(b, []byte("ID3")) || (len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0)
}

// isM4A matches an ISO media file's ftyp box.
func isM4A(b []byte) bool {
	return len(b) >= 8 && string(b[4:8]) == "ftyp"
}

// AudioMediaTypes lists the accepted upload types, sorted.
func AudioMediaTypes() []string {
	types := make([]string, 0, len(audioFormats))
	for t := range audioFormats {
		types = append(types, t)
	}
	slices.Sort(types)
	return types
}

// Audio is an uploaded recording whose type and size have been validated.
type Audio struct {
	MediaType string
	Extension string
	Data      []byte
}

// NewAudio validates audio bytes against their declared media type.
func NewAudio(mediaType string, data []byte) (*Audio, error) {
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	format, known := audioFormats[mediaType]
	switch {
	case !known:
		return nil, invalidRequest("audio type %q is not supported; use one of %s",
			mediaType, strings.Join(AudioMediaTypes(), ", "))
	case len(data) == 0:
		return nil, invalidRequest("audio is empty")
	case len(data) > MaxAudioBytes:
		return nil, invalidRequest("audio must be at most %d MiB", MaxAudioBytes>>20)
	case !format.matches(data):
		return nil, invalidRequest("audio data is not %s", mediaType)
	}
	return &Audio{MediaType: mediaType, Extension: format.extension, Data: data}, nil
}

// TranscriptionRequest is one provider transcription, with the provider-native model name.
type TranscriptionRequest struct {
	Model    string
	Audio    *Audio
	Language string
}

// Transcription is a provider's text for a recording; DurationSeconds is nil when not reported.
type Transcription struct {
	Text            string
	Language        string
	DurationSeconds *float64
}

// SpeechRequest is one provider speech call, with the provider-native model name.
type SpeechRequest struct {
	Model  string
	Text   string
	Voice  string
	Format string
}

// Speech is spoken audio returned by a provider.
type Speech struct {
	Audio     []byte
	MediaType string
}

// Transcriber is a provider that turns speech into text.
type Transcriber interface {
	Provider
	Transcribe(ctx context.Context, req TranscriptionRequest) (Transcription, error)
}

// Synthesizer is a provider that turns text into speech.
type Synthesizer interface {
	Provider
	Synthesize(ctx context.Context, req SpeechRequest) (Speech, error)
}
