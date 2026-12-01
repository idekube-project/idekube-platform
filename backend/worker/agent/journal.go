package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const (
	// keptLines bounds what the journal holds until it is sent: a link that is
	// down, or an agent that logs too much, drops the oldest.
	keptLines = 500
	// Deduplication and per-key rate limits prevent error storms from flooding
	// worker_agent_logs in PostgreSQL while keeping representative diagnostics.
	dedupWindow  = time.Minute
	dedupBurst   = 5
	dedupMaxKeys = 256
	maxAttrBytes = 2048
)

// Journal is a log handler that keeps, besides writing them, the records an
// agent logs, for its control plane to show its administrators.
type Journal struct {
	slog.Handler
	*journal
}

type logKey struct {
	level   string
	message string
}

type logWindow struct {
	start      time.Time
	emitted    int
	suppressed uint32
}

type journal struct {
	mu      sync.Mutex
	lines   []*workerv1.LogLine
	dropped uint32
	seen    map[logKey]*logWindow
}

func NewJournal(next slog.Handler) *Journal {
	return &Journal{Handler: next, journal: &journal{seen: map[logKey]*logWindow{}}}
}

func (j *Journal) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= slog.LevelInfo {
		now := record.Time
		if now.IsZero() {
			now = time.Now()
		}
		var attributes []string
		record.Attrs(func(a slog.Attr) bool {
			attributes = append(attributes, fmt.Sprintf("%s=%v", a.Key, a.Value.Any()))
			return true
		})
		key := logKey{level: record.Level.String(), message: record.Message}
		j.mu.Lock()
		if j.seen == nil {
			j.seen = map[logKey]*logWindow{}
		}
		w := j.seen[key]
		if w == nil {
			j.evictLocked(now)
			w = &logWindow{start: now}
			j.seen[key] = w
		} else if now.Sub(w.start) >= dedupWindow {
			if w.suppressed > 0 {
				attributes = append(attributes, fmt.Sprintf("suppressed=%d", w.suppressed))
			}
			w.start = now
			w.emitted = 0
			w.suppressed = 0
		}
		if w.emitted >= dedupBurst {
			w.suppressed++
			j.dropped++
		} else {
			w.emitted++
			attrs := strings.Join(attributes, " ")
			if len(attrs) > maxAttrBytes {
				attrs = attrs[:maxAttrBytes] + "..."
			}
			j.lines = append(j.lines, &workerv1.LogLine{
				At: now.UnixMilli(), Level: key.level, Message: record.Message,
				Attributes: attrs,
			})
			if over := len(j.lines) - keptLines; over > 0 {
				j.lines, j.dropped = j.lines[over:], j.dropped+uint32(over)
			}
		}
		j.mu.Unlock()
	}
	return j.Handler.Handle(ctx, record)
}

func (j *journal) evictLocked(now time.Time) {
	if len(j.seen) < dedupMaxKeys {
		return
	}
	for k, w := range j.seen {
		if now.Sub(w.start) >= dedupWindow {
			delete(j.seen, k)
		}
	}
	if len(j.seen) < dedupMaxKeys {
		return
	}
	var oldestKey logKey
	var oldest time.Time
	first := true
	for k, w := range j.seen {
		if first || w.start.Before(oldest) {
			oldestKey, oldest, first = k, w.start, false
		}
	}
	if !first {
		delete(j.seen, oldestKey)
	}
}

func (j *Journal) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Journal{Handler: j.Handler.WithAttrs(attrs), journal: j.journal}
}

func (j *Journal) WithGroup(name string) slog.Handler {
	return &Journal{Handler: j.Handler.WithGroup(name), journal: j.journal}
}

// take hands what was logged since it was last taken, and forgets it.
func (j *Journal) take() *workerv1.Logs {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	for k, w := range j.seen {
		if now.Sub(w.start) >= dedupWindow && w.suppressed == 0 {
			delete(j.seen, k)
		}
	}
	if len(j.lines) == 0 && j.dropped == 0 {
		return nil
	}
	logs := &workerv1.Logs{Lines: j.lines, Dropped: j.dropped}
	j.lines, j.dropped = nil, 0
	return logs
}

// putBack keeps lines that could not be sent, before what came since.
func (j *Journal) putBack(logs *workerv1.Logs) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lines = append(logs.Lines, j.lines...)
	j.dropped += logs.Dropped
	if over := len(j.lines) - keptLines; over > 0 {
		j.lines, j.dropped = j.lines[over:], j.dropped+uint32(over)
	}
}
