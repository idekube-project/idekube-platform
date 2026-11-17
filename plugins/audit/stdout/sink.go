package stdout

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"

	auditv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/audit/v1"
	sinkv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/audit/v1"
	corev1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/core/v1"
)

const Name = "stdout"

//go:embed schema.json
var configSchema []byte

// ConfigSchema returns the JSON Schema of the sink's configuration.
func ConfigSchema() []byte {
	return bytes.Clone(configSchema)
}

type Config struct{}

// Sink writes one JSON line per audit event. It cannot deduplicate, so a redelivered batch is written again and the
// collector downstream deduplicates by event id.
type Sink struct {
	sinkv1.UnimplementedAuditSinkServer

	mu sync.Mutex
	w  io.Writer
}

var _ sinkv1.AuditSinkServer = (*Sink)(nil)

// New returns the builtin's constructor for a sink that writes to w, the process's standard output in production.
func New(w io.Writer) func(context.Context, json.RawMessage) (sinkv1.AuditSinkServer, error) {
	return func(_ context.Context, config json.RawMessage) (sinkv1.AuditSinkServer, error) {
		if w == nil {
			return nil, errors.New("stdout audit sink: no writer")
		}
		if err := parseConfig(config); err != nil {
			return nil, err
		}
		return &Sink{w: w}, nil
	}
}

func parseConfig(config json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(config))
	decoder.DisallowUnknownFields()
	var parsed Config
	if err := decoder.Decode(&parsed); err != nil {
		return fmt.Errorf("stdout audit sink: decode config: %w", err)
	}
	if decoder.More() {
		return errors.New("stdout audit sink: config has trailing data")
	}
	return nil
}

func (s *Sink) Describe(context.Context, *emptypb.Empty) (*sinkv1.SinkDescriptor, error) {
	return &sinkv1.SinkDescriptor{Type: Name, ConfigJsonSchema: string(configSchema)}, nil
}

func (s *Sink) ValidateConfig(_ context.Context, request *sinkv1.ValidateConfigRequest) (*sinkv1.ValidateConfigResponse, error) {
	config, err := protojson.Marshal(request.GetConfig())
	if err != nil {
		return nil, fmt.Errorf("stdout audit sink: encode config: %w", err)
	}
	response := &sinkv1.ValidateConfigResponse{}
	if err := parseConfig(config); err != nil {
		response.Problems = append(response.Problems, err.Error())
	}
	return response, nil
}

// Deliver writes each event with a single Write call, so lines stay whole next to the process's log lines. Events from
// the first failed write on are reported as failed.
func (s *Sink) Deliver(_ context.Context, request *sinkv1.DeliverRequest) (*sinkv1.DeliverResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	events := request.GetEvents()
	for i, ev := range events {
		line, err := encodeLine(ev)
		if err == nil {
			var written int
			written, err = s.w.Write(line)
			if err == nil && written != len(line) {
				err = io.ErrShortWrite
			}
		}
		if err != nil {
			response := &sinkv1.DeliverResponse{}
			for _, failed := range events[i:] {
				response.FailedIds = append(response.FailedIds, failed.GetId())
			}
			return response, nil
		}
	}
	return &sinkv1.DeliverResponse{}, nil
}

func (s *Sink) Health(context.Context, *emptypb.Empty) (*sinkv1.HealthResponse, error) {
	return &sinkv1.HealthResponse{Status: &corev1.HealthStatus{State: corev1.HealthStatus_HEALTHY}}, nil
}

// encodeLine renders the event in the platform audit event schema: camelCase keys, enum names, RFC 3339 UTC time,
// and empty optional fields omitted. protojson varies its whitespace on purpose; compacting makes lines stable.
func encodeLine(ev *auditv1.AuditEvent) ([]byte, error) {
	encoded, err := protojson.Marshal(ev)
	if err != nil {
		return nil, fmt.Errorf("stdout audit sink: encode event %s: %w", ev.GetId(), err)
	}
	var line bytes.Buffer
	if err := json.Compact(&line, encoded); err != nil {
		return nil, fmt.Errorf("stdout audit sink: compact event %s: %w", ev.GetId(), err)
	}
	line.WriteByte('\n')
	return line.Bytes(), nil
}
