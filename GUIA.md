# API de Animes — Project Anime · Guía completa

> **Creado por Puchet** · GitHub [@Puchet0](https://github.com/Puchet0) · Licencia MIT (`LICENSE`).

Esta guía explica **qué es**, **qué hace**, **cómo funciona por dentro** y **qué tenés que editar
para que te funcione en tu máquina** (otra persona distinta al autor). Cubre los tres usos:

1. **Sonarr (+ Prowlarr)**: ver los episodios como releases y descargarlos de verdad con **aria2**.
2. **Stream**: reproducir los episodios desde tu propia web, app o reproductor.
3. **Atar tu propia web / APP**: consumir la API JSON (con CORS ya habilitado).

---

## 1. Qué es

Un backend autónomo escrito en **Go** (un solo binario, sin frontend y sin base de datos) que:

- Busca animes y episodios en **AnimeAV1**, **JKAnime** y **TioAnime** (scraping HTML/JSON).
- Completa metadatos (portada, sinopsis, géneros, temporada) con **AniList GraphQL**.
- Normaliza los títulos entre sitios (inglés, romaji, sinónimos, `PSYЯEN` → `PSYREN`).
- Expone una **API JSON** (`/api/v1/*`) para catálogo, fichas, episodios y enlaces.
- Expone un **indexador Torznab** (`/torznab/api`) para Prowlarr/Sonarr.
- Incluye un **shim compatible con qBittorrent WebUI v2** que Sonarr usa como "cliente de descarga"
  y que por detrás descarga con **aria2** (sin necesitar torrents reales).
- **Proxea el video** para reproducir en una web/app (`/api/v1/stream`), resolviendo los servidores
  que funcionan: **MP4Upload, Mediafire, Mixdrop, YourUpload y JKPlayer (HLS → MP4 con ffmpeg)**.

Uso pensado: personal / educativo. Los sitios scrapeados y sus videos pertenecen a sus dueños;
el proyecto solo organiza enlaces públicos.

---

## 2. Cómo funciona (flujo)

```
                      ┌─────────────── AniList GraphQL ───────────────┐
                      │ (búsqueda, temporada, títulos, sinónimos)   │
                      └─────────────────────┬────────────────────────┘
                                        │
   AnimeAV1 ─┐   JKAnime ─┐   TioAnime ─┐  │
             ▼            ▼            ▼  ▼
        internal/provider  ──►  internal/service  ──► internal/httpapi ──► /api/v1/*
        (scrapers)             (merge, títulos,       (proxy stream/dl,       JSON + CORS
                                política de servidores) cache, config)
                                        │
                                        ├──► internal/torznab ──► /torznab/api  (Sonarr / Prowlarr)
                                        │        release = .torrent envoltorio firmado (HMAC)
                                        │
                                        └──► internal/sonarr
                                                 ├─ shim qBittorrent (/api/v2/*)
                                                 ├─ cliente JSON-RPC de aria2
                                                 └─ /sonarr/torrent/<token>.torrent
                                                          │
   Sonarr ──(Torznab)──► release ──(cliente "qBittorrent"=shim)──► aria2.addUri
                                                          │
                                                    aria2 descarga /api/v1/dl?t=<token>
                                                          │
                                              Sonarr importa (mueve) el archivo y borra el original
```

Claves del diseño:

- **Scrapers corregidos**: AnimeAV1 solo usa `?search=`; TioAnime usa `/directorio?q=`;
  JKAnime mantiene sesión con cookie + token CSRF y pagina `/ajax/episodes/{id}/{page}`.
  En JKAnime la sección "Descargar" (`var servers`) son **descargas**, y los iframes
  **JKPlayer** son el **stream**; en TioAnime `videos` = stream y `table.table-downloads` = descargas.
- **Política de servidores**: `DOWNLOAD_SERVERS` filtra qué servidores se ofrecen (por defecto solo
  los que pasaron la prueba: `mediafire,mixdrop,mp4upload,yourupload,jkplayer`), con
  `PREFERRED_SERVER=mediafire` primero. `PROVIDERS` prende/apaga los tres sitios.
- **Sonarr "descarga sin torrents"**: el link de cada release es un `.torrent` válido pero
  envoltorio (solo lleva la URL real en `x-puchflix`). El shim qBittorrent lo intercepta y llama a
  `aria2.addUri` apuntando a `<PUBLIC_BASE_URL>/api/v1/dl?t=<token>`. Sonarr ve la cola, el
  progreso y el completado como si fuera un torrent (el estado sale de `aria2.tellStatus`).
- Al completarse, el shim reporta `pausedUP` y `ratio_limit: 0` para que Sonarr considere cumplido
  el seed limit: Sonarr **mueve** el archivo a la carpeta de la serie, **borra el original** y
  pide borrar el torrent al cliente.
- **Stream**: `/api/v1/stream` resuelve el enlace a un `.mp4` real y lo proxea (con `Range` para
  seek). Para JKPlayer (HLS) usa ffmpeg y sirve MP4 fragmentado (se ve en cualquier navegador).

---

## 3. Requisitos

- **Go 1.25+** (probado con 1.27.5). `go build` y listo; no hay `node_modules` ni base de datos.
- Opcional para descargas con Sonarr: **Sonarr v4** + **aria2** con JSON-RPC habilitado
  (`aria2c --enable-rpc --rpc-listen-all --rpc-secret=<secreto> --dir=...`).
- Opcional para JKPlayer (HLS): **ffmpeg** (se indica la ruta en `FFMPEG_PATH`).
- `curl` para diagnosticar.

---

## 4. Puesta en marcha (para otra persona)

```bash
git clone https://github.com/Puchet0/API-de-animes-Project-anime.git
cd API-de-animes-Project-anime
cp .env.example .env          # y editá lo que corresponda (ver tabla)
go build -o bin/puchflix-go .
./bin/puchflix-go             # lee .env de la carpeta actual (o de .. respecto al binario)
curl http://localhost:8090/health
curl "http://localhost:8090/api/v1/search?q=frieren"
```

### 4.0 Alternativa con Docker (más fácil)

```bash
cp .env.example .env          # editar valores (ver 4.1)
docker compose up -d --build
curl http://localhost:8090/health
```

- La imagen (`Dockerfile`) compila con `golang:1.27-alpine` y corre en `alpine:3.22` con **ffmpeg** ya incluido.
- El compose usa `env_file: .env` (sin hornear secretos en la imagen; `.dockerignore` excluye `.env`, `.git`, `bin/`).
- Sin volúmenes: el contenedor solo usa la API/JSON-RPC de aria2; las rutas `ARIA2_DIR`/`SONARR_ARIA2_DIR` pertenecen a aria2 y Sonarr.
- `PUBLIC_BASE_URL` debe ser alcanzable desde aria2 (IP del host, no `localhost`).
- Si cambiás el puerto: `PORT=9090 docker compose up -d` (y actualizá `PUBLIC_BASE_URL`).

### 4.1 Qué editar en `.env` (lo mínimo para otra persona)

| Variable | ¿Cambiar? | Qué poner |
|---|---|---|
| `ADDR` | por defecto `:8090` | puerto/escucha del server |
| `PUBLIC_BASE_URL` | **sí** | `http://<IP-de-tu-host>:8090` (URL que **aria2** pueda alcanzar; p. ej. `http://192.0.2.10:8090`) |
| `API_KEYS` | **sí** (o vacío) | clave inventada por vos; si está, todas las APIs piden `?apiKey=`/`X-API-Key`. Dejá `/api/v1/dl`, `/api/v1/stream`, `/api/v2/*` y `/sonarr/torrent/*` que no la piden (Sonarr/aria2 usan tokens propios) |
| `PROVIDERS` | no (opcional) | `animeav1,jkanime,tioanime` → quitá el que no quieras |
| `DOWNLOAD_SERVERS` | no (opcional) | servidores habilitados y orden: `mediafire,mixdrop,mp4upload,yourupload,jkplayer` |
| `PREFERRED_SERVER` | no | `mediafire` (sale primero si existe) |
| `INCLUDE_MEGA` | no | `false` |
| `FFMPEG_PATH` | si querés JKPlayer | ruta del binario ffmpeg (ej. `/usr/bin/ffmpeg`) |
| `ARIA2_RPC_URL` | **sí** para Sonarr | `http://<IP-de-tu-aria2>:6800/jsonrpc` |
| `ARIA2_RPC_SECRET` | **sí** para Sonarr | el mismo valor de `--rpc-secret` de tu aria2 |
| `ARIA2_DIR` | **sí** según tu montaje | carpeta destino **como la ve aria2** (ej. `/downloads/aria2`) |
| `SONARR_ARIA2_DIR` | **sí** según tu montaje | esa misma carpeta **como la ve Sonarr** (ej. `/ruta/visible/por-sonarr/aria2`) |
| `QB_USERNAME` / `QB_PASSWORD` | **sí** | usuario y contraseña que pondrás en el cliente qBittorrent de Sonarr (el shim) |

> **Nunca subas tu `.env` a git** (ya está en `.gitignore`). `DL_SECRET` es opcional: si falta se
> genera uno aleatorio por arranque. Si tu API va a estar expuesta a internet, usá HTTPS/nginx y
> una `API_KEYS` propia. `PUBLIC_BASE_URL` **no** puede ser `localhost` si aria2 corre en otra máquina.

### 4.2 Sonarr + aria2

1. Arrancá aria2 con RPC (JSON-RPC en `/jsonrpc`) y verificá: `curl -X POST -d '{"jsonrpc":"2.0","id":"1","method":"aria2.getVersion"}' http://<IP-aria2>:6800/jsonrpc`.
2. En Sonarr → **Settings → Download Clients → Add → qBittorrent**:
   - Host: IP de la máquina del Go; Port: `8090`; URL Base: vacío; Use SSL: no.
   - Username/Password: los de `QB_USERNAME`/`QB_PASSWORD` del `.env`.
   - Category: `tv-sonarr`. Probá con **Test** (debe dar OK).
3. En Sonarr → **Settings → Indexers → Add → Torznab**:
   - URL base: `http://<IP-del-Go>:8090/torznab`; API Path: `/api`; API Key: tu `API_KEYS`.
   - Categories: `5070`; Anime Categories: `5070`; ✔ *Anime Standard Format Search*.
   - **Download Client**: elegí el cliente qBittorrent-shim del paso 2 (si queda vacío, Sonarr usa
     el de mayor prioridad y podría mandar el release a tu qBittorrent real).
4. **Los dos paths tienen que apuntar a la misma carpeta física**: `ARIA2_DIR` (dentro de aria2)
   y `SONARR_ARIA2_DIR` (dentro de Sonarr). Si no, Sonarr dice *"Import failed, path does not exist
   or is not accessible by Sonarr"*.
5. Listo: cuando Sonarr busque un episodio monitoreado faltante va a: buscar en el índice →
   crear release Mediafire/Mixdrop/etc. → mandar el torrent envoltorio al shim → aria2 descarga
   por HTTP → Sonarr importa **moviendo** el archivo a la carpeta de la serie (borra el original)
   y elimina el torrent.

Diagnóstico: `GET /api/v1/aria2/status` (aria2 activos/en espera/terminados),
`GET /api/v2/torrents/info` (lo que ve Sonarr), `GET /api/v1/config` (config vigente).

### 4.3 Stream (web / app / reproductor)

- **MP4Upload** (embed tal cual viene en `/api/v1/episode` → `sub`):
  `GET /api/v1/stream?embed=https://www.mp4upload.com/embed-<id>.html`
- **Cualquier servidor soportado**: `GET /api/v1/stream?server=<mp4upload|mediafire|mixdrop|yourupload|jkplayer>&url=<url-del-enlace>`
  (usá las URLs que devuelve `/api/v1/episode`: `sub`, `dub`, `downloadsSub`, `downloadsDub`).
- Soporta `Range` (seek) en los HTTP; JKPlayer (HLS) sale como MP4 fragmentado por ffmpeg
  (1920×1080 h264 + aac, sin seek) — más lento porque remuxea en vivo.
- Ejemplo mínimo de reproductor web:

```html
<video controls src="http://<host>:8090/api/v1/stream?server=mediafire&url=...&apiKey=TU_KEY"></video>
```

Probado: MP4Upload (embed y directo), Mediafire, Mixdrop, YourUpload y JKPlayer devuelven video
real (`ftyp` MP4, HTTP 206 con `Content-Range` correcto; JKPlayer validado con ffprobe).

### 4.4 Crear tu propia web o APP con la API

- Respuestas JSON: `{"success": true, "data": ...}` / `{"success": false, "error": "..."}`.
- **CORS habilitado** (`Access-Control-Allow-Origin: *`, `OPTIONS` → 204) para usar la API desde
  otro origen. Si configurás `API_KEYS`, acordate de mandar `?apiKey=` o `X-API-Key`.
- Recorrido típico: `/api/v1/search?q=...` → `/api/v1/anime?title=...&malId=...` (ficha + episodios)
  → `/api/v1/episode?...&episode=N` (servidores) → `/api/v1/stream?...` (reproducir).
- Catálogo: `/api/v1/season` (temporada actual) y `/api/v1/home/recent-episodes?hours=72`.
- La caché es en memoria (season 30m, search 10m, anime 1h, episode 15m); se limpia con
  `DELETE /api/v1/catalog/cache`.
- Tabla completa de endpoints: ver [`README.md`](README.md#endpoints).

---

## 5. Estructura del código

| Ruta | Rol |
|---|---|
| `main.go` | arranque, carga `.env`, elige proveedores habilitados y política de servidores |
| `internal/config` | leer `.env` + defaults (`PROVIDERS`, `DOWNLOAD_SERVERS`, aria2, shim) |
| `internal/provider` | scrapers: `animeav1.go`, `jkanime.go`, `tioanime.go` |
| `internal/anilist` | GraphQL AniList (búsqueda, temporada, `ByMal`) |
| `internal/service` | merge multi-proveedor, matching de títulos, episodios y filtros |
| `internal/httpapi` | API JSON, CORS, proxy `/api/v1/stream`, `/api/v1/dl`, `/api/v1/aria2/status` |
| `internal/torznab` | Torznab (caps/search/tvsearch) + `.torrent` envoltorio firmado |
| `internal/sonarr` | shim qBittorrent WebUI v2, cliente JSON-RPC aria2, tokens HMAC y torrents |
| `internal/resolver` | resuelve Mediafire, Mixdrop (JS unpack), MP4Upload, YourUpload, JKPlayer (HLS) |
| `internal/cache`, `internal/util`, `internal/model` | caché TTL, utilidades de títulos/URLs, modelos |

---

## 6. Limitaciones conocidas

- Los scrapers dependen del HTML de los sitios: si cambian su marcado hay que ajustar el provider.
- Mega no está soportado (necesita cliente propio); Voe/Filemoon/Streamwish/Streamtape/Doodstream/
  1Fichier fallan o devuelven basura anti-leech (por eso no están en `DOWNLOAD_SERVERS`).
- El shim qBittorrent guarda la cola en memoria: si reiniciás el Go, Sonarr re-graba lo pendiente.
- `torrents/delete` detiene la descarga pero no puede borrar archivos de la VM de aria2 por RPC.
- Con `q` sin `ep`, Torznab devuelve los últimos 2 episodios; los releases usan tamaño estimado
  (350 MB) para pasar el mínimo de Sonarr.
- El scraped de `episode`/`anime` es ~1–2 s en frío; el RSS sin `q` de Sonarr se cachea 5 min.

---

## 7. Créditos

Creado y mantenido por **Puchet** ([@Puchet0](https://github.com/Puchet0)). Licencia MIT.
