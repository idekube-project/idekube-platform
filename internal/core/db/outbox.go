package db

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

type OutboxCategory string

const (
	OutboxDomain OutboxCategory = "DOMAIN"
	OutboxAudit  OutboxCategory = "AUDIT"
)

func (c OutboxCategory) validate() error {
	switch c {
	case OutboxDomain, OutboxAudit:
		return nil
	}
	return fmt.Errorf("db: unknown outbox category %q", c)
}

// OutboxEvent is one outbox row. Append ignores Generation, TxID, and CreatedAt; reads fill them in, so
// (Generation, TxID, ID) is the event's position.
type OutboxEvent struct {
	ID         string
	Generation int64
	TxID       uint64
	Category   OutboxCategory
	Name       string
	// Payload is the proto encoding of the event message; it must never carry credentials in plaintext.
	Payload   []byte
	CreatedAt time.Time
}

type Outbox interface {
	// Append inserts ev in the caller's transaction and queues a wake-up carrying only ev.ID, delivered on commit. It
	// fails with ErrOutboxEventExists when the outbox already holds an event with ev.ID.
	Append(ctx context.Context, tx Tx, ev OutboxEvent) error
}

// ErrOutboxEventExists means the outbox already holds an event with the appended ID. Event IDs are unique, so it is the
// same event, appended by an earlier transaction, for example one whose commit was reported as failed but took effect.
var ErrOutboxEventExists = errors.New("db: the outbox already holds an event with this id")

const outboxPrimaryKey = "outbox_pkey"

// OutboxPosition orders outbox rows by (Generation, TxID, ID). The zero value precedes every row and, being of an older
// generation, is expired for broadcast readers.
type OutboxPosition struct {
	Generation int64
	TxID       uint64
	ID         string
}

type OutboxFilter struct {
	// Categories and NamePrefixes are each ignored when empty.
	Categories   []OutboxCategory
	NamePrefixes []string
}

type OutboxCursor interface {
	// Next locks the consumer's cursor row and returns the events after it below the commit watermark. It scans at most
	// limit rows; last is the last row scanned, including rows the filter dropped, so callers repeat until last stops moving.
	// A cursor behind the cleanup boundary fails with ErrPositionExpired: rows it has not read were deleted.
	Next(ctx context.Context, tx Tx, consumer string, filter OutboxFilter, limit int) (events []OutboxEvent, last OutboxPosition, err error)
	// Advance moves the cursor forward only, in the transaction that commits the batch's results.
	Advance(ctx context.Context, tx Tx, consumer string, pos OutboxPosition) error
	// Register starts the cursor at the current watermark; an existing cursor is left unchanged. It serializes with
	// cleanup, so a new cursor never starts behind rows cleanup deletes.
	Register(ctx context.Context, consumer string) error
	Unregister(ctx context.Context, consumer string) error
	// ReadFrom serves broadcast readers, which keep their position in memory. ErrPositionExpired means rows after pos
	// may be gone: rebuild from a full snapshot of the source tables.
	ReadFrom(ctx context.Context, tx Tx, pos OutboxPosition, filter OutboxFilter, limit int) (events []OutboxEvent, last OutboxPosition, err error)
	// CurrentPosition is the resume point for a full snapshot. Transactions run at READ COMMITTED, so call it before the
	// snapshot's reads in the same transaction: every row up to the position is then visible to those reads.
	CurrentPosition(ctx context.Context, tx Tx) (OutboxPosition, error)
}

var (
	ErrPositionExpired = errors.New("db: position is older than the outbox cleanup boundary or the current database generation")
	ErrPositionAhead   = errors.New("db: position is ahead of the current transaction id in the same generation")
)

const outboxPositionHeaderLen = 16

// Encode returns base64url(generation || txid || id), the opaque resume token handed to clients.
func (p OutboxPosition) Encode() string {
	b := make([]byte, outboxPositionHeaderLen, outboxPositionHeaderLen+len(p.ID))
	binary.BigEndian.PutUint64(b[0:8], uint64(p.Generation))
	binary.BigEndian.PutUint64(b[8:16], p.TxID)
	return base64.RawURLEncoding.EncodeToString(append(b, p.ID...))
}

func DecodeOutboxPosition(token string) (OutboxPosition, error) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return OutboxPosition{}, fmt.Errorf("db: malformed outbox position: %w", err)
	}
	if len(b) < outboxPositionHeaderLen {
		return OutboxPosition{}, errors.New("db: malformed outbox position: too short")
	}
	generation := int64(binary.BigEndian.Uint64(b[0:8]))
	id := string(b[outboxPositionHeaderLen:])
	if generation < 0 || !utf8.ValidString(id) {
		return OutboxPosition{}, errors.New("db: malformed outbox position")
	}
	return OutboxPosition{Generation: generation, TxID: binary.BigEndian.Uint64(b[8:16]), ID: id}, nil
}

// WatermarkPredicate selects rows that no in-flight transaction can still precede: rows of older database generations,
// and rows whose transaction id is below the oldest transaction still running. Every reader that resumes "after the last
// position" reads through it with a (generation, txid, id) position.
func WatermarkPredicate(generationColumn, txidColumn string) Fragment {
	// Scalar subqueries run once per statement; called directly, the functions would run for every row.
	return Fragment{SQL: generationColumn + " < (SELECT idk_db_generation()) OR " + txidColumn + " < (SELECT pg_snapshot_xmin(pg_current_snapshot()))"}
}

type outboxAppender struct{}

var _ Outbox = outboxAppender{}

func NewOutbox() Outbox {
	return outboxAppender{}
}

func (outboxAppender) Append(ctx context.Context, tx Tx, ev OutboxEvent) error {
	if tx == nil {
		return errors.New("db: outbox append without a transaction")
	}
	if !validULID(ev.ID) {
		return fmt.Errorf("db: outbox event id %q is not a lowercase ULID", ev.ID)
	}
	if err := ev.Category.validate(); err != nil {
		return err
	}
	if ev.Name == "" {
		return errors.New("db: outbox event without a name")
	}
	payload := ev.Payload
	if payload == nil {
		payload = []byte{}
	}
	_, err := tx.Exec(ctx, `
		WITH appended AS (
		  INSERT INTO outbox (id, category, event_name, payload) VALUES ($1, $2, $3, $4) RETURNING id
		)
		SELECT pg_notify('outbox', id) FROM appended`, ev.ID, string(ev.Category), ev.Name, payload)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == sqlStateUniqueViolation && pgErr.ConstraintName == outboxPrimaryKey {
		return fmt.Errorf("db: append outbox event %s %s: %w: %w", ev.Name, ev.ID, ErrOutboxEventExists, err)
	}
	if err != nil {
		return fmt.Errorf("db: append outbox event %s: %w", ev.Name, err)
	}
	return nil
}

const ulidAlphabet = "0123456789abcdefghjkmnpqrstvwxyz"

// validULID accepts the lowercase Crockford form; a first digit above 7 would overflow the 48-bit timestamp.
func validULID(s string) bool {
	if len(s) != 26 || s[0] > '7' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune(ulidAlphabet, rune(s[i])) {
			return false
		}
	}
	return true
}

type outboxFilterArgs struct {
	categories []string
	patterns   []string
}

func (f OutboxFilter) args() (outboxFilterArgs, error) {
	out := outboxFilterArgs{categories: []string{}, patterns: []string{}}
	for _, c := range f.Categories {
		if err := c.validate(); err != nil {
			return outboxFilterArgs{}, err
		}
		out.categories = append(out.categories, string(c))
	}
	for _, p := range f.NamePrefixes {
		if p == "" {
			return outboxFilterArgs{}, errors.New("db: empty outbox event name prefix")
		}
		out.patterns = append(out.patterns, likePrefix(p))
	}
	return out, nil
}

func likePrefix(prefix string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
}
