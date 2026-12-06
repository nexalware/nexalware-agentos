package models

import (
	"cmp"
	"context"
	"errors"
	"io"
	"iter"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
)

const (
	describeTimeout  = 10 * time.Second
	maxDriverModels  = 256
	maxDriverMessage = 256
)

// DriverProvider calls a model driver: a separate program the engine supervises.
type DriverProvider struct {
	driver *driverhost.Driver
}

// NewDriverProvider creates the provider for a model driver; its name is the driver's.
func NewDriverProvider(d *driverhost.Driver) *DriverProvider {
	return &DriverProvider{driver: d}
}

// Name returns the driver's name, which prefixes its models.
func (p *DriverProvider) Name() string {
	return p.driver.Name()
}

// client returns a client for the running driver, or an outage error while it is down.
func (p *DriverProvider) client() (driverv1.ModelDriverServiceClient, error) {
	conn := p.driver.Conn()
	if conn == nil {
		return nil, providerError(CodeUnavailable, p.Name(), "driver is not running", 0, nil)
	}
	return driverv1.NewModelDriverServiceClient(conn), nil
}

// Complete runs one completion on the driver.
func (p *DriverProvider) Complete(ctx context.Context, req Request) (Completion, error) {
	client, err := p.client()
	if err != nil {
		return Completion{}, err
	}
	var trailer metadata.MD
	res, err := client.Complete(ctx, toDriverRequest(req), grpc.Trailer(&trailer))
	if err != nil {
		return Completion{}, p.error(ctx, err, trailer)
	}
	return fromDriverCompletion(res, req.Model), nil
}

// Stream streams one completion from the driver.
func (p *DriverProvider) Stream(ctx context.Context, req Request) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		client, err := p.client()
		if err != nil {
			yield(Event{}, err)
			return
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stream, err := client.StreamComplete(ctx, &driverv1.StreamCompleteRequest{Request: toDriverRequest(req)})
		if err != nil {
			yield(Event{}, p.error(ctx, err, nil))
			return
		}
		for {
			msg, err := stream.Recv()
			if err != nil {
				if errors.Is(err, io.EOF) {
					yield(Event{}, providerError(CodeBadResponse, p.Name(), "driver ended the stream without a finished reply", 0, nil))
					return
				}
				yield(Event{}, p.error(ctx, err, stream.Trailer()))
				return
			}
			switch ev := msg.GetEvent().(type) {
			case *driverv1.StreamCompleteResponse_Text:
				if !yield(Event{Text: ev.Text}, nil) {
					return
				}
			case *driverv1.StreamCompleteResponse_Done:
				end := fromDriverCompletion(ev.Done, req.Model)
				if end.Text != "" && !yield(Event{Text: end.Text}, nil) {
					return
				}
				yield(Event{End: &end}, nil)
				return
			}
		}
	}
}

// Transcribe turns a recording into text on the driver.
func (p *DriverProvider) Transcribe(ctx context.Context, req TranscriptionRequest) (Transcription, error) {
	client, err := p.client()
	if err != nil {
		return Transcription{}, err
	}
	var trailer metadata.MD
	res, err := client.Transcribe(ctx, &driverv1.TranscribeRequest{
		Model: req.Model, MediaType: req.Audio.MediaType, Audio: req.Audio.Data, Language: req.Language,
	}, grpc.Trailer(&trailer))
	if err != nil {
		return Transcription{}, p.error(ctx, err, trailer)
	}
	return Transcription{Text: res.GetText(), Language: boundedID(res.GetLanguage()), DurationSeconds: res.DurationSeconds}, nil
}

// Synthesize turns text into speech on the driver.
func (p *DriverProvider) Synthesize(ctx context.Context, req SpeechRequest) (Speech, error) {
	client, err := p.client()
	if err != nil {
		return Speech{}, err
	}
	var trailer metadata.MD
	res, err := client.Synthesize(ctx, &driverv1.SynthesizeRequest{
		Model: req.Model, Text: req.Text, Voice: req.Voice, Format: req.Format,
	}, grpc.Trailer(&trailer))
	if err != nil {
		return Speech{}, p.error(ctx, err, trailer)
	}
	if len(res.GetAudio()) == 0 {
		return Speech{}, providerError(CodeBadResponse, p.Name(), "driver returned no audio", 0, nil)
	}
	return Speech{Audio: res.GetAudio(), MediaType: boundedID(res.GetMediaType())}, nil
}

// error maps a driver's gRPC status to the engine's error codes.
func (p *DriverProvider) error(ctx context.Context, err error, trailer metadata.MD) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	st := status.Convert(err)
	message := strings.TrimSpace(st.Message())
	if len(message) > maxDriverMessage {
		message = strings.ToValidUTF8(message[:maxDriverMessage], "")
	}
	var code Code
	var retryAfter time.Duration
	switch st.Code() {
	case codes.InvalidArgument, codes.FailedPrecondition, codes.OutOfRange:
		code = CodeRejected
	case codes.Unauthenticated, codes.PermissionDenied:
		code = CodeAuthFailed
	case codes.NotFound:
		code = CodeUpstreamNotFound
	case codes.Unimplemented:
		code, message = CodeUpstreamNotFound, "driver does not offer this call"
	case codes.ResourceExhausted:
		code = CodeRateLimited
		retryAfter = retryAfterOf(trailer)
	case codes.DeadlineExceeded:
		code = CodeTimeout
	default:
		code = CodeUnavailable
	}
	if message == "" {
		message = "driver call failed"
	}
	e := providerError(code, p.Name(), message, retryAfter, err)
	e.NotOffered = st.Code() == codes.NotFound
	return e
}

// retryAfterOf reads the optional "retry-after" trailer, in whole seconds up to an hour.
func retryAfterOf(trailer metadata.MD) time.Duration {
	values := trailer.Get("retry-after")
	if len(values) == 0 {
		return 0
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(values[0]))
	if err != nil || seconds < 1 {
		return 0
	}
	return time.Duration(min(seconds, 3600)) * time.Second
}

// toDriverRequest converts a request to the driver protocol.
func toDriverRequest(req Request) *driverv1.CompleteRequest {
	out := &driverv1.CompleteRequest{Model: req.Model, Stop: req.Stop, Temperature: req.Temperature}
	if req.MaxTokens != nil {
		out.MaxTokens = new(int32(min(*req.MaxTokens, 1<<31-1)))
	}
	for _, m := range req.Messages {
		msg := &driverv1.Message{Role: driverRole(m.Role)}
		for _, part := range m.Parts {
			if part.Image != nil {
				msg.Parts = append(msg.Parts, &driverv1.Part{Content: &driverv1.Part_Image{Image: &driverv1.Image{
					MediaType: part.Image.MediaType, Data: part.Image.Data,
					Width: int32(part.Image.Width), Height: int32(part.Image.Height),
				}}})
				continue
			}
			msg.Parts = append(msg.Parts, &driverv1.Part{Content: &driverv1.Part_Text{Text: part.Text}})
		}
		out.Messages = append(out.Messages, msg)
	}
	return out
}

// driverRole converts a message role.
func driverRole(r Role) driverv1.Role {
	switch r {
	case RoleSystem:
		return driverv1.Role_ROLE_SYSTEM
	case RoleAssistant:
		return driverv1.Role_ROLE_ASSISTANT
	}
	return driverv1.Role_ROLE_USER
}

// fromDriverCompletion converts a driver's reply, refusing negative token counts.
func fromDriverCompletion(res *driverv1.CompleteResponse, model string) Completion {
	u := res.GetUsage()
	finish := FinishOther
	switch res.GetFinishReason() {
	case driverv1.FinishReason_FINISH_REASON_STOP:
		finish = FinishStop
	case driverv1.FinishReason_FINISH_REASON_LENGTH:
		finish = FinishLength
	case driverv1.FinishReason_FINISH_REASON_CONTENT_FILTER:
		finish = FinishContentFilter
	}
	return Completion{
		Text:         res.GetText(),
		FinishReason: finish,
		Usage: Usage{
			InputTokens:      max(u.GetInputTokens(), 0),
			OutputTokens:     max(u.GetOutputTokens(), 0),
			CacheReadTokens:  max(u.GetCacheReadTokens(), 0),
			CacheWriteTokens: max(u.GetCacheWriteTokens(), 0),
		},
		ResponseID: boundedID(res.GetResponseId()),
		Model:      boundedID(orDefault(res.GetModel(), model)),
	}
}

// driverModels are the models one driver described, already named "<driver>/<model>".
type driverModels struct {
	driver        *driverhost.Driver
	chat          []ChatModel
	named         []ChatModel
	transcription []AudioModel
	speech        []AudioModel
	skipped       []string
}

// describe asks a driver for its models and keeps those that are valid.
func describe(ctx context.Context, d *driverhost.Driver) (*driverModels, error) {
	conn := d.Conn()
	if conn == nil {
		return nil, errors.New("driver is not running")
	}
	ctx, cancel := context.WithTimeout(ctx, describeTimeout)
	defer cancel()
	res, err := driverv1.NewModelDriverServiceClient(conn).Describe(ctx, &driverv1.DescribeRequest{})
	if err != nil {
		return nil, err
	}
	out := &driverModels{driver: d}
	prefix := d.Name() + "/"
	for _, m := range res.GetChatModels()[:min(len(res.GetChatModels()), maxDriverModels)] {
		tier := tierOf(m.GetTier())
		entry := ChatModel{
			Model:           prefix + m.GetName(),
			Tier:            cmp.Or(tier, TierSmall),
			ContextWindow:   m.GetContextWindow(),
			Inputs:          []string{"text"},
			MinImageSide:    max(int(m.GetMinImageSide()), 1),
			MaxOutputTokens: m.GetMaxOutputTokens(),
		}
		if m.GetAcceptsImages() {
			entry.Inputs = append(entry.Inputs, "image")
		}
		if m.GetStopSequencesUnreliable() {
			entry.StopSequences = new(false)
		}
		listed := func(c ChatModel) bool { return c.Model == entry.Model }
		if validateChatModel(entry) != nil || slices.ContainsFunc(out.chat, listed) || slices.ContainsFunc(out.named, listed) {
			out.skipped = append(out.skipped, label(entry.Model))
			continue
		}
		if tier == "" {
			entry.Tier = ""
			out.named = append(out.named, entry)
			continue
		}
		out.chat = append(out.chat, entry)
	}
	out.transcription = out.audio(res.GetTranscriptionModels(), prefix, false)
	out.speech = out.audio(res.GetSpeechModels(), prefix, true)
	return out, nil
}

// audio keeps the valid transcription or speech models of a description.
func (dm *driverModels) audio(models []*driverv1.AudioModel, prefix string, speech bool) []AudioModel {
	var kept []AudioModel
	for _, m := range models[:min(len(models), maxDriverModels)] {
		entry := AudioModel{Model: prefix + m.GetName()}
		if speech {
			entry.Voices, entry.Formats = m.GetVoices(), m.GetFormats()
		}
		if validateAudioModels(append(slices.Clone(kept), entry), speech) != nil {
			dm.skipped = append(dm.skipped, label(entry.Model))
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// same reports whether two descriptions list the same models.
func (dm *driverModels) same(other *driverModels) bool {
	if other == nil {
		return false
	}
	sameChat := func(a, b ChatModel) bool {
		return a.Model == b.Model && a.Tier == b.Tier && a.abilities() == b.abilities()
	}
	return slices.EqualFunc(dm.chat, other.chat, sameChat) && slices.EqualFunc(dm.named, other.named, sameChat) &&
		slices.EqualFunc(dm.transcription, other.transcription, sameAudio) &&
		slices.EqualFunc(dm.speech, other.speech, sameAudio)
}

// sameAudio reports whether two audio models are listed alike.
func sameAudio(a, b AudioModel) bool {
	return a.Model == b.Model && slices.Equal(a.Voices, b.Voices) && slices.Equal(a.Formats, b.Formats)
}

// tierOf converts a driver tier, or returns "" for one kept out of tier aliases.
func tierOf(t driverv1.Tier) Tier {
	switch t {
	case driverv1.Tier_TIER_FRONTIER:
		return TierFrontier
	case driverv1.Tier_TIER_STANDARD:
		return TierStandard
	case driverv1.Tier_TIER_SMALL:
		return TierSmall
	}
	return ""
}

// label cuts a driver-supplied name for logs.
func label(s string) string {
	const limit = 160
	if len(s) > limit {
		return strings.ToValidUTF8(s[:limit], "")
	}
	return s
}

// withDrivers returns the catalog with the drivers' models added.
func (c *Catalog) withDrivers(described []*driverModels) *Catalog {
	if len(described) == 0 {
		return c
	}
	out := &Catalog{Chat: slices.Clone(c.Chat), Transcription: slices.Clone(c.Transcription), Speech: slices.Clone(c.Speech),
		Named: slices.Clone(c.Named)}
	for _, dm := range described {
		for _, m := range dm.named {
			if _, listed := c.Lookup(m.Model); !listed {
				out.Named = append(out.Named, m)
			}
		}
		for _, m := range dm.chat {
			if _, listed := c.Lookup(m.Model); !listed {
				out.Chat = append(out.Chat, m)
			}
		}
		out.Transcription = appendAudio(out.Transcription, dm.transcription)
		out.Speech = appendAudio(out.Speech, dm.speech)
	}
	return out
}

// appendAudio adds audio models that are not listed yet.
func appendAudio(list, extra []AudioModel) []AudioModel {
	for _, m := range extra {
		if !slices.ContainsFunc(list, func(e AudioModel) bool { return e.Model == m.Model }) {
			list = append(list, m)
		}
	}
	return list
}
