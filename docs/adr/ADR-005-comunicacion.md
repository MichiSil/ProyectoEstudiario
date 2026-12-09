# ADR-005: Comunicación entre servicios

- **Estado:** Aceptada (síncrona y asíncrona validadas el 2026-11-10; ver *Validación final*)
- **Fecha:** 2026-10-07
- **Decisión del enunciado:** D5
- **Reemplaza a:** —

## Contexto

Según el [ADR-001](ADR-001-limites-de-servicios.md), Estudiario tiene un api-gateway y cuatro servicios que no comparten base de datos. La sección 4 de [`ARCHITECTURE.md`](../ARCHITECTURE.md) ya fija el criterio general: **síncrono** cuando alguien espera la respuesta, **asíncrono** para las consecuencias que pueden ocurrir después, y **ninguna llamada síncrona entre servicios propios**. Este ADR completa esa sección con los valores concretos: timeouts, reintentos, formato de los eventos e idempotencia.

El enunciado pide que, para la comunicación síncrona, se definan el timeout, el manejo de errores, qué pasa con las respuestas tardías o ausentes y la política de reintentos. Para la asíncrona, pide publicar y consumir un evento de dominio y tratar los mensajes fallidos.

Las restricciones del dominio que más pesan son:

- **RN-09:** si la IA no responde, el plan se arma igual con el motor de reglas.
- **RN-14:** una confirmación de plan repetida no puede duplicar sesiones.
- **RN-26:** un resumen aprobado aparece en la búsqueda en, como máximo, 1 minuto, y uno eliminado deja de aparecer en el mismo plazo.
- **RN-32 a RN-34:** cada decisión de moderación genera exactamente un mail; la moderación no depende del servidor de mail, y un mail que falla en todos sus reintentos queda registrado como fallido sin bloquear a los demás.

## Opciones consideradas

**Estilo de comunicación**

1. **Todo síncrono.** Por ejemplo, forum-service llamaría a notification-service por HTTP al moderar. Es simple de seguir, pero acopla la moderación a la disponibilidad del mail (contradice RN-33) y encadena latencias y fallas.
2. **Síncrono para pedidos del usuario y asíncrono para consecuencias (elegida).** El usuario recibe la respuesta de un único servicio, y lo que puede pasar después (mail, indexación) viaja como evento.
3. **Todo asíncrono, incluso entre gateway y servicios** (pedido y respuesta por colas). Desacopla al máximo, pero complica el manejo de errores en la interfaz y no aporta nada a operaciones en las que el usuario igual espera la respuesta.

**Publicación confiable de eventos en forum-service**

1. **Publicar a RabbitMQ después de guardar el cambio.** Si el proceso se cae entre las dos escrituras, o si RabbitMQ no está disponible, el evento se pierde (contradice RN-32).
2. **Colección de *outbox* separada en la misma transacción.** En MongoDB, una transacción de varios documentos exige un *replica set*, lo que suma complejidad al entorno local.
3. ***Change streams* de MongoDB.** También exigen un *replica set* y atan la publicación a un mecanismo específico del motor.
4. ***Outbox* dentro del mismo documento del resumen (elegida).** El cambio de estado y el evento pendiente se escriben en **una sola operación atómica** sobre un único documento, que MongoDB garantiza sin transacciones de varios documentos (ver [ADR-003](ADR-003-persistencia.md)).

**Broker**

1. **Kafka.** Ofrece retención y reprocesamiento, pero es más pesado de operar y no tiene *dead letter queues* propias.
2. **RabbitMQ (elegida).** Se trabajó en clase. Tiene *exchanges* por tema, confirmación de publicación, colas durables y *dead lettering* incorporado, y alcanza holgadamente para el volumen del sistema.

## Decisión

### 1. Mapa de comunicaciones

| Origen → destino | Tipo | Protocolo | Para qué |
|---|---|---|---|
| frontend → api-gateway | Síncrona | HTTPS/JSON | Toda interacción del usuario |
| api-gateway → users / planner / forum | Síncrona | HTTP/JSON | Enrutamiento de cada pedido |
| planner-service → proveedor de IA | Síncrona | HTTPS/JSON | Generar la propuesta del plan |
| sistema de otro grupo → planner-service | Síncrona | HTTPS/JSON | Capacidad publicada (ver [contrato](../contracts/README.md) y [ADR-008](ADR-008-contrato-propio.md)) |
| planner-service → capacidad de otro grupo | Síncrona | A definir | Se define en el ADR-009 cuando la cátedra asigne el proveedor |
| forum-service → RabbitMQ → notification-service | Asíncrona | AMQP | Mail al autor ante `summary.approved` y `summary.rejected` |
| forum-service → RabbitMQ → indexador de forum-service | Asíncrona | AMQP | Mantener el índice de Solr ante `summary.approved` y `summary.deleted` |

No hay llamadas síncronas entre servicios propios: cada pedido del usuario lo resuelve un único servicio, con sus propios datos y la identidad que viaja en el JWT.

### 2. Comunicación síncrona

#### 2.1 Tiempos de espera y reintentos

| Llamada | Timeout | Reintentos | Si falla o no responde a tiempo |
|---|---|---|---|
| frontend → api-gateway | 15 s (25 s para subir un PDF) | Sólo `GET`, 1 vez, ante error de red | La interfaz muestra un error recuperable y permite reintentar. Las confirmaciones de plan se reintentan con la misma `Idempotency-Key`. |
| api-gateway → users-service | 3 s | Sólo `GET`/`HEAD`, 1 vez, ante error de conexión, `502` o `503` | `503 UPSTREAM_UNAVAILABLE` o `504 UPSTREAM_TIMEOUT` |
| api-gateway → planner-service | 5 s; **12 s** para pedir una propuesta de plan | Igual que la fila anterior | Igual que la fila anterior |
| api-gateway → forum-service | 5 s; **20 s** para subir un PDF | Igual que la fila anterior | Igual que la fila anterior |
| planner-service → proveedor de IA | **8 s de presupuesto total**: un intento de hasta 6 s y, como mucho, un reintento | 1 reintento, sólo si el primer intento falló rápido (error de conexión, `429` o `5xx`) y quedan al menos 3 s del presupuesto. Espera de 300 ms ± 20 %. | Se arma la propuesta con el motor de reglas (RN-09) y se marca `generatedBy: reglas` |
| sistema de otro grupo → planner-service | planner-service responde en menos de **10 s** (8 s de la IA + motor de reglas) | Los decide el consumidor; le recomendamos timeout de 12 s y hasta 3 reintentos con la misma `Idempotency-Key` | Ver la tabla de errores del [contrato](../contracts/README.md#9-errores) |

Criterios detrás de los valores:

- **Los timeouts se escalonan de afuera hacia adentro.** Cada capa espera un poco más que la que tiene detrás: el frontend (15 s) espera más que el gateway (12 s para la propuesta), y el gateway más que el presupuesto de planner-service (10 s). Así la capa interna siempre tiene tiempo de responder con su degradación (por ejemplo, el plan por reglas) antes de que la externa abandone el pedido.
- **Sólo se reintentan operaciones idempotentes.** El gateway nunca reintenta un `POST`, `PUT`, `PATCH` ni `DELETE`, porque no sabe si el servicio llegó a aplicar el cambio. Los reintentos de escrituras los hace el cliente, con `Idempotency-Key`, que es quien sabe que se trata del mismo pedido.
- **A lo sumo un reintento por salto.** Los reintentos se multiplican cuando hay varias capas (3 reintentos en 3 capas son hasta 27 llamadas). Con un único reintento, y sólo en el gateway para lecturas, una caída no se amplifica.
- **La llamada a la IA tiene un presupuesto total**, no un timeout por intento: el reintento sólo se hace si entra dentro de los 8 s.

#### 2.2 Manejo de errores

- El gateway traduce las fallas de los servicios a errores uniformes en formato *Problem Details* (RFC 9457), con un `code` estable y el `correlationId`:
  - el servicio no responde dentro del timeout: `504 UPSTREAM_TIMEOUT`;
  - no se puede conectar o responde `502` o `503` después del reintento: `503 UPSTREAM_UNAVAILABLE`;
  - los errores `4xx` del servicio se devuelven tal cual, porque son errores del pedido y no del sistema.
- Cada servicio distingue **errores del pedido** (`4xx`, no se reintentan) de **errores transitorios** (`5xx`, timeouts y errores de red, que se pueden reintentar).
- Una falla de la IA **no es un error** para quien pide el plan: es una degradación controlada (RN-09) que se informa en la respuesta.

#### 2.3 Respuestas tardías o ausentes

- Toda llamada saliente usa un `context.Context` con *deadline*. Cuando vence, se cancela la llamada, se descarta cualquier respuesta que llegue después y se corta el trabajo pendiente (por ejemplo, las consultas a la base que respetan el contexto).
- Una **respuesta tardía de la IA** se descarta: la propuesta ya se armó con el motor de reglas y no se mezclan las dos.
- **Escritura que se completó pero cuya respuesta no llegó:** el cliente no sabe si se aplicó. Por eso las operaciones que no se pueden duplicar exigen `Idempotency-Key`, y el reintento devuelve el resultado ya guardado en lugar de repetir el efecto.
- Los servidores HTTP en Go configuran `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` e `IdleTimeout`, para que un cliente lento no retenga conexiones indefinidamente.

#### 2.4 Idempotencia en la comunicación síncrona

| Operación | Mecanismo | Alcance y vigencia |
|---|---|---|
| Confirmar un plan (RF-09, RN-14) | Encabezado `Idempotency-Key` obligatorio. La clave se guarda con `UNIQUE` en la misma transacción que reserva las sesiones (ver [ADR-003](ADR-003-persistencia.md)). Un reintento devuelve el resultado de la primera confirmación. | Por estudiante. Se conserva junto con el plan. |
| Generar un plan desde otro sistema (RF-13) | Encabezado `Idempotency-Key` obligatorio. Se guarda la respuesta para devolver la misma propuesta ante un reintento. | Por API key, durante 24 h (ver [ADR-008](ADR-008-contrato-propio.md)). |
| Moderar una publicación (RN-23) | Actualización condicional: sólo pasa a `aprobada` o `rechazada` si está `pendiente`. Una segunda moderación recibe `409` "ya moderada". | — |
| Calificar un resumen (RN-30) | *Upsert* sobre el índice único `(summaryId, userId)`: repetir la calificación reemplaza el puntaje. | — |
| Lecturas (`GET`) | Idempotentes por definición. | — |

Las demás altas (crear una materia, subir un resumen) no llevan clave de idempotencia en esta versión: ni el gateway ni el frontend las reintentan automáticamente. Se acepta que un doble clic pueda crear un duplicado, que el estudiante puede borrar.

#### 2.5 Correlación

El gateway genera un `X-Correlation-Id`, o respeta el que recibe, y lo propaga a cada servicio. Los servicios lo incluyen en sus logs, en las llamadas salientes y en los eventos que publican. La estrategia completa de logs, métricas y trazas se define en el ADR-011 (D11).

### 3. Comunicación asíncrona

#### 3.1 Topología en RabbitMQ

```mermaid
flowchart LR
    FS[forum-service<br/>relay del outbox] -->|summary.approved<br/>summary.rejected<br/>summary.deleted| EX{{exchange<br/>forum.events<br/>topic}}
    EX -->|summary.approved<br/>summary.rejected| QN[notifications.summary-moderation]
    EX -->|summary.approved<br/>summary.deleted| QI[forum.search-indexer]
    QN --> NS[notification-service]
    QI --> IX[indexador de forum-service]
    NS -. reintento .-> RN[notifications.retry<br/>TTL = backoff] -. vence .-> QN
    NS -. agota reintentos<br/>o error permanente .-> DN[notifications.dlq]
    IX -. agota reintentos .-> DI[forum.search-indexer.dlq]
```

| Elemento | Tipo | Detalle |
|---|---|---|
| `forum.events` | *Exchange* `topic`, durable | Único *exchange* de eventos de forum-service. La *routing key* es el tipo de evento. |
| `notifications.summary-moderation` | Cola durable | Enlazada a `summary.approved` y `summary.rejected`. La consume notification-service. |
| `forum.search-indexer` | Cola durable | Enlazada a `summary.approved` y `summary.deleted`. La consume el indexador, que es parte de forum-service (ver [ADR-001](ADR-001-limites-de-servicios.md)). |
| `notifications.retry` | Cola durable sin consumidores | Cola de espera: cada mensaje tiene un TTL igual a su espera de reintento y, al vencer, vuelve a `notifications.summary-moderation`. Así la espera no bloquea a las demás notificaciones (RN-34). |
| `notifications.dlq` | Cola durable | Mensajes que no se pudieron procesar (ver 3.5). |
| `forum.search-indexer.dlq` | Cola durable | Lo mismo para el indexador. |

Los mensajes se publican como persistentes (`delivery_mode = 2`), con confirmación del broker (*publisher confirms*), y se consumen con confirmación manual (`ack` después de procesar) y un `prefetch` de 10.

Para publicar y consumir se usa la librería de RabbitMQ trabajada en clase (CLASE_4), que implementa los reintentos con *backoff* exponencial.

#### 3.2 Formato de los eventos

Todos los eventos comparten un sobre común, en JSON:

```json
{
  "eventId": "6f1d2b9e-3c4a-4e8b-9f0a-1b2c3d4e5f60",
  "eventType": "summary.rejected",
  "eventVersion": 1,
  "occurredAt": "2026-10-20T14:03:11Z",
  "producer": "forum-service",
  "correlationId": "c0a8012e-7f3b",
  "data": {
    "summaryId": "6650f1c2a9e4b3d2c1a0f9e8",
    "title": "Resumen de integrales dobles",
    "subject": "Análisis Matemático II",
    "author": { "id": "u-123", "name": "Ana Pérez", "email": "ana@example.com" },
    "moderatedBy": "u-001",
    "moderatedAt": "2026-10-20T14:03:11Z",
    "reason": "El PDF está incompleto: faltan las páginas 3 a 5."
  }
}
```

| Evento | Cuándo se emite | `data` |
|---|---|---|
| `summary.approved` | Una publicación pasa de `pendiente` a `aprobada` | `summaryId`, `title`, `subject`, `author` (id, nombre y mail), `moderatedBy`, `moderatedAt` |
| `summary.rejected` | Una publicación pasa de `pendiente` a `rechazada` | Lo mismo que `summary.approved`, más `reason` |
| `summary.deleted` | El administrador elimina una publicación, en cualquier estado | `summaryId`, `deletedBy`, `deletedAt` (no genera mail, RN-35) |

- **`eventId`** es un UUID v4 que se genera al momento del cambio de estado y viaja también como `message_id` de AMQP. Es la clave de idempotencia de los consumidores.
- **`eventVersion`** permite evolucionar el formato. Agregar campos es compatible y no cambia la versión, así que los consumidores ignoran los campos que no conocen. Quitar o cambiar un campo implica una nueva versión, y durante la transición se publican las dos.
- El evento lleva los datos que necesita notification-service para escribir el mail (nombre y mail del autor copiados al publicar, según el [ADR-001](ADR-001-limites-de-servicios.md)), así no consulta a otro servicio.
- El indexador **no confía en el contenido del evento**: lo usa como aviso y relee el documento actual en MongoDB. Si el resumen está `aprobado`, lo indexa; si no, lo saca del índice. Así el orden de llegada de los eventos no importa.

#### 3.3 Publicación: *outbox* dentro del documento

1. Al moderar, forum-service hace **una única actualización atómica y condicional** sobre el documento del resumen: cambia el estado solamente si está `pendiente` (RN-21, RN-23) y, en la misma operación, agrega el evento a un arreglo `outbox` del documento, con `publishedAt: null`.
2. Un proceso de *relay* dentro de forum-service revisa cada **1 s** los documentos con eventos sin publicar (índice sobre `outbox.publishedAt`), los publica en `forum.events` y, cuando el broker confirma, marca `publishedAt`.
3. Si RabbitMQ está caído, los eventos quedan en el *outbox* y el *relay* reintenta con espera exponencial (1 s, 2 s, 4 s…, hasta 30 s entre intentos). La moderación nunca espera al broker (RN-33).
4. Si el proceso se cae después de publicar y antes de marcar `publishedAt`, el evento se publica de nuevo. La entrega es **al menos una vez**, y los consumidores descartan los duplicados por `eventId`.

En condiciones normales, un evento llega al broker entre 1 y 2 s después de la moderación, lo que deja margen para el plazo de 1 minuto de RN-26.

#### 3.4 Consumo idempotente en notification-service

notification-service registra cada evento en la colección `sent_notifications`, con índice único sobre `eventId` y un estado (`procesando`, `enviado` o `fallido`):

1. Al recibir un mensaje, intenta insertar `{eventId, estado: procesando}`.
2. Si el `eventId` ya existe con estado `enviado`, es un duplicado: hace `ack` y lo descarta sin mandar el mail.
3. Si no, envía el mail por SMTP con un timeout de 10 s, marca el registro como `enviado` y recién después hace `ack`.

Queda una ventana mínima en la que el mail se envió pero el proceso se cayó antes de marcar `enviado`. En ese caso, la reentrega produce un segundo mail. Se acepta, porque lo contrario (marcar antes de enviar) arriesga **perder** el mail, y RN-32 considera peor la pérdida que el duplicado. La ventana se mide en la Entrega 2.

#### 3.5 Mensajes fallidos

| Tipo de error | Ejemplos | Tratamiento |
|---|---|---|
| **Transitorio** | El servidor SMTP no responde o rechaza temporalmente (`4xx`); MongoDB no disponible | Reintento con espera exponencial: **5 s, 15 s, 45 s, 2 min 15 s y 6 min 45 s** (± 20 %). Son 5 reintentos en unos 10 minutos. El mensaje espera en `notifications.retry`, con el número de intento en el encabezado `x-retry-count`, sin frenar a los demás. |
| **Permanente** | JSON inválido, `eventType` o `eventVersion` desconocidos, faltan campos, dirección de mail inexistente (SMTP `5xx`) | Va directo a `notifications.dlq`, sin reintentos. |
| **Reintentos agotados** | El servidor de mail sigue caído después de los 5 reintentos | Va a `notifications.dlq` y el registro queda como `fallido` (RN-34). |

- Los mensajes de la DLQ conservan el motivo y la cantidad de intentos. Cuando se resuelve la causa (por ejemplo, vuelve el servidor de mail), se **reinyectan** a la cola principal, y la idempotencia por `eventId` garantiza que no se dupliquen los mails ya enviados (CA-26).
- La cantidad de mensajes en cada DLQ es una métrica con alerta (ADR-011).
- El indexador usa la misma política, con esperas más cortas (1 s, 2 s, 4 s, 8 s y 16 s) para respetar el plazo de 1 minuto de RN-26, y su DLQ es `forum.search-indexer.dlq`. Como el índice es derivado, además se reconcilia periódicamente con MongoDB; el detalle va en el ADR-006 (D6).

## Consecuencias

**Positivas**

- La moderación termina aunque el mail o RabbitMQ estén caídos, y ningún evento se pierde porque queda guardado en el mismo documento que el cambio de estado.
- Un reintento de red nunca duplica sesiones de un plan, propuestas para otro grupo, calificaciones ni mails ya enviados.
- Los timeouts escalonados garantizan que la degradación (plan por reglas) llegue al usuario antes de que una capa externa abandone el pedido.
- Los mensajes fallidos no se pierden ni bloquean a los demás: esperan en una cola de reintento o quedan en una DLQ observable y reprocesable.

**Negativas / limitaciones aceptadas**

- La entrega de eventos es **al menos una vez**: todo consumidor tiene que ser idempotente.
- Existe una ventana mínima en la que un mail puede enviarse dos veces (se prefiere al riesgo de perderlo).
- El *relay* del *outbox* agrega hasta 1 s de demora y una consulta periódica a MongoDB. Si forum-service corre en varias instancias, un mismo evento puede publicarse más de una vez, lo que los consumidores ya toleran.
- Si el servidor de mail está caído más de unos 10 minutos, los mails quedan en la DLQ y hay que reinyectarlos. No se envían solos al volver el servicio.
- Las altas comunes (materias, resúmenes) no tienen idempotencia y un doble envío puede duplicarlas.

**A validar en la Entrega 2**

- Medir la latencia real del proveedor de IA y ajustar el presupuesto de 8 s, y evaluar un *circuit breaker* que la omita directamente cuando falla seguido (ADR-010, D10).
- Que la librería de RabbitMQ de clase permita reintentos diferidos mediante la cola de espera, sin bloquear el consumo.
- Medir el tiempo entre una aprobación y su aparición en la búsqueda, contra el plazo de 1 minuto de RN-26.
- Definir la comunicación con la capacidad del otro grupo (ADR-009, D9).

## Validación (Entrega 2, 2026-10-19)

**Resultado: la parte síncrona de planner-service se mantiene, con un ajuste en la concurrencia. La parte asíncrona todavía no está implementada.**

### Lo que se implementó y cómo se verificó

| Decisión | Implementación | Evidencia |
|---|---|---|
| `Idempotency-Key` obligatoria al confirmar (2.4) | Sin clave, `422` con la regla RN-14. Misma clave y mismo plan: devuelve el resultado guardado. Misma clave con otro plan: `422 IDEMPOTENCY_KEY_REUSED`. | Tests de casos de uso e integración; prueba de carga con un reintento por flujo. |
| Errores en *Problem Details* con `code` estable y `correlationId` (2.2) | `internal/adapters/httpapi`: cada error indica además la regla del SPEC incumplida (por ejemplo `RN-12`). | Probado a mano con curl (401, 409, 422). |
| Correlación (2.5) | planner-service respeta el `X-Correlation-Id` que recibe, o lo genera, y lo devuelve en la respuesta. Los logs son JSON con `correlationId`, `traceId`, servicio e instancia. Las trazas se exportan por OTLP a Jaeger. | Trazas `POST .../confirm` → `postgres.confirm_plan` visibles en Jaeger. |
| Presupuesto de 8 s y fallback para la IA (2.1) | Adaptador de Groq con *circuit breaker* y fallback al motor de reglas ([ADR-010](ADR-010-resiliencia.md)). | Tests del adaptador con un servidor falso: respuesta inválida, un reintento ante `5xx`, ningún reintento ante `4xx`, fallback y *circuit breaker*. |

**Ajuste respecto de la decisión original.** La tabla 2.4 y el contrato prevén un `409` cuando llegan a la vez dos confirmaciones con la misma clave. Como la confirmación bloquea la fila del estudiante ([ADR-003](ADR-003-persistencia.md)), el segundo pedido espera a que termine el primero y recibe el resultado ya guardado (`200`), que es lo que el cliente quería. El `409 REQUEST_IN_PROGRESS` queda como resguardo si la clave primaria de `confirmations` llegara a chocar.

**Agregado.** Al arrancar, planner-service reintenta la conexión a PostgreSQL con espera exponencial (1, 2, 4, 8 y 16 s), como en la demo de la clase 4, para no fallar si la base todavía está iniciando.

### Diferencias detectadas que hay que corregir *(corregidas: ver Validación final)*

- Los servidores HTTP tienen que configurar también `IdleTimeout` (2.3). planner-service configura `ReadHeaderTimeout`, `ReadTimeout` y `WriteTimeout`, pero todavía no `IdleTimeout`.
- El [ADR-010](ADR-010-resiliencia.md) fija 3 s por consulta a PostgreSQL y `503 SERVICE_UNAVAILABLE` si la base no responde. Hoy las consultas usan el contexto del pedido, sin un límite propio, y una base caída se informa como `500`.
- La IA está implementada pero todavía no está conectada en el arranque del servicio (`cmd/planner-service/main.go`).
- Los timeouts del api-gateway hacia los servicios (5 s y 12 s para la propuesta) dependen de la rama de observabilidad del gateway.

### Pendiente *(implementado: ver Validación final)*

La comunicación asíncrona (sección 3: *outbox* en forum-service, RabbitMQ, consumidor idempotente en notification-service y *dead letter queues*) se implementa con el foro y las notificaciones, para la presentación final.

### Actualización (2026-10-30) *(revertida: ver la actualización del 2026-12-07)*

El indexador de búsqueda ya no consume `forum.search-indexer`: lee los cambios directamente de MongoDB por `updatedAt` cada 5 s ([ADR-006, actualización](ADR-006-busqueda.md#actualización-2026-10-30-implementación)). La cola `forum.search-indexer` y su DLQ no se crean. Los eventos `summary.*` del *outbox* se siguen publicando para notification-service y el consumo de beneficios.

## Actualización (2026-10-29): nombre y mail del autor en los eventos de moderación

**Resultado: `summary.approved` y `summary.rejected` llevan `author` con `id`, `name` y `email`, como define la sección 3.2**, para que notification-service mande el mail sin consultar a otro servicio. Hasta ahora el evento no tenía el mail porque forum-service no lo conocía.

Cómo llegan a forum-service: users-service pone `name` y `email` en el JWT; el api-gateway se los pasa en `X-User-Name` y `X-User-Email` (codificados con `url.QueryEscape` y sin aceptar nunca los que mande el cliente), y forum-service los copia en el resumen al publicar. El detalle está en la actualización del mismo día del [ADR-003](ADR-003-persistencia.md).

Ejemplo de `data.author` en un `summary.approved` guardado en el *outbox*:

```json
{ "id": "3tayky3g3yrynqv3ole5txkesx", "name": "Ana Pérez", "email": "ana.perez@mail.com" }
```

- **Documentos de sistemas externos:** el autor no tiene cuenta en Estudiario, así que su `author` no lleva `id` ni `email`, y el evento tiene `notifyAuthor: false` y, si es una aprobación, `awardBenefits: false` (RN-41). Los consumidores deciden con esos dos campos, sin deducirlo de `source`.
- **Un resumen publicado con un token sin `name` ni `email`** (por ejemplo, de `devtoken`) genera un evento sin `email`. notification-service tiene que tratar ese caso como un evento que no puede notificar.
- El mail del autor viaja sólo en los eventos internos: no aparece en ninguna respuesta de la API del foro ni de la capacidad `/v1`.

## Actualización (2026-11-09): control de tráfico en el api-gateway

El enunciado pide para la presentación final un **punto de entrada único con autenticación, direccionamiento y control de tráfico**. El gateway ya autenticaba y direccionaba, pero no limitaba el tráfico: un cliente podía mandar pedidos sin límite, y el login no tenía freno contra quien prueba contraseñas.

**Decisión.** El api-gateway limita los pedidos con un balde de fichas (*token bucket*) en memoria, antes de reenviarlos (`internal/ratelimit`):

| Rutas | Clave | Cupo por defecto | Por qué |
|---|---|---|---|
| Con JWT (`/api/users/*`, `/api/planner/*`, `/api/forum/*`) | El usuario del token (`X-User-Id`, que completa el gateway después de validarlo, así el cliente no lo elige) | **120 por minuto**, ráfagas de 60 | Una pantalla hace de 3 a 10 pedidos al abrirse: el uso normal no se acerca. Frena a un cliente que acapara el sistema. |
| Públicas (`POST /api/users/register` y `/login`) | La IP del cliente (primera de `X-Forwarded-For`, que en la nube pone Caddy) | **20 por minuto**, ráfagas de 10 | Frena los intentos de adivinar contraseñas y las altas masivas. |

- Al superar el cupo, el gateway responde **`429 RATE_LIMITED`** (*Problem Details*) con `Retry-After`, sin llegar al servicio. Todas las respuestas informan `RateLimit-Limit` y `RateLimit-Remaining`.
- Los cupos se configuran con `RATE_LIMIT_USER_PER_MIN` y `RATE_LIMIT_PUBLIC_PER_MIN`. Para una prueba de carga con muchos usuarios desde una sola máquina hay que subirlos.
- La capacidad del Grupo 4 (`/v1`) no pasa por el gateway: tiene su propio cupo por API key en forum-service ([ADR-014](ADR-014-contrato-documentos.md)).

**Consecuencias.**

- El estado vive en memoria del gateway: si se reinicia, los cupos vuelven a empezar. Con una sola instancia del gateway es suficiente. Con varias, habría que compartirlo, por ejemplo en Memcached.
- Sin Caddy adelante (en local), un cliente podría elegir su propia `X-Forwarded-For` y saltear el cupo por IP. En la nube, Caddy pone la IP real.

**Validación** (sistema levantado): 12 logins seguidos desde la misma IP dan 10 respuestas `401` (contraseña incorrecta) y después `429` con `Retry-After: 3`. Un usuario logueado que manda 70 pedidos seguidos recibe 61 `200` y 9 `429`. Los tests del gateway comprueban que el pedido rechazado no llega al servicio y que otra IP u otro usuario no se ven afectados.

## Validación final (2026-11-10)

**Resultado: la comunicación síncrona y la asíncrona están implementadas como se decidió.**

**Diferencias de la Entrega 2, corregidas:**

| Diferencia | Cómo quedó |
|---|---|
| Faltaba `IdleTimeout` en los servidores HTTP | Los cinco servicios configuran `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` e `IdleTimeout`. |
| PostgreSQL sin timeout propio y `500` con la base caída | 3 s por consulta en planner-service (2 s en users-service, alineado con el gateway) y `503 SERVICE_UNAVAILABLE`; probado en la jornada de fallas. |
| La IA no estaba conectada en el arranque | `cmd/planner-service/main.go` arma el adaptador de Groq con *fallback* al motor de reglas. |
| Timeouts del gateway pendientes | 3 s a users-service (10 s a `/me/club`), 5 s a planner y forum, 12 s a la propuesta y 20 s a la subida de un PDF. |

**Comunicación asíncrona (sección 3):**

| Decisión | Implementación |
|---|---|
| *Outbox* en forum-service | El evento se guarda en el mismo documento que el cambio de estado y un *relay* lo publica en `forum.events`. |
| Consumidores idempotentes | notification-service registra el `eventId` antes de mandar el mail; users-service guarda los puntos con clave por resumen y los eventos procesados. Con dos instancias del foro un evento llegó dos veces y no tuvo efecto. |
| Reintentos con espera y DLQ | Cada cola tiene su cola de reintentos (TTL por mensaje: 5 s, 15 s, 45 s, 2 min 15 s, 6 min 45 s) y su DLQ: `notifications.*`, `users.benefits.*`, `users.external-authors.*`. |
| Un usuario de RabbitMQ por servicio | Ninguno puede declarar colas; cada uno sólo publica o lee lo suyo (`deploy/rabbitmq/init-broker.sh`). |

La comunicación con el proveedor de otro grupo quedó en el [ADR-015](ADR-015-club-de-beneficios.md), y el control de tráfico del gateway, en la actualización del 2026-11-09 de este ADR.

## Actualización (2026-12-07): vuelve la cola `forum.search-indexer`

**Resultado: el indexador de búsqueda consume otra vez `forum.search-indexer`, como decidía la sección 3, y se suma el evento `summary.rated`.** En la defensa se marcó que el índice se actualizaba por *polling* a MongoDB (actualización del 2026-10-30) y no por el flujo asíncrono de esta sección. El porqué y el comportamiento con Solr caído están en la [actualización del mismo día del ADR-006](ADR-006-busqueda.md#actualización-2026-12-07-la-indexación-vuelve-a-ser-por-eventos).

**Topología** (la crea `deploy/rabbitmq/init-broker.sh`, con el mismo esquema que las colas de users-service):

| Elemento | Tipo | Detalle |
|---|---|---|
| `forum.search-indexer` | Cola durable | Enlazada a `forum.events` con `summary.approved`, `summary.deleted` y `summary.rated`. La consumen las dos instancias de forum-service (prefetch 10, `ack` manual). |
| `forum.search-indexer.retry` | Cola durable sin consumidores | Cada mensaje lleva un TTL igual a su espera (1 s, 2 s, 4 s, 8 s y 16 s, ± 20 %, sección 3.5) y, al vencer, vuelve a `forum.search-indexer`. |
| `forum.search-indexer.dlq` | Cola durable | Mensajes inválidos o con los reintentos agotados, con `x-failure-reason` y `x-retry-count`. Alerta `IndexadorEnLaDLQ` (ADR-011). |

**Permisos del usuario de forum-service:** antes sólo podía publicar en `forum.events`. Ahora lee **sólo** `forum.search-indexer` y publica en `forum.events` y en el *exchange* por defecto (para mandar a `.retry` y `.dlq`), como los usuarios de notification-service y users-service. Sigue sin poder declarar ni borrar colas o *exchanges*.

**Evento nuevo** (se suma a la tabla de la sección 3.2):

| Evento | Cuándo se emite | `data` |
|---|---|---|
| `summary.rated` | Un estudiante califica (o cambia su calificación de) un resumen aprobado | `summaryId`, `rating` (`average` y `count`), `ratedAt`. No lleva quién calificó. |

Se guarda en el *outbox* en la misma actualización que el promedio (sección 3.3). A diferencia de los demás, el *relay* lo **saca del *outbox*** cuando RabbitMQ lo confirma, en lugar de marcar `publishedAt`: hay uno por calificación y no es historia del resumen. Sólo lo consume el indexador; notification-service y users-service no lo reciben porque sus colas no están enlazadas a esa *routing key*.

**Con Solr caído** el indexador no gasta los reintentos: manda a `.retry` el mensaje que falló y deja de consumir hasta que Solr vuelve a responder, así los cambios esperan en la cola en lugar de terminar en la DLQ (ADR-006). La DLQ queda para lo que falla con Solr andando.

## Actualización (2026-12-08): estado de los servicios para el administrador

**Contexto.** En la defensa se marcó que el sistema mide su estado (métricas, alertas, chequeos de salud) pero nadie lo ve desde la aplicación: Grafana y Prometheus quedan fuera de la app y, en la nube, detrás de un túnel. El administrador necesita saber de un vistazo qué servicio está caído sin salir de Estudiario.

**Decisión.** El api-gateway expone **`GET /api/admin/status`**, que arma él mismo consultando el `GET /health` de cada servicio. Es una **llamada síncrona nueva del gateway a los servicios**, que se suma al mapa de la sección 1:

| Origen → destino | Tipo | Protocolo | Para qué |
|---|---|---|---|
| api-gateway → `/health` de users, planner, cada instancia de forum y notification | Síncrona | HTTP | Estado de los servicios para la pantalla *Estado del sistema* del administrador |

| Aspecto | Cómo queda |
|---|---|
| Quién puede | Sólo el rol `admin`. El gateway valida el JWT (`401` sin token) y después el rol con `auth.RequireRole` (`403 FORBIDDEN` para un estudiante). El rol sale del token: lo que mande el cliente en `X-User-Role` se borra antes. Pasa por el cupo por usuario de la actualización del 2026-11-09. |
| Qué consulta | Los `/health` en **paralelo**: users-service, planner-service, **cada instancia** de forum-service por su dirección (no a través del balanceo, para ver las dos) y notification-service (`NOTIFICATION_SERVICE_URL`, puerto 8084, que el gateway no usaba). |
| Timeout | **2 s por chequeo**. Como van en paralelo, la respuesta tarda como mucho unos 2 s aunque un servicio esté colgado. |
| Reintentos | **Ninguno.** Es una foto del momento: la pantalla vuelve a pedirla sola cada pocos segundos. |
| Clasificación | `200` → `ok`; `503` con `status: degraded` → `degraded` (el servicio anda, su base no); sin conexión, timeout u otro código → `down`, con el motivo en `detail`. Para forum-service se suma `inRotation`, el estado que ya tiene el balanceador ([ADR-012](ADR-012-balanceo-de-carga.md)). |
| Respuesta | Siempre `200` con `Cache-Control: no-store`: que un servicio esté caído es el dato, no un error del pedido. Incluye `grafanaUrl` (`GRAFANA_PUBLIC_URL`) para abrir el tablero del [ADR-011](ADR-011-observabilidad.md). |

**Por qué en el gateway y no en un servicio nuevo.** El gateway ya conoce la dirección de cada servicio y el estado del balanceo del foro, y es el único componente que puede llegar a todos. No es lógica de negocio: no toca datos ni reglas del dominio, sólo lee los chequeos de salud que ya existían. Tampoco rompe la regla de que no hay llamadas síncronas *entre servicios propios*: los servicios siguen sin llamarse entre ellos.

**Consecuencias.**

- Un administrador ve el estado sin entrar a Grafana. Grafana sigue siendo el lugar para el detalle (tráfico, latencia, colas y alertas).
- El estado es el del **momento** del pedido. Una caída de pocos segundos entre dos consultas puede no verse; para eso están las alertas.
- `degraded` sólo refleja la base de datos de cada servicio, porque es lo que miran sus `/health`. Que Solr, RabbitMQ o el Club estén caídos se ve en Grafana, no en esta pantalla.
- Cada consulta del administrador son cinco pedidos internos chicos. Con el cupo por usuario y la actualización cada pocos segundos, no pesa.

**Validación** (sistema levantado con `docker compose up --build`, pidiendo por el frontend en `localhost:5173/api/...`):

| Prueba | Resultado |
|---|---|
| Admin, todo arriba | `200`, los seis componentes `ok`, las dos instancias del foro con `inRotation: true` |
| Estudiante / sin token | `403 FORBIDDEN` / `401` |
| `docker compose stop forum-service-2` | `forum-service-2`: `down`, "no se pudo conectar", `inRotation: false`; respuesta en 66 ms |
| `docker compose stop postgres` | users-service y planner-service `degraded`, "la base no responde"; el foro y notification `ok` |
| `docker compose pause notification-service` (colgado) | Respuesta `200` en 2,0 s, notification-service `down`, "no respondió en 2 s"; ningún `5xx` en el gateway |
| Todo de vuelta | Los seis `ok` otra vez, sin reiniciar el gateway |

Los tests del gateway (`internal/status` y `cmd/api-gateway`) cubren la clasificación de cada caso, el orden, que un servicio colgado no frene a los demás, el `401`, el `403` aunque el cliente mande `X-User-Role: admin`, y el `405` para otros métodos.

## Actualización (2026-12-08): librería de RabbitMQ y capacidad retirada

Dos partes de este ADR ya no describen el sistema. No se borran, para conservar la historia de la decisión:

**1. Librería de RabbitMQ (sección 3.1).** Decía que se usaba la librería trabajada en clase (CLASE_4). Los servicios usan directamente **`github.com/rabbitmq/amqp091-go`**, el cliente oficial de RabbitMQ para Go, con un paquete `internal/broker` propio en cada servicio que consume (notification-service, users-service y forum-service). Los reintentos diferidos no los da una librería: cada `broker` publica el mensaje que falló en la cola `.retry` de su consumidor con un TTL igual a la espera y el número de intento en `x-retry-count`; al vencer, RabbitMQ lo devuelve a la cola original, y agotados los intentos va a la `.dlq` (sección 3.5). Es el mismo mecanismo que describía la sección 3, implementado en cada servicio, y no bloquea el consumo de los demás mensajes (lo que la sección *Consecuencias* pedía verificar de la librería de clase).

**2. Capacidad para otro grupo en planner-service (secciones 1, 2.1 y 2.4).** El mapa de comunicaciones (filas *sistema de otro grupo → planner-service* y *planner-service → capacidad de otro grupo*), el timeout de la sección 2.1 y la fila *Generar un plan desde otro sistema (RF-13)* de la sección 2.4 corresponden a la capacidad que planner-service iba a publicar. **Se retiró el 2026-10-29** (RF-13 y CA-14 de la SPEC): la cátedra asignó como capacidad publicada el registro y la consulta de documentos, que expone **forum-service** en `/v1` ([ADR-014](ADR-014-contrato-documentos.md)), y como capacidad consumida el Club de Beneficios del Grupo 1, que usa **users-service** ([ADR-015](ADR-015-club-de-beneficios.md)). planner-service no recibe pedidos de otros sistemas ni llama a otro grupo: sólo atiende al frontend y al agente por MCP a través del api-gateway, y llama al proveedor de IA. El mapa vigente está en [ARCHITECTURE, sección 4](../ARCHITECTURE.md#4-comunicación-entre-componentes).

## Actualización (2026-12-09): mails por un proveedor SMTP real en la nube

**Problema.** En la nube los mails iban a Mailpit, que los guarda y no los envía: el autor nunca se enteraba de la moderación, y la persona de la agencia del Grupo 4 recibía una cuenta (RF-30) cuya contraseña no le llegaba. El sistema mandaba el mail "exactamente una vez" (RN-32) a un lugar que nadie leía. Los clientes de mail de notification-service y users-service hablaban SMTP sin login ni cifrado, que es lo único que acepta Mailpit y lo que ningún proveedor real acepta.

**Decisión.** Los dos clientes (`internal/mail`) suman **STARTTLS y login (AUTH PLAIN)**, que se activan sólo si hay usuario configurado:

| Variable | Local | Nube |
|---|---|---|
| `SMTP_ADDR` | `mailpit:1025` | El proveedor, por ejemplo `smtp.gmail.com:587` (Azure bloquea el puerto 25) |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | Vacías: sin login, como antes | El usuario y la contraseña de aplicación del proveedor, sólo en el `.env` de la VM (`setup.sh` los pregunta) |
| `MAIL_FROM` | `Estudiario <no-reply@estudiario.local>` | Con Gmail, la misma dirección del usuario |

- **Nunca se manda la contraseña sin cifrar:** con usuario, el cliente exige STARTTLS y verifica el certificado del servidor. Si el servidor no lo ofrece, no hace login y el envío falla (salvo un servidor local, para los tests).
- **Un login rechazado es transitorio, no permanente.** No es un problema del mail sino de la configuración: se reintenta con la política de la sección 3.5 y, si no se corrige, el mensaje termina en la DLQ con el motivo ("rechazó el usuario o la contraseña") y salta `MensajesEnLaDLQ`. Una dirección inexistente (`5xx` en `RCPT TO`) sigue siendo permanente.
- Sin `SMTP_USERNAME`, todo queda como estaba: en local, Mailpit; en una nube sin proveedor configurado, también.

**Por qué Gmail con contraseña de aplicación.** No necesita dominio propio ni verificar un remitente: alcanza una cuenta del grupo con verificación en dos pasos. Manda unos 500 mails por día, de sobra para la evaluación. Cambiar a otro proveedor (Brevo, Mailgun) es cambiar las cuatro variables, sin tocar código.

**Consecuencias.**

- El autor recibe el mail de moderación y la persona de la agencia recibe su contraseña.
- La contraseña de aplicación es un secreto más de la VM: va sólo en su `.env`, con permisos `600`, como las demás.
- Gmail puede marcar como spam algunos mails de una cuenta nueva. Para un uso real habría que pasar a un proveedor transaccional con dominio verificado (SPF y DKIM).

**Validación.**

- Tests de los dos clientes con un servidor SMTP falso que ofrece STARTTLS (con el certificado de prueba de `httptest`) y exige login: con usuario cifra y después se autentica; una contraseña incorrecta da un error transitorio que nombra `SMTP_PASSWORD`; sin usuario no intenta el login; a un servidor remoto sin STARTTLS no le manda la contraseña.
- Con el sistema levantado en local (sin usuario), aprobar un resumen sigue dejando el mail en Mailpit, sin errores: no cambia nada para quien desarrolla.
- La prueba contra Gmail se hace en la VM al cargar las credenciales del grupo (`deploy/azure/README.md`).
