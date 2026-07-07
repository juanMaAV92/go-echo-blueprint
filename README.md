# Go Echo Blueprint

[![CI](https://github.com/juanMaAV92/go-echo-blueprint/actions/workflows/ci.yml/badge.svg)](https://github.com/juanMaAV92/go-echo-blueprint/actions/workflows/ci.yml)
![Echo](https://img.shields.io/badge/Echo-v4-4695EB?logo=echo&logoColor=white)
![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Template de producción para microservicios y APIs en **Go** usando el framework **Echo**, integrado con [`go-utils`](https://github.com/juanMaAV92/go-utils) ([documentación interactiva](https://juanmaav92.github.io/go-utils)) para observabilidad, validación, manejo estructurado de errores y propagación de identidad.

## Stack

- **Echo v4** — Framework HTTP
- **go-utils** — Logger estructurado, telemetría, validador, errores, middleware de identidad y base de datos (PostgreSQL)
- **PostgreSQL** — Persistencia a través de `go-utils/database` (en el ejemplo de users)
- **OpenTelemetry** — Tracing distribuido con exportador OTLP gRPC
- **golangci-lint** — Análisis estático en el pipeline de CI

Incluye un ejemplo básico de **users** (`create` / `get` / `list`) que muestra la arquitectura por capas de extremo a extremo: `handler → service → repository (interface) → PostgreSQL`.

## Primeros pasos

```bash
# 1. Clonar y renombrar
cp -r go-echo-blueprint mi-servicio
cd mi-servicio

# 2. Actualizar el nombre del módulo
find . -type f -name "*.go" -exec sed -i '' 's|go-echo-blueprint|mi-servicio|g' {} +
# Actualiza también la línea del módulo en go.mod y config/config.go (ServiceName)

# 3. Copiar las variables de entorno
cp .env.example .env

# 4. Iniciar PostgreSQL (ejecuta migraciones automáticamente) y correr la app
docker compose up -d
make run
```

## Ejemplo: Users (CRUD)

Un dominio básico de `users` demuestra la integración de todas las capas. Todas las rutas son públicas para facilitar pruebas directas con `curl`; puedes moverlas bajo el grupo protegido para exigir autenticación con identity.

| Método | Ruta | Descripción |
|---|---|---|
| `POST` | `/go-echo-blueprint/users` | Crear un usuario (cuerpo validado) |
| `GET` | `/go-echo-blueprint/users/:id` | Obtener un usuario por ID |
| `GET` | `/go-echo-blueprint/users?page=1&limit=10` | Listar usuarios (paginado) |

```bash
# Crear usuario
curl -X POST localhost:8080/go-echo-blueprint/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Ada Lovelace","email":"ada@example.com"}'

# Listar usuarios
curl 'localhost:8080/go-echo-blueprint/users?page=1&limit=10'
```

Si prefieres usar una interfaz gráfica en lugar de `curl`, en `api-collection/` tienes disponible una colección de [Bruno](https://www.usebruno.com/) con el entorno `local` preconfigurado (health y endpoints de users).

## Estructura de archivos

```
├── config/           — Configuración cargada desde variables de entorno
├── docker-compose.yml — PostgreSQL para desarrollo local (las pruebas no lo requieren)
├── migrations/       — Scripts SQL aplicados automáticamente al iniciar la base de datos
├── server/
├── server/
│   ├── start.go      — Bootstrap: config → telemetría → db → cablear dependencias → ejecutar
│   ├── server.go     — Configuración de Echo y apagado gradual (graceful shutdown)
│   └── router.go     — Registro de middlewares y rutas HTTP
├── internal/
│   ├── health/       — Un directorio por cada dominio
│   │   ├── handler.go  — Capa HTTP y registro de rutas
│   │   └── service.go  — Lógica de negocio
│   └── user/         — Ejemplo de CRUD completo
│       ├── handler.go    — Capa HTTP (binding, validación, mapeo de códigos de estado)
│       ├── service.go    — Lógica de negocio y mapeo de errores
│       ├── repository.go — Interfaz del repositorio y adaptador PostgreSQL
│       ├── entity.go     — Modelo persistido en BD
│       └── dto.go        — Tipos de request/response
└── tests/
    ├── health_test.go
    ├── user_test.go      — Pruebas unitarias del handler usando un servicio mockeado
    └── helpers/server.go
```

> **Las pruebas no necesitan base de datos.** Dado que el repositorio es una interfaz, los tests de unidad se ejecutan contra mocks en memoria. El pipeline de CI nunca requiere levantar PostgreSQL. El adaptador real solo se ejecuta al correr la aplicación localmente o en entornos reales.

## Agregar un nuevo dominio

1. Crea `internal/<dominio>/service.go` — define la interfaz `Service` y su implementación.
2. Crea `internal/<dominio>/handler.go` — define la interfaz `Handler`, `RegisterRoutes` y su implementación.
3. Regístralo en `server/router.go`:
   ```go
   // En la estructura de Handlers
   Orders orders.Handler
   ```
   ```go
   // En RegisterRoutes
   orders.RegisterRoutes(protected, h.Orders)
   ```
4. Cablea la dependencia en `server/start.go`:
   ```go
   handlers := Handlers{
       Health: health.NewHandler(health.NewService()),
       Orders: orders.NewHandler(orders.NewService(db, log)),
   }
   ```

## Variables de entorno

| Variable | Valor por defecto | Descripción |
|---|---|---|
| `PORT` | `8080` | Puerto de escucha HTTP |
| `GRACEFUL_TIME` | `10s` | Timeout para el apagado gradual |
| `ENVIRONMENT` | — | `local`, `staging`, `production` |
| `OTEL_EXPORTER_ENDPOINT` | — | Endpoint del colector OTLP gRPC (vacío = desactivado) |
| `OTEL_INSECURE` | `true` | Desactivar TLS para la conexión de OTel |
| `DB_HOST` | — | Host de PostgreSQL |
| `DB_PORT` | `5432` | Puerto de PostgreSQL |
| `DB_USER` / `DB_PASSWORD` / `DB_NAME` | — | Credenciales y nombre de la base de datos |
| `DB_SSLMODE` | `require` | Modo SSL (`disable` para el docker-compose local) |

## Comandos disponibles

```bash
make run    # go run main.go
make build  # go build -o bin/app
make test   # go test ./... -race -coverprofile=coverage.out
make lint   # golangci-lint run
make tidy   # go mod tidy
```

## Middleware de identidad

Incluye `identity.Middleware` de `go-utils`, preconfigurado para proteger rutas. Adjúntalo a un grupo de rutas y configura las cabeceras personalizadas de tu proyecto en `server/router.go`:

```go
protected := api.Group("", identity.Middleware(identity.HeaderConfig{
    Extra: []string{"X-Tenant-ID", "X-Hierarchy-Path"},
}))
```

Consulta la [documentación de `middleware/identity`](https://github.com/juanMaAV92/go-utils/tree/main/middleware/identity).
