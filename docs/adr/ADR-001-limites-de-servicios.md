# ADR-001: Límites de los servicios

- **Estado:** Aceptada (validada con el sistema completo el 2026-11-10; ver *Validación final*)
- **Fecha:** 2026-10-07
- **Decisión del enunciado:** D1
- **Reemplaza a:** —

## Contexto

Estudiario combina dos partes con necesidades muy distintas:

- **Organización personal del estudio:** materias, calendario, disponibilidad y un plan de estudio que arma un agente de IA. Los datos son privados de cada estudiante y la operación crítica (confirmar el plan) exige consistencia fuerte: no puede haber sesiones superpuestas, días sobrecargados ni confirmaciones duplicadas.
- **Foro de resúmenes:** contenido compartido entre todos los estudiantes, moderado por un administrador y calificado por los usuarios. Es mayoritariamente de lectura, necesita búsqueda por texto y cada decisión de moderación tiene que notificarse por mail al autor.

El enunciado exige al menos tres microservicios y un API gateway, y que cada servicio sea dueño de sus datos. Además, el sistema depende de dos proveedores externos que pueden fallar o responder lento: el proveedor de IA y el servidor de mail.

## Criterios utilizados para separar responsabilidades

1. **Capacidad de negocio:** cada servicio responde a una pregunta del dominio ("¿quién es el usuario?", "¿cuándo estudio?", "¿qué resúmenes hay?", "¿a quién aviso?").
2. **Propiedad de los datos:** cada entidad tiene un único servicio dueño, que es el único que la escribe. Ningún servicio accede a la base de otro.
3. **Patrones de acceso y consistencia distintos:** lo que necesita transacciones y restricciones fuertes queda separado de lo que es de lectura masiva y búsqueda.
4. **Aislamiento de fallas:** una dependencia externa caída (IA o mail) no debe impedir usar el resto del sistema.
5. **Tamaño manejable para el equipo:** cuatro integrantes. Se evita partir en servicios tan chicos que el costo de coordinarlos supere el beneficio.

## Opciones consideradas

1. **Monolito modular.** Un único despliegue con módulos internos. Es simple de construir y de operar, pero no cumple el requisito de microservicios y una falla del mail o de la IA afectaría a todo el proceso.
2. **Servicios muy granulares** (materias, calendario, disponibilidad, sesiones, publicaciones, calificaciones, búsqueda y moderación por separado). Los límites quedarían muy finos, pero la confirmación del plan necesitaría coordinar datos de varios servicios (transacciones distribuidas o sagas) justo en la operación que exige consistencia fuerte. Además, es demasiado para el tamaño del equipo.
3. **Un servicio por parte del dominio, más identidad y notificaciones (elegida).** Cinco componentes: el gateway y cuatro servicios.

## Decisión

El backend se divide en un **API gateway** y **cuatro microservicios**:

| Componente | Responsabilidad | Datos de los que es dueño |
|---|---|---|
| **api-gateway** | Punto de entrada único del frontend: valida el JWT, enruta a cada servicio, aplica límites de tráfico y propaga el identificador de correlación. No tiene lógica de negocio. | — |
| **users-service** | Registro, inicio de sesión, emisión de JWT y roles (`estudiante` / `admin`). | Usuarios, credenciales (hash), roles |
| **planner-service** | Materias propias con su dificultad, calendario de exámenes y entregas, disponibilidad horaria, plan de estudio armado por el agente de IA, confirmación del plan (acción principal) y seguimiento de sesiones. Expone la **capacidad publicada para otros grupos: generar un plan de estudio**. | Materias, exámenes/eventos, disponibilidad, planes, sesiones de estudio, claves de idempotencia de confirmaciones |
| **forum-service** | Publicación de resúmenes, moderación (aprobar, rechazar, eliminar), calificaciones, búsqueda indexada de resúmenes aprobados y caché del listado. Publica los eventos de moderación. | Resúmenes y su estado, calificaciones, índice de búsqueda |
| **notification-service** | Consume los eventos de moderación y envía el mail al autor exactamente una vez. Trata los mensajes que no se pueden procesar. | Registro de notificaciones enviadas (para idempotencia) |

### Relaciones entre servicios

```mermaid
flowchart LR
    FE[Frontend web] --> GW[api-gateway]
    GW --> US[users-service]
    GW --> PS[planner-service]
    GW --> FS[forum-service]
    PS -->|HTTP| IA[(Proveedor de IA)]
    PS -->|HTTP| EXT[(Capacidad de otro grupo)]
    FS -->|evento de moderación| MQ{{RabbitMQ}}
    MQ --> NS[notification-service]
    NS -->|SMTP| MAIL[(Servidor de mail)]
    G2[Sistema de otro grupo] -->|HTTP| PS
```

- El frontend sólo habla con el **api-gateway**.
- Los servicios **no comparten base de datos**. Cuando un servicio necesita referirse a una entidad de otro, guarda sólo su identificador (por ejemplo, `authorId` en un resumen) y los datos mínimos que necesita en ese momento (por ejemplo, el nombre y el mail del autor al publicar), sin consultarlo en cada operación.
- La **identidad viaja en el JWT**: el gateway lo valida y los servicios leen el `userId` y el rol de los claims. Por eso planner-service y forum-service no llaman a users-service en cada request.
- **forum-service y notification-service se comunican de forma asíncrona.** La moderación termina aunque el servidor de mail esté caído, y el mail se envía cuando se recupere.
- **planner-service es el único que habla con el proveedor de IA.** Si la IA falla, el plan se arma con el motor de reglas (degradación controlada), y el foro no se entera.
- La **capacidad de otro grupo** se consume desde el servicio responsable de la funcionalidad que la usa, nunca desde el frontend ni a través del gateway propio. Va a quedar definida en el ADR-009 cuando la cátedra asigne el proveedor.

### Decisiones de límite que vale la pena explicitar

- **La búsqueda queda dentro de forum-service** y no en un servicio aparte. El índice (Apache Solr) es infraestructura del servicio dueño de los resúmenes. Separarla no aportaría aislamiento real (busca sobre los mismos datos) y sumaría un servicio más para construir y operar. Si más adelante la carga de búsqueda lo justifica, se extrae y se registra en un ADR que reemplace a este.
- **El agente de IA no es un servicio propio.** Es un componente de planner-service, detrás de una interfaz, porque generar el plan necesita los datos que planner-service ya tiene (materias, exámenes, disponibilidad) y su resultado se valida con las mismas reglas que la confirmación.
- **Las materias del foro no son las materias del estudiante.** En planner-service cada estudiante tiene *sus* materias. En el foro, el resumen guarda el nombre de la materia como etiqueta propia. Así se evita que forum-service dependa de planner-service para mostrar o buscar resúmenes.
- **La moderación queda en forum-service**, junto con los resúmenes, porque es una transición del estado de la publicación y tiene que ser atómica con él.

## Consecuencias

**Positivas**

- La confirmación del plan es una operación **local** de planner-service: todas sus validaciones se resuelven en una única transacción, sin coordinación distribuida.
- Las fallas de proveedores externos quedan contenidas: si cae el mail, sólo se demora la notificación; si cae la IA, sólo se degrada la generación del plan.
- Cada servicio puede elegir el almacenamiento que mejor se adapta a sus datos (ver [ADR-003](ADR-003-persistencia.md)).
- Los límites coinciden con la forma de repartir el trabajo entre los integrantes.

**Negativas / limitaciones aceptadas**

- Los datos copiados (nombre y mail del autor en el resumen, nombre de la materia) pueden quedar desactualizados si el usuario los cambia. Se acepta porque no afectan reglas de negocio.
- Hay más piezas para levantar y observar que en un monolito: requiere `docker compose`, logs correlacionados y trazas desde el inicio.
- planner-service concentra bastante lógica (materias, calendario, disponibilidad, plan). Si crece demasiado, se puede revisar la separación de materias y calendario.

**A validar en la Entrega 2**

- Que ninguna operación del flujo principal necesite llamadas síncronas en cadena entre servicios propios.
- Qué capacidad externa se consume y desde qué servicio (ADR-009).

## Validación (Entrega 2, 2026-10-19)

**Resultado: la decisión se mantiene.** Se validó con el primer servicio operativo, planner-service, que resuelve la acción principal.

| Lo que decía este ADR | Evidencia |
|---|---|
| La confirmación del plan es una operación **local** de planner-service, en una única transacción y sin coordinación distribuida. | Implementada en `services/planner-service/internal/adapters/postgres` (`Confirm`). Los tests de integración contra PostgreSQL real y la prueba de carga ([ADR-013](ADR-013-capacidad-y-costos.md): 46.387 confirmaciones) no muestran duplicados ni planes inconsistentes. |
| Ningún servicio accede a la base de otro. | planner-service es el único que usa la base `planner`, con su propio usuario (`PLANNER_DB_USER` en `docker-compose.yml`). |
| El agente de IA es un **componente** de planner-service, no un servicio. | El adaptador de Groq (`internal/adapters/ai`) implementa el mismo puerto `PlanGenerator` que el motor de reglas (`internal/adapters/rules`). Cambiar de proveedor o caer al motor de reglas no afecta al resto del sistema. |
| No hay llamadas síncronas en cadena entre servicios propios. | En el flujo principal, planner-service sólo habla con PostgreSQL y con el proveedor de IA. |

**Desvíos temporales aceptados**

- **Identidad.** El api-gateway ya valida el JWT (HS256, emisor `users-service`), descarta el `X-User-Id` que mande el cliente y lo completa desde el token. Como el puerto de planner-service queda publicado para otros grupos, planner-service sólo acepta `X-User-Id` si el pedido trae el secreto interno que le manda el gateway (`X-Internal-Token`). Lo que sigue pendiente es que users-service emita los tokens: mientras tanto, para probar en local se generan con `go run ./cmd/devtoken` en `services/api-gateway`.
- **Capacidad para otro grupo.** Por indicación de la cátedra, su implementación se pospone. En esta entrega están el contrato y el mock ([ADR-008](ADR-008-contrato-propio.md)).

**Queda por validar** con users-service, forum-service y notification-service operativos: la comunicación por eventos entre el foro y las notificaciones, y el consumo de la capacidad de otro grupo (ADR-009).

## Validación final (2026-11-10)

**Resultado: la decisión se mantiene con los cinco componentes operativos.** Lo que había quedado por validar en la Entrega 2 se comprobó así:

| Lo que decía este ADR | Evidencia |
|---|---|
| Cada servicio es dueño de sus datos y ninguno accede a la base de otro. | Cada servicio entra con su propio usuario a cada almacenamiento: `PLANNER_DB_*` y `USERS_DB_*` en PostgreSQL, `FORUM_DB_*` y `NOTIFICATION_DB_*` en MongoDB, usuario propio de forum-service en MinIO, y `FORUM_RABBITMQ_*`, `NOTIFICATION_RABBITMQ_*` y `USERS_RABBITMQ_*` en RabbitMQ, cada uno con permiso sólo sobre lo suyo ([ADR-003](ADR-003-persistencia.md)). |
| No hay llamadas síncronas entre servicios propios. | Las únicas llamadas HTTP salientes del código son a Solr (forum-service), al proveedor de IA (planner-service) y al Club de Beneficios (users-service). Entre servicios propios, sólo eventos por RabbitMQ. |
| El foro y las notificaciones se comunican por eventos. | `summary.approved` y `summary.rejected` con *outbox*, consumidos por notification-service (mail) y users-service (puntos), con consumidores idempotentes y DLQ ([ADR-005](ADR-005-comunicacion.md)). |
| La identidad viaja en el JWT y los servicios no consultan a users-service en cada pedido. | El api-gateway completa `X-User-Id`, rol, nombre y mail desde el token; forum-service copia el autor al publicar. |
| La capacidad publicada y la consumida viven en el servicio dueño de cada una. | Publicada: registro y consulta de documentos en forum-service ([ADR-014](ADR-014-contrato-documentos.md)). Consumida: el Club de Beneficios en users-service, dueño de la cuenta del usuario ([ADR-015](ADR-015-club-de-beneficios.md)). |

Los "desvíos temporales" de la Entrega 2 se resolvieron: users-service emite el JWT y la capacidad para el Grupo 4 está implementada y desplegada en la nube.

## Actualización (2026-12-08): planner-service ya no expone una capacidad

La tabla de servicios dice que planner-service *"Expone la capacidad publicada para otros grupos: generar un plan de estudio"*, y el diagrama muestra a un *Sistema de otro grupo* llamando a planner-service y a planner-service llamando a una *Capacidad de otro grupo*. Eso ya no es así; se deja como historia de la decisión.

- **La capacidad publicada** (RF-13) **se retiró el 2026-10-29**: la cátedra asignó el registro y la consulta de documentos, que viven en **forum-service**, el dueño de los documentos ([ADR-014](ADR-014-contrato-documentos.md)). El contrato de planner-service quedó en [`docs/contracts/retirados/`](../contracts/retirados/) y nunca se publicó.
- **La capacidad consumida** es el Club de Beneficios del Grupo 1, y la usa **users-service**, dueño de la cuenta del usuario ([ADR-015](ADR-015-club-de-beneficios.md)), no planner-service.
- planner-service queda con: materias, material, calendario, disponibilidad, plan con IA, confirmación y sesiones, más el servidor MCP para el agente (SPEC 10.1). Sólo recibe pedidos a través del api-gateway.

El criterio de este ADR no cambia, y se cumple: cada capacidad vive en el servicio dueño de la funcionalidad (ver *Validación final*). Los límites vigentes están en [ARCHITECTURE, sección 2](../ARCHITECTURE.md#2-servicios-y-responsabilidades).
