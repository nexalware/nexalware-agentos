// Command testdriver is a model driver for tests. It serves "echo", which repeats the last
// message, and "fail", which always reports an outage. The message "crash" makes it exit and
// "env" lists the variables it received. Its first argument, or else TESTDRIVER_LABEL, prefixes
// replies; TESTDRIVER_PROTOCOL and TESTDRIVER_KIND override its handshake.
package main

import (
	"context"
	"io"
	"net"
	"os"
	"slices"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	driverv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/driver/v1"
)

func main() {
	listener, err := net.Listen("unix", os.Getenv("NEXALWARE_DRIVER_SOCKET"))
	if err != nil {
		os.Exit(2)
	}
	server := grpc.NewServer()
	driverv1.RegisterDriverServiceServer(server, &driver{})
	label := os.Getenv("TESTDRIVER_LABEL")
	if len(os.Args) > 1 {
		label = os.Args[1]
	}
	driverv1.RegisterModelDriverServiceServer(server, &models{label: label})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	_ = server.Serve(listener)
}

// driver answers the handshake and health checks.
type driver struct {
	driverv1.UnimplementedDriverServiceServer
}

// Handshake reports protocol v1 and kind model unless overridden.
func (d *driver) Handshake(context.Context, *driverv1.HandshakeRequest) (*driverv1.HandshakeResponse, error) {
	protocol := os.Getenv("TESTDRIVER_PROTOCOL")
	if protocol == "" {
		protocol = "v1"
	}
	kind := driverv1.Kind_KIND_MODEL
	if os.Getenv("TESTDRIVER_KIND") == "unspecified" {
		kind = driverv1.Kind_KIND_UNSPECIFIED
	}
	return &driverv1.HandshakeResponse{ProtocolVersion: protocol, Kind: kind, Name: "testdriver", Version: "0.0.1"}, nil
}

// Health is always ready.
func (d *driver) Health(context.Context, *driverv1.HealthRequest) (*driverv1.HealthResponse, error) {
	return &driverv1.HealthResponse{Ready: true}, nil
}

// models serves the test models.
type models struct {
	driverv1.UnimplementedModelDriverServiceServer
	label string
}

// Describe lists echo and fail as standard models and ears for transcription.
func (m *models) Describe(context.Context, *driverv1.DescribeRequest) (*driverv1.DescribeResponse, error) {
	return &driverv1.DescribeResponse{
		ChatModels: []*driverv1.ChatModel{
			{Name: "echo", Tier: driverv1.Tier_TIER_STANDARD, ContextWindow: 8192},
			{Name: "fail", Tier: driverv1.Tier_TIER_STANDARD, ContextWindow: 8192},
		},
		TranscriptionModels: []*driverv1.AudioModel{{Name: "ears"}},
	}, nil
}

// Complete answers echo, fails fail, and exits on "crash".
func (m *models) Complete(_ context.Context, req *driverv1.CompleteRequest) (*driverv1.CompleteResponse, error) {
	text, err := m.reply(req)
	if err != nil {
		return nil, err
	}
	return &driverv1.CompleteResponse{
		Text:         text,
		FinishReason: driverv1.FinishReason_FINISH_REASON_STOP,
		Usage:        &driverv1.Usage{InputTokens: 3, OutputTokens: 2},
	}, nil
}

// StreamComplete sends the reply word by word, then the finished reply.
func (m *models) StreamComplete(req *driverv1.StreamCompleteRequest, stream grpc.ServerStreamingServer[driverv1.StreamCompleteResponse]) error {
	text, err := m.reply(req.GetRequest())
	if err != nil {
		return err
	}
	for i, word := range strings.Fields(text) {
		if i > 0 {
			word = " " + word
		}
		if err := stream.Send(&driverv1.StreamCompleteResponse{Event: &driverv1.StreamCompleteResponse_Text{Text: word}}); err != nil {
			return err
		}
	}
	done := &driverv1.CompleteResponse{FinishReason: driverv1.FinishReason_FINISH_REASON_STOP, Usage: &driverv1.Usage{OutputTokens: 2}}
	return stream.Send(&driverv1.StreamCompleteResponse{Event: &driverv1.StreamCompleteResponse_Done{Done: done}})
}

// Transcribe reports how many bytes it heard.
func (m *models) Transcribe(_ context.Context, req *driverv1.TranscribeRequest) (*driverv1.TranscribeResponse, error) {
	return &driverv1.TranscribeResponse{Text: m.label + "heard audio", Language: "en"}, nil
}

// reply builds the answer for a request.
func (m *models) reply(req *driverv1.CompleteRequest) (string, error) {
	if req.GetModel() == "fail" {
		return "", status.Error(codes.Unavailable, "fail is always down")
	}
	if req.GetModel() != "echo" {
		return "", status.Error(codes.NotFound, "no such model")
	}
	var last string
	for _, msg := range req.GetMessages() {
		for _, part := range msg.GetParts() {
			last = part.GetText()
		}
	}
	switch last {
	case "crash":
		os.Exit(3)
	case "env":
		var names []string
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			names = append(names, name)
		}
		slices.Sort(names)
		return strings.Join(names, ","), nil
	}
	return m.label + last, nil
}
