// Package transport carries the AgentOS protocol: the listening socket, the engine
// token and the error format every module returns.
package transport

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/types/known/durationpb"
)

// ProtocolVersion is the protocol this engine speaks.
const ProtocolVersion = "v1"

// ErrorDomain is the domain of every Nexalware AgentOS ErrorInfo.
const ErrorDomain = "nexalware.com"

// MaxMessageBytes is the largest message the engine accepts.
const MaxMessageBytes = 64 << 20

const maxSocketPath = 103

// Error builds a gRPC status carrying a Nexalware AgentOS error code in ErrorInfo.Reason.
func Error(code codes.Code, reason, message string) error {
	st := status.New(code, message)
	if withInfo, err := st.WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: ErrorDomain}); err == nil {
		return withInfo.Err()
	}
	return st.Err()
}

// ErrorRetry builds an Error that also tells the caller how long to wait before retrying.
func ErrorRetry(code codes.Code, reason, message string, after time.Duration) error {
	st := status.New(code, message)
	info := &errdetails.ErrorInfo{Reason: reason, Domain: ErrorDomain}
	retry := &errdetails.RetryInfo{RetryDelay: durationpb.New(after)}
	if withInfo, err := st.WithDetails(info, retry); err == nil {
		return withInfo.Err()
	}
	return st.Err()
}

// ErrorFor builds an Error whose message is for the person, with details for the developer in ErrorInfo metadata.
func ErrorFor(code codes.Code, reason, message string, after time.Duration, forDeveloper string) error {
	st := status.New(code, message)
	details := []protoadapt.MessageV1{&errdetails.ErrorInfo{Reason: reason, Domain: ErrorDomain,
		Metadata: map[string]string{"for_developer": forDeveloper}}}
	if after > 0 {
		details = append(details, &errdetails.RetryInfo{RetryDelay: durationpb.New(after)})
	}
	if withInfo, err := st.WithDetails(details...); err == nil {
		return withInfo.Err()
	}
	return st.Err()
}

// TokenAuth returns interceptors that require the engine token, when one is set.
func TokenAuth(token string) (grpc.UnaryServerInterceptor, grpc.StreamServerInterceptor) {
	check := func(ctx context.Context) error {
		if token == "" {
			return nil
		}
		md, _ := metadata.FromIncomingContext(ctx)
		for _, value := range md.Get("authorization") {
			given, ok := strings.CutPrefix(value, "Bearer ")
			if ok && subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1 {
				return nil
			}
		}
		return Error(codes.Unauthenticated, "unauthorized", "missing or invalid engine token")
	}
	unary := func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if err := check(ctx); err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
	stream := func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
		if err := check(ss.Context()); err != nil {
			return err
		}
		return next(srv, ss)
	}
	return unary, stream
}

// Listen opens "unix:<path>" (creating its directory, owner-only) or "tcp:<host>:<port>".
func Listen(address string) (net.Listener, error) {
	network, target, _ := strings.Cut(address, ":")
	if network != "unix" {
		return net.Listen("tcp", target)
	}
	if len(target) > maxSocketPath {
		return nil, fmt.Errorf("socket path %q is %d bytes; Unix sockets allow at most %d. "+
			"Use a shorter or relative path, or listen on tcp:127.0.0.1:<port>", target, len(target), maxSocketPath)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return nil, err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", target)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(target, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}
