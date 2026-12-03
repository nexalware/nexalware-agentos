package models

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// TranscribeInput is one speech-to-text request; an empty Model means TranscribeAlias.
type TranscribeInput struct {
	Model    string
	Audio    *Audio
	Language string
	Labels   Labels
}

// TranscribeResult is a completed transcription.
type TranscribeResult struct {
	ID            string
	Model         string
	Provider      string
	Transcription Transcription
	Fallback      bool
}

// SpeakInput is one text-to-speech request; an empty Model means SpeechAlias, no voice
// each model's default voice, and an empty Format wav. Voices lists preferences in order.
type SpeakInput struct {
	Model  string
	Text   string
	Voice  string
	Voices []string
	Format string
	Labels Labels
}

// SpeakResult is completed speech.
type SpeakResult struct {
	ID       string
	Model    string
	Provider string
	Voice    string
	Speech   Speech
	Fallback bool
}

// Transcribe turns a recording into text, falling back across speech-to-text models.
func (s *Service) Transcribe(ctx context.Context, in TranscribeInput) (TranscribeResult, error) {
	if in.Audio == nil {
		return TranscribeResult{}, invalidRequest("audio is required")
	}
	if in.Language != "" && !languagePattern.MatchString(in.Language) {
		return TranscribeResult{}, invalidRequest("language must be a two-letter ISO 639-1 code, e.g. en")
	}
	cfg := s.current.Load()
	routes, err := cfg.router.transcriptionRoutes(orDefault(in.Model, TranscribeAlias))
	if err != nil {
		return TranscribeResult{}, err
	}
	id := newID("stt")
	index, out, err := run(ctx, cfg.runner, routes, func(actx context.Context, route Route, position int) (Transcription, error) {
		started := time.Now()
		t, err := route.Provider.(Transcriber).Transcribe(actx, TranscriptionRequest{
			Model: route.Native, Audio: in.Audio, Language: in.Language,
		})
		var extra []any
		if err == nil && t.DurationSeconds != nil {
			extra = append(extra, "audio_seconds", *t.DurationSeconds)
		}
		s.recordCall(id, "transcription", position, route, in.Labels, started, outcomeOf(ctx, err), extra...)
		return t, err
	})
	if err != nil {
		return TranscribeResult{}, err
	}
	route := routes[index]
	return TranscribeResult{
		ID:            id,
		Model:         route.Model,
		Provider:      route.Provider.Name(),
		Transcription: out,
		Fallback:      index > 0,
	}, nil
}

// Speak turns text into audio; a fallback model is used only if it has a wanted voice and the format.
func (s *Service) Speak(ctx context.Context, in SpeakInput) (SpeakResult, error) {
	in.Format = orDefault(in.Format, "wav")
	wanted := in.Voices
	if len(wanted) == 0 && in.Voice != "" {
		wanted = []string{in.Voice}
	}
	switch {
	case strings.TrimSpace(in.Text) == "":
		return SpeakResult{}, invalidRequest("text is required")
	case utf8.RuneCountInString(in.Text) > MaxSpeechChars:
		return SpeakResult{}, invalidRequest("text must be at most %d characters", MaxSpeechChars)
	case in.Voice != "" && len(in.Voices) > 0:
		return SpeakResult{}, invalidRequest("send voice or voices, not both")
	case len(wanted) > MaxVoicePreferences:
		return SpeakResult{}, invalidRequest("voices must list at most %d voices", MaxVoicePreferences)
	case !slices.Contains(SpeechFormats, in.Format):
		return SpeakResult{}, invalidRequest("format must be one of %s", strings.Join(SpeechFormats, ", "))
	}
	for _, v := range wanted {
		if !voicePattern.MatchString(v) {
			return SpeakResult{}, invalidRequest("voice must be 1-64 letters, digits, - or _")
		}
	}
	cfg := s.current.Load()
	routes, voices, err := cfg.router.speechRoutes(orDefault(in.Model, SpeechAlias), wanted, in.Format)
	if err != nil {
		return SpeakResult{}, err
	}
	id := newID("tts")
	characters := utf8.RuneCountInString(in.Text)
	index, out, err := run(ctx, cfg.runner, routes, func(actx context.Context, route Route, position int) (Speech, error) {
		started := time.Now()
		speech, err := route.Provider.(Synthesizer).Synthesize(actx, SpeechRequest{
			Model: route.Native, Text: in.Text, Voice: voices[route.Model], Format: in.Format,
		})
		s.recordCall(id, "speech", position, route, in.Labels, started, outcomeOf(ctx, err),
			"voice", voices[route.Model], "input_characters", characters)
		return speech, err
	})
	if err != nil {
		return SpeakResult{}, err
	}
	route := routes[index]
	return SpeakResult{
		ID:       id,
		Model:    route.Model,
		Provider: route.Provider.Name(),
		Voice:    voices[route.Model],
		Speech:   out,
		Fallback: index > 0,
	}, nil
}

// CanTranscribe reports whether a model's provider is configured and can transcribe.
func (r *Router) CanTranscribe(model string) bool {
	_, ok := r.providers[providerOf(model)].(Transcriber)
	return ok
}

// CanSpeak reports whether a model's provider is configured and can synthesize speech.
func (r *Router) CanSpeak(model string) bool {
	_, ok := r.providers[providerOf(model)].(Synthesizer)
	return ok
}

// transcriptionRoutes lists the named model, then the usable catalog models.
func (r *Router) transcriptionRoutes(model string) ([]Route, error) {
	var names []string
	if model != TranscribeAlias {
		if providerOf(model) == AliasProvider {
			return nil, modelNotFound("unknown alias %q; use %s", model, TranscribeAlias)
		}
		names = append(names, model)
	}
	for _, m := range r.catalog.Transcription {
		if r.CanTranscribe(m.Model) {
			names = append(names, m.Model)
		}
	}
	return r.audioRoutes(names, r.CanTranscribe, "transcribe audio")
}

// speechRoutes lists the models to try and the voice each one uses.
func (r *Router) speechRoutes(model string, wanted []string, format string) ([]Route, map[string]string, error) {
	var names []string
	voices := map[string]string{}
	if model != SpeechAlias {
		if providerOf(model) == AliasProvider {
			return nil, nil, modelNotFound("unknown alias %q; use %s", model, SpeechAlias)
		}
		entry, known := r.catalog.speechModel(model)
		switch {
		case !known && len(wanted) == 0:
			return nil, nil, invalidRequest("model %q is not in the catalog; name a voice", model)
		case !known:
			voices[model] = wanted[0]
		case !slices.Contains(entry.Formats, format):
			return nil, nil, invalidRequest("model %q cannot return %s", model, format)
		default:
			voice, ok := pickVoice(entry, wanted)
			if !ok {
				return nil, nil, invalidRequest("model %q has none of the voices %s", model, strings.Join(wanted, ", "))
			}
			voices[model] = voice
		}
		names = append(names, model)
	}
	for _, m := range r.catalog.Speech {
		if _, chosen := voices[m.Model]; chosen || !slices.Contains(m.Formats, format) || !r.CanSpeak(m.Model) {
			continue
		}
		voice, ok := pickVoice(m, wanted)
		if !ok {
			continue
		}
		names = append(names, m.Model)
		voices[m.Model] = voice
	}
	routes, err := r.audioRoutes(names, r.CanSpeak, "synthesize speech")
	return routes, voices, err
}

// pickVoice returns the first wanted voice a model offers, or its default when none is wanted.
func pickVoice(m AudioModel, wanted []string) (string, bool) {
	if len(wanted) == 0 {
		return m.Voices[0], true
	}
	for _, v := range wanted {
		if slices.Contains(m.Voices, v) {
			return v, true
		}
	}
	return "", false
}

// audioRoutes resolves model names to providers able to do the job, once each.
func (r *Router) audioRoutes(names []string, able func(string) bool, job string) ([]Route, error) {
	routes := make([]Route, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		route, err := r.route(candidate{model: name})
		if err != nil {
			return nil, err
		}
		if !able(name) {
			return nil, invalidRequest("provider %q cannot %s", route.Provider.Name(), job)
		}
		routes = append(routes, route)
	}
	if len(routes) == 0 {
		return nil, modelNotFound("no configured model can %s; set a key for a provider that offers it, e.g. GROQ_API_KEY", job)
	}
	return routes, nil
}

// providerOf returns a model name's provider prefix.
func providerOf(model string) string {
	prefix, _, _ := strings.Cut(model, "/")
	return prefix
}

// orDefault returns value, or fallback when value is empty.
func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
