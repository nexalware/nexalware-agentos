package models

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/transport"
)

const maxStopSequences = 4

// rpc serves the model methods of the Engine service.
type rpc struct {
	agentosv1.UnimplementedEngineServer
	service *Service
}

// ListModels lists catalog models: chat, then transcription, then speech.
func (s *rpc) ListModels(context.Context, *agentosv1.ListModelsRequest) (*agentosv1.ListModelsResponse, error) {
	router := s.service.Router()
	catalog := router.Catalog()
	out := make([]*agentosv1.ModelInfo, 0, len(catalog.Chat)+len(catalog.Transcription)+len(catalog.Speech))
	for _, m := range catalog.Chat {
		out = append(out, &agentosv1.ModelInfo{
			Model:           m.Model,
			Kind:            "chat",
			Tier:            string(m.Tier),
			ContextWindow:   m.ContextWindow,
			MaxOutputTokens: m.MaxOutputTokens,
			Inputs:          m.Inputs,
			Usable:          router.Usable(m),
		})
	}
	for _, m := range catalog.Named {
		out = append(out, &agentosv1.ModelInfo{
			Model:           m.Model,
			Kind:            "chat",
			ContextWindow:   m.ContextWindow,
			MaxOutputTokens: m.MaxOutputTokens,
			Inputs:          m.Inputs,
			Usable:          router.Usable(m),
		})
	}
	for _, m := range catalog.Transcription {
		out = append(out, &agentosv1.ModelInfo{Model: m.Model, Kind: "transcription", Usable: router.CanTranscribe(m.Model)})
	}
	for _, m := range catalog.Speech {
		out = append(out, &agentosv1.ModelInfo{
			Model:   m.Model,
			Kind:    "speech",
			Voices:  m.Voices,
			Formats: m.Formats,
			Usable:  router.CanSpeak(m.Model),
		})
	}
	named := router.NamedVoices()
	names := make([]string, 0, len(named))
	for name := range named {
		names = append(names, name)
	}
	slices.Sort(names)
	res := &agentosv1.ListModelsResponse{Models: out}
	for _, name := range names {
		nv := &agentosv1.NamedVoice{Name: name}
		for _, c := range named[name] {
			nv.Voices = append(nv.Voices, &agentosv1.VoiceChoice{Model: c.Model, Voice: c.Voice})
		}
		res.NamedVoices = append(res.NamedVoices, nv)
	}
	return res, nil
}

// Transcribe turns a recording into text.
func (s *rpc) Transcribe(ctx context.Context, req *agentosv1.TranscribeRequest) (*agentosv1.TranscribeResponse, error) {
	audio, err := NewAudio(req.GetMediaType(), req.GetAudio())
	if err != nil {
		return nil, toStatus(err)
	}
	res, err := s.service.Transcribe(ctx, TranscribeInput{
		Model:    req.GetModel(),
		Audio:    audio,
		Language: req.GetLanguage(),
		Labels:   protoLabels(req.GetLabels()),
	})
	if err != nil {
		return nil, toStatus(err)
	}
	return &agentosv1.TranscribeResponse{
		Id:              res.ID,
		Model:           res.Model,
		Provider:        res.Provider,
		Text:            res.Transcription.Text,
		Language:        res.Transcription.Language,
		DurationSeconds: res.Transcription.DurationSeconds,
		Fallback:        res.Fallback,
	}, nil
}

// Speak turns text into audio.
func (s *rpc) Speak(ctx context.Context, req *agentosv1.SpeakRequest) (*agentosv1.SpeakResponse, error) {
	res, err := s.service.Speak(ctx, SpeakInput{
		Model:  req.GetModel(),
		Text:   req.GetText(),
		Voice:  req.GetVoice(),
		Voices: req.GetVoices(),
		Choices: func() []VoiceChoice {
			var out []VoiceChoice
			for _, c := range req.GetChoices() {
				out = append(out, VoiceChoice{Model: c.GetModel(), Voice: c.GetVoice()})
			}
			return out
		}(),
		Format: req.GetFormat(),
		Labels: protoLabels(req.GetLabels()),
	})
	if err != nil {
		return nil, toStatus(err)
	}
	return &agentosv1.SpeakResponse{
		Id:        res.ID,
		Model:     res.Model,
		Provider:  res.Provider,
		Voice:     res.Voice,
		Audio:     res.Speech.Audio,
		MediaType: res.Speech.MediaType,
		Fallback:  res.Fallback,
	}, nil
}

// Chat runs one completion.
func (s *rpc) Chat(ctx context.Context, req *agentosv1.ChatRequest) (*agentosv1.ChatResponse, error) {
	in, err := chatInput(req)
	if err != nil {
		return nil, toStatus(err)
	}
	res, err := s.service.Chat(ctx, in)
	if err != nil {
		return nil, toStatus(err)
	}
	return &agentosv1.ChatResponse{
		Id:           res.ID,
		Model:        res.Model,
		Provider:     res.Provider,
		Text:         res.Completion.Text,
		FinishReason: finishReason(res.Completion.FinishReason),
		Usage:        protoUsage(res.Completion.Usage),
		Fallback:     res.Fallback,
		Downgraded:   res.Downgraded,
		ServedModel:  res.Completion.Model,
	}, nil
}

// StreamChat streams one completion.
func (s *rpc) StreamChat(req *agentosv1.ChatRequest, out grpc.ServerStreamingServer[agentosv1.ChatEvent]) error {
	in, err := chatInput(req)
	if err != nil {
		return toStatus(err)
	}
	stream, err := s.service.Stream(out.Context(), in)
	if err != nil {
		return toStatus(err)
	}
	defer stream.Close()
	started := &agentosv1.ChatEvent{Event: &agentosv1.ChatEvent_Started{Started: &agentosv1.ChatStarted{
		Id:         stream.ID,
		Model:      stream.Model,
		Provider:   stream.Provider,
		Fallback:   stream.Fallback,
		Downgraded: stream.Downgraded,
	}}}
	if err := out.Send(started); err != nil {
		return err
	}
	for event, err := range stream.Events() {
		if err != nil {
			return toStatus(err)
		}
		if err := out.Send(chatEvent(event)); err != nil {
			return err
		}
	}
	return nil
}

// chatEvent converts a stream event.
func chatEvent(event Event) *agentosv1.ChatEvent {
	if event.End == nil {
		return &agentosv1.ChatEvent{Event: &agentosv1.ChatEvent_Text{Text: &agentosv1.TextDelta{Text: event.Text}}}
	}
	return &agentosv1.ChatEvent{Event: &agentosv1.ChatEvent_Completed{Completed: &agentosv1.ChatCompleted{
		FinishReason: finishReason(event.End.FinishReason),
		Usage:        protoUsage(event.End.Usage),
		ServedModel:  event.End.Model,
	}}}
}

// chatInput validates a request and converts it for the models service.
func chatInput(req *agentosv1.ChatRequest) (ChatInput, error) {
	if req.GetModel() == "" {
		return ChatInput{}, invalidRequest("model is required")
	}
	if len(req.GetStop()) > maxStopSequences {
		return ChatInput{}, invalidRequest("at most 4 stop sequences")
	}
	messages := make([]Message, 0, len(req.GetMessages()))
	for i, m := range req.GetMessages() {
		message, err := protoMessage(m)
		if err != nil {
			return ChatInput{}, invalidRequest("messages[%d]: %s", i, err.Error())
		}
		messages = append(messages, message)
	}
	in := ChatInput{
		Model:          req.GetModel(),
		Messages:       messages,
		Stop:           req.GetStop(),
		AllowDowngrade: req.GetAllowDowngrade(),
		Labels:         protoLabels(req.GetLabels()),
	}
	if req.MaxTokens != nil {
		if req.GetMaxTokens() < 1 {
			return ChatInput{}, invalidRequest("max_tokens must be positive")
		}
		maxTokens := int(req.GetMaxTokens())
		in.MaxTokens = &maxTokens
	}
	if req.Temperature != nil {
		temperature := req.GetTemperature()
		if temperature < 0 || temperature > 2 {
			return ChatInput{}, invalidRequest("temperature must be between 0 and 2")
		}
		in.Temperature = &temperature
	}
	if req.FallbackModels != nil {
		in.Fallbacks = append([]string{}, req.GetFallbackModels().GetModels()...)
	}
	return in, nil
}

// protoLabels converts call labels.
func protoLabels(l *agentosv1.CallLabels) Labels {
	return Labels{User: l.GetUser(), Thread: l.GetThread(), Agent: l.GetAgent(), Run: l.GetRun()}
}

// protoMessage converts one message, validating images.
func protoMessage(m *agentosv1.Message) (Message, error) {
	roles := map[agentosv1.Role]Role{
		agentosv1.Role_ROLE_SYSTEM:    RoleSystem,
		agentosv1.Role_ROLE_USER:      RoleUser,
		agentosv1.Role_ROLE_ASSISTANT: RoleAssistant,
	}
	role, ok := roles[m.GetRole()]
	if !ok {
		return Message{}, errors.New("role is required")
	}
	if len(m.GetContent()) == 0 {
		return Message{}, errors.New("content is required")
	}
	parts := make([]Part, 0, len(m.GetContent()))
	for _, part := range m.GetContent() {
		if image := part.GetImage(); image != nil {
			img, err := NewImage(image.GetMediaType(), image.GetData())
			if err != nil {
				return Message{}, err
			}
			parts = append(parts, Part{Image: img})
			continue
		}
		parts = append(parts, Part{Text: part.GetText()})
	}
	return Message{Role: role, Parts: parts}, nil
}

// finishReason converts a finish reason.
func finishReason(r FinishReason) agentosv1.FinishReason {
	switch r {
	case FinishStop:
		return agentosv1.FinishReason_FINISH_REASON_STOP
	case FinishLength:
		return agentosv1.FinishReason_FINISH_REASON_LENGTH
	case FinishContentFilter:
		return agentosv1.FinishReason_FINISH_REASON_CONTENT_FILTER
	}
	return agentosv1.FinishReason_FINISH_REASON_OTHER
}

// protoUsage converts token counts.
func protoUsage(u Usage) *agentosv1.Usage {
	return &agentosv1.Usage{
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	}
}

var grpcCodes = map[Code]codes.Code{
	CodeInvalidRequest:   codes.InvalidArgument,
	CodeModelNotFound:    codes.NotFound,
	CodeTimeout:          codes.DeadlineExceeded,
	CodeUnavailable:      codes.Unavailable,
	CodeRateLimited:      codes.ResourceExhausted,
	CodeAuthFailed:       codes.Unavailable,
	CodeUpstreamNotFound: codes.NotFound,
	CodeRejected:         codes.InvalidArgument,
	CodeBadResponse:      codes.Unavailable,
	CodeLimitExceeded:    codes.ResourceExhausted,
	CodeBusy:             codes.ResourceExhausted,
	CodeMemoryDown:       codes.Unavailable,
	CodeMemoryOff:        codes.FailedPrecondition,
	CodeActionsDown:      codes.Unavailable,
}

// toStatus maps an error to a gRPC status with the Nexalware AgentOS code in ErrorInfo.
func toStatus(err error) error {
	if errors.Is(err, context.Canceled) {
		return transport.Error(codes.Canceled, "client_disconnected", "client disconnected")
	}
	if e, ok := AsError(err); ok {
		code, known := grpcCodes[e.Code]
		if !known {
			code = codes.Internal
		}
		if e.ForDeveloper != "" {
			return transport.ErrorFor(code, string(e.Code), e.Error(), e.RetryAfter, e.ForDeveloper)
		}
		if e.RetryAfter > 0 {
			wait := e.RetryAfter.Round(time.Second)
			message := fmt.Sprintf("%s; try again in %s", e.Error(), max(wait, time.Second))
			return transport.ErrorRetry(code, string(e.Code), message, e.RetryAfter)
		}
		return transport.Error(code, string(e.Code), e.Error())
	}
	return transport.Error(codes.Internal, "internal_error", "internal error")
}
