package config

import (
	"strings"
	"testing"
	"time"
)

func setEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir()) // without the .env of the developer
	for _, name := range []string{"ENVIRONMENT", "PORT", "DB_HOST", "DB_USER", "DB_PASSWORD", "DB_NAME", "DB_ACQUIRE_TIMEOUT", "DB_MIGRATE_AT_START",
		"ACCOUNT_URL", "ACCOUNT_TIMEOUT", "NOTIFICATION_URL", "NOTIFICATION_TIMEOUT", "JOBS_ENABLED", "OUTBOX_RELAY_ENABLED"} {
		t.Setenv(name, vars[name])
	}
}

func database(extra ...string) map[string]string {
	vars := map[string]string{"DB_HOST": "db", "DB_USER": "u", "DB_PASSWORD": "s3cret", "DB_NAME": "n"}
	for i := 0; i < len(extra); i += 2 {
		vars[extra[i]] = extra[i+1]
	}
	return vars
}

func TestLoad_Missing(t *testing.T) {
	setEnv(t, map[string]string{"PORT": "abc-secret"})
	_, err := Load()
	if err == nil {
		t.Fatal("want an error")
	}
	for _, name := range []string{"PORT", "DB_HOST", "DB_USER", "DB_PASSWORD", "DB_NAME"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s is not in %q", name, err)
		}
	}
	if strings.Contains(err.Error(), "abc-secret") {
		t.Errorf("a value is in %q", err)
	}
}

func TestLoad_Defaults(t *testing.T) {
	setEnv(t, database())
	local, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if local.Environment != "local" || !local.MigrateAtStart || local.DB.AcquireTimeout != 2*time.Second || local.Port != 8080 {
		t.Errorf("got %+v", local)
	}
	setEnv(t, database("ENVIRONMENT", "prod", "DB_ACQUIRE_TIMEOUT", "7s"))
	if prod, err := Load(); err != nil || !prod.MigrateAtStart || prod.DB.AcquireTimeout != 7*time.Second {
		t.Errorf("got %+v, %v", prod, err)
	}
	setEnv(t, database("ENVIRONMENT", "prod", "DB_MIGRATE_AT_START", "false"))
	if prod, err := Load(); err != nil || prod.MigrateAtStart {
		t.Errorf("got %+v, %v", prod, err)
	}
}

func TestLoad_Services(t *testing.T) {
	setEnv(t, database())
	cfg, err := Load()
	if err != nil || cfg.Account.URL != "http://localhost:8090" || cfg.Notification.URL != "http://localhost:8089" ||
		cfg.Account.Timeout != 5*time.Second || !cfg.JobsEnabled || !cfg.RelayEnabled {
		t.Errorf("got %+v, %v", cfg, err)
	}
	setEnv(t, database("ACCOUNT_URL", "https://accounts/v1", "NOTIFICATION_TIMEOUT", "1s", "JOBS_ENABLED", "false"))
	cfg, err = Load()
	if err != nil || cfg.Account.URL != "https://accounts/v1" || cfg.Notification.Timeout != time.Second || cfg.JobsEnabled {
		t.Errorf("got %+v, %v", cfg, err)
	}
	// Better when it starts than in the first request.
	setEnv(t, database("ACCOUNT_URL", "accounts:80", "NOTIFICATION_TIMEOUT", "0s"))
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ACCOUNT_URL") || !strings.Contains(err.Error(), "NOTIFICATION_TIMEOUT") {
		t.Errorf("got %v", err)
	}
}
