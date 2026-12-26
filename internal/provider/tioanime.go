// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"puchflix-go/internal/model"
	"puchflix-go/internal/util"
)

// TioAnime scrapea tioanime.com. La búsqueda es /directorio?q=, la lista de episodios
// viene en `var episodes = [ ... ]` y los servidores en `videos = [["Server","url",0,0],...]`.
type TioAnime struct {
	base   string
	client *http.Client
}

func NewTioAnime(c *http.Client) *TioAnime {
	return &TioAnime{base: "https://tioanime.com", client: c}
}

func (t *TioAnime) ID() string { return "tioanime" }

var (
	reTioEpisodes = regexp.MustCompile(`episodes\s*=\s*\[([0-9,\s]*)\]`)
	reTioVideos   = regexp.MustCompile(`(?s)videos\s*=\s*(\[\[.*?\]\])\s*;`)
	reTioH1       = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
	reTioOGImage  = regexp.MustCompile(`<meta property="og:image" content="([^"]+)"`)
	reTioDesc     = regexp.MustCompile(`<meta name="description" content="([^"]+)"`)
)

func (t *TioAnime) Search(ctx context.Context, q string) ([]model.SearchResult, error) {
	html, err := Get(ctx, t.client, t.base+"/directorio?q="+url.QueryEscape(q))
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []model.SearchResult
	doc.Find("article.anime").Each(func(_ int, card *goquery.Selection) {
		link := card.Find("a[href^='/anime/']").First()
		href, _ := link.Attr("href")
		if href == "" {
			return
		}
		slug := util.SlugFromURL(t.base + href)
		if slug == "" || seen[slug] {
			return
		}
		title := strings.TrimSpace(card.Find("h3.title").First().Text())
		if title == "" {
			return
		}
		seen[slug] = true
		img, _ := card.Find("img").First().Attr("src")
		out = append(out, model.SearchResult{
			Title:    title,
			URL:      t.base + "/anime/" + slug,
			Provider: "tioanime",
			Slug:     slug,
			Cover:    util.Absolutize(t.base, img),
		})
	})
	return out, nil
}

func (t *TioAnime) Info(ctx context.Context, pageURL string) (*model.AnimeInfo, error) {
	slug := util.SlugFromURL(pageURL)
	if slug == "" {
		return nil, fmt.Errorf("tioanime: URL sin slug")
	}
	page := t.base + "/anime/" + slug
	html, err := Get(ctx, t.client, page)
	if err != nil {
		return nil, err
	}
	info := &model.AnimeInfo{Provider: "tioanime", Slug: slug, URL: page}
	doc, docErr := goquery.NewDocumentFromReader(strings.NewReader(html))
	if docErr == nil {
		info.Title = strings.TrimSpace(doc.Find("h1.title, h1").First().Text())
		if d := strings.TrimSpace(doc.Find("p.sinopsis, .description").First().Text()); d != "" {
			info.Description = d
		}
		if img, ok := doc.Find(".thumb img, .anime_pic img").First().Attr("src"); ok && img != "" {
			info.Cover = util.Absolutize(t.base, img)
		}
		doc.Find(".genres span a, a[href*='genero']").Each(func(_ int, sel *goquery.Selection) {
			if name := strings.TrimSpace(sel.Text()); name != "" {
				info.Genres = append(info.Genres, name)
			}
		})
	}
	if m := reTioOGImage.FindStringSubmatch(html); m != nil && info.Cover == "" {
		info.Cover = util.Absolutize(t.base, m[1])
	}
	if m := reTioDesc.FindStringSubmatch(html); m != nil && info.Description == "" && !strings.HasPrefix(strings.ToLower(m[1]), "ver online") {
		info.Description = m[1]
	}
	if m := reTioEpisodes.FindStringSubmatch(html); m != nil {
		for _, part := range strings.Split(m[1], ",") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			info.Episodes = append(info.Episodes, model.EpisodeRef{
				Number:   n,
				URL:      fmt.Sprintf("%s/ver/%s-%d", t.base, slug, n),
				Provider: "tioanime",
			})
		}
	}
	sort.Slice(info.Episodes, func(a, b int) bool { return info.Episodes[a].Number < info.Episodes[b].Number })
	if info.Title == "" {
		return nil, fmt.Errorf("tioanime: no se pudo parsear la ficha de %s", slug)
	}
	info.EpisodesCount = len(info.Episodes)
	return info, nil
}

func (t *TioAnime) Episode(ctx context.Context, animeURL string, n int) (*model.EpisodeLinks, error) {
	slug := util.SlugFromURL(animeURL)
	if slug == "" {
		return nil, fmt.Errorf("tioanime: URL sin slug")
	}
	episodeURL := fmt.Sprintf("%s/ver/%s-%d", t.base, slug, n)
	html, err := Get(ctx, t.client, episodeURL)
	if err != nil {
		return nil, err
	}
	links := &model.EpisodeLinks{Provider: "tioanime", Episode: n, SourceURL: episodeURL}
	if m := reTioH1.FindStringSubmatch(html); m != nil {
		links.Title = strings.TrimSpace(stripTags(m[1]))
	}
	if m := reTioVideos.FindStringSubmatch(html); m != nil {
		var rows [][]any
		if err := json.Unmarshal([]byte(m[1]), &rows); err == nil {
			seen := map[string]bool{}
			for _, row := range rows {
				if len(row) < 2 {
					continue
				}
				server, _ := row[0].(string)
				rawURL, _ := row[1].(string)
				if rawURL == "" || seen[rawURL] {
					continue
				}
				seen[rawURL] = true
				links.Sub = append(links.Sub, model.Server{Server: server, URL: rawURL, Provider: "tioanime"})
			}
		}
	}
	// Modal "Descargas": table.table-downloads (Servidor | Idioma | link)
	if doc, err := goquery.NewDocumentFromReader(strings.NewReader(html)); err == nil {
		doc.Find("table.table-downloads tbody tr").Each(func(_ int, tr *goquery.Selection) {
			tds := tr.Find("td")
			if tds.Length() < 3 {
				return
			}
			server := strings.TrimSpace(tds.Eq(0).Text())
			lang := strings.ToLower(strings.TrimSpace(tds.Eq(1).Text()))
			href, ok := tds.Eq(2).Find("a[href]").Attr("href")
			if !ok || href == "" {
				return
			}
			srv := model.Server{Server: server, URL: href, Provider: "tioanime"}
			if strings.Contains(lang, "sub") {
				links.DownloadsSub = append(links.DownloadsSub, srv)
			} else {
				links.DownloadsDub = append(links.DownloadsDub, srv)
			}
		})
	}
	return links, nil
}
