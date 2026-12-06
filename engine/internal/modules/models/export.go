package models

import (
	"fmt"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

// FromProto converts and validates one protocol message, for other modules.
func FromProto(m *agentosv1.Message) (Message, error) {
	return protoMessage(m)
}

// ToStatus maps an error to a gRPC status with its stable code, for other modules.
func ToStatus(err error) error {
	return toStatus(err)
}

// ProtoUsage converts token counts, for other modules.
func ProtoUsage(u Usage) *agentosv1.Usage {
	return protoUsage(u)
}

// Fail returns an error with a stable code and a message fit for the developer.
func Fail(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}
