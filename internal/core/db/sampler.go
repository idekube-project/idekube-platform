package db

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// auditSinkConsumerPrefix names the durable cursors that follow the audit sink configuration.
const auditSinkConsumerPrefix = "audit.sink."

// WatermarkBlocker is the transaction holding the oldest running transaction id, which pins the commit watermark. It
// identifies the session for logs without its statement text; Prepared is set for a prepared transaction.
type WatermarkBlocker struct {
	Database        string
	ApplicationName string
	Started         time.Time
	Prepared        bool
}

type SampleReport struct {
	// Blocker is nil when no transaction holds a transaction id, or when the platform role may not see the session.
	Blocker *WatermarkBlocker
	// UnregisteredCursors are audit sink cursors that the configuration no longer names; they still hold back cleanup.
	UnregisteredCursors []string
	Generation          int64
}

// Sampler refreshes the gauges that need database queries. The global lease holder calls Sample periodically, so
// scrapes never query the database, and Reset when it stops leading.
type Sampler struct {
	runner              TxRunner
	rows                *prometheus.GaugeVec
	oldestRowAge        clearableGauge
	watermarkLag        clearableGauge
	blockerAge          clearableGauge
	consumerLag         *prometheus.GaugeVec
	unregisteredCursors clearableGauge
	noDurableConsumer   clearableGauge
	generation          clearableGauge
}

func NewSampler(runner TxRunner, registerer prometheus.Registerer) (*Sampler, error) {
	if runner == nil {
		return nil, errors.New("db: sampler needs a TxRunner")
	}
	s := &Sampler{runner: runner}
	var err error
	if s.rows, err = registerCollector(registerer, prometheus.NewGaugeVec(gaugeOpts("outbox_rows",
		"Rows in the outbox, by category."), []string{"category"})); err != nil {
		return nil, err
	}
	for _, g := range []struct {
		target *clearableGauge
		name   string
		help   string
	}{
		{&s.oldestRowAge, "outbox_oldest_row_age_seconds", "Age of the oldest outbox row."},
		{&s.watermarkLag, "outbox_watermark_lag_seconds", "Age of the oldest committed outbox row that readers cannot see yet because an older transaction is still running."},
		{&s.blockerAge, "outbox_watermark_blocker_age_seconds", "How long the transaction holding the oldest running transaction id has been running."},
		{&s.unregisteredCursors, "outbox_unregistered_cursors", "Audit sink cursors that the configuration no longer names."},
		{&s.generation, "generation", "Current database generation."},
	} {
		if *g.target, err = newClearableGauge(registerer, g.name, g.help); err != nil {
			return nil, err
		}
	}
	if s.consumerLag, err = registerCollector(registerer, prometheus.NewGaugeVec(gaugeOpts("outbox_consumer_lag",
		"Outbox rows after a durable cursor and below the commit watermark, by consumer."), []string{"consumer"})); err != nil {
		return nil, err
	}
	if s.noDurableConsumer, err = newNoDurableConsumerGauge(registerer); err != nil {
		return nil, err
	}
	return s, nil
}

// Sample reads every gauge in one read-only transaction. expectedSinkConsumers are the audit.sink.<name> consumers
// the current configuration defines.
func (s *Sampler) Sample(ctx context.Context, expectedSinkConsumers []string) (SampleReport, error) {
	expected := map[string]bool{}
	for _, name := range expectedSinkConsumers {
		if !strings.HasPrefix(name, auditSinkConsumerPrefix) || validateConsumer(name) != nil {
			return SampleReport{}, fmt.Errorf("db: %q is not an audit sink consumer name", name)
		}
		expected[name] = true
	}
	var report SampleReport
	var rows map[string]float64
	var lags map[string]float64
	var oldest, lag, blockerAge float64
	err := s.runner.InTx(ctx, TxOptions{ReadOnly: true}, func(ctx context.Context, tx Tx) error {
		var err error
		if report.Generation, err = sampleGeneration(ctx, tx); err != nil {
			return err
		}
		if rows, oldest, lag, err = sampleOutbox(ctx, tx); err != nil {
			return err
		}
		if lags, err = sampleConsumerLag(ctx, tx); err != nil {
			return err
		}
		report.Blocker, blockerAge, err = sampleBlocker(ctx, tx)
		return err
	})
	if err != nil {
		return SampleReport{}, err
	}
	for consumer := range lags {
		if strings.HasPrefix(consumer, auditSinkConsumerPrefix) && !expected[consumer] {
			report.UnregisteredCursors = append(report.UnregisteredCursors, consumer)
		}
	}
	sort.Strings(report.UnregisteredCursors)

	for _, category := range []OutboxCategory{OutboxDomain, OutboxAudit} {
		s.rows.WithLabelValues(string(category)).Set(rows[string(category)])
	}
	s.oldestRowAge.set(oldest)
	s.watermarkLag.set(lag)
	s.blockerAge.set(blockerAge)
	s.consumerLag.Reset()
	for consumer, n := range lags {
		s.consumerLag.WithLabelValues(consumer).Set(n)
	}
	s.unregisteredCursors.set(float64(len(report.UnregisteredCursors)))
	if len(lags) == 0 {
		s.noDurableConsumer.set(1)
	} else {
		s.noDurableConsumer.set(0)
	}
	s.generation.set(float64(report.Generation))
	return report, nil
}

// Reset stops exporting every sampled gauge until the next Sample, so a replica that no longer leads does not keep
// reporting the values of its last sample.
func (s *Sampler) Reset() {
	s.rows.Reset()
	s.consumerLag.Reset()
	for _, g := range []clearableGauge{s.oldestRowAge, s.watermarkLag, s.blockerAge, s.unregisteredCursors, s.noDurableConsumer, s.generation} {
		g.clear()
	}
}

func sampleGeneration(ctx context.Context, tx Tx) (int64, error) {
	head, err := readHead(ctx, tx)
	if err != nil {
		return 0, err
	}
	return *head.generation, nil
}

func sampleOutbox(ctx context.Context, tx Tx) (map[string]float64, float64, float64, error) {
	rows := map[string]float64{}
	r, err := tx.Query(ctx, "SELECT category, count(*) FROM outbox GROUP BY category")
	if err != nil {
		return nil, 0, 0, fmt.Errorf("db: count outbox rows: %w", err)
	}
	defer r.Close()
	for r.Next() {
		var category string
		var n int64
		if err := r.Scan(&category, &n); err != nil {
			return nil, 0, 0, fmt.Errorf("db: count outbox rows: %w", err)
		}
		rows[category] = float64(n)
	}
	if err := r.Err(); err != nil {
		return nil, 0, 0, fmt.Errorf("db: count outbox rows: %w", err)
	}
	below := WatermarkPredicate("generation", "txid")
	var oldest, lag float64
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(EXTRACT(EPOCH FROM now() - min(created_at)), 0)::float8,
		       COALESCE(EXTRACT(EPOCH FROM now() - min(created_at) FILTER (WHERE NOT (`+below.SQL+`))), 0)::float8
		  FROM outbox`, below.Args...).Scan(&oldest, &lag)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("db: read outbox ages: %w", err)
	}
	return rows, max(oldest, 0), max(lag, 0), nil
}

func sampleConsumerLag(ctx context.Context, tx Tx) (map[string]float64, error) {
	below := WatermarkPredicate("o.generation", "o.txid")
	r, err := tx.Query(ctx, `
		SELECT c.consumer,
		       (SELECT count(*) FROM outbox o
		         WHERE (o.generation, o.txid, o.id) > (c.last_generation, c.last_txid, c.last_id) AND (`+below.SQL+`))
		  FROM outbox_cursors c`, below.Args...)
	if err != nil {
		return nil, fmt.Errorf("db: read outbox consumer lag: %w", err)
	}
	defer r.Close()
	lags := map[string]float64{}
	for r.Next() {
		var consumer string
		var n int64
		if err := r.Scan(&consumer, &n); err != nil {
			return nil, fmt.Errorf("db: read outbox consumer lag: %w", err)
		}
		lags[consumer] = float64(n)
	}
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("db: read outbox consumer lag: %w", err)
	}
	return lags, nil
}

// sampleBlocker finds the oldest transaction id still running anywhere on the instance, in a session or prepared.
// Sessions of other roles are visible only with pg_read_all_stats.
func sampleBlocker(ctx context.Context, tx Tx) (*WatermarkBlocker, float64, error) {
	var b WatermarkBlocker
	var age float64
	err := tx.QueryRow(ctx, `
		SELECT database, application_name, started, prepared, EXTRACT(EPOCH FROM now() - started)::float8
		  FROM (SELECT COALESCE(datname, '') AS database, COALESCE(application_name, '') AS application_name,
		               xact_start AS started, false AS prepared, age(backend_xid) AS xid_age
		          FROM pg_stat_activity WHERE backend_xid IS NOT NULL AND xact_start IS NOT NULL
		        UNION ALL
		        SELECT database, '', prepared, true, age(transaction)
		          FROM pg_prepared_xacts) AS holders
		 ORDER BY xid_age DESC LIMIT 1`).Scan(&b.Database, &b.ApplicationName, &b.Started, &b.Prepared, &age)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("db: find watermark blocker: %w", err)
	}
	return &b, max(age, 0), nil
}
