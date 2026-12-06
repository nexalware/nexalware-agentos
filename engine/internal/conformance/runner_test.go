package conformance

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/transport"
)

const runnerModeEnv = "NEXALWARE_CONFORMANCE_TEST_RUNNER"

// goRunner is a reference runner that speaks to the engine over raw gRPC. Its lies are
// mistakes an SDK could make, so tests can prove the suite catches them.
//
// Fields:
//
//	lies: "empty-fallback" sends an empty fallback list as no list; "no-cancel" stops
//	  reading a stream without cancelling it.
type goRunner struct {
	client agentosv1.EngineClient
	ctx    context.Context
	lies   map[string]bool
	ready  bool
}

// runGoRunner serves requests from stdin until it closes.
func runGoRunner(mode string) error {
	address := strings.TrimPrefix(os.Getenv("NEXALWARE_ENGINE_ADDRESS"), "tcp:")
	conn, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx := context.Background()
	if token := os.Getenv("NEXALWARE_ENGINE_TOKEN"); token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	r := &goRunner{client: agentosv1.NewEngineClient(conn), ctx: ctx, lies: map[string]bool{}}
	for _, lie := range strings.Split(mode, ",") {
		r.lies[lie] = true
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64<<10), maxReplyBytes)
	out := bufio.NewWriter(os.Stdout)
	for scanner.Scan() {
		var request struct {
			ID     int             `json:"id"`
			Action string          `json:"action"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return err
		}
		answer := map[string]any{"id": request.ID}
		result, err := r.handle(request.Action, request.Params)
		if err != nil {
			answer["error"] = codeOf(err)
		} else {
			answer["result"] = result
		}
		if err := json.NewEncoder(out).Encode(answer); err != nil {
			return err
		}
		out.Flush()
	}
	return scanner.Err()
}

// params is every parameter any action takes.
type params struct {
	Model    string `json:"model"`
	Messages []struct {
		Role string `json:"role"`
		Text string `json:"text"`
	} `json:"messages"`
	System            *string   `json:"system"`
	MaxTokens         *int32    `json:"max_tokens"`
	Temperature       *float64  `json:"temperature"`
	Stop              []string  `json:"stop"`
	FallbackModels    *[]string `json:"fallback_models"`
	AllowDowngrade    bool      `json:"allow_downgrade"`
	CancelAfterPieces int       `json:"cancel_after_pieces"`
	AudioBase64       string    `json:"audio_base64"`
	MediaType         string    `json:"media_type"`
	Language          string    `json:"language"`
	Text              string    `json:"text"`
	Voice             string    `json:"voice"`
	Format            string    `json:"format"`
}

// handle runs one action.
func (r *goRunner) handle(action string, raw json.RawMessage) (any, error) {
	if action == "describe" {
		return map[string]any{"sdk": "go-reference", "version": "0", "actions": []string{"chat", "stream", "list_models", "transcribe", "speak"}}, nil
	}
	var p params
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
	}
	if !r.ready {
		_, err := r.client.Hello(r.ctx, &agentosv1.HelloRequest{Sdk: "go-reference", ProtocolVersions: []string{transport.ProtocolVersion}})
		if err != nil {
			return nil, err
		}
		r.ready = true
	}
	switch action {
	case "chat":
		reply, err := r.client.Chat(r.ctx, r.chatRequest(p))
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"text": reply.Text, "model": reply.Model, "provider": reply.Provider,
			"finish_reason": finishReason(reply.FinishReason), "usage": usage(reply.Usage),
			"fallback": reply.Fallback, "downgraded": reply.Downgraded,
		}, nil
	case "stream":
		return r.stream(p)
	case "list_models":
		reply, err := r.client.ListModels(r.ctx, &agentosv1.ListModelsRequest{})
		if err != nil {
			return nil, err
		}
		var models []any
		for _, m := range reply.Models {
			models = append(models, map[string]any{"model": m.Model, "kind": m.Kind, "tier": m.Tier, "usable": m.Usable})
		}
		return map[string]any{"models": models}, nil
	case "transcribe":
		audio, err := base64.StdEncoding.DecodeString(p.AudioBase64)
		if err != nil {
			return nil, err
		}
		reply, err := r.client.Transcribe(r.ctx, &agentosv1.TranscribeRequest{Model: p.Model, Audio: audio, MediaType: p.MediaType, Language: p.Language})
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"text": reply.Text, "language": reply.Language, "duration_seconds": reply.DurationSeconds,
			"model": reply.Model, "provider": reply.Provider, "fallback": reply.Fallback,
		}, nil
	case "speak":
		reply, err := r.client.Speak(r.ctx, &agentosv1.SpeakRequest{Model: p.Model, Text: p.Text, Voice: p.Voice, Format: p.Format})
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"audio_base64": base64.StdEncoding.EncodeToString(reply.Audio), "media_type": reply.MediaType,
			"voice": reply.Voice, "model": reply.Model, "provider": reply.Provider, "fallback": reply.Fallback,
		}, nil
	}
	return nil, errUnsupported
}

// stream reads a streamed reply, cancelling after the pieces asked for.
func (r *goRunner) stream(p params) (any, error) {
	ctx, cancel := r.ctx, context.CancelFunc(func() {})
	if !r.lies["no-cancel"] {
		ctx, cancel = context.WithCancel(r.ctx)
		defer cancel()
	}
	events, err := r.client.StreamChat(ctx, r.chatRequest(p))
	if err != nil {
		return nil, err
	}
	result := map[string]any{"pieces": []string{}, "finish_reason": nil, "usage": nil, "cancelled": false}
	var pieces []string
	for {
		event, err := events.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch e := event.Event.(type) {
		case *agentosv1.ChatEvent_Started:
			result["model"], result["provider"] = e.Started.Model, e.Started.Provider
			result["fallback"], result["downgraded"] = e.Started.Fallback, e.Started.Downgraded
		case *agentosv1.ChatEvent_Text:
			pieces = append(pieces, e.Text.Text)
		case *agentosv1.ChatEvent_Completed:
			result["finish_reason"] = finishReason(e.Completed.FinishReason)
			result["usage"] = usage(e.Completed.Usage)
		}
		if p.CancelAfterPieces > 0 && len(pieces) >= p.CancelAfterPieces {
			cancel()
			result["cancelled"] = true
			break
		}
	}
	result["pieces"], result["text"] = pieces, strings.Join(pieces, "")
	return result, nil
}

// chatRequest builds a ChatRequest from runner params.
func (r *goRunner) chatRequest(p params) *agentosv1.ChatRequest {
	roles := map[string]agentosv1.Role{"system": agentosv1.Role_ROLE_SYSTEM, "user": agentosv1.Role_ROLE_USER, "assistant": agentosv1.Role_ROLE_ASSISTANT}
	request := &agentosv1.ChatRequest{Model: p.Model, MaxTokens: p.MaxTokens, Temperature: p.Temperature, Stop: p.Stop, AllowDowngrade: p.AllowDowngrade}
	text := func(role agentosv1.Role, s string) *agentosv1.Message {
		return &agentosv1.Message{Role: role, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: s}}}}
	}
	if p.System != nil {
		request.Messages = append(request.Messages, text(agentosv1.Role_ROLE_SYSTEM, *p.System))
	}
	for _, m := range p.Messages {
		request.Messages = append(request.Messages, text(roles[m.Role], m.Text))
	}
	if p.FallbackModels != nil && !(r.lies["empty-fallback"] && len(*p.FallbackModels) == 0) {
		request.FallbackModels = &agentosv1.FallbackModels{Models: *p.FallbackModels}
	}
	return request
}

var errUnsupported = errors.New("unsupported_action")

// codeOf turns a call error into the runner's error object.
func codeOf(err error) map[string]string {
	if errors.Is(err, errUnsupported) {
		return map[string]string{"code": "unsupported_action", "message": "not implemented"}
	}
	st, ok := status.FromError(err)
	if !ok {
		return map[string]string{"code": "engine_error", "message": err.Error()}
	}
	for _, detail := range st.Details() {
		if info, isInfo := detail.(*errdetails.ErrorInfo); isInfo && info.Reason != "" {
			return map[string]string{"code": info.Reason, "message": st.Message()}
		}
	}
	if st.Code() == codes.Unavailable {
		return map[string]string{"code": "engine_unavailable", "message": st.Message()}
	}
	return map[string]string{"code": "engine_error", "message": fmt.Sprint(st.Message())}
}

// finishReason names a finish reason as the runner protocol does.
func finishReason(f agentosv1.FinishReason) any {
	switch f {
	case agentosv1.FinishReason_FINISH_REASON_STOP:
		return "stop"
	case agentosv1.FinishReason_FINISH_REASON_LENGTH:
		return "length"
	case agentosv1.FinishReason_FINISH_REASON_CONTENT_FILTER:
		return "content_filter"
	case agentosv1.FinishReason_FINISH_REASON_OTHER:
		return "other"
	}
	return nil
}

// usage renders token counts as the runner protocol does.
func usage(u *agentosv1.Usage) any {
	if u == nil {
		return nil
	}
	return map[string]any{
		"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
		"cache_read_tokens": u.CacheReadTokens, "cache_write_tokens": u.CacheWriteTokens,
	}
}
