package models

import (
	"context"
	"encoding/binary"
	"math"
	"testing"
)

func wavOf(seconds float64, at func(t float64) float64) []byte {
	const rate = 24000
	n := int(seconds * rate)
	file := append([]byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00"), make([]byte, 16)...)
	f := file[20:]
	binary.LittleEndian.PutUint16(f, 1)
	binary.LittleEndian.PutUint16(f[2:], 1)
	binary.LittleEndian.PutUint32(f[4:], rate)
	binary.LittleEndian.PutUint16(f[14:], 16)
	file = binary.LittleEndian.AppendUint32(append(file, "data"...), uint32(n*2))
	for i := range n {
		file = binary.LittleEndian.AppendUint16(file, uint16(int16(at(float64(i)/rate)*9000)))
	}
	return file
}

func clicks(t float64) float64 {
	if math.Mod(t, 0.085) < 0.004 {
		return math.Sin(t * 9000)
	}
	return 0.001
}

func words(t float64) float64 {
	if math.Mod(t, 1) > 0.55 {
		return 0.002
	}
	return math.Sin(t*1400) * (0.4 + 0.5*math.Abs(math.Sin(t*9)))
}

func TestBrokenSpeechIsTold(t *testing.T) {
	for name, c := range map[string]struct {
		file []byte
		want bool
	}{
		"clicks":                 {wavOf(4, clicks), true},
		"silence":                {wavOf(4, func(float64) float64 { return 0 }), true},
		"words with pauses":      {wavOf(4, words), false},
		"one short word":         {wavOf(0.6, words), false},
		"not a WAV file":         {[]byte("ID3 something"), false},
		"a header and no sound":  {wavOf(0, words), false},
		"a file cut in the head": {wavOf(1, words)[:30], false},
	} {
		if got := onlyClicks(c.file); got != c.want {
			t.Errorf("%s: onlyClicks = %v", name, got)
		}
	}
}

func FuzzOnlyClicks(f *testing.F) {
	f.Add(wavOf(1.2, clicks))
	f.Add([]byte("RIFF\xff\xff\xff\xffWAVEfmt \xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, file []byte) { onlyClicks(file) })
}

func TestBrokenSpeechMovesToAnotherVoice(t *testing.T) {
	alpha := &fakeAudio{fake: &fake{name: "alpha"}, sound: wavOf(3, clicks)}
	gamma := &fakeAudio{fake: &fake{name: "gamma"}, sound: wavOf(3, words)}
	h := newHarness(t, audioCatalog(), providers(alpha, gamma), 0)
	for range 2 {
		res, err := h.service.Speak(context.Background(), SpeakInput{Text: "hi", Voices: []string{"x", "z"}})
		if err != nil || res.Voice != "z" {
			t.Fatalf("speak = %+v, %v", res.Voice, err)
		}
	}
	if len(alpha.speech) != 1 {
		t.Fatalf("the broken model was called %d times, want 1", len(alpha.speech))
	}
	only := newHarness(t, audioCatalog(), providers(&fakeAudio{fake: &fake{name: "alpha"}, sound: wavOf(3, clicks)}), 0)
	_, err := only.service.Speak(context.Background(), SpeakInput{Text: "hi", Voice: "x"})
	assertCode(t, err, CodeBadResponse)
}

func TestNoCreditMovesToTheNextProvider(t *testing.T) {
	for _, detail := range []string{
		"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits.",
		"You exceeded your current quota, please check your plan and billing details.",
	} {
		refused := providerError(CodeRejected, "alpha", "provider rejected the request", 0, nil)
		refused.Detail = detail
		alpha := &fakeAudio{fake: &fake{name: "alpha", err: refused}}
		h := newHarness(t, audioCatalog(), providers(alpha, &fakeAudio{fake: &fake{name: "gamma"}}), 0)
		for range 2 {
			if res, err := h.service.Speak(context.Background(), SpeakInput{Text: "hi", Voices: []string{"x", "z"}}); err != nil || res.Voice != "z" {
				t.Fatalf("speak = %+v, %v", res, err)
			}
		}
		if len(alpha.speech) != 1 {
			t.Fatalf("the account without credit was called %d times, want 1", len(alpha.speech))
		}
	}
}
