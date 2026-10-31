// Package apitest holds a test-only example service for exercising the API transport and middleware chain.
package apitest

import (
	"context"

	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1/apitestv1connect"
)

var _ apitestv1connect.ExampleServiceHandler = (*ExampleServer)(nil)

// ExampleServer echoes requests back as examples, or fails every RPC with its configured error.
type ExampleServer struct {
	err error
}

func NewExampleServer() *ExampleServer {
	return &ExampleServer{}
}

func NewFailingExampleServer(err error) *ExampleServer {
	return &ExampleServer{err: err}
}

func (s *ExampleServer) GetExample(_ context.Context, req *apitestv1.GetExampleRequest) (*apitestv1.GetExampleResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &apitestv1.GetExampleResponse{Example: &apitestv1.Example{Id: req.GetExampleId(), DisplayName: req.GetExampleId()}}, nil
}

func (s *ExampleServer) UpdateExample(_ context.Context, req *apitestv1.UpdateExampleRequest) (*apitestv1.UpdateExampleResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &apitestv1.UpdateExampleResponse{Example: &apitestv1.Example{Id: req.GetExampleId(), DisplayName: req.GetDisplayName()}}, nil
}

func (s *ExampleServer) CreateExampleToken(_ context.Context, req *apitestv1.CreateExampleTokenRequest) (*apitestv1.CreateExampleTokenResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &apitestv1.CreateExampleTokenResponse{Token: &apitestv1.ExampleToken{Id: req.GetName(), Value: "token-of-" + req.GetName()}}, nil
}
