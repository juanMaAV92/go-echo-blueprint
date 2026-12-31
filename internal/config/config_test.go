package config

import (
	"strings"
	"testing"
	"time"
)

func setEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir()) // without the .env of the developer
	for _, name := range []string{"ENVIRONMENT", "PORT", "DB_HOST", "DB_USER", "DB_PASSWORD", "DB_NAME", "DB_ACQUIRE_TIMEOUT", "DB_MIGRATE_AT_START"} {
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
	if local.Environment != "local" || !local.Migrate() || local.DB.AcquireTimeout != 2*time.Second || local.Port != 8080 {
		t.Errorf("got %+v", local)
	}
	setEnv(t, database("ENVIRONMENT", "prod", "DB_ACQUIRE_TIMEOUT", "7s"))
	if prod, err := Load(); err != nil || prod.Migrate() || prod.DB.AcquireTimeout != 7*time.Second {
		t.Errorf("got %+v, %v", prod, err)
	}
	setEnv(t, database("ENVIRONMENT", "prod", "DB_MIGRATE_AT_START", "true"))
	if prod, err := Load(); err != nil || !prod.Migrate() {
		t.Errorf("got %+v, %v", prod, err)
	}
}
