package bus

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"
)

// ErrUnavailable is returned when a bus or its Valkey client is not configured.
var ErrUnavailable = errors.New("valkey bus unavailable")

// ErrStreamFull is returned by StreamAddBounded when the stream is already at
// or above its capacity and cannot accept another entry without evicting
// existing data.
var ErrStreamFull = errors.New("valkey stream full")

// streamAddBounded appends an entry only while XLEN < maxLen so a full stream
// applies backpressure instead of blindly evicting unpersisted entries.
//
// KEYS: stream key.
// ARGV: maxLen, followed by alternating field and value strings.
var streamAddBounded = valkey.NewLuaScript(`
local maxLen = tonumber(ARGV[1])
if not maxLen or maxLen <= 0 then
  return redis.error_reply('ERR invalid maxLen')
end
if redis.call('XLEN', KEYS[1]) >= maxLen then
  return false
end
return redis.call('XADD', KEYS[1], '*', unpack(ARGV, 2))
`)

// StreamEntry is one entry read from a Valkey Stream.
type StreamEntry struct {
	ID     string
	Values map[string]string
}

// StreamKey returns the namespaced Valkey key for stream.
func (b *Bus) StreamKey(stream string) string {
	return b.Key("stream", stream)
}

// IsNoGroup reports whether err indicates the stream or consumer group does
// not exist (e.g. after a Valkey restart or flush), so callers can recreate it.
func IsNoGroup(err error) bool {
	return err != nil && strings.Contains(err.Error(), "NOGROUP")
}

// StreamAdd appends values to stream and returns the generated entry ID.
// When maxLen > 0, the stream is approximately trimmed (MAXLEN ~) on write so
// an unconsumed stream never grows unboundedly.
func (b *Bus) StreamAdd(ctx context.Context, stream string, maxLen int64, values map[string]string) (string, error) {
	if b == nil || b.Client == nil {
		observeStreamOp("add", time.Time{}, ErrUnavailable)
		return "", ErrUnavailable
	}
	if len(values) == 0 {
		err := errors.New("stream entry must have at least one field")
		observeStreamOp("add", time.Time{}, err)
		return "", err
	}
	started := time.Now()
	key := b.StreamKey(stream)
	var (
		id  string
		err error
	)
	if maxLen > 0 {
		fv := b.Client.B().Xadd().Key(key).Maxlen().Almost().Threshold(strconv.FormatInt(maxLen, 10)).Id("*").FieldValue()
		for k, v := range values {
			fv = fv.FieldValue(k, v)
		}
		id, err = b.Client.Do(ctx, fv.Build()).ToString()
	} else {
		fv := b.Client.B().Xadd().Key(key).Id("*").FieldValue()
		for k, v := range values {
			fv = fv.FieldValue(k, v)
		}
		id, err = b.Client.Do(ctx, fv.Build()).ToString()
	}
	observeStreamOp("add", started, err)
	return id, err
}

func boundedStreamArgs(maxLen int64, fields map[string]string) []string {
	args := make([]string, 1, 1+2*len(fields))
	args[0] = strconv.FormatInt(maxLen, 10)
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		args = append(args, k, fields[k])
	}
	return args
}

// StreamAddBounded appends fields to stream and returns the generated entry ID
// only while XLEN < maxLen. When the stream is already at capacity it returns
// ErrStreamFull without evicting existing entries.
func (b *Bus) StreamAddBounded(ctx context.Context, stream string, maxLen int64, fields map[string]string) (string, error) {
	if b == nil || b.Client == nil {
		observeStreamOp("add_bounded", time.Time{}, ErrUnavailable)
		return "", ErrUnavailable
	}
	if maxLen <= 0 {
		err := errors.New("stream maxLen must be positive")
		observeStreamOp("add_bounded", time.Time{}, err)
		return "", err
	}
	if len(fields) == 0 {
		err := errors.New("stream entry must have at least one field")
		observeStreamOp("add_bounded", time.Time{}, err)
		return "", err
	}
	started := time.Now()
	id, err := streamAddBounded.Exec(ctx, b.Client, []string{b.StreamKey(stream)}, boundedStreamArgs(maxLen, fields)).ToString()
	if valkey.IsValkeyNil(err) {
		observeStreamOp("add_bounded", started, ErrStreamFull)
		return "", ErrStreamFull
	}
	observeStreamOp("add_bounded", started, err)
	if err != nil {
		return "", err
	}
	return id, nil
}

// StreamGroupCreate ensures consumer group exists on stream starting at startID
// (defaulting to "0" when empty; pass "$" for new entries only). If the stream
// does not yet exist it is created (MKSTREAM); if the group already exists
// (BUSYGROUP) the call succeeds idempotently.
func (b *Bus) StreamGroupCreate(ctx context.Context, stream, group, startID string) error {
	if b == nil || b.Client == nil {
		observeStreamOp("group_create", time.Time{}, ErrUnavailable)
		return ErrUnavailable
	}
	if startID == "" {
		startID = "0"
	}
	started := time.Now()
	cmd := b.Client.B().XgroupCreate().Key(b.StreamKey(stream)).Group(group).Id(startID).Mkstream().Build()
	err := b.Client.Do(ctx, cmd).Error()
	if err != nil && strings.Contains(err.Error(), "BUSYGROUP") {
		err = nil
	}
	observeStreamOp("group_create", started, err)
	return err
}

// StreamReadGroup reads up to count entries for consumer in group from stream.
// Pass ">" (or empty) as id to read new undelivered entries, or "0" to inspect
// pending entries owned by consumer. When block > 0, Valkey waits up to block
// for entries; a timeout returns (nil, nil).
func (b *Bus) StreamReadGroup(ctx context.Context, stream, group, consumer, id string, count int64, block time.Duration) ([]StreamEntry, error) {
	if b == nil || b.Client == nil {
		observeStreamOp("read_group", time.Time{}, ErrUnavailable)
		return nil, ErrUnavailable
	}
	if id == "" {
		id = ">"
	}
	started := time.Now()
	key := b.StreamKey(stream)
	g := b.Client.B().Xreadgroup().Group(group, consumer)
	var cmd valkey.Completed
	switch {
	case count > 0 && block > 0:
		cmd = g.Count(count).Block(max(int64(1), block.Milliseconds())).Streams().Key(key).Id(id).Build()
	case count > 0:
		cmd = g.Count(count).Streams().Key(key).Id(id).Build()
	case block > 0:
		cmd = g.Block(max(int64(1), block.Milliseconds())).Streams().Key(key).Id(id).Build()
	default:
		cmd = g.Streams().Key(key).Id(id).Build()
	}
	res, err := b.Client.Do(ctx, cmd).AsXRead()
	if err != nil {
		if valkey.IsValkeyNil(err) {
			observeStreamOp("read_group", started, nil)
			return nil, nil
		}
		observeStreamOp("read_group", started, err)
		return nil, err
	}
	observeStreamOp("read_group", started, nil)
	raw := res[key]
	if len(raw) == 0 {
		return nil, nil
	}
	entries := make([]StreamEntry, len(raw))
	for i, e := range raw {
		entries[i] = StreamEntry{ID: e.ID, Values: e.FieldValues}
	}
	return entries, nil
}

// StreamAck acknowledges processed entry IDs in group on stream and returns the
// number of entries acknowledged.
func (b *Bus) StreamAck(ctx context.Context, stream, group string, ids ...string) (int64, error) {
	if b == nil || b.Client == nil {
		observeStreamOp("ack", time.Time{}, ErrUnavailable)
		return 0, ErrUnavailable
	}
	if len(ids) == 0 {
		return 0, nil
	}
	started := time.Now()
	cmd := b.Client.B().Xack().Key(b.StreamKey(stream)).Group(group).Id(ids...).Build()
	n, err := b.Client.Do(ctx, cmd).AsInt64()
	observeStreamOp("ack", started, err)
	return n, err
}

// StreamDel removes entry IDs from stream (XDEL). It is a no-op when ids is
// empty.
func (b *Bus) StreamDel(ctx context.Context, stream string, ids ...string) error {
	if b == nil || b.Client == nil {
		observeStreamOp("del", time.Time{}, ErrUnavailable)
		return ErrUnavailable
	}
	if len(ids) == 0 {
		return nil
	}
	started := time.Now()
	cmd := b.Client.B().Xdel().Key(b.StreamKey(stream)).Id(ids...).Build()
	err := b.Client.Do(ctx, cmd).Error()
	observeStreamOp("del", started, err)
	return err
}

// StreamAutoClaim transfers ownership of pending entries in group that have
// been idle for at least minIdle to consumer, scanning from start (default
// "0-0"). It returns the claimed entries and the next scan cursor ("0-0" once
// the scan completes).
func (b *Bus) StreamAutoClaim(ctx context.Context, stream, group, consumer string, minIdle time.Duration, start string, count int64) ([]StreamEntry, string, error) {
	if b == nil || b.Client == nil {
		observeStreamOp("autoclaim", time.Time{}, ErrUnavailable)
		return nil, "", ErrUnavailable
	}
	if start == "" {
		start = "0-0"
	}
	started := time.Now()
	idleMs := max(int64(0), minIdle.Milliseconds())
	req := b.Client.B().Xautoclaim().Key(b.StreamKey(stream)).Group(group).Consumer(consumer).
		MinIdleTime(strconv.FormatInt(idleMs, 10)).Start(start)
	var cmd valkey.Completed
	if count > 0 {
		cmd = req.Count(count).Build()
	} else {
		cmd = req.Build()
	}
	arr, err := b.Client.Do(ctx, cmd).ToArray()
	if err != nil {
		observeStreamOp("autoclaim", started, err)
		return nil, "", err
	}
	if len(arr) < 2 {
		err = errors.New("unexpected XAUTOCLAIM response")
		observeStreamOp("autoclaim", started, err)
		return nil, "", err
	}
	nextStart, err := arr[0].ToString()
	if err != nil {
		observeStreamOp("autoclaim", started, err)
		return nil, "", err
	}
	rawItems, err := arr[1].ToArray()
	if err != nil {
		observeStreamOp("autoclaim", started, err)
		return nil, "", err
	}
	entries := make([]StreamEntry, 0, len(rawItems))
	for _, item := range rawItems {
		if item.IsNil() {
			continue
		}
		e, err := item.AsXRangeEntry()
		if err != nil {
			observeStreamOp("autoclaim", started, err)
			return nil, "", err
		}
		entries = append(entries, StreamEntry{ID: e.ID, Values: e.FieldValues})
	}
	observeStreamOp("autoclaim", started, nil)
	return entries, nextStart, nil
}

// StreamTrimMaxLen approximately trims stream to at most maxLen entries
// (XTRIM ... MAXLEN ~) and returns the number of entries removed.
func (b *Bus) StreamTrimMaxLen(ctx context.Context, stream string, maxLen int64) (int64, error) {
	if b == nil || b.Client == nil {
		observeStreamOp("trim", time.Time{}, ErrUnavailable)
		return 0, ErrUnavailable
	}
	if maxLen < 0 {
		maxLen = 0
	}
	started := time.Now()
	cmd := b.Client.B().Xtrim().Key(b.StreamKey(stream)).Maxlen().Almost().Threshold(strconv.FormatInt(maxLen, 10)).Build()
	n, err := b.Client.Do(ctx, cmd).AsInt64()
	observeStreamOp("trim", started, err)
	return n, err
}
