package fixture_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/testsupport/fixture"
	"github.com/idekube-project/idekube-platform/plugins/crypto/file"
)

var ulidPattern = regexp.MustCompile(`^[0-7][0-9a-hjkmnp-tv-z]{25}$`)

func TestProcessConfigIsComplete(t *testing.T) {
	dir := t.TempDir()
	keyFile := fixture.WriteKeyFile(t, dir)
	builder := fixture.ProcessConfig("postgres://db.example.test/idekube", keyFile, filepath.Join(dir, "audit"))
	loaded, err := builder.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.DB.DSN != "postgres://db.example.test/idekube" || loaded.Observability.Audit.LocalFile.Dir != filepath.Join(dir, "audit") {
		t.Errorf("loaded config = %+v", loaded)
	}
	if err := bootstrap.ValidatePlugins(loaded); err != nil {
		t.Errorf("plugins: %v", err)
	}
	settings, err := json.Marshal(loaded.Plugins[0].Config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.New(t.Context(), settings); err != nil {
		t.Errorf("the file KeyProvider rejects the written key file: %v", err)
	}
	if info, err := os.Stat(keyFile); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Errorf("key file mode = %v (%v), want owner-only", info.Mode(), err)
	}

	fromFile, err := config.Load(&config.Source{
		File:      builder.WriteFile(t, dir),
		LookupEnv: func(string) (string, bool) { return "", false },
		ReadFile:  os.ReadFile,
	})
	if err != nil || !reflect.DeepEqual(fromFile, loaded) {
		t.Errorf("config file loads as %+v (%v), want %+v", fromFile, err, loaded)
	}
}

func TestConfigBuilder(t *testing.T) {
	sink := map[string]any{"name": "stdout", "type": "stdout"}
	builder := fixture.Config().
		Set("db.session.statementTimeout", "7s").
		Set("db.session.lockTimeout", "3s").
		Append("observability.audit.sinks", sink).
		Set("auth.trustedProxies", []string{"10.0.0.0/8"})
	sink["name"] = "changed after Append"
	loaded, err := builder.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := loaded.DB.Session; got.StatementTimeout.String() != "7s" || got.LockTimeout.String() != "3s" {
		t.Errorf("db.session = %+v", got)
	}
	if sinks := loaded.Observability.Audit.Sinks; len(sinks) != 1 || sinks[0].Name != "stdout" {
		t.Errorf("observability.audit.sinks = %+v", sinks)
	}

	doc := builder.Document()
	doc["db"].(map[string]any)["session"].(map[string]any)["statementTimeout"] = "1h"
	if again, err := builder.Load(); err != nil || again.DB.Session.StatementTimeout.String() != "7s" {
		t.Errorf("changing Document() changed the builder: %v %v", again.DB.Session.StatementTimeout, err)
	}

	_, err = fixture.Config().Set("db.noSuchKey", 1).Load()
	var invalid *config.ValidationError
	if !errors.As(err, &invalid) {
		t.Errorf("unknown key: Load error = %v, want a ValidationError", err)
	}
}

func TestBuiltEntitiesAreValid(t *testing.T) {
	first, second := fixture.AuditEvent(), fixture.AuditEvent()
	if err := first.Validate(); err != nil {
		t.Errorf("AuditEvent() is invalid: %v", err)
	}
	if first.ID == second.ID {
		t.Error("two AuditEvent() calls share an ID")
	}
	ev := fixture.DomainEvent(t, "fixture.created", wrapperspb.String("payload"))
	var payload wrapperspb.StringValue
	if err := proto.Unmarshal(ev.Payload, &payload); err != nil || payload.GetValue() != "payload" {
		t.Errorf("DomainEvent payload = %v (%v)", &payload, err)
	}
	if !ulidPattern.MatchString(ev.ID) || ev.Category != db.OutboxDomain || ev.Name != "fixture.created" {
		t.Errorf("DomainEvent = %+v", ev)
	}
}
