package plugin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const instrumentationName = "github.com/idekube-project/idekube-platform/internal/core/plugin"

const (
	outcomeOK          = "ok"
	outcomeError       = "error"
	outcomeTimeout     = "timeout"
	outcomeIdleTimeout = "idle_timeout"
	outcomeCanceled    = "canceled"
	outcomeCircuitOpen = "circuit_open"
)

var (
	errCallDeadline = errors.New("plugin call deadline exceeded")
	errIdleTimeout  = errors.New("plugin stream idle timeout")
	errStreamDone   = errors.New("plugin stream finished")
)

// InvokerOptions are the call-policy tunables shared by every plugin instance of a process.
type InvokerOptions struct {
	// BreakerFailureThreshold consecutive failures open a plugin's circuit breaker.
	BreakerFailureThreshold int
	// BreakerOpenDuration is how long an open breaker rejects calls before it lets one probe through.
	BreakerOpenDuration time.Duration
	// ReadRetries is how many times an idempotent_read call is retried after a failed first attempt.
	ReadRetries int
	// IdleTimeoutMultiplier times keepalive_interval is a long-lived stream's idle timeout when idle_timeout is unset.
	IdleTimeoutMultiplier int
}

func DefaultInvokerOptions() InvokerOptions {
	return InvokerOptions{
		BreakerFailureThreshold: 5,
		BreakerOpenDuration:     30 * time.Second,
		ReadRetries:             2,
		IdleTimeoutMultiplier:   3,
	}
}

func (o InvokerOptions) validate() error {
	var problems []error
	if o.BreakerFailureThreshold < 1 {
		problems = append(problems, fmt.Errorf("breaker failure threshold %d is below 1", o.BreakerFailureThreshold))
	}
	if o.BreakerOpenDuration <= 0 {
		problems = append(problems, fmt.Errorf("breaker open duration %s is not positive", o.BreakerOpenDuration))
	}
	if o.ReadRetries < 0 {
		problems = append(problems, fmt.Errorf("read retries %d is negative", o.ReadRetries))
	}
	if o.IdleTimeoutMultiplier < 1 {
		problems = append(problems, fmt.Errorf("idle timeout multiplier %d is below 1", o.IdleTimeoutMultiplier))
	}
	return errors.Join(problems...)
}

// InvokerFactory creates the Invoker of each built plugin instance.
type InvokerFactory interface {
	For(point ExtensionPointSpec, plugin PluginConfig) *Invoker
}

type invokerFactory struct {
	options InvokerOptions
	metrics *invokerMetrics
	tracer  trace.Tracer
	logger  *slog.Logger
	now     func() time.Time
}

func NewInvokerFactory(registerer prometheus.Registerer, tracerProvider trace.TracerProvider, logger *slog.Logger, options InvokerOptions) (InvokerFactory, error) {
	return newInvokerFactory(registerer, tracerProvider, logger, options, time.Now)
}

func newInvokerFactory(registerer prometheus.Registerer, tracerProvider trace.TracerProvider, logger *slog.Logger, options InvokerOptions, now func() time.Time) (*invokerFactory, error) {
	if err := options.validate(); err != nil {
		return nil, fmt.Errorf("plugin: invoker options: %w", err)
	}
	if tracerProvider == nil || logger == nil {
		return nil, errors.New("plugin: invoker factory needs a tracer provider and a logger")
	}
	metrics, err := newInvokerMetrics(registerer)
	if err != nil {
		return nil, err
	}
	return &invokerFactory{
		options: options,
		metrics: metrics,
		tracer:  tracerProvider.Tracer(instrumentationName),
		logger:  logger,
		now:     now,
	}, nil
}

func (f *invokerFactory) For(point ExtensionPointSpec, plugin PluginConfig) *Invoker {
	timeout := point.DefaultTimeout
	if plugin.Timeout > 0 {
		timeout = plugin.Timeout
	}
	inv := &Invoker{
		plugin:   plugin.Name,
		point:    point.Name,
		timeout:  timeout,
		options:  f.options,
		calls:    f.metrics.calls.MustCurryWith(prometheus.Labels{"plugin": plugin.Name}),
		duration: f.metrics.duration.MustCurryWith(prometheus.Labels{"plugin": plugin.Name}),
		health:   f.metrics.health.WithLabelValues(plugin.Name),
		circuit:  f.metrics.circuitOpen.WithLabelValues(plugin.Name),
		tracer:   f.tracer,
		logger:   f.logger.With("plugin", plugin.Name, "extensionPoint", point.Name),
	}
	inv.breaker = newBreaker(f.options.BreakerFailureThreshold, f.options.BreakerOpenDuration, f.now, inv.circuitChanged)
	inv.circuit.Set(0)
	inv.health.Set(0)
	return inv
}

// Invoker applies the call policy of one plugin instance; generated decorators route every call through it.
type Invoker struct {
	plugin   string
	point    string
	timeout  time.Duration
	options  InvokerOptions
	breaker  *breaker
	calls    *prometheus.CounterVec
	duration prometheus.ObserverVec
	health   prometheus.Gauge
	circuit  prometheus.Gauge
	tracer   trace.Tracer
	logger   *slog.Logger
}

func (inv *Invoker) ready() {
	inv.health.Set(1)
}

func (inv *Invoker) unavailable(err error) {
	inv.health.Set(0)
	inv.logger.Warn("optional plugin unavailable; its features are degraded", "error", err.Error())
}

func (inv *Invoker) circuitChanged(open bool) {
	if open {
		inv.circuit.Set(1)
		inv.health.Set(0)
		inv.logger.Warn("plugin circuit breaker opened", "openFor", inv.options.BreakerOpenDuration.String())
		return
	}
	inv.circuit.Set(0)
	inv.health.Set(1)
	inv.logger.Info("plugin circuit breaker closed")
}

// deadline prefers the method's own default_deadline over the plugin's configured timeout and the point default.
func (inv *Invoker) deadline(method MethodSpec) time.Duration {
	if method.DefaultDeadline > 0 {
		return method.DefaultDeadline
	}
	return inv.timeout
}

func (inv *Invoker) idleTimeout(method MethodSpec) time.Duration {
	if method.IdleTimeout > 0 {
		return method.IdleTimeout
	}
	return time.Duration(inv.options.IdleTimeoutMultiplier) * method.KeepaliveInterval
}

func (inv *Invoker) admit(method MethodSpec) (admission, error) {
	adm, ok := inv.breaker.acquire()
	if !ok {
		inv.calls.WithLabelValues(method.FullName, outcomeCircuitOpen).Inc()
		return admission{}, newCallError(codes.Unavailable, ReasonCircuitOpen, nil,
			"plugin %q (%s): circuit breaker open, %s rejected", inv.plugin, inv.point, method.FullName)
	}
	return adm, nil
}

func (inv *Invoker) startSpan(ctx context.Context, method MethodSpec) (context.Context, trace.Span) {
	return inv.tracer.Start(ctx, strings.TrimPrefix(method.FullName, "/"),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("idekube.plugin", inv.plugin), attribute.String("idekube.extension_point", inv.point)))
}

// record feeds a finished attempt or stream to the breaker and the metrics, and ends its span.
func (inv *Invoker) record(method MethodSpec, adm admission, span trace.Span, start time.Time, result callResult) {
	if method.Class != MethodLongLivedStream {
		inv.breaker.record(adm, result.verdict)
		inv.duration.WithLabelValues(method.FullName).Observe(time.Since(start).Seconds())
	}
	inv.calls.WithLabelValues(method.FullName, result.outcome).Inc()
	if result.err != nil {
		span.RecordError(result.err)
		span.SetStatus(otelcodes.Error, result.err.Error())
	}
	span.End()
}

// callResult is a finished attempt or stream: its metrics outcome, what it says about the plugin's health, and the
// error the caller sees.
type callResult struct {
	outcome string
	verdict verdict
	err     error
}

// classify maps err to the error the caller sees. A deadline or idle timeout of the call's own context is the
// plugin's failure; the caller's own cancellation is neutral; non-status errors and UNKNOWN become UNAVAILABLE.
func (inv *Invoker) classify(ctx context.Context, method MethodSpec, err error) callResult {
	if err == nil {
		return callResult{outcome: outcomeOK, verdict: verdictSuccess}
	}
	if ctx.Err() != nil {
		cause := context.Cause(ctx)
		switch {
		case errors.Is(cause, errCallDeadline):
			return callResult{outcomeTimeout, verdictFailure, newCallError(codes.DeadlineExceeded, ReasonTimeout, err,
				"plugin %q (%s): %s exceeded its deadline of %s", inv.plugin, inv.point, method.FullName, inv.deadline(method))}
		case errors.Is(cause, errIdleTimeout):
			return callResult{outcomeIdleTimeout, verdictFailure, newCallError(codes.DeadlineExceeded, ReasonTimeout, err,
				"plugin %q (%s): %s received no message for %s", inv.plugin, inv.point, method.FullName, inv.idleTimeout(method))}
		}
		return callResult{outcomeCanceled, verdictNeutral, status.FromContextError(ctx.Err()).Err()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return callResult{outcomeTimeout, verdictFailure, newCallError(codes.DeadlineExceeded, ReasonTimeout, err,
			"plugin %q (%s): %s: %v", inv.plugin, inv.point, method.FullName, err)}
	}
	var withStatus interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &withStatus) || withStatus.GRPCStatus().Code() == codes.Unknown {
		return callResult{outcomeError, verdictFailure, newCallError(codes.Unavailable, ReasonUnavailable, err,
			"plugin %q (%s): %s: %v", inv.plugin, inv.point, method.FullName, err)}
	}
	switch withStatus.GRPCStatus().Code() {
	case codes.Unavailable, codes.DeadlineExceeded, codes.Internal, codes.DataLoss:
		return callResult{outcomeError, verdictFailure, err}
	}
	return callResult{outcomeError, verdictSuccess, err}
}

type invokerMetrics struct {
	calls       *prometheus.CounterVec
	duration    *prometheus.HistogramVec
	health      *prometheus.GaugeVec
	circuitOpen *prometheus.GaugeVec
}

func newInvokerMetrics(registerer prometheus.Registerer) (*invokerMetrics, error) {
	if registerer == nil {
		return nil, errors.New("plugin: nil metrics registerer")
	}
	calls, err := register(registerer, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "idekube",
		Subsystem: "plugin",
		Name:      "calls_total",
		Help:      "Plugin calls by plugin, gRPC method, and outcome (ok, error, timeout, idle_timeout, canceled, circuit_open).",
	}, []string{"plugin", "method", "outcome"}))
	if err != nil {
		return nil, err
	}
	duration, err := register(registerer, prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "idekube",
		Subsystem: "plugin",
		Name:      "call_duration_seconds",
		Help:      "Duration of unary plugin calls and bounded plugin streams.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"plugin", "method"}))
	if err != nil {
		return nil, err
	}
	health, err := register(registerer, prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "idekube",
		Subsystem: "plugin",
		Name:      "health",
		Help:      "1 while a built plugin is ready, 0 while it is unavailable or its circuit breaker is open.",
	}, []string{"plugin"}))
	if err != nil {
		return nil, err
	}
	circuitOpen, err := register(registerer, prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "idekube",
		Subsystem: "plugin",
		Name:      "circuit_open",
		Help:      "1 while a plugin's circuit breaker is open or half-open.",
	}, []string{"plugin"}))
	if err != nil {
		return nil, err
	}
	return &invokerMetrics{calls: calls, duration: duration, health: health, circuitOpen: circuitOpen}, nil
}

// register reuses an identical collector already on the registry, so several factories in one process share it.
func register[C prometheus.Collector](registerer prometheus.Registerer, collector C) (C, error) {
	err := registerer.Register(collector)
	if err == nil {
		return collector, nil
	}
	var already prometheus.AlreadyRegisteredError
	if errors.As(err, &already) {
		if existing, ok := already.ExistingCollector.(C); ok {
			return existing, nil
		}
	}
	var zero C
	return zero, fmt.Errorf("plugin: register metrics: %w", err)
}
