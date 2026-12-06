package driverkit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
)

// SocketEnv names the variable holding the socket a driver must listen on.
const SocketEnv = "NEXALWARE_DRIVER_SOCKET"

const (
	maxMessageBytes = 64 << 20
	maxReason       = 256
	readyTimeout    = 2 * time.Second
)

// Main serves a model driver and exits when the engine stops it; it is the whole of a driver's main.
func Main(info Info, d ModelDriver) {
	if err := ServeModels(context.Background(), info, d); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// ServeModels serves a model driver on the engine's socket until the engine stops it.
func ServeModels(ctx context.Context, info Info, d ModelDriver) error {
	return onEngineSocket(ctx, func(ctx context.Context, listener net.Listener) error {
		return Serve(ctx, listener, info, d)
	})
}

// onEngineSocket listens on the socket the engine named and serves until the engine stops the driver,
// by a signal or by closing its standard input.
func onEngineSocket(ctx context.Context, serve func(ctx context.Context, listener net.Listener) error) error {
	socket := os.Getenv(SocketEnv)
	if socket == "" {
		return errors.New("start this driver from the Nexalware AgentOS engine, which sets " + SocketEnv +
			"; to check it, run: nexalware agentos driver test -- <this program>")
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", SocketEnv, err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	return serve(ctx, listener)
}

// Serve answers the driver protocol for a model driver on listener until ctx ends; tests use it with
// their own listener.
func Serve(ctx context.Context, listener net.Listener, info Info, d ModelDriver) error {
	return serveKind(ctx, listener, &driverServer{info: info, kind: driverv1.Kind_KIND_MODEL, driver: d}, func(server *grpc.Server) {
		driverv1.RegisterModelDriverServiceServer(server, &modelServer{driver: d})
	})
}

// serveKind serves the handshake, health checks and one kind's calls on listener until ctx ends.
func serveKind(ctx context.Context, listener net.Listener, base *driverServer, register func(*grpc.Server)) error {
	server := grpc.NewServer(grpc.MaxRecvMsgSize(maxMessageBytes), grpc.MaxSendMsgSize(maxMessageBytes))
	driverv1.RegisterDriverServiceServer(server, base)
	register(server)
	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()
	if err := server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return err
	}
	return nil
}

// driverServer answers the handshake and health checks.
//
// Fields:
//
//	kind: What the driver provides.
//	driver: The driver, asked whether it is ready when it is a HealthChecker.
type driverServer struct {
	driverv1.UnimplementedDriverServiceServer
	info   Info
	kind   driverv1.Kind
	driver any
}

// Handshake agrees on protocol v1 and reports the driver's kind.
func (s *driverServer) Handshake(_ context.Context, req *driverv1.HandshakeRequest) (*driverv1.HandshakeResponse, error) {
	if !slices.Contains(req.GetProtocolVersions(), ProtocolVersion) {
		return nil, status.Errorf(codes.FailedPrecondition, "this driver speaks driver protocol %s", ProtocolVersion)
	}
	return &driverv1.HandshakeResponse{
		ProtocolVersion: ProtocolVersion,
		Kind:            s.kind,
		Name:            s.info.Name,
		Version:         s.info.Version,
	}, nil
}

// Health asks the driver's Ready method, when it has one.
func (s *driverServer) Health(ctx context.Context, _ *driverv1.HealthRequest) (*driverv1.HealthResponse, error) {
	checker, ok := s.driver.(HealthChecker)
	if !ok {
		return &driverv1.HealthResponse{Ready: true}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if err := checker.Ready(ctx); err != nil {
		reason := "not ready"
		if e, ok := asError(err); ok {
			reason = bounded(e.Message, maxReason)
		}
		return &driverv1.HealthResponse{Ready: false, Reason: reason}, nil
	}
	return &driverv1.HealthResponse{Ready: true}, nil
}

// modelServer serves the model calls, refusing models the driver did not list.
type modelServer struct {
	driverv1.UnimplementedModelDriverServiceServer
	driver ModelDriver

	mu     sync.Mutex
	listed *Models
}

// Describe lists the driver's models and remembers them for checking requests.
func (s *modelServer) Describe(ctx context.Context, _ *driverv1.DescribeRequest) (*driverv1.DescribeResponse, error) {
	models, err := s.driver.Models(ctx)
	if err != nil {
		return nil, toStatus(ctx, nil, err)
	}
	s.mu.Lock()
	s.listed = &models
	s.mu.Unlock()
	return toDescribe(models), nil
}

// lists reports whether the driver listed a model, asking for its models if it has not yet.
func (s *modelServer) lists(ctx context.Context, name string, of func(Models) []string) error {
	s.mu.Lock()
	listed := s.listed
	s.mu.Unlock()
	if listed == nil {
		models, err := s.driver.Models(ctx)
		if err != nil {
			return toStatus(ctx, nil, err)
		}
		s.mu.Lock()
		s.listed = &models
		s.mu.Unlock()
		listed = &models
	}
	if !slices.Contains(of(*listed), name) {
		return status.Errorf(codes.NotFound, "this driver has no model %q", bounded(name, 128))
	}
	return nil
}

// Complete runs one completion.
func (s *modelServer) Complete(ctx context.Context, req *driverv1.CompleteRequest) (*driverv1.CompleteResponse, error) {
	if err := s.lists(ctx, req.GetModel(), chatNames); err != nil {
		return nil, err
	}
	reply, err := s.driver.Complete(ctx, fromRequest(req))
	if err != nil {
		return nil, toStatus(ctx, ctx, err)
	}
	return toReply(reply), nil
}

// StreamComplete streams one completion.
func (s *modelServer) StreamComplete(req *driverv1.StreamCompleteRequest, stream grpc.ServerStreamingServer[driverv1.StreamCompleteResponse]) error {
	ctx := stream.Context()
	if err := s.lists(ctx, req.GetRequest().GetModel(), chatNames); err != nil {
		return err
	}
	in := fromRequest(req.GetRequest())
	var reply Reply
	var err error
	if streamer, ok := s.driver.(Streamer); ok {
		reply, err = streamer.Stream(ctx, in, func(text string) error {
			if text == "" {
				return nil
			}
			return stream.Send(&driverv1.StreamCompleteResponse{Event: &driverv1.StreamCompleteResponse_Text{Text: text}})
		})
	} else {
		reply, err = s.driver.Complete(ctx, in)
		if err == nil && reply.Text != "" {
			err = stream.Send(&driverv1.StreamCompleteResponse{Event: &driverv1.StreamCompleteResponse_Text{Text: reply.Text}})
		}
	}
	if err != nil {
		return toStatus(ctx, ctx, err)
	}
	reply.Text = ""
	return stream.Send(&driverv1.StreamCompleteResponse{Event: &driverv1.StreamCompleteResponse_Done{Done: toReply(reply)}})
}

// Transcribe turns a recording into text, when the driver can.
func (s *modelServer) Transcribe(ctx context.Context, req *driverv1.TranscribeRequest) (*driverv1.TranscribeResponse, error) {
	t, ok := s.driver.(Transcriber)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "this driver does not transcribe")
	}
	if err := s.lists(ctx, req.GetModel(), transcriptionNames); err != nil {
		return nil, err
	}
	out, err := t.Transcribe(ctx, TranscribeRequest{
		Model: req.GetModel(), MediaType: req.GetMediaType(), Audio: req.GetAudio(), Language: req.GetLanguage(),
	})
	if err != nil {
		return nil, toStatus(ctx, ctx, err)
	}
	return &driverv1.TranscribeResponse{Text: out.Text, Language: out.Language, DurationSeconds: out.DurationSeconds}, nil
}

// Synthesize turns text into speech, when the driver can.
func (s *modelServer) Synthesize(ctx context.Context, req *driverv1.SynthesizeRequest) (*driverv1.SynthesizeResponse, error) {
	sy, ok := s.driver.(Synthesizer)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "this driver does not synthesize speech")
	}
	if err := s.lists(ctx, req.GetModel(), speechNames); err != nil {
		return nil, err
	}
	out, err := sy.Synthesize(ctx, SpeechRequest{Model: req.GetModel(), Text: req.GetText(), Voice: req.GetVoice(), Format: req.GetFormat()})
	if err != nil {
		return nil, toStatus(ctx, ctx, err)
	}
	return &driverv1.SynthesizeResponse{Audio: out.Audio, MediaType: out.MediaType}, nil
}

// toStatus maps an error to the gRPC status the engine expects.
func toStatus(ctx, call context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return status.Error(codes.DeadlineExceeded, "the model timed out")
	}
	e, ok := asError(err)
	if !ok {
		return status.Error(codes.Unavailable, "driver call failed")
	}
	message := bounded(e.Message, maxReason)
	switch e.Kind {
	case KindRejected:
		return status.Error(codes.InvalidArgument, message)
	case KindAuthFailed:
		return status.Error(codes.Unauthenticated, message)
	case KindNotFound:
		return status.Error(codes.NotFound, message)
	case KindTimeout:
		return status.Error(codes.DeadlineExceeded, message)
	case KindRateLimited:
		if e.RetryAfter > 0 && call != nil {
			seconds := max(int(e.RetryAfter.Round(time.Second)/time.Second), 1)
			_ = grpc.SetTrailer(call, metadata.Pairs("retry-after", strconv.Itoa(seconds)))
		}
		return status.Error(codes.ResourceExhausted, message)
	}
	return status.Error(codes.Unavailable, message)
}

// bounded cuts s to at most limit bytes without splitting a character.
func bounded(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "")
}
