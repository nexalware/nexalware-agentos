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
// each model's default voice, and an empty Format wav. Voices and Choices list preferences in order.
type SpeakInput struct {
	Model   string
	Text    string
	Voice   string
	Voices  []string
	Choices []VoiceChoice
	Format  string
	Labels  Labels
}

// VoiceChoice is one wanted voice; an empty Model means any speech model that has it.
type VoiceChoice struct {
	Model string
	Voice string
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
	wanted := in.Choices
	for _, v := range in.Voices {
		wanted = append(wanted, VoiceChoice{Voice: v})
	}
	if in.Voice != "" {
		wanted = append(wanted, VoiceChoice{Voice: in.Voice})
	}
	given := 0
	for _, set := range []bool{in.Voice != "", len(in.Voices) > 0, len(in.Choices) > 0} {
		if set {
			given++
		}
	}
	switch {
	case strings.TrimSpace(in.Text) == "":
		return SpeakResult{}, invalidRequest("text is required")
	case utf8.RuneCountInString(in.Text) > MaxSpeechChars:
		return SpeakResult{}, invalidRequest("text must be at most %d characters", MaxSpeechChars)
	case given > 1:
		return SpeakResult{}, invalidRequest("send one of voice, voices or choices")
	case len(wanted) > MaxVoicePreferences:
		return SpeakResult{}, invalidRequest("list at most %d voices", MaxVoicePreferences)
	case !slices.Contains(SpeechFormats, in.Format):
		return SpeakResult{}, invalidRequest("format must be one of %s", strings.Join(SpeechFormats, ", "))
	}
	for _, c := range wanted {
		if !voicePattern.MatchString(c.Voice) {
			return SpeakResult{}, invalidRequest("voice must be 1-64 letters, digits, - or _")
		}
	}
	cfg := s.current.Load()
	wanted = cfg.router.expandNamed(wanted)
	thread := in.Labels.Thread
	kept, keeping := VoiceChoice{}, false
	if thread != "" && orDefault(in.Model, SpeechAlias) == SpeechAlias {
		if c, ok := s.sticky.get(thread); ok && (len(wanted) == 0 || wants(wanted, c)) {
			kept, keeping = c, true
			wanted = append([]VoiceChoice{c}, wanted...)
		}
	}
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
		if err == nil && onlyClicks(speech.Audio) {
			err = brokenSpeech(route)
		}
		s.recordCall(id, "speech", position, route, in.Labels, started, outcomeOf(ctx, err),
			"voice", voices[route.Model], "input_characters", characters)
		return speech, err
	})
	if err != nil {
		return SpeakResult{}, err
	}
	route := routes[index]
	chosen := VoiceChoice{Model: route.Model, Voice: voices[route.Model]}
	switched := index > 0 || (keeping && chosen == kept)
	if thread != "" && switched {
		s.sticky.set(thread, chosen)
	}
	if index > 0 {
		s.log.Info("voice switched", "id", id, "thread", thread, "model", chosen.Model, "voice", chosen.Voice)
	}
	return SpeakResult{
		ID:       id,
		Model:    route.Model,
		Provider: route.Provider.Name(),
		Voice:    voices[route.Model],
		Speech:   out,
		Fallback: switched,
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

// speechRoutes lists the models to try, in the caller's order of preference, and the voice each one uses.
func (r *Router) speechRoutes(model string, wanted []VoiceChoice, format string) ([]Route, map[string]string, error) {
	var names []string
	voices := map[string]string{}
	add := func(name, voice string) {
		if _, chosen := voices[name]; !chosen {
			names = append(names, name)
			voices[name] = voice
		}
	}
	if model != SpeechAlias {
		if providerOf(model) == AliasProvider {
			return nil, nil, modelNotFound("unknown alias %q; use %s", model, SpeechAlias)
		}
		voice, err := r.voiceFor(model, wanted, format)
		if err != nil {
			return nil, nil, err
		}
		add(model, voice)
	}
	if len(wanted) == 0 {
		for _, m := range r.catalog.Speech {
			if slices.Contains(m.Formats, format) && r.CanSpeak(m.Model) {
				add(m.Model, m.Voices[0])
			}
		}
	}
	for _, c := range wanted {
		if c.Model != "" {
			entry, known := r.catalog.speechModel(c.Model)
			switch {
			case known && !slices.Contains(entry.Voices, c.Voice):
				return nil, nil, invalidRequest("model %q has no voice %q", c.Model, c.Voice)
			case known && !slices.Contains(entry.Formats, format):
				return nil, nil, invalidRequest("model %q cannot return %s", c.Model, format)
			case r.CanSpeak(c.Model):
				add(c.Model, c.Voice)
			}
			continue
		}
		for _, m := range r.catalog.Speech {
			if slices.Contains(m.Voices, c.Voice) && slices.Contains(m.Formats, format) && r.CanSpeak(m.Model) {
				add(m.Model, c.Voice)
			}
		}
	}
	routes, err := r.audioRoutes(names, r.CanSpeak, "synthesize speech")
	return routes, voices, err
}

// voiceFor picks the voice for a model the caller named: the first wanted voice it offers.
func (r *Router) voiceFor(model string, wanted []VoiceChoice, format string) (string, error) {
	entry, known := r.catalog.speechModel(model)
	if known && !slices.Contains(entry.Formats, format) {
		return "", invalidRequest("model %q cannot return %s", model, format)
	}
	if len(wanted) == 0 {
		if !known {
			return "", invalidRequest("model %q is not in the catalog; name a voice", model)
		}
		return entry.Voices[0], nil
	}
	for _, c := range wanted {
		if (c.Model == "" || c.Model == model) && (!known || slices.Contains(entry.Voices, c.Voice)) {
			return c.Voice, nil
		}
	}
	return "", invalidRequest("model %q has none of the wanted voices", model)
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

// expandNamed replaces each voice the owner named in nexalware.toml with its voices.
func (r *Router) expandNamed(wanted []VoiceChoice) []VoiceChoice {
	out := make([]VoiceChoice, 0, len(wanted))
	for _, c := range wanted {
		if named, ok := r.voices[c.Voice]; ok && c.Model == "" {
			out = append(out, named...)
			continue
		}
		out = append(out, c)
	}
	return out
}

// wants reports whether a voice is among the wanted ones.
func wants(wanted []VoiceChoice, c VoiceChoice) bool {
	return slices.ContainsFunc(wanted, func(w VoiceChoice) bool {
		return w.Voice == c.Voice && (w.Model == "" || w.Model == c.Model)
	})
}
