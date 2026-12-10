# Guía de operación

Cómo usar el sistema levantado: probar la API, seguir un pedido de punta a punta, encontrar dónde falló algo y consumir nuestra propia API como lo hace otro sistema. Está pensada para practicarla: cada ejercicio dice cómo provocar la falla, qué mirar y cómo volver.

## 1. Antes de empezar

```bash
cp .env.example .env      # sólo la primera vez
docker compose up -d
```

- **Clave de la IA (`AI_API_KEY`).** No está en el repo: se pasa por privado y cada uno la pega en su `.env`. Después: `docker compose up -d planner-service`. Sin clave el sistema funciona igual, pero los planes los arma el motor de reglas (`generatedBy: "reglas"`).
- **Usuarios de los paneles.** RabbitMQ usa `RABBITMQ_ADMIN_USER` / `RABBITMQ_ADMIN_PASSWORD`, Grafana `GRAFANA_ADMIN_USER` / `GRAFANA_ADMIN_PASSWORD` y la consola de MinIO `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD`, todos del `.env`.
- **Administrador del foro.** Tiene el rol `admin` el mail que esté en `ADMIN_EMAILS` del `.env`. Registrate con ese mail desde la app.
- **Si nada responde** (`Failed to connect`): fijate que Docker Desktop esté abierto y volvé a correr `docker compose up -d`.

## 2. Dónde mirar

| Herramienta | En local | Para qué |
|---|---|---|
| App | http://localhost:5173 | Lo que ve el estudiante y el administrador |
| api-gateway | http://localhost:8080 | Entrada de la app: `/api/users`, `/api/planner`, `/api/forum` |
| API para el Grupo 4 | http://localhost:8083/v1 | Capacidad publicada (directo a forum-service) |
| Logs | `docker compose logs` | Un JSON por pedido, con `correlationId` |
| Jaeger | http://localhost:16686 | Trazas: por qué servicios pasó un pedido y cuánto tardó cada salto |
| RabbitMQ | http://localhost:15672 | Colas, mensajes en reintento y en la DLQ |
| Grafana | http://localhost:3000 | Tablero "Estudiario: estado general" y alertas |
| Prometheus | http://localhost:9090/alerts | Alertas activas |
| Mailpit | http://localhost:8025 | Los mails que manda el sistema |
| Solr | http://localhost:8983/solr | Índice de búsqueda del foro (core `summaries`) |
| Consola de MinIO | http://localhost:9001 | Los PDF (buckets `summaries`, `materials`, `public-documents`) |

En la nube sólo se publican la app y `/v1`. Jaeger, Grafana y los demás paneles se ven por túnel SSH ([`deploy/azure/README.md`](../deploy/azure/README.md)).

## 3. Probar la API con Postman

En [`docs/postman/`](postman) está la colección **Estudiario** con dos entornos, **Estudiario local** y **Estudiario nube**.

1. En Postman: **Import** y elegí los tres archivos de `docs/postman/`.
2. Arriba a la derecha, elegí el entorno.
3. En el entorno nube, pegá la API key real del Grupo 4 en **Current value**, nunca en *Initial value* (ese se comparte). Para la carpeta de moderación, completá `admin_email` y `admin_password` también sólo en *Current value*.
4. Si el PDF no se adjunta solo: **Settings → General → Working directory** apuntando a la carpeta del repo, o elegí el archivo a mano en *Body*.
5. Podés correr cada carpeta entera con **Run folder**: cada pedido tiene sus tests.

| Carpeta | Qué muestra |
|---|---|
| 0. Salud | La capacidad está arriba |
| 1. API para el Grupo 4 | Sin clave 401, registrar (202), idempotencia (mismo documento y `Idempotent-Replayed: true`), misma clave con otro cuerpo (422), envíos pendientes, detalle, descarga y PDF público |
| 2. Moderación | El admin aprueba el documento y la agencia lo ve aprobado |
| 3. Nuestra app | Registro, JWT (sin token 401) y balanceo (`X-Served-By` alterna entre las dos instancias del foro) |
| 4. Plan de estudio | Materia, disponibilidad, examen, propuesta (`generatedBy`), confirmación y reintento con la misma `Idempotency-Key` |

**La clave depende del entorno.** En local vale la clave de prueba `clave-de-prueba-grupo4` (ya está en el entorno local). La clave real del Grupo 4 sólo funciona en la nube. Mandar una clave al entorno equivocado da `401`.

**Si da 401 con la clave puesta:** que el header se llame exactamente `X-API-Key`, que la clave esté en la columna *Value* (no pegada en *Key*), sin espacios ni caracteres invisibles (escribila a mano si la copiaste de un chat), y que la pestaña *Authorization* diga **No Auth**.

## 4. Consumir nuestra propia API

Es lo mismo que hace el Grupo 4: otro sistema que usa `/v1` siguiendo el contrato [`docs/contracts/documents-v1.yaml`](contracts/documents-v1.yaml). Hacen falta tres cosas:

1. **Una API key.** Cada consumidor tiene la suya. forum-service guarda sólo el hash de cada clave en `FORUM_API_KEYS`, con la forma `consumidor:sha256`, separadas por comas. El nombre del consumidor es también el `source` de los documentos que registra, así que **no puede ser `estudiario`**.
2. **Los encabezados.** `X-API-Key` en todos los pedidos e `Idempotency-Key` (una clave única, por ejemplo un UUID) al registrar.
3. **El contrato.** Qué rutas hay, qué campos lleva cada pedido y qué errores puede devolver.

### Darle una clave a un consumidor nuevo

```bash
# 1. Generar la clave y su hash
CLAVE=$(openssl rand -hex 24)
printf '%s' "$CLAVE" | shasum -a 256
```

```bash
# 2. En el .env, agregar el consumidor a la lista (sin borrar los que ya están):
#    FORUM_API_KEYS=agencia_de_viajes:<hash>,prueba_interna:<hash nuevo>
# 3. Reiniciar las dos instancias del foro
docker compose up -d forum-service forum-service-2
```

La clave se le entrega al consumidor por un canal privado y nunca va al repo. En la nube es igual, pero en el `.env` de la VM. Cada consumidor ve sólo sus propios pendientes: con dos claves, cada una ve en `GET /v1/submissions` lo que registró ella.

### Desde la terminal

```bash
curl -H "X-API-Key: $CLAVE" "http://localhost:8083/v1/documents?size=5"

curl -H "X-API-Key: $CLAVE" -H "Idempotency-Key: $(uuidgen)" \
  -F "title=Guía de prueba" -F "category=Patagonia" -F "authorName=Lucía Fernández" \
  -F "file=@docs/contracts/examples/guia-ejemplo.pdf" \
  http://localhost:8083/v1/documents
```

### Desde código (JavaScript)

```js
const base = 'http://localhost:8083'
const headers = { 'X-API-Key': process.env.ESTUDIARIO_API_KEY }

// Registrar: multipart con el PDF y una clave de idempotencia por documento
// (pdfBytes es el contenido del PDF, por ejemplo leído con fs.readFileSync)
const form = new FormData()
form.append('title', 'Guía de prueba')
form.append('category', 'Patagonia')
form.append('authorName', 'Lucía Fernández')
form.append('file', new Blob([pdfBytes], { type: 'application/pdf' }), 'guia.pdf')
const res = await fetch(`${base}/v1/documents`, {
  method: 'POST',
  headers: { ...headers, 'Idempotency-Key': crypto.randomUUID() },
  body: form,
})
const doc = await res.json()            // 202: { id, status: 'pendiente', file: { publicUrl } }

// Seguir la moderación
const pendientes = await fetch(`${base}/v1/submissions?status=pendiente`, { headers }).then(r => r.json())
```

Ante un `5xx` o un corte de red, se reintenta **con la misma `Idempotency-Key`**: si el primer intento sí llegó, devuelve el mismo documento en vez de crear otro.

### Sin el sistema levantado

`docker compose` también levanta un mock del contrato en http://localhost:4010 (Prism). Responde ejemplos según `documents-v1.yaml`: sirve para programar un cliente antes de tener el servicio real.

## 5. Seguir un pedido de punta a punta

Todo pedido tiene un **`correlationId`**: el api-gateway (o forum-service en `/v1`) lo genera si no viene y lo devuelve en el encabezado **`X-Correlation-Id`**. Los errores también lo traen en el cuerpo. Ese mismo id viaja en los eventos de RabbitMQ, así que aparece en todos los servicios que tocó el pedido.

1. **Tomar el id.** En Postman, pestaña *Headers* de la respuesta. Con curl: `curl -i ...`.
2. **Buscarlo en los logs de todos los servicios:**

   ```bash
   docker compose logs --no-log-prefix --since 10m | grep <correlationId>
   ```

   Cada línea es un JSON con `service`, `level`, `msg`, `status` y `durationMs`. Un `WARN` o `ERROR` dice qué falló y dónde.
3. **Ver la traza en Jaeger.** http://localhost:16686, servicio `api-gateway` (o `forum-service`), *Tags*: `correlation.id=<id>`. Se ve cada salto (gateway → servicio → PostgreSQL) y cuánto tardó.
4. **Si el pedido generó un evento** (aprobar o rechazar un resumen, registrar un documento externo), seguirlo en RabbitMQ (sección 6).

Para mirar un servicio solo: `docker compose logs -f notification-service`.

## 6. RabbitMQ

http://localhost:15672, pestaña **Queues and Streams**. forum-service publica en el exchange `forum.events` desde su *outbox*; cada consumidor tiene su cola, su cola de reintentos y su DLQ.

| Cola | Quién la consume | Qué hace |
|---|---|---|
| `notifications.summary-moderation` | notification-service | Mail al autor cuando su resumen se aprueba o se rechaza |
| `users.benefits` | users-service | 50 puntos en el Club de Beneficios por resumen aprobado |
| `users.external-authors` | users-service | Cuenta y mail para el autor de un documento de la agencia |
| `forum.search-indexer` | forum-service (las dos instancias) | Pone al día el índice de Solr con cada aprobación, eliminación o calificación |
| `*.retry` | nadie | Espera: cada mensaje vence según su backoff y vuelve a su cola |
| `*.dlq` | nadie | Mensajes con error permanente o reintentos agotados |

- **Qué mirar:** *Ready* (mensajes esperando), *Unacked* (procesándose) y *Consumers* (si es 0, nadie está leyendo la cola: o el servicio que la consume está caído, o la pausó a propósito, como el indexador cuando Solr no responde).
- **Ver un mensaje:** entrar a la cola, **Get messages**. Trae el evento con su `eventId` y su `correlationId`.
- **Reintentos de los mails:** 5 s, 15 s, 45 s, 2 min 15 s y 6 min 45 s. Después, a `notifications.dlq`.
- **Reintentos del índice de búsqueda:** 1 s, 2 s, 4 s, 8 s y 16 s. Después, a `forum.search-indexer.dlq`. Si el que falla es Solr, el indexador deja de consumir hasta que vuelve: los eventos se acumulan en *Ready* de `forum.search-indexer` y *Consumers* baja a 0, aunque las dos instancias de forum-service siguen andando. Cuando Solr vuelve, *Consumers* sube otra vez a 2 y *Ready* se vacía en segundos.
- **Reinyectar desde la DLQ** cuando se arregló la causa: en la cola `.dlq`, **Move messages** a la cola principal. Los consumidores son idempotentes, así que reprocesar no duplica mails ni puntos.
- **Si RabbitMQ está caído,** los eventos quedan en el *outbox* de cada resumen en MongoDB y se publican cuando vuelve (panel "Eventos pendientes en el outbox" de Grafana).

## 7. Grafana y alertas

http://localhost:3000 → tablero **Estudiario: estado general**:

- **Servicios:** tráfico, errores 5xx y latencia p95 por servicio.
- **Foro:** pedidos por instancia, instancias en la rotación del balanceador, aciertos de la caché, listados sin Solr, eventos pendientes en el outbox, retraso del índice e indexador en pausa.
- **Mensajería y Club:** mensajes de moderación por resultado, mensajes en la DLQ, llamadas al Club y estado de su *circuit breaker*, puntos pendientes.
- **Plan de estudio:** propuestas por origen (IA o reglas), confirmaciones y alertas disparadas.

Alertas ([`deploy/prometheus/alerts.yml`](../deploy/prometheus/alerts.yml)): `ErroresAltos`, `InstanciaDelForoFueraDeRotacion`, `ServicioSinResponder`, `ConfirmarLento`, `MensajesEnLaDLQ`, `IndexadorEnLaDLQ` y `ClubDeBeneficiosNoDisponible`. Activas en http://localhost:9090/alerts.

## 8. Ejercicios: encontrar dónde falló

Hacer cada uno siguiendo el pedido con su `correlationId`. Al terminar, volver todo con `docker compose up -d`.

**1. Se cae el servidor de mail.**
- Provocarlo: `docker compose stop mailpit` y aprobar un resumen pendiente desde la app.
- Qué ver: en los logs, notification-service dice `error transitorio, se reintenta más tarde` con el motivo (no encuentra `mailpit`). En RabbitMQ, el mensaje pasa por `notifications.retry`. El resumen igual queda aprobado: el mail no frena la moderación.
- Volver: `docker compose start mailpit`. En el próximo reintento el mail llega a Mailpit.

**2. Se cae Solr.**
- Provocarlo: `docker compose stop solr`, subir y aprobar un resumen y buscarlo por una palabra del título.
- Qué ver: la búsqueda por texto responde `503`; el listado sin texto sigue andando desde MongoDB (panel "Listados sin Solr"). En los logs de forum-service, `error transitorio, el evento se reintenta` y después `Solr no responde: el consumo de la cola queda en pausa y los eventos esperan en RabbitMQ`. En RabbitMQ, el evento de la aprobación queda en *Ready* de `forum.search-indexer` (no va a la DLQ) y *Consumers* está en 0. En Grafana, "Indexador en pausa" se pone en rojo.
- Volver: `docker compose start solr`. Cuando Solr termina de arrancar, el log dice `Solr volvió: se retoma el consumo de la cola` y después `índice actualizado` con el `summaryId` y el `lagMs`. En RabbitMQ, *Consumers* vuelve a 2 y *Ready* a 0. El resumen aparece en la búsqueda unos segundos después (en la prueba del 10/12, 8 s después de arrancar Solr), sin esperar la reconciliación.

**3. Se cae una instancia del foro.**
- Provocarlo: `docker compose stop forum-service-2` y pedir el listado varias veces.
- Qué ver: `X-Served-By` siempre dice `forum-service`; ningún pedido falla. En Grafana, "Instancias en la rotación" baja a 1 y se dispara `InstanciaDelForoFueraDeRotacion`.
- Volver: `docker compose start forum-service-2`. Vuelve a la rotación sola.

**4. La IA no responde.**
- Provocarlo: `AI_API_KEY=clave-falsa AI_BASE_URL=http://groq-caido.invalid docker compose up -d planner-service` y pedir una propuesta.
- Qué ver: la propuesta sale igual, con `generatedBy: "reglas"` y el aviso `AI_FALLBACK`. En los logs de planner-service, `la IA no pudo armar la propuesta; se usa el motor de reglas`, con el motivo y el estado del *circuit breaker*. Después de 3 fallas seguidas, el breaker se abre y deja de llamar a la IA 30 s.
- Volver: `docker compose up -d planner-service`.

**5. Se cae PostgreSQL.**
- Provocarlo: `docker compose stop postgres` y pedir las sesiones del plan.
- Qué ver: planner-service y users-service responden `503`; el foro sigue andando. Si dura unos minutos, se dispara `ErroresAltos`.
- Volver: `docker compose start postgres`. Los servicios se reconectan solos, sin reiniciarlos.

La jornada de fallas completa, con capturas del tablero, está en [`docs/POSTMORTEM.md`](POSTMORTEM.md).
