package drivercheck

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc/codes"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
)

// checkIdentity requires a name and version in the handshake, for the engine's logs and status.
func checkIdentity(ctx context.Context, s *session) error {
	res, err := driverv1.NewDriverServiceClient(s.conn).Handshake(ctx,
		&driverv1.HandshakeRequest{ProtocolVersions: []string{driverhost.ProtocolVersion}})
	switch {
	case err != nil:
		return fmt.Errorf("handshake failed: %v", err)
	case strings.TrimSpace(res.GetName()) == "":
		return errors.New("the handshake has no name; report the driver's own name, e.g. \"acme-llm\"")
	case strings.TrimSpace(res.GetVersion()) == "":
		return errors.New("the handshake has no version; report the driver's own version, e.g. \"1.0.0\"")
	}
	return nil
}

// checkOtherProtocol requires a driver to refuse a protocol version it does not speak.
func checkOtherProtocol(ctx context.Context, s *session) error {
	res, err := driverv1.NewDriverServiceClient(s.conn).Handshake(ctx,
		&driverv1.HandshakeRequest{ProtocolVersions: []string{"v0-driver-test"}})
	if err == nil {
		return fmt.Errorf("the driver accepted protocol \"v0-driver-test\" and answered %q; it must refuse versions it does not speak",
			res.GetProtocolVersion())
	}
	return nil
}

// checkHealth requires the driver to report ready once started.
func checkHealth(ctx context.Context, s *session) error {
	res, err := driverv1.NewDriverServiceClient(s.conn).Health(ctx, &driverv1.HealthRequest{})
	switch {
	case err != nil:
		return fmt.Errorf("health check failed: %v", err)
	case !res.GetReady():
		return fmt.Errorf("the driver says it is not ready: %s", orText(res.GetReason(), "no reason given"))
	}
	return nil
}

// checkDescribe requires at least one valid, uniquely named model, and picks the chat model to call.
func checkDescribe(ctx context.Context, s *session) error {
	res, err := driverv1.NewModelDriverServiceClient(s.conn).Describe(ctx, &driverv1.DescribeRequest{})
	if err != nil {
		return fmt.Errorf("describe failed: %v", err)
	}
	s.describe = res
	if len(res.GetChatModels())+len(res.GetTranscriptionModels())+len(res.GetSpeechModels()) == 0 {
		return errors.New("the driver lists no models")
	}
	var problems []string
	seen := map[string]bool{}
	name := func(kind, n string) {
		key := kind + "/" + n
		switch {
		case !modelNamePattern.MatchString(n):
			problems = append(problems, fmt.Sprintf("%s model %q: names are 1-128 letters, digits or . _ : / -", kind, n))
		case seen[key]:
			problems = append(problems, fmt.Sprintf("%s model %q is listed twice", kind, n))
		}
		seen[key] = true
	}
	for _, m := range res.GetChatModels() {
		name("chat", m.GetName())
		if m.GetContextWindow() < 1 {
			problems = append(problems, fmt.Sprintf("chat model %q needs a positive context window", m.GetName()))
		}
		if m.GetMinImageSide() < 0 || m.GetMaxOutputTokens() < 0 {
			problems = append(problems, fmt.Sprintf("chat model %q has a negative limit", m.GetName()))
		}
	}
	for _, m := range res.GetTranscriptionModels() {
		name("transcription", m.GetName())
		if len(m.GetVoices())+len(m.GetFormats()) > 0 {
			problems = append(problems, fmt.Sprintf("transcription model %q must not list voices or formats", m.GetName()))
		}
	}
	for _, m := range res.GetSpeechModels() {
		name("speech", m.GetName())
		if len(m.GetVoices()) == 0 || len(m.GetFormats()) == 0 {
			problems = append(problems, fmt.Sprintf("speech model %q needs at least one voice and one format", m.GetName()))
		}
		for _, f := range m.GetFormats() {
			if !speechFormatKnown(f) {
				problems = append(problems, fmt.Sprintf("speech model %q has format %q; use wav, mp3, flac or ogg", m.GetName(), f))
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	s.model = s.opts.Model
	if s.model == "" && len(res.GetChatModels()) > 0 {
		s.model = res.GetChatModels()[0].GetName()
	}
	if s.model != "" && !slices.ContainsFunc(res.GetChatModels(), func(m *driverv1.ChatModel) bool { return m.GetName() == s.model }) {
		return fmt.Errorf("-model %q is not one of the driver's chat models", s.model)
	}
	return nil
}

// chatRequest is the small request every chat check sends.
func (s *session) chatRequest() *driverv1.CompleteRequest {
	text := func(role driverv1.Role, t string) *driverv1.Message {
		return &driverv1.Message{Role: role, Parts: []*driverv1.Part{{Content: &driverv1.Part_Text{Text: t}}}}
	}
	return &driverv1.CompleteRequest{
		Model:     s.model,
		Messages:  []*driverv1.Message{text(driverv1.Role_ROLE_SYSTEM, "Answer in one short sentence."), text(driverv1.Role_ROLE_USER, "Say hello.")},
		MaxTokens: new(int32(32)),
	}
}

// needChat skips a check when the driver has no chat model to call.
func (s *session) needChat() error {
	if s.model == "" {
		return skipError{"the driver lists no chat models"}
	}
	return nil
}

// checkComplete requires a reply with text, a finish reason and sensible usage.
func checkComplete(ctx context.Context, s *session) error {
	if err := s.needChat(); err != nil {
		return err
	}
	res, err := driverv1.NewModelDriverServiceClient(s.conn).Complete(ctx, s.chatRequest())
	if err != nil {
		return fmt.Errorf("complete failed: %v", err)
	}
	return checkReply(res, res.GetText())
}

// checkReply checks a finished reply and the text it produced.
func checkReply(res *driverv1.CompleteResponse, text string) error {
	u := res.GetUsage()
	switch {
	case strings.TrimSpace(text) == "":
		return errors.New("the reply has no text")
	case res.GetFinishReason() == driverv1.FinishReason_FINISH_REASON_UNSPECIFIED:
		return errors.New("the reply has no finish reason; use stop, length, content_filter or other")
	case u.GetInputTokens() < 0 || u.GetOutputTokens() < 0 || u.GetCacheReadTokens() < 0 || u.GetCacheWriteTokens() < 0:
		return errors.New("the reply has negative token counts")
	}
	return nil
}

// checkStream requires text pieces followed by exactly one finished reply, as the last message.
func checkStream(ctx context.Context, s *session) error {
	if err := s.needChat(); err != nil {
		return err
	}
	stream, err := driverv1.NewModelDriverServiceClient(s.conn).StreamComplete(ctx,
		&driverv1.StreamCompleteRequest{Request: s.chatRequest()})
	if err != nil {
		return fmt.Errorf("stream failed: %v", err)
	}
	var text strings.Builder
	var done *driverv1.CompleteResponse
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("stream failed: %v", err)
		}
		if done != nil {
			return errors.New("the stream sent more after its finished reply; the finished reply must be last")
		}
		switch ev := msg.GetEvent().(type) {
		case *driverv1.StreamCompleteResponse_Text:
			text.WriteString(ev.Text)
		case *driverv1.StreamCompleteResponse_Done:
			done = ev.Done
		default:
			return errors.New("the stream sent an empty message")
		}
	}
	if done == nil {
		return errors.New("the stream ended without a finished reply")
	}
	return checkReply(done, text.String()+done.GetText())
}

// checkUnknownModel requires NOT_FOUND for a model the driver did not list, so the engine falls back.
func checkUnknownModel(ctx context.Context, s *session) error {
	req := s.chatRequest()
	req.Model = "no-such-model-for-driver-test"
	_, err := driverv1.NewModelDriverServiceClient(s.conn).Complete(ctx, req)
	switch {
	case err == nil:
		return errors.New("the driver answered for a model it does not list; it must return NOT_FOUND")
	case codeOf(err) != codes.NotFound:
		return fmt.Errorf("the driver returned %s for an unknown model; it must return NOT_FOUND", codeOf(err))
	}
	return nil
}

// checkCancel requires the driver to stay healthy after a caller abandons a stream.
func checkCancel(ctx context.Context, s *session) error {
	if err := s.needChat(); err != nil {
		return err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := driverv1.NewModelDriverServiceClient(s.conn).StreamComplete(streamCtx,
		&driverv1.StreamCompleteRequest{Request: s.chatRequest()})
	if err == nil {
		_, _ = stream.Recv()
	}
	cancel()
	time.Sleep(100 * time.Millisecond)
	return checkHealth(ctx, s)
}

// checkTranscribe requires a listed transcription model to accept a short recording.
func checkTranscribe(ctx context.Context, s *session) error {
	models := s.describe.GetTranscriptionModels()
	if len(models) == 0 {
		return skipError{"the driver lists no transcription models"}
	}
	_, err := driverv1.NewModelDriverServiceClient(s.conn).Transcribe(ctx, &driverv1.TranscribeRequest{
		Model: models[0].GetName(), MediaType: "audio/wav", Audio: silence(), Language: "en",
	})
	if err != nil {
		return fmt.Errorf("transcribe failed: %v", err)
	}
	return nil
}

// checkSynthesize requires a listed speech model to return audio in its first voice and format.
func checkSynthesize(ctx context.Context, s *session) error {
	models := s.describe.GetSpeechModels()
	if len(models) == 0 {
		return skipError{"the driver lists no speech models"}
	}
	m := models[0]
	res, err := driverv1.NewModelDriverServiceClient(s.conn).Synthesize(ctx, &driverv1.SynthesizeRequest{
		Model: m.GetName(), Text: "Hello.", Voice: m.GetVoices()[0], Format: m.GetFormats()[0],
	})
	switch {
	case err != nil:
		return fmt.Errorf("synthesize failed: %v", err)
	case len(res.GetAudio()) == 0:
		return errors.New("synthesize returned no audio")
	}
	return nil
}

// checkStaysUp requires the driver not to have crashed or been restarted during the checks.
func checkStaysUp(_ context.Context, s *session) error {
	st := s.driver.Status()
	if st.State != driverhost.Ready || st.Restarts > 0 {
		return fmt.Errorf("the driver stopped during the checks: %s", orText(st.Reason, string(st.State)))
	}
	return nil
}

// checkExitsOnClose requires the driver to exit when its input closes.
func checkExitsOnClose(ctx context.Context, opts Options) error {
	dir, err := os.MkdirTemp("", "nxd-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "driver.sock")
	cmd := exec.CommandContext(ctx, opts.Command[0], opts.Command[1:]...)
	cmd.Dir = opts.Dir
	for name, value := range opts.Secrets {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Env = append(cmd.Env, driverhost.SocketEnv+"="+socket)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start the driver: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-exited
	}()
	deadline := time.Now().Add(startLimit)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		select {
		case <-exited:
			return errors.New("the driver exited before listening on its socket")
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return errors.New("the driver never listened on its socket")
		}
	}
	stdin.Close()
	select {
	case <-exited:
		return nil
	case <-time.After(exitLimit):
		return fmt.Errorf("the driver kept running %s after its standard input closed; exit when it closes", exitLimit)
	}
}

// silence returns a quarter of a second of silent 16 kHz mono WAV audio.
func silence() []byte {
	const rate, samples = 16000, 4000
	data := make([]byte, samples*2)
	header := make([]byte, 44)
	copy(header[0:], "RIFF")
	binary.LittleEndian.PutUint32(header[4:], uint32(36+len(data)))
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], rate)
	binary.LittleEndian.PutUint32(header[28:], rate*2)
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], uint32(len(data)))
	return append(header, data...)
}
