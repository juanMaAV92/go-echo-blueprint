# Prueba de pico

Comprueba que, cuando llegan más peticiones de las que la base puede atender, el servicio rechaza con `503 DATABASE_BUSY` en vez de dejar a todos esperando, y que se recupera cuando el pico termina.

```bash
scripts/load/peak.sh
```

Necesita Docker y Go. Tarda cerca de dos minutos y borra al terminar todo lo que crea. **Termina con error si no se cumple algún umbral.**

## Qué hace

- Corre el servicio en un contenedor de **1 CPU y 1 GB**, con 20 conexiones, PostgreSQL 16 y sin exportar trazas.
- `peak.js` (k6) lanza tres fases seguidas: **200 usuarios 10 s → 3.000 usuarios 20 s → 200 usuarios 10 s**.
- Lo corre dos veces: contra `GET /users/{id}` y contra una consulta de 50 ms, que solo existe en `scripts/load/server` y no es parte del servicio.

| Umbral | Qué exige |
|---|---|
| `unexpected` | Solo hay 200 y 503 `DATABASE_BUSY`: ningún 500 ni error de conexión |
| `unfinished` | Ninguna petición sin respuesta |
| `after_settled_requests`, `after_settled_errors` | Desde 3 s después del pico, ningún error, con más de 100 peticiones medidas |
| `busy_ms` | El p99 de los rechazos está por debajo de 3 s |

## Resultados (31-12-2026)

Portátil con Docker Desktop (con batería, así que más lento de lo normal), dos corridas; cada celda da las dos. Todos los umbrales se cumplieron en ambas. Sirven para comparar órdenes de magnitud, no como referencia de producción.

### `GET /users/{id}`

| Fase | Peticiones | Errores | p99 de las correctas |
|---|---|---|---|
| 200 usuarios | 127.140 / 130.783 | 0 | 61 / 60 ms |
| 3.000 usuarios | 247.260 / 239.677 | 0 | 369 / 506 ms |
| 200 usuarios | 137.672 / 138.222 | 0 | 62 / 62 ms |

### Consulta de 50 ms

| Fase | Peticiones | Correctas | 503 `DATABASE_BUSY` | p99 de las correctas |
|---|---|---|---|---|
| 200 usuarios | 4.000 / 4.000 | todas | 0 | 571 / 594 ms |
| 3.000 usuarios | 30.589 / 30.560 | 8.196 / 8.185 | 73,2 % / 73,2 % | 2.075 / 2.077 ms |
| 200 usuarios | 3.440 / 3.440 | 3.260 / 3.260 | 5,2 % / 5,2 % | 534 / 530 ms |

Los rechazos tardaron p50 2.005 / 2.006 ms y **p99 2.182 / 2.189 ms**. La memoria pasó de unos 143 MiB a 228 MiB.

- **El 73 % de rechazos en el pico es el esperado.** Con 20 conexiones y 50 ms por consulta caben unas 400 peticiones por segundo; el resto se rechaza en `DB_ACQUIRE_TIMEOUT` (2 s).
- **Los rechazos de la última fase son todos del comienzo**, cuando todavía tienen delante a quienes esperaban desde el pico. Desde los 3 s no falla ninguna.

### Al lado del blueprint de Kotlin

Mismo día, mismo equipo y mismos límites (en Kotlin una corrida; 50 ms: 19 cupos en vez de 20):

| | Go | Kotlin |
|---|---|---|
| `GET /users/{id}`, 200 usuarios, recién arrancado | 130.783 | 28.201 |
| `GET /users/{id}`, 3.000 usuarios | 239.677 | 119.691 |
| `GET /users/{id}`, 200 usuarios, ya caliente | 138.222 | 90.765 |
| Consulta de 50 ms en el pico, atendidas | 8.185 | 6.866 |

Con una consulta lenta manda la base y la diferencia es pequeña. Kotlin necesita calentar, y con 1 CPU se nota más. Las cifras de otro día no sirven para esta tabla: el 29-12-2026, el mismo equipo dio en Kotlin más del doble.
