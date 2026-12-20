package models

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
)

// OpenAIAudio is the OpenAI adapter plus the audio endpoints, for providers that offer them.
type OpenAIAudio struct {
	*OpenAI
}

// WithAudio adds speech-to-text and text-to-speech to an OpenAI adapter.
func WithAudio(p *OpenAI) *OpenAIAudio {
	return &OpenAIAudio{OpenAI: p}
}

// openAITranscription is the part of a verbose_json transcription the engine reads.
type openAITranscription struct {
	Text     *string  `json:"text"`
	Language string   `json:"language"`
	Duration *float64 `json:"duration"`
}

// Transcribe sends one recording to /audio/transcriptions.
func (p *OpenAIAudio) Transcribe(ctx context.Context, req TranscriptionRequest) (Transcription, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := [][2]string{{"model", req.Model}, {"response_format", "verbose_json"}}
	if req.Language != "" {
		fields = append(fields, [2]string{"language", req.Language})
	}
	for _, f := range fields {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return Transcription{}, invalidRequest("request cannot be encoded: %v", err)
		}
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="audio.`+req.Audio.Extension+`"`)
	header.Set("Content-Type", req.Audio.MediaType)
	part, err := form.CreatePart(header)
	if err == nil {
		_, err = part.Write(req.Audio.Data)
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		return Transcription{}, invalidRequest("request cannot be encoded: %v", err)
	}

	resp, err := sendRaw(ctx, p.client, p.name, http.MethodPost, p.baseURL+"/audio/transcriptions", p.headers,
		form.FormDataContentType(), body.Bytes())
	if err != nil {
		return Transcription{}, err
	}
	raw, err := readBody(ctx, p.name, resp, maxResponseBytes)
	if err != nil {
		return Transcription{}, err
	}
	var parsed openAITranscription
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Text == nil ||
		(parsed.Duration != nil && *parsed.Duration < 0) {
		return Transcription{}, providerError(CodeBadResponse, p.name, "provider returned an invalid response", 0, err)
	}
	return Transcription{
		Text:            strings.TrimSpace(*parsed.Text),
		Language:        boundedID(parsed.Language),
		DurationSeconds: parsed.Duration,
	}, nil
}

// Synthesize sends one text to /audio/speech.
func (p *OpenAIAudio) Synthesize(ctx context.Context, req SpeechRequest) (Speech, error) {
	payload := map[string]any{
		"model":           req.Model,
		"input":           req.Text,
		"voice":           req.Voice,
		"response_format": req.Format,
	}
	resp, err := send(ctx, p.client, p.name, p.baseURL+"/audio/speech", p.headers, payload)
	if err != nil {
		return Speech{}, err
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	audio, err := readBody(ctx, p.name, resp, maxSpeechBytes)
	if err != nil {
		return Speech{}, err
	}
	if len(audio) == 0 || !strings.HasPrefix(mediaType, "audio/") {
		return Speech{}, providerError(CodeBadResponse, p.name, "provider returned no audio", 0, nil)
	}
	return Speech{Audio: finishWAV(audio), MediaType: mediaType}, nil
}

// finishWAV writes the real sizes into a WAV file that was streamed with unknown ones, which some
// players and browsers refuse; any other audio is returned as it is.
func finishWAV(audio []byte) []byte {
	if !isWAV(audio) || len(audio) > math.MaxUint32 {
		return audio
	}
	if binary.LittleEndian.Uint32(audio[4:]) == math.MaxUint32 {
		binary.LittleEndian.PutUint32(audio[4:], uint32(len(audio)-8))
	}
	for at := 12; at+8 <= len(audio); {
		size := int64(binary.LittleEndian.Uint32(audio[at+4:]))
		left := int64(len(audio) - at - 8)
		if string(audio[at:at+4]) == "data" {
			if size == math.MaxUint32 {
				binary.LittleEndian.PutUint32(audio[at+4:], uint32(left))
			}
			break
		}
		if size > left {
			break
		}
		at += 8 + int(size+size%2)
	}
	return audio
}
