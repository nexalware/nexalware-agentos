package models

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"
)

var wavHeader = []byte("RIFF\x24\x00\x00\x00WAVEfmt ")

type fakeAudio struct {
	*fake
	speech []SpeechRequest
	sound  []byte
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
	if f.sound != nil {
		return Speech{Audio: f.sound, MediaType: "audio/wav"}, nil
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
		voices                     []string
		choices                    []VoiceChoice
		want                       []string
	}{
		{"default voices", "", "", "wav", nil, nil, []string{"alpha/tts:x", "beta/tts:y", "gamma/tts:z"}},
		{"one voice", "", "y", "wav", nil, nil, []string{"alpha/tts:y", "beta/tts:y"}},
		{"one format", "", "", "mp3", nil, nil, []string{"beta/tts:y"}},
		{"named first", "gamma/tts", "", "wav", nil, nil, []string{"gamma/tts:z", "alpha/tts:x", "beta/tts:y"}},
		{"outside catalog", "beta/custom", "q", "wav", nil, nil, []string{"beta/custom:q"}},
		{"preferred voices", "", "", "wav", []string{"y", "z"}, nil, []string{"alpha/tts:y", "beta/tts:y", "gamma/tts:z"}},
		{"preference order wins", "", "", "wav", []string{"z", "x"}, nil, []string{"gamma/tts:z", "alpha/tts:x"}},
		{"voices pinned to models", "", "", "wav", nil, []VoiceChoice{{Model: "gamma/tts", Voice: "z"}, {Model: "alpha/tts", Voice: "y"}}, []string{"gamma/tts:z", "alpha/tts:y"}},
		{"pinned then any", "", "", "wav", nil, []VoiceChoice{{Model: "beta/tts", Voice: "y"}, {Voice: "x"}}, []string{"beta/tts:y", "alpha/tts:x"}},
		{"unconfigured pinned model is skipped", "", "", "wav", nil, []VoiceChoice{{Model: "delta/tts", Voice: "q"}, {Voice: "z"}}, []string{"gamma/tts:z"}},
		{"named model with preferences", "gamma/tts", "", "wav", []string{"x", "z"}, nil, []string{"gamma/tts:z", "alpha/tts:x"}},
		{"outside catalog takes the first preference", "beta/custom", "", "wav", []string{"q", "y"}, nil, []string{"beta/custom:q", "alpha/tts:y", "beta/tts:y"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var all []*fakeAudio
			for _, name := range []string{"alpha", "beta", "gamma"} {
				all = append(all, &fakeAudio{fake: &fake{name: name, err: down}})
			}
			h := newHarness(t, audioCatalog(), providers(all[0], all[1], all[2]), 0)
			_, err := h.service.Speak(context.Background(), SpeakInput{Model: c.model, Text: "hi", Voice: c.voice, Voices: c.voices, Choices: c.choices, Format: c.format})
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
		{Text: "hi", Voice: "x", Voices: []string{"y"}},
		{Text: "hi", Voices: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}},
		{Text: "hi", Voices: []string{"x", "no spaces"}},
		{Text: "hi", Model: "alpha/tts", Voices: []string{"q", "z"}},
		{Text: "hi", Voices: []string{"x"}, Choices: []VoiceChoice{{Voice: "y"}}},
		{Text: "hi", Choices: []VoiceChoice{{Model: "alpha/tts", Voice: "z"}}},
		{Text: "hi", Choices: []VoiceChoice{{Model: "beta/tts", Voice: "y"}}, Format: "flac"},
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

func TestSpeechSwitchesVoiceWhenRateLimitedAndSaysHowLongToWait(t *testing.T) {
	limited := providerError(CodeRateLimited, "alpha", "provider rate limit reached", 40*time.Second, nil)
	alpha := &fakeAudio{fake: &fake{name: "alpha", err: limited}}
	gamma := &fakeAudio{fake: &fake{name: "gamma"}}
	h := newHarness(t, audioCatalog(), providers(alpha, gamma), 0)
	in := SpeakInput{Text: "hi", Voices: []string{"x", "z"}}

	for range 2 {
		res, err := h.service.Speak(context.Background(), in)
		if err != nil || res.Model != "gamma/tts" || res.Voice != "z" || !res.Fallback {
			t.Fatalf("speak = %+v, %v", res, err)
		}
	}
	if len(alpha.speech) != 1 {
		t.Fatalf("the rate-limited model was called %d times, want 1", len(alpha.speech))
	}

	only := newHarness(t, audioCatalog(), providers(&fakeAudio{fake: &fake{name: "alpha", err: limited}}), 0)
	only.service.Speak(context.Background(), SpeakInput{Text: "hi", Voice: "x"})
	_, err := only.service.Speak(context.Background(), SpeakInput{Text: "hi", Voice: "x"})
	e, ok := AsError(err)
	if !ok || e.Code != CodeRateLimited || e.RetryAfter <= 30*time.Second || e.RetryAfter > 40*time.Second {
		t.Fatalf("err = %v", err)
	}
	st := status.Convert(toStatus(err))
	var retry *errdetails.RetryInfo
	var developer string
	for _, d := range st.Details() {
		if r, ok := d.(*errdetails.RetryInfo); ok {
			retry = r
		}
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			developer = info.GetMetadata()["for_developer"]
		}
	}
	if retry == nil || retry.GetRetryDelay().AsDuration() != e.RetryAfter || !strings.Contains(st.Message(), "try again in about a minute") ||
		strings.Contains(st.Message(), "tts") || !strings.Contains(developer, "tts reached your alpha plan's limit and is paused for 40s") {
		t.Fatalf("status = %v %v", st.Message(), st.Details())
	}
}

func TestNamedVoicesExpandInOrder(t *testing.T) {
	var all []*fakeAudio
	for _, name := range []string{"alpha", "beta", "gamma"} {
		all = append(all, &fakeAudio{fake: &fake{name: name, err: down}})
	}
	h := newHarness(t, audioCatalog(), providers(all[0], all[1], all[2]), 0)
	h.service.current.Load().router.WithVoices(map[string][]VoiceChoice{
		"alisa": {{Model: "gamma/tts", Voice: "z"}, {Voice: "x"}},
	})

	_, err := h.service.Speak(context.Background(), SpeakInput{Text: "hi", Voice: "alisa"})

	assertCode(t, err, CodeUnavailable)
	var tried []string
	for _, r := range h.usage() {
		tried = append(tried, fmt.Sprint(r["model"], ":", r["voice"]))
	}
	if strings.Join(tried, ",") != "gamma/tts:z,alpha/tts:x" {
		t.Fatalf("tried %v", tried)
	}
}

func TestConversationKeepsTheVoiceItSwitchedTo(t *testing.T) {
	alpha := &fakeAudio{fake: &fake{name: "alpha", err: down}}
	gamma := &fakeAudio{fake: &fake{name: "gamma"}}
	h := newHarness(t, audioCatalog(), providers(alpha, gamma), 0)
	now := time.Now()
	h.service.sticky.now = func() time.Time { return now }
	speak := func(thread string) SpeakResult {
		t.Helper()
		res, err := h.service.Speak(context.Background(), SpeakInput{
			Model: SpeechAlias, Text: "hi", Voices: []string{"x", "z"}, Labels: Labels{Thread: thread},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	if res := speak("t1"); res.Voice != "z" || !res.Fallback {
		t.Fatalf("first reply = %+v", res)
	}
	alpha.err = nil
	if res := speak("t1"); res.Voice != "z" || !res.Fallback {
		t.Fatalf("the conversation changed voice back: %+v", res)
	}
	if res := speak("t2"); res.Voice != "x" || res.Fallback {
		t.Fatalf("another conversation = %+v", res)
	}
	if res := speak(""); res.Voice != "x" {
		t.Fatalf("a call without a conversation = %+v", res)
	}
	now = now.Add(stickyIdle)
	if res := speak("t1"); res.Voice != "x" || res.Fallback {
		t.Fatalf("after an idle hour = %+v", res)
	}
}

func TestStreamedWAVGetsItsRealSizes(t *testing.T) {
	head := "RIFF\xff\xff\xff\xffWAVEfmt \x10\x00\x00\x00" + strings.Repeat("\x01", 16)
	got := finishWAV([]byte(head + "data\xff\xff\xff\xff" + "abcdef"))
	want := "RIFF\x2a\x00\x00\x00WAVEfmt \x10\x00\x00\x00" + strings.Repeat("\x01", 16) + "data\x06\x00\x00\x00abcdef"
	if string(got) != want {
		t.Fatalf("got %q", got)
	}
	if again := finishWAV([]byte(want)); string(again) != want {
		t.Fatalf("a finished file changed: %q", again)
	}
	for _, odd := range []string{"", "ID3 mp3", "RIFF\xff\xff\xff\xffWAVE", "RIFF\xff\xff\xff\xffWAVEjunk\xff\xff\xff\xffab"} {
		if len(finishWAV([]byte(odd))) != len(odd) {
			t.Errorf("%q changed its length", odd)
		}
	}
}
