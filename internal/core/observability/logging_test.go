package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
)

func decodeLogLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

func testSpanContext(t *testing.T) trace.SpanContext {
	t.Helper()
	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	if err != nil {
		t.Fatal(err)
	}
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	if err != nil {
		t.Fatal(err)
	}
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
}

// AC-OBS-003: logs are JSON and carry request_id, trace and entity fields from the context.
func TestLoggerInjectsContextFields(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo, "server")
	ctx := trace.ContextWithSpanContext(context.Background(), testSpanContext(t))
	ctx = WithRequestID(ctx, "req-1")
	ctx = WithUserID(ctx, "u1")
	ctx = WithTeamID(ctx, "t1")
	ctx = WithWorkspaceID(ctx, "w1")
	ctx = WithInstanceID(ctx, "i1")
	ctx = WithClusterID(ctx, "c1")
	ctx = WithShardID(ctx, "s1")
	ctx = WithEpoch(ctx, 7)

	logger.InfoContext(ctx, "started")
	logger.WithGroup("rpc").With("method", "Start").InfoContext(ctx, "grouped", "code", "ok")
	Logger(WithLogger(ctx, logger)).Info("bound")
	logger.Info("no context")

	records := decodeLogLines(t, &buf)
	if len(records) != 4 {
		t.Fatalf("got %d records, want 4: %s", len(records), buf.String())
	}
	want := map[string]any{
		FieldComponent: "server", FieldRequestID: "req-1", FieldUserID: "u1", FieldTeamID: "t1",
		FieldWorkspaceID: "w1", FieldInstanceID: "i1", FieldClusterID: "c1", FieldShardID: "s1", FieldEpoch: float64(7),
		FieldTraceID: "4bf92f3577b34da6a3ce929d0e0e4736", FieldSpanID: "00f067aa0ba902b7",
	}
	for i, record := range records[:3] {
		for key, value := range want {
			if record[key] != value {
				t.Errorf("record %d (%v): %s = %v, want %v", i, record[FieldMessage], key, record[key], value)
			}
		}
		if _, err := time.Parse(time.RFC3339Nano, record[FieldTimestamp].(string)); err != nil {
			t.Errorf("record %d: ts %v is not RFC3339Nano: %v", i, record[FieldTimestamp], err)
		}
		if record[FieldLevel] != "INFO" {
			t.Errorf("record %d: level = %v", i, record[FieldLevel])
		}
	}
	if group, ok := records[1]["rpc"].(map[string]any); !ok || group["method"] != "Start" || group["code"] != "ok" || group[FieldRequestID] != nil {
		t.Errorf("grouped record keeps context fields at the top level only, got %v", records[1])
	}
	if records[3][FieldRequestID] != nil || records[3][FieldTraceID] != nil || records[3][FieldComponent] != "server" {
		t.Errorf("record without context = %v", records[3])
	}
}

func TestLoggerCallContextOverridesBoundContext(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo, "controller")
	bound := WithWorkspaceID(WithRequestID(context.Background(), "req-bound"), "w-bound")
	Logger(WithLogger(bound, logger)).InfoContext(WithRequestID(context.Background(), "req-call"), "msg")

	record := decodeLogLines(t, &buf)[0]
	if record[FieldRequestID] != "req-call" || record[FieldWorkspaceID] != "w-bound" {
		t.Errorf("merged fields = %v", record)
	}
}

func TestLoggerLevelIsAdjustableAtRuntime(t *testing.T) {
	var buf bytes.Buffer
	var level slog.LevelVar
	level.Set(slog.LevelWarn)
	logger := NewLogger(&buf, &level, "agent")

	logger.Info("hidden")
	level.Set(slog.LevelDebug)
	logger.Debug("shown")

	records := decodeLogLines(t, &buf)
	if len(records) != 1 || records[0][FieldMessage] != "shown" {
		t.Errorf("records = %v", records)
	}
}

func TestRequestAndTraceIDGetters(t *testing.T) {
	ctx := trace.ContextWithSpanContext(WithRequestID(context.Background(), "req-9"), testSpanContext(t))
	if RequestID(ctx) != "req-9" || TraceID(ctx) != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("RequestID = %q, TraceID = %q", RequestID(ctx), TraceID(ctx))
	}
	if RequestID(context.Background()) != "" || TraceID(context.Background()) != "" {
		t.Error("empty context must yield empty IDs")
	}
}

type secretValuer struct{ token string }

func (s secretValuer) LogValue() slog.Value {
	return slog.GroupValue(slog.String("access_token", s.token), slog.String("kind", "pat"))
}

type credentials struct {
	Username string
	Password string
	Note     string
}

type failingLogJSON struct{}

func (failingLogJSON) MarshalJSON() ([]byte, error) {
	return nil, errors.New("refused token=pat-0123456789")
}

// AC-OBS-003, INV-OBS-007, NFR-SEC-008: secrets never reach the log output.
func TestLogHandlerRedactsSecrets(t *testing.T) {
	const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIwMWo5In0.c2lnbmF0dXJlLXZhbHVl"
	secrets := []string{"hunter2", "s3cr3t-v4lue", "pat-0123456789", jwt, "opaque-bearer-credential", "dXNlcjpwYXNz", "sess-value-123", "ghp_credvalue", "pk-material-xyz"}
	cases := []struct {
		name string
		log  func(*slog.Logger)
	}{
		{"password key", func(l *slog.Logger) { l.Info("login", "password", "hunter2") }},
		{"password= inside a value", func(l *slog.Logger) { l.Info("form", "body", "user=bob&password=hunter2&next=/") }},
		{"password= inside the message", func(l *slog.Logger) { l.Info("bad input password=hunter2 rejected") }},
		{"authorization header", func(l *slog.Logger) { l.Info("upstream", "Authorization", "Bearer opaque-bearer-credential") }},
		{"x-authorization header key", func(l *slog.Logger) { l.Info("upstream", "X-Authorization", "Basic dXNlcjpwYXNz") }},
		{"authorization header line in a value", func(l *slog.Logger) {
			l.Info("dump", "headers", "Authorization: Basic dXNlcjpwYXNz\nAccept: */*")
		}},
		{"bearer credential in the message", func(l *slog.Logger) { l.Info("sent Bearer opaque-bearer-credential upstream") }},
		{"access_token key", func(l *slog.Logger) { l.Info("exchange", "access_token", "pat-0123456789") }},
		{"jwt under a neutral key", func(l *slog.Logger) { l.Info("parsed", "value", jwt) }},
		{"jwt inside the message", func(l *slog.Logger) { l.Info("got " + jwt + " from cookie") }},
		{"secret nested in a group", func(l *slog.Logger) {
			l.Info("config", slog.Group("db", slog.String("user", "idk"), slog.Group("credentials", slog.String("secret", "s3cr3t-v4lue"))))
		}},
		{"group named authorization", func(l *slog.Logger) {
			l.Info("req", slog.Group("authorization", slog.String("scheme", "s3cr3t-v4lue")))
		}},
		{"handler group named token", func(l *slog.Logger) { l.WithGroup("token").Info("issued", "value", "pat-0123456789") }},
		{"log valuer resolving to a secret", func(l *slog.Logger) { l.Info("pat", "issued", secretValuer{token: "pat-0123456789"}) }},
		{"error quoting a token", func(l *slog.Logger) { l.Error("call failed", FieldError, errors.New("refused token=pat-0123456789")) }},
		{"json marshaler error quoting a token", func(l *slog.Logger) { l.Info("payload", "data", failingLogJSON{}) }},
		{"map with a password key", func(l *slog.Logger) { l.Info("payload", "data", map[string]any{"user": "bob", "Password": "hunter2"}) }},
		{"struct with a password field", func(l *slog.Logger) {
			l.Info("payload", "creds", credentials{Username: "bob", Password: "hunter2", Note: "secret=s3cr3t-v4lue"})
		}},
		{"with attrs", func(l *slog.Logger) { l.With("db_password", "hunter2").Info("connect") }},
		{"cookie header key", func(l *slog.Logger) { l.Info("req", "Cookie", "__Host-idekube_session=sess-value-123") }},
		{"set-cookie header line in a value", func(l *slog.Logger) {
			l.Info("resp", "raw", "Set-Cookie: __Host-idekube_session=sess-value-123; Path=/; Secure")
		}},
		{"cookie header line with several cookies", func(l *slog.Logger) {
			l.Info("req", "raw", "Accept: */*\r\nCookie: theme=dark; __Host-idekube_session=sess-value-123")
		}},
		{"credential key", func(l *slog.Logger) { l.Info("scm", "gitCredential", "ghp_credvalue") }},
		{"credentials= inside a value", func(l *slog.Logger) { l.Info("clone", "url", "repo?credentials=ghp_credvalue") }},
		{"private_key key", func(l *slog.Logger) { l.Info("tls", "private_key", "pk-material-xyz") }},
		{"PrivateKey struct field", func(l *slog.Logger) {
			l.Info("host key", "key", struct{ Type, PrivateKey string }{"ed25519", "pk-material-xyz"})
		}},
		{"privatekey in a nested map", func(l *slog.Logger) {
			l.Info("ssh", "config", map[string]any{"host": map[string]any{"privatekey": "pk-material-xyz"}})
		}},
		{"password in a URL", func(l *slog.Logger) {
			l.Info("connect", "dsn", "postgres://idk:hunter2@db:5432/idekube?sslmode=require")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			tc.log(NewLogger(&buf, slog.LevelInfo, "server"))
			out := buf.String()
			if !json.Valid(bytes.TrimSpace(buf.Bytes())) {
				t.Fatalf("output is not JSON: %s", out)
			}
			for _, secret := range secrets {
				if strings.Contains(out, secret) {
					t.Errorf("secret %q leaked: %s", secret, out)
				}
			}
			if !strings.Contains(out, RedactedValue) {
				t.Errorf("no %s marker: %s", RedactedValue, out)
			}
		})
	}
}

func TestRedactionKeepsOrdinaryValues(t *testing.T) {
	var buf bytes.Buffer
	NewLogger(&buf, slog.LevelInfo, "server").Info("workspace started at api.example.com",
		"workspace_name", "feature-x", "host", "ws.example.com", "basic", "configuration", "count", 3, "session_id", "s-123")
	record := decodeLogLines(t, &buf)[0]
	if strings.Contains(buf.String(), RedactedValue) {
		t.Errorf("ordinary values redacted: %s", buf.String())
	}
	if record["host"] != "ws.example.com" || record["count"] != float64(3) || record["session_id"] != "s-123" {
		t.Errorf("record = %v", record)
	}
}

func TestRedactAttrHandlesGroupsDirectly(t *testing.T) {
	attr := RedactAttr(nil, slog.Group("request", slog.String("authorization", "Bearer abc"), slog.String("path", "/x")))
	members := attr.Value.Group()
	if len(members) != 2 || members[0].Value.String() != RedactedValue || members[1].Value.String() != "/x" {
		t.Errorf("redacted group = %v", attr)
	}
	if got := RedactAttr([]string{"Session_Token"}, slog.String("id", "abc")); got.Value.String() != RedactedValue {
		t.Errorf("member of a sensitive group = %v", got)
	}
}
