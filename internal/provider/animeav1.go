// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"puchflix-go/internal/model"
	"puchflix-go/internal/util"
)

// AnimeAV1 scrapea animeav1.com: el catálogo se filtra con ?search= (el ?q= se ignora)
// y la ficha/episodio traen un JSON de SvelteKit embebido en kit.start(...).
type AnimeAV1 struct {
	base   string
	client *http.Client
}

func NewAnimeAV1(c *http.Client) *AnimeAV1 {
	return &AnimeAV1{base: "https://animeav1.com", client: c}
}

func (a *AnimeAV1) ID() string { return "animeav1" }

var (
	reAV1Slug     = regexp.MustCompile(`^/media/([a-z0-9-]+)$`)
	reAV1Title    = regexp.MustCompile(`title:"((?:[^"\\]|\\.)*)"`)
	reAV1Synopsis = regexp.MustCompile(`synopsis:"((?:[^"\\]|\\.)*)"`)
	reAV1MalID    = regexp.MustCompile(`malId:(\d+)`)
	reAV1Count    = regexp.MustCompile(`episodesCount:(\d+)`)
	reAV1Number   = regexp.MustCompile(`number:(\d+)`)
	reAV1Genre    = regexp.MustCompile(`name:"((?:[^"\\]|\\.)*)"`)
	reAV1Link     = regexp.MustCompile(`\{server:"([^"]+)",url:"([^"]+)"\}`)
	reAV1ID       = regexp.MustCompile(`id:(\d+),categoryId`)
)

func (a *AnimeAV1) Search(ctx context.Context, q string) ([]model.SearchResult, error) {
	html, err := Get(ctx, a.client, a.base+"/catalogo?search="+url.QueryEscape(q))
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []model.SearchResult
	doc.Find(`a[href^="/media/"]`).Each(func(_ int, sel *goquery.Selection) {
		href, _ := sel.Attr("href")
		m := reAV1Slug.FindStringSubmatch(href)
		if m == nil || seen[m[1]] {
			return
		}
		title := strings.TrimSpace(sel.Find("span.sr-only").Text())
		title = strings.TrimSpace(strings.TrimPrefix(title, "Ver"))
		if title == "" {
			title = strings.TrimSpace(sel.Parent().Find("h3").First().Text())
		}
		if title == "" {
			return
		}
		seen[m[1]] = true
		cover := ""
		if img := sel.Parent().Find("img").First(); img.Length() > 0 {
			cover, _ = img.Attr("src")
		}
		out = append(out, model.SearchResult{
			Title:    title,
			URL:      a.base + "/media/" + m[1],
			Provider: "animeav1",
			Slug:     m[1],
			Cover:    cover,
		})
	})
	return out, nil
}

func (a *AnimeAV1) Info(ctx context.Context, pageURL string) (*model.AnimeInfo, error) {
	slug := util.SlugFromURL(pageURL)
	if slug == "" {
		return nil, fmt.Errorf("animeav1: URL sin slug")
	}
	html, err := Get(ctx, a.client, a.base+"/media/"+slug)
	if err != nil {
		return nil, err
	}
	data := util.SvelteData(html)
	if data == "" {
		return nil, fmt.Errorf("animeav1: sin datos sveltekit en %s", slug)
	}
	// Nos quedamos con la sección media:{...} si existe
	if i := strings.Index(data, "media:{"); i >= 0 {
		if sec := util.Balanced(data, i+len("media:"), '{', '}'); sec != "" {
			data = sec
		}
	}
	info := &model.AnimeInfo{
		Provider: "animeav1",
		Slug:     slug,
		URL:      a.base + "/media/" + slug,
	}
	if m := reAV1Title.FindStringSubmatch(data); m != nil {
		info.Title = util.UnescapeJS(m[1])
	}
	if m := reAV1Synopsis.FindStringSubmatch(data); m != nil {
		info.Description = util.UnescapeJS(m[1])
	}
	// La ficha no trae el póster (poster:null), pero la CDN lo sirve por id: covers/<id>.jpg
	if m := reAV1ID.FindStringSubmatch(data); m != nil {
		info.Cover = "https://cdn.animeav1.com/covers/" + m[1] + ".jpg"
	}
	// genres también traen `malId:`, y van antes que el malId del anime: tomamos el último.
	if ms := reAV1MalID.FindAllStringSubmatch(data, -1); len(ms) > 0 {
		info.MalID, _ = strconv.Atoi(ms[len(ms)-1][1])
	}
	if m := reAV1Count.FindStringSubmatch(data); m != nil {
		info.EpisodesCount, _ = strconv.Atoi(m[1])
	}
	if sec := util.SectionAfter(data, "genres:", '[', ']'); sec != "" {
		for _, g := range reAV1Genre.FindAllStringSubmatch(sec, -1) {
			info.Genres = append(info.Genres, util.UnescapeJS(g[1]))
		}
	}
	if sec := util.SectionAfter(data, "episodes:", '[', ']'); sec != "" {
		for _, m := range reAV1Number.FindAllStringSubmatch(sec, -1) {
			n, _ := strconv.Atoi(m[1])
			info.Episodes = append(info.Episodes, model.EpisodeRef{
				Number:   n,
				URL:      fmt.Sprintf("%s/media/%s/%d", a.base, slug, n),
				Provider: "animeav1",
			})
		}
	}
	if info.Title == "" {
		return nil, fmt.Errorf("animeav1: no se pudo parsear la ficha de %s", slug)
	}
	if info.EpisodesCount == 0 {
		info.EpisodesCount = len(info.Episodes)
	}
	return info, nil
}

func (a *AnimeAV1) Episode(ctx context.Context, animeURL string, n int) (*model.EpisodeLinks, error) {
	slug := util.SlugFromURL(animeURL)
	if slug == "" {
		return nil, fmt.Errorf("animeav1: URL sin slug")
	}
	episodeURL := fmt.Sprintf("%s/media/%s/%d", a.base, slug, n)
	html, err := Get(ctx, a.client, episodeURL)
	if err != nil {
		return nil, err
	}
	data := util.SvelteData(html)
	if data == "" {
		return nil, fmt.Errorf("animeav1: sin datos sveltekit en episodio %s", episodeURL)
	}
	links := &model.EpisodeLinks{Provider: "animeav1", Episode: n, SourceURL: episodeURL}
	// título del anime: primer title:"..." dentro de media:{...}
	if i := strings.Index(data, "media:{"); i >= 0 {
		if sec := util.Balanced(data, i+len("media:"), '{', '}'); sec != "" {
			if m := reAV1Title.FindStringSubmatch(sec); m != nil {
				links.Title = util.UnescapeJS(m[1])
			}
		}
	}
	if emb := util.SectionAfter(data, "embeds:", '{', '}'); emb != "" {
		links.Sub = parseAV1Links(util.SectionAfter(emb, "SUB:", '[', ']'), "animeav1")
		links.Dub = parseAV1Links(util.SectionAfter(emb, "DUB:", '[', ']'), "animeav1")
	}
	if dl := util.SectionAfter(data, "downloads:", '{', '}'); dl != "" {
		links.DownloadsSub = parseAV1Links(util.SectionAfter(dl, "SUB:", '[', ']'), "animeav1")
		links.DownloadsDub = parseAV1Links(util.SectionAfter(dl, "DUB:", '[', ']'), "animeav1")
	}
	return links, nil
}

func parseAV1Links(section, provider string) []model.Server {
	var out []model.Server
	seen := map[string]bool{}
	for _, m := range reAV1Link.FindAllStringSubmatch(section, -1) {
		key := m[1] + "|" + m[2]
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, model.Server{Server: m[1], URL: m[2], Provider: provider})
	}
	return out
}
