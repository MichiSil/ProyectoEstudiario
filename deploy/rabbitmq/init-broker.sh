#!/bin/sh
# Crea en RabbitMQ los usuarios de forum-service, notification-service y
# users-service y la topología de eventos del ADR-005 (3.1), para que ningún servicio use el
# administrador del contenedor (ADR-001). Mismo criterio que
# deploy/postgres/init-databases.sh y deploy/minio/init-storage.sh.
#
#   forum.events (topic) ──summary.approved / summary.rejected──▶ notifications.summary-moderation
#   notifications.retry   cola de espera: cada mensaje vence según su backoff y
#                         vuelve a notifications.summary-moderation
#   notifications.dlq     mensajes con error permanente o reintentos agotados
#
#   forum.events ──summary.approved──────────────▶ users.benefits          (puntos del Club, RF-28)
#   forum.events ──document.external-registered──▶ users.external-authors  (cuenta del autor externo, ADR-014)
#   forum.events ──summary.approved / summary.deleted / summary.rated──▶ forum.search-indexer
#                (el indexador de Solr de forum-service, ADR-006; reintentos de 1, 2, 4, 8 y 16 s)
#   cada una con su cola .retry y su .dlq, igual que las de notificaciones
#
# Permisos:
#   - forum-service publica en forum.events, lee sólo forum.search-indexer y
#     publica en su .retry y su .dlq (por el exchange por defecto).
#   - notification-service y users-service sólo pueden leer sus colas y
#     publicar en las de reintentos y la DLQ (por el exchange por defecto).
#   Ninguno puede declarar ni borrar colas o exchanges: la topología es ésta.
#
# Es idempotente: lo corre el contenedor rabbitmq-init en cada
# `docker compose up`, contra la API HTTP de administración.
set -eu

: "${RABBITMQ_ADMIN_USER:?falta RABBITMQ_ADMIN_USER}"
: "${RABBITMQ_ADMIN_PASSWORD:?falta RABBITMQ_ADMIN_PASSWORD}"
: "${FORUM_RABBITMQ_USER:?falta FORUM_RABBITMQ_USER}"
: "${FORUM_RABBITMQ_PASSWORD:?falta FORUM_RABBITMQ_PASSWORD}"
: "${NOTIFICATION_RABBITMQ_USER:?falta NOTIFICATION_RABBITMQ_USER}"
: "${NOTIFICATION_RABBITMQ_PASSWORD:?falta NOTIFICATION_RABBITMQ_PASSWORD}"
: "${USERS_RABBITMQ_USER:?falta USERS_RABBITMQ_USER}"
: "${USERS_RABBITMQ_PASSWORD:?falta USERS_RABBITMQ_PASSWORD}"

for u in "$FORUM_RABBITMQ_USER" "$NOTIFICATION_RABBITMQ_USER" "$USERS_RABBITMQ_USER"; do
	if [ "$u" = "$RABBITMQ_ADMIN_USER" ]; then
		echo "Los usuarios de los servicios no pueden ser el administrador del contenedor." >&2
		exit 1
	fi
done

API=http://rabbitmq:15672/api
VHOST=%2F # el vhost por defecto, "/"

# api METHOD RUTA [JSON]: llama a la API de administración y corta si falla.
api() {
	if [ $# -eq 3 ]; then
		curl -fsS -u "$RABBITMQ_ADMIN_USER:$RABBITMQ_ADMIN_PASSWORD" -X "$1" \
			-H 'content-type: application/json' -d "$3" "$API$2" >/dev/null
	else
		curl -fsS -u "$RABBITMQ_ADMIN_USER:$RABBITMQ_ADMIN_PASSWORD" -X "$1" "$API$2" >/dev/null
	fi
}

for intento in $(seq 1 30); do
	if api GET /overview 2>/dev/null; then
		break
	fi
	if [ "$intento" = 30 ]; then
		echo "RabbitMQ no respondió después de 30 intentos" >&2
		exit 1
	fi
	sleep 1
done

# --- Usuarios propios (sin tags: no entran a la interfaz web) ---
api PUT "/users/$FORUM_RABBITMQ_USER" "{\"password\":\"$FORUM_RABBITMQ_PASSWORD\",\"tags\":\"\"}"
api PUT "/permissions/$VHOST/$FORUM_RABBITMQ_USER" \
	'{"configure":"^$","write":"^(forum\\.events|amq\\.default)$","read":"^forum\\.search-indexer$"}'

api PUT "/users/$NOTIFICATION_RABBITMQ_USER" "{\"password\":\"$NOTIFICATION_RABBITMQ_PASSWORD\",\"tags\":\"\"}"
api PUT "/permissions/$VHOST/$NOTIFICATION_RABBITMQ_USER" \
	'{"configure":"^$","write":"^amq\\.default$","read":"^notifications\\..*"}'

api PUT "/users/$USERS_RABBITMQ_USER" "{\"password\":\"$USERS_RABBITMQ_PASSWORD\",\"tags\":\"\"}"
api PUT "/permissions/$VHOST/$USERS_RABBITMQ_USER" \
	'{"configure":"^$","write":"^amq\\.default$","read":"^users\\..*"}'

# --- Topología (ADR-005, 3.1) ---
api PUT "/exchanges/$VHOST/forum.events" '{"type":"topic","durable":true}'

api PUT "/queues/$VHOST/notifications.summary-moderation" '{"durable":true}'
api POST "/bindings/$VHOST/e/forum.events/q/notifications.summary-moderation" '{"routing_key":"summary.approved"}'
api POST "/bindings/$VHOST/e/forum.events/q/notifications.summary-moderation" '{"routing_key":"summary.rejected"}'

# Sin consumidores: cada mensaje lleva su TTL (expiration) y, al vencer, vuelve
# a la cola principal por el exchange por defecto.
api PUT "/queues/$VHOST/notifications.retry" \
	'{"durable":true,"arguments":{"x-dead-letter-exchange":"","x-dead-letter-routing-key":"notifications.summary-moderation"}}'

api PUT "/queues/$VHOST/notifications.dlq" '{"durable":true}'

# Colas con el mismo esquema de cola principal, reintentos y DLQ que las de
# notificaciones: las de users-service y la del indexador de forum-service.
# cola_con_reintentos COLA ROUTING_KEY
cola_con_reintentos() {
	api PUT "/queues/$VHOST/$1" '{"durable":true}'
	api POST "/bindings/$VHOST/e/forum.events/q/$1" "{\"routing_key\":\"$2\"}"
	api PUT "/queues/$VHOST/$1.retry" \
		"{\"durable\":true,\"arguments\":{\"x-dead-letter-exchange\":\"\",\"x-dead-letter-routing-key\":\"$1\"}}"
	api PUT "/queues/$VHOST/$1.dlq" '{"durable":true}'
}
cola_con_reintentos users.benefits summary.approved
cola_con_reintentos users.external-authors document.external-registered

# Cola del indexador de búsqueda de forum-service (ADR-005, 3.1; ADR-006,
# actualización del 2026-12-07): el mismo esquema, con tres routing keys.
cola_con_reintentos forum.search-indexer summary.approved
api POST "/bindings/$VHOST/e/forum.events/q/forum.search-indexer" '{"routing_key":"summary.deleted"}'
api POST "/bindings/$VHOST/e/forum.events/q/forum.search-indexer" '{"routing_key":"summary.rated"}'

echo "RabbitMQ listo (exchange forum.events, colas notifications.*, users.* y forum.search-indexer, usuarios $FORUM_RABBITMQ_USER, $NOTIFICATION_RABBITMQ_USER y $USERS_RABBITMQ_USER)"
