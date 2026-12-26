// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"

	"puchflix-go/internal/model"
	"puchflix-go/internal/util"
)

// JKAnime scrapea jkanime.net. La lista completa de episodios sale del endpoint
// /ajax/episodes/{animeId}/{pagina}, que exige cookie de sesión + token CSRF.
// Los servidores del episodio vienen en `var servers = [...]` con la URL en base64.
type JKAnime struct {
	base   string
	client *http.Client
	mu     sync.Mutex
	token  string
}

func NewJKAnime(c *http.Client) *JKAnime {
	return &JKAnime{base: "https://jkanime.net", client: c}
}

func (j *JKAnime) ID() string { return "jkanime" }

var (
	reJKAnimeID   = regexp.MustCompile(`data-anime="(\d+)"`)
	reJKToken     = regexp.MustCompile(`<meta name="csrf-token" content="([^"]+)"`)
	reJKServers   = regexp.MustCompile(`(?s)var servers\s*=\s*(\[.*?\]);`)
	reJKTitleText = regexp.MustCompile(`<title>\s*(.*?)\s*-\s*anime`)
	reJKOGImage   = regexp.MustCompile(`<meta property="og:image" content="([^"]+)"`)
	reJKH1        = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
	reJKPlayer    = regexp.MustCompile(`https?://jkanime\.net/jkplayer/[a-z]+\?[^"'<> ]+`)
)

func (j *JKAnime) Search(ctx context.Context, q string) ([]model.SearchResult, error) {
	html, err := Get(ctx, j.client, j.base+"/buscar/"+url.PathEscape(q))
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []model.SearchResult
	doc.Find(".anime__item").Each(func(_ int, item *goquery.Selection) {
		link := item.Find("a[href]").First()
		href, _ := link.Attr("href")
		if !strings.Contains(href, "jkanime.net") {
			return
		}
		slug := util.SlugFromURL(href)
		if slug == "" || seen[slug] {
			return
		}
		title := strings.TrimSpace(item.Find("h5 a").First().Text())
		if title == "" {
			title = strings.TrimSpace(link.Text())
		}
		if title == "" {
			return
		}
		seen[slug] = true
		cover, _ := item.Find(".anime__item__pic").First().Attr("data-setbg")
		out = append(out, model.SearchResult{
			Title:    title,
			URL:      j.base + "/" + slug + "/",
			Provider: "jkanime",
			Slug:     slug,
			Cover:    cover,
		})
	})
	return out, nil
}

func (j *JKAnime) getPage(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("Accept-Language", "es-ES,es;q=0.9")
	resp, err := j.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("jkanime: HTTP %d en %s", resp.StatusCode, rawURL)
	}
	html := string(body)
	if m := reJKToken.FindStringSubmatch(html); m != nil {
		j.mu.Lock()
		j.token = m[1]
		j.mu.Unlock()
	}
	return html, nil
}

type jkEpisode struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
}

func (j *JKAnime) episodesFromAPI(ctx context.Context, animeID, slug string) []model.EpisodeRef {
	var out []model.EpisodeRef
	j.mu.Lock()
	token := j.token
	j.mu.Unlock()
	for page := 1; page <= 40; page++ {
		body := url.Values{"_token": {token}}
		endpoint := fmt.Sprintf("%s/ajax/episodes/%s/%d", j.base, animeID, page)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body.Encode()))
		if err != nil {
			break
		}
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("X-CSRF-TOKEN", token)
		req.Header.Set("Referer", fmt.Sprintf("%s/%s/", j.base, slug))
		resp, err := j.client.Do(req)
		if err != nil {
			break
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil || resp.StatusCode >= 400 {
			break
		}
		var pageData struct {
			Data []jkEpisode `json:"data"`
		}
		if err := json.Unmarshal(raw, &pageData); err != nil || len(pageData.Data) == 0 {
			break
		}
		for _, ep := range pageData.Data {
			out = append(out, model.EpisodeRef{
				Number:   ep.Number,
				Title:    ep.Title,
				URL:      fmt.Sprintf("%s/%s/%d/", j.base, slug, ep.Number),
				Provider: "jkanime",
			})
		}
		if len(pageData.Data) < 16 {
			break
		}
	}
	return out
}

func (j *JKAnime) Info(ctx context.Context, pageURL string) (*model.AnimeInfo, error) {
	slug := util.SlugFromURL(pageURL)
	if slug == "" {
		return nil, fmt.Errorf("jkanime: URL sin slug")
	}
	page := fmt.Sprintf("%s/%s/", j.base, slug)
	html, err := j.getPage(ctx, page)
	if err != nil {
		return nil, err
	}
	info := &model.AnimeInfo{Provider: "jkanime", Slug: slug, URL: page}
	if m := reJKTitleText.FindStringSubmatch(html); m != nil {
		info.Title = strings.TrimSpace(m[1])
	}
	if m := reJKOGImage.FindStringSubmatch(html); m != nil {
		info.Cover = m[1]
	}
	if doc, err := goquery.NewDocumentFromReader(strings.NewReader(html)); err == nil {
		ai := doc.Find(".anime_info")
		if t := strings.TrimSpace(ai.Find("h3").First().Text()); t != "" {
			info.Title = t
		}
		if d := strings.TrimSpace(ai.Find("p").First().Text()); d != "" {
			info.Description = d
		}
		if img, ok := ai.Find("img").First().Attr("src"); ok && img != "" {
			info.Cover = util.Absolutize(j.base, img)
		}
		doc.Find("li").Each(func(_ int, li *goquery.Selection) {
			label := util.Normalize(li.Find("span, div").First().Text())
			if label != "generos" {
				return
			}
			li.Find("a").Each(func(_ int, a *goquery.Selection) {
				if name := strings.TrimSpace(a.Text()); name != "" {
					for _, g := range info.Genres {
						if strings.EqualFold(g, name) {
							return
						}
					}
					info.Genres = append(info.Genres, name)
				}
			})
		})
	}
	if m := reJKAnimeID.FindStringSubmatch(html); m != nil {
		info.Episodes = j.episodesFromAPI(ctx, m[1], slug)
	}
	if len(info.Episodes) == 0 {
		return nil, fmt.Errorf("jkanime: sin episodios para %s", slug)
	}
	info.EpisodesCount = len(info.Episodes)
	if info.Title == "" {
		info.Title = slug
	}
	return info, nil
}

func (j *JKAnime) Episode(ctx context.Context, animeURL string, n int) (*model.EpisodeLinks, error) {
	slug := util.SlugFromURL(animeURL)
	if slug == "" {
		return nil, fmt.Errorf("jkanime: URL sin slug")
	}
	episodeURL := fmt.Sprintf("%s/%s/%d/", j.base, slug, n)
	html, err := j.getPage(ctx, episodeURL)
	if err != nil {
		return nil, err
	}
	links := &model.EpisodeLinks{Provider: "jkanime", Episode: n, SourceURL: episodeURL}
	if m := reJKH1.FindStringSubmatch(html); m != nil {
		links.Title = strings.TrimSpace(stripTags(m[1]))
	}
	if m := reJKServers.FindStringSubmatch(html); m != nil {
		var servers []struct {
			Remote string          `json:"remote"`
			Server string          `json:"server"`
			Lang   json.RawMessage `json:"lang"`
			Size   string          `json:"size"`
		}
		if err := json.Unmarshal([]byte(m[1]), &servers); err == nil {
			for _, s := range servers {
				decoded, err := base64.StdEncoding.DecodeString(s.Remote)
				if err != nil {
					continue
				}
				link := model.Server{Server: s.Server, URL: strings.TrimSpace(string(decoded)), Provider: "jkanime", Quality: strings.TrimSpace(s.Size)}
				// `var servers` de JKAnime son los espejos de DESCARGA (sección "Descargar"):
				// lang 1 = "Japones Sub. Español" -> descarga SUB; cualquier otro -> DUB.
				if strings.TrimSpace(string(s.Lang)) == "1" || strings.Contains(strings.ToUpper(string(s.Lang)), "SUB") {
					links.DownloadsSub = append(links.DownloadsSub, link)
				} else {
					links.DownloadsDub = append(links.DownloadsDub, link)
				}
			}
		}
	}
	// reproductores propios de JKAnime (sección "Reproductor"): estos sí son stream
	for _, u := range reJKPlayer.FindAllString(html, -1) {
		links.Sub = append(links.Sub, model.Server{Server: "JKPlayer", URL: u, Provider: "jkanime"})
	}
	return links, nil
}

var reTags = regexp.MustCompile(`<[^>]+>`)

func stripTags(s string) string {
	return strings.TrimSpace(reTags.ReplaceAllString(s, ""))
}

// parsePrefixNum convierte "12" en 12 (helper para JSON laxo).
func parsePrefixNum(raw json.RawMessage) int {
	n, _ := strconv.Atoi(strings.Trim(strings.TrimSpace(string(raw)), `"`))
	return n
}
