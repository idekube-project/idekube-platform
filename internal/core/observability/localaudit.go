package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

var (
	ErrLocalAuditQueueFull     = errors.New("observability: local audit queue is full")
	ErrLocalAuditCapReached    = errors.New("observability: unshipped local audit data reached maxTotalSize")
	ErrLocalAuditClosed        = errors.New("observability: local audit log is closed")
	ErrLocalAuditAppendTimeout = errors.New("observability: local audit append timed out waiting for its fsync")
)

var (
	auditComponentPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	auditInstancePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
)

// LocalAuditLogConfig configures one process's local audit files. Shipping selects the gateway behavior: the
// process owns every file of its component in Dir, files are read back by cursor, and data the cursor has not passed
// is never deleted. Without shipping the process owns only the files of its component and instance, so replicas may
// share Dir.
type LocalAuditLogConfig struct {
	Dir                    string
	Component              string
	Instance               string
	Shipping               bool
	QueueSize              int
	AppendTimeout          time.Duration
	FsyncWindow            time.Duration
	MaxFileSize            int64
	MaxFileAge             time.Duration
	Retention              time.Duration
	MaxTotalSize           int64
	UnhealthyAfterFailures int
	DiskUsageAlertRatio    float64
}

func (c LocalAuditLogConfig) validate() error {
	var problems []error
	if c.Dir == "" {
		problems = append(problems, errors.New("dir must not be empty"))
	}
	if !auditComponentPattern.MatchString(c.Component) {
		problems = append(problems, fmt.Errorf("component %q must be lowercase letters and digits separated by dashes", c.Component))
	}
	if !auditInstancePattern.MatchString(c.Instance) {
		problems = append(problems, fmt.Errorf("instance %q must be letters, digits, '.', '_', '@', or '-'", c.Instance))
	}
	if c.QueueSize < 1 {
		problems = append(problems, fmt.Errorf("queue size %d must be at least 1", c.QueueSize))
	}
	if c.AppendTimeout <= 0 {
		problems = append(problems, fmt.Errorf("append timeout %s must be positive", c.AppendTimeout))
	}
	if c.FsyncWindow < 0 {
		problems = append(problems, fmt.Errorf("fsync window %s must not be negative", c.FsyncWindow))
	}
	if c.MaxFileSize < 1 || c.MaxTotalSize < c.MaxFileSize {
		problems = append(problems, fmt.Errorf("max file size %d must be positive and at most max total size %d", c.MaxFileSize, c.MaxTotalSize))
	}
	if c.MaxFileAge <= 0 || c.Retention <= 0 {
		problems = append(problems, fmt.Errorf("max file age %s and retention %s must be positive", c.MaxFileAge, c.Retention))
	}
	if c.UnhealthyAfterFailures < 1 {
		problems = append(problems, fmt.Errorf("unhealthy-after-failures %d must be at least 1", c.UnhealthyAfterFailures))
	}
	if c.DiskUsageAlertRatio < 0 || c.DiskUsageAlertRatio > 1 {
		problems = append(problems, fmt.Errorf("disk usage alert ratio %v is outside [0, 1]", c.DiskUsageAlertRatio))
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("observability: local audit config: %w", err)
	}
	return nil
}

// Cursor is a shipping position: the byte offset after the last shipped line of File.
type Cursor struct {
	File   string `json:"file"`
	Offset int64  `json:"offset"`
}

// appendRequest is one append, or a write probe when line is nil. Its outcome counts toward the failure streak
// exactly once: the caller settles it when it stops waiting, otherwise the writer does.
type appendRequest struct {
	line      []byte
	done      chan error
	abandoned atomic.Bool
	settled   atomic.Bool
}

func newAppendRequest(line []byte) *appendRequest {
	return &appendRequest{line: line, done: make(chan error, 1)}
}

func (r *appendRequest) isProbe() bool {
	return r.line == nil
}

func (r *appendRequest) settle() bool {
	return r.settled.CompareAndSwap(false, true)
}

// LocalAuditLog appends audit events to local JSONL files. One writer goroutine owns the open file and is the
// only goroutine that creates, grows, or deletes files; Append callers hand it lines through a bounded queue
// and wait for the group-commit fsync at most AppendTimeout. ReadFrom and Commit run on the caller's goroutine
// and share the file list and the committed cursor with the writer under mu.
type LocalAuditLog struct {
	config  LocalAuditLogConfig
	fs      fileSystem
	now     func() time.Time
	logger  *slog.Logger
	metrics localAuditMetrics

	queueMu  sync.RWMutex
	closed   bool
	requests chan *appendRequest
	stopped  chan struct{}
	closeErr error

	mu        sync.Mutex
	files     []auditFile
	committed Cursor

	commitMu sync.Mutex
	probing  atomic.Bool

	healthMu    sync.Mutex
	consecutive int
	lastErr     error

	writer writerState
}

// writerState belongs to the writer goroutine (and to the constructor before that goroutine starts).
type writerState struct {
	file      fileHandle
	size      int64
	start     time.Time
	lastStart time.Time
	alerting  bool
}

func NewLocalAuditLog(config LocalAuditLogConfig, registerer prometheus.Registerer, logger *slog.Logger) (*LocalAuditLog, error) {
	return newLocalAuditLog(config, registerer, logger, osFileSystem{}, time.Now)
}

func newLocalAuditLog(config LocalAuditLogConfig, registerer prometheus.Registerer, logger *slog.Logger, fsys fileSystem, now func() time.Time) (*LocalAuditLog, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	if registerer == nil || logger == nil {
		return nil, errors.New("observability: local audit log needs a metrics registerer and a logger")
	}
	metrics, err := newLocalAuditMetrics(registerer, config.Component)
	if err != nil {
		return nil, err
	}
	config.Dir = filepath.Clean(config.Dir)
	if err := prepareAuditDir(fsys, config.Dir); err != nil {
		return nil, err
	}
	owners, err := listAuditFiles(fsys, config.Dir)
	if err != nil {
		return nil, err
	}
	files := ownFiles(owners, config)
	l := &LocalAuditLog{
		config:   config,
		fs:       fsys,
		now:      now,
		logger:   logger.With(FieldComponent, config.Component),
		metrics:  metrics,
		requests: make(chan *appendRequest, config.QueueSize),
		stopped:  make(chan struct{}),
		files:    files,
	}
	if len(files) > 0 {
		l.writer.lastStart = files[len(files)-1].start
	}
	if config.Shipping {
		if l.committed, err = l.loadCursor(); err != nil {
			return nil, err
		}
	}
	l.enforceRetention(now())
	l.reapOrphans(now())
	l.updateUsage()
	go l.run()
	return l, nil
}

// Append writes ev and returns once it is fsynced, or fails with ErrLocalAuditAppendTimeout after AppendTimeout.
// Any error means the event may not be durable and the caller must fail closed; queue overflow is such an error,
// never a silent drop. A timed-out append counts as a write failure, and the writer skips it unless it has already
// started writing it.
func (l *LocalAuditLog) Append(ctx context.Context, ev AuditEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("observability: encode audit event: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	request := newAppendRequest(append(line, '\n'))
	started := time.Now()
	if err := l.enqueue(request); err != nil {
		if errors.Is(err, ErrLocalAuditQueueFull) {
			l.recordOutcome(err)
		}
		return err
	}
	timer := time.NewTimer(l.config.AppendTimeout)
	defer timer.Stop()
	select {
	case err := <-request.done:
		l.metrics.writeDuration.Observe(time.Since(started).Seconds())
		return err
	case <-timer.C:
		l.metrics.writeDuration.Observe(time.Since(started).Seconds())
		request.abandoned.Store(true)
		if !request.settle() {
			return <-request.done
		}
		l.recordOutcome(ErrLocalAuditAppendTimeout)
		return fmt.Errorf("%w after %s", ErrLocalAuditAppendTimeout, l.config.AppendTimeout)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *LocalAuditLog) enqueue(request *appendRequest) error {
	l.queueMu.RLock()
	defer l.queueMu.RUnlock()
	if l.closed {
		return ErrLocalAuditClosed
	}
	select {
	case l.requests <- request:
		return nil
	default:
		return ErrLocalAuditQueueFull
	}
}

// Close stops accepting appends, writes every append already queued, and closes the active file. When ctx ends first
// it returns ctx's error and the writer finishes in the background.
func (l *LocalAuditLog) Close(ctx context.Context) error {
	l.queueMu.Lock()
	if !l.closed {
		l.closed = true
		close(l.requests)
	}
	l.queueMu.Unlock()
	select {
	case <-l.stopped:
		return l.closeErr
	case <-ctx.Done():
		return fmt.Errorf("observability: close local audit log: queued appends are still being written: %w", ctx.Err())
	}
}

func (l *LocalAuditLog) isClosed() bool {
	l.queueMu.RLock()
	defer l.queueMu.RUnlock()
	return l.closed
}

// CheckReady fails once UnhealthyAfterFailures appends in a row have failed. A successful append clears it, and so
// does a successful write probe, because a replica taken out of service gets no appends.
func (l *LocalAuditLog) CheckReady(ctx context.Context) error {
	failure := l.writeFailure()
	if failure == nil {
		return nil
	}
	if err := l.probe(ctx); err != nil {
		return fmt.Errorf("%w; write probe: %w", failure, err)
	}
	l.logger.Info("local audit write probe succeeded after write failures")
	return nil
}

func (l *LocalAuditLog) writeFailure() error {
	l.healthMu.Lock()
	defer l.healthMu.Unlock()
	if l.consecutive >= l.config.UnhealthyAfterFailures {
		return fmt.Errorf("%d consecutive local audit write failures, last: %w", l.consecutive, l.lastErr)
	}
	return nil
}

// probe passes one probe through the append queue to the writer, which proves that the queue has room, that the
// writer is not stuck, and that the directory takes and fsyncs new data. Only one probe is in flight at a time, and a
// failed probe never counts as a write failure.
func (l *LocalAuditLog) probe(ctx context.Context) error {
	if !l.probing.CompareAndSwap(false, true) {
		return errors.New("an earlier write probe has not finished")
	}
	request := newAppendRequest(nil)
	if err := l.enqueue(request); err != nil {
		l.probing.Store(false)
		return err
	}
	timer := time.NewTimer(l.config.AppendTimeout)
	defer timer.Stop()
	select {
	case err := <-request.done:
		return err
	case <-timer.C:
		return fmt.Errorf("%w after %s", ErrLocalAuditAppendTimeout, l.config.AppendTimeout)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// probeDir creates, writes, fsyncs, and removes a probe file of this process next to the audit files; it never
// touches them. Only the writer goroutine calls it.
func (l *LocalAuditLog) probeDir() error {
	path := filepath.Join(l.config.Dir, probeFilePrefix+l.owner())
	file, err := l.fs.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, auditFilePerm)
	if err != nil {
		return err
	}
	_, err = file.Write([]byte{'\n'})
	err = errors.Join(err, file.Sync(), file.Close())
	if removeErr := l.fs.Remove(path); removeErr != nil {
		err = errors.Join(err, removeErr)
	}
	return err
}

func (l *LocalAuditLog) owner() string {
	return auditFileOwner(l.config.Component, l.config.Instance)
}

func (l *LocalAuditLog) recordOutcome(err error) {
	l.healthMu.Lock()
	defer l.healthMu.Unlock()
	if err == nil {
		l.consecutive, l.lastErr = 0, nil
		return
	}
	l.metrics.writeFailures.Inc()
	l.consecutive++
	l.lastErr = err
}

// AppendOperatorEvent is the one-shot path of operator subcommands: open the log, append ev with fsync, close.
// An error means the subcommand must not run.
func AppendOperatorEvent(ctx context.Context, config LocalAuditLogConfig, logger *slog.Logger, ev AuditEvent) (err error) {
	if ev.Actor.Type != db.ActorOperator {
		return fmt.Errorf("observability: operator audit event has actor type %q, want %s", ev.Actor.Type, db.ActorOperator)
	}
	if config.Shipping {
		return errors.New("observability: operator audit events are not shipped")
	}
	auditLog, err := NewLocalAuditLog(config, prometheus.NewRegistry(), logger)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), config.AppendTimeout)
		defer cancel()
		err = errors.Join(err, auditLog.Close(closeCtx))
	}()
	return auditLog.Append(ctx, ev)
}

type localAuditMetrics struct {
	writeFailures prometheus.Counter
	writeDuration prometheus.Observer
	diskUsage     prometheus.Gauge
	rotatedByCap  prometheus.Counter
}

func newLocalAuditMetrics(registerer prometheus.Registerer, component string) (localAuditMetrics, error) {
	labels := []string{FieldComponent}
	failures, err := registerCollector(registerer, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricNamespace, Subsystem: "observability", Name: "audit_local_write_failures_total",
		Help: "Local audit appends that failed, including appends rejected because the queue was full and appends that timed out.",
	}, labels))
	if err != nil {
		return localAuditMetrics{}, err
	}
	duration, err := registerCollector(registerer, prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: metricNamespace, Subsystem: "observability", Name: "audit_local_write_duration_seconds",
		Help:    "Time from enqueueing a local audit append until its fsync result.",
		Buckets: prometheus.DefBuckets,
	}, labels))
	if err != nil {
		return localAuditMetrics{}, err
	}
	usage, err := registerCollector(registerer, prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: metricNamespace, Subsystem: "observability", Name: "audit_local_disk_usage_ratio",
		Help: "Size of the local audit files divided by maxTotalSize.",
	}, labels))
	if err != nil {
		return localAuditMetrics{}, err
	}
	rotated, err := registerCollector(registerer, prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricNamespace, Subsystem: "observability", Name: "audit_local_rotated_by_cap_total",
		Help: "Local audit files deleted to stay within maxTotalSize.",
	}, labels))
	if err != nil {
		return localAuditMetrics{}, err
	}
	return localAuditMetrics{
		writeFailures: failures.WithLabelValues(component),
		writeDuration: duration.WithLabelValues(component),
		diskUsage:     usage.WithLabelValues(component),
		rotatedByCap:  rotated.WithLabelValues(component),
	}, nil
}
