package fixture_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
	"github.com/idekube-project/idekube-platform/internal/testsupport/fixture"
)

func TestSeedAndInspectOutbox(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	recorder := fixture.NewAuditRecorder(t, pool)
	audit := fixture.AuditEvent()
	audit.Action = "fixture.inspected"
	audit.Resource.TeamID = fixture.NewID()
	recorder.Record(t, audit)
	domain := fixture.DomainEvent(t, "fixture.created", wrapperspb.String("payload"))
	fixture.AppendOutboxEvents(t, recorder.Runner, domain)

	ids := func(events []db.OutboxEvent) []string {
		var out []string
		for _, ev := range events {
			out = append(out, ev.ID)
		}
		return out
	}
	if got := ids(fixture.OutboxEvents(t, pool, db.OutboxFilter{})); !slices.Equal(got, []string{audit.ID, domain.ID}) {
		t.Errorf("outbox = %v, want the audit event, then the domain event", got)
	}
	if got := ids(fixture.OutboxEvents(t, pool, db.OutboxFilter{NamePrefixes: []string{"fixture."}})); !slices.Equal(got, []string{domain.ID}) {
		t.Errorf("outbox events named fixture.* = %v, want the domain event", got)
	}
	audits := fixture.AuditEvents(t, fixture.OutboxEvents(t, pool, db.OutboxFilter{Categories: []db.OutboxCategory{db.OutboxAudit}}))
	if len(audits) != 1 || audits[0].ID != audit.ID || audits[0].Action != audit.Action || audits[0].Resource.TeamID != audit.Resource.TeamID {
		t.Errorf("audit events in the outbox = %+v, want %+v", audits, audit)
	}

	files, err := filepath.Glob(filepath.Join(recorder.LocalDir, "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("local audit log files = %v (%v)", files, err)
	}
	var local strings.Builder
	for _, path := range files {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		local.Write(content)
	}
	if !strings.Contains(local.String(), audit.ID) {
		t.Errorf("the local audit log lacks event %s", audit.ID)
	}
}
