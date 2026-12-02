package models

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var wavHeader = []byte("RIFF\x24\x00\x00\x00WAVEfmt ")

type fakeAudio struct {
	*fake
	speech []SpeechRequest
}

func (f *fakeAudio) Transcribe(ctx context.Context, req TranscriptionRequest) (Transcription, error) {
	f.record(Request{Model: req.Model})
	if f.err != nil {
		return Transcription{}, f.err
	}
	seconds := 1.5
	return Transcription{Text: "hello", Language: "en", DurationSeconds: &seconds}, nil
}

func (f *fakeAudio) Synthesize(ctx context.Context, req SpeechRequest) (Speech, error) {
	f.record(Request{Model: req.Model})
	f.mu.Lock()
	f.speech = append(f.speech, req)
	f.mu.Unlock()
	if f.err != nil {
		return Speech{}, f.err
	}
	return Speech{Audio: wavHeader, MediaType: "audio/wav"}, nil
}

func audioCatalog() *Catalog {
	return &Catalog{
		Transcription: []AudioModel{{Model: "alpha/stt"}, {Model: "beta/stt"}},
		Speech: []AudioModel{
			{Model: "alpha/tts", Voices: []string{"x", "y"}, Formats: []string{"wav"}},
			{Model: "beta/tts", Voices: []string{"y"}, Formats: []string{"wav", "mp3"}},
			{Model: "gamma/tts", Voices: []string{"z"}, Formats: []string{"wav"}},
		},
	}
}

func TestAudioIsCheckedBySignatureAndSize(t *testing.T) {
	cases := []struct {
		mediaType string
		data      []byte
		ok        bool
	}{
		{"audio/wav", wavHeader, true},
		{"Audio/OGG", []byte("OggS\x00"), true},
		{"audio/mpeg", []byte("ID3\x04"), true},
		{"audio/mpeg", []byte{0xFF, 0xFB, 0x90}, true},
		{"audio/mp4", []byte("\x00\x00\x00\x20ftypM4A "), true},
		{"audio/wav", []byte("OggS\x00"), false},
		{"audio/aiff", wavHeader, false},
		{"audio/wav", nil, false},
		{"audio/wav", append(wavHeader, make([]byte, MaxAudioBytes)...), false},
	}
	for _, c := range cases {
		audio, err := NewAudio(c.mediaType, c.data)
		if (err == nil) != c.ok {
			t.Fatalf("NewAudio(%q) error = %v, want ok=%v", c.mediaType, err, c.ok)
		}
		if err != nil {
			assertCode(t, err, CodeInvalidRequest)
		} else if audio.Extension == "" {
			t.Fatalf("NewAudio(%q) has no extension", c.mediaType)
		}
	}
}

func TestOpenAITranscribeSendsMultipartAndParses(t *testing.T) {
	var fields map[string][]string
	var fileType, fileName string
	var fileData []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "wrong request", http.StatusBadRequest)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fields = r.MultipartForm.Value
		file, header, _ := r.FormFile("file")
		fileName, fileType = header.Filename, header.Header.Get("Content-Type")
		fileData, _ = io.ReadAll(file)
		fmt.Fprint(w, `{"text":"  hello there ","language":"english","duration":2.5}`)
	}))
	defer server.Close()

	p := WithAudio(NewOpenAI(ProviderConfig{Name: "groq", BaseURL: server.URL + "/v1/", APIKey: "k"}, server.Client(), "max_tokens"))
	audio, _ := NewAudio("audio/ogg", []byte("OggS-data"))
	got, err := p.Transcribe(context.Background(), TranscriptionRequest{Model: "whisper", Audio: audio, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "hello there" || got.Language != "english" || got.DurationSeconds == nil || *got.DurationSeconds != 2.5 {
		t.Fatalf("transcription = %+v", got)
	}
	if fields["model"][0] != "whisper" || fields["response_format"][0] != "verbose_json" || fields["language"][0] != "en" {
		t.Fatalf("fields = %v", fields)
	}
	if fileName != "audio.ogg" || fileType != "audio/ogg" || string(fileData) != "OggS-data" {
		t.Fatalf("file = %q %q %q", fileName, fileType, fileData)
	}
}

func TestOpenAISynthesizeRequiresAudio(t *testing.T) {
	contentType := "audio/wav; codecs=1"
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Write(wavHeader)
	})
	p := WithAudio(NewOpenAI(ProviderConfig{Name: "groq", BaseURL: u.server.URL}, u.server.Client(), "max_tokens"))
	req := SpeechRequest{Model: "orpheus", Text: "hi", Voice: "troy", Format: "wav"}
	got, err := p.Synthesize(context.Background(), req)
	if err != nil || got.MediaType != "audio/wav" || string(got.Audio) != string(wavHeader) {
		t.Fatalf("speech = %+v, %v", got, err)
	}
	body := u.last()
	if body["model"] != "orpheus" || body["input"] != "hi" || body["voice"] != "troy" || body["response_format"] != "wav" {
		t.Fatalf("payload = %v", body)
	}
	contentType = "application/json"
	_, err = p.Synthesize(context.Background(), req)
	assertCode(t, err, CodeBadResponse)
}

func TestTranscribeFallsBackAndRecordsUsage(t *testing.T) {
	alpha := &fakeAudio{fake: &fake{name: "alpha", err: down}}
	beta := &fakeAudio{fake: &fake{name: "beta"}}
	h := newHarness(t, audioCatalog(), providers(alpha, beta), 0)
	audio, _ := NewAudio("audio/wav", wavHeader)

	res, err := h.service.Transcribe(context.Background(), TranscribeInput{Audio: audio, Labels: Labels{User: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Model != "beta/stt" || !res.Fallback || res.Transcription.Text != "hello" {
		t.Fatalf("result = %+v", res)
	}
	records := h.usage()
	if len(records) != 2 {
		t.Fatalf("usage records = %d, want 2", len(records))
	}
	last := records[1]
	if last["operation"] != "transcription" || last["audio_seconds"] != 1.5 || last["user"] != "u1" || last["outcome"] != "ok" {
		t.Fatalf("usage = %v", last)
	}
	if _, err := h.service.Transcribe(context.Background(), TranscribeInput{Audio: audio, Language: "english"}); err == nil {
		t.Fatal("a language that is not ISO 639-1 was accepted")
	}
}

func TestTranscriptionRouteErrors(t *testing.T) {
	chatOnly := &fake{name: "alpha"}
	h := newHarness(t, audioCatalog(), providers(chatOnly), 0)
	audio, _ := NewAudio("audio/wav", wavHeader)
	_, err := h.service.Transcribe(context.Background(), TranscribeInput{Audio: audio})
	assertCode(t, err, CodeModelNotFound)
	_, err = h.service.Transcribe(context.Background(), TranscribeInput{Model: "alpha/stt", Audio: audio})
	assertCode(t, err, CodeInvalidRequest)
	_, err = h.service.Transcribe(context.Background(), TranscribeInput{Model: "nexalware/standard", Audio: audio})
	assertCode(t, err, CodeModelNotFound)
}

func TestSpeechFallbackKeepsVoiceAndFormat(t *testing.T) {
	cases := []struct {
		name, model, voice, format string
		want                       []string
	}{
		{"default voices", "", "", "wav", []string{"alpha/tts:x", "beta/tts:y", "gamma/tts:z"}},
		{"one voice", "", "y", "wav", []string{"alpha/tts:y", "beta/tts:y"}},
		{"one format", "", "", "mp3", []string{"beta/tts:y"}},
		{"named first", "gamma/tts", "", "wav", []string{"gamma/tts:z", "alpha/tts:x", "beta/tts:y"}},
		{"outside catalog", "beta/custom", "q", "wav", []string{"beta/custom:q"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var all []*fakeAudio
			for _, name := range []string{"alpha", "beta", "gamma"} {
				all = append(all, &fakeAudio{fake: &fake{name: name, err: down}})
			}
			h := newHarness(t, audioCatalog(), providers(all[0], all[1], all[2]), 0)
			_, err := h.service.Speak(context.Background(), SpeakInput{Model: c.model, Text: "hi", Voice: c.voice, Format: c.format})
			assertCode(t, err, CodeUnavailable)
			var tried []string
			for _, r := range h.usage() {
				tried = append(tried, fmt.Sprint(r["model"], ":", r["voice"]))
				if r["operation"] != "speech" || r["input_characters"] != 2.0 {
					t.Fatalf("usage = %v", r)
				}
			}
			if strings.Join(tried, ",") != strings.Join(c.want, ",") {
				t.Fatalf("tried %v, want %v", tried, c.want)
			}
		})
	}
}

func TestSpeakRefusesBadInput(t *testing.T) {
	alpha := &fakeAudio{fake: &fake{name: "alpha"}}
	h := newHarness(t, audioCatalog(), providers(alpha), 0)
	for _, in := range []SpeakInput{
		{Text: "  "},
		{Text: strings.Repeat("é", MaxSpeechChars+1)},
		{Text: "hi", Voice: "no spaces"},
		{Text: "hi", Format: "aiff"},
		{Text: "hi", Model: "alpha/tts", Voice: "z"},
		{Text: "hi", Model: "alpha/tts", Format: "mp3"},
		{Text: "hi", Model: "alpha/other"},
	} {
		_, err := h.service.Speak(context.Background(), in)
		assertCode(t, err, CodeInvalidRequest)
	}
	res, err := h.service.Speak(context.Background(), SpeakInput{Text: strings.Repeat("é", MaxSpeechChars)})
	if err != nil || res.Voice != "x" || res.Speech.MediaType != "audio/wav" {
		t.Fatalf("speak = %+v, %v", res, err)
	}
}

func TestAudioCatalogValidation(t *testing.T) {
	bad := []string{
		"[[transcription]]\nmodel = \"groq/w\"\nvoices = [\"a\"]",
		"[[speech]]\nmodel = \"groq/s\"\nformats = [\"wav\"]",
		"[[speech]]\nmodel = \"groq/s\"\nvoices = [\"a\"]\nformats = [\"aiff\"]",
		"[[speech]]\nmodel = \"groq/s\"\nvoices = [\"a b\"]\nformats = [\"wav\"]",
		"[[transcription]]\nmodel = \"nexalware/w\"",
		"[[transcription]]\nmodel = \"groq/w\"\n[[transcription]]\nmodel = \"groq/w\"",
	}
	for _, data := range bad {
		if _, err := LoadCatalog([]byte(data)); err == nil {
			t.Fatalf("catalog accepted:\n%s", data)
		}
	}
	catalog, err := BuiltinCatalog()
	if err != nil || len(catalog.Transcription) == 0 || len(catalog.Speech) == 0 {
		t.Fatalf("builtin catalog audio = %v, %v", catalog, err)
	}
}
