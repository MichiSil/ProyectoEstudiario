# ADR-011: Observabilidad

- **Estado:** Aceptada (métricas, tablero y alertas implementados: ver [*Actualización (2026-11-09)*](#actualización-2026-11-09))
- **Fecha:** 2026-10-19
- **Decisión del enunciado:** D11
- **Reemplaza a:** —

## Contexto

El enunciado (2.10) pide que el sistema permita **comprender el estado de una operación sin inspeccionar cada componente a mano**, y que incluya como mínimo **logs estructurados, métricas y un tablero** que muestre su estado general. Para la Entrega 2 pide además **logs estructurados y correlacionados y una primera traza distribuida del flujo principal**; para la presentación final, **logs, métricas y trazas completos, junto con el tablero y la alerta** que se van a usar.

Otras decisiones ya dependen de la observabilidad:

- El [ADR-005](ADR-005-comunicacion.md) (2.5) define que el api-gateway genera o respeta un `X-Correlation-Id` y que cada servicio lo incluye en sus logs, y deja para este ADR la estrategia completa. También pide una métrica con alerta para la cantidad de mensajes en cada *dead letter queue*.
- La sección *Balanceo de carga* de [`ARCHITECTURE.md`](../ARCHITECTURE.md) pide que la distribución entre las instancias de forum-service y su estado se puedan comprobar en el tablero, con métricas separadas por instancia (se detalla en el ADR-012).
- El enunciado pide demostrar el impacto de la caché con métricas (D7) y registrar una caída provocada en `POSTMORTEM.md`, para lo que hacen falta datos de lo que pasó.

El flujo principal de esta entrega es **pedir una propuesta de plan y confirmarlo**: el pedido entra por el api-gateway y lo resuelve planner-service con PostgreSQL. Es el flujo que tiene que poder seguirse de punta a punta.

## Opciones consideradas

**Logs**

1. **Texto libre con `log`.** Es lo más simple, pero no se puede filtrar por campo ni correlacionar pedidos entre servicios.
2. **JSON con `log/slog` de la biblioteca estándar (elegida).** Viene con Go, no agrega dependencias, escribe una línea JSON por evento y permite agregar campos fijos (`service`) y campos del pedido (`correlationId`).
3. **Una librería externa (zap, zerolog).** Es más rápida en volúmenes altos, pero agrega dependencias sin que el volumen del sistema lo justifique.

**Trazas**

1. **Sin trazas, sólo correlation id en los logs.** Permite agrupar los logs de un pedido, pero no muestra cuánto tardó cada salto ni dónde se fue el tiempo.
2. **OpenTelemetry con exportador OTLP y Jaeger (elegida).** Es el estándar abierto: propaga el contexto con el encabezado W3C `traceparent`, instrumenta `net/http` con `otelhttp` y exporta por OTLP, así que se puede cambiar de herramienta sin tocar el código. Jaeger *all-in-one* recibe OTLP y trae la interfaz para ver las trazas en un solo contenedor.
3. **Zipkin.** Cumple la misma función, pero usarlo a través de OpenTelemetry no aporta nada sobre Jaeger, que recibe OTLP directamente.

**Métricas y tablero** *(propuesta: falta validarla en el grupo)*

1. **Prometheus + Grafana.** Cada servicio expone `GET /metrics`, Prometheus las recolecta cada pocos segundos y Grafana arma el tablero y las alertas. Es la combinación más usada, corre en `docker compose` y permite separar las métricas por instancia (necesario para el ADR-012).
2. **Métricas de OpenTelemetry enviadas a un OpenTelemetry Collector**, que las expone a Prometheus. Unifica trazas y métricas en el mismo SDK, pero suma un contenedor más para configurar.
3. **Sólo las métricas que Jaeger calcula a partir de las trazas** (*Service Performance Monitoring*). No necesita instrumentar métricas, pero sólo da tasa, errores y latencia por operación: no sirve para métricas de negocio, de la caché ni de las colas.

## Decisión

### 1. Logs

- Todos los servicios escriben a la salida estándar **una línea JSON por evento** con `log/slog`. Docker los junta y se leen con `docker compose logs`.
- **Campos comunes de cada pedido HTTP:** `time`, `level`, `msg` (`"request"`), `service`, `correlationId`, `method`, `path`, `status` y `durationMs`. planner-service agrega además `instance` (el contenedor que atendió), `traceId` y `spanId`.
- **Nivel según el resultado:** `INFO` para respuestas `2xx` y `3xx`, `WARN` para `4xx` y `ERROR` para `5xx`. Las fallas al llamar a otro componente se loguean como `ERROR` con el motivo en `error`.
- `GET /health` no se loguea, porque lo consultan los healthchecks cada pocos segundos y taparía el resto.
- **Nunca se loguean** contraseñas, tokens, API keys ni el contenido de los resúmenes.

### 2. Correlación

- El api-gateway toma el `X-Correlation-Id` del pedido o, si no viene, genera uno. Lo reenvía al servicio, lo devuelve en la respuesta y lo agrega a cada log del pedido (ADR-005, 2.5).
- El mismo identificador se guarda como atributo `correlation.id` en el span del pedido, así se puede buscar la traza en Jaeger a partir de un log, y viceversa.

### 3. Trazas

- Cada servicio configura OpenTelemetry con el propagador **W3C Trace Context** (`traceparent`) y exporta las trazas por **OTLP/HTTP** a la dirección de `OTEL_EXPORTER_OTLP_ENDPOINT`. En local es Jaeger (`http://jaeger:4318`); si la variable no está, el servicio funciona igual y no exporta.
- El servidor HTTP de cada servicio se envuelve con `otelhttp.NewHandler`: abre un span por pedido o continúa la traza que llega en `traceparent`. Las llamadas salientes usan `otelhttp.NewTransport`, que inyecta el `traceparent`.
- **Primera traza distribuida del flujo principal (Entrega 2):** `api-gateway` (span del pedido y de la llamada HTTP) → `planner-service` (span del pedido). Se ve en Jaeger, en http://localhost:16686.
- Se muestrea el 100 % de las trazas. El volumen del sistema lo permite y así no se pierde ninguna durante las pruebas y la caída controlada.

### 4. Métricas: qué se mide *(propuesta)*

| Grupo | Métrica | Para qué |
|---|---|---|
| Tráfico, errores y latencia de cada servicio | Pedidos por `service`, `instance`, ruta, método y `status`; histograma de duración | Disponibilidad y latencia del SLO; distribución entre instancias (ADR-012) |
| Gateway | Respuestas `503 UPSTREAM_UNAVAILABLE` y `504 UPSTREAM_TIMEOUT` por servicio de destino | Detectar un servicio caído o lento detrás del gateway |
| Plan de estudio | Propuestas generadas por `generatedBy` (`ia` / `reglas`); confirmaciones por resultado (confirmada, rechazada por regla, repetida por `Idempotency-Key`) | Ver la degradación de la IA (RN-09) y el comportamiento de la acción principal (RN-10 a RN-14) |
| Dependencias | Duración y errores de las llamadas al proveedor de IA y a PostgreSQL | Encontrar el límite de capacidad (D13) |
| Caché del foro (cuando exista) | Aciertos y fallos por operación | Medición antes y después que pide el enunciado (ADR-007) |
| Mensajería (cuando exista) | Mensajes en cada cola y en cada *dead letter queue* | Alerta del ADR-005 |

### 5. Objetivo de servicio (SLO) inicial

Se mide sobre los pedidos a `/api/planner/*` que pasan por el api-gateway, en ventanas de 7 días. Los valores salen de los umbrales que ya fijaron otros ADR:

| Objetivo | Valor inicial | De dónde sale |
|---|---|---|
| **Disponibilidad** | 99 % de los pedidos sin respuesta `5xx` (los `4xx` son errores del pedido y no cuentan) | Menos de 1 % de errores, umbral de la prueba de carga del [ADR-013](ADR-013-capacidad-y-costos.md) |
| **Latencia de proponer y confirmar** cuando el plan lo arma el motor de reglas | p95 por debajo de **500 ms** | Umbral de aceptación del [ADR-013](ADR-013-capacidad-y-costos.md) |
| **Latencia de la propuesta** cuando interviene la IA | p95 por debajo de **10 s** | Lo que se le compromete al consumidor en el [ADR-008](ADR-008-contrato-propio.md) |

Se revisan si cambian los umbrales del ADR-013 o el presupuesto de la IA del [ADR-010](ADR-010-resiliencia.md).

### 6. Criterios de alerta *(propuesta)*

| Alerta | Condición | Qué indica |
|---|---|---|
| Errores altos | Más del 5 % de respuestas `5xx` en 5 minutos | Se está consumiendo el margen del SLO de disponibilidad |
| Servicio no disponible | Algún `503 UPSTREAM_UNAVAILABLE` sostenido por 1 minuto, o una instancia que no responde su healthcheck | Un servicio o una instancia del foro está caído |
| Latencia | p95 de proponer o confirmar por encima de 500 ms (o de 10 s cuando interviene la IA) durante 10 minutos | Se incumple el SLO de latencia |
| IA degradada | Más de la mitad de las propuestas armadas por `reglas` en 15 minutos | El proveedor de IA está fallando (RN-09) |
| Mensajes no procesados | Algún mensaje en una *dead letter queue* | Pedido del ADR-005 |

### 7. Tablero *(propuesta)*

Un tablero de estado general con: pedidos por segundo, porcentaje de errores y latencia p95 por servicio; estado de cada instancia y reparto de pedidos entre ellas (ADR-012); propuestas por `generatedBy`; confirmaciones por resultado; y, cuando existan, aciertos de la caché y mensajes en las DLQ.

## Consecuencias

**Positivas**

- Un pedido se puede seguir de punta a punta: el `correlationId` agrupa sus logs en todos los servicios y la traza de Jaeger muestra cuánto tardó cada salto.
- Al usar OpenTelemetry y OTLP, cambiar Jaeger por otra herramienta (o pasar a una en la nube) no requiere cambiar el código.
- Los logs y las trazas ya cubren el flujo principal en la Entrega 2, con lo que se puede analizar la caída controlada del `POSTMORTEM.md`.

**Negativas / limitaciones aceptadas**

- Los logs sólo se ven con `docker compose logs`: no hay un almacenamiento central con búsqueda. Para el volumen del sistema alcanza, y el `correlationId` permite filtrarlos con `grep`.
- Jaeger *all-in-one* guarda las trazas en memoria: se pierden al reiniciar el contenedor.
- Muestrear el 100 % de las trazas suma trabajo a cada pedido. Si las pruebas de carga muestran que pesa, se baja el muestreo.
- Los logs del api-gateway todavía no incluyen el `traceId`: para ir de un log del gateway a su traza se busca por `correlation.id` en Jaeger.
- En esta entrega todavía no hay métricas, tablero ni alertas: ver abajo.

**Queda para la presentación final**

- Validar en el grupo la herramienta de métricas y tablero (opción 1 o 2), implementarla y exponer las métricas de la sección 4 en todos los servicios.
- Armar el tablero y configurar al menos la alerta que se va a mostrar en la presentación.
- Agregar las métricas por instancia de forum-service (ADR-012), las de la caché (ADR-007) y las de las colas (ADR-005) a medida que esos componentes se implementen.
- Instrumentar el resto de los servicios con el mismo paquete de observabilidad, y sumar spans de las consultas a PostgreSQL y de la llamada a la IA en planner-service.
- Revisar el SLO y los umbrales de alerta con nuevas pruebas de carga (ADR-013), en especial si se suman instancias o se cambia el tamaño de la base.

## Actualización (2026-11-09)

Se implementaron las métricas, el tablero y las alertas con la **opción 1: Prometheus + Grafana**. Los logs y las trazas siguen como estaban.

### Cómo se exponen las métricas

- Cada servicio expone `GET /metrics` con `prometheus/client_golang`, en un **servidor aparte, en el puerto 9100** (`METRICS_ADDR`). Ese puerto no se publica en `docker compose` ni en la nube, y como no es el puerto de la API, `/metrics` **no se puede pedir a través del api-gateway** (`/api/forum/metrics` llega a la API del foro, que no tiene esa ruta) **ni de Caddy**.
- **Prometheus** (`prom/prometheus:v2.55.1`, http://localhost:9090) lee cada servicio cada 5 s. Las dos instancias de forum-service se leen **por separado**, con `instance` = `forum-service-1` y `forum-service-2` ([ADR-012](ADR-012-balanceo-de-carga.md)). Configuración en [`deploy/prometheus/prometheus.yml`](../../deploy/prometheus/prometheus.yml).
- **Grafana** (`grafana/grafana:11.3.0`, http://localhost:3000) arranca con el datasource y el tablero **provisionados desde archivos** de [`deploy/grafana`](../../deploy/grafana): no se configura nada a mano. El usuario y la contraseña salen de `GRAFANA_ADMIN_USER` y `GRAFANA_ADMIN_PASSWORD` del `.env`, y el tablero no se puede editar desde la interfaz: se cambia en el repositorio.

### Qué se mide

| Servicio | Métrica | Etiquetas | Para qué |
|---|---|---|---|
| Los cinco con API HTTP | `http_requests_total` y el histograma `http_request_duration_seconds` | `route` (el **patrón registrado**, por ejemplo `/summaries/{id}`, no la URL con ids), `method`, `status` | Tráfico, errores y latencia p95 del SLO. Usar el patrón evita una serie por cada id. `GET /health` no se cuenta: lo consultan los healthchecks cada pocos segundos. |
| api-gateway | `gateway_upstream_responses_total` | `upstream`, `upstream_instance` (el `X-Served-By`) | Reparto de los pedidos entre las instancias del foro |
| api-gateway | `gateway_upstream_instance_up` | `upstream`, `upstream_instance` | 1 si la instancia está en la rotación del balanceador, 0 si está fuera. El nombre sale del `X-Instance` de su `/health`. |
| forum-service | `forum_cache_requests_total` y `forum_cache_invalidations_total` (ya existían, [ADR-007](ADR-007-cache.md)) | `operation`, `result` / `write`, `result` | Porcentaje de aciertos de la caché |
| forum-service | `forum_search_index_lag_seconds` y `forum_search_indexer_paused` | — | Retraso del último evento indexado en Solr, desde `occurredAt` (el `lagMs` del log, RN-26), y 1 si el indexador dejó de consumir `forum.search-indexer` porque Solr no responde. Hasta el 2026-12-07 la segunda era `forum_search_index_last_sync_timestamp_seconds`, del indexador por *polling* ([ADR-006](ADR-006-busqueda.md#actualización-2026-12-07-la-indexación-vuelve-a-ser-por-eventos)). |
| forum-service | `forum_search_index_events_total` | `result`: `indexed`, `removed`, `retry`, `dlq` | Eventos de `forum.search-indexer` procesados, reintentos y DLQ |
| forum-service | `forum_outbox_pending_events` | — | Eventos que quedaron sin publicar en RabbitMQ en la última vuelta del relay (como máximo 100 por vuelta) |
| notification-service | `notification_messages_total` | `result`: `procesado`, `reintento`, `dlq`, `reencolado` | Mensajes procesados, reintentos y DLQ ([ADR-005](ADR-005-comunicacion.md)) |
| users-service | `users_messages_total` | `queue`: `benefits`, `external-authors`; `result`: `procesado`, `reintento`, `dlq` | Mensajes de `users.benefits` y `users.external-authors` procesados, reintentos y DLQ (desde el 2026-12-08, ver la actualización *DLQ de users-service*) |
| users-service | `users_club_requests_total` | `result`: `ok`, `indisponible`, `no_vinculada`, `rechazado`, `mal_configurado` | Llamadas al Club de Beneficios por resultado ([ADR-015](ADR-015-club-de-beneficios.md)) |
| users-service | `users_club_breaker_state` | — | Circuit breaker del Club: 0 cerrado, 1 semiabierto, 2 abierto |
| users-service | `users_club_pending_points` | — | Puntos guardados y todavía sin acreditar (RN-43), leídos de la base en cada lectura de Prometheus |
| planner-service | `planner_proposals_total` | `generated_by`: `ia`, `reglas` | Propuestas por origen: la degradación de la IA (RN-09) |
| planner-service | `planner_confirmations_total` | `result`: `confirmada`, `rechazada`, `error` | Confirmaciones de la acción principal |

En planner-service las métricas de negocio entran por el puerto `app.Metrics` y las implementa el adaptador `internal/adapters/metrics`, así el núcleo hexagonal no depende de Prometheus ([ADR-002](ADR-002-arquitectura-interna.md)). Los contadores con etiquetas fijas arrancan en 0 con todas sus etiquetas: si no, `increase()` no ve el primer evento de una serie nueva (por ejemplo, el primer mensaje que va a la DLQ).

Quedó afuera de la sección 4 original: la duración de las llamadas a la IA y a PostgreSQL como métricas propias (se ven en la latencia de cada ruta y en las trazas) y la cantidad de mensajes en cada cola (se cuentan los que pasan por la DLQ, no los que esperan; RabbitMQ los muestra en su panel).

### Tablero: "Estudiario: estado general"

Es la página de inicio de Grafana ([`estudiario.json`](../../deploy/grafana/dashboards/estudiario.json)) y se actualiza cada 5 s:

1. **Servicios:** tráfico, porcentaje de `5xx` y latencia p95 de cada servicio, con las líneas del SLO (5 % y 500 ms).
2. **Foro:** pedidos por instancia (apilados, así se ve el reparto y el total), estado de cada instancia en la rotación, instancias sanas, porcentaje de aciertos de la caché y lecturas de la caché por resultado, eventos pendientes en el outbox, retraso del índice e indexador en pausa (Solr caído).
3. **Mensajería y Club de Beneficios:** mensajes por resultado y DLQ de la última hora; llamadas al Club por resultado, estado del circuit breaker y puntos pendientes; mensajes de users-service por cola y resultado, y su DLQ de la última hora (desde el 2026-12-08).
4. **Plan de estudio y alertas:** propuestas por origen, confirmaciones por resultado y la tabla de alertas disparadas.

### SLO

Queda el de la sección 5, ahora medido: **99 % de los pedidos sin `5xx`** (con `http_requests_total`, por servicio) y **p95 de confirmar por debajo de 500 ms** (con el histograma de `/plans/{planId}/confirm`). El de la propuesta con IA (10 s) se ve en el tablero, pero no tiene alerta propia: la latencia de la ruta mezcla las propuestas de la IA y las de reglas.

### Alertas

Son reglas de Prometheus en [`deploy/prometheus/alerts.yml`](../../deploy/prometheus/alerts.yml), provisionadas desde el archivo. Se ven en Prometheus (*Alerts*), en Grafana (*Alerting > Alert rules*, como reglas del datasource) y en la tabla del tablero:

| Alerta | Condición | Se alinea con |
|---|---|---|
| `ErroresAltos` | `5xx` / total de un servicio > 5 % durante 5 min | SLO de disponibilidad (sección 6) |
| `InstanciaDelForoFueraDeRotacion` | `gateway_upstream_instance_up == 0` durante 1 min | Servicio no disponible (sección 6), [ADR-012](ADR-012-balanceo-de-carga.md) |
| `ServicioSinResponder` | `up == 0` durante 1 min | Servicio no disponible |
| `ConfirmarLento` | p95 de confirmar > 500 ms durante 10 min | SLO de latencia |
| `MensajesEnLaDLQ` | algún mensaje a `notifications.dlq` en 10 min | Mensajes no procesados ([ADR-005](ADR-005-comunicacion.md)) |
| `IndexadorEnLaDLQ` | algún evento a `forum.search-indexer.dlq` en 10 min | Cambios que llegan a la búsqueda recién con la reconciliación ([ADR-006](ADR-006-busqueda.md)) |
| `MensajesEnLaDLQDeUsers` | algún mensaje a `users.benefits.dlq` o `users.external-authors.dlq` en 10 min, durante 1 min | Puntos del Club que pueden faltar o autores de la agencia sin cuenta ([ADR-015](ADR-015-club-de-beneficios.md), [ADR-005](ADR-005-comunicacion.md)) |
| `ClubDeBeneficiosNoDisponible` | circuit breaker abierto durante 1 min | [ADR-015](ADR-015-club-de-beneficios.md) |

No se configuró un canal de aviso (Alertmanager, mail o chat): las alertas se ven en las tres pantallas. Sumar uno no cambia las reglas.

### Evidencia (2026-11-09, `docker compose` local)

Con tráfico constante contra el gateway (unos 30 pedidos/s, de los cuales unos 25 al foro), se apagó la segunda instancia del foro y se la volvió a levantar. Horas de Argentina (UTC−3):

| Hora | Qué pasó |
|---|---|
| Antes | Reparto parejo: 7,56 y 7,54 pedidos/s por instancia. Caché con 88,7 % de aciertos. |
| 20:22:20 | `docker compose stop forum-service-2` |
| 20:22:21 | El gateway la saca de la rotación al fallar un pedido real (chequeo pasivo) y reintenta la lectura en `forum-service-1`. El tablero la muestra *fuera de la rotación* y todo el tráfico en `forum-service-1`. |
| 20:22:24 | `InstanciaDelForoFueraDeRotacion` y `ServicioSinResponder` pasan a *pending* |
| 20:23:26 | Las dos alertas se **disparan** (1 minuto después) |
| 20:24:26 | `docker compose start forum-service-2` |
| 20:24:31 | El gateway la vuelve a poner en la rotación; el reparto vuelve a ser parejo |
| 20:24:36 | Las alertas se resuelven solas |

En los 15 minutos de la prueba, incluida la caída, el gateway atendió **8.984 pedidos del foro sin ningún `5xx`**: las lecturas que fallaron en la instancia caída se reintentaron en la otra, como define el ADR-012.

También se vio en las métricas el comportamiento esperado de otros ADR: al aprobar resúmenes, `notification_messages_total` muestra `reintento` además de `procesado`, porque **las dos instancias del relay publican el mismo evento** (entrega al menos una vez, ADR-012) y notification-service manda el mail una sola vez y descarta la copia (RN-32). Y como el `.env` local no tiene `CLUB_API_KEY`, las llamadas al Club salen como `mal_configurado` y los puntos quedan pendientes; el pequeño pico de `5xx` de users-service del tablero es ese pedido de vinculación (`503 CLUB_UNAVAILABLE`).

Capturas en [`docs/observabilidad/`](../observabilidad/):

- [Tablero con la caída y la recuperación](../observabilidad/01-tablero-caida-y-recuperacion.jpg) y [mensajería, Club y plan](../observabilidad/02-tablero-mensajeria-club-y-plan.jpg)
- [Tablero durante la caída](../observabilidad/03-tablero-durante-la-caida.jpg) y [alertas disparadas en el tablero](../observabilidad/04-tablero-alertas-disparadas.jpg)
- [La alerta disparada en Prometheus](../observabilidad/05-prometheus-alerta-disparada.jpg) y [las reglas en Grafana](../observabilidad/06-grafana-reglas-de-alerta.jpg)

### Consecuencias

- El estado del sistema se ve en un solo lugar, y la caída de una instancia se nota en segundos en el tablero y en un minuto como alerta, sin mirar los logs.
- Prometheus guarda 7 días de datos en un volumen de Docker. Para el volumen del sistema alcanza; no hay almacenamiento de largo plazo.
- `users_club_pending_points` hace una consulta a PostgreSQL en cada lectura de Prometheus (cada 5 s). Es una suma sobre un índice parcial y no pesa; si creciera, se calcula aparte.
- **En la nube:** Prometheus y Grafana publican los puertos 9090 y 3000 en el `docker-compose.yml`. Para que en la nube no queden expuestos hay que resetearlos en `deploy/azure/docker-compose.cloud.yml`, como el resto, y verlos por túnel SSH. Además, el `.env` de la nube necesita `GRAFANA_ADMIN_USER` y `GRAFANA_ADMIN_PASSWORD` (con valores propios): sin ellos `docker compose` no levanta. Se coordina con el despliegue.

## Actualización (2026-11-10): listado sin Solr

Se suma la métrica **`forum_search_list_fallback_total`** (forum-service): listados de aprobados sin texto que se leyeron de MongoDB porque Solr no respondía ([ADR-006](ADR-006-busqueda.md#actualización-2026-11-10-listado-sin-solr)). El tablero la muestra en *Listados sin Solr (última hora)*, al lado de la caché: si es mayor que 0, Solr estuvo caído, la búsqueda por texto respondió `503` y el listado siguió. No tiene alerta propia: la caída de Solr ya se ve en *Última sincronización con Solr* y en los `503` de la búsqueda.

## Actualización (2026-11-10): alertas del Club y de confirmar

La jornada de fallas ([`POSTMORTEM.md`](../POSTMORTEM.md), hallazgo 5) mostró dos alertas que no se comportaban como se esperaba. Se cambiaron sus condiciones en [`alerts.yml`](../../deploy/prometheus/alerts.yml):

| Alerta | Antes | Ahora | Por qué |
|---|---|---|---|
| `ClubDeBeneficiosNoDisponible` | `users_club_breaker_state == 2` durante 1 min | `max_over_time(users_club_breaker_state[1m]) == 2` durante 1 min | Cada 30 s el breaker pasa a semiabierto para probar el Club. Si Prometheus leía justo ese momento, la condición dejaba de cumplirse y el `for` volvía a empezar: tardó 3 min 45 s en dispararse. Con el máximo del último minuto, la prueba no la reinicia. |
| `ConfirmarLento` | p95 de confirmar > 500 ms durante 10 min | Lo mismo, **y** al menos 10 confirmaciones en los 10 min | Con muy pocas confirmaciones, una sola lenta (la que falló con la base caída) ya es el p95, y la alerta quedó en *pending* sin que el SLO estuviera en riesgo. |

**Validación.**

- **Club caído** (`CLUB_BASE_URL=http://club-caido.invalid`, entrando al perfil cada 8 s): el breaker se abrió a las 11:18:33, pasó por semiabierto a las 11:19:31 y la alerta se **disparó a las 11:19:39, 66 s después de abrirse**, sin reiniciarse. Al volver users-service a su configuración, se resolvió sola.
- **Tests de las reglas** con `promtool` ([`alerts_test.yml`](../../deploy/prometheus/alerts_test.yml)), con series simuladas: el breaker alternando entre abierto y semiabierto dispara la alerta a los 2 min 15 s; tres confirmaciones con una lenta no dejan `ConfirmarLento` ni en *pending*; veinte por cada 10 min, todas lentas, sí la disparan. Contra las reglas anteriores, los dos primeros casos fallan.

**Consecuencia.** Como mira el último minuto, la alerta del Club también tarda hasta 1 minuto más en resolverse después de que el breaker se cierra.

## Actualización (2026-12-08): estado del sistema en la app y Grafana publicado

En la presentación de la Entrega 2 el profesor marcó que el sistema mide mucho (métricas, alertas, trazas) pero que nadie lo ve: en local hay que abrir Grafana y Prometheus aparte, y en la nube sólo se llegaba por túnel SSH. Como las alertas no tienen canal de aviso (ver *Alertas*), una falla en la nube podía pasar sin que nadie se enterara. Se cambian dos cosas.

**1. Pantalla "Estado del sistema" para el admin** (`/admin/estado`, link en la barra lateral y en Ajustes). Consume `GET /api/admin/status` del api-gateway ([ADR-005](ADR-005-comunicacion.md), actualización del 2026-12-08), que consulta en paralelo el `/health` de cada servicio y de cada instancia del foro, con 2 s por chequeo. La pantalla muestra:

- un resumen ("Todo funciona" o "N servicios con problemas") y hace cuánto fue la última verificación;
- una tarjeta por servicio e instancia: *Funciona*, *Con problemas* o *Caído*, cuánto tardó en responder y, para forum-service, si el balanceador del gateway le manda pedidos (*En la rotación* / *Fuera de la rotación*);
- un botón **Abrir Grafana**, para ver lo histórico: tráfico, errores, caché, colas y alertas.

Se actualiza sola cada 15 s mientras la pestaña está visible (con la pestaña oculta no consulta). Un estudiante no ve el link y, si entra a la ruta, vuelve al inicio; el gateway igual responde `403 FORBIDDEN`.

La pantalla es el "está todo arriba ahora"; Grafana sigue siendo donde se ve la evolución y por qué. No reemplaza a las alertas: muestra lo mismo que `ServicioSinResponder` e `InstanciaDelForoFueraDeRotacion`, pero en el momento y en la app que el admin ya usa.

**2. Grafana publicado en la nube.** Caddy manda `https://<dominio>/grafana/` a Grafana ([`Caddyfile`](../../deploy/azure/Caddyfile)), que se sirve desde esa subruta (`GF_SERVER_ROOT_URL` y `GF_SERVER_SERVE_FROM_SUB_PATH` en [`docker-compose.cloud.yml`](../../deploy/azure/docker-compose.cloud.yml)). El api-gateway recibe esa URL en `GRAFANA_PUBLIC_URL`, y es el link del botón.

- Grafana sigue pidiendo login: el usuario y la contraseña de `GRAFANA_ADMIN_*`, que `setup.sh` genera al azar. El registro está cerrado (`GF_USERS_ALLOW_SIGN_UP=false`), la cookie de sesión sólo viaja por HTTPS (`GF_SECURITY_COOKIE_SECURE`) y Grafana bloquea un usuario después de varios intentos fallidos.
- El puerto 3000 sigue cerrado: se entra sólo por Caddy, con HTTPS.
- Prometheus, Jaeger, RabbitMQ y Mailpit siguen sin publicarse: Prometheus no tiene login, y los demás muestran datos de los usuarios (mails, eventos). Se ven por túnel SSH, como antes.

**Resuelto.** La consecuencia de la actualización del 2026-11-09 sobre los puertos 9090 y 3000 ya estaba resuelta: [`docker-compose.cloud.yml`](../../deploy/azure/docker-compose.cloud.yml) los resetea y el `.env` de la nube trae `GRAFANA_ADMIN_USER` y `GRAFANA_ADMIN_PASSWORD` propios.

**Validación** (local, con el endpoint del gateway):

- Con todo levantado, la pantalla muestra los seis servicios e instancias en *Funciona* y el resumen "Todo funciona".
- `docker compose stop forum-service-2`: en la siguiente actualización (15 s como mucho) aparece "1 servicio con problemas", y forum-service-2 sale *Caído*, *Fuera de la rotación* y "No se pudo conectar". Con `docker compose start forum-service-2` vuelve a *Funciona* y *En la rotación*.
- Como estudiante no aparece el link, `/admin/estado` redirige al inicio y el endpoint responde `403`.
- Se ve bien en el celular y en tema oscuro.

Capturas: [todo funciona](../observabilidad/13-estado-del-sistema-todo-funciona.jpg), [forum-service-2 caído](../observabilidad/14-estado-del-sistema-instancia-caida.jpg) y [en el celular, tema oscuro](../observabilidad/15-estado-del-sistema-celular-oscuro.jpg).

**Consecuencias.**

- Grafana queda expuesto a internet, aunque con login. Si no se quiere, alcanza con sacar el bloque `/grafana/` del `Caddyfile`: la pantalla sigue andando y el link sólo funciona por túnel.
- Las alertas siguen sin canal de aviso. La pantalla y Grafana publicado hacen que sea fácil mirarlas, pero alguien tiene que mirar.

## Actualización (2026-12-08): span de la llamada a la IA

La propuesta de plan es el pedido más lento del sistema y casi todo su tiempo es la llamada al proveedor de IA (hasta 8 s, ADR-005), pero en Jaeger esa llamada no aparecía: la traza de `POST /api/planner/plans/propose` mostraba un único span largo, sin decir si el tiempo se iba en la IA, en el reintento o en el motor de reglas.

**Qué cambia.** El cliente de la IA (`services/planner-service/internal/adapters/ai`) usa `otelhttp.NewTransport(http.DefaultTransport)` como transporte, igual que las otras llamadas salientes (sección 3):

- cada llamada al proveedor es un span hijo del pedido de propuesta, de tipo *client*, llamado `ia POST <host>` (en local y en la nube, `ia POST api.groq.com`), con su duración, el código de respuesta y el atributo `ia.model`. Si hay reintento, se ven dos spans;
- el pedido saliente lleva `traceparent` con la traza del pedido;
- si la llamada falla (sin conexión, timeout o respuesta 5xx), el span queda con error;
- el span del pedido de propuesta lleva `plan.generado_por` (`ia` o `reglas`) y, cuando el plan salió por reglas, `ia.motivo_falla` (`timeout`, `http_status`, `invalid_response`, `circuit_open` o `unavailable`, los mismos valores que el log).

Nunca se registran la API key ni el prompt: `otelhttp` no guarda encabezados ni cuerpos, y los atributos son sólo los de arriba. No cambian los timeouts, el reintento ni el circuit breaker. `otelhttp` queda en el adaptador: `app` y `domain` siguen sin depender de OpenTelemetry.

**Validación.**

- Tests del adaptador (`trace_test.go`): con un span activo, el pedido a la IA lleva `traceparent` con la misma traza, su span es hijo del pedido, tiene `ia.model` y no contiene la API key; sin span activo el pedido sale igual; con la IA respondiendo 503 su span queda con error y el del pedido dice `plan.generado_por=reglas` e `ia.motivo_falla=http_status`.
- Con el sistema levantado (`docker compose up --build`) y una `AI_API_KEY` de Groq, se pidió una propuesta. En Jaeger (http://localhost:16686, servicio `planner-service`) la traza queda así:

  | Servicio | Span | Duración |
  |---|---|---|
  | api-gateway | `POST /api/planner/exams/{id}/proposals` | 4648 ms |
  | api-gateway | `HTTP POST` (llamada a planner-service) | 4646 ms |
  | planner-service | `POST /exams/{id}/proposals`, `plan.generado_por=ia` | 4644 ms |
  | planner-service | `ia POST api.groq.com`, `ia.model=openai/gpt-oss-120b`, 200 | 4582 ms |

  El 98 % del pedido es la IA.
- Con `AI_BASE_URL=http://10.255.255.1/v1` (una dirección que no responde), el span `ia POST 10.255.255.1` dura 6001 ms (el intento de 3/4 del presupuesto) y queda con error; el pedido responde `201` en 6,0 s con el plan por reglas (`plan.generado_por=reglas`, `ia.motivo_falla=timeout`, aviso `AI_FALLBACK`).

**Qué sigue sin traza** (ver ARCHITECTURE, sección 7): notification-service y el paso por RabbitMQ, y las consultas a la base salvo la confirmación del plan.

## Actualización (2026-12-08): DLQ de users-service

users-service consume dos colas, cada una con su DLQ ([ADR-005](ADR-005-comunicacion.md)): `users.benefits` (un resumen aprobado suma puntos en el Club de Beneficios, [ADR-015](ADR-015-club-de-beneficios.md)) y `users.external-authors` (el autor de una guía que registró la agencia recibe su cuenta). A diferencia de notification-service, no contaba lo que mandaba a la DLQ: un mensaje podía quedar ahí sin que ninguna alerta ni el tablero lo mostraran, y la única forma de enterarse era mirar el panel de RabbitMQ.

**Métrica.** `users_messages_total{queue, result}` en el `/metrics` del puerto 9100, con `queue` = `benefits` o `external-authors` y `result` = `procesado`, `reintento` o `dlq`. Se cuenta en el paquete `broker`, donde se aplica la decisión del consumidor: después de confirmar el mensaje, de dejar la copia en `.retry` o de dejarla en `.dlq`. Si no se pudo dejar la copia, el original vuelve a la cola y no se cuenta: se cuenta cuando se procese de nuevo. Las seis combinaciones arrancan en 0, así `increase()` ve el primer mensaje que va a la DLQ (ver *Qué se mide*).

**Alerta `MensajesEnLaDLQDeUsers`.** `increase(users_messages_total{result="dlq"}[10m]) > 0` durante 1 minuto, `severity: warning`, una por cola. El resumen dice en qué DLQ está el mensaje, y la descripción, qué se pierde: en `users.benefits.dlq`, puntos del Club que pueden faltar (si el Club no respondía, los puntos ya quedaron guardados como pendientes y el barrido los acredita; si el mensaje era inválido, no); en `users.external-authors.dlq`, un autor de la agencia que puede haberse quedado sin cuenta. A diferencia de `MensajesEnLaDLQ` e `IndexadorEnLaDLQ`, tiene un `for` de 1 minuto: el mensaje sigue contando en la ventana de 10 minutos, así que la alerta igual se dispara, y antes pasa por *pending*.

**Tablero.** En la fila *Mensajería y Club de Beneficios*: mensajes de users-service por minuto, por cola y resultado, y la DLQ de la última hora por cola (rojo desde 1).

**Validación.**

- Tests del broker (`services/users-service/internal/broker/metrics_test.go`): las seis series arrancan en 0; cada decisión (confirmar, reintentar o DLQ, en cada cola) suma 1 en su serie y en ninguna otra; si no se pudo dejar la copia, no se cuenta nada.
- `promtool test rules alerts_test.yml`: con un mensaje en `users.benefits.dlq` la alerta está en *pending* a los 1 min 15 s y dispara a los 2 min, con la cola y lo que se pierde; lo mismo para `users.external-authors`; sin mensajes en la DLQ (aunque haya procesados y reintentos), no se dispara.
- Con el sistema levantado (`docker compose up`), se publicó desde el panel de RabbitMQ (*Exchanges → forum.events → Publish message*, routing key `summary.approved`) un cuerpo que no es JSON. users-service lo mandó directo a `users.benefits.dlq` (error permanente: un mensaje mal formado no se arregla reintentando). `users_messages_total{queue="benefits",result="dlq"}` pasó de 0 a 1; la alerta entró en *pending* a los pocos segundos (22:53:59 UTC) y pasó a *firing* un minuto después (22:55:00), con el texto "Hay mensajes de users-service en users.benefits.dlq". El panel nuevo de Grafana mostró el mensaje en `benefits · dlq` y la DLQ de `benefits` en 1, en rojo. Después se borró de la DLQ sólo ese mensaje.
- El mismo evento también llega a `notifications.summary-moderation` y a `forum.search-indexer`, porque las dos colas escuchan `summary.approved`: terminó también en `notifications.dlq` (y saltó `MensajesEnLaDLQ`) y en `forum.search-indexer.dlq`. Se borró de las tres.

Capturas: [mensaje publicado](../observabilidad/16-dlq-users-mensaje-publicado.jpg), [alerta disparada en Prometheus](../observabilidad/17-dlq-users-alerta-firing.jpg) y [paneles en Grafana](../observabilidad/18-dlq-users-grafana.jpg).

**Corregido en el mismo día.** En la misma prueba, `IndexadorEnLaDLQ` no se disparó aunque el evento llegó a `forum.search-indexer.dlq`: `forum_search_index_events_total` no arrancaba en 0, y su serie `dlq` apareció directamente en 1, que `increase()` no cuenta como aumento. Desde [#83](https://github.com/MichiSil/ProyectoEstudiario/pull/83) sus cuatro resultados arrancan en 0, con test y casos de promtool para la alerta.

## Actualización (2026-12-09): alertas activas en la pantalla "Estado del sistema"

La actualización del 2026-12-08 dejó una consecuencia abierta: *"las alertas siguen sin canal de aviso; alguien tiene que mirar"*, y en la pantalla del admin sólo estaba el estado de los servicios, no las alertas. Se evaluaron tres opciones:

1. **Mostrar las alertas activas en la pantalla "Estado del sistema" (elegida).** No suma componentes ni depende de un servidor de mail real, y las pone en la app que el administrador ya usa.
2. **Que Grafana mande mails.** Es configuración, pero en la nube los mails van a Mailpit y no salen a internet ([ARCHITECTURE](../ARCHITECTURE.md)): sin un proveedor SMTP real nadie los recibiría.
3. **Alertmanager.** Es el componente estándar para avisar por mail o chat, pero suma un contenedor a una VM de 4 GB y tiene el mismo problema del mail.

**Cómo queda.**

- El api-gateway lee las alertas de `GET /api/v1/alerts` de Prometheus (`PROMETHEUS_URL`, `http://prometheus:9090` dentro de Docker, también en la nube) y las suma a la respuesta de `GET /api/admin/status`. Se consulta **en paralelo** con los `/health`, con el mismo timeout de 2 s y sin reintentos.
- Sólo van las activas: `firing` (disparada) y `pending` (la condición se cumple pero todavía no pasó su `for`). De cada una: nombre, severidad, estado, desde cuándo y el `summary` y la `description` de [`alerts.yml`](../../deploy/prometheus/alerts.yml). Vienen ordenadas: primero las disparadas, después las críticas, después las más viejas.
- Si Prometheus no responde, `alerts` llega vacía y `alertsError` dice por qué. El estado de los servicios no cambia: que Prometheus esté caído no es una falla de los servicios.
- La pantalla suma una tarjeta **Alertas**, debajo del resumen: *Disparada* o *Por dispararse*, *Crítica* si corresponde, el texto de la alerta y hace cuánto empezó. Sin alertas dice "No hay alertas activas"; si no se pudieron leer, lo avisa sin ocultar los servicios. Grafana sigue siendo el lugar del historial.

**Consecuencias.**

- El administrador ve en la app lo mismo que Prometheus está alertando, al minuto y sin entrar a Grafana. Sigue sin haber un **aviso activo**: si nadie abre la pantalla, nadie se entera. Para eso hace falta un proveedor de mail real y, con él, la opción 2.
- Prometheus no tiene login y no se publica: lo lee sólo el gateway, por la red interna de Docker, y sólo para el rol `admin`.

**Validación** (sistema levantado con `docker compose up --build`):

| Prueba | Resultado |
|---|---|
| Todo arriba | `alerts: []`; la pantalla dice "No hay alertas activas" |
| `docker compose stop forum-service-2`, a los 25 s | `ServicioSinResponder` e `InstanciaDelForoFueraDeRotacion` en `pending` (*Por dispararse*) |
| A los 85 s | Las dos en `firing` (*Disparada*, *Crítica*), con su texto y "empezó hace 1 minuto" |
| `docker compose stop prometheus` | `200` en 82 ms, `alerts: []`, `alertsError: "no se pudo conectar con Prometheus"`, los seis servicios en `ok` |

Los tests del gateway (`internal/status/alerts_test.go`) cubren la lectura y el orden, que las inactivas no vayan, la lista vacía, y Prometheus sin configurar, caído, colgado, con error y con un cuerpo que no se entiende.

## Actualización (2026-12-09): la traza sigue por RabbitMQ y llega a notification-service

**Problema.** La traza terminaba en forum-service. Lo que pasa después de moderar (el mail, los puntos del Club, el índice) no se veía en Jaeger: los eventos no llevaban `traceparent` y notification-service no tenía OpenTelemetry. Había que seguirlo por el `correlationId` de los logs, servicio por servicio.

**Por qué no alcanza con mandar el `traceparent` al publicar.** El evento no se publica en el pedido que modera: lo publica el relay del *outbox* después, a veces desde la otra instancia ([ADR-005](ADR-005-comunicacion.md), 3.3), cuando esa traza ya terminó. Por eso la traza se guarda con el evento.

**Cómo queda.**

| Paso | Qué hace |
|---|---|
| Al moderar o calificar | forum-service guarda en el evento del *outbox* el `traceparent` del pedido (campo `traceparent`, junto al `correlationId`). |
| Al publicar | El relay continúa esa traza con un span `rabbitmq.publish <tipo de evento>` (*producer*) y manda su `traceparent` en los **encabezados** del mensaje. El cuerpo del evento no cambia. |
| Al consumir | notification-service, users-service y el indexador del foro leen el encabezado y abren `rabbitmq.consume <cola>` (*consumer*) como hijo, con el `eventId`, el tipo y el resultado (`ack`, `reintento` o `dlq`; con error si va a la DLQ). Lo que hace el consumidor (por ejemplo, la llamada al Club) queda adentro. Un reintento conserva el encabezado. |
| El mail | notification-service ahora tiene OpenTelemetry (`OTEL_EXPORTER_OTLP_ENDPOINT`), un span `smtp.send` por envío y el `traceId` en los logs de cada mensaje. El span no lleva la dirección del destinatario: es un dato personal. |

**Validación** (sistema levantado con `docker compose up --build`): un estudiante sube un resumen y el admin lo aprueba. En Jaeger, una sola traza:

| Tiempo | Servicio | Span |
|---|---|---|
| 0 ms | api-gateway | `POST /api/forum/admin/summaries/{id}/approve` |
| 1 ms | forum-service | el pedido de aprobar |
| 148 ms | forum-service | `rabbitmq.publish summary.approved` (dos: lo publican las dos instancias) |
| 182 ms | users-service | `rabbitmq.consume users.benefits` |
| 182 ms | forum-service | `rabbitmq.consume forum.search-indexer` |
| 184 ms | notification-service | `rabbitmq.consume notifications.summary-moderation` |
| 212 ms | notification-service | `smtp.send` |

El segundo evento publicado se ve también: en notification-service termina en un reintento (el primero todavía estaba mandando el mail), como define el [ADR-005](ADR-005-comunicacion.md). Tests: el `traceparent` va y vuelve entre el *outbox*, los encabezados y el consumidor (`internal/tracing` del foro), y cada consumidor sigue la traza del mensaje (`internal/broker`, en los tres servicios).

**Lo que sigue sin span propio:** las consultas a MongoDB, Solr, Memcached y MinIO, y a PostgreSQL salvo la confirmación del plan. Su tiempo queda dentro del span del pedido o del mensaje.
