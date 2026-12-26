// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"puchflix-go/internal/model"
)

const UserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"

type Provider interface {
	ID() string
	// Search busca animes por título y devuelve resultados con URL de su ficha.
	Search(ctx context.Context, q string) ([]model.SearchResult, error)
	// Info lee la ficha de un anime desde la URL de su página.
	Info(ctx context.Context, pageURL string) (*model.AnimeInfo, error)
	// Episode devuelve los servidores de un episodio.
	Episode(ctx context.Context, animeURL string, n int) (*model.EpisodeLinks, error)
}

func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: 25 * time.Second}
}

// Get descarga una URL con headers de navegador.
func Get(ctx context.Context, client *http.Client, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "es-ES,es;q=0.9,en;q=0.7")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("upstream %s: HTTP %d", rawURL, resp.StatusCode)
	}
	return string(body), nil
}

func TrimSlash(s string) string { return strings.TrimRight(s, "/") }

func LastSegment(rawURL string) string {
	s := TrimSlash(rawURL)
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}
