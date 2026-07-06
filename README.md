# go-echo-blueprint

[![CI](https://github.com/juanMaAV92/go-echo-blueprint/actions/workflows/ci.yml/badge.svg)](https://github.com/juanMaAV92/go-echo-blueprint/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/juanMaAV92/go-echo-blueprint)](https://goreportcard.com/report/github.com/juanMaAV92/go-echo-blueprint)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Production-ready Echo/Go microservice template. Built on [`go-utils`](https://github.com/juanMaAV92/go-utils) ([interactive docs](https://juanmaav92.github.io/go-utils)) for observability, validation, error handling, and identity propagation.

## Stack

- **Echo v4** — HTTP framework
- **go-utils** — logger, telemetry, validator, errors, identity middleware, PostgreSQL
- **PostgreSQL** — persistence via `go-utils/database` (in the users example)
- **OpenTelemetry** — distributed tracing (OTLP gRPC export)
- **golangci-lint** — static analysis in CI

It ships with a small **users** example (`create` / `get` / `list`) that shows the
intended layering end to end: `handler → service → repository (interface) → PostgreSQL`.

## Getting started

```bash
# 1. Clone and rename
cp -r go-echo-blueprint my-service
cd my-service

# 2. Update module name
find . -type f -name "*.go" -exec sed -i '' 's|go-echo-blueprint|my-service|g' {} +
# Update go.mod module line and config/config.go ServiceName

# 3. Copy env
cp .env.example .env

# 4. Start PostgreSQL (runs migrations automatically) and run the app
docker compose up -d
make run
```

## Users example (CRUD)

A minimal `users` domain demonstrates the full stack. All routes are public so they
work with plain `curl`; move them under the protected group to require identity.

| Method | Path | Description |
|---|---|---|
| `POST` | `/go-echo-blueprint/users` | Create a user (validated body) |
| `GET` | `/go-echo-blueprint/users/:id` | Get a user by id |
| `GET` | `/go-echo-blueprint/users?page=1&limit=10` | List users (paginated) |

```bash
# create
curl -X POST localhost:8080/go-echo-blueprint/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Ada Lovelace","email":"ada@example.com"}'

# list
curl 'localhost:8080/go-echo-blueprint/users?page=1&limit=10'
```

A [Bruno](https://www.usebruno.com/) collection lives in `api-collection/` (health + users
requests, with a `local` environment) if you prefer a GUI over `curl`.

## Structure

```
├── config/           — configuration loaded from env vars
├── docker-compose.yml — local PostgreSQL (dev only; tests don't need it)
├── migrations/       — SQL applied on first DB startup
├── server/
│   ├── start.go      — bootstrap: config → telemetry → db → wire deps → run
│   ├── server.go     — Echo setup + graceful shutdown
│   └── router.go     — middleware + route registration
├── internal/
│   ├── health/       — one directory per domain
│   │   ├── handler.go  — HTTP layer + RegisterRoutes
│   │   └── service.go  — business logic
│   └── user/         — the CRUD example
│       ├── handler.go    — HTTP layer (bind, validate, status codes)
│       ├── service.go    — business logic + error mapping
│       ├── repository.go — Repository interface + PostgreSQL adapter
│       ├── entity.go     — persisted model
│       └── dto.go        — request/response types
└── tests/
    ├── health_test.go
    ├── user_test.go      — handler tests against a mocked service
    └── helpers/server.go
```

> **Tests need no database.** The repository is an interface, so unit tests run
> against in-memory mocks — CI never spins up PostgreSQL. The real adapter is
> exercised only when you run the app against `docker compose`.

## Adding a new domain

1. Create `internal/<domain>/service.go` — define `Service` interface and implementation
2. Create `internal/<domain>/handler.go` — define `Handler` interface, `RegisterRoutes`, and implementation
3. Register in `server/router.go`:
   ```go
   // in Handlers struct
   Orders orders.Handler

   // in RegisterRoutes
   orders.RegisterRoutes(protected, h.Orders)
   ```
4. Wire in `server/start.go`:
   ```go
   handlers := Handlers{
       Health: health.NewHandler(health.NewService()),
       Orders: orders.NewHandler(orders.NewService(db, log)),
   }
   ```

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `GRACEFUL_TIME` | `10s` | Graceful shutdown timeout |
| `ENVIRONMENT` | — | `local`, `staging`, `production` |
| `OTEL_EXPORTER_ENDPOINT` | — | OTLP gRPC collector (empty = disabled) |
| `OTEL_INSECURE` | `true` | Disable TLS for OTLP connection |
| `DB_HOST` | — | PostgreSQL host |
| `DB_PORT` | `5432` | PostgreSQL port |
| `DB_USER` / `DB_PASSWORD` / `DB_NAME` | — | PostgreSQL credentials and database |
| `DB_SSLMODE` | `require` | `disable` for local docker-compose |

## Commands

```bash
make run    # go run main.go
make build  # go build -o bin/app
make test   # go test ./... -race -coverprofile=coverage.out
make lint   # golangci-lint run
make tidy   # go mod tidy
```

## Identity middleware

Includes `identity.Middleware` from go-utils, ready to protect routes. Attach it to a route group and configure project-specific headers in `server/router.go`:

```go
protected := api.Group("", identity.Middleware(identity.HeaderConfig{
    Extra: []string{"X-Tenant-ID", "X-Hierarchy-Path"},
}))
```

See [`middleware/identity` docs](https://github.com/juanMaAV92/go-utils/tree/main/middleware/identity).
