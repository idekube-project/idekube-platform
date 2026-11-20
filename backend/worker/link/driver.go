package link

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// CommandTimeout bounds one command; the reconciler retries after it.
const CommandTimeout = 30 * time.Second

// Driver reaches a worker's cluster through the agent at the other end of a
// link, which speaks Protocol.
type Driver struct {
	Conn     *Conn
	Protocol uint32
}

// needs is the earliest protocol whose agents know everything apply asks:
// an older one refuses fields it does not know, and is not sent them.
func needs(apply *workerv1.Apply) uint32 {
	if w := apply.GetWorkspace(); w != nil {
		if w.GetGang() != nil || slices.ContainsFunc(w.GetMounts(), (*workerv1.Mount).GetReadOnly) {
			return 4
		}
	}
	if apply.GetVolume().GetShared() {
		return 4
	}
	return Oldest
}

func (d Driver) do(ctx context.Context, command *workerv1.Command) (*workerv1.Observation, error) {
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	reply, err := d.Conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Command{Command: command}})
	if err != nil {
		return nil, err
	}
	seen := reply.GetObservation()
	if seen == nil {
		return nil, errors.New("the agent answered a command without an observation")
	}
	return seen, nil
}

func (d Driver) Apply(ctx context.Context, apply *workerv1.Apply) (*workerv1.Observation, error) {
	if need := needs(apply); need > d.Protocol {
		return nil, RemoteError{Code: workerv1.ErrorCode_ERROR_CODE_UNSUPPORTED,
			Message: fmt.Sprintf("the agent speaks protocol %d; this needs %d", d.Protocol, need)}
	}
	return d.do(ctx, &workerv1.Command{Body: &workerv1.Command_Apply{Apply: apply}})
}

func (d Driver) Delete(ctx context.Context, object *workerv1.Object) (*workerv1.Observation, error) {
	return d.do(ctx, &workerv1.Command{Body: &workerv1.Command_Delete{Delete: object}})
}
