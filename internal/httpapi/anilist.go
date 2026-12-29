// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const anilistEndpoint = "https://graphql.anilist.co"

// Campos que usa la web (ficha completa: hero, reparto, estudio, trailer, sinónimos).
const anilistMediaFields = `id idMal title{romaji english native} synonyms description(asHtml:false)
coverImage{extraLarge large color} bannerImage genres averageScore episodes status season seasonYear format
studios(isMain:true){nodes{name}} trailer{id site}
characters(sort:ROLE,perPage:6){nodes{name{full} image{large}}}`

// fetchAniListData hace la consulta GraphQL y devuelve el bloque "data" crudo.
func (s *Server) fetchAniListData(ctx context.Context, query string, vars map[string]any) (json.RawMessage, error) {
	payload, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, anilistEndpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("anilist: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var res struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("anilist: %s", res.Errors[0].Message)
	}
	return res.Data, nil
}

// cachedAniList: 24h en disco (y en memoria); si el origen falla, sirve la copia vencida.
// fn devuelve el JSON a cachear (vacío = sin resultados, no se cachea).
func (s *Server) cachedAniList(key string, fn func(context.Context) (json.RawMessage, error)) (json.RawMessage, string, error) {
	if b, _, ok := s.anilistCache.Get(key); ok {
		return json.RawMessage(b), "HIT", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	v, err := fn(ctx)
	if err != nil || len(v) == 0 || string(v) == "null" {
		if stale, _, ok := s.anilistCache.GetAny(key); ok {
			return json.RawMessage(stale), "STALE", nil
		}
		if err == nil {
			err = fmt.Errorf("sin resultados")
		}
		return nil, "", err
	}
	_, _ = s.anilistCache.Put(key, v, "application/json", ".json")
	return v, "MISS", nil
}

// handleAniListPopular: GET /api/v1/anilist/popular -> data = []AniListMedia
func (s *Server) handleAniListPopular(w http.ResponseWriter, r *http.Request) {
	const q = `query{Page(perPage:10){media(type:ANIME,sort:POPULARITY_DESC,format:TV,status_not:NOT_YET_RELEASED,isAdult:false,genre_not_in:["Hentai"]){` + anilistMediaFields + `}}}`
	v, state, err := s.cachedAniList("popular", func(ctx context.Context) (json.RawMessage, error) {
		data, err := s.fetchAniListData(ctx, q, nil)
		if err != nil {
			return nil, err
		}
		var p struct {
			Page struct {
				Media json.RawMessage `json:"media"`
			} `json:"Page"`
		}
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, err
		}
		return p.Page.Media, nil
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("X-AniList-Cache", state)
	writeJSON(w, 200, map[string]any{"success": true, "data": v})
}

// handleAniListMedia: GET /api/v1/anilist/media?malId=N | ?title=... -> data = AniListMedia
func (s *Server) handleAniListMedia(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	malID := atoi(qs.Get("malId"))
	title := strings.TrimSpace(qs.Get("title"))
	if malID == 0 && title == "" {
		writeError(w, http.StatusBadRequest, "se requiere malId o title")
		return
	}
	var key, q string
	var vars map[string]any
	if malID > 0 {
		key = "media:mal:" + itoa(malID)
		q = `query($idMal:Int){Media(idMal:$idMal,type:ANIME){` + anilistMediaFields + `}}`
		vars = map[string]any{"idMal": malID}
	} else {
		key = "media:title:" + strings.ToLower(title)
		q = `query($search:String){Media(search:$search,type:ANIME,isAdult:false,genre_not_in:["Hentai"]){` + anilistMediaFields + `}}`
		vars = map[string]any{"search": title}
	}
	v, state, err := s.cachedAniList(key, func(ctx context.Context) (json.RawMessage, error) {
		data, err := s.fetchAniListData(ctx, q, vars)
		if err != nil {
			return nil, err
		}
		var m struct {
			Media json.RawMessage `json:"Media"`
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, err
		}
		return m.Media, nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "sin resultados") {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("X-AniList-Cache", state)
	writeJSON(w, 200, map[string]any{"success": true, "data": v})
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }
