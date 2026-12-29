// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package covers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"puchflix-go/internal/diskcache"
	"puchflix-go/internal/provider"
)

const maxCoverBytes = 8 << 20

// hosts permitidos para evitar SSRF: solo CDNs de portadas de los proveedores/AniList.
var allowedHosts = []string{
	"anilist.co",
	"animeav1.com",
	"jkdesa.com",
	"jkanime.net",
	"tioanime.com",
	"myanimelist.net",
}

// Store sirve portadas desde la caché en disco (TTL 24h) y las descarga en miss/expiración.
type Store struct {
	cache *diskcache.Store
	http  *http.Client
}

func New(cache *diskcache.Store, client *http.Client) *Store {
	return &Store{cache: cache, http: client}
}

// ServeProxy: GET /api/v1/covers/proxy?url=<url de la portada>
func (s *Store) ServeProxy(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeError(w, http.StatusBadRequest, "falta url")
		return
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !hostAllowed(u.Hostname()) {
		writeError(w, http.StatusBadRequest, "url no permitida")
		return
	}
	key := u.String()
	if b, it, ok := s.cache.Get(key); ok {
		serveImage(w, b, it.ContentType, "HIT")
		return
	}
	b, ct, err := s.fetch(r.Context(), key)
	if err != nil {
		// Si falla el origen pero hay una copia vencida, servirla igual.
		if stale, it, ok := s.cache.GetAny(key); ok {
			serveImage(w, stale, it.ContentType, "STALE")
			return
		}
		writeError(w, http.StatusBadGateway, "no se pudo bajar la portada: "+err.Error())
		return
	}
	ext := extFor(ct, key)
	_, _ = s.cache.Put(key, b, ct, ext)
	serveImage(w, b, ct, "MISS")
}

func (s *Store) fetch(ctx context.Context, raw string) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", provider.UserAgent)
	req.Header.Set("Accept", "image/webp,image/apng,image/*,*/*;q=0.8")
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("origen respondió HTTP %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", fmt.Errorf("respuesta no es imagen: %s", ct)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(b) > maxCoverBytes {
		return nil, "", fmt.Errorf("imagen demasiado grande")
	}
	if ct == "" {
		ct = "image/jpeg"
	}
	return b, ct, nil
}

func hostAllowed(host string) bool {
	host = strings.ToLower(host)
	for _, d := range allowedHosts {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func extFor(ct, rawURL string) string {
	switch {
	case strings.Contains(ct, "webp"):
		return ".webp"
	case strings.Contains(ct, "png"):
		return ".png"
	case strings.Contains(ct, "gif"):
		return ".gif"
	case strings.Contains(ct, "jpeg"), strings.Contains(ct, "jpg"):
		return ".jpg"
	}
	if p := strings.ToLower(rawURL); strings.Contains(p, ".png") {
		return ".png"
	} else if strings.Contains(p, ".webp") {
		return ".webp"
	}
	return ".jpg"
}

func serveImage(w http.ResponseWriter, b []byte, ct, cacheState string) {
	if ct == "" {
		ct = "image/jpeg"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.Itoa(len(b)))
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("X-Cover-Cache", cacheState)
	_, _ = w.Write(b)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": msg})
}
