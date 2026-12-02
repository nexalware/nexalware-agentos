package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	agentosv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/v1"
)

var audioTypes = map[string]string{
	".wav":  "audio/wav",
	".mp3":  "audio/mpeg",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".webm": "audio/webm",
	".flac": "audio/flac",
	".m4a":  "audio/mp4",
	".mp4":  "audio/mp4",
}

// transcribe prints the text of an audio file.
func transcribe(args []string) error {
	flags := flag.NewFlagSet("transcribe", flag.ExitOnError)
	model := flags.String("model", "", "speech-to-text model; default nexalware/transcribe")
	language := flags.String("language", "", "two-letter language code, e.g. en; default detect")
	flags.Parse(args)
	if flags.NArg() != 1 {
		fail(usageText)
	}
	path := flags.Arg(0)
	mediaType, ok := audioTypes[strings.ToLower(filepath.Ext(path))]
	if !ok {
		return fmt.Errorf("%s: use a .wav, .mp3, .ogg, .opus, .webm, .flac or .m4a file", path)
	}
	audio, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := client.Transcribe(ctx, &agentosv1.TranscribeRequest{
		Model: *model, Audio: audio, MediaType: mediaType, Language: *language,
	})
	if err != nil {
		return err
	}
	seconds := ""
	if res.DurationSeconds != nil {
		seconds = fmt.Sprintf("; %.1f s of audio", res.GetDurationSeconds())
	}
	fmt.Printf("[%s%s]\n%s\n[%s%s]\n", res.GetModel(), fallbackNote(res.GetFallback()),
		res.GetText(), or(res.GetLanguage(), "language not reported"), seconds)
	return nil
}

// speak writes the spoken form of a text to an audio file.
func speak(args []string) error {
	flags := flag.NewFlagSet("speak", flag.ExitOnError)
	model := flags.String("model", "", "text-to-speech model; default nexalware/speech")
	voice := flags.String("voice", "", "voice; default the model's first voice")
	format := flags.String("format", "wav", "wav, mp3, flac or ogg")
	output := flags.String("o", "", "output file; default speech.<format>")
	flags.Parse(args)
	if flags.NArg() != 1 {
		fail(usageText)
	}
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := client.Speak(ctx, &agentosv1.SpeakRequest{
		Model: *model, Text: flags.Arg(0), Voice: *voice, Format: *format,
	})
	if err != nil {
		return err
	}
	path := or(*output, "speech."+*format)
	if err := os.WriteFile(path, res.GetAudio(), 0o644); err != nil {
		return err
	}
	fmt.Printf("[%s%s, voice %s]\nwrote %s (%d KiB)\n", res.GetModel(), fallbackNote(res.GetFallback()),
		res.GetVoice(), path, len(res.GetAudio())>>10)
	return nil
}

// or returns value, or fallback when value is empty.
func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
