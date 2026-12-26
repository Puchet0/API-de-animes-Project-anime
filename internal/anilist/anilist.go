// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"puchflix-go/internal/model"
)

const endpoint = "https://graphql.anilist.co"

type Client struct {
	http *http.Client
}

func New(c *http.Client) *Client { return &Client{http: c} }

type Media struct {
	ID    int `json:"id"`
	IDMal int `json:"idMal"`
	Title struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
		Native  string `json:"native"`
	} `json:"title"`
	Synonyms   []string `json:"synonyms"`
	CoverImage struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
	BannerImage  string   `json:"bannerImage"`
	Description  string   `json:"description"`
	Episodes     int      `json:"episodes"`
	Format       string   `json:"format"`
	Status       string   `json:"status"`
	Season       string   `json:"season"`
	SeasonYear   int      `json:"seasonYear"`
	AverageScore int      `json:"averageScore"`
	Genres       []string `json:"genres"`
	IsAdult      bool     `json:"isAdult"`
}

type AiringSchedule struct {
	ID       int   `json:"id"`
	Episode  int   `json:"episode"`
	AiringAt int64 `json:"airingAt"`
	Media    Media `json:"media"`
}

const mediaFields = `id idMal title{romaji english native} synonyms coverImage{extraLarge large} bannerImage
description(asHtml:false) episodes format status season seasonYear averageScore genres`

func (c *Client) query(ctx context.Context, q string, vars map[string]any, out any) error {
	payload, _ := json.Marshal(map[string]any{"query": q, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("anilist: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return err
	}
	return nil
}

func (c *Client) Search(ctx context.Context, q string) ([]Media, error) {
	const query = `query($q:String,$perPage:Int){Page(perPage:$perPage){media(search:$q,type:ANIME,isAdult:false){` + mediaFields + `}}}`
	var res struct {
		Data struct {
			Page struct {
				Media []Media `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := c.query(ctx, query, map[string]any{"q": q, "perPage": 20}, &res); err != nil {
		return nil, err
	}
	return res.Data.Page.Media, nil
}

// CurrentSeason devuelve los animes en emisión de la temporada actual según la fecha.
func (c *Client) CurrentSeason(ctx context.Context) (string, int, []Media, error) {
	now := time.Now().UTC()
	season := "WINTER"
	switch now.Month() {
	case time.January, time.February, time.March:
		season = "WINTER"
	case time.April, time.May, time.June:
		season = "SPRING"
	case time.July, time.August, time.September:
		season = "SUMMER"
	default:
		season = "FALL"
	}
	media, err := c.Season(ctx, season, now.Year())
	return season, now.Year(), media, err
}

func (c *Client) Season(ctx context.Context, season string, year int) ([]Media, error) {
	const query = `query($season:MediaSeason,$year:Int,$perPage:Int){Page(perPage:$perPage){media(season:$season,seasonYear:$year,type:ANIME,isAdult:false,sort:POPULARITY_DESC){` + mediaFields + `}}}`
	var res struct {
		Data struct {
			Page struct {
				Media []Media `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := c.query(ctx, query, map[string]any{"season": season, "year": year, "perPage": 30}, &res); err != nil {
		return nil, err
	}
	return res.Data.Page.Media, nil
}

// ByMal devuelve los títulos de AniList para un malId (para completar variantes de búsqueda).
func (c *Client) ByMal(ctx context.Context, malID int) (*Media, error) {
	const query = `query($mal:Int){Media(idMal:$mal,type:ANIME){` + mediaFields + `}}`
	var res struct {
		Data struct {
			Media *Media `json:"Media"`
		} `json:"data"`
	}
	if err := c.query(ctx, query, map[string]any{"mal": malID}, &res); err != nil {
		return nil, err
	}
	return res.Data.Media, nil
}

// RecentEpisodes devuelve los episodios emitidos en las últimas `hours` horas (AniList AiringSchedule).
func (c *Client) RecentEpisodes(ctx context.Context, hours int) ([]AiringSchedule, error) {
	now := time.Now().Unix()
	since := now - int64(hours)*3600
	const query = `query($gt:Int,$lt:Int){Page(perPage:50){airingSchedules(airingAt_greater:$gt,airingAt_lesser:$lt,sort:TIME_DESC){id episode airingAt media{` + mediaFields + ` isAdult}}}}`
	var res struct {
		Data struct {
			Page struct {
				AiringSchedules []AiringSchedule `json:"airingSchedules"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := c.query(ctx, query, map[string]any{"gt": since, "lt": now}, &res); err != nil {
		return nil, err
	}
	out := make([]AiringSchedule, 0, len(res.Data.Page.AiringSchedules))
	for _, s := range res.Data.Page.AiringSchedules {
		if s.Media.IsAdult {
			continue
		}
		hentai := false
		for _, g := range s.Media.Genres {
			if strings.Contains(strings.ToLower(g), "hentai") {
				hentai = true
				break
			}
		}
		if hentai {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// ToSearchResult convierte un Media de AniList al modelo común.
func (m Media) ToSearchResult() model.SearchResult {
	cover := m.CoverImage.ExtraLarge
	if cover == "" {
		cover = m.CoverImage.Large
	}
	title := m.Title.English
	if title == "" {
		title = m.Title.Romaji
	}
	return model.SearchResult{
		Title:        title,
		TitleEnglish: m.Title.English,
		TitleRomaji:  m.Title.Romaji,
		TitleNative:  m.Title.Native,
		Synonyms:     m.Synonyms,
		MalID:        m.IDMal,
		AniListID:    m.ID,
		Cover:        cover,
		Banner:       m.BannerImage,
		Format:       m.Format,
		Status:       m.Status,
		SeasonYear:   m.SeasonYear,
		Episodes:     m.Episodes,
		Score:        float64(m.AverageScore) / 10,
		Genres:       m.Genres,
		Description:  m.Description,
	}
}
