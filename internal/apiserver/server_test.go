package apiserver_test

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1/apitestv1connect"
	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

// The middleware's policy table is fixed at startup; misconfigurations fail New instead of a request.
func TestNewRejectsMisconfiguration(t *testing.T) {
	exampleService := apitestv1.File_idekube_apitest_v1_example_proto.Services().ByName("ExampleService")
	tests := map[string]func(e *env) []apiserver.Service{
		"missing auditor": func(e *env) []apiserver.Service {
			e.deps.Auditor = nil
			return e.services()
		},
		"missing transaction runner": func(e *env) []apiserver.Service {
			e.deps.TxRunner = nil
			return e.services()
		},
		"invalid trusted proxy": func(e *env) []apiserver.Service {
			e.config.TrustedProxies = []netip.Prefix{{}}
			return e.services()
		},
		"no trusted proxy header family": func(e *env) []apiserver.Service {
			e.config.TrustedProxyHeader = 0
			return e.services()
		},
		"method without audit action": func(e *env) []apiserver.Service {
			e.deps.AuditAction = nil
			return e.services()
		},
		"resolver for an unknown method": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"DeleteExample": apiserver.StoredResource("example", "example_id", lookupExample)}
			return e.services()
		},
		"stored resource naming a missing field": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": apiserver.StoredResource("example", "example_key", lookupExample)}
			return e.services()
		},
		"stored resource without a lookup": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": apiserver.StoredResource("example", "example_id", nil)}
			return e.services()
		},
		"team resource naming a missing field": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"CreateExampleToken": apiserver.TeamResource("example", "owner_team")}
			return e.services()
		},
		"team resource on an existing resource": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": apiserver.TeamResource("example", "team_id")}
			return e.services()
		},
		"unchecked resource resolver": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": uncheckedResource{}}
			return e.services()
		},
		"service registered twice": func(e *env) []apiserver.Service {
			return append(e.services(), e.services()[0])
		},
		"handler without its descriptor": func(e *env) []apiserver.Service {
			services := e.services()
			services[1].Register = services[0].Register
			return services[1:]
		},
		"descriptor without its handler": func(e *env) []apiserver.Service {
			return []apiserver.Service{{Descriptor: exampleService, Register: func(*connect.Server) {}}}
		},
		"plugin service": func(e *env) []apiserver.Service {
			return []apiserver.Service{{
				Descriptor: cryptov1.File_idekube_plugin_crypto_v1_keyprovider_proto.Services().Get(0),
				Register:   func(*connect.Server) {},
			}}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			services := mutate(e)
			if _, err := apiserver.New(e.config, e.deps, services...); err == nil {
				t.Error("New accepted the misconfiguration")
			}
		})
	}
}

type uncheckedResource struct{}

func (uncheckedResource) ResolveResource(context.Context, proto.Message) (apiserver.Resource, error) {
	return apiserver.Resource{Type: "example", TeamID: teamA}, nil
}

// AC-TEN-025 (1), INV-TEN-008: a client's Team only scopes creation and listing; existing resources use stored ownership.
func TestTeamResourceRegistration(t *testing.T) {
	for _, test := range []struct {
		name    string
		allowed bool
	}{
		{"CreateExample", true},
		{"ListExamples", true},
		{"GetExample", false},
		{"UpdateExample", false},
		{"DeleteExample", false},
		{"StartExample", false},
		{"GetMyExample", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEnv(t)
			service := dynamicService(t, dynamicMethod{name: test.name, permission: "example.read", readOnly: true})
			service.Resources = map[protoreflect.Name]apiserver.ResourceResolver{protoreflect.Name(test.name): apiserver.TeamResource("example", "example_id")}
			_, err := apiserver.New(e.config, e.deps, service)
			if (err == nil) != test.allowed {
				t.Fatalf("New(%s) = %v, want accepted %v", test.name, err, test.allowed)
			}
		})
	}
}

// A streaming method has no transaction and no audit event, so only reads may stream.
func TestStreamingMethodsMustBeReads(t *testing.T) {
	for _, method := range []dynamicMethod{
		{name: "UploadExamples", permission: "example.update", clientStreaming: true},
		{name: "WatchExamples", permission: "example.read", serverStreaming: true},
		{name: "SyncExamples", permission: "example.update", clientStreaming: true, serverStreaming: true},
	} {
		for _, readOnly := range []bool{false, true} {
			method.readOnly = readOnly
			t.Run(fmt.Sprintf("%s read-only %v", method.name, readOnly), func(t *testing.T) {
				e := newEnv(t)
				_, err := apiserver.New(e.config, e.deps, append(e.services(), dynamicService(t, method))...)
				switch {
				case readOnly && err != nil:
					t.Fatalf("New rejected a streaming read: %v", err)
				case !readOnly && (err == nil || !strings.Contains(err.Error(), "NO_SIDE_EFFECTS")):
					t.Fatalf("New = %v, want the streaming write rejected", err)
				}
			})
		}
	}
}

func TestNewAcceptsAnnotatedActionsWithoutDeriver(t *testing.T) {
	e := newEnv(t)
	e.deps.AuditAction = nil
	agent := apitestv1.File_idekube_apitest_v1_example_proto.Services().ByName("ExampleAgentService")
	service := apiserver.Service{Descriptor: agent, Register: func(s *connect.Server) {
		apitestv1connect.RegisterExampleAgentServiceHandler(s, &agentHandler{runner: e.runner})
	}}
	if _, err := apiserver.New(e.config, e.deps, service); err != nil {
		t.Fatalf("New: %v", err)
	}
}
