// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"puchflix-go/internal/cache"
	"puchflix-go/internal/config"
	"puchflix-go/internal/covers"
	"puchflix-go/internal/diskcache"
	"puchflix-go/internal/provider"
	"puchflix-go/internal/resolver"
	"puchflix-go/internal/service"
	"puchflix-go/internal/sonarr"
	"puchflix-go/internal/torznab"
)

type Server struct {
	svc            *service.Service
	cfg            *config.Config
	cache          *cache.Cache
	mux            *http.ServeMux
	http           *http.Client
	aria           *sonarr.Aria2
	covers         *covers.Store
	anilistCache   *diskcache.Store
	allowedNets    []*net.IPNet
	allowedOrigin  map[string]bool
	allowAnyOrigin bool
}

func openDiskCache(dir string) *diskcache.Store {
	st, err := diskcache.Open(dir, 24*time.Hour)
	if err != nil {
		alt := filepath.Join(os.TempDir(), "puchflix-cache", filepath.Base(dir))
		log.Printf("diskcache: %s no se pudo abrir (%v); uso %s", dir, err, alt)
		st, _ = diskcache.Open(alt, 24*time.Hour)
	}
	return st
}

func New(svc *service.Service, cfg *config.Config) *Server {
	s := &Server{
		svc: svc, cfg: cfg, cache: cache.New(512), mux: http.NewServeMux(),
		http: provider.NewHTTPClient(), aria: sonarr.NewAria2(cfg.Aria2URL, cfg.Aria2Secret),
	}
	s.covers = covers.New(openDiskCache(filepath.Join(cfg.CacheDir, "covers")), s.http)
	s.anilistCache = openDiskCache(filepath.Join(cfg.CacheDir, "anilist"))
	for _, cidr := range cfg.AllowedIPs {
		if _, n, err := net.ParseCIDR(cidr); err == nil {
			s.allowedNets = append(s.allowedNets, n)
		}
	}
	s.allowedOrigin = map[string]bool{}
	for _, o := range cfg.AllowedOrigins {
		if o == "*" {
			s.allowAnyOrigin = true
		}
		s.allowedOrigin[strings.TrimRight(o, "/")] = true
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Solo IPs permitidas (por defecto LAN/Tailscale/Docker; nunca internet abierta)
	if !s.ipAllowed(r) {
		writeError(w, http.StatusForbidden, "IP no permitida")
		return
	}
	// CORS solo para los orígenes permitidos (la web propia)
	if origin := r.Header.Get("Origin"); origin != "" {
		if s.allowAnyOrigin {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		} else if s.allowedOrigin[strings.TrimRight(origin, "/")] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Range")
	w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, X-Stream-Url, X-Resolved-Url")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "API Key requerida. Usa ?apiKey= o el header X-API-Key")
		return
	}
	s.mux.ServeHTTP(w, r)
}

// ipAllowed compara la IP del par TCP contra ALLOWED_IPS (CIDR).
func (s *Server) ipAllowed(r *http.Request) bool {
	if len(s.allowedNets) == 0 {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, n := range s.allowedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Server) authorized(r *http.Request) bool {
	if len(s.cfg.APIKeys) == 0 {
		return true
	}
	path := r.URL.Path
	// Sin API key: salud, proxy de video/descargas firmadas, torznab (usa apikey),
	// el shim qBittorrent (Sonarr usa login propio) y los .torrent firmados.
	if path == "/health" || path == "/api/v1/stream" || path == "/api/v1/dl" ||
		path == "/api/v1/covers/proxy" ||
		strings.HasPrefix(path, "/api/v2/") || strings.HasPrefix(path, "/sonarr/torrent/") {
		return true
	}
	key := r.Header.Get("X-API-Key")
	if key == "" {
		key = r.URL.Query().Get("apiKey")
	}
	if key == "" {
		key = r.URL.Query().Get("apikey") // Torznab/Sonarr/Prowlarr
	}
	for _, k := range s.cfg.APIKeys {
		if k != "" && k == key {
			return true
		}
	}
	return false
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok", "service": "puchflix-go"})
	})
	s.mux.HandleFunc("GET /api/v1/config", s.handleConfig)
	s.mux.HandleFunc("GET /api/v1/season", s.handleSeason)
	s.mux.HandleFunc("GET /api/v1/home/current-season", s.handleSeason)
	s.mux.HandleFunc("GET /api/v1/home/recent-episodes", s.handleRecentEpisodes)
	s.mux.HandleFunc("GET /api/v1/search", s.handleSearch)
	s.mux.HandleFunc("GET /api/v1/anime", s.handleAnime)
	s.mux.HandleFunc("POST /api/v1/anime/multi-url", s.handleAnimeMultiURL)
	s.mux.HandleFunc("GET /api/v1/anime/multi-url", s.handleAnimeMultiURL)
	s.mux.HandleFunc("GET /api/v1/episode", s.handleEpisode)
	s.mux.HandleFunc("GET /api/v1/stream", s.handleStream)
	s.mux.HandleFunc("GET /api/v1/dl", s.handleDownload)
	s.mux.HandleFunc("GET /api/v1/resolve", s.handleResolve)
	s.mux.HandleFunc("GET /api/v1/aria2/status", s.handleAria2Status)
	s.mux.HandleFunc("GET /api/v1/covers/proxy", s.covers.ServeProxy)
	s.mux.HandleFunc("GET /api/v1/anilist/popular", s.handleAniListPopular)
	s.mux.HandleFunc("GET /api/v1/anilist/media", s.handleAniListMedia)
	s.mux.HandleFunc("GET /api/v1/catalog/stats", s.handleCatalogStats)
	s.mux.HandleFunc("DELETE /api/v1/catalog/cache", s.handleCatalogClear)
	s.mux.HandleFunc("GET /sonarr/torrent/{name}", s.handleTorrentFile)
	s.mux.HandleFunc("/torznab/api", torznab.Handler(s.svc, s.cfg))
	sonarr.NewQbit(s.aria, s.cfg.Aria2Dir, s.cfg.SonarrDir, s.cfg.QBUser, s.cfg.QBPass).Register(s.mux)
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{
		"providers":        s.cfg.Providers,
		"downloadServers":  s.cfg.DownloadServers,
		"preferredServer":  s.cfg.PreferredServer,
		"includeMega":      s.cfg.IncludeMega,
		"aria2Configured":  s.cfg.Aria2URL != "",
		"aria2URL":         s.cfg.Aria2URL,
		"aria2Dir":         s.cfg.Aria2Dir,
		"sonarrDir":        s.cfg.SonarrDir,
		"ffmpegConfigured": s.cfg.FFmpegPath != "",
		"publicBaseURL":    s.cfg.PublicBaseURL,
	}})
}

func (s *Server) aria2Client() *http.Client { return s.http }

// handleTorrentFile sirve el .torrent envoltorio (firmado) que Sonarr descarga y pasa al cliente.
func (s *Server) handleTorrentFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	token := strings.TrimSuffix(name, ".torrent")
	p, err := sonarr.Verify(s.cfg.DLSecret, token)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	base := s.publicBase(r)
	meta := sonarr.TorrentMeta{
		DLURL: base + "/api/v1/dl?t=" + token,
		File:  p.Filename, Server: p.Server, Title: p.Title, Episode: p.Episode, Size: 350 << 20,
	}
	tb, _ := sonarr.BuildTorrent(meta, 16384)
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", `attachment; filename="release.torrent"`)
	_, _ = w.Write(tb)
}

func (s *Server) publicBase(r *http.Request) string {
	if s.cfg.PublicBaseURL != "" {
		return s.cfg.PublicBaseURL
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

// handleDownload entrega el medio real (resuelto y proxeado) para aria2.
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("t"))
	if token == "" {
		writeError(w, 400, "falta t")
		return
	}
	p, err := sonarr.Verify(s.cfg.DLSecret, token)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := resolver.Resolve(ctx, s.http, p.Server, p.URL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if p.Filename != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+p.Filename+`"`)
	}
	if res.Kind == "hls" {
		w.Header().Set("Content-Type", "video/mp4")
		if err := resolver.StreamHLS(ctx, s.cfg.FFmpegPath, w, res.URL, res.Referer); err != nil {
			// si ffmpeg no está, al menos responder error legible
			http.Error(w, "hls: "+err.Error(), http.StatusBadGateway)
		}
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.URL, nil)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	req.Header.Set("User-Agent", provider.UserAgent)
	req.Header.Set("Accept", "*/*")
	if res.Referer != "" {
		req.Header.Set("Referer", res.Referer)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		writeError(w, 502, "no se pudo bajar el medio: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		writeError(w, 502, "origen respondió HTTP "+strconv.Itoa(resp.StatusCode))
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// handleResolve resuelve un servidor a su medio directo (JSON, para depurar).
func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	srv, raw := strings.TrimSpace(q.Get("server")), strings.TrimSpace(q.Get("url"))
	if raw == "" {
		writeError(w, 400, "falta url")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	res, err := resolver.Resolve(ctx, s.http, srv, raw)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{
		"server": resolver.CanonicalServer(srv, raw),
		"kind":   res.Kind, "url": res.URL, "referer": res.Referer,
	}})
}

// handleAria2Status muestra el flujo de aria2 (activos, en espera, terminados).
func (s *Server) handleAria2Status(w http.ResponseWriter, r *http.Request) {
	if !s.aria.Configured() {
		writeError(w, 503, "aria2 no configurado (ARIA2_RPC_URL)")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	version, verr := s.aria.Version(ctx)
	out := map[string]any{"version": version}
	active, err1 := s.aria.TellActive(ctx)
	waiting, err2 := s.aria.TellWaiting(ctx)
	stopped, err3 := s.aria.TellStopped(ctx)
	if err1 != nil || verr != nil {
		writeError(w, 502, "aria2: "+strings.TrimSpace(err1Or(verr, err1).Error()))
		return
	}
	if err2 == nil {
		out["waiting"] = waiting
	}
	if err3 == nil {
		stopped = lastN(stopped, 10)
		out["stopped"] = stopped
	}
	out["active"] = active
	writeJSON(w, 200, map[string]any{"success": true, "data": out})
}

func err1Or(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func lastN(list []sonarr.Aria2Status, n int) []sonarr.Aria2Status {
	if len(list) > n {
		return list[len(list)-n:]
	}
	return list
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"success": false, "error": msg})
}

func (s *Server) respondCached(w http.ResponseWriter, r *http.Request, key string, ttl time.Duration, fn func(ctx context.Context) (any, error)) {
	if b, ok := s.cache.Get(key); ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Cache", "HIT")
		_, _ = w.Write(b)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	v, err := fn(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	body, err := json.Marshal(map[string]any{"success": true, "data": v})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.cache.Set(key, body, ttl)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Cache", "MISS")
	_, _ = w.Write(body)
}

func (s *Server) handleSeason(w http.ResponseWriter, r *http.Request) {
	s.respondCached(w, r, "season", 30*time.Minute, func(ctx context.Context) (any, error) {
		season, year, results, err := s.svc.Season(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"season": season, "year": year, "results": results}, nil
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if q == "" {
		writeError(w, 400, "q es obligatorio")
		return
	}
	key := "search:" + source + ":" + strings.ToLower(q)
	s.respondCached(w, r, key, 10*time.Minute, func(ctx context.Context) (any, error) {
		results, err := s.svc.Search(ctx, q, source)
		if err != nil {
			return nil, err
		}
		return map[string]any{"query": q, "source": orDefault(source, "anilist+scrapers"), "results": results}, nil
	})
}

func (s *Server) handleAnime(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	query := service.InfoQuery{
		URL:      strings.TrimSpace(qs.Get("url")),
		Title:    strings.TrimSpace(qs.Get("title")),
		MalID:    atoi(qs.Get("malId")),
		Synonyms: splitList(qs["synonyms"]),
	}
	if query.URL == "" && query.Title == "" && query.MalID == 0 {
		writeError(w, 400, "se requiere url o title (o malId)")
		return
	}
	key := "anime:" + query.URL + "|" + strconv.Itoa(query.MalID) + "|" + strings.ToLower(query.Title)
	s.respondCached(w, r, key, time.Hour, func(ctx context.Context) (any, error) {
		return s.svc.AnimeInfo(ctx, query)
	})
}

func (s *Server) handleEpisode(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	query := service.EpisodeQuery{
		AnimeURL:       strings.TrimSpace(qs.Get("animeUrl")),
		Episode:        atoi(qs.Get("episode")),
		MalID:          atoi(qs.Get("malId")),
		Title:          strings.TrimSpace(qs.Get("title")),
		Synonyms:       splitList(qs["synonyms"]),
		IncludeMega:    qs.Get("includeMega") == "true" || qs.Get("includeMega") == "1",
		ExcludeServers: splitList(qs["excludeServers"]),
	}
	if query.Episode <= 0 {
		writeError(w, 400, "episode es obligatorio (número de episodio)")
		return
	}
	if query.AnimeURL == "" && query.Title == "" && query.MalID == 0 {
		writeError(w, 400, "se requiere animeUrl o title")
		return
	}
	key := "ep:" + query.AnimeURL + "|" + strings.ToLower(query.Title) + "|" + strconv.Itoa(query.Episode) +
		"|mega=" + strconv.FormatBool(query.IncludeMega) + "|ex=" + strings.Join(query.ExcludeServers, ",")
	s.respondCached(w, r, key, 15*time.Minute, func(ctx context.Context) (any, error) {
		return s.svc.Episode(ctx, query)
	})
}

func (s *Server) handleRecentEpisodes(w http.ResponseWriter, r *http.Request) {
	hours := atoi(r.URL.Query().Get("hours"))
	if hours <= 0 {
		hours = 72
	}
	if hours > 168 {
		hours = 168
	}
	key := "recent:" + strconv.Itoa(hours)
	s.respondCached(w, r, key, 10*time.Minute, func(ctx context.Context) (any, error) {
		items, err := s.svc.RecentEpisodes(ctx, hours)
		if err != nil {
			return nil, err
		}
		return map[string]any{"hours": hours, "results": items}, nil
	})
}

func (s *Server) handleAnimeMultiURL(w http.ResponseWriter, r *http.Request) {
	var refs []service.URLRef
	if r.Method == http.MethodPost {
		var body struct {
			URLs []service.URLRef `json:"urls"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			writeError(w, 400, "JSON inválido: se espera {\"urls\":[{\"provider\":\"...\",\"url\":\"...\"}]}")
			return
		}
		refs = body.URLs
	} else {
		for _, idx := range []string{"urls", "url"} {
			for _, raw := range splitList(r.URL.Query()[idx]) {
				refs = append(refs, service.URLRef{URL: raw})
			}
		}
	}
	if len(refs) == 0 {
		writeError(w, 400, "se requiere urls: [{provider, url}]")
		return
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		parts = append(parts, ref.URL)
	}
	key := "multiurl:" + strings.Join(parts, "|")
	s.respondCached(w, r, key, time.Hour, func(ctx context.Context) (any, error) {
		return s.svc.AnimeInfoMultiURL(ctx, refs)
	})
}

func (s *Server) handleCatalogStats(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{"cacheEntries": s.cache.Len()}})
}

func (s *Server) handleCatalogClear(w http.ResponseWriter, _ *http.Request) {
	s.cache.Clear()
	writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{"cacheEntries": s.cache.Len()}})
}

var reMp4Embed = regexp.MustCompile(`^https?://(?:www\.)?mp4upload\.com/embed-([A-Za-z0-9]+)\.html/?$`)

// handleStream:
//   - ?embed=https://www.mp4upload.com/embed-<id>.html  (compatibilidad: mp4upload)
//   - ?server=<mp4upload|mediafire|mixdrop|yourupload|jkplayer>&url=<url del enlace>  (genérico)
//
// Resuelve el servidor real y proxea el video (soporta Range en HTTP; JKPlayer HLS→MP4 con ffmpeg).
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("url")); raw != "" {
		s.proxyResolved(w, r, strings.TrimSpace(q.Get("server")), raw)
		return
	}
	embed := strings.TrimSpace(q.Get("embed"))
	if !reMp4Embed.MatchString(embed) {
		writeError(w, 400, "usa ?embed=https://www.mp4upload.com/embed-<id>.html o ?server=&url=")
		return
	}
	s.proxyResolved(w, r, "mp4upload", embed)
}

// proxyResolved resuelve (server,url) a un medio directo y lo sirve proxeado.
func (s *Server) proxyResolved(w http.ResponseWriter, r *http.Request, server, raw string) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := resolver.Resolve(ctx, s.http, server, raw)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("X-Resolved-Url", res.URL)
	if res.Kind == "hls" {
		w.Header().Set("Content-Type", "video/mp4")
		if err := resolver.StreamHLS(ctx, s.cfg.FFmpegPath, w, res.URL, res.Referer); err != nil {
			writeError(w, http.StatusBadGateway, "hls: "+err.Error())
		}
		return
	}
	streamReq, err := http.NewRequestWithContext(ctx, http.MethodGet, res.URL, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	streamReq.Header.Set("User-Agent", provider.UserAgent)
	streamReq.Header.Set("Accept", "*/*")
	if res.Referer != "" {
		streamReq.Header.Set("Referer", res.Referer)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		streamReq.Header.Set("Range", rng)
	}
	streamResp, err := s.http.Do(streamReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, "no se pudo abrir el video: "+err.Error())
		return
	}
	defer streamResp.Body.Close()
	if streamResp.StatusCode >= 400 {
		writeError(w, http.StatusBadGateway, "origen respondió HTTP "+strconv.Itoa(streamResp.StatusCode))
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := streamResp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "video/mp4")
	}
	w.WriteHeader(streamResp.StatusCode)
	_, _ = io.Copy(w, streamResp.Body)
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func splitList(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
