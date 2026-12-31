# Reglas para escribir código aquí

Solo lo que ninguna prueba puede comprobar. El resto está en el [README](README.md).

Antes de dar algo por terminado: `gofmt -l .`, `golangci-lint run` y `scripts/test-db.sh go test -race ./...`. Si tocas el arranque, el cierre o la imagen, también `scripts/check-shutdown.sh`.

## Qué usar

- Todo cabe en la base: una función con `Tx`. No uses `saga` para deshacer lo que el rollback ya deshace.
- Cambia algo en otro servicio y en la base, y el cliente espera el resultado: `saga`. Cada `undo` acepta que la acción no se haya aplicado, y borra por la clave del intento. El otro servicio debe recordar las claves borradas: el borrado puede llegarle antes de que termine de crear.
- Debe pasar sí o sí tras el commit y el cliente no espera: `Publish`.
- Se puede perder: `Notify`.
- Varias lecturas externas independientes: `errgroup`, fuera de la transacción.

## Eventos y llamadas a otros servicios

- Un manejador se ejecuta más de una vez: debe tolerar repetidos. Manda `Delivery.ID` como clave de idempotencia a quien no deba actuar dos veces.
- No cambies el nombre de un manejador ni el `EventName` de un evento con filas pendientes.
- Un campo nuevo de un evento debe servir con su valor cero: hay eventos guardados sin él.
- Solo se reintenta lo idempotente. Antes de usar `call` con un `POST`, asegura que el otro servicio acepte una clave.
- El evento guarda lo que le pongas: no metas datos personales que el manejador no necesite.

## Base de datos

- Dentro de una `Tx` usa el `ctx` que recibe la función, no el de fuera: con el de fuera la consulta sale de la transacción.
- Nada de consultar dentro de un bucle: consulta agrupada y arma el resultado en memoria.
- Listas de ids con `= ANY($1)`, un solo parámetro.
- El SQL se escribe completo y con parámetros. Un valor nunca se concatena.
- Una migración aplicada no se edita: se añade otra, que sirva también a la versión anterior mientras siga corriendo.

## Errores y logs

- Un error que el cliente puede resolver es un `errors.New(estado, CODIGO, mensajes)`; cualquier otro se devuelve tal cual y sale como 500.
- Registra o devuelve un error, no las dos cosas.
- Nunca datos personales en un mensaje ni en un campo del log.

## Pruebas

- Por HTTP contra PostgreSQL real, con `apptest`. Los dobles, solo para fallos que no se pueden provocar de otra forma.
- Prueba el comportamiento, no que se llamó a un doble.
