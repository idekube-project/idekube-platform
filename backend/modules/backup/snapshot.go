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
)

// A backup is a zstd stream of: a line of JSON, its manifest; then for each
// table a line with its name and the table as PostgreSQL's binary COPY
// writes it, in frames of a big-endian uint32 length and as many bytes, a
// frame of length zero ending it. It is taken in one snapshot of the
// database, so its tables agree.

// Format names what a backup is written as.
const Format = "idekube-backup/1"

// Manifest says what a backup holds.
type Manifest struct {
	Format string    `json:"format"`
	Taken  time.Time `json:"taken"`
	// The schema it was taken of: the version of each set of migrations.
	Versions map[string]int64 `json:"versions"`
	Tables   []string         `json:"tables"`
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
	m := Manifest{Format: Format, Taken: time.Now().UTC(), Versions: versions, Tables: tables}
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

// Restore replaces what the database holds with a backup, in one
// transaction: whatever fails, the database is left as it was. The schema
// must be the one the backup was taken of.
func Restore(ctx context.Context, pool *pgxpool.Pool, r io.Reader) (Manifest, error) {
	z, err := zstd.NewReader(r)
	if err != nil {
		return Manifest{}, err
	}
	defer z.Close()
	in := bufio.NewReaderSize(z, 1<<20)
	head, err := in.ReadBytes('\n')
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
	// The foreign keys go while the tables are filled, whatever their order
	// and though some go round in a circle, and come back as they were,
	// which checks what was filled.
	rows, err := tx.Query(ctx, `
		SELECT c.conrelid::regclass::text, c.conname::text, pg_get_constraintdef(c.oid) FROM pg_constraint c
		WHERE c.contype = 'f' AND c.connamespace = current_schema()::regnamespace`)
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
	for range m.Tables {
		name, err := in.ReadString('\n')
		if err != nil {
			return m, fmt.Errorf("reading a table's name: %w", err)
		}
		table := strings.TrimSuffix(name, "\n")
		if !slices.Contains(tables, table) {
			return m, fmt.Errorf("the database has no table %s", table)
		}
		if _, err := tx.Conn().PgConn().CopyFrom(ctx, &unframer{r: in},
			fmt.Sprintf("COPY %s FROM STDIN (FORMAT binary)", pgx.Identifier{table}.Sanitize())); err != nil {
			return m, fmt.Errorf("%s: %w", table, err)
		}
	}
	for _, k := range keys {
		if _, err := tx.Exec(ctx, fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s",
			pgx.Identifier{k.table}.Sanitize(), pgx.Identifier{k.name}.Sanitize(), k.definition)); err != nil {
			return m, fmt.Errorf("%s of %s: %w", k.name, k.table, err)
		}
	}
	// Identities go on from what the tables hold.
	rows, err = tx.Query(ctx, `
		SELECT table_name::text, column_name::text FROM information_schema.columns
		WHERE table_schema = current_schema() AND (is_identity = 'YES' OR column_default LIKE 'nextval(%')`)
	if err != nil {
		return m, err
	}
	type column struct{ table, name string }
	columns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (column, error) {
		var c column
		return c, row.Scan(&c.table, &c.name)
	})
	if err != nil {
		return m, err
	}
	for _, c := range columns {
		if _, err := tx.Exec(ctx, fmt.Sprintf(
			"SELECT setval(pg_get_serial_sequence($1, $2), coalesce((SELECT max(%s) FROM %s), 0) + 1, false)",
			pgx.Identifier{c.name}.Sanitize(), pgx.Identifier{c.table}.Sanitize()), c.table, c.name); err != nil {
			return m, fmt.Errorf("%s.%s: %w", c.table, c.name, err)
		}
	}
	return m, tx.Commit(ctx)
}
