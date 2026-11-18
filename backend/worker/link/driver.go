package link

import (
	"context"
	"errors"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// CommandTimeout bounds one command; the reconciler retries after it.
const CommandTimeout = 30 * time.Second

// Driver reaches a worker's cluster through the agent at the other end of a link.
type Driver struct{ Conn *Conn }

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

func (d Driver) ApplyWorkspace(ctx context.Context, spec *workerv1.WorkspaceSpec) (*workerv1.Observation, error) {
	return d.do(ctx, &workerv1.Command{Body: &workerv1.Command_ApplyWorkspace{ApplyWorkspace: spec}})
}

func (d Driver) DeleteWorkspace(ctx context.Context, id string) (*workerv1.Observation, error) {
	return d.do(ctx, &workerv1.Command{Body: &workerv1.Command_DeleteWorkspace{DeleteWorkspace: id}})
}

func (d Driver) ApplyVolume(ctx context.Context, spec *workerv1.VolumeSpec) (*workerv1.Observation, error) {
	return d.do(ctx, &workerv1.Command{Body: &workerv1.Command_ApplyVolume{ApplyVolume: spec}})
}

func (d Driver) DeleteVolume(ctx context.Context, id string) (*workerv1.Observation, error) {
	return d.do(ctx, &workerv1.Command{Body: &workerv1.Command_DeleteVolume{DeleteVolume: id}})
}
