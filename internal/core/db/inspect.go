package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Setting is one PostgreSQL setting; Visible is false when this PostgreSQL version lacks it or the platform role may
// not read it.
type Setting[T any] struct {
	Value   T
	Visible bool
}

type PreparedTransaction struct {
	Database string
	Prepared time.Time
}

// ServerInspection describes the PostgreSQL instance for the operator's pre-upgrade check.
type ServerInspection struct {
	MaxPreparedTransactions Setting[int]
	ArchiveMode             Setting[string]
	WALLevel                Setting[string]
	ArchiveCommand          Setting[string]
	ArchiveLibrary          Setting[string]
	// ArchiveTimeout is 0 when the setting disables forced WAL switches.
	ArchiveTimeout Setting[time.Duration]
	// PreparedTransactions are every prepared transaction on the instance, oldest first.
	PreparedTransactions []PreparedTransaction
	// OldestTransaction is nil when no transaction holds a transaction id, or when the platform role may not see it.
	OldestTransaction *WatermarkBlocker
}

// identityQuery reads what identifies the database across a restore or a switchover.
const identityQuery = `SELECT (pg_control_system()).system_identifier, (pg_control_checkpoint()).timeline_id::bigint,
	(SELECT oid::bigint FROM pg_database WHERE datname = current_database())`

// InspectServer reads settings through pg_settings, which omits settings the role may not read instead of failing.
func InspectServer(ctx context.Context, runner TxRunner) (ServerInspection, error) {
	var inspection ServerInspection
	err := runner.InTx(ctx, TxOptions{ReadOnly: true}, func(ctx context.Context, tx Tx) error {
		if err := inspectSettings(ctx, tx, &inspection); err != nil {
			return err
		}
		var err error
		if inspection.PreparedTransactions, err = preparedTransactions(ctx, tx); err != nil {
			return err
		}
		inspection.OldestTransaction, _, err = sampleBlocker(ctx, tx)
		return err
	})
	if err != nil {
		return ServerInspection{}, err
	}
	return inspection, nil
}

func inspectSettings(ctx context.Context, tx Tx, inspection *ServerInspection) error {
	text := map[string]*Setting[string]{
		"archive_mode":    &inspection.ArchiveMode,
		"wal_level":       &inspection.WALLevel,
		"archive_command": &inspection.ArchiveCommand,
		"archive_library": &inspection.ArchiveLibrary,
	}
	names := []string{"max_prepared_transactions", "archive_timeout"}
	for name := range text {
		names = append(names, name)
	}
	rows, err := tx.Query(ctx, "SELECT name, setting, COALESCE(unit, '') FROM pg_settings WHERE name = ANY($1)", names)
	if err != nil {
		return fmt.Errorf("db: read server settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, value, unit string
		if err := rows.Scan(&name, &value, &unit); err != nil {
			return fmt.Errorf("db: read server settings: %w", err)
		}
		switch name {
		case "max_prepared_transactions":
			n, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("db: setting %s = %q: %w", name, value, err)
			}
			inspection.MaxPreparedTransactions = Setting[int]{Value: n, Visible: true}
		case "archive_timeout":
			d, err := settingDuration(value, unit)
			if err != nil {
				return fmt.Errorf("db: setting %s: %w", name, err)
			}
			inspection.ArchiveTimeout = Setting[time.Duration]{Value: d, Visible: true}
		default:
			*text[name] = Setting[string]{Value: value, Visible: true}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("db: read server settings: %w", err)
	}
	return nil
}

func settingDuration(value, unit string) (time.Duration, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number: %w", value, err)
	}
	switch unit {
	case "ms":
		return time.Duration(n) * time.Millisecond, nil
	case "s":
		return time.Duration(n) * time.Second, nil
	case "min":
		return time.Duration(n) * time.Minute, nil
	}
	return 0, fmt.Errorf("unknown time unit %q", unit)
}

func preparedTransactions(ctx context.Context, tx Tx) ([]PreparedTransaction, error) {
	rows, err := tx.Query(ctx, "SELECT COALESCE(database, ''), prepared FROM pg_prepared_xacts ORDER BY prepared")
	if err != nil {
		return nil, fmt.Errorf("db: read prepared transactions: %w", err)
	}
	defer rows.Close()
	var prepared []PreparedTransaction
	for rows.Next() {
		var p PreparedTransaction
		if err := rows.Scan(&p.Database, &p.Prepared); err != nil {
			return nil, fmt.Errorf("db: read prepared transactions: %w", err)
		}
		prepared = append(prepared, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: read prepared transactions: %w", err)
	}
	return prepared, nil
}

// CheckIdentityDetection runs the database identity query in its own transaction. An error means the platform role
// cannot recognize a restored or switched-over database by its identity.
func CheckIdentityDetection(ctx context.Context, runner TxRunner) error {
	return runner.InTx(ctx, TxOptions{ReadOnly: true}, func(ctx context.Context, tx Tx) error {
		var systemIdentifier, timeline, databaseOID *int64
		if err := tx.QueryRow(ctx, identityQuery).Scan(&systemIdentifier, &timeline, &databaseOID); err != nil {
			return fmt.Errorf("db: read the database identity: %w", err)
		}
		if systemIdentifier == nil || timeline == nil || databaseOID == nil {
			return errors.New("db: the database identity query returned NULL")
		}
		return nil
	})
}
