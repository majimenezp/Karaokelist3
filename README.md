# KaraokeList

KaraokeList is a local web app for indexing paired CD+G/MP3 karaoke files and
browsing the catalog by title, artist, and genre. The projector page renders
CD+G in a browser Canvas and plays the matching MP3; silent clients can follow
the same playback state.

[Español](README.es.md)

## Features

**Catalog and playback**
- Indexes paired CD+G/MP3 files and MP4 video karaoke (AVI/WMV/MPG are flagged for conversion).
- Search and browse by title, artist, album, collection, and genre; CDG/Video filter.
- Projector page renders CD+G in a Canvas (or plays video) with audio; fullscreen mode.
- Silent synchronized lyrics view (`/lyrics`) for phones and other clients.
- Song queue with automatic advance and a "next singer" announcement with a configurable wait (0–120 s).
- Admin controls: play next, pause, resume, skip, stop, remove queued songs, clear the party.
- Admin can reorder the queue (move to top, up, down).
- Per-visitor limit of pending requests (HTTP 429 when exceeded); the admin is exempt once the token is entered in `/admin` (the catalog sends it from the same browser session).

**Messages and announcements**
- Song requests with an optional dedication, shown on the projector while the song plays.
- Standalone greetings that scroll in a bottom marquee and expire after 5 minutes.
- Song dedications disappear when the song finishes.
- Admin moderation: delete any greeting or dedication immediately from `/admin`.
- Admin announcements in a top bar on the projector, with optional expiry.
- Default top-bar announcement with the connection URLs (LAN IP and hostname plus port).
- QR code on the projector for the first URL, togglable from `/admin`.

**Operations**
- Single binary, pure-Go SQLite, no external services.
- JSON config file, environment variables, and flags.
- Admin token protects admin actions; errors and panics go to a rotating log file.
- Plain HTTP: use only on a trusted LAN.

## Run from source

Requires Go 1.27.5 or newer. The SQLite driver is pure Go; no C compiler or system
SQLite installation is needed.

```bash
go run . \
  -listen :8080 \
  -library /mnt/data/karaoke \
  -admin-token 'choose-a-local-admin-token'
```

`./karaokelist -version` prints the build version. Release builds set it with
`go build -ldflags "-X main.version=v0.5.0"`.

## Configuration

Settings come from, in increasing priority: built-in defaults, a JSON config
file, the `KARAOKE_LIBRARY` / `KARAOKE_ADMIN_TOKEN` environment variables, and
command-line flags. A flag always overrides the file.

The file is read from `-config <path>`, or from
`<user config dir>/KaraokeList/config.json` if that exists. See
`config.example.json`. Unknown keys are rejected.

| Config key | Flag | Default |
| --- | --- | --- |
| `listen` | `-listen` | `:8080` |
| `library` | `-library` | none (required) |
| `db` | `-db` | `<user config dir>/KaraokeList/catalog.sqlite` |
| `admin_token` | `-admin-token` | generated and printed to stderr |
| `max_pending_requests` | `-max-pending` | `5` (`0` = unlimited) |
| `log_file` | `-log-file` | `<user config dir>/KaraokeList/error.log` |

`max_pending_requests` is the number of songs one visitor name can have queued
or playing at the same time. Another request gets HTTP 429 until one of them
finishes or is skipped. Names are compared without case.

Errors and panics are appended to `log_file` (and to stderr). Clients only see a
generic message; the cause is in the log. The generated admin token is never
written to the log file. The log file rotates at 5 MiB and keeps 3 backups
(`error.log.1` to `error.log.3`).

CSS and JS assets are minified once at startup and served from memory.

Open these routes from a browser on the server or local network:

- `/catalog`: search by title, artist, album, or collection.
- `/artists`: artist index by initial letter (`#` holds numbers and tracks without an identified artist).
- `/genres`: genre index. MP3 files without genre tags appear under “Sin género”.
- `/admin`: index the configured library, control playback, and clear the active
  queue, dedications, and greetings with the admin token. Queued songs have a
  “Quitar” button to remove them from the queue.
- `/greetings`: send standalone greetings and browse recent messages.
- `/projector`: CD+G + MP3 output; enable audio on this page, then use Admin.
- `/lyrics`: silent synchronized view for phones and other clients.

The server generates an admin token at startup if `-admin-token` is omitted and
prints it to stderr. Use an explicit token or `KARAOKE_ADMIN_TOKEN` for
repeatable local configuration. The app serves plain HTTP; use it only on a
trusted LAN until TLS/authentication is added.

## Indexing and metadata

The indexer pairs `.cdg` and `.mp3` files by relative path and filename stem,
case-insensitively. ID3 title, artist, album, and genre tags are preferred when
present. Generic `Track NN` titles and `Unknown` albums are ignored. If tags are
missing, the indexer reads a leading track number and a recognizable
`track - artist - title` filename pattern. It does not infer missing genres or
artists from collection names. Unpaired files are reported and excluded.

A scan replaces the catalog in one SQLite transaction. If a scan fails or finds
no valid pairs, the existing catalog stays intact. Reindexing preserves IDs for
tracks whose CDG paths remain the same; requests retain their original title,
duration, and media paths, so removing or reordering catalog entries cannot
silently change the song attached to a request. Requests whose media files have
actually disappeared are skipped when playback reaches them. Empty CDG files
are reported and excluded.

Visitors choose a display name once per browser and can change it from the
“Cambiar nombre” action; KaraokeList stores it in an HttpOnly cookie. Song
requests and their optional dedications are persisted with the catalog in SQLite.
Standalone greetings have their own table and appear on `/greetings` and in the
projector marquee. The song dedication stays at the top of the projector while
standalone greetings scroll across the bottom. Standalone greetings expire after
5 minutes; song dedications disappear when the song finishes. The projector shows a
top bar with the server URLs (LAN IP and hostname plus port) and admin announcements
(set from `/admin`, optional expiry), and a QR code for the first URL (togglable in
`/admin`). No separate database service is required. The name cookie
identifies that browser, not an IP address; people on the same network can use
separate devices and names.

When a song ends, the server announces the next queued singer and song on the
projector, then starts it automatically. Admin can configure the announcement
wait from 0 to 120 seconds (15 by default), and pause or resume the countdown.

The server caps JSON request bodies at 16 KiB and uses bounded HTTP read/header
timeouts. It omits a write timeout so long-lived Server-Sent Events connections
remain usable; graceful shutdown stops the player clock and closes active HTTP
requests.

## Video karaoke

Besides CDG+MP3 pairs, the indexer picks up `.mp4`, `.avi`, `.wmv`, `.mpg` and
`.mpeg` files as video tracks.

- **Karaoke or not.** A video is "confirmed" when its path contains `karaoke`,
  `con letra`, `instrumental`, `sing along` or `singalong`. The first folder
  under the library root is ignored, because it names a whole collection. Other
  videos are still indexed and shown with a dashed “¿Karaoke?” badge: they may
  be plain music videos.
- **Playable formats.** Browsers play MP4 with H.264/AAC. AVI, WMV and MPG are
  indexed with a “Convertir a MP4” badge and cannot be requested until you
  convert them. Some old MP4 files use MPEG-4 Part 2 video; the projector shows
  an error for those and you can skip them from Admin.
- **Duration** is read from the MP4/AVI header. The server clock drives the
  video like it drives CDG: pause, resume, stop, skip, next and removing songs
  from Admin all act on the projector video.
- **Where it plays.** Only `/projector` shows the video, with sound. `/lyrics`
  says that the song is a video.
- **Catalog.** Cards show a `CDG` (purple) or `VIDEO` (teal) badge. The
  “Todo / CDG / Video” filter and `?kind=video` limit the list.
- **Reindex after converting.** If an `.mp4` sits next to a convertible file with
  the same name, the MP4 wins.

Convert old formats with `scripts/convert-videos.sh [--dry-run]
[--delete-original] <library-dir>` (needs `ffmpeg`). It writes H.264/AAC MP4
files next to the originals. `--delete-original` removes an original only after
the MP4 duration matches within 2 seconds. Then run Index again from Admin.

## Player display

CD+G graphics are 288×192 pixels (3:2). The projector scales the image to the
largest size that fits the viewport without stretching; the fullscreen button
hides controls and uses the available display area. The browser itself may add
black bars on displays with a different aspect ratio.
