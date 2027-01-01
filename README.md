# Go Blueprint

<!-- blueprint:start -->
Plantilla de servicio REST en Go sobre `net/http`, sin framework ni ORM, con [`go-utils`](https://github.com/juanMaAV92/go-utils). Trae un ejemplo de usuarios que recorre transacciones, sagas, eventos, llamadas a otros servicios, logs, trazas y apagado ordenado.

[![CI](https://github.com/juanMaAV92/go-blueprint/actions/workflows/ci.yml/badge.svg)](https://github.com/juanMaAV92/go-blueprint/actions/workflows/ci.yml)

Habla el mismo contrato que [kotlin-quarkus-blueprint](https://github.com/juanMaAV92/kotlin-quarkus-blueprint): rutas, errores, paginación, logs y trazas. Un servicio hecho con uno puede llamar a otro hecho con el otro.

[Licencia MIT](LICENSE)
<!-- blueprint:end -->
<!-- service: Servicio REST en Go sobre `net/http`, sin framework ni ORM. Describe aquí qué hace. -->

- [Correr en local](#correr-en-local)
- [Cómo viaja una petición](#cómo-viaja-una-petición) y [qué usar para cada cosa](#función-saga-publish-o-notify)
- [Contrato de la API](#contrato-de-la-api)
- [Configuración](#configuración)
- [Logs y trazas](#logs-y-trazas), [depurar una integración](#depurar-una-integración) y [apagado](#apagado)
- [Pruebas](#pruebas) y [límites conocidos](#límites-conocidos)

## Correr en local

Necesitas **Go 1.26** y **Docker**, para la base de datos.

```bash
cp .env.example .env
docker compose up -d --wait
go run .
```

En otra terminal:

```bash
curl -i -X POST http://localhost:8080/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Ada","email":"ada@example.com","age":30}'
```

```
HTTP/1.1 201 Created
Content-Type: application/json
X-Request-Id: <id de la petición>
X-Trace-Id: <id de la traza>

{"id":"<uuid>","name":"Ada","email":"ada@example.com","version":0,"account_id":null}
```

| Método | Ruta | Qué muestra |
|---|---|---|
| `POST` | `/users` | Validación, transacción y `Publish`. Correo repetido: `409 USER_EMAIL_TAKEN` |
| `GET` | `/users/{id}` | Lectura. No existe: `404 USER_NOT_FOUND` |
| `GET` | `/users?page=1&limit=10` | Paginación |
| `PUT` | `/users/{id}` | Control de versión con `version` opcional: `409 USER_VERSION_CONFLICT` |
| `POST` | `/users/{id}/account` | `saga`: crea una cuenta en otro servicio y guarda su id |
| `GET` | `/users/{id}/profile` | Dos llamadas externas en paralelo |

Las dos últimas llaman a los servicios de cuentas (`ACCOUNT_URL`) y notificaciones (`NOTIFICATION_URL`). En local no hay nada escuchando ahí, así que responden `503`, y el correo de bienvenida queda reintentando en segundo plano. Para probarlas, apunta esas variables a un simulador como WireMock.

La salud está en `/health`, `/health/live` y `/health/ready`, y `api-collection/` es una colección de [Bruno](https://www.usebruno.com/downloads) con estas peticiones y lo que cada una debe responder. También corre en la terminal:

```bash
cd api-collection && npx @usebruno/cli run --env local -r
```

<!-- blueprint:start -->
## Crea tu propio servicio

```bash
scripts/new-service.sh billing-api github.com/acme/billing-api ../billing-api
cd ../billing-api
git init
scripts/test-db.sh go test ./...
```

El generador copia los archivos que git tiene versionados (haz commit de lo nuevo antes) y cambia el nombre del servicio (logs, trazas, base local, contenedores de las pruebas) y el módulo. No copia la licencia ni el propio generador, y no sobrescribe un destino que ya exista.

El servicio nuevo arranca con el ejemplo de usuarios: reemplázalo por tu dominio.

<!-- blueprint:end -->
## Cómo viaja una petición

```mermaid
flowchart LR
    C[Cliente] --> M["Middlewares"]
    M --> H["handler.go"]
    H --> S["Service"]
    S -->|"Tx"| DB[("PostgreSQL")]
    S -->|"interfaz"| A["internal/client"]
    DB -.->|"outbox, tras el commit"| E["events.Bus"]
    E --> F["manejador"]
```

- `handler.go` traduce HTTP a una llamada del servicio y devuelve el error: `go-utils/web` lo convierte en respuesta y lo registra.
- `Service` tiene la lógica. No conoce HTTP, SQL ni cómo se llama a los demás servicios: una prueba lo comprueba.
- `Tx` es la única forma de abrir una transacción. Confirma si la función devuelve `nil` y deshace con cualquier error o `panic`. Lo que llames dentro con su `ctx` participa en ella; una `Tx` anidada se une a la de fuera.
- Dentro de una transacción no se llama a otros servicios: `internal/client` lo rechaza.
- Si todas las conexiones están ocupadas, la petición espera hasta `DB_ACQUIRE_TIMEOUT` y responde `503 DATABASE_BUSY`.

## Función, `saga`, `Publish` o `Notify`

| Lo que necesitas | Usa | Garantía | Ejemplo |
|---|---|---|---|
| Pasos que caben en tu base de datos | Una función con `Tx` | Todo o nada | `Service.Update` |
| Cambiar algo en otro servicio y en tu base, y responder con el resultado | `saga` | Deshace lo hecho si algo falla, mientras el proceso viva | `Service.LinkAccount` |
| Que algo pase sí o sí después del commit, sin que el cliente espere | `Publish` | Se guarda con la transacción y se entrega **al menos una vez** | `Service.Create` → correo de bienvenida |
| Un aviso que se puede perder (refrescar, limpiar caché) | `Notify` | En memoria, tras el commit; sin reintentos | Sin uso en el ejemplo |

Un manejador se registra con `events.On` (ver `internal/user/events.go`). Si devuelve un error, el evento se le entrega otra vez: hasta 10 intentos, con espera de `2^intento` segundos y máximo 5 minutos. Cada instancia entrega hasta 50 eventos a la vez, y cuando hay muchos los reserva y los guarda por lotes: ese es también el máximo de llamadas simultáneas que recibe el servicio al que llame un manejador. Para leer de varios sitios a la vez, `errgroup`, fuera de toda transacción, como en `Service.Profile`.

## Estructura

```
main.go              # serve (por defecto) y migrate
migrations/          # SQL, dentro del binario
internal/
├── app/             # crea las piezas, las une y las cierra; rutas y middlewares
├── config/          # variables de entorno
├── user/            # el ejemplo
│   ├── user.go      #   modelo, reglas y errores
│   ├── service.go   #   operaciones y lo que necesitan de fuera (interfaces)
│   ├── link.go      #   saga
│   ├── profile.go   #   llamadas en paralelo
│   ├── events.go    #   eventos, sus manejadores y la tarea periódica
│   ├── repository.go#   SQL
│   └── handler.go   #   HTTP
├── client/          # otros servicios
├── events/          # outbox y avisos en memoria
├── jobs/            # tareas periódicas
├── tracing/         # qué consultas no se trazan
└── apptest/         # el servicio completo dentro de una prueba
```

Fuera del código: `scripts/` (base para las pruebas, apagado y carga) y `api-collection/`.

## Contrato de la API

Los campos van en `snake_case`. Todo error tiene la misma forma:

```json
{"code":"USER_VERSION_CONFLICT","messages":["User … was modified by someone else; reload and try again"],"details":{"user_id":"…","expected_version":0,"current_version":2}}
```

`code` es estable y sirve para decidir; `messages` es para personas; `details` solo aparece si hay datos útiles, y nunca trae lo que respondió otro servicio.

| Código | Estado | Cuándo |
|---|---|---|
| `INVALID_REQUEST_BODY` | 400 | El cuerpo no es JSON o un campo tiene otro tipo |
| `VALIDATION_FAILED` | 400 | Falta un campo o no cumple una regla. Trae todos los problemas a la vez. También `page` y `limit` fuera de rango |
| `NOT_FOUND`, `METHOD_NOT_ALLOWED` | 404, 405 | La ruta no existe o no admite ese método |
| `INTERNAL_ERROR` | 500 | La causa queda en el log, nunca en la respuesta |
| `DATABASE_BUSY` | 503 | No hay conexiones libres |
| `<SERVICIO>_SERVICE_TIMEOUT`, `…_UNAVAILABLE` | 504, 503 | Otro servicio no respondió a tiempo, o falló |

Las listas responden `{"data":[…],"meta":{"total":42,"page":1,"limit":10,"last_page":5}}`.

## Configuración

Todo se ajusta con variables de entorno. En local también se lee `.env`; lo que ya esté en el entorno gana. Si falta algo o no es válido, el servicio no arranca y dice qué variables son.

| Variable | Default | Cuándo cambiarla |
|---|---|---|
| `ENVIRONMENT` | `local` (`prod` en la imagen) | Para distinguir staging, sandbox… `local` da logs legibles y migra al arrancar |
| `PORT` | `8080` | |

### Base de datos

| Variable | Default | Cuándo cambiarla |
|---|---|---|
| `DB_HOST`, `DB_NAME`, `DB_USER`, `DB_PASSWORD` | obligatorias | Siempre |
| `DB_PORT` | `5432` | |
| `DB_SSLMODE` | `require` | `disable` solo en local |
| `DB_MAX_POOL_SIZE` | `10` | Más tráfico, si la base admite las conexiones de todas las instancias. Hay una más por instancia, para la salud |
| `DB_ACQUIRE_TIMEOUT` | `2s` | Cuánto espera una petición una conexión antes del `503 DATABASE_BUSY` |
| `DB_STATEMENT_TIMEOUT` | `10s` | Consultas que de verdad necesitan más. PostgreSQL cancela la que lo pase |
| `DB_SLOW_QUERY` | `200ms` | Desde cuánto se registra una consulta como lenta. `0s` la apaga |
| `DB_MIGRATE_AT_START` | `true` | `false` si migras en un paso aparte o si otro es dueño del esquema |

El servicio aplica al arrancar las migraciones que falten. Si arrancan varias instancias a la vez, una migra y las demás esperan. Para migrar en un paso aparte, con la misma imagen: `docker run … <imagen> migrate`.

### Otros servicios

| Variable | Default | Cuándo cambiarla |
|---|---|---|
| `ACCOUNT_URL`, `NOTIFICATION_URL` | `http://localhost:8090`, `http://localhost:8089` | Siempre fuera de local |
| `ACCOUNT_TIMEOUT`, `NOTIFICATION_TIMEOUT` | `5s` | De cada intento. Vincular una cuenta puede hacer 4 seguidos |
| `ACCOUNT_LOG`, `NOTIFICATION_LOG` | `false` | Para [ver sus llamadas](#depurar-una-integración) |

Para añadir uno, `billing`:

1. En `config.go`: `Billing client.Config` con `envPrefix:"BILLING"`, su URL local y su `check`.
2. En `internal/client/billing.go`, un tipo como `Accounts`: `call` reintenta una vez lo que puede pasar solo y traduce los fallos a `503` o `504`.
3. La interfaz, junto al servicio que lo usa, y su conexión en `app.go`.

### Tareas y eventos

| Variable | Default | Cuándo cambiarla |
|---|---|---|
| `JOBS_ENABLED` | `true` | `false` donde las tareas periódicas no deban correr. No afecta a los eventos |
| `OUTBOX_RELAY_ENABLED` | `true` | `false` solo si otra instancia con la misma base y los mismos manejadores entrega los eventos |

### Trazas y apagado

| Variable | Default | Cuándo cambiarla |
|---|---|---|
| `OTEL_EXPORTER_ENDPOINT` | ninguno | Colector OTLP, como `host:4317`. Sin ella no se exporta nada, pero el id de la traza existe igual |
| `OTEL_INSECURE` | `true` | `false` si el colector usa TLS |
| `OTEL_TRACES_RATIO` | `1.0` | Menos para muestrear con mucho tráfico |
| `SHUTDOWN_DELAY` | `0s` | El balanceador sigue enviando peticiones tras `SIGTERM` |
| `SHUTDOWN_TIMEOUT` | `20s` | Peticiones más largas. Sube también el plazo del orquestador ([apagado](#apagado)) |

### Docker

```bash
docker build -t go-blueprint .
docker run -p 8080:8080 --stop-timeout 30 \
  -e DB_HOST=host.docker.internal -e DB_NAME=blueprint -e DB_USER=blueprint -e DB_PASSWORD=blueprint \
  -e DB_SSLMODE=disable go-blueprint
```

La imagen no tiene shell y corre sin privilegios. `host.docker.internal` es tu máquina en Docker Desktop; en otro sitio pon el host de la base.

## Logs y trazas

Fuera de local, cada línea es un objeto JSON plano en la salida estándar:

```json
{"time":"2026-12-31T15:04:05.123Z","level":"info","message":"POST /users 201","service":"go-blueprint","instance":"7f3a2c1b9d0e","step":"http.server","method":"POST","route":"/users","path":"/users","status":201,"bytes":114,"duration_ms":8.998,"client_ip":"10.0.0.7","request_id":"…","user_agent":"curl/8.7.1","trace_id":"…","span_id":"…"}
```

- `step` dice qué escribió la línea: `http.server`, `http.client`, `audit`, `events.outbox`, `saga`…
- Los campos cuyo nombre es de credencial (`password`, `token`, `secret`, `authorization`…) salen ocultos.
- `X-Trace-Id` en la respuesta es el `trace_id` de sus líneas, también de las entregas de `Publish` que provocó.

Las trazas usan OpenTelemetry (W3C Trace Context): un span por petición, consulta SQL, llamada saliente, paso de saga y entrega de evento.

## Depurar una integración

1. Prende el log del cliente: `ACCOUNT_LOG=true` o `NOTIFICATION_LOG=true`, y despliega.
2. Reproduce el fallo y guarda el `X-Trace-Id` de la respuesta.
3. Busca las líneas con ese `trace_id`: la `http.server` de la petición y una `http.client` por cada intento, con `status` o el error y `duration_ms`.

Los cuerpos no se registran: pueden traer datos personales.

## Apagado

Tras `SIGTERM`:

1. `/health/ready` responde `503`, y durante `SHUTDOWN_DELAY` se sigue atendiendo.
2. El puerto se cierra. Las peticiones en curso tienen `SHUTDOWN_TIMEOUT` (20 s) para terminar.
3. Las tareas y las entregas en curso tienen 5 s. La que no termina se cancela y se entrega de nuevo después.
4. Se cierra la base y se envían las trazas pendientes (2 s).

Son **27 s** con los valores por defecto más `SHUTDOWN_DELAY`, así que da al contenedor **30 s**. Docker, Docker Swarm y Dokploy dan 10 s por defecto:

| Dónde | Ajuste |
|---|---|
| Compose o stack de Swarm | `stop_grace_period: 30s` en el servicio |
| `docker service create` / `update` | `--stop-grace-period 30s` |
| `docker run` / `docker stop` | `--stop-timeout 30` / `-t 30` |

`scripts/check-shutdown.sh` lo comprueba con la imagen real.

## Pruebas

```bash
scripts/test-db.sh go test -race ./...
golangci-lint run
```

`test-db.sh` arranca un PostgreSQL temporal en un puerto libre y lo borra al terminar. Cada prueba tiene su propia base, así que corren en paralelo sin estorbarse. Sin él, las pruebas que necesitan base se omiten.

`apptest.New` levanta el servicio completo con el trabajo de fondo apagado: `RunOnce` entrega los eventos cuando la prueba lo pide.

## Límites conocidos

- El ejemplo **no trae autenticación ni autorización**. `go-utils` tiene `jwt`, `sessions` e `identity` para añadirlas.
- El outbox guarda el evento tal cual, **con datos personales** (nombre y correo). Las filas entregadas se borran a los 7 días; las que agotan sus intentos (`FAILED`) se quedan hasta que alguien las revise.
- Un manejador de `Publish` **puede ejecutarse más de una vez**: usa `Delivery.ID` como clave de idempotencia.
- Los `undo` de una `saga` viven en memoria: si el proceso muere a la mitad, no se compensa.
- Si el servicio de cuentas tarda más que los dos intentos de creación, el borrado puede llegarle antes de que termine de crear. **Ese servicio debe recordar las claves borradas** y no crear después una cuenta con una de ellas; si no, queda una cuenta sin usuario.
- El log solo oculta credenciales por su nombre. Un correo o un documento que registres sale escrito.
- `Notify` puede perder avisos: si el servicio se detiene, si el manejador falla o si ya hay 100 en curso.
