package config

import "testing"

func TestLoadDatabaseReadURL(t *testing.T) {
	t.Setenv("IDEKUBE_DATABASE_READ_URL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.DatabaseReadURL != "" {
		t.Fatalf("expected empty DatabaseReadURL, got %q", cfg.DatabaseReadURL)
	}

	want := "postgresql://idekube:idekube@replica.internal:5432/idekube?pool_max_conns=15"
	t.Setenv("IDEKUBE_DATABASE_READ_URL", want)
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load with read url: %v", err)
	}
	if cfg.DatabaseReadURL != want {
		t.Fatalf("DatabaseReadURL = %q, want %q", cfg.DatabaseReadURL, want)
	}
}
