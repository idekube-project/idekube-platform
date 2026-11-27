package link

import (
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// Observer is told of what a link carries.
type Observer interface {
	// Request is every request a link sends and serves, and the notices it
	// serves: which way, what kind, how long it took and how it ended.
	Request(direction, kind string, took time.Duration, err error)
	// Frame is every frame it writes and reads, as many bytes before the
	// link compresses them, which tells what each kind costs.
	Frame(direction, kind string, bytes int)
}

type instruments struct {
	requests       *prometheus.CounterVec
	duration       *prometheus.HistogramVec
	frames, octets *prometheus.CounterVec
}

func (i instruments) Request(direction, kind string, took time.Duration, err error) {
	result := "ok"
	if err != nil {
		result = "error"
	}
	i.requests.WithLabelValues(direction, kind, result).Inc()
	i.duration.WithLabelValues(direction, kind).Observe(took.Seconds())
}

func (i instruments) Frame(direction, kind string, bytes int) {
	i.frames.WithLabelValues(direction, kind).Inc()
	i.octets.WithLabelValues(direction, kind).Add(float64(bytes))
}

type unobserved struct{}

func (unobserved) Request(string, string, time.Duration, error) {}
func (unobserved) Frame(string, string, int)                    {}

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
	frames := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_link_frames_total", Help: "Frames links between the control plane and agents wrote and read",
	}, []string{"direction", "kind"})
	octets := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "idekube_link_frame_bytes_total", Help: "Bytes of the frames links wrote and read, before compression",
	}, []string{"direction", "kind"})
	registry.MustRegister(requests, duration, frames, octets)
	return instruments{requests: requests, duration: duration, frames: frames, octets: octets}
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
			switch k := strings.ToLower(command.GetDelete().GetKind()); k {
			case "workspace", "volume":
				name += "." + k
			default:
				name += ".other"
			}
		}
	}
	return strings.ToLower(name)
}
