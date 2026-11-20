package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// keptLines bounds what the journal holds until it is sent: a link that is
// down, or an agent that logs too much, drops the oldest.
const keptLines = 500

// Journal is a log handler that keeps, besides writing them, the records an
// agent logs, for its control plane to show its administrators.
type Journal struct {
	slog.Handler
	*journal
}

type journal struct {
	mu      sync.Mutex
	lines   []*workerv1.LogLine
	dropped uint32
}

func NewJournal(next slog.Handler) *Journal {
	return &Journal{Handler: next, journal: &journal{}}
}

func (j *Journal) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= slog.LevelInfo {
		var attributes []string
		record.Attrs(func(a slog.Attr) bool {
			attributes = append(attributes, fmt.Sprintf("%s=%v", a.Key, a.Value.Any()))
			return true
		})
		j.mu.Lock()
		j.lines = append(j.lines, &workerv1.LogLine{
			At: record.Time.UnixMilli(), Level: record.Level.String(), Message: record.Message,
			Attributes: strings.Join(attributes, " "),
		})
		if over := len(j.lines) - keptLines; over > 0 {
			j.lines, j.dropped = j.lines[over:], j.dropped+uint32(over)
		}
		j.mu.Unlock()
	}
	return j.Handler.Handle(ctx, record)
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
