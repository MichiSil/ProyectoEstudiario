# Despliegue en Azure

Estudiario corre en una máquina virtual de Azure con el mismo `docker compose` que en local, más [Caddy](https://caddyserver.com) adelante como única puerta de entrada con HTTPS automático.

| Archivo | Para qué |
|---|---|
| `setup.sh` | Prepara la VM (swap, Docker), clona el repo, genera un `.env` con secretos nuevos y levanta todo |
| `docker-compose.cloud.yml` | Agrega Caddy y cierra los puertos de los demás servicios |
| `Caddyfile` | `/v1/*` y `/health` van a forum-service (capacidad para el Grupo 4); el resto, al frontend |

**Despliegue actual:** https://estudiario-ucc.northcentralus.cloudapp.azure.com (VM `estudiario-vm`, región North Central US). El 07/12 se migró desde Chile Central porque se terminó el crédito de la suscripción anterior; los datos de la nube vieja no se conservaron.

## 1. Crear la VM (una sola vez)

1. Activá **Azure for Students** en https://azure.microsoft.com/es-es/free/students con el mail de la UCC (da USD 100 de crédito, sin tarjeta).
2. En el portal: **Máquinas virtuales → Crear → Máquina virtual de Azure**.
   - **Imagen:** Ubuntu Server 24.04 LTS (x64).
   - **Tamaño:** `Standard_B2s` (2 vCPU, 4 GB). Cuesta unos USD 30 por mes del crédito.
   - **Región:** Azure for Students solo deja crear recursos en algunas regiones; si no, falla con `RequestDisallowedByAzure`. Para ver cuáles, en Cloud Shell: `az policy assignment list --query "[].{nombre:displayName, regiones:parameters}" -o json`. El despliegue actual está en *North Central US* con `Standard_B2als_v2` (2 vCPU, 4 GB), porque `B2s` y `B2als_v2` no estaban disponibles en *Brazil South*.
   - **Autenticación:** clave pública SSH; descargá el archivo `.pem` que te ofrece.
   - **Puertos de entrada:** marcá **SSH (22), HTTP (80) y HTTPS (443)**. Ningún otro.
   - **Disco:** 30 GB o más.
3. Cuando termine, entrá a la VM → **Información general → Nombre DNS → Configurar**, poné una etiqueta (por ejemplo `estudiario`) y guardá. El dominio queda como `estudiario.<región>.cloudapp.azure.com`.

## 2. Levantar Estudiario

Desde tu compu, entrá por SSH (el usuario es el que elegiste al crear la VM, por defecto `azureuser`):

```bash
ssh -i ruta/a/tu-clave.pem azureuser@estudiario.<región>.cloudapp.azure.com
```

Ya adentro de la VM:

```bash
curl -fsSL https://raw.githubusercontent.com/MichiSil/ProyectoEstudiario/main/deploy/azure/setup.sh -o setup.sh
bash setup.sh
```

El script pregunta el dominio, el mail del administrador del foro, la API key de Groq (opcional) y la del Club de Beneficios (opcional), y arma el `.env` a partir de `.env.example`:

- Genera contraseñas y secretos nuevos al azar para todas las bases, RabbitMQ, MinIO, Grafana, el JWT y el token interno. Ningún valor de desarrollo queda en la nube.
- `APP_URL` pasa a ser `https://<dominio>`: es el link que reciben por mail los autores de la agencia.
- **API key del Grupo 4.** Genera una clave nueva, guarda en el `.env` sólo su hash (`FORUM_API_KEYS=agencia_de_viajes:<sha256>`) y deja la clave en `~/clave-grupo4.txt`. Pasásela por privado a quien se la entrega al Grupo 4 y después borrá el archivo (`rm ~/clave-grupo4.txt`). La clave de prueba de `.env.example` no sirve en la nube.
- `CLUB_API_KEY` es la que entregó el Grupo 1 (la tiene Isabela). Si la dejás vacía, el perfil muestra que el Club no está disponible y los puntos quedan pendientes; se puede cargar después en el `.env` y reiniciar users-service.

La primera vez tarda unos 10 minutos en compilar las imágenes. Al terminar, la app queda en `https://estudiario.<región>.cloudapp.azure.com`.

Si la instalación se corta a mitad de camino (por ejemplo, falla `minio-init` y por eso no arrancan los foros, el gateway, el frontend ni Caddy, y la web rechaza la conexión en el puerto 443), alcanza con volver a levantar todo dentro de `~/ProyectoEstudiario`:

```bash
sudo docker compose -f docker-compose.yml -f deploy/azure/docker-compose.cloud.yml up -d --build
```

**Mudar la nube a otra VM conservando la clave del Grupo 4.** El script genera una clave nueva; para que el Grupo 4 siga usando la que ya tiene, reemplazá su hash en el `.env` (la clave no queda a la vista) y reiniciá los dos foros:

```bash
read -rsp "Clave del Grupo 4: " K && echo && H=$(printf '%s' "$K" | sha256sum | cut -d' ' -f1) && unset K && sed -i "s|agencia_de_viajes:[0-9a-f]*|agencia_de_viajes:$H|" .env && rm -f ~/clave-grupo4.txt && sudo docker compose -f docker-compose.yml -f deploy/azure/docker-compose.cloud.yml up -d forum-service forum-service-2
```

## 3. Actualizar después de un merge a main

Volvé a correr el script dentro de la VM. Actualiza el código y reconstruye sin perder los datos. Al `.env` sólo le agrega las variables nuevas de `.env.example`, con secretos al azar, y cambia las que hayan quedado con el valor de desarrollo; si el consumidor del Grupo 4 todavía se llamaba `grupo4`, lo renombra a `agencia_de_viajes` y su clave sigue andando:

```bash
bash setup.sh
```

## Operación

```bash
cd ~/ProyectoEstudiario
C="sudo docker compose -f docker-compose.yml -f deploy/azure/docker-compose.cloud.yml"
$C ps                        # estado de cada servicio
$C logs -f planner-service   # logs de un servicio
$C restart planner-service   # reiniciar uno (por ejemplo, después de cambiar el .env)
```

**Estado del sistema y Grafana.** El admin del foro ve el estado de cada servicio en la app, en **Estado del sistema** (`https://<dominio>/admin/estado`). Su botón *Abrir Grafana* lleva a `https://<dominio>/grafana/`, que Caddy publica con HTTPS; Grafana pide su propio usuario y contraseña, los de `GRAFANA_ADMIN_USER` y `GRAFANA_ADMIN_PASSWORD` del `.env` de la VM (los genera `setup.sh`). Para verlos: `grep '^GRAFANA_ADMIN' ~/ProyectoEstudiario/.env` (la contraseña aparece en pantalla: no la pegues en chats ni en el repo).

**Paneles internos.** Jaeger, Prometheus, la consola de MinIO y Solr no se publican en internet. Para ver uno (por ejemplo Jaeger) desde tu compu:

```bash
# 1. En la VM: exponer Jaeger sólo en la propia VM (127.0.0.1), mientras haga falta
sudo docker run --rm -d --name tunel-jaeger --network estudiario_default \
  -p 127.0.0.1:16686:16686 alpine/socat tcp-listen:16686,fork,reuseaddr tcp:jaeger:16686

# 2. En tu compu: túnel SSH y abrir http://localhost:16686
ssh -i ruta/a/tu-clave.pem -L 16686:localhost:16686 azureuser@estudiario.<región>.cloudapp.azure.com

# 3. Al terminar, en la VM
sudo docker stop tunel-jaeger
```

Lo mismo sirve para Prometheus (`prometheus:9090`), la consola de MinIO (`minio:9001`), Solr (`solr:8983`), la interfaz de RabbitMQ (`rabbitmq:15672`) o Mailpit (`mailpit:8025`), cambiando el nombre y el puerto. El `GET /metrics` de cada servicio tampoco se publica: sólo lo lee Prometheus dentro de la red de docker.

**Probar desde afuera** (desde cualquier compu, con la clave del Grupo 4 en `CLAVE`):

```bash
URL=https://estudiario-ucc.northcentralus.cloudapp.azure.com
curl -s -o /dev/null -w '%{http_code}
' $URL/health         # forum-service: 200
curl -s -o /dev/null -w '%{http_code}
' $URL/               # la app: 200
curl -s -H "X-API-Key: $CLAVE" "$URL/v1/documents?limit=1"    # capacidad del Grupo 4: 200
curl -s -o /dev/null -w '%{http_code}
' $URL/v1/documents    # sin clave: 401
curl -s -o x.pdf -w '%{http_code}
' $URL/v1/public/documents/<id>/file   # PDF público de un documento de la agencia: 200
```

**Los mocks no corren en la nube.** `contract-mock` y `club-mock` sirven para los tests y la jornada de fallas en local; en la VM no los usa ningún servicio y ocupan memoria de una máquina de 4 GB. Por eso [`docker-compose.cloud.yml`](docker-compose.cloud.yml) los pone en el perfil `mock`, y `up -d` no los levanta. En local no cambia nada.

- En una VM que ya los tenía corriendo, `up -d` no los frena: hay que sacarlos una vez con `$C rm -sf contract-mock club-mock`.
- Para usar el mock del Club en la nube (jornada de fallas): `$C --profile mock up -d club-mock`, `CLUB_BASE_URL=http://club-mock:4010` en el `.env` y `$C up -d users-service`. Al terminar, se vuelve a la URL del Grupo 1 y se saca el mock.

## Limitaciones conocidas

- **Mails reales: hay que configurarlos.** Sin proveedor, los mails (resumen publicado o rechazado, cuenta nueva de un autor de la agencia) los recibe Mailpit, igual que en local, y se ven por el túnel de arriba (`mailpit:8025`). Para que le lleguen al autor, notification-service y users-service se conectan a un proveedor real con STARTTLS y login ([ADR-005](../../docs/adr/ADR-005-comunicacion.md), actualización del 2026-12-09). Con Gmail:
  1. En la cuenta de Gmail del grupo, activá la verificación en dos pasos y creá una **contraseña de aplicación** (*Cuenta de Google > Seguridad > Contraseñas de aplicaciones*).
  2. Corré `bash setup.sh` en la VM: si `SMTP_USERNAME` está vacío, pregunta el usuario (la dirección de Gmail), el servidor (Enter para `smtp.gmail.com:587`) y la contraseña de aplicación, y arma `MAIL_FROM` con esa dirección. O cargalos a mano en el `.env` (`SMTP_ADDR`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `MAIL_FROM`) y reiniciá los dos servicios con `$C up -d notification-service users-service`.
  3. Aprobá un resumen tuyo y fijate que el mail llegue. Si el usuario o la contraseña están mal, el log de notification-service lo dice ("rechazó el usuario o la contraseña") y los mails se reintentan; si no se corrige, quedan en `notifications.dlq` y salta `MensajesEnLaDLQ`.

  Gmail manda hasta unos 500 mails por día desde una cuenta común: alcanza de sobra para la evaluación. Azure bloquea el puerto 25, por eso se usa el 587.
- **Una sola VM.** Todo corre en una máquina: si se cae, se cae todo. Las dos instancias de forum-service protegen de la caída de un contenedor, no de la máquina.
- **Prometheus y Jaeger sólo por túnel SSH.** No se publican: Prometheus no tiene login y Jaeger muestra datos de los pedidos. Grafana sí se publica, con login (ver *Grafana* en Operación).

**Apagar para ahorrar crédito.** En el portal, **Detener** la VM deja de cobrar el cómputo (el disco sigue costando unos centavos). Al volver a iniciarla, los contenedores arrancan solos.

**Secretos.** El `.env` vive sólo en la VM (`chmod 600`). No se sube a GitHub ni se comparte por el chat del grupo.
