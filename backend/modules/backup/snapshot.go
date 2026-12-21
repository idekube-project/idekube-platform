package backup

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/zstd"

	"github.com/idekube-project/idekube-platform/backend/modules/worker"
)

const (
	// Cap zstd decoder window memory to protect restore against crafted
	// archives requesting multi-gigabyte decompression windows.
	maxZstdWindow = 32 << 20
	// Cap the JSON manifest header line and per-table section header line.
	maxManifestBytes  = 4 << 20
	maxTableNameBytes = 4 << 10
)

// A backup is a zstd stream of: a line of JSON, its manifest; then for each
// table a line with its name and the table as PostgreSQL's binary COPY
// writes it, in frames of a big-endian uint32 length and as many bytes, a
// frame of length zero ending it. It is taken in one snapshot of the
// database, so its tables agree.

// Format names what a backup is written as.
const Format = "idekube-backup/1"

// SequenceState records a PostgreSQL sequence's position so every sequence
// (identity, serial, or standalone) resumes cleanly after restore.
type SequenceState struct {
	LastValue int64 `json:"last_value"`
	IsCalled  bool  `json:"is_called"`
}

// Manifest says what a backup holds.
type Manifest struct {
	Format string    `json:"format"`
	Taken  time.Time `json:"taken"`
	// The schema it was taken of: the version of each set of migrations.
	Versions  map[string]int64         `json:"versions"`
	Tables    []string                 `json:"tables"`
	Sequences map[string]SequenceState `json:"sequences,omitempty"`
}

// schema is what a snapshot needs of the database's schema: the tables and
// the version of each set of migrations, which are the goose_* tables, left
// out of the data.
func schema(ctx context.Context, tx pgx.Tx) (tables []string, versions map[string]int64, err error) {
	rows, err := tx.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY tablename`)
	if err != nil {
		return nil, nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, nil, err
	}
	versions = map[string]int64{}
	var data []string
	for _, name := range names {
		if !strings.HasPrefix(name, "goose_") {
			data = append(data, name)
			continue
		}
		var version int64
		if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT coalesce(max(version_id), 0) FROM %s WHERE is_applied`,
			pgx.Identifier{name}.Sanitize())).Scan(&version); err != nil {
			return nil, nil, err
		}
		versions[strings.TrimPrefix(name, "goose_")] = version
	}
	return data, versions, nil
}

// sequences reads every non-goose sequence in current_schema() with its
// last_value and is_called state.
func sequences(ctx context.Context, tx pgx.Tx) (map[string]SequenceState, error) {
	rows, err := tx.Query(ctx, `SELECT sequencename::text FROM pg_sequences WHERE schemaname = current_schema() ORDER BY sequencename`)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := make(map[string]SequenceState, len(names))
	for _, name := range names {
		if strings.HasPrefix(name, "goose_") {
			continue
		}
		var state SequenceState
		if err := tx.QueryRow(ctx, fmt.Sprintf("SELECT last_value, is_called FROM %s", pgx.Identifier{name}.Sanitize())).
			Scan(&state.LastValue, &state.IsCalled); err != nil {
			return nil, fmt.Errorf("sequence %s: %w", name, err)
		}
		out[name] = state
	}
	return out, nil
}

// framer writes what is written to it as frames.
type framer struct{ w io.Writer }

func (f framer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := binary.Write(f.w, binary.BigEndian, uint32(len(p))); err != nil {
		return 0, err
	}
	return f.w.Write(p)
}

// Take writes a backup of the database to w.
func Take(ctx context.Context, pool *pgxpool.Pool, w io.Writer) (Manifest, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return Manifest{}, err
	}
	defer conn.Release()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Manifest{}, err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	// However big, the copy takes as long as it takes.
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = 0"); err != nil {
		return Manifest{}, err
	}
	tables, versions, err := schema(ctx, tx)
	if err != nil {
		return Manifest{}, err
	}
	seqs, err := sequences(ctx, tx)
	if err != nil {
		return Manifest{}, err
	}
	m := Manifest{Format: Format, Taken: time.Now().UTC(), Versions: versions, Tables: tables, Sequences: seqs}
	z, err := zstd.NewWriter(w)
	if err != nil {
		return m, err
	}
	head, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	if _, err := z.Write(append(head, '\n')); err != nil {
		return m, err
	}
	for _, table := range tables {
		if _, err := io.WriteString(z, table+"\n"); err != nil {
			return m, err
		}
		if _, err := tx.Conn().PgConn().CopyTo(ctx, framer{z},
			fmt.Sprintf("COPY %s TO STDOUT (FORMAT binary)", pgx.Identifier{table}.Sanitize())); err != nil {
			return m, fmt.Errorf("%s: %w", table, err)
		}
		if err := binary.Write(z, binary.BigEndian, uint32(0)); err != nil {
			return m, err
		}
	}
	return m, z.Close()
}

// unframer reads the frames of one table.
type unframer struct {
	r    *bufio.Reader
	left uint32
	done bool
}

func (u *unframer) Read(p []byte) (int, error) {
	for u.left == 0 {
		if u.done {
			return 0, io.EOF
		}
		if err := binary.Read(u.r, binary.BigEndian, &u.left); err != nil {
			return 0, err
		}
		if u.left == 0 {
			u.done = true
		}
	}
	n, err := u.r.Read(p[:min(len(p), int(u.left))])
	u.left -= uint32(n)
	return n, err
}

// ErrVersions is a backup of another schema than the database's.
var ErrVersions = errors.New("the backup was taken of another release's schema: restore it with the release that took it, then upgrade")

// readBoundedLine reads a '\n'-terminated line of at most maxBytes bytes from
// r without consuming past the newline or allocating unbounded memory.
func readBoundedLine(r *bufio.Reader, maxBytes int64) ([]byte, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		if int64(len(line)+len(frag)) > maxBytes {
			return nil, fmt.Errorf("line exceeds %d bytes", maxBytes)
		}
		line = append(line, frag...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, err
	}
}

// validateManifestTables verifies that manifestTables has no duplicates and
// equals the exact set of current schema tables before any table is truncated.
func validateManifestTables(manifestTables, schemaTables []string) error {
	if len(manifestTables) != len(schemaTables) {
		return fmt.Errorf("backup manifest lists %d tables, schema has %d", len(manifestTables), len(schemaTables))
	}
	allowed := make(map[string]struct{}, len(schemaTables))
	for _, t := range schemaTables {
		allowed[t] = struct{}{}
	}
	seen := make(map[string]struct{}, len(manifestTables))
	for _, t := range manifestTables {
		if t == "" {
			return errors.New("backup manifest contains an empty table name")
		}
		if _, dup := seen[t]; dup {
			return fmt.Errorf("backup manifest lists table %q more than once", t)
		}
		if _, ok := allowed[t]; !ok {
			return fmt.Errorf("the database has no table %s", t)
		}
		seen[t] = struct{}{}
	}
	return nil
}

// Restore replaces what the database holds with a backup, in one
// transaction: whatever fails, the database is left as it was. The schema
// must be the one the backup was taken of.
func Restore(ctx context.Context, pool *pgxpool.Pool, r io.Reader) (Manifest, error) {
	z, err := zstd.NewReader(r, zstd.WithDecoderMaxWindow(maxZstdWindow))
	if err != nil {
		return Manifest{}, err
	}
	defer z.Close()
	in := bufio.NewReaderSize(z, 64<<10)
	head, err := readBoundedLine(in, maxManifestBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("reading the manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(head, &m); err != nil || m.Format != Format {
		return m, fmt.Errorf("not a backup of the platform (%s)", Format)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return m, err
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return m, err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = 0"); err != nil {
		return m, err
	}
	tables, versions, err := schema(ctx, tx)
	if err != nil {
		return m, err
	}
	if !maps.Equal(versions, m.Versions) {
		return m, ErrVersions
	}
	if err := validateManifestTables(m.Tables, tables); err != nil {
		return m, err
	}
	// The foreign keys go while the tables are filled, whatever their order
	// and though some go round in a circle, and come back as they were,
	// which checks what was filled. Use pg_class.relname + pg_namespace so
	// non-public schemas are never misquoted.
	rows, err := tx.Query(ctx, `
		SELECT cl.relname::text, c.conname::text, pg_get_constraintdef(c.oid)
		FROM pg_constraint c
		JOIN pg_class cl ON cl.oid = c.conrelid
		JOIN pg_namespace ns ON ns.oid = cl.relnamespace
		WHERE c.contype = 'f' AND ns.nspname = current_schema()`)
	if err != nil {
		return m, err
	}
	type key struct{ table, name, definition string }
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (key, error) {
		var k key
		return k, row.Scan(&k.table, &k.name, &k.definition)
	})
	if err != nil {
		return m, err
	}
	for _, k := range keys {
		if _, err := tx.Exec(ctx, fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s",
			pgx.Identifier{k.table}.Sanitize(), pgx.Identifier{k.name}.Sanitize())); err != nil {
			return m, err
		}
	}
	quoted := make([]string, len(tables))
	for i, t := range tables {
		quoted[i] = pgx.Identifier{t}.Sanitize()
	}
	if _, err := tx.Exec(ctx, "TRUNCATE "+strings.Join(quoted, ", ")+" RESTART IDENTITY"); err != nil {
		return m, err
	}
	// Disable user triggers across all tables while loading rows so AFTER/BEFORE
	// INSERT triggers never mutate or duplicate restored data.
	for _, table := range tables {
		if _, err := tx.Exec(ctx, fmt.Sprintf("ALTER TABLE %s DISABLE TRIGGER USER", pgx.Identifier{table}.Sanitize())); err != nil {
			return m, fmt.Errorf("disable triggers on %s: %w", table, err)
		}
	}
	for _, wantTable := range m.Tables {
		rawName, err := readBoundedLine(in, maxTableNameBytes)
		if err != nil {
			return m, fmt.Errorf("reading table %s header: %w", wantTable, err)
		}
		table := strings.TrimSuffix(string(rawName), "\n")
		if table != wantTable {
			return m, fmt.Errorf("backup table section mismatch: got %q, want %q", table, wantTable)
		}
		u := &unframer{r: in}
		if _, err := tx.Conn().PgConn().CopyFrom(ctx, u,
			fmt.Sprintf("COPY %s FROM STDIN (FORMAT binary)", pgx.Identifier{table}.Sanitize())); err != nil {
			return m, fmt.Errorf("%s: %w", table, err)
		}
		if !u.done {
			return m, fmt.Errorf("%s: incomplete table frame stream", table)
		}
	}
	// Drain and verify clean zstd EOF (validating frame checksum and rejecting
	// truncated streams or trailing bytes) before committing.
	extra, err := io.ReadAll(io.LimitReader(in, 1))
	if err != nil {
		return m, fmt.Errorf("verifying backup stream end: %w", err)
	}
	if len(extra) > 0 {
		return m, errors.New("unexpected trailing data after backup tables")
	}
	for _, table := range tables {
		if _, err := tx.Exec(ctx, fmt.Sprintf("ALTER TABLE %s ENABLE TRIGGER USER", pgx.Identifier{table}.Sanitize())); err != nil {
			return m, fmt.Errorf("enable triggers on %s: %w", table, err)
		}
	}
	for _, k := range keys {
		if _, err := tx.Exec(ctx, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s",
			pgx.Identifier{k.table}.Sanitize(), pgx.Identifier{k.name}.Sanitize(), k.definition)); err != nil {
			return m, fmt.Errorf("%s of %s: %w", k.name, k.table, err)
		}
	}
	if err := restoreSequences(ctx, tx, m.Sequences); err != nil {
		return m, err
	}
	// A snapshot captures the run writing it before the upload finishes.
	if slices.Contains(tables, "backup_runs") {
		if _, err := tx.Exec(ctx, `UPDATE backup_runs SET
			status = CASE WHEN name = '' THEN 'failed' ELSE 'done' END,
			finished_at = now() WHERE status = 'running'`); err != nil {
			return m, fmt.Errorf("finishing restored backup runs: %w", err)
		}
	}
	// Rotate the persistent restore fence atomically inside the restore
	// transaction so every agent that observed pre-restore state enters
	// maintenance on reconnect even within the same 1-minute epoch window.
	if slices.Contains(tables, "worker_state") && slices.Contains(tables, "workers") {
		if _, err := worker.RotateRestoreFence(ctx, tx); err != nil {
			return m, fmt.Errorf("rotating restore fence: %w", err)
		}
	}
	return m, tx.Commit(ctx)
}

func restoreSequences(ctx context.Context, tx pgx.Tx, saved map[string]SequenceState) error {
	rows, err := tx.Query(ctx, `SELECT sequencename::text FROM pg_sequences WHERE schemaname = current_schema() ORDER BY sequencename`)
	if err != nil {
		return err
	}
	existing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	restored := make(map[string]bool, len(existing))
	for _, name := range existing {
		if state, ok := saved[name]; ok {
			if _, err := tx.Exec(ctx, "SELECT setval(format('%I.%I', current_schema(), $1::text), $2, $3)",
				name, state.LastValue, state.IsCalled); err != nil {
				return fmt.Errorf("sequence %s: %w", name, err)
			}
			restored[name] = true
		}
	}
	if len(restored) == len(existing) {
		return nil
	}
	// Fallback for legacy backups created before manifest sequence capture:
	// advance any serial/identity sequence not explicitly listed in manifest.
	colRows, err := tx.Query(ctx, `
		SELECT table_name::text, column_name::text FROM information_schema.columns
		WHERE table_schema = current_schema() AND (is_identity = 'YES' OR column_default LIKE 'nextval(%')`)
	if err != nil {
		return err
	}
	type column struct{ table, name string }
	columns, err := pgx.CollectRows(colRows, func(row pgx.CollectableRow) (column, error) {
		var c column
		return c, row.Scan(&c.table, &c.name)
	})
	if err != nil {
		return err
	}
	for _, c := range columns {
		var seqName *string
		if err := tx.QueryRow(ctx, "SELECT pg_get_serial_sequence(format('%I.%I', current_schema(), $1::text), $2::text)", c.table, c.name).
			Scan(&seqName); err != nil {
			return fmt.Errorf("%s.%s: %w", c.table, c.name, err)
		}
		if seqName == nil {
			continue
		}
		bare := *seqName
		if _, after, ok := strings.Cut(bare, "."); ok {
			bare = after
		}
		bare = strings.Trim(bare, `"`)
		if restored[bare] {
			continue
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(
			"SELECT setval($1, coalesce((SELECT max(%s) FROM %s), 0) + 1, false)",
			pgx.Identifier{c.name}.Sanitize(), pgx.Identifier{c.table}.Sanitize()), *seqName); err != nil {
			return fmt.Errorf("%s.%s: %w", c.table, c.name, err)
		}
	}
	return nil
}
