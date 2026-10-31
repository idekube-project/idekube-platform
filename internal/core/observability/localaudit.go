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
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

var (
	ErrLocalAuditQueueFull  = errors.New("observability: local audit queue is full")
	ErrLocalAuditCapReached = errors.New("observability: unshipped local audit data reached maxTotalSize")
	ErrLocalAuditClosed     = errors.New("observability: local audit log is closed")
)

var (
	auditComponentPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	auditInstancePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
)

// LocalAuditLogConfig configures one process's local audit files. Shipping selects the gateway behavior:
// files are read back by cursor, and data the cursor has not passed is never deleted.
type LocalAuditLogConfig struct {
	Dir                    string
	Component              string
	Instance               string
	Shipping               bool
	QueueSize              int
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

type appendRequest struct {
	line []byte
	done chan error
}

// LocalAuditLog appends audit events to local JSONL files. One writer goroutine owns the open file and is the
// only goroutine that creates, grows, or deletes files; Append callers hand it lines through a bounded queue
// and wait for the group-commit fsync. ReadFrom and Commit run on the caller's goroutine and share the file
// list and the committed cursor with the writer under mu.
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
	probeMu  sync.Mutex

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
	files, err := scanAuditFiles(fsys, config.Dir, config.Component)
	if err != nil {
		return nil, err
	}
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
	l.updateUsage()
	go l.run()
	return l, nil
}

// Append writes ev and returns once it is fsynced. Any error means the event may not be durable and the
// caller must fail closed; queue overflow is such an error, never a silent drop.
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
	request := &appendRequest{line: append(line, '\n'), done: make(chan error, 1)}
	started := time.Now()
	if err := l.enqueue(request); err != nil {
		return err
	}
	select {
	case err := <-request.done:
		l.metrics.writeDuration.Observe(time.Since(started).Seconds())
		return err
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
		l.recordOutcome(ErrLocalAuditQueueFull)
		return ErrLocalAuditQueueFull
	}
}

// Close stops accepting appends, writes every append already queued, and closes the active file.
func (l *LocalAuditLog) Close() error {
	l.queueMu.Lock()
	if !l.closed {
		l.closed = true
		close(l.requests)
	}
	l.queueMu.Unlock()
	<-l.stopped
	return l.closeErr
}

func (l *LocalAuditLog) isClosed() bool {
	l.queueMu.RLock()
	defer l.queueMu.RUnlock()
	return l.closed
}

// CheckReady fails once UnhealthyAfterFailures appends in a row have failed. A successful append clears it, and
// so does a successful durability probe of the directory, because a replica taken out of service gets no appends.
func (l *LocalAuditLog) CheckReady(context.Context) error {
	failure := l.writeFailure()
	if failure == nil {
		return nil
	}
	if err := l.probeDir(); err != nil {
		return fmt.Errorf("%w; directory probe: %w", failure, err)
	}
	l.recordOutcome(nil)
	l.logger.Info("local audit directory probe succeeded after write failures")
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

// probeDir creates, writes, fsyncs, and removes a probe file next to the audit files; it never touches them.
func (l *LocalAuditLog) probeDir() error {
	l.probeMu.Lock()
	defer l.probeMu.Unlock()
	path := filepath.Join(l.config.Dir, probeFilePrefix+l.config.Component)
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
	defer func() { err = errors.Join(err, auditLog.Close()) }()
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
		Help: "Local audit appends that failed, including appends rejected because the queue was full.",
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
