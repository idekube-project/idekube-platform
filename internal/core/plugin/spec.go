// Package plugin is the host side of the plugin framework: extension points, builtin registration, and the call
// policy (deadlines, circuit breaker, read retries, long-lived streams, metrics, traces) that generated decorators
// apply to every plugin call.
package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"google.golang.org/grpc"
)

type Cardinality int

const (
	CardinalityOne Cardinality = iota + 1
	CardinalityMany
)

func (c Cardinality) String() string {
	switch c {
	case CardinalityOne:
		return "ONE"
	case CardinalityMany:
		return "MANY"
	}
	return fmt.Sprintf("Cardinality(%d)", int(c))
}

// ExtensionPointSpec is generated from the extension_point option of the extension point's proto service.
type ExtensionPointSpec struct {
	Name              string
	Cardinality       Cardinality
	DefaultTimeout    time.Duration
	InterfaceVersions []string
}

type MethodClass int

const (
	MethodUnary MethodClass = iota + 1
	// MethodBoundedStream has an overall deadline, counts toward the circuit breaker, and is never retried.
	MethodBoundedStream
	// MethodLongLivedStream has no overall deadline: it ends after its idle timeout without a message, bypasses the
	// circuit breaker, and is never retried.
	MethodLongLivedStream
)

// MethodSpec is generated from the method options of a plugin RPC.
type MethodSpec struct {
	// FullName is the gRPC method path, such as "/idekube.plugin.crypto.v1.KeyProvider/Decrypt".
	FullName          string
	Class             MethodClass
	IdempotentRead    bool
	DefaultDeadline   time.Duration
	IdleTimeout       time.Duration
	KeepaliveInterval time.Duration
}

// Binding is generated for each extension-point service. S is the gRPC server interface that plugins implement and
// T is the gRPC client interface that business code calls.
type Binding[S, T any] struct {
	// Local adapts a builtin implementation without serialization; streams are bridged through unbuffered channels.
	Local func(S) T
	// Remote is the gRPC client of an external plugin.
	Remote func(conn grpc.ClientConnInterface) T
	// Wrap returns a T whose every method runs through inv.
	Wrap func(inner T, inv *Invoker) T
}

// Builtin is a plugin compiled into the host process. New receives the configuration with every property that
// ConfigSchema marks x-idekube-secret removed; secrets reach the plugin only through per-call requests.
type Builtin[S any] struct {
	Name         string
	ConfigSchema []byte
	New          func(ctx context.Context, config json.RawMessage) (S, error)
}
