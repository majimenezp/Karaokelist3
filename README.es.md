# KaraokeList

[English](README.md)

KaraokeList es una aplicación web local para indexar archivos de karaoke CD+G/MP3
y videos, y para explorar el catálogo por título, artista y género. La página del
proyector dibuja el CD+G en un Canvas del navegador y reproduce el MP3. Los clientes
silenciosos siguen el mismo estado de reproducción.

## Funcionalidades

**Catálogo y reproducción**
- Indexa pares CD+G/MP3 y videos MP4 de karaoke (AVI/WMV/MPG se marcan para convertir).
- Búsqueda y navegación por título, artista, álbum, colección y género; filtro CDG/Video.
- El proyector muestra el CD+G (o el video) con audio; modo pantalla completa.
- Vista de letra silenciosa y sincronizada (`/lyrics`) para teléfonos y otros clientes.
- Cola de canciones con avance automático y anuncio del siguiente cantante, con espera configurable (0–120 s).
- Controles de admin: reproducir siguiente, pausar, reanudar, saltar, detener, quitar canciones de la cola y vaciar la fiesta.
- El admin puede reordenar la cola (al inicio, subir, bajar).
- Límite de pedidos pendientes por visitante (HTTP 429 al superarlo); el admin queda exento una vez que escribe el token en `/admin` (el catálogo lo envía desde la misma sesión del navegador).

**Mensajes y anuncios**
- Pedidos de canciones con dedicatoria opcional, visible en el proyector mientras suena la canción.
- Saludos sueltos que se desplazan en una barra inferior y expiran a los 5 minutos.
- Las dedicatorias desaparecen cuando termina la canción.
- Moderación: el admin puede borrar al instante cualquier saludo o dedicatoria desde `/admin`.
- Anuncios del admin en una barra superior del proyector, con expiración opcional.
- Anuncio por defecto con las URL de conexión (IP de la LAN y hostname con puerto).
- Código QR en el proyector para la primera URL, que se puede ocultar desde `/admin`.

**Operación**
- Un solo binario, SQLite en Go puro, sin servicios externos.
- Archivo de configuración JSON, variables de entorno y flags.
- Un token de admin protege las acciones de administración; los errores y pánicos van a un log con rotación.
- HTTP sin cifrar: úsalo solo en una LAN de confianza.

## Ejecutar desde el código fuente

Requiere Go 1.27.5 o superior. El driver de SQLite es Go puro: no necesita compilador de C ni SQLite instalado.

```bash
go run . \
  -listen :8080 \
  -library /mnt/data/karaoke \
  -admin-token 'elige-un-token-local'
```

Si omites `-admin-token`, el servidor genera uno al arrancar y lo imprime en stderr.

`./karaokelist -version` muestra la versión del binario. Los builds de release la fijan con
`go build -ldflags "-X main.version=v0.5.0"`.

## Configuración

Prioridad de menor a mayor: valores por defecto, archivo JSON, variables de entorno
`KARAOKE_LIBRARY` / `KARAOKE_ADMIN_TOKEN` y flags. Un flag siempre gana. El archivo se
lee de `-config <ruta>` o de `<directorio de config del usuario>/KaraokeList/config.json`
si existe. Mira `config.example.json`. Las claves desconocidas se rechazan.

| Clave | Flag | Valor por defecto |
| --- | --- | --- |
| `listen` | `-listen` | `:8080` |
| `library` | `-library` | ninguno (obligatorio) |
| `db` | `-db` | `<config del usuario>/KaraokeList/catalog.sqlite` |
| `admin_token` | `-admin-token` | se genera y se imprime en stderr |
| `max_pending_requests` | `-max-pending` | `5` (`0` = sin límite) |
| `log_file` | `-log-file` | `<config del usuario>/KaraokeList/error.log` |

## Rutas

- `/catalog`: búsqueda por título, artista, álbum o colección.
- `/artists`: índice de artistas por letra inicial.
- `/genres`: índice de géneros; lo que no tiene etiqueta aparece en “Sin género”.
- `/admin`: indexar la biblioteca, controlar la reproducción, administrar la cola,
  publicar anuncios, moderar mensajes, mostrar u ocultar el QR y vaciar la fiesta.
- `/greetings`: enviar saludos y ver los mensajes recientes.
- `/projector`: salida CD+G/video con audio; habilita el audio en esta página y controla desde Admin.
- `/lyrics`: vista silenciosa sincronizada.

## Mensajes y anuncios

- El visitante elige su nombre una vez por navegador (cookie HttpOnly). La cookie
  identifica al navegador, no a una IP.
- Los saludos sueltos expiran a los 5 minutos. Las dedicatorias duran mientras la
  canción está en cola o sonando.
- Los anuncios del admin y las URL de conexión aparecen en la barra superior del
  proyector. En macOS el hostname se toma del nombre Bonjour (`nombre.local`).
- El QR apunta a la primera URL (la IP de la LAN).

## Video karaoke

Además de los pares CDG+MP3, el indexador reconoce `.mp4`, `.avi`, `.wmv`, `.mpg` y
`.mpeg`. Un video se “confirma” como karaoke si su ruta contiene `karaoke`, `con letra`,
`instrumental`, `sing along` o `singalong`. Los navegadores reproducen MP4 con H.264/AAC;
los demás formatos se indexan con la etiqueta “Convertir a MP4”. Convierte con
`scripts/convert-videos.sh [--dry-run] [--delete-original] <carpeta>` (requiere `ffmpeg`)
y vuelve a indexar desde Admin.

Para el detalle técnico del indexado, los límites del servidor y la pantalla, consulta el
[README en inglés](README.md).
