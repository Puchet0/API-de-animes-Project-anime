// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package main

import (
	"log"
	"net/http"
	"net/http/cookiejar"
	"time"

	"puchflix-go/internal/anilist"
	"puchflix-go/internal/config"
	"puchflix-go/internal/httpapi"
	"puchflix-go/internal/provider"
	"puchflix-go/internal/service"
)

func main() {
	cfg := config.Load()

	plain := &http.Client{Timeout: 25 * time.Second}
	jar, _ := cookiejar.New(nil)
	jkClient := &http.Client{Timeout: 25 * time.Second, Jar: jar}

	// Proveedores habilitados por .env (PROVIDERS=animeav1,jkanime,tioanime)
	all := map[string]provider.Provider{
		"animeav1": provider.NewAnimeAV1(plain),
		"jkanime":  provider.NewJKAnime(jkClient),
		"tioanime": provider.NewTioAnime(plain),
	}
	var providers []provider.Provider
	for _, id := range cfg.Providers {
		if p, ok := all[id]; ok {
			providers = append(providers, p)
		} else {
			log.Printf("PROVIDERS: proveedor desconocido ignorado: %s", id)
		}
	}
	if len(providers) == 0 {
		log.Printf("PROVIDERS vacío: uso los tres proveedores")
		providers = []provider.Provider{all["animeav1"], all["jkanime"], all["tioanime"]}
	}

	// Política de servidores de descarga (DOWNLOAD_SERVERS / PREFERRED_SERVER)
	enabled := map[string]bool{}
	for _, s := range cfg.DownloadServers {
		enabled[s] = true
	}
	policy := service.Policy{Enabled: enabled, Order: cfg.DownloadServers, Preferred: cfg.PreferredServer}

	svc := service.New(anilist.New(plain), policy, providers...)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           logRequests(httpapi.New(svc, cfg)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("puchflix-go escuchando en %s | proveedores=%v | servidores=%v (preferido=%s) | aria2=%v",
		cfg.Addr, cfg.Providers, cfg.DownloadServers, cfg.PreferredServer, cfg.Aria2URL != "")
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		q := r.URL.Query()
		if q.Has("apikey") {
			q.Set("apikey", "***")
		}
		if q.Has("apiKey") {
			q.Set("apiKey", "***")
		}
		log.Printf("%s %s?%s %s", r.Method, r.URL.Path, q.Encode(), time.Since(start).Round(time.Millisecond))
	})
}
