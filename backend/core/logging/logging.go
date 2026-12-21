// Package logging configures log/slog with trace correlation, stream
// separation, auto-expiring temporary debug overrides, and per-(level, msg)
// storm rate limiting. Logs go to stdout only; shipping and retention belong
// to the cluster.
package logging

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// RateLimited counts log records suppressed by the per-(level, msg) storm rate limiter.
// Registered on the process metrics registry by core/metrics.
var RateLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "idekube_observability_log_rate_limited_total",
	Help: "Log records suppressed by the storm rate limiter",
}, []string{"level", "stream"})

const (
	StreamApp      = "app"
	StreamAccess   = "access"
	StreamAudit    = "audit"
	StreamSecurity = "security"

	defaultRateBurst   = 10
	defaultRateWindow  = time.Minute
	defaultMaxBuckets  = 1024
	maxTemporaryTTL    = 24 * time.Hour
	bucketIdleEvictMul = 5
)

func parse(level string) (slog.Level, error) {
	var lvl slog.Level
	err := lvl.UnmarshalText([]byte(strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(level)), "WARNING", "WARN")))
	return lvl, err
}

func normalizeStream(stream string) string {
	switch stream {
	case StreamApp, StreamAccess, StreamAudit, StreamSecurity:
		return stream
	default:
		return StreamApp
	}
}

func isProtectedStream(stream string) bool {
	return stream == StreamAudit || stream == StreamSecurity
}

// followed, when set, is asked on every record for a level that replaces
// the deployment's, so that it can change at runtime.
var followed atomic.Pointer[func() string]

// Follow has the level follow what override names, e.g. a runtime setting.
func Follow(override func() string) {
	followed.Store(&override)
}

type temporaryLevel struct {
	level slog.Level
	name  string
	until time.Time
}

var (
	tempOverride atomic.Pointer[temporaryLevel]
	clockNow     atomic.Pointer[func() time.Time]
)

func nowTime() time.Time {
	if fn := clockNow.Load(); fn != nil {
		return (*fn)()
	}
	return time.Now()
}

// SetTemporaryLevel activates an auto-expiring log level override (e.g. DEBUG
// for 15 minutes) that takes precedence over both deployment and runtime
// setting levels until ttl elapses.
func SetTemporaryLevel(level string, ttl time.Duration) error {
	if ttl <= 0 {
		return errors.New("temporary log level ttl must be positive")
	}
	if ttl > maxTemporaryTTL {
		ttl = maxTemporaryTTL
	}
	lvl, err := parse(level)
	if err != nil {
		return err
	}
	tempOverride.Store(&temporaryLevel{
		level: lvl,
		name:  lvl.String(),
		until: nowTime().Add(ttl),
	})
	return nil
}

// ClearTemporaryLevel removes any active temporary log level override.
func ClearTemporaryLevel() {
	tempOverride.Store(nil)
}

// TemporaryLevel reports the currently active temporary log level override, if any.
func TemporaryLevel() (string, time.Time, bool) {
	cur := tempOverride.Load()
	if cur == nil {
		return "", time.Time{}, false
	}
	if !nowTime().Before(cur.until) {
		tempOverride.CompareAndSwap(cur, nil)
		return "", time.Time{}, false
	}
	return cur.name, cur.until, true
}

// leveler resolves the effective level: active temporary override > followed
// runtime setting > deployment base level.
type leveler struct {
	base slog.Level
}

func (l leveler) Level() slog.Level {
	if cur := tempOverride.Load(); cur != nil {
		if nowTime().Before(cur.until) {
			return cur.level
		}
		tempOverride.CompareAndSwap(cur, nil)
	}
	if override := followed.Load(); override != nil {
		if name := (*override)(); name != "" {
			if lvl, err := parse(name); err == nil {
				return lvl
			}
		}
	}
	return l.base
}

// RateLimitConfig tunes per-(level, msg) storm suppression.
type RateLimitConfig struct {
	Burst      int
	Window     time.Duration
	MaxBuckets int
	Now        func() time.Time
}

// Setup installs the default logger writing to stdout with storm rate limiting,
// stream separation, and trace/request correlation.
func Setup(level string, asJSON bool) error {
	h, err := NewHandler(os.Stdout, level, asJSON, RateLimitConfig{})
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(h))
	return nil
}

// NewHandler constructs a configured slog.Handler writing to w.
func NewHandler(w io.Writer, level string, asJSON bool, rl RateLimitConfig) (slog.Handler, error) {
	lvl, err := parse(level)
	if err != nil {
		return nil, err
	}
	options := &slog.HandlerOptions{Level: leveler{base: lvl}, ReplaceAttr: replace}
	var base slog.Handler = slog.NewTextHandler(w, options)
	if asJSON {
		base = slog.NewJSONHandler(w, options)
	}
	return &handler{
		Handler: base,
		limiter: newRateLimiter(rl),
	}, nil
}

func replace(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return attr
	}
	switch attr.Key {
	case slog.MessageKey:
		attr.Key = "message"
	case slog.LevelKey:
		if lvl, ok := attr.Value.Any().(slog.Level); ok && lvl == slog.LevelWarn {
			attr.Value = slog.StringValue("WARNING")
		}
	}
	return attr
}

// For returns the logger of one component, named in the "logger" field.
// The "access" logger is automatically tagged on the "access" stream.
func For(name string) *slog.Logger {
	if name == StreamAccess {
		return slog.Default().With("logger", name, "stream", StreamAccess)
	}
	return slog.Default().With("logger", name)
}

// ForStream returns a component logger explicitly bound to a log stream
// ("app", "access", "audit", or "security").
func ForStream(name, stream string) *slog.Logger {
	return slog.Default().With("logger", name, "stream", normalizeStream(stream))
}

type requestKey struct{}
type streamKey struct{}

// WithRequest tags what is logged in ctx with the id of the request it serves.
func WithRequest(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

// Request is the id of the request ctx serves; empty outside a request.
func Request(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

// WithStream binds a logical log stream ("app", "access", "audit", "security")
// onto ctx. Audit and security streams are never suppressed by rate limiting.
func WithStream(ctx context.Context, stream string) context.Context {
	return context.WithValue(ctx, streamKey{}, normalizeStream(stream))
}

// Stream returns the log stream attached to ctx, or "" if unset.
func Stream(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(streamKey{}).(string)
	return s
}

type bucketKey struct {
	level slog.Level
	msg   string
}

type bucketMode uint8

const (
	modeCalm bucketMode = iota
	modeStorming
)

type rateBucket struct {
	mode       bucketMode
	tokens     float64
	lastRefill time.Time
	lastSample time.Time
	lastSeen   time.Time
	dropped    int64
}

type rateLimiter struct {
	mu         sync.Mutex
	burst      int
	window     time.Duration
	maxBuckets int
	now        func() time.Time
	buckets    map[bucketKey]*rateBucket
}

func newRateLimiter(cfg RateLimitConfig) *rateLimiter {
	burst := cfg.Burst
	if burst <= 0 {
		burst = defaultRateBurst
	}
	window := cfg.Window
	if window <= 0 {
		window = defaultRateWindow
	}
	maxBuckets := cfg.MaxBuckets
	if maxBuckets <= 0 {
		maxBuckets = defaultMaxBuckets
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = nowTime
	}
	return &rateLimiter{
		burst:      burst,
		window:     window,
		maxBuckets: maxBuckets,
		now:        nowFn,
		buckets:    make(map[bucketKey]*rateBucket),
	}
}

// allow decides whether a record for (level, msg) should be emitted.
// On a sustained storm, it suppresses duplicates, tracks dropped count, and
// emits 1 sample annotated with dropped every window.
func (l *rateLimiter) allow(level slog.Level, msg string) (emit bool, dropped int64) {
	now := l.now()
	key := bucketKey{level: level, msg: msg}

	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxBuckets {
			l.evictLocked(now)
		}
		if len(l.buckets) >= l.maxBuckets {
			// Bound distinct keys even under adversarial unique-message storms.
			key = bucketKey{level: level, msg: "__overflow__"}
			b, ok = l.buckets[key]
		}
		if !ok {
			b = &rateBucket{
				tokens:     float64(l.burst),
				lastRefill: now,
				lastSample: now,
				lastSeen:   now,
			}
			l.buckets[key] = b
		}
	}

	idle := now.Sub(b.lastSeen)
	b.lastSeen = now

	switch b.mode {
	case modeStorming:
		if idle >= l.window {
			// Calm recovery: once quiet for a full window, exit storm mode and flush dropped count.
			b.mode = modeCalm
			b.tokens = float64(l.burst)
			b.lastRefill = now
			d := b.dropped
			b.dropped = 0
			b.tokens--
			b.lastSample = now
			return true, d
		}
		if now.Sub(b.lastSample) >= l.window {
			d := b.dropped
			b.dropped = 0
			b.lastSample = now
			return true, d
		}
		b.dropped++
		return false, 0
	default:
		// Token-bucket refill in calm state; dropped is always 0 in modeCalm.
		if elapsed := now.Sub(b.lastRefill); elapsed > 0 {
			ratePerSec := float64(l.burst) / l.window.Seconds()
			b.tokens = min(float64(l.burst), b.tokens+elapsed.Seconds()*ratePerSec)
			b.lastRefill = now
		}
		if b.tokens >= 1 {
			b.tokens--
			b.lastSample = now
			return true, 0
		}
		// Transition into storm mode: suppress duplicates and sample once per window.
		b.mode = modeStorming
		b.dropped++
		return false, 0
	}
}

func (l *rateLimiter) evictLocked(now time.Time) {
	idleCutoff := now.Add(-l.window * bucketIdleEvictMul)
	var oldestKey bucketKey
	var oldestTime time.Time
	hasOldest := false
	for k, b := range l.buckets {
		if b.lastSeen.Before(idleCutoff) {
			delete(l.buckets, k)
			continue
		}
		if !hasOldest || b.lastSeen.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.lastSeen
			hasOldest = true
		}
	}
	if len(l.buckets) >= l.maxBuckets && hasOldest {
		delete(l.buckets, oldestKey)
	}
}

type handler struct {
	slog.Handler
	limiter *rateLimiter
	stream  string
}

func (h *handler) Handle(ctx context.Context, record slog.Record) error {
	stream := Stream(ctx)
	recordHasStream := false
	record.Attrs(func(a slog.Attr) bool {
		if a.Key == "stream" {
			recordHasStream = true
			if stream == "" {
				stream = normalizeStream(a.Value.String())
			}
			return false
		}
		return true
	})
	if stream == "" {
		if h.stream != "" {
			stream = h.stream
		} else {
			stream = StreamApp
		}
	}

	var dropped int64
	if !isProtectedStream(stream) && h.limiter != nil {
		emit, d := h.limiter.allow(record.Level, record.Message)
		if !emit {
			RateLimited.WithLabelValues(levelMetricLabel(record.Level), stream).Inc()
			return nil
		}
		dropped = d
	}

	if id := Request(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	if ctx != nil {
		if sc := oteltrace.SpanContextFromContext(ctx); sc.IsValid() {
			record.AddAttrs(
				slog.String("trace_id", sc.TraceID().String()),
				slog.String("span_id", sc.SpanID().String()),
			)
		}
	}
	if !recordHasStream && h.stream != stream {
		record.AddAttrs(slog.String("stream", stream))
	}
	if dropped > 0 {
		record.AddAttrs(slog.Int64("dropped", dropped))
	}
	return h.Handler.Handle(ctx, record)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	stream := h.stream
	for _, a := range attrs {
		if a.Key == "stream" {
			stream = normalizeStream(a.Value.String())
		}
	}
	return &handler{
		Handler: h.Handler.WithAttrs(attrs),
		limiter: h.limiter,
		stream:  stream,
	}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{
		Handler: h.Handler.WithGroup(name),
		limiter: h.limiter,
		stream:  h.stream,
	}
}

func levelMetricLabel(lvl slog.Level) string {
	switch {
	case lvl >= slog.LevelError:
		return "ERROR"
	case lvl >= slog.LevelWarn:
		return "WARN"
	case lvl >= slog.LevelInfo:
		return "INFO"
	default:
		return "DEBUG"
	}
}
