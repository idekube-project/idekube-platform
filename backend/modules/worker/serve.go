package worker

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

type handler func(ctx context.Context, worker uuid.UUID, body proto.Message) (proto.Message, error)

type teller struct {
	feature *worker.Feature
	fn      func(ctx context.Context, q db.DBTX, worker uuid.UUID) (proto.Message, error)
}

// Serve has the requests and notices of agents whose body is a B served by
// f, for the module that answers them, e.g. whether a request to a
// workspace may pass; called at assembly only. f answers a request with the
// body of its reply, a notice with nil.
func Serve[B, R proto.Message](w *Workers, f func(ctx context.Context, worker uuid.UUID, body B) (R, error)) {
	var zero B
	w.handlers[zero.ProtoReflect().Descriptor().FullName()] = func(ctx context.Context, worker uuid.UUID, body proto.Message) (proto.Message, error) {
		return f(ctx, worker, body.(B))
	}
}

// Tell has f say what the agents of a worker are to know, e.g. the
// revisions of what sidecars serve; called at assembly only. A session asks
// every few seconds and sends what changed since it last did.
func (w *Workers) Tell(f func(ctx context.Context, q db.DBTX, worker uuid.UUID) (proto.Message, error)) {
	w.tellers = append(w.tellers, teller{fn: f})
}

// TellFor is like Tell, but delivers only to agents advertising feature.
func (w *Workers) TellFor(feature worker.Feature, f func(ctx context.Context, q db.DBTX, worker uuid.UUID) (proto.Message, error)) {
	w.tellers = append(w.tellers, teller{feature: &feature, fn: f})
}

// body is what a frame holds.
func body(frame *workerv1.Frame) proto.Message {
	m := frame.ProtoReflect()
	field := m.WhichOneof(m.Descriptor().Oneofs().ByName("body"))
	if field == nil {
		return nil
	}
	return m.Get(field).Message().Interface()
}

// frameOf is the frame that holds body; nil holds nothing.
func frameOf(body proto.Message) (*workerv1.Frame, error) {
	frame := &workerv1.Frame{}
	if body == nil || !body.ProtoReflect().IsValid() {
		return frame, nil
	}
	m := frame.ProtoReflect()
	fields := m.Descriptor().Oneofs().ByName("body").Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		if field.Message() != nil && field.Message().FullName() == body.ProtoReflect().Descriptor().FullName() {
			m.Set(field, protoreflect.ValueOfMessage(body.ProtoReflect()))
			return frame, nil
		}
	}
	return nil, fmt.Errorf("no frame holds a %s", body.ProtoReflect().Descriptor().FullName())
}

// Ask serves body as if an agent of worker had sent it.
func (w *Workers) Ask(ctx context.Context, worker uuid.UUID, body proto.Message) (proto.Message, error) {
	serve, ok := w.handlers[body.ProtoReflect().Descriptor().FullName()]
	if !ok {
		return nil, fmt.Errorf("nothing serves %s", body.ProtoReflect().Descriptor().FullName())
	}
	return serve(ctx, worker, body)
}
