package apiserver_test

import (
	"net/netip"
	"testing"

	"connectrpc.com/connect/v2"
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
		"method without audit action": func(e *env) []apiserver.Service {
			e.deps.AuditAction = nil
			return e.services()
		},
		"resolver for an unknown method": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"DeleteExample": apiserver.FieldResource("example", "example_id", "")}
			return e.services()
		},
		"field resource naming a missing field": func(e *env) []apiserver.Service {
			e.resources = map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": apiserver.FieldResource("example", "example_id", "owner_team")}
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
