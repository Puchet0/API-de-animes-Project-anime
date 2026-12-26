# API de Animes — Project Anime (puchflix-go)

**Creado por Puchet** ([@Puchet0](https://github.com/Puchet0)). Licencia MIT (ver `LICENSE`).
Guía completa de funcionamiento y configuración para otra persona: [`GUIA.md`](GUIA.md).

Backend en **Go** que expone catálogo, animes de temporada y episodios de **AnimeAV1**, **JKAnime** y **TioAnime**, con metadatos de **AniList**, y un indexador **Torznab** para Prowlarr/Sonarr con descargas reales mediante **aria2** (sin torrents).

Sin dependencias de runtime: un solo binario estático (solo `net/http`, `encoding/xml`, `regexp` + `goquery` para HTML).

## Probarlo

```bash
go build -o bin/puchflix-go .
ADDR=:8090 ./bin/puchflix-go
curl http://localhost:8090/health
```

Requiere Go 1.25+ (probado con 1.27.5). Para las descargas con Sonarr, ver [`GUIA.md`](GUIA.md) (`.env`, aria2 y cliente qBittorrent-shim).

## Docker

```bash
cp .env.example .env        # editá IPs, API_KEYS, ARIA2_*, QB_PASSWORD, etc.
docker compose up -d --build
curl http://localhost:8090/health
docker compose logs -f puchflix-go
```

- `Dockerfile` multi-stage (`golang:1.27-alpine` → `alpine:3.22` con **ffmpeg** y certificados): binario estático, `ADDR=:8090`, healthcheck en `/health`.
- `docker-compose.yml`: servicio `puchflix-go`, puerto `${PORT:-8090}:8090`, `env_file: .env` (las variables se pasan en runtime; **`.env` no entra en la imagen** por `.dockerignore`).
- No necesita volúmenes: el contenedor solo habla con aria2 por JSON-RPC (las carpetas `ARIA2_DIR`/`SONARR_ARIA2_DIR` son las de aria2 y Sonarr, no las de este contenedor).
- `PUBLIC_BASE_URL` tiene que ser una URL alcanzable **desde aria2** (IP del host, no `localhost`). `FFMPEG_PATH` se fuerza a `/usr/bin/ffmpeg` dentro del contenedor.
- Para Sonarr, apuntá el indexer y el cliente qBittorrent a `http://<IP-DEL-HOST>:8090`.

## Endpoints

| Método | Ruta | Descripción |
|---|---|---|
| GET | `/health` | estado |
| GET | `/api/v1/season` (alias `/api/v1/home/current-season`) | animes de la temporada actual (AniList, sin hentai) |
| GET | `/api/v1/home/recent-episodes?hours=72` | episodios emitidos en las últimas N horas (1-168, AniList AiringSchedule) |
| GET | `/api/v1/search?q=frieren[&source=animeav1\|jkanime\|tioanime]` | búsqueda: AniList por defecto (fallback a scrapers); con `source` consulta directo al scraper |
| GET | `/api/v1/anime?title=...[&malId=][&synonyms=romaji,otro]` | ficha + episodios mergeados de los 3 proveedores (`sources`, `episodes[]` con `provider` y `url`) |
| GET | `/api/v1/anime?url=https://animeav1.com/media/sousou-no-frieren` | ficha de un solo proveedor |
| POST | `/api/v1/anime/multi-url` `{"urls":[{"provider":"animeav1","url":"..."},...]}` (o GET `?urls=u1,u2`) | fusiona fichas de URLs explícitas de varios proveedores |
| GET | `/api/v1/episode?title=...[&animeUrl=...][&malId=][&episode=1][&includeMega=true][&excludeServers=mp4upload,voe]` | servidores `sub`, `dub` y descargas mergeados; Mega excluido salvo `includeMega=true` |
| GET | `/api/v1/stream?embed=https://www.mp4upload.com/embed-<id>.html` | resuelve el embed de mp4upload a su `.mp4` y lo proxea (soporta `Range`) |
| GET | `/api/v1/catalog/stats` · DELETE `/api/v1/catalog/cache` | tamaño / limpieza de la caché en memoria |
| GET | `/torznab/api?t=caps` | caps Torznab (category 5070 TV/Anime) |
| GET | `/torznab/api?t=tvsearch&q=frieren&ep=1` | releases para Sonarr/Prowlarr (`S01E01 [provider] [server]`) |

Variables: `ADDR` (default `:8090`) y `API_KEYS` (lista separada por comas; si está seteada se exige `?apiKey=`/`X-API-Key`/`apikey` en todo menos `/health` y `/api/v1/stream`).

Ejemplos:

```bash
curl "http://localhost:8090/api/v1/season"
curl "http://localhost:8090/api/v1/search?q=frieren"
curl "http://localhost:8090/api/v1/anime?title=Sousou%20no%20Frieren&malId=52991"
curl "http://localhost:8090/api/v1/episode?animeUrl=https%3A%2F%2Fanimeav1.com%2Fmedia%2Fsousou-no-frieren&episode=1&title=Sousou%20no%20Frieren"
curl -r 0-1023 "http://localhost:8090/api/v1/stream?embed=https%3A%2F%2Fwww.mp4upload.com%2Fembed-fe3gl2v0qmjo.html"
curl "http://localhost:8090/torznab/api?t=tvsearch&q=frieren&ep=1"
```

Respuestas JSON: `{"success": true, "data": ...}`; errores `{"success": false, "error": "..."}`. Caché en memoria: season 30m, search 10m, anime 1h, episode 15m.

## Prowlarr / Sonarr

1. Prowlarr → Indexers → Add → **Torznab** → URL `http://<host>:8090/torznab/api`, API Path `/torznab/api` (o URL completa), API key = `API_KEYS` del `.env`, categoría `5070`.
2. Sonarr → Settings → Indexers → Add → **Torznab**:
   - URL base `http://<host>:8090/torznab`, API Path `/api`, API key = `API_KEYS`
   - Categories `5070`, Anime Categories `5070`, **Anime Standard Format Search** ✔
   - **Download Client** = `Puchflix-Go (aria2)` (si se deja vacío Sonarr usa el cliente de mayor prioridad)
3. Sonarr → Settings → Download Clients → Add → **qBittorrent**:
   - Host `<IP-DE-ESTE-HOST>` (la máquina donde corre el Go), Port `8090`, URL Base vacío, usuario/contraseña = `QB_USERNAME`/`QB_PASSWORD` del `.env`, categoría TV `tv-sonarr`.
   - Este "qBittorrent" es el shim de `internal/sonarr/qbit.go`: acepta la API WebUI v2 y por detrás **descarga con aria2**.

### Cómo descarga Sonarr sin torrents

- El indexador Torznab devuelve por cada episodio un release por servidor habilitado (`DOWNLOAD_SERVERS`), con `[1080p]` y el tamaño estimado, en orden de preferencia (`PREFERRED_SERVER` = `mediafire` primero).
- El `link` de cada release es un **.torrent envoltorio** (`/sonarr/torrent/<token>.torrent`, firmado con HMAC). Sonarr lo baja, lo manda al cliente y su cola lo muestra como cualquier torrent.
- El shim qBittorrent lee la metadata `x-puchflix` del torrent y llama a `aria2.addUri` con `http://<host>:8090/api/v1/dl?t=<token>`, `out=<archivo>` y `dir=ARIA2_DIR`.
- `/api/v1/dl` resuelve el servidor real (MP4Upload embed→mp4, Mediafire, Mixdrop con JS unpack, YourUpload; JKPlayer vía ffmpeg HLS→MP4) y **proxea los bytes con el nombre correcto** (`Psyren S01E09 [1080p].mp4`), para que Sonarr lo importe por nombre.
- El progreso/estado que devuelve el shim viene de `aria2.tellStatus`: Sonarr lo muestra como descarga torrent normal, pero el flujo real es aria2 (visible en `GET /api/v1/aria2/status` y en `GET /api/v2/torrents/info`).
- **Import automático y borrado del original**: al terminar, el shim reporta `state: pausedUP` y `ratio_limit: 0` → Sonarr entiende que el torrent cumplió su seed limit (`CanMoveFiles/CanBeRemoved=true`), **mueve** el archivo de la carpeta de descarga a la carpeta de la serie (`<biblioteca-anime>/<Serie>/Season 1/<Serie> - S01E01 - ....mp4`), borra el original y pide eliminar el torrent al cliente. Verificado con DAN DA DAN S01E01: import en ~2 s y la carpeta de descarga quedó vacía.
- **Ojo con los dos paths**: `ARIA2_DIR` es la ruta **dentro de aria2** (se pasa en `addUri`, p. ej. `/downloads/aria2`), y `SONARR_ARIA2_DIR` es la misma carpeta **como la ve Sonarr** (`content_path`, p. ej. `/ruta/visible/por-sonarr/aria2`). Si no coinciden con los mounts de cada contenedor, Sonarr dice `Import failed, path does not exist`.

### Variables de `.env`

| Variable | Default | Uso |
|---|---|---|
| `PROVIDERS` | `animeav1,jkanime,tioanime` | sitios activos (activar/desactivar) |
| `DOWNLOAD_SERVERS` | `mediafire,mixdrop,mp4upload,yourupload,jkplayer` | servidores habilitados, en orden (solo los que pasaron la prueba) |
| `PREFERRED_SERVER` | `mediafire` | prioridad principal para releases |
| `INCLUDE_MEGA` | `false` | incluir Mega en la API |
| `FFMPEG_PATH` | — | binario ffmpeg (necesario para JKPlayer HLS) |
| `ARIA2_RPC_URL` | — | JSON-RPC de aria2 (`http://<IP-DEL-SERVIDOR-ARIA2>:6800/jsonrpc`) |
| `ARIA2_RPC_SECRET` | — | `--rpc-secret` de aria2 |
| `ARIA2_DIR` | `/downloads/aria2` | carpeta destino tal como la ve aria2 (opción `dir` de addUri) |
| `SONARR_ARIA2_DIR` | = `ARIA2_DIR` | esa misma carpeta tal como la ve Sonarr (`content_path`/`save_path`) |
| `QB_USERNAME` / `QB_PASSWORD` | `sonarr` / `cambia-esta-clave` | credenciales del shim qBittorrent (poné una contraseña propia) |
| `PUBLIC_BASE_URL` | — | URL pública de este server (para los links que usa aria2) |
| `API_KEYS` | — | si está, exige `?apiKey=`/`X-API-Key`/`apikey` |

Notas: el shim guarda la cola en memoria (si se reinicia, Sonarr marca los ítems viejos y los re-graba). `torrents/delete` no borra el archivo en la VM de aria2 (descarga en curso sí se detiene). Con `q=PSYREN&ep=9` el Tamaño del release es estimado (350 MB) para que Sonarr no lo rechace por "menor al mínimo".

## Créditos y licencia

- **Autor:** Puchet · GitHub [@Puchet0](https://github.com/Puchet0)
- **Licencia:** MIT — ver [`LICENSE`](LICENSE).
- Los proveedores de contenido (AnimeAV1, JKAnime, TioAnime), AniList y los servidores de video pertenecen a sus respectivos dueños; este proyecto solo scrapea y organiza enlaces públicos. Usalo para uso personal/educativo.



## Diferencias con el proyecto original (Node)

- Scrapers **corregidos** respecto al original: AnimeAV1 usa solo `?search=` (el `?q=` del sitio devuelve el listado reciente), TioAnime usa `/directorio?q=` (antes filtraba 20 títulos en cliente) y JKAnime etiqueta `lang=1` como **sub** (el original lo marcaba dub).
- JKAnime: sesión con cookie jar + token CSRF y paginación `/ajax/episodes/{id}/{page}` (16 por página).
- AnimeAV1: lee el JSON de SvelteKit embebido (`kit.start(...)`) y de ahí saca ficha, episodios y embeds (`embeds.SUB/DUB`, `downloads`).
- TioAnime: `var episodes = [...]` para la lista y `videos = [[server,url],...]` para servidores.
- Todo corre en paralelo por proveedor (una ficha multi-fuente tarda ~1-2 s).
- Sin frontend, sin PocketBase, sin auth: solo API.

## Estructura

```
main.go                    arranque HTTP
internal/anilist/          cliente GraphQL AniList (búsqueda, temporada)
internal/provider/         interfaz Provider + animeav1.go, jkanime.go, tioanime.go
internal/service/          agregación multi-fuente (search, info, episode)
internal/httpapi/          API JSON + proxy /api/v1/stream
internal/torznab/          indexador Torznab (caps/search/tvsearch) + .torrent envoltorio
internal/sonarr/           shim qBittorrent WebUI v2 + cliente JSON-RPC de aria2 + tokens/torrent
internal/resolver/         resuelve servidores reales (Mediafire, Mixdrop, MP4Upload, YourUpload) y HLS con ffmpeg
internal/config/           carga .env (proveedores, servidores, aria2, credenciales shim)
internal/cache/            TTL en memoria
internal/util/             extracción de JSON de SvelteKit, títulos fuzzy, URLs
```
