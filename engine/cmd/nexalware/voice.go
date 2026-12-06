package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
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
	voice := flags.String("voice", "", "voice, or voices in order of preference separated by commas; default the model's first voice")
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
	req := &agentosv1.SpeakRequest{Model: *model, Text: flags.Arg(0), Format: *format}
	if strings.Contains(*voice, ",") {
		for _, v := range strings.Split(*voice, ",") {
			req.Voices = append(req.Voices, strings.TrimSpace(v))
		}
	} else {
		req.Voice = *voice
	}
	res, err := client.Speak(ctx, req)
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

// listVoices prints every voice of every speech model, and whether it can be used now.
func listVoices([]string) error {
	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	res, err := client.ListModels(ctx, &agentosv1.ListModelsRequest{})
	if err != nil {
		return err
	}
	fmt.Printf("%-10s %-38s %-16s %s\n", "VOICE", "MODEL", "FORMATS", "STATE")
	for _, m := range res.GetModels() {
		if m.GetKind() != "speech" {
			continue
		}
		state := "usable"
		if !m.GetUsable() {
			state = "provider not configured"
		}
		for i, v := range m.GetVoices() {
			note := ""
			if i == 0 {
				note = " (default)"
			}
			fmt.Printf("%-10s %-38s %-16s %s%s\n", v, m.GetModel(), strings.Join(m.GetFormats(), ","), state, note)
		}
	}
	if len(res.GetNamedVoices()) > 0 {
		fmt.Println("\nNamed in nexalware.toml:")
		for _, nv := range res.GetNamedVoices() {
			var parts []string
			for _, c := range nv.GetVoices() {
				parts = append(parts, strings.TrimSuffix(c.GetVoice()+" ("+c.GetModel()+")", " ()"))
			}
			fmt.Printf("  %-10s %s\n", nv.GetName(), strings.Join(parts, ", then "))
		}
	}
	fmt.Println("\nTry one: nexalware agentos speak -model <model> -voice <voice> \"Hello\"")
	return nil
}

// or returns value, or fallback when value is empty.
func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
