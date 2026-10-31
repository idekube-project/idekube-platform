package db_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

func TestOutboxPositionTokenRoundTrip(t *testing.T) {
	for _, pos := range []db.OutboxPosition{
		{},
		{Generation: 1, TxID: 734, ID: "01j9z3k6m8q2r5t7v9x1y3z5a7"},
		{Generation: 1 << 40, TxID: 1<<63 + 5, ID: ""},
		{Generation: 3, TxID: 9, ID: "ünïcode"},
	} {
		token := pos.Encode()
		if strings.ContainsAny(token, "+/=") {
			t.Errorf("token %q is not unpadded base64url", token)
		}
		got, err := db.DecodeOutboxPosition(token)
		if err != nil || got != pos {
			t.Errorf("DecodeOutboxPosition(%q) = %+v, %v; want %+v", token, got, err, pos)
		}
	}
}

func TestDecodeOutboxPositionRejectsMalformedTokens(t *testing.T) {
	raw := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	negative := append([]byte{0x80, 0, 0, 0, 0, 0, 0, 1}, make([]byte, 8)...)
	invalidUTF8 := append(make([]byte, 16), 0xff, 0xfe)
	for name, token := range map[string]string{
		"empty":               "",
		"not base64url":       "a+b/",
		"padded":              raw(make([]byte, 16)) + "==",
		"too short":           raw(make([]byte, 15)),
		"negative generation": raw(negative),
		"invalid UTF-8 id":    raw(invalidUTF8),
	} {
		if pos, err := db.DecodeOutboxPosition(token); err == nil {
			t.Errorf("%s: decoded %+v", name, pos)
		}
	}
}

// INV-OBS-006: the watermark admits older generations and transactions below the oldest running one, on the caller's
// columns; the generation and the snapshot are scalar subqueries, evaluated once per statement.
func TestWatermarkPredicate(t *testing.T) {
	f := db.WatermarkPredicate("r.generation", "r.txid")
	want := "r.generation < (SELECT idk_db_generation()) OR r.txid < (SELECT pg_snapshot_xmin(pg_current_snapshot()))"
	if f.SQL != want || len(f.Args) != 0 {
		t.Fatalf("WatermarkPredicate = %q %v, want %q", f.SQL, f.Args, want)
	}
}

type recordingTx struct {
	db.Tx
	calls int
}

func (r *recordingTx) Exec(context.Context, string, ...any) (int64, error) {
	r.calls++
	return 1, nil
}

func TestAppendRejectsInvalidEvents(t *testing.T) {
	valid := db.OutboxEvent{ID: "01j9z3k6m8q2r5t7v9x1y3z5a7", Category: db.OutboxAudit, Name: "audit.event.recorded"}
	tests := map[string]func(*db.OutboxEvent){
		"empty id":          func(ev *db.OutboxEvent) { ev.ID = "" },
		"uppercase id":      func(ev *db.OutboxEvent) { ev.ID = strings.ToUpper(ev.ID) },
		"short id":          func(ev *db.OutboxEvent) { ev.ID = ev.ID[1:] },
		"id overflows":      func(ev *db.OutboxEvent) { ev.ID = "8" + ev.ID[1:] },
		"id has excluded l": func(ev *db.OutboxEvent) { ev.ID = ev.ID[:25] + "l" },
		"unknown category":  func(ev *db.OutboxEvent) { ev.Category = "OTHER" },
		"no name":           func(ev *db.OutboxEvent) { ev.Name = "" },
	}
	for name, mutate := range tests {
		ev := valid
		mutate(&ev)
		tx := &recordingTx{}
		if err := db.NewOutbox().Append(context.Background(), tx, ev); err == nil || tx.calls != 0 {
			t.Errorf("%s: Append = %v after %d statements", name, err, tx.calls)
		}
	}
	tx := &recordingTx{}
	if err := db.NewOutbox().Append(context.Background(), tx, valid); err != nil || tx.calls != 1 {
		t.Fatalf("valid event: %v after %d statements", err, tx.calls)
	}
	if err := db.NewOutbox().Append(context.Background(), nil, valid); err == nil {
		t.Fatal("Append accepted a nil transaction")
	}
}
