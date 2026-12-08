# ADR-007: Caché

- **Estado:** Aceptada (implementada y medida el 2026-10-30; revisada y medida de nuevo el 2026-12-07, ver las secciones *Actualización*)
- **Fecha:** 2026-10-19
- **Decisión del enunciado:** D7
- **Reemplaza a:** —

## Contexto

El enunciado (2.7) pide incorporar **caché en al menos un flujo de lectura relevante**, elegido por una **necesidad observable** del sistema y no sólo para cumplir el requisito, con **métricas que muestren su impacto**. Para la presentación final pide además una **medición comparativa antes y después**. La decisión D7 tiene que justificar la información almacenada, la invalidación, la vigencia, el comportamiento ante fallas y los criterios de medición.

**La necesidad.** forum-service es el servicio con más lecturas del sistema ([ADR-002](ADR-002-arquitectura-interna.md), [ADR-012](ADR-012-balanceo-de-carga.md)):

- **El listado de resúmenes aprobados** es la pantalla de entrada del foro: cada estudiante que entra lo pide, y casi siempre las mismas primeras páginas. Cambia sólo cuando el administrador aprueba o elimina un resumen, o cuando alguien califica.
- **El detalle de un resumen** se pide cada vez que alguien abre un resultado de la búsqueda o del listado. Los resúmenes mejor calificados se abren muchas veces, y un resumen aprobado casi no cambia: sólo su promedio de calificaciones.

Las dos lecturas van a MongoDB en cada pedido, y se repiten mucho más de lo que cambian. Es el caso típico en el que una caché ahorra trabajo a la base y baja la latencia. Esa diferencia es la que se tiene que medir (sección 6).

Lo que ya está decidido y este ADR toma como base:

- **[ADR-002](ADR-002-arquitectura-interna.md):** forum-service es por capas, y la caché **envuelve al repositorio** de lectura (*cache-aside*). El service no sabe si la respuesta vino de la caché, y la caché se puede apagar (versión nula) para medir su impacto.
- **[ADR-003](ADR-003-persistencia.md):** la caché es **Memcached**, reutiliza la implementación trabajada en clase (interfaz `Cache` con versión local, Memcached y nula) y **no es fuente de verdad**: si se pierde, todo se vuelve a leer de MongoDB.
- **[ADR-010](ADR-010-resiliencia.md):** cada operación con Memcached tiene un timeout de **100 ms**, y una falla **nunca es un error** para el usuario: se trata como un *cache miss*.
- **[ADR-012](ADR-012-balanceo-de-carga.md):** forum-service corre en **dos instancias**, y lo que tiene que ser igual en las dos no puede vivir en la memoria de una sola. Por eso la caché compartida es Memcached.
- **SPEC:** sólo los resúmenes aprobados aparecen en el foro (RN-24), y un resumen eliminado deja de aparecer en, como máximo, 1 minuto (RN-26).

## Opciones consideradas

**Dónde guardar la caché**

1. **Caché local en la memoria de cada instancia** (la versión local de la clase, o `ccache` de CLASE_3). Es la más rápida, pero con dos instancias cada una tendría su propia copia: al invalidar en una, la otra seguiría mostrando el dato viejo hasta que venza, y un estudiante vería resultados distintos según la instancia que lo atienda.
2. **Dos niveles: local más Memcached.** Suma velocidad, pero tiene el mismo problema de invalidación entre instancias que la opción 1 y complica la medición.
3. **Memcached compartido (elegida).** Las dos instancias ven la misma caché: una invalidación hecha por una vale para las dos. Es el servicio de caché trabajado en clase y corre en un contenedor.
4. **Redis.** Cumpliría la misma función, pero no se trabajó en clase y no necesitamos sus estructuras de datos ni su persistencia.

**Qué implementación usar**

1. **Escribir una caché propia.** No aporta nada sobre lo que ya se hizo en clase.
2. **Reutilizar la caché de clase (`claseCache-2026`) (elegida).** Ya tiene la interfaz `Cache` con tres implementaciones: **Memcached** (la que corre en el sistema), **local** (para desarrollar sin Memcached) y **nula** (no guarda nada, para los tests y para medir "sin caché"). Toma también de CLASE_3 la idea de **degradación elegante**: si Memcached falla, se sigue funcionando sin caché.

**Cómo se invalida**

1. **Sólo por vencimiento (TTL).** Es lo más simple, pero un resumen eliminado seguiría apareciendo hasta que venza su entrada. Para cumplir RN-26 habría que usar vencimientos tan cortos que la caché casi no serviría.
2. **Borrar cada clave afectada.** Funciona para el detalle (hay una clave por resumen), pero un cambio en un resumen afecta a muchas páginas del listado (cada combinación de materia, orden y página), que habría que enumerar una por una.
3. **Vencimiento más invalidación explícita, con una *generación* para el listado (elegida).** El detalle se invalida borrando su clave. El listado se invalida cambiando un número de generación que forma parte de sus claves: todas las páginas viejas quedan sin uso de una sola vez. El vencimiento queda como red de seguridad si una invalidación falla.

## Decisión

### 1. Qué se guarda

| Lectura | Se cachea | Por qué |
|---|---|---|
| **Detalle de un resumen aprobado** (`GET /summaries/{id}`) | Sí | Se pide muchas veces y casi no cambia. |
| **Páginas del listado de aprobados** (`GET /summaries`, por materia, orden y página) | Sí | Es la pantalla de entrada del foro; casi todos piden las mismas primeras páginas. |
| Búsqueda por texto (`GET /summaries/search`) | No | La resuelve Solr ([ADR-006](ADR-006-busqueda.md)), que ya está hecho para eso. Las combinaciones de texto libre casi no se repiten, así que el porcentaje de aciertos sería bajo. |
| Publicaciones pendientes (moderación) y "mis publicaciones" | No | Las usan pocas personas, dependen de quién pregunta y tienen que verse al día para moderar. |
| Calificación propia de un estudiante | No | Es un dato por usuario y cambia con cada calificación. |
| Archivo PDF | No | Lo sirve MinIO. Guardar binarios de hasta 10 MB en Memcached ocuparía casi toda su memoria. |

**Lo que se guarda es la respuesta ya armada** (el JSON del detalle o de la página), no los documentos crudos de MongoDB. Así un acierto evita también el trabajo de armar la respuesta. **Sólo se guardan resúmenes aprobados:** el envoltorio de caché nunca guarda un resumen en otro estado, así un pendiente o rechazado no puede filtrarse por la caché.

### 2. Cómo se usa: *cache-aside*

```mermaid
sequenceDiagram
    participant S as service
    participant C as envoltorio de caché
    participant M as Memcached
    participant R as repository (MongoDB)
    S->>C: Detalle(id)
    C->>M: Get(clave) [100 ms]
    alt acierto
        M-->>C: respuesta guardada
        C-->>S: respuesta
    else fallo o Memcached no responde
        C->>R: Detalle(id)
        R-->>C: resumen
        C->>M: Set(clave, respuesta, TTL) [100 ms, sin esperar el error]
        C-->>S: respuesta
    end
```

- El envoltorio de caché implementa la misma interfaz que el repositorio de lectura (ADR-002) y recibe una `Cache` de la clase. En el arranque se elige cuál: Memcached en `docker compose`, nula en los tests unitarios y para medir sin caché, local para desarrollar sin contenedores.
- Si la escritura en la caché falla, se ignora: el usuario ya tiene su respuesta.

### 3. Claves

| Lectura | Clave |
|---|---|
| Detalle | `forum:v1:summary:{id}` |
| Generación del listado | `forum:v1:list:gen` |
| Página del listado | `forum:v1:list:{gen}:{subject}:{sort}:{page}:{size}` |

- **`v1`** es la versión del formato de la respuesta guardada. Si cambia el formato, se pasa a `v2` y las entradas viejas dejan de leerse solas, sin tener que vaciar Memcached.
- **`{gen}`** es la generación actual del listado: para leer una página, primero se lee `forum:v1:list:gen` y con ese valor se arma la clave. Si la generación no está en Memcached (porque venció o porque Memcached se reinició), se crea una nueva.
- La materia se normaliza (minúsculas, sin espacios extra) y se codifica para que la clave no tenga caracteres que Memcached no acepta y no supere los 250 bytes.

### 4. Vigencia e invalidación

**Vigencia (TTL):**

| Entrada | TTL | Por qué |
|---|---|---|
| Detalle | **10 minutos** | Casi no cambia y se invalida explícitamente. El TTL sólo acota el daño si una invalidación falla. |
| Páginas del listado | **60 segundos** | Si una invalidación falla, un resumen eliminado deja de verse en el listado en 1 minuto como máximo, el mismo plazo de RN-26. |
| Generación del listado | **24 horas** | Sólo cambia al invalidar. Si se pierde, se crea una nueva y todas las páginas se vuelven a leer. |

**Invalidación.** Las escrituras del foro pasan por el envoltorio de caché camino al repositorio. **Después** de que MongoDB confirma el cambio, el envoltorio invalida:

| Escritura | Detalle | Listado |
|---|---|---|
| **Aprobar** una publicación | — (un pendiente nunca está en la caché) | Nueva generación: el resumen tiene que aparecer en el listado. |
| **Rechazar** una publicación | — | — (un rechazado nunca estuvo en el listado). |
| **Eliminar** una publicación | Se borra `forum:v1:summary:{id}` | Nueva generación. |
| **Calificar** un resumen | Se borra `forum:v1:summary:{id}` | Nueva generación: cambian el promedio que muestra la tarjeta y el orden por calificación. |

- **Nueva generación** quiere decir guardar en `forum:v1:list:gen` un valor nuevo y único (por ejemplo, la hora en nanosegundos más un número aleatorio). No se usa "leer y sumar uno", porque si dos instancias invalidan a la vez podrían escribir el mismo número; con un valor único, cualquiera de las dos escrituras deja la generación anterior sin uso, que es lo único que importa.
- Las páginas de generaciones viejas no se borran: quedan sin uso y vencen solas a los 60 s, o Memcached las descarta cuando necesita memoria.
- Se invalida **después** de escribir en MongoDB y no antes: si se invalidara antes, un pedido concurrente podría volver a guardar el dato viejo entre la invalidación y la escritura.
- Calificar invalida todo el listado aunque sólo cambie un resumen. Se acepta porque las calificaciones son mucho menos frecuentes que las lecturas; si la medición muestra que el porcentaje de aciertos cae mucho por esto, se puede invalidar sólo el detalle y dejar que el listado venza por TTL.

### 5. Comportamiento ante fallas

| Falla | Qué pasa | Qué ve el usuario |
|---|---|---|
| **Memcached caído o lento** | Cada operación tiene un timeout de **100 ms** (ADR-010). Cualquier error o timeout al leer se trata como un *cache miss* y se lee de MongoDB. Los errores al guardar se ignoran. | El foro funciona igual, sin errores, con la latencia de MongoDB. Es la **degradación elegante** de CLASE_3. |
| **Memcached caído durante un rato largo** | Cada pedido pierde hasta 100 ms esperando a Memcached antes de ir a MongoDB. Se acepta para el volumen del foro. | El foro está más lento. |
| **Falla la invalidación** (Memcached no responde justo después de una escritura) | El cambio ya está en MongoDB. La entrada vieja sigue hasta su TTL. | Hasta 60 s de dato viejo en el listado y hasta 10 min en el detalle. El caso delicado es **eliminar**: para no seguir mostrando el detalle de un resumen eliminado (RN-24), esa invalidación se reintenta en segundo plano hasta 3 veces en los segundos siguientes y, si igual falla, queda un log `ERROR` con el `id`. Aun en ese caso, el PDF no se entrega: la descarga siempre verifica el estado en MongoDB (ADR-003). |
| **Memcached se reinicia** (se pierde todo) | La caché arranca vacía y se llena con los pedidos siguientes. Como no es fuente de verdad, no se pierde nada. | Unos segundos de más latencia. |
| **Carrera entre una lectura y una escritura** | Un pedido lee de MongoDB justo antes de una escritura y guarda la versión vieja justo después de la invalidación. | El dato viejo dura, como mucho, el TTL de la entrada. Se acepta (consistencia eventual, ADR-003). |

En ningún caso una falla de Memcached se convierte en un error `5xx` del foro. Si Memcached está caído, la alerta de errores del [ADR-011](ADR-011-observabilidad.md) no salta; lo que se ve es la caída del porcentaje de aciertos y la suba de la latencia.

### 6. Criterios de medición

**Métricas** (en el tablero del [ADR-011](ADR-011-observabilidad.md), separadas por `instance` según el [ADR-012](ADR-012-balanceo-de-carga.md)):

| Métrica | Para qué |
|---|---|
| Aciertos y fallos por operación (`detalle`, `listado`) | **Porcentaje de aciertos** (*hit ratio*) = aciertos / (aciertos + fallos). Muestra si la caché se está usando de verdad. |
| Errores y timeouts de Memcached | Detectar que Memcached está caído aunque el usuario no vea errores. |
| Invalidaciones por tipo de escritura | Ver cuánto pesan las calificaciones en las invalidaciones del listado. |
| Latencia p50 y p95 de `GET /summaries` y `GET /summaries/{id}` | El impacto que percibe el usuario. |
| Operaciones de lectura sobre MongoDB por segundo | El trabajo que la caché le ahorra a la base. |

**Medición antes y después.** Con la prueba de carga de k6 ([ADR-013](ADR-013-capacidad-y-costos.md)), un escenario de lectura del foro: muchos pedidos al listado (primeras páginas, con y sin filtro por materia) y al detalle de los resúmenes más vistos, con algunas calificaciones y moderaciones intercaladas para que haya invalidaciones. Se corre **dos veces con los mismos datos y la misma carga**:

1. **Sin caché:** forum-service arrancado con la caché nula.
2. **Con caché:** forum-service con Memcached.

Se comparan el throughput, la latencia p50 y p95, los errores y las lecturas sobre MongoDB, y se registra el porcentaje de aciertos de la segunda corrida. Los resultados van a `tests/load/RESULTADOS.md`, junto a los del ADR-013.

**Qué se espera ver:** un porcentaje de aciertos alto en el listado y en el detalle (del orden del 80 % o más en el escenario de prueba), una latencia p95 menor que sin caché y menos lecturas sobre MongoDB. Si la caché no mejora la latencia o el porcentaje de aciertos es bajo, se revisan las claves y los TTL, y se registra en este ADR.

## Consecuencias

**Positivas**

- Las lecturas más frecuentes del foro dejan de ir a MongoDB en cada pedido, y la base queda libre para las escrituras.
- Las dos instancias de forum-service comparten la caché: una invalidación vale para las dos y nadie ve datos distintos según la instancia que lo atienda.
- La invalidación por generación borra todas las páginas del listado de una vez, sin enumerarlas.
- Una caída de Memcached nunca es un error para el usuario, y se puede demostrar con `docker compose stop memcached` ([ADR-010](ADR-010-resiliencia.md)).
- Al reutilizar la caché de clase con su versión nula, se puede medir el antes y el después cambiando sólo la configuración del arranque.

**Negativas / limitaciones aceptadas**

- La caché es eventualmente consistente: por una invalidación fallida o una carrera entre lectura y escritura, el listado puede mostrar datos de hasta 60 s y el detalle de hasta 10 min.
- Calificar invalida todo el listado, aunque sólo haya cambiado un resumen.
- Con Memcached caído, cada pedido del foro pierde hasta 100 ms esperando el timeout.
- Leer una página del listado necesita dos operaciones en Memcached (la generación y la página).
- Hay un componente más para operar y observar.

**A validar al implementar forum-service**

- Hacer la medición antes y después con k6 y registrar los resultados.
- Confirmar con esa medición que 10 min para el detalle y 60 s para el listado son buenos valores, y que invalidar el listado al calificar no baja demasiado el porcentaje de aciertos.
- Demostrar la caída de Memcached: el foro responde sin errores, con más latencia, y el porcentaje de aciertos cae a cero en el tablero.
- Verificar que un resumen eliminado deja de verse en el listado y en el detalle en cuanto se elimina.

## Actualización (2026-10-30): implementación y medición

La caché quedó implementada en forum-service: la caché de clase copiada en `internal/cache` (Memcached, local y nula, elegida con `CACHE_PROVIDER`) y el envoltorio *cache-aside* en `internal/cached`. Se mantiene todo lo decidido (qué se guarda, claves con versión y generación, TTL, timeout de 100 ms, comportamiento ante fallas), con estos cambios:

### 1. Calificar borra sólo el detalle

**Antes:** calificar borraba el detalle y cambiaba la generación del listado (punto 4).

**Ahora:** calificar borra sólo el detalle. El listado vence solo, en 60 s como máximo.

**Por qué:** la primera medición, con calificaciones intercaladas, dio **28 % a 33 % de aciertos en el listado**: cada calificación cambiaba la generación y las páginas casi no se reusaban. Era el riesgo que este ADR ya preveía (punto 4). Además, invalidar el listado casi no cambiaba lo que se ve: el **orden** por calificación sale de Solr, que recibe las calificaciones recién en la reconciliación, hasta 5 min después ([ADR-006](ADR-006-busqueda.md), actualización, punto 3). Lo único que se demora es el promedio que muestra la tarjeta del listado, hasta 60 s; el detalle lo muestra enseguida.

### 2. El indexador vuelve a invalidar el listado

El listado sale de Solr, que se pone al día unos segundos después de MongoDB. Si alguien pedía el listado justo después de una aprobación, la página que se guardaba todavía no tenía el resumen nuevo, y quedaba así los 60 s del TTL. Por eso, además de la invalidación al aprobar, el indexador cambia la generación cuando una sincronización agregó o sacó resúmenes, 5 s después (el `commitWithin` de Solr). Medido: un aprobado aparece en el listado cacheado en **7 a 10 s**.

### 3. Detalles de la implementación

- **Lo que se guarda** es el resumen ya leído de MongoDB (en JSON), **sin el outbox ni el mail del autor**, y no el JSON de la respuesta HTTP: el envoltorio está en la capa del repositorio (ADR-002), donde la respuesta todavía no existe.
- **Un solo timeout por pedido:** si Memcached no respondió al leer, no se intenta guardar. Así cada pedido pierde como mucho 100 ms (con la caché caída, el detalle tarda unos 130 ms en vez de 240 ms).
- **Las métricas** de la sección 6 salen como `forum_cache_requests_total{operation, result}` (`hit`, `miss` y `error`, que incluye los timeouts) y `forum_cache_invalidations_total{write, result}`, registradas en el registro de Prometheus para el tablero del [ADR-011](ADR-011-observabilidad.md). Además, cada minuto queda en los logs un resumen con los aciertos, fallos, errores y el porcentaje de aciertos de cada operación.

### Medición

Detalle completo en [`tests/load/RESULTADOS.md`](../../tests/load/RESULTADOS.md). La misma carga de lectura con 50 usuarios virtuales, sobre el sistema completo en una notebook:

| Métrica | Sin caché | Con Memcached |
|---|---|---|
| Pedidos por segundo | 171,5 | **604,6** (× 3,5) |
| Listado: p50 / p95 | 256 ms / 762 ms | **50 ms / 236 ms** |
| Detalle: p50 / p95 | 62 ms / 357 ms | **26 ms / 128 ms** |
| Aciertos (listado / detalle) | — | **91,6 % / 90,2 %** |
| Lecturas de MongoDB por pedido | 10,1 | **0,9** |
| Errores | 0 % | 0 % |

Se cumple lo esperado (punto 6): aciertos por encima del 80 %, p95 menor y muchas menos lecturas de MongoDB. Los TTL de 10 min y 60 s quedan como estaban.

### Validación

| Prueba | Resultado |
|---|---|
| Resumen eliminado con el detalle y el listado en la caché | Deja de verse enseguida (`404` en el detalle, fuera del listado) |
| `docker compose stop memcached` | El foro responde sin errores, con más latencia; en los logs aparecen los errores de la caché |
| Memcached vuelve | La caché se vuelve a llenar sola, sin reiniciar forum-service |
| Tests | Unitarios del envoltorio (aciertos, sólo aprobados, invalidación, eliminado que no se sigue viendo, caché caída y colgada, reintento al eliminar) y de integración contra Memcached real |

## Actualización (2026-12-07): qué se guarda, vigencia con datos y promedio atómico

En la defensa se cuestionaron tres cosas: **por qué se guardaba el documento entero**, **de dónde salían los 10 minutos** del detalle y por qué está hecha así la caché. Esta sección responde cada una, con mediciones nuevas.

### 1. Se guarda sólo lo que se muestra

**Antes:** el detalle y cada ítem del listado se guardaban como el documento de MongoDB, quitándole sólo el outbox y el mail. Quedaban en Memcached el id de usuario del autor, la clave del PDF en MinIO, las claves normalizadas, quién moderó y cuándo, etc. Además, el detalle cacheado se usaba también para **decidir**: la descarga del PDF y la calificación (¿es el autor?) leían de la caché. Eso contradecía el punto 5 de este ADR ("la descarga siempre verifica el estado en MongoDB").

**Ahora:**

- La caché guarda una **vista** (`model.SummaryView`) con exactamente los campos de la respuesta (`documentDTO`): título, descripción, materia, etiquetas, estado, origen, nombre del autor, promedio y cantidad de calificaciones, tipo y tamaño del PDF, fechas. Los dos campos de autor que se agregan (`authorExternalId`, `authorConsumer`) son los que `/v1` necesita para mostrarle el id externo sólo a la API key que registró el documento (ADR-014).
- **La caché sólo sirve para mostrar.** Descargar, calificar, moderar y eliminar leen siempre de MongoDB (`Repository.Get` ya no pasa por la caché; el detalle que se muestra pasa por `Repository.Detail`). Así ningún permiso se decide con un dato que puede tener minutos de atraso.
- Las claves pasan de `forum:v1:` a **`forum:v2:`**: cambió el formato guardado, así que las entradas viejas dejan de leerse solas (punto 3).

**Por qué en el repositorio y no el JSON HTTP:** el envoltorio sigue en la capa del repositorio (ADR-002), así el service no sabe si la respuesta vino de la caché y se puede apagar con la caché nula para medir. Lo que cambió es *qué* guarda: la vista tiene los mismos campos que la respuesta, y un test verifica que el detalle armado desde la caché es igual al armado desde MongoDB.

| Entrada | Antes (v1) | Ahora (v2) | Cambio |
|---|---|---|---|
| Detalle de un resumen | 831 B | **414 B** | − 50 % |
| Página del listado (20 resúmenes, la más grande) | 14.853 B | **7.014 B** | − 53 % |

### 2. Por qué cache-aside, por qué Memcached y por qué se invalida en esas escrituras

- **Cache-aside** (leer de la caché; si no está, leer de MongoDB y guardar): la caché nunca es fuente de verdad y, si se cae, el foro sigue leyendo de MongoDB sin errores. Las alternativas (*write-through*, guardar en la caché en cada escritura) acoplan las escrituras a Memcached: una escritura fallaría o quedaría a medias si Memcached no responde, y se guardarían en la caché resúmenes que nadie lee.
- **Memcached** y no una caché en memoria: forum-service corre en **dos instancias** (ADR-012). Con una caché local, una invalidación hecha por una instancia no le llega a la otra, y un estudiante vería un resumen eliminado según qué instancia lo atienda. Memcached es compartido, es la caché trabajada en clase, y no necesitamos las estructuras ni la persistencia de Redis.
- **Se invalida al aprobar, eliminar y calificar** porque son las únicas escrituras que cambian algo que se ve en el detalle o en el listado de aprobados:
  - *Aprobar:* un resumen nuevo tiene que aparecer en el listado → nueva generación del listado (el detalle de un pendiente nunca está en la caché).
  - *Eliminar:* tiene que dejar de verse ya (RN-24, RN-26) → se borra el detalle (con reintentos) y nueva generación del listado.
  - *Calificar:* cambia el promedio que muestra el detalle → se borra el detalle. El listado no se invalida (actualización del 2026-10-30): su orden sale de Solr y el promedio de la tarjeta se pone al día en ≤ 60 s.
  - *Rechazar* y *publicar* no tocan nada que esté en la caché: un pendiente o rechazado nunca se guarda.

### 3. Vigencia (TTL) justificada con datos

La vigencia ahora se configura sin recompilar (`FORUM_CACHE_DETAIL_TTL` y `FORUM_CACHE_LIST_TTL` en el `.env`), y se midió la misma carga con dos valores:

| Medición (misma carga, 50 usuarios, caché vacía al empezar) | Detalle 10 min / listado 60 s | Detalle 1 min / listado 15 s |
|---|---|---|
| Aciertos del detalle | 90,6 % | 90,6 % |
| Aciertos del listado | 91,0 % | 91,5 % |
| p95 detalle / listado | 95 ms / 181 ms | 100 ms / 190 ms |
| Entradas del listado en Memcached al terminar | 726 | 105 |

**Lo que muestra:** con esta carga (unos 800 pedidos por segundo), los fallos **no los causa el vencimiento sino las invalidaciones**: cada calificación borra un detalle y cada aprobación cambia la generación del listado. Con tanto tráfico, cualquier entrada se vuelve a pedir mucho antes de vencer. O sea: **la correctitud no depende del TTL** (los cambios se ven por la invalidación explícita) y el TTL es sólo la red de seguridad si una invalidación falla.

**Con el tráfico real el TTL sí importa.** El ADR-013 estima unas pocas lecturas del foro por segundo en el pico, no 800. Para una entrada que se pide λ veces por segundo, sin invalidaciones, el porcentaje de aciertos es aproximadamente λT / (1 + λT) (en cada ventana de T segundos, el primer pedido falla y los demás aciertan):

| Resumen | Pedidos por segundo (λ) | TTL 1 min | TTL 5 min | TTL 10 min |
|---|---|---|---|---|
| De los más vistos | 0,25 | 94 % | 99 % | 99 % |
| De los menos vistos | 0,02 | 55 % | 86 % | 92 % |

**Decisión:**

- **Detalle: de 10 a 5 minutos.** Si una invalidación falla, el dato viejo dura la mitad, y los resúmenes menos vistos pierden unos 6 puntos de aciertos (92 % → 86 %); los más vistos, nada. Un detalle viejo sólo puede mostrar un promedio desactualizado: eliminar se reintenta y deja un `ERROR` si no puede, y descargar y calificar leen de MongoDB (punto 1).
- **Listado: queda en 60 s.** Es el plazo de RN-26: si falla la invalidación al eliminar, el resumen deja de verse en el listado en 1 minuto como máximo. Bajarlo a 15 s no mejoró nada medible con carga alta y con tráfico real bajaría los aciertos de las páginas por materia, que se piden menos.

### 4. Promedio de calificaciones atómico (deuda del ADR-004 y del §8 de ARCHITECTURE)

**Antes:** calificar guardaba el puntaje, **leía todas** las calificaciones del resumen para calcular el promedio y **escribía** el promedio entero. Si dos estudiantes calificaban a la vez, el que escribía último podía haber leído antes que se guardara la calificación del otro, y el promedio quedaba sin ella hasta la siguiente calificación.

**Ahora,** en dos operaciones atómicas sobre un documento cada una:

1. Se guarda el puntaje del estudiante **y se lee el anterior** en la misma operación (`findOneAndUpdate` con *upsert*, devolviendo el documento anterior).
2. Se suma la diferencia al resumen en **una sola actualización** (con *pipeline*): `rating.sum += puntaje − anterior`, `rating.count += 1` si es la primera vez, y `rating.average = sum / count` en esa misma actualización.

Dos calificaciones simultáneas suman cada una lo suyo y no se pisan. Los resúmenes calificados antes de este cambio no tienen `rating.sum`: se calcula del promedio y la cantidad la primera vez que se los califica.

**Medido:** un test de integración lanza **200 calificaciones simultáneas** y después 10 cambios de puntaje simultáneos, y verifica cantidad, suma y promedio exactos. Con el código anterior falló **1 de cada 20 corridas** (promedio 3,08 en vez de 3,10); con el nuevo pasó **20 de 20**.

**Límite que queda:** las dos operaciones no están en una transacción. Si forum-service se cae justo entre las dos, la calificación queda guardada pero el promedio no la incluye. Se acepta: hace falta que se caiga en esos milisegundos, la calificación no se pierde y el promedio se puede recalcular desde `ratings`.

### 5. Medición antes y después

`tests/load/forum-read.js`, la misma carga de la actualización anterior (50 usuarios virtuales, 55 % listado, 42 % detalle, 3 % calificar, algunas aprobaciones), sobre el sistema completo en una notebook, con Memcached vacío al empezar cada corrida. Detalle en [`tests/load/RESULTADOS.md`](../../tests/load/RESULTADOS.md).

| Métrica | Antes (`main`, v1) | Después (v2) |
|---|---|---|
| Pedidos por segundo | 756 | **819** |
| Detalle: p50 / p95 | 23 ms / 100 ms | **22 ms / 95 ms** |
| Listado: p50 / p95 | 38 ms / 198 ms | **35 ms / 181 ms** |
| Aciertos (detalle / listado) | 90,3 % / 91,3 % | **90,6 % / 91,0 %** |
| Tamaño del detalle en Memcached | 831 B | **414 B** |
| Lecturas de MongoDB por pedido | 0,09 | 0,12 |
| Errores | 0 % | 0 % |

- **Aciertos iguales, la mitad de memoria por entrada** y latencia igual o un poco mejor (hay menos JSON para codificar y decodificar en cada acierto). Con la misma memoria de Memcached (64 MB) entran el doble de resúmenes.
- **Las lecturas de MongoDB suben un poco a propósito:** calificar ahora lee el resumen de MongoDB y no de la caché (3 % de los pedidos), porque tiene que saber quién es el autor (RN-29). Es el precio de no decidir nada con datos de la caché.

### Cómo explicarlo en la defensa

1. **Qué se cachea:** sólo lo que se muestra del detalle y de las páginas del listado de aprobados, no el documento. Lo que decide (descargar, calificar, moderar, eliminar) siempre lee de MongoDB.
2. **Por qué así:** el listado y el detalle se leen cientos de veces más de lo que cambian; con caché, 9 de cada 10 lecturas no van a MongoDB (y en la medición sin caché del 2026-10-30, el throughput era 3,5 veces menor).
3. **Cómo se mantiene al día:** invalidación explícita después de aprobar, eliminar y calificar; el TTL es la red de seguridad. Lo mostramos midiendo: con TTL de 1 minuto o de 10, los aciertos son los mismos.
4. **Por qué 5 min y 60 s:** 60 s es el plazo de RN-26 para un eliminado; 5 min acota el promedio viejo si falla una invalidación sin perder aciertos en los resúmenes más vistos (tabla del punto 3).
