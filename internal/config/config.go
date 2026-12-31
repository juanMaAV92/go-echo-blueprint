// Package config reads the configuration of the service from the environment.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"time"

	"github.com/joho/godotenv"
	"github.com/juanMaAV92/go-blueprint/internal/client"
	"github.com/juanMaAV92/go-utils/env"
	"github.com/juanMaAV92/go-utils/postgres"
)

// ServiceName identifies the service in logs and traces.
const ServiceName = "go-blueprint"

// acquireTimeout is how long a request waits for a free connection before it is answered
// 503 DATABASE_BUSY. It must be less than StatementTimeout, so that each limit has its error.
const acquireTimeout = 2 * time.Second

// Config is the configuration of the service. The README explains each variable.
type Config struct {
	Environment string `env:"ENVIRONMENT" default:"local"`
	Port        int    `env:"PORT" default:"8080"`

	DB               postgres.Config `envPrefix:"DB"`
	StatementTimeout time.Duration   `env:"DB_STATEMENT_TIMEOUT" default:"10s"`
	MigrateAtStart   *bool           `env:"DB_MIGRATE_AT_START"` // nil is only in local

	Account      client.Config `envPrefix:"ACCOUNT"`
	Notification client.Config `envPrefix:"NOTIFICATION"`

	JobsEnabled  bool `env:"JOBS_ENABLED" default:"true"`
	RelayEnabled bool `env:"OUTBOX_RELAY_ENABLED" default:"true"` // without it this instance only stores the events

	TraceEndpoint string  `env:"OTEL_EXPORTER_ENDPOINT"` // host:port of the collector; empty exports nothing
	TraceInsecure bool    `env:"OTEL_INSECURE" default:"true"`
	TraceRatio    float64 `env:"OTEL_TRACES_RATIO" default:"1.0"`

	ShutdownDelay   time.Duration `env:"SHUTDOWN_DELAY" default:"0s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" default:"20s"`
}

// Local reports whether the service runs on the computer of a developer.
func (c Config) Local() bool { return c.Environment == env.LocalEnvironment }

// Migrate reports whether the service applies the migrations when it starts.
func (c Config) Migrate() bool {
	if c.MigrateAtStart != nil {
		return *c.MigrateAtStart
	}
	return c.Local()
}

// Load reads the configuration. In local it also reads the file .env, if there is one:
// what is already in the environment wins.
func Load() (Config, error) {
	if env.GetEnvironment() == env.LocalEnvironment {
		if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Config{}, errors.New("the file .env cannot be read") // the cause may quote a secret
		}
	}
	cfg, err := env.Load[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("configuration: %w", err)
	}
	if env.GetEnv("DB_ACQUIRE_TIMEOUT") == "" {
		cfg.DB.AcquireTimeout = acquireTimeout
	}
	if cfg.Account.URL == "" {
		cfg.Account.URL = "http://localhost:8090"
	}
	if cfg.Notification.URL == "" {
		cfg.Notification.URL = "http://localhost:8089"
	}
	if err := errors.Join(check("ACCOUNT", cfg.Account), check("NOTIFICATION", cfg.Notification)); err != nil {
		return Config{}, fmt.Errorf("configuration: %w", err)
	}
	return cfg, nil
}

func check(prefix string, c client.Config) error {
	var errs []error
	if u, err := url.Parse(c.URL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		errs = append(errs, fmt.Errorf("%s_URL must be an http or https address", prefix))
	}
	if c.Timeout <= 0 {
		errs = append(errs, fmt.Errorf("%s_TIMEOUT must be more than 0", prefix))
	}
	return errors.Join(errs...)
}
