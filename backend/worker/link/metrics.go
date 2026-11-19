package link

import (
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Observer is told of every request a link sends and serves, and of the
// notices it serves: which way, what kind, how long it took and how it ended.
type Observer func(direction, kind string, took time.Duration, err error)

// Instrument registers the metrics of the links of a process, and returns
// what feeds them.
func Instrument(registry prometheus.Registerer) Observer {
	requests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_link_requests_total", Help: "Requests and notices over links between the control plane and agents",
	}, []string{"direction", "kind", "result"})
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "idekube_link_request_duration_seconds", Help: "How long requests over links took to be answered",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	}, []string{"direction", "kind"})
	registry.MustRegister(requests, duration)
	return func(direction, kind string, took time.Duration, err error) {
		result := "ok"
		if err != nil {
			result = "error"
		}
		requests.WithLabelValues(direction, kind, result).Inc()
		duration.WithLabelValues(direction, kind).Observe(took.Seconds())
	}
}

// kind names what a frame carries, and for a command what it does, e.g.
// "command.apply_workspace".
func kind(frame *workerv1.Frame) string {
	message := frame.ProtoReflect()
	field := message.WhichOneof(message.Descriptor().Oneofs().ByName("body"))
	if field == nil {
		return "none"
	}
	name := string(field.Name())
	if command := frame.GetCommand(); command != nil {
		inner := command.ProtoReflect()
		if op := inner.WhichOneof(inner.Descriptor().Oneofs().ByName("body")); op != nil {
			name += "." + string(op.Name())
		}
		// Which kind of resource, e.g. command.apply.workspace.
		switch {
		case command.GetApply() != nil:
			spec := command.GetApply().ProtoReflect()
			if of := spec.WhichOneof(spec.Descriptor().Oneofs().ByName("spec")); of != nil {
				name += "." + string(of.Name())
			}
		case command.GetDelete() != nil:
			name += "." + command.GetDelete().GetKind()
		}
	}
	return strings.ToLower(name)
}
