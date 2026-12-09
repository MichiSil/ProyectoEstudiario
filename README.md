# Estudiario

Plataforma de estudio para estudiantes universitarios, construida como un sistema basado en microservicios para el Práctico Integrador de **Arquitectura de Software 2026** (Facultad de Ingeniería – UCC).

Combina dos partes:

- **Organización personal del estudio.** Cada estudiante carga sus materias, fechas de examen y horas disponibles, y un **agente de IA** le arma el plan de estudio.
- **Foro de resúmenes.** Los estudiantes comparten resúmenes, un administrador los modera antes de publicarlos y el resto de los usuarios los califica.

## Integrantes

| Legajo | Integrante |
|---|---|
| 2405404 | Acuña, Isabela |
| 2417714 | Ainete, Tobías |
| 2418092 | Chamaza, Florencia |
| 2411741 | Silvestrini, Mia |

## Dominio

### Roles

| Rol | Qué puede hacer |
|---|---|
| **Estudiante** | Gestionar sus materias, calendario, disponibilidad y plan de estudio; subir resúmenes al foro; calificar resúmenes publicados |
| **Administrador** | Moderar el foro: aprobar, rechazar o eliminar publicaciones. Ver el estado de los servicios (pantalla *Estado del sistema*) |

### Organización del estudio

Cada estudiante tiene **sus propias materias**, a las que les asigna una **dificultad** (fácil, media, difícil o muy difícil). En su **calendario** carga las fechas importantes de cada materia: parciales, finales, recuperatorios y entregas, con los temas que entran. También declara sus **horas de estudio disponibles**: en qué franjas de la semana puede estudiar y cuántos minutos por día como máximo.

A partir de todo eso, un **agente de IA arma el plan de estudio**. Propone sesiones con fecha, horario, duración, tema y objetivo, y el estudiante las confirma para que queden reservadas en su calendario.

### Foro de resúmenes

Los estudiantes suben **resúmenes** de una materia al foro. Antes de hacerse visible, cada publicación pasa por la **moderación del administrador**:

```mermaid
stateDiagram-v2
    [*] --> Pendiente: el estudiante sube el resumen
    Pendiente --> Aprobada: el admin la aprueba
    Pendiente --> Rechazada: el admin la rechaza
    Aprobada --> Eliminada: el admin la elimina
    Rechazada --> Eliminada: el admin la elimina
    Pendiente --> Eliminada: el admin la elimina
```

- Cuando el administrador **aprueba o rechaza** una publicación, el sistema le **envía un mail al autor** avisándole el resultado (y el motivo, si fue rechazada).
- Sólo las publicaciones **aprobadas** son visibles en el foro.
- Los demás estudiantes pueden **calificar** cada resumen publicado. La calificación promedio ayuda a encontrar los mejores resúmenes.

### Acciones principales

| Dominio | Entidad principal | Acción principal | Característica relevante |
|---|---|---|---|
| Planificación de estudio | Examen / sesión de estudio | Confirmar el plan de estudio que arma el agente de IA (reservar sus sesiones) | Las sesiones no pueden superponerse ni superar las horas disponibles del estudiante; una misma confirmación no puede duplicarse; si el examen cambia de fecha, el plan queda desactualizado y hay que replanificarlo |
| Foro de resúmenes | Publicación (resumen) | Moderar una publicación (aprobar / rechazar / eliminar) | La publicación tiene estados con transiciones válidas; cada decisión debe notificarse por mail al autor exactamente una vez; un estudiante califica cada resumen una sola vez |

Ninguna de las dos es una simple alta de registros. La confirmación del plan tiene que validar varias restricciones a la vez, y puede llegar en paralelo desde dos dispositivos o repetirse por un reintento de red. La moderación cambia el estado de la publicación y dispara una notificación por mail que no se puede perder ni duplicar.

## Objetivo

- Que el estudiante no tenga que decidir a mano cuándo estudiar cada materia. El agente de IA propone un plan a partir de las fechas de examen, la dificultad de cada materia, los temas que entran y las horas disponibles. Al confirmarlo, el sistema garantiza que la agenda quede consistente.
- Que los estudiantes puedan compartir y encontrar resúmenes de calidad, con una moderación que evite publicaciones inadecuadas y calificaciones que destaquen los mejores.

## Funcionalidades

- Registro e inicio de sesión, con rol de estudiante o administrador.
- Materias propias de cada estudiante, con su dificultad.
- Calendario con las fechas de exámenes y entregas.
- Disponibilidad: franjas horarias semanales y máximo de minutos de estudio por día.
- Plan de estudio armado por un agente de IA, con confirmación y seguimiento de sesiones.
- Foro de resúmenes: publicación, moderación, búsqueda y calificación.
- Notificación por mail al autor cuando su resumen es aprobado o rechazado.

## Flujo principal

### 1. Plan de estudio

1. **Ingreso.** El estudiante se registra o inicia sesión.
2. **Materias.** Da de alta sus materias con su dificultad.
3. **Calendario.** Carga las fechas de examen de cada materia: tipo, fecha y temas.
4. **Disponibilidad.** Indica sus horas de estudio disponibles: franjas semanales y máximo de minutos por día.
5. **Propuesta del agente de IA.** Pide un plan para un examen y el agente propone sesiones con fecha, horario, duración, tema y objetivo. Por ejemplo: "Leer teoría de Integrales", "Resolver ejercicios", "Simulacro de parcial".
6. **Confirmación.** El estudiante confirma el plan. Las sesiones quedan reservadas en su calendario sólo si:
   - todas caen dentro de sus horas disponibles y antes del examen;
   - ninguna se superpone con otra sesión ya reservada;
   - ningún día supera el máximo de minutos declarado;
   - la confirmación no fue procesada antes (si se repite, se devuelve el mismo resultado en lugar de duplicar sesiones).
7. **Cambios.** Si el examen cambia de fecha o se cancela, el plan pasa a *desactualizado* y las sesiones pendientes se replanifican o se liberan.
8. **Seguimiento.** A medida que estudia, marca cada sesión como completada o pospuesta.

### 2. Foro de resúmenes

1. **Publicación.** El estudiante sube un resumen de una materia y queda *pendiente* de moderación.
2. **Moderación.** El administrador revisa las publicaciones pendientes y aprueba o rechaza cada una. También puede eliminar cualquier publicación.
3. **Notificación.** Al aprobarse o rechazarse, el sistema le envía un mail al autor con el resultado.
4. **Consulta.** Los estudiantes buscan resúmenes aprobados por materia o por texto.
5. **Calificación.** Cada estudiante puede calificar un resumen publicado una sola vez.

## Desafíos adicionales

Además de lo obligatorio, el grupo encara dos desafíos adicionales. El alcance y los criterios de aceptación están en la sección 10 del [`SPEC.md`](SPEC.md#10-desafíos-adicionales).

| Desafío | Qué agrega |
|---|---|
| **Agente que opera el sistema mediante MCP** | El agente de IA consulta las materias y los exámenes del estudiante y propone planes de estudio a través de herramientas expuestas con el *Model Context Protocol* (MCP), un protocolo estándar para que un agente ejecute operaciones de un sistema. El agente propone, pero nunca confirma: la confirmación sigue siendo del estudiante. |
| **Tests end-to-end del flujo principal** | Pruebas automáticas que recorren el flujo del plan de estudio de punta a punta contra el sistema levantado con `docker compose`: desde el registro hasta la confirmación del plan y su reintento. |

## Cómo levantar el sistema

Todo el sistema se levanta con **un único comando** usando Docker, sin configuraciones manuales.

Levanta los cinco componentes con todas sus dependencias: **api-gateway**; **users-service** (cuentas, JWT y Club de Beneficios) y **planner-service** (plan de estudio), cada uno con su base en PostgreSQL; **forum-service** en dos instancias (foro y capacidad para el Grupo 4) con MongoDB, MinIO, Solr y Memcached; **notification-service** (mails de moderación) con MongoDB; RabbitMQ; Prometheus, Grafana y Jaeger; y el **frontend web**.

### Requisitos

- [Docker Desktop](https://www.docker.com/products/docker-desktop/) (incluye Docker Compose v2).
- Git.

### Pasos

```bash
git clone https://github.com/MichiSil/ProyectoEstudiario.git
cd ProyectoEstudiario
cp .env.example .env        # variables locales; los secretos reales nunca se suben al repo
docker compose up --build
```

La primera vez tarda unos minutos porque descarga las imágenes y compila los servicios. Las bases `planner` y `users` se crean solas, cada una con su usuario y su contraseña del `.env`.

Para detenerlo:

```bash
docker compose down         # agregar -v para borrar también los datos locales
```

**Operar y probar la API.** La [guía de operación](docs/OPERACION.md) explica dónde mirar logs, trazas, colas y métricas, cómo seguir un pedido de punta a punta y cómo darle una clave a un consumidor nuevo. La colección de Postman, con un entorno para local y otro para la nube, está en [`docs/postman/`](docs/postman/).

### Puertos y URLs

| Componente | URL local | Para qué |
|---|---|---|
| **frontend** | http://localhost:5173 | Interfaz web de Estudiario. Reenvía `/api` al api-gateway |
| **api-gateway** | http://localhost:8080 | Punto de entrada único del frontend |
| planner-service | http://localhost:8082 | Plan de estudio |
| users-service | http://localhost:8081 | Registro, inicio de sesión, emisión del JWT, Club de Beneficios del Grupo 1 y cuentas de los autores de la agencia (se usa a través del gateway, en `/api/users`) |
| forum-service (dos instancias) | http://localhost:8083 (`forum-service-1`) | Foro de resúmenes (a través del gateway, en `/api/forum`, repartido entre las dos instancias) y capacidad de documentos para el Grupo 4 (directo, en `/v1`). `forum-service-2` no publica puerto |
| notification-service | http://localhost:8084 | Mail al autor cuando se aprueba o rechaza su resumen. No tiene API: consume los eventos de RabbitMQ (sólo expone `GET /health`) |
| **RabbitMQ** | Interfaz de administración en http://localhost:15672 | Eventos del foro (exchange `forum.events`) y colas de notification-service. La interfaz se abre con `RABBITMQ_ADMIN_*`; cada servicio entra con su propio usuario (`FORUM_RABBITMQ_*`, `NOTIFICATION_RABBITMQ_*`). El puerto AMQP (5672) no se publica |
| **Mailpit** | http://localhost:8025 | Servidor SMTP de prueba: guarda los mails que manda notification-service en lugar de enviarlos y los muestra en esta página |
| **Jaeger** | http://localhost:16686 | Interfaz web para ver las trazas. Recibe trazas OTLP en los puertos 4317 (gRPC) y 4318 (HTTP) |
| **Grafana** | http://localhost:3000 | Tablero *Estudiario: estado general* y alertas. Usuario y contraseña: `GRAFANA_ADMIN_USER` y `GRAFANA_ADMIN_PASSWORD` del `.env` |
| **Prometheus** | http://localhost:9090 | Métricas de los cinco servicios y estado de las alertas (*Alerts*) |
| **Mock del Club de Beneficios (Prism)** | http://localhost:4011 | Club de Beneficios del Grupo 1 sobre la copia de su contrato ([`docs/contracts/consumidos/`](docs/contracts/consumidos/)), para probar sin internet y para la jornada de fallas |
| **Mock de la capacidad (Prism)** | http://localhost:4010 | Registro y consulta de documentos: contrato de [`docs/contracts/`](docs/contracts/) con respuestas de ejemplo |
| MongoDB (bases `forum` y `notifications`) | Sin puerto publicado | Sólo lo usan forum-service, notification-service y `mongo-init`, por la red interna de Docker. Cada servicio entra con su usuario (`FORUM_DB_*`, `NOTIFICATION_DB_*`), que sólo lee y escribe su base; el administrador (`MONGO_ROOT_*`) sólo lo usa `mongo-init` |
| Solr (core `summaries`) | http://localhost:8983/solr | Índice de búsqueda de los resúmenes aprobados. El panel de administración sirve para ver el esquema y probar consultas |
| MinIO (buckets `summaries`, `public-documents` y `materials`) | Consola web en http://localhost:9001 | PDF de los resúmenes (`summaries`, privados) y de los documentos registrados por otros sistemas (`public-documents`, que forum-service entrega sin autenticación, [ADR-014](docs/adr/ADR-014-contrato-documentos.md)). La API S3 no se publica: forum-service la usa por la red interna de Docker con su propio usuario (`FORUM_MINIO_*`), que sólo puede usar esos dos buckets. El bucket `materials` guarda los PDF del material de las materias, con un usuario propio de planner-service (`PLANNER_MINIO_*`) que sólo puede usar ese bucket. La consola se abre con `MINIO_ROOT_*` |
| PostgreSQL (bases `planner` y `users`) | `localhost:5432` | Usuario y contraseña de cada base: variables `PLANNER_DB_*` y `USERS_DB_*` del `.env`. Cada usuario entra sólo a su base; el administrador (`POSTGRES_ADMIN_*`) sólo lo usa el contenedor `db-init` |

Cada servicio responde `GET /health`. Por ejemplo:

```bash
curl http://localhost:8080/health
```

El puerto de PostgreSQL se expone sólo para inspeccionar la base durante el desarrollo: los servicios se conectan entre sí por la red interna de Docker. Si algún puerto ya está ocupado en tu máquina, cambiá el número de la izquierda en el `docker-compose.yml` (por ejemplo, `"5433:5432"`).

Para levantar sólo el mock de la capacidad publicada:

```bash
docker compose up contract-mock
```

> Las credenciales del proveedor de IA se configuran sólo en el `.env` local y nunca se suben al repositorio. Sin credenciales de IA, el plan se arma con el motor de reglas (RN-09).

### Cuentas e identidad

Todo pedido a `/api/planner/*` pasa por el api-gateway y necesita un **JWT** en `Authorization: Bearer <token>`. El token lo emite **users-service** al iniciar sesión. El gateway lo valida, borra cualquier `X-User-Id` que mande el cliente y completa la identidad a partir del token ([ADR-001](docs/adr/ADR-001-limites-de-servicios.md)). planner-service y users-service sólo aceptan `X-User-Id` si el pedido trae además el secreto interno que les manda el gateway, así que llamarlos directo a su puerto con el id de otro usuario devuelve `401`.

**1. Registrarse** (público, no necesita token):

```bash
curl -X POST http://localhost:8080/api/users/register \
  -H "Content-Type: application/json" \
  -d '{"name":"Ana Pérez","email":"ana@mail.com","password":"secreta123"}'
```

Devuelve `201` con el usuario. La contraseña tiene como mínimo 8 caracteres y se guarda sólo como hash bcrypt (RN-02). Un mail ya registrado devuelve `409 EMAIL_IN_USE` (RN-01), y datos inválidos, `422 VALIDATION_ERROR`. El rol es `estudiante`; el rol `admin` no se elige (RF-03): lo tienen los mails de la variable `ADMIN_EMAILS` del `.env`. El rol se recalcula en cada inicio de sesión, así que agregar o sacar un mail de esa lista vale desde el próximo login, sin tocar la base (después de cambiar el `.env`, recreá el servicio con `docker compose up -d users-service`).

**2. Iniciar sesión** y guardar el token (vale 8 horas):

```bash
export TOKEN=$(curl -s -X POST http://localhost:8080/api/users/login \
  -H "Content-Type: application/json" \
  -d '{"email":"ana@mail.com","password":"secreta123"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
```

El login devuelve `{"token": ..., "expiresAt": ..., "user": {...}}`. Si el mail no existe o la contraseña está mal, responde `401 INVALID_CREDENTIALS` con el mismo mensaje en los dos casos.

**3. Usar el token:**

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/users/me
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/planner/sessions
```

**Tokens de prueba.** Para tests o scripts que no quieren pasar por el registro, el comando `devtoken` firma un token con el mismo formato y el `JWT_SECRET` del `.env`:

```bash
cd services/api-gateway
export TOKEN=$(JWT_SECRET=$(grep ^JWT_SECRET= ../../.env | cut -d= -f2 | tr -d '\r') go run ./cmd/devtoken -sub estudiante-1)
cd ../..
```

> Si ya tenías un `.env` de antes, volvé a copiar `.env.example` a `.env` (y, si tenías una `AI_API_KEY`, volvé a ponerla). Cambiaron las variables de PostgreSQL (`POSTGRES_ADMIN_*` y `PLANNER_DB_*`) y se sumaron `JWT_SECRET`, `INTERNAL_TOKEN`, `USERS_DB_*` y `ADMIN_EMAILS`: sin ellas, `docker compose` no levanta. No hace falta borrar la base: `db-init` adapta la que ya tenías.

**Control de tráfico.** El api-gateway limita los pedidos a **120 por minuto por usuario** en las rutas con token y a **20 por minuto por IP** al registrarse e iniciar sesión. Al superarlos responde `429 RATE_LIMITED` con `Retry-After` ([ADR-005](docs/adr/ADR-005-comunicacion.md#actualización-2026-11-09-control-de-tráfico-en-el-api-gateway)). Para una prueba de carga, subí `RATE_LIMIT_USER_PER_MIN` y `RATE_LIMIT_PUBLIC_PER_MIN` en el `.env`.

### Editar materias y marcar sesiones

Una materia se edita con `PATCH` (RF-04); sólo cambian los campos que vienen. Editarla no toca los planes ya confirmados (RN-50):

```bash
G=http://localhost:8080/api/planner
curl -H "Authorization: Bearer $TOKEN" -X PATCH $G/subjects/<id de la materia> \
  -H "Content-Type: application/json" -d '{"name":"Análisis Matemático II","professors":["Dra. Pérez"],"difficulty":3}'
```

Una sesión reservada se marca como completada o pospuesta, o se vuelve a pendiente si se marcó por error (RF-11):

```bash
curl -H "Authorization: Bearer $TOKEN" -X PATCH $G/sessions/<id de la sesión> \
  -H "Content-Type: application/json" -d '{"status":"completada"}'   # o "pospuesta", o "pendiente" para deshacer
```

- Una sesión pendiente se puede completar aunque todavía no haya empezado, para registrar que el estudio se adelantó (RN-48).
- Posponer libera el horario y deja el plan del examen *desactualizado*, para rehacerlo con ese tema (RN-49). Una pospuesta no vuelve a pendiente.
- Al pedir la propuesta nueva, lo pospuesto va primero y lo ya completado no se vuelve a planificar (sólo entra en el repaso final). Lo hacen igual el motor de reglas y la IA, que recibe las dos listas en el pedido (SPEC 6.3).

### Editar y cancelar exámenes

El estudiante puede listar sus exámenes, editarlos y cancelarlos (RF-06), con el JWT de la sección anterior:

```bash
G=http://localhost:8080/api/planner
curl -H "Authorization: Bearer $TOKEN" $G/exams
curl -H "Authorization: Bearer $TOKEN" -X PATCH $G/exams/<id del examen> \
  -H "Content-Type: application/json" -d '{"startsAt":"2026-11-27T09:00:00-03:00"}'
curl -H "Authorization: Bearer $TOKEN" -X POST $G/exams/<id del examen>/cancel
```

- `GET /exams` devuelve cada examen con `planStatus`: `confirmado`, `desactualizado` o ausente si todavía no tiene plan.
- `PATCH /exams/{id}` cambia sólo los campos que se mandan (`type`, `startsAt`, `topics`, `modality`, `materialIds`); la materia no se cambia. La fecha nueva tampoco puede estar en el pasado (RN-04). Si cambia la fecha, los temas, la modalidad o el material de un examen con plan confirmado, el plan pasa a **desactualizado** (cambiar sólo el tipo no lo afecta) y sus sesiones pendientes siguen en `GET /sessions` con `"outdated": true` hasta que el estudiante replanifique (RN-16). Al confirmar el plan nuevo, esas sesiones se reemplazan.
- `POST /exams/{id}/replan` rehace el plan a pedido, aunque el examen no haya cambiado (por ejemplo, después de cambiar la disponibilidad): el plan confirmado pasa a **desactualizado** y sigue el mismo camino. Sus sesiones siguen en el calendario hasta confirmar uno nuevo. Responde `409 NO_CONFIRMED_PLAN` si el examen no tiene plan confirmado.
- `POST /exams/{id}/cancel` cancela el examen y sus planes, libera las sesiones pendientes y conserva las completadas como historial (RN-17). Cancelar dos veces no falla. Un examen cancelado no se puede editar ni planificar: responde `409 EXAM_CANCELLED`.

**Borrar una materia:** `DELETE /subjects/{id}` responde `204` (o `404` si no existe o ya estaba borrada). Cancela sus exámenes y planes y libera las sesiones pendientes, igual que cancelar cada examen. La materia deja de verse junto con sus exámenes y sesiones; las sesiones completadas se conservan en la base.

Editar, cancelar, borrar una materia y confirmar un plan bloquean la fila del estudiante en la misma transacción, así que no se pisan entre sí ([ADR-004](docs/adr/ADR-004-concurrencia.md)).

### Material de cada materia

Cada materia tiene su **material**: los teóricos (apuntes, unidades, capítulos) y los prácticos (trabajos prácticos, guías, parciales viejos) que el estudiante tiene para estudiar. **Sólo el título es obligatorio** (sin tipo, es un teórico); opcionalmente, lo que tiene adentro y **un PDF de hasta 10 MB**, que se guarda en MinIO, en el bucket `materials` ([ADR-003](docs/adr/ADR-003-persistencia.md#actualización-2026-11-10-pdf-del-material)). Cada examen indica su **modalidad** (teórico, práctico o mixto) y qué material entra.

```bash
G=http://localhost:8080/api/planner
curl -H "Authorization: Bearer $TOKEN" -X POST $G/subjects/<id de la materia>/materials \
  -H "Content-Type: application/json" -d '{"kind":"practico","title":"TP 5 — Ondas estacionarias","content":"Ejercicios 1 a 10"}'
curl -H "Authorization: Bearer $TOKEN" -X POST $G/subjects/<id de la materia>/materials \
  -F "title=TP 4" -F "kind=practico" -F "file=@tp4.pdf;type=application/pdf"          # con PDF: multipart
curl -H "Authorization: Bearer $TOKEN" $G/subjects/<id de la materia>/materials       # cada uno con su file (o null)
curl -H "Authorization: Bearer $TOKEN" -o tp4.pdf $G/materials/<id del material>/file # sólo el dueño (RN-03)
curl -H "Authorization: Bearer $TOKEN" -X PATCH $G/exams/<id del examen> \
  -H "Content-Type: application/json" -d '{"modality":"practico","materialIds":["<id del material>"]}'
```

**El plan se arma con ese material real.** El agente de IA recibe la lista con el contenido de cada material y la instrucción de no mencionar nada que no esté cargado; el motor de reglas arma las sesiones con los títulos ("Estudiar Unidad 4", "Resolver TP 5") según la modalidad. Si no hay material, se usan los temas del examen y, si tampoco se sabe la modalidad, el plan no supone si hay que leer teoría o hacer ejercicios. Sin material elegido en el examen, entra todo el de la materia. **El agente no lee el PDF:** le llegan el título y el texto de *¿Qué tiene?*, así que conviene escribir ahí los temas. Borrar un material borra su PDF.

En el frontend, el PDF se adjunta y se descarga desde la pestaña *Material* de la materia, y el formulario del examen tiene **Subir material**, que lo crea en la materia (con o sin PDF) y lo deja elegido.

### Agente por MCP

planner-service expone un servidor **MCP** (*Model Context Protocol*) en `/api/planner/mcp`, detrás del api-gateway y con el mismo JWT, para que un agente de IA opere Estudiario en nombre del estudiante (SPEC 10.1). Las herramientas usan los mismos casos de uso que la API, con las mismas reglas:

| Herramienta | Qué hace |
|---|---|
| `listar_materias` | Las materias del estudiante, con su dificultad |
| `listar_examenes` | Los próximos exámenes programados, con fecha, temas, modalidad y estado del plan |
| `proponer_plan` | Pide una propuesta para un examen. No reserva nada |

No hay herramienta para confirmar: el agente propone y el estudiante confirma desde la app (RN-37). Cada pedido arma su servidor con la identidad que validó el gateway, así que el agente nunca ve datos de otro estudiante (RN-36). Para probarlo con el inspector oficial:

```bash
npx @modelcontextprotocol/inspector
# Transporte: Streamable HTTP · URL: http://localhost:8080/api/planner/mcp
# Encabezado: Authorization: Bearer $TOKEN
```

**El agente.** [`services/planner-service/cmd/agente`](services/planner-service/cmd/agente/main.go) es un agente de IA que usa ese servidor: inicia sesión como el estudiante, se conecta por MCP a través del gateway, le pasa las herramientas al mismo modelo de IA del planificador (Groq, con `AI_API_KEY`) y ejecuta las que el modelo elige. Muestra cada llamada, para ver qué hizo:

```bash
cd services/planner-service
export AI_API_KEY=$(grep ^AI_API_KEY= ../../.env | cut -d= -f2 | tr -d '\r')
ESTUDIARIO_EMAIL=ana@example.com ESTUDIARIO_PASSWORD='...' \
  go run ./cmd/agente "¿Qué exámenes tengo? Proponeme un plan para el más cercano."
# conectado por MCP a http://localhost:8080/api/planner/mcp · herramientas: listar_materias, listar_examenes, proponer_plan
# → listar_examenes {}
# → proponer_plan {"examenId":"..."}
# (la respuesta del agente, que termina recordando que el plan se confirma desde la app)
```

El plan queda **propuesto**: aparece en la pantalla Plan de la app y el estudiante lo confirma ahí. Los tests end-to-end del agente (`TestAgenteMCP_*`) hacen lo mismo con un cliente MCP sin modelo de IA, para que el resultado no dependa de lo que elija el modelo ([tests/e2e/README.md](tests/e2e/README.md)).

### Tests end-to-end

Recorren el flujo principal completo contra el sistema levantado, a través del gateway (SPEC 10.2): registro, materia, examen, disponibilidad, propuesta, confirmación, reintento idempotente y propuesta con la IA caída (`AI_FALLBACK`). Cómo correrlos: [tests/e2e/README.md](tests/e2e/README.md).

### Foro de resúmenes

**Dos instancias con balanceo** ([ADR-012](docs/adr/ADR-012-balanceo-de-carga.md)). forum-service corre como `forum-service-1` y `forum-service-2`, y el api-gateway reparte los pedidos de `/api/forum` en *round robin* entre las que estén sanas:

- **Chequeo de salud:** consulta `GET /health` de cada instancia cada 5 s. Dos fallas seguidas la sacan de la rotación, y una respuesta correcta la vuelve a poner.
- **Si un pedido no puede conectarse,** la instancia sale de la rotación en ese momento. Si era una lectura, se reintenta en la otra; si era una escritura, responde `503` (no se sabe si se aplicó).
- **Qué instancia atendió:** cada respuesta lo dice en `X-Served-By`, y los logs del foro lo dicen en `instance`. El gateway deja en su log cuándo una instancia sale o vuelve a la rotación.

```bash
# con un token de estudiante en $TOKEN: 10 pedidos, mitad en cada instancia
for i in $(seq 10); do curl -s -o /dev/null -w '%{http_code} %header{x-served-by}\n' -H "Authorization: Bearer $TOKEN" localhost:8080/api/forum/summaries; done | sort | uniq -c
docker compose stop forum-service      # se cae forum-service-1: todo pasa a forum-service-2, sin errores en las lecturas
docker compose start forum-service     # en unos segundos vuelve a la rotación
docker compose logs api-gateway | grep rotación
```

forum-service está organizado por capas (controller → service → repository, [ADR-002](docs/adr/ADR-002-arquitectura-interna.md)). Los resúmenes se guardan en MongoDB y los PDF en MinIO ([ADR-003](docs/adr/ADR-003-persistencia.md)). Desde el frontend se usa a través del api-gateway en `/api/forum/*`, con el JWT de la sección anterior.

Para probarlo hace falta un estudiante y un administrador. El mail `admin@estudiario.local` está en `ADMIN_EMAILS` del `.env.example`, así que al registrarse recibe el rol `admin`:

```bash
G=http://localhost:8080
login() { curl -s -X POST $G/api/users/register -H "Content-Type: application/json" -d "{\"name\":\"$1\",\"email\":\"$2\",\"password\":\"secreta123\"}" >/dev/null
          curl -s -X POST $G/api/users/login -H "Content-Type: application/json" -d "{\"email\":\"$2\",\"password\":\"secreta123\"}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])'; }
EST=$(login "Ana Pérez" ana@mail.com)
ADMIN=$(login "Admin" admin@estudiario.local)
```

**Subir un resumen** (multipart: `title`, `category` con la materia, `description`, `tags` separadas por comas y el PDF en `file`). El **autor sale del usuario logueado**: el nombre y el mail del token se copian en el resumen, y la respuesta muestra el nombre pero nunca el mail. Si el token no trae el nombre (por ejemplo, uno de `devtoken`), se usa el campo opcional `authorName` y, si tampoco viene, "Estudiante de Estudiario". Queda **pendiente** (RN-19). Si el archivo no es PDF responde `415`, y si pesa más de 10 MB, `413` (RN-20):

```bash
curl -s -H "Authorization: Bearer $EST" $G/api/forum/summaries \
  -F "title=Resumen de integrales dobles" -F "category=Análisis Matemático II" \
  -F "tags=parcial,integrales" \
  -F "file=@docs/contracts/examples/guia-ejemplo.pdf;type=application/pdf"
# guardá el "id" de la respuesta:
ID=<id del resumen>
```

**Moderar** (sólo administradores; un estudiante recibe `403`):

```bash
curl -s -H "Authorization: Bearer $ADMIN" $G/api/forum/admin/summaries/pending                 # de la más vieja a la más nueva
curl -s -X POST -H "Authorization: Bearer $ADMIN" $G/api/forum/admin/summaries/$ID/approve
curl -s -X POST -H "Authorization: Bearer $ADMIN" -H "Content-Type: application/json" \
  -d '{"reason":"El PDF está incompleto"}' $G/api/forum/admin/summaries/$ID/reject           # el motivo es obligatorio
curl -s -X DELETE -H "Authorization: Bearer $ADMIN" $G/api/forum/admin/summaries/$ID
```

**Eliminar un resumen propio** (RF-31). El autor puede eliminar los suyos, en cualquier estado (por ejemplo, si se equivocó de archivo). Es la misma eliminación que la del administrador: deja de verse enseguida, sale de la búsqueda en menos de 10 s, no manda mail (RN-35) y no descuenta los puntos del Club (RN-44). Si el resumen es de otro estudiante responde `403 FORBIDDEN`, y si no existe o ya se eliminó, `404`:

```bash
curl -s -o /dev/null -w '%{http_code}\n' -X DELETE -H "Authorization: Bearer $EST" $G/api/forum/summaries/$ID   # 204
```

Aprobar o rechazar algo que ya no está pendiente responde `409 ALREADY_MODERATED` (RN-23). Cada moderación guarda su evento (`summary.approved`, `summary.rejected` o `summary.deleted`, con el formato del [ADR-005](docs/adr/ADR-005-comunicacion.md)) en el arreglo `outbox` del mismo documento, en la misma actualización, y un *relay* lo publica en RabbitMQ (ver [Notificaciones por mail](#notificaciones-por-mail)).

**Leer y calificar:**

```bash
curl -s -H "Authorization: Bearer $EST" $G/api/forum/summaries/mine                            # mis publicaciones con su estado
curl -s -H "Authorization: Bearer $EST" "$G/api/forum/summaries?q=integrales&category=analisis%20matematico%20ii&sort=rating&page=1&size=20"
curl -s -H "Authorization: Bearer $EST" $G/api/forum/summaries/$ID                              # detalle
curl -s -o resumen.pdf -H "Authorization: Bearer $EST" $G/api/forum/summaries/$ID/file         # descarga
curl -s -X PUT -H "Authorization: Bearer $EST" -H "Content-Type: application/json" \
  -d '{"score":4}' $G/api/forum/summaries/$ID/rating                                            # de 1 a 5
```

Sólo se califican resúmenes aprobados (RN-28), nunca el propio (RN-29), y calificar de nuevo reemplaza el puntaje anterior (RN-30). La búsqueda (la del foro y la de `/v1`) usa **Solr** ([ADR-006](docs/adr/ADR-006-busqueda.md)):

- **Qué busca:** texto en título, materia y descripción, sin importar tildes ni plurales ("analisis integral" encuentra "Análisis… Integrales"). Filtra por materia, etiquetas y calificación mínima, y ordena por relevancia, calificación o fecha.
- **Cómo se mantiene al día:** por eventos. Aprobar, eliminar y calificar guardan su evento en el *outbox* (`summary.approved`, `summary.deleted`, `summary.rated`), el *relay* lo publica en RabbitMQ y el indexador de forum-service lo consume de la cola `forum.search-indexer`: relee el resumen en MongoDB y lo agrega o lo saca de Solr. Un aprobado aparece, un eliminado desaparece y una calificación llega al filtro y al orden en menos de 10 s (el SPEC pide 1 minuto). Si falla, el evento se reintenta a los 1, 2, 4, 8 y 16 s y después va a `forum.search-indexer.dlq`. Al arrancar y cada 15 minutos, además, compara todo MongoDB con el índice y corrige diferencias ([ADR-006](docs/adr/ADR-006-busqueda.md#actualización-2026-12-07-la-indexación-vuelve-a-ser-por-eventos)).
- **Si Solr se cae:** la búsqueda **por texto** responde `503 SEARCH_UNAVAILABLE`, pero el **listado de aprobados sin texto** (la página principal del foro y `GET /v1/documents` sin `q`) se lee de MongoDB, con los mismos filtros, orden y paginación, y deja un log `WARN` *"Solr no disponible: el listado se lee de MongoDB"*. Durante los 10 s siguientes los listados van directo a MongoDB, sin esperar a Solr. El resto del foro sigue funcionando. Mientras tanto el indexador deja de consumir la cola y los cambios esperan en RabbitMQ; cuando Solr vuelve, se indexan en segundos, solos ([ADR-006](docs/adr/ADR-006-busqueda.md#actualización-2026-11-10-listado-sin-solr)).
- **Si se pierde el índice** (por ejemplo, con `docker compose down -v`) o cambia el esquema, se reconstruye desde MongoDB:

```bash
docker compose exec forum-service forum-service reindex
```

El esquema del índice está versionado en [`schema.json`](services/forum-service/internal/search/schema.json). forum-service lo aplica al arrancar con la Schema API de Solr, sin pasos manuales.

**Limpieza de PDF huérfanos.** forum-service borra solo, cada hora, los PDF de los dos buckets (`summaries` y `public-documents`) que no tienen ningún resumen (por ejemplo, si falló la creación del documento después de subir el archivo), siempre que tengan más de 1 hora. Se configura con `FORUM_CLEANUP_INTERVAL` y `FORUM_CLEANUP_MIN_AGE` en el `.env` ([ADR-003](docs/adr/ADR-003-persistencia.md)); para probarlo se pueden bajar, por ejemplo a `30s` y `0s`. Cada vuelta deja en el log `limpieza de PDF huérfanos` con lo revisado y lo borrado.

### Notificaciones por mail

Cuando el administrador aprueba o rechaza un resumen, el autor recibe **un único mail**: "tu resumen fue publicado" o "tu resumen fue rechazado", con el motivo (RF-23, RF-24, RN-32). En local los mails no salen de tu máquina: los recibe **Mailpit** y se ven en http://localhost:8025. En la nube, con un proveedor configurado (`SMTP_USERNAME` y `SMTP_PASSWORD`, por ejemplo Gmail con una contraseña de aplicación), le llegan de verdad al autor: cómo configurarlo está en [`deploy/azure/README.md`](deploy/azure/README.md#limitaciones-conocidas).

```mermaid
flowchart LR
    M[moderación] -->|misma actualización| O[(outbox del resumen)]
    O -->|relay cada 1 s| EX{{forum.events}}
    EX --> Q[notifications.summary-moderation]
    Q --> NS[notification-service]
    NS -->|SMTP| MP[Mailpit]
    NS -. error transitorio .-> R[notifications.retry] -. vence la espera .-> Q
    NS -. permanente o reintentos agotados .-> D[notifications.dlq]
```

- **forum-service** guarda el evento en el `outbox` del resumen, en la misma actualización que cambia el estado. Un *relay* revisa el `outbox` cada 1 s, publica los eventos pendientes en el exchange `forum.events` con confirmación del broker y recién ahí marca `publishedAt`. Si RabbitMQ está caído, reintenta con espera exponencial (hasta 30 s) y **la moderación sigue funcionando** (RN-33).
- **notification-service** consume `notifications.summary-moderation`. Antes de mandar, registra el `eventId` en la colección `sent_notifications` (índice único): si el evento llega repetido y ya figuraba `enviado`, no manda otro mail (RN-32). Los documentos de sistemas externos (`notifyAuthor: false`) no generan mail (RN-41).
- **Errores transitorios** (el servidor de mail no responde o MongoDB está caído): el mensaje espera en `notifications.retry` y se reintenta a los 5 s, 15 s, 45 s, 2 min 15 s y 6 min 45 s (± 20 %), sin frenar a los demás. **Errores permanentes** (evento inválido, autor sin mail, SMTP `5xx`) o reintentos agotados: el mensaje va a `notifications.dlq` con el motivo en `x-failure-reason`, y el registro queda `fallido` (RN-34).

El estado de cada mail se puede ver en MongoDB:

```bash
docker compose exec mongo mongosh -u notification_svc -p notification-local --authenticationDatabase notifications notifications \
  --quiet --eval 'db.sent_notifications.find({}, {_id: 0, eventId: 1, eventType: 1, status: 1, attempts: 1, error: 1}).sort({createdAt: -1}).limit(5)'
```

Y las colas, en la interfaz de RabbitMQ (http://localhost:15672, pestaña *Queues*). Para probar notification-service sin pasar por el foro, se puede publicar un evento a mano desde *Exchanges → forum.events → Publish message*, con *Routing key* `summary.approved`, la propiedad `message_id` con el `eventId` y un cuerpo como el del [ADR-005](docs/adr/ADR-005-comunicacion.md#32-formato-de-los-eventos).

#### Demostración: el servidor de mail se cae (CA-26)

Con el sistema levantado y las variables `$G`, `$EST` y `$ADMIN` de la sección [Foro de resúmenes](#foro-de-resúmenes):

```bash
# 1. Se apaga el servidor de mail
docker compose stop mailpit

# 2. El estudiante sube un resumen y el administrador lo aprueba: responde 200 igual (RN-33)
ID=$(curl -s -H "Authorization: Bearer $EST" $G/api/forum/summaries \
  -F "title=Resumen para la demo" -F "category=Física I" \
  -F "file=@docs/contracts/examples/guia-ejemplo.pdf;type=application/pdf" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
curl -s -o /dev/null -w "%{http_code}\n" -X POST -H "Authorization: Bearer $ADMIN" $G/api/forum/admin/summaries/$ID/approve

# 3. notification-service no puede mandar el mail y lo reintenta más tarde
docker compose logs notification-service | grep "se reintenta"

# 4. Se prende el servidor de mail y, en el próximo reintento, sale el mail
docker compose start mailpit
docker compose logs -f notification-service | grep "mail enviado"
```

En http://localhost:8025 aparece **un solo mail** "Tu resumen fue publicado", y el registro del evento queda `enviado` con la cantidad de intentos. Aunque el evento se vuelva a entregar (por ejemplo, reinyectándolo), no llega otro mail.

Si el servidor de mail queda caído más de unos 10 minutos, se agotan los reintentos: el mensaje queda en `notifications.dlq` y el registro como `fallido` (CA-27). Cuando el mail vuelve, se **reinyecta** desde la interfaz de RabbitMQ: *Queues → notifications.dlq → Move messages*, con destino `notifications.summary-moderation`. Los mails que ya se habían enviado no se repiten.

### Caché del foro

El listado de resúmenes aprobados y el detalle de cada uno son las lecturas más repetidas del foro, y cambian poco. forum-service las guarda en **Memcached** con *cache-aside* ([ADR-007](docs/adr/ADR-007-cache.md)), con la caché trabajada en clase (`services/forum-service/internal/cache`, copiada de `claseCache-2026`).

- **Qué se guarda:** el detalle de un resumen aprobado (10 min) y las páginas del listado por materia, orden y página (60 s). Sólo resúmenes aprobados; la búsqueda por texto, las pendientes y "mis publicaciones" no pasan por la caché.
- **Invalidación**, después de que MongoDB confirma el cambio: aprobar cambia la *generación* del listado (todas las páginas viejas quedan sin uso); eliminar borra el detalle y cambia la generación, así que un resumen eliminado deja de verse enseguida; calificar borra el detalle (el promedio nuevo se ve enseguida en el detalle y, en el listado, en menos de 60 s).
- **Si Memcached se cae**, cada operación espera como mucho 100 ms y el foro lee de MongoDB, sin errores: sólo más lento.
- **La caché se elige** con `FORUM_CACHE_PROVIDER` en el `.env`: `memcached` (por defecto) o `none`, para medir el foro sin caché ([resultados](tests/load/RESULTADOS.md)).

Los aciertos y fallos se cuentan en `forum_cache_requests_total` (para Prometheus) y se resumen en los logs cada minuto:

```bash
docker compose logs forum-service | grep '"caché del foro"'
# {"msg":"caché del foro","provider":"memcached","operation":"listado","hits":512,"misses":31,"errors":0,"hitRatio":0.94,...}
```

**Demostración: Memcached se cae.** Con el sistema levantado, `docker compose stop memcached`: el foro sigue respondiendo igual (más lento), y en los logs aparecen `"la caché no respondió: se sigue sin caché"` y `"errors"` en el resumen de la caché. `docker compose start memcached` y la caché se vuelve a llenar sola.

### Capacidad de documentos para el Grupo 4

forum-service expone directamente, sin pasar por el gateway, la API de [`docs/contracts/documents-v1.yaml`](docs/contracts/documents-v1.yaml) en `http://localhost:8083/v1`. La guía para el consumidor está en [`docs/contracts/README.md`](docs/contracts/README.md).

Las API keys se configuran en `FORUM_API_KEYS` **sólo como hash SHA-256** (`consumidor:hash`). El nombre del consumidor es el `source` de los documentos que registra: el del Grupo 4 es `agencia_de_viajes`. El `.env.example` trae la clave de prueba local `clave-de-prueba-grupo4` para ese consumidor. La clave real del Grupo 4 se genera aparte y se entrega por un canal privado. Su hash se calcula con:

```bash
printf '%s' 'la-clave' | shasum -a 256
```

Ejemplo de punta a punta, como lo haría el Grupo 4:

```bash
F=http://localhost:8083
K="X-API-Key: clave-de-prueba-grupo4"
curl -i -X POST $F/v1/documents -H "$K" -H "Idempotency-Key: $(uuidgen)" \
  -F "title=Guía de trekking en los glaciares" -F "category=Patagonia" -F "tags=trekking,invierno" \
  -F "authorName=Lucía Fernández" -F "authorExternalId=viajero-1842" \
  -F "authorEmail=lucia.fernandez@mail.com" \
  -F "file=@docs/contracts/examples/guia-ejemplo.pdf;type=application/pdf"     # 202, queda pendiente, source agencia_de_viajes
curl -s "$F/v1/submissions?status=pendiente" -H "$K"                           # lo ve sólo esta API key
curl -s -o guia.pdf "$F/v1/public/documents/<id>/file"                         # el PDF, sin API key (file.publicUrl)
# un administrador lo aprueba desde el foro (/api/forum/admin/summaries/<id>/approve) y entonces:
curl -s "$F/v1/documents?category=Patagonia&tag=trekking&sort=rating" -H "$K" # aparece en la búsqueda
```

Repetir el registro con la misma `Idempotency-Key` y el mismo cuerpo devuelve el mismo documento con `Idempotent-Replayed: true`. Con otro cuerpo responde `422 IDEMPOTENCY_KEY_REUSED`. El cupo es de 60 pedidos por minuto por API key, de los cuales hasta 10 registros, y se informa en `RateLimit-Limit`, `RateLimit-Remaining` y `Retry-After`. Los documentos de sistemas externos se moderan igual que los resúmenes, pero no generan mail de moderación ni beneficios (RN-41): su evento lo indica con `notifyAuthor` y `awardBenefits` en `false`.

**Correcciones de la cátedra (contrato 1.1.0, [ADR-014](docs/adr/ADR-014-contrato-documentos.md#actualización-2026-11-09)):**

- **`source` es el consumidor.** Lo que registra el Grupo 4 sale con `source: agencia_de_viajes`. Los documentos registrados antes conservan `externo`.
- **PDF públicos.** Los PDF de un source distinto de `estudiario` se guardan en el bucket `public-documents` y se ven sin API key ni login en `GET /v1/public/documents/{id}/file`, salvo que se rechacen o eliminen (`404`). La ruta viene en `file.publicUrl`, también en la API del foro, y es `null` en los demás. En la nube llega sola: Caddy manda `/v1/*` a forum-service.
- **Cuenta para el autor.** Si el registro trae `authorEmail`, forum-service guarda en el outbox del documento, en la misma escritura, el evento `document.external-registered` y el relay lo publica en `forum.events`. Lo consume users-service, que crea la cuenta y manda la contraseña por mail. El mail nunca se devuelve en las respuestas, y un reintento con la misma `Idempotency-Key` no vuelve a publicar el evento.

Para ver el evento sin users-service, se puede mirar el outbox del documento en MongoDB:

```bash
docker compose exec mongo mongosh -u forum_svc -p forum-local --authenticationDatabase forum forum \
  --eval 'db.summaries.find({"outbox.eventType":"document.external-registered"},{outbox:1}).toArray()'
```

### Club de Beneficios (Grupo 1)

Estudiario consume el **Club de Beneficios de Metalfitness** del Grupo 1 ([ADR-015](docs/adr/ADR-015-club-de-beneficios.md)). Cada resumen aprobado le suma **50 puntos** al autor en el Club (RF-28). Lo hace **users-service**, que consume `summary.approved` de RabbitMQ: la aprobación no espera al Club y, si el Club está caído, los puntos quedan pendientes y se acreditan solos cuando vuelve (RN-43).

**Configuración.** En el `.env`:

| Variable | Qué es |
|---|---|
| `CLUB_API_KEY` | API key de Estudiario en el Club. La entregó el Grupo 1 por privado: **va sólo en tu `.env`**, nunca en el repositorio. Sin ella, el perfil muestra que el Club no está disponible y los puntos quedan pendientes. |
| `CLUB_BASE_URL` | `https://metalfitness-club.vercel.app/partner-api` (producción). Para el mock local: `http://club-mock:4010`. |

**API para el frontend** (por el gateway, con el JWT del estudiante):

```bash
curl -s -X POST -H "Authorization: Bearer $EST" $G/api/users/me/club   # vincular: 202 (o 200 si ya estaba vinculada)
curl -s -H "Authorization: Bearer $EST" $G/api/users/me/club           # estado, saldo y movimientos
```

Las dos responden lo mismo:

```json
{
  "status": "vinculada",
  "balance": 100,
  "pendingPoints": 0,
  "movements": [
    { "id": "66b8c8f1-…", "points": 50, "reason": "Resumen aprobado en Estudiario", "occurredAt": "2026-11-09T22:31:55Z" }
  ],
  "warning": null
}
```

| Campo | Valores |
|---|---|
| `status` | `sin_vincular`, `pendiente` (el Club le mandó un mail a la persona para confirmar) o `vinculada` |
| `balance` | Saldo total en el Club, o `null` si no está vinculada o el Club no respondió |
| `pendingPoints` | Puntos ganados en Estudiario que todavía no se acreditaron (sin vincular, o el Club caído) |
| `movements` | Los últimos 10 movimientos que hizo Estudiario, los más nuevos primero |
| `warning` | `null`, o `CLUB_UNAVAILABLE` si el Club no respondió: el perfil se muestra igual, sin el saldo (*"No pudimos consultar tus puntos ahora. Tus puntos no se pierden."*) |

Si el Club rechaza los datos al vincular, `POST` responde `422 CLUB_REJECTED`.

**Probar la caída del Club.** Con el sistema levantado:

```bash
CLUB_BASE_URL=http://club-caido.invalid docker compose up -d users-service   # el Club "se cae"
# aprobar un resumen: responde 200 igual; el perfil muestra CLUB_UNAVAILABLE y los puntos pendientes
docker compose up -d users-service                                           # el Club vuelve
# en menos de 1 minuto el barrido acredita los puntos pendientes
```

**Tests:**

```bash
cd services/users-service
go test ./...                                          # unitarios: adaptador, puntos, consumidor y cuentas
CLUB_CONTRACT_LIVE=1 go test -run Contrato -v ./internal/club/   # test de contrato, también contra el contrato publicado
USERS_TEST_DATABASE_URL=postgres://users_svc:users-local@localhost:5432/users go test ./internal/repository/   # integración con PostgreSQL
```

### Cuentas de los autores de la agencia

Cuando el Grupo 4 registra una guía con el mail de quien la escribió (`authorEmail`), forum-service publica `document.external-registered` y users-service le crea una cuenta a esa persona, si no tenía una, y le manda por mail una contraseña generada (RF-30). En local, el mail se ve en Mailpit (http://localhost:8025). La contraseña sólo viaja en ese mail: se guarda únicamente su hash (RN-45).

Para cambiar la contraseña:

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" $G/api/users/me/password \
  -d '{"currentPassword":"la-del-mail","newPassword":"una-nueva-123"}'   # 204; con la actual mal, 422 INVALID_CURRENT_PASSWORD
```

### Tests de forum-service

```bash
cd services/forum-service
go test ./...                                                   # unitarios y de contrato (en memoria)
FORUM_CONTRACT_URL=http://localhost:8083 FORUM_CONTRACT_API_KEY=clave-de-prueba-grupo4 \
  go test -run Contrato ./internal/controller/                  # contrato contra el servicio real
```

Los tests de integración usan MongoDB y MinIO reales. Como sus puertos no se publican fuera de Docker, se corren en un contenedor de Go conectado a la red de `docker compose` (con el sistema levantado, desde la raíz del repositorio):

```bash
docker run --rm --network estudiario_default -v "$PWD/services/forum-service:/src" -w /src \
  -e FORUM_TEST_MONGO_URI='mongodb://forum_svc:forum-local@mongo:27017/forum?authSource=forum' \
  -e FORUM_TEST_MINIO_ENDPOINT=minio:9000 \
  golang:1.26-alpine go test ./internal/repository/ ./internal/storage/
```

Los tests borran al terminar los datos que crean. El de Memcached se corre igual, en la red de `docker compose`, con `-e FORUM_TEST_MEMCACHED_ADDR=memcached:11211` y el paquete `./internal/cache/`.

El test de integración de Solr vacía el core que usa, así que se corre contra un Solr descartable, no contra el del `docker compose`:

```bash
docker run -d --rm --name solr-test -p 18983:8983 solr:9.7.0 solr-precreate summaries_test
FORUM_TEST_SOLR_URL=http://localhost:18983/solr/summaries_test go test ./internal/search/
docker stop solr-test
```

El test de contrato valida cada respuesta de `/v1/*` y de `/health`, de éxito y de error, contra `docs/contracts/documents-v1.yaml` con [kin-openapi](https://github.com/getkin/kin-openapi). Si el servicio y el contrato no coinciden, el test falla.

### Tests de notification-service

```bash
cd services/notification-service
go test ./...    # unitarios: consumidor (duplicado, error transitorio, permanente, reintentos agotados, RN-41) y SMTP
```

Los tests de integración usan RabbitMQ y MongoDB reales y se corren igual que los de forum-service, en un contenedor conectado a la red de `docker compose`. Cada test declara sus propias colas y las borra al terminar, así no compite con el notification-service que está corriendo; por eso usa el administrador de RabbitMQ:

```bash
docker run --rm --network estudiario_default -v "$PWD/services/notification-service:/src" -w /src \
  -e NOTIFICATION_TEST_AMQP_URL='amqp://rabbit_admin:rabbit-admin-local@rabbitmq:5672/' \
  -e NOTIFICATION_TEST_MONGO_URI='mongodb://notification_svc:notification-local@mongo:27017/notifications?authSource=notifications' \
  golang:1.26-alpine go test ./internal/repository/ ./internal/broker/
```

### Logs y trazas

El api-gateway, users-service y planner-service escriben **un log JSON por pedido** con `time`, `level`, `service`, `correlationId`, `method`, `path`, `status` y `durationMs`. Cada pedido lleva un `X-Correlation-Id`: si el cliente no lo manda, lo genera el gateway, lo reenvía al servicio y lo devuelve en la respuesta. La estrategia completa está en el [ADR-011](docs/adr/ADR-011-observabilidad.md).

**Ver los logs:**

```bash
docker compose logs -f api-gateway planner-service
```

Para seguir un pedido puntual, mandalo con tu propio identificador y filtrá por él:

```bash
curl -H "X-Correlation-Id: prueba-1" -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/planner/sessions
docker compose logs api-gateway planner-service | grep prueba-1
```

**Ver las trazas:** abrí Jaeger en http://localhost:16686, elegí el servicio `api-gateway` y tocá *Find Traces*. Cada traza muestra el pedido completo: el span del gateway y, adentro, el de planner-service, con la duración de cada uno. Para encontrar un pedido puntual, buscá por el tag `correlation.id=prueba-1`.

**La traza sigue por RabbitMQ.** Al aprobar o rechazar un resumen, la misma traza muestra lo que pasa después: la publicación del evento (`rabbitmq.publish summary.approved`), su consumo en notification-service, users-service y el indexador (`rabbitmq.consume <cola>`) y el envío del mail (`smtp.send`). Para verlo, aprobá un resumen desde el foro y en Jaeger elegí el servicio `notification-service`. Si el evento aparece publicado dos veces es porque lo publicaron las dos instancias del foro: los consumidores descartan el duplicado (ADR-005).

### Métricas, tablero y alertas

Cada servicio expone sus métricas de Prometheus en `GET /metrics`, en el **puerto 9100 de la red interna de Docker**: no se publica, no pasa por el api-gateway y en la nube no se puede llegar desde afuera. Prometheus las lee cada 5 s, las dos instancias de forum-service por separado, y Grafana arma el tablero. Qué se mide y por qué está en el [ADR-011](docs/adr/ADR-011-observabilidad.md#actualización-2026-11-09).

**En la app:** un administrador ve el estado de cada servicio en **Estado del sistema** (barra lateral, o *Ajustes* en el celular; ruta `/admin/estado`): si funciona, cuánto tarda y si cada instancia del foro está en la rotación. Se actualiza cada 15 s y tiene el botón **Abrir Grafana** para lo histórico. Usa el endpoint de la sección [Estado del sistema](#estado-del-sistema-administrador).

**Grafana:** abrí http://localhost:3000 y entrá con `GRAFANA_ADMIN_USER` y `GRAFANA_ADMIN_PASSWORD` del `.env` (en local, `admin` / `grafana-local`). La página de inicio es el tablero **Estudiario: estado general**: tráfico, errores y latencia p95 por servicio; pedidos por instancia del foro e instancias en la rotación; aciertos de la caché; outbox e índice de Solr; mensajes y DLQ; Club de Beneficios; propuestas y confirmaciones del plan, y las alertas disparadas. El datasource y el tablero se cargan solos desde [`deploy/grafana`](deploy/grafana): para cambiar el tablero se edita `deploy/grafana/dashboards/estudiario.json` (los cambios en la interfaz no se guardan).

**Prometheus:** http://localhost:9090. En *Status > Targets* se ve si cada servicio entrega sus métricas y en *Alerts*, el estado de cada alerta. Las alertas están en [`deploy/prometheus/alerts.yml`](deploy/prometheus/alerts.yml) y también se ven en Grafana (*Alerting > Alert rules*):

| Alerta | Cuándo salta |
|---|---|
| `ErroresAltos` | Más del 5 % de respuestas `5xx` de un servicio durante 5 minutos (SLO: 99 % sin `5xx`) |
| `InstanciaDelForoFueraDeRotacion` | El api-gateway tiene una instancia de forum-service fuera de la rotación hace más de 1 minuto |
| `ServicioSinResponder` | Prometheus no puede leer las métricas de un servicio hace más de 1 minuto |
| `ConfirmarLento` | El p95 de confirmar un plan supera los 500 ms durante 10 minutos, con al menos 10 confirmaciones en la ventana |
| `MensajesEnLaDLQ` | notification-service mandó algún mensaje a `notifications.dlq` en los últimos 10 minutos |
| `IndexadorEnLaDLQ` | forum-service mandó algún evento a `forum.search-indexer.dlq` en los últimos 10 minutos (ese cambio llega a la búsqueda recién con la reconciliación) |
| `MensajesEnLaDLQDeUsers` | users-service mandó algún mensaje a `users.benefits.dlq` (puntos del Club que pueden faltar) o a `users.external-authors.dlq` (autores de la agencia sin cuenta) en los últimos 10 minutos; pasa 1 minuto en *pending* antes de dispararse |
| `ClubDeBeneficiosNoDisponible` | El circuit breaker del Club está abierto hace más de 1 minuto (las pruebas de *half-open* cada 30 s no la reinician) |

**Probar la caída de una instancia del foro:** con tráfico (por ejemplo, abriendo el foro en el frontend), apagá la segunda instancia:

```bash
docker compose stop forum-service-2
```

En unos 10 s el tablero la muestra *fuera de la rotación* y todo el tráfico pasa a `forum-service-1`; al minuto se disparan `InstanciaDelForoFueraDeRotacion` y `ServicioSinResponder`. Para volver:

```bash
docker compose start forum-service-2
```

Si Grafana aparece sin el tablero o Prometheus sin alertas después de cambiar de rama, es que Docker quedó montando la carpeta vieja de `deploy/` (git la borra y la vuelve a crear). Se arregla recreando los dos:

```bash
docker compose up -d --force-recreate prometheus grafana
```

Las alertas tienen tests con `promtool` ([`alerts_test.yml`](deploy/prometheus/alerts_test.yml)), que reproducen con series simuladas el *half-open* del Club y una confirmación lenta entre pocas:

```bash
docker run --rm --entrypoint promtool -v "$PWD/deploy/prometheus:/p:ro" -w /p prom/prometheus:v2.55.1 test rules alerts_test.yml
```

Para ver las métricas crudas de un servicio sin Prometheus, desde la red de Docker:

```bash
docker compose exec prometheus wget -qO- http://forum-service:9100/metrics | grep ^forum_
```

### Estado del sistema (administrador)

El api-gateway expone **`GET /api/admin/status`**, sólo para el rol `admin`: sin token responde `401` y con un token de estudiante, `403 FORBIDDEN`. Es lo que consume la pantalla *Estado del sistema* del frontend. El gateway consulta en paralelo el `GET /health` de users-service, planner-service, cada instancia de forum-service y notification-service, con **2 s** por chequeo, y responde siempre `200` (con `Cache-Control: no-store`), aunque haya servicios caídos:

| Estado | Cuándo |
|---|---|
| `ok` | El servicio respondió `200` |
| `degraded` | Respondió `503` con `status: degraded`: el servicio anda, pero su base no responde |
| `down` | No se pudo conectar, no respondió en 2 s o respondió otro código; el motivo va en `detail` |

Cada instancia de forum-service trae además `inRotation`, el estado que tiene en el balanceador ([ADR-012](docs/adr/ADR-012-balanceo-de-carga.md)), y la respuesta incluye `grafanaUrl`, el link a Grafana (`GRAFANA_PUBLIC_URL`; en local, http://localhost:3000). También trae `alerts`, las alertas de Prometheus activas en ese momento (`firing` o `pending`, con su texto y desde cuándo), que el gateway lee de `PROMETHEUS_URL`; si Prometheus no responde, `alerts` llega vacía y `alertsError` dice por qué ([ADR-011](docs/adr/ADR-011-observabilidad.md#actualización-2026-12-09-alertas-activas-en-la-pantalla-estado-del-sistema)). La decisión está en el [ADR-005](docs/adr/ADR-005-comunicacion.md#actualización-2026-12-08-estado-de-los-servicios-para-el-administrador).

Para probarlo sin la pantalla, con un token de administrador en `$ADMIN_TOKEN` (por ejemplo, el de una cuenta de `ADMIN_EMAILS`):

```bash
curl -s http://localhost:8080/api/admin/status -H "Authorization: Bearer $ADMIN_TOKEN"
```

Con `docker compose stop forum-service-2`, esa instancia pasa a `down` con `inRotation: false`; con `docker compose stop postgres`, users-service y planner-service pasan a `degraded`.

### Jornada de fallas

El 10/11 se provocaron, con tráfico constante, cuatro caídas: una instancia de forum-service, el Club de Beneficios, Solr y PostgreSQL. Qué pasó, el impacto y las acciones: [`docs/POSTMORTEM.md`](docs/POSTMORTEM.md). Para repetirla, [`tests/fallas/sonda.js`](tests/fallas/sonda.js) hace de estudiante (10 pedidos por segundo por el gateway) y anota cada respuesta; los comandos están al final del POSTMORTEM. Lo principal:

```bash
docker compose stop forum-service-2 ; docker compose start forum-service-2   # el foro sigue con la otra instancia
CLUB_BASE_URL=http://club-mock:9 docker compose up -d users-service          # Club caído: aviso en Configuración y puntos pendientes
docker compose up -d users-service                                           # vuelve el Club: se acreditan solos
docker compose stop solr ; docker compose start solr                         # búsqueda por texto 503; el listado sale de MongoDB
docker compose stop postgres ; docker compose start postgres                 # plan 503 y vuelve solo
```

### Agente de IA

planner-service arma las propuestas de plan con un agente de IA sobre [Groq](https://console.groq.com) y, si la IA falla, con el motor de reglas (RN-09, [ADR-010](docs/adr/ADR-010-resiliencia.md)). Se configura en el `.env` local:

| Variable | Valor por defecto | Para qué |
|---|---|---|
| `AI_API_KEY` | *(vacía)* | Clave de Groq, de https://console.groq.com/keys. **Va sólo en tu `.env`**, nunca en el repositorio. |
| `AI_MODEL` | `openai/gpt-oss-120b` | Modelo de Groq. Los modelos disponibles cambian: se listan con `GET https://api.groq.com/openai/v1/models` |
| `AI_BASE_URL` | `https://api.groq.com/openai/v1` | API de Groq compatible con OpenAI |
| `AI_TIMEOUT` | `8s` | Presupuesto total de la llamada, reintento incluido (ADR-005) |

Después de cambiar el `.env`, recreá el servicio con `docker compose up -d planner-service`.

| Configuración | Qué devuelve `POST /exams/{id}/proposals` |
|---|---|
| Sin `AI_API_KEY` | `generatedBy: "reglas"`, sin avisos. Al arrancar, planner-service avisa una vez en el log que usa sólo el motor de reglas. |
| Con una clave válida | `generatedBy: "ia"`: el plan lo armó Groq y pasó las mismas reglas que la confirmación. |
| Con una clave inválida, o si Groq falla, tarda más de 8 s o responde algo inválido | `generatedBy: "reglas"` y `warnings: ["AI_FALLBACK"]`. En `docker compose logs planner-service` queda un `WARN` en JSON con el `correlationId` del pedido, el motivo y el error. Después de 3 fallas seguidas, el *circuit breaker* deja de llamar a Groq durante 30 s. |

Para probarlo a través del gateway, con el `TOKEN` de prueba de la sección anterior:

```bash
H=(-H Content-Type:application/json -H X-Correlation-Id:prueba-ia -H "Authorization: Bearer $TOKEN")
G=localhost:8080/api/planner
curl "${H[@]}" -X POST $G/subjects -d '{"name":"Análisis II","difficulty":3}'          # devuelve el id de la materia
curl "${H[@]}" -X PUT $G/availability -d '{"weeklySlots":[{"weekday":1,"startTime":"18:00","endTime":"21:00"},{"weekday":3,"startTime":"18:00","endTime":"21:00"}],"maxDailyMinutes":120,"preferredSessionMinutes":90,"timezone":"America/Argentina/Cordoba"}'
curl "${H[@]}" $G/availability                                                      # la misma forma que el PUT; 404 AVAILABILITY_NOT_SET si nunca se cargó
curl "${H[@]}" -X POST $G/exams -d '{"subjectId":"<id de la materia>","type":"parcial","startsAt":"2026-11-10T09:00:00-03:00","topics":["Integrales dobles","Series"]}'
curl "${H[@]}" -X POST $G/exams/<id del examen>/proposals
docker compose logs planner-service | grep prueba-ia
```

### Frontend

El frontend (`frontend/`, React + TypeScript con Vite y Tailwind) sólo habla con el api-gateway, en `/api`. Con `docker compose` lo sirve nginx, que reenvía `/api` al gateway. Para desarrollarlo con recarga en caliente, con el backend levantado:

```bash
cd frontend
npm install
npm run dev                 # http://localhost:5173, reenvía /api a http://localhost:8080
```

Para entrar hay que registrarse o iniciar sesión: el frontend llama a `/api/users/register` y `/api/users/login`, guarda el JWT en el navegador y lo manda como `Authorization: Bearer ...` en cada pedido (nunca `X-User-Id`, que lo pone el gateway). Si el gateway responde 401 (token vencido o inválido), vuelve a la pantalla de ingreso; cerrar sesión borra el token. Los exámenes se leen de `GET /exams` y se editan o cancelan desde su detalle en el calendario. La disponibilidad se guarda con `PUT /availability` y se lee con `GET /availability`, con la misma forma.

### Estructura del repositorio

| Carpeta | Contenido |
|---|---|
| `services/` | Un módulo de Go por servicio (`api-gateway`, `users-service`, `planner-service`, `forum-service`, `notification-service`), con el ejecutable en `cmd/<nombre>/` y su `Dockerfile` |
| `frontend/` | Interfaz web (React + TypeScript, Vite) con su `Dockerfile` y la configuración de nginx |
| `docs/` | Arquitectura, ADR y contrato de la capacidad publicada |
| `tests/e2e/` | [Tests end-to-end](tests/e2e/README.md) del flujo principal contra el sistema levantado |
| `deploy/` | Inicialización de las bases y [despliegue en Azure](deploy/azure/README.md) |

### Entorno desplegado

El sistema se despliega en una máquina virtual de Azure con el mismo `docker compose` y Caddy adelante con HTTPS: el paso a paso está en [deploy/azure/README.md](deploy/azure/README.md).

| Qué | URL |
|---|---|
| **La app** | https://estudiario-ucc.northcentralus.cloudapp.azure.com |
| Capacidad para el Grupo 4 (con API key) | https://estudiario-ucc.northcentralus.cloudapp.azure.com/v1 |
| PDF públicos de la agencia (sin login) | https://estudiario-ucc.northcentralus.cloudapp.azure.com/v1/public/documents/{id}/file |
| Estado de forum-service | https://estudiario-ucc.northcentralus.cloudapp.azure.com/health |
| Grafana (con login: `GRAFANA_ADMIN_*` del `.env` de la VM) | https://estudiario-ucc.northcentralus.cloudapp.azure.com/grafana/ |

Grafana se publica en `/grafana/`, con su login, y es el link *Abrir Grafana* de la pantalla Estado del sistema. Prometheus, Jaeger, RabbitMQ y los paneles de las bases no se publican: se ven por un túnel SSH ([cómo](deploy/azure/README.md#operación)). En la nube los mails no salen a internet: los recibe Mailpit, igual que en local ([limitaciones](deploy/azure/README.md#limitaciones-conocidas)).

**Último despliegue: 10/11/2026**, con `main` hasta el PR #55 (`070e5b5`). Todos los contenedores quedaron `healthy` y el `.env` de la VM tiene todas las variables de `.env.example`, con contraseñas propias de la nube. Lo que se probó desde afuera, desde una compu cualquiera, ese mismo día:

| Prueba | Resultado |
|---|---|
| La app abre con HTTPS | ✅ `200` |
| Registrarse, iniciar sesión y armar un plan | ✅ Plan propuesto por la IA (`generatedBy: "ia"`), confirmado, con sus 7 sesiones en el calendario |
| Configuración → Club de Beneficios | ✅ `sin_vincular`, sin aviso. Una cuenta real se vinculó con el Club del Grupo 1 y quedó `vinculada`: la API key del Club anda |
| `GET /v1/documents` sin clave / con la clave de prueba local / con la clave real del Grupo 4 | ✅ `401` / `401` / `200` |
| Registrar una guía por `POST /v1/documents` con la clave real | ✅ `202`, `pendiente`, `source: agencia_de_viajes` y `file.publicUrl` |
| Abrir ese `publicUrl` sin login ni clave | ✅ `200 application/pdf`, el mismo archivo que se subió |
| PDF de un resumen de un estudiante por la ruta pública | ✅ `404` |
| `GET /health` | ✅ `200`, responde forum-service |
| `/metrics`, Grafana (`:3000`), Prometheus (`:9090`) y el puerto de métricas (`:9100`) desde afuera | ✅ No abren: `/metrics` devuelve la app y los puertos no responden |
| `/grafana/` sin sesión | Redirige al login de Grafana; sin usuario y contraseña no se ve nada |
| Club de Beneficios caído en la nube | ✅ Ver la acción 7 del [POSTMORTEM](docs/POSTMORTEM.md#acciones) |

**Integración con otros grupos** (asignada por la cátedra):

| Dirección | Grupo | Capacidad | Dónde |
|---|---|---|---|
| Exportamos | Grupo 4, Agencia de viajes | **Registro y consulta de documentos del foro**, que usan para guías de viaje compartidas | forum-service · [contrato](docs/contracts/) · [ADR-014](docs/adr/ADR-014-contrato-documentos.md) |
| Consumimos | Grupo 1, Gimnasio | **Club de Beneficios**: el estudiante gana 50 puntos cuando se aprueba un resumen suyo, y ve su saldo en el perfil | users-service · [contrato consumido](docs/contracts/consumidos/) · [ADR-015](docs/adr/ADR-015-club-de-beneficios.md) |

El contrato que exportamos y su **mock** (Prism, puerto `4010`) ya están disponibles para que el Grupo 4 se integre. La capacidad que habíamos publicado antes (generar un plan de estudio) quedó retirada sin llegar a implementarse ([ADR-008](docs/adr/ADR-008-contrato-propio.md), reemplazado por el ADR-014).

## Documentación

| Documento | Contenido |
|---|---|
| [`SPEC.md`](SPEC.md) | Alcance, funcionalidades, reglas de negocio y criterios de aceptación |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | Arquitectura general, servicios, datos, comunicaciones y diagramas |
| [`docs/adr/`](docs/adr/) | Registro de decisiones arquitectónicas (ADR) |
| [`docs/contracts/`](docs/contracts/) | Contrato versionado de la capacidad publicada para otros grupos |
| [`docs/POSTMORTEM.md`](docs/POSTMORTEM.md) | Jornada de fallas controladas: impacto, línea temporal, detección, causas y acciones |

## Forma de trabajo

- `main` contiene siempre la última versión estable y evaluable.
- Cada tarea se desarrolla en su propia rama (`feature/...`, `docs/...`, `fix/...`) y se integra a `main` con un *pull request* revisado por otra integrante.
