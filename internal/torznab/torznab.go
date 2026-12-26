// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package torznab

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"puchflix-go/internal/config"
	"puchflix-go/internal/model"
	"puchflix-go/internal/resolver"
	"puchflix-go/internal/service"
	"puchflix-go/internal/sonarr"
	"puchflix-go/internal/util"
)

type tnAttr struct {
	XMLName xml.Name `xml:"torznab:attr"`
	Name    string   `xml:"name,attr"`
	Value   string   `xml:"value,attr"`
}

type tnEnclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type tnItem struct {
	Title     string      `xml:"title"`
	GUID      string      `xml:"guid"`
	Link      string      `xml:"link"`
	PubDate   string      `xml:"pubDate"`
	Enclosure tnEnclosure `xml:"enclosure"`
	Attrs     []tnAttr    `xml:"torznab:attr"`
}

type tnChannel struct {
	Title string   `xml:"title"`
	Items []tnItem `xml:"item"`
}

type tnRSS struct {
	XMLName xml.Name  `xml:"rss"`
	Version string    `xml:"version,attr"`
	Xmlns   string    `xml:"xmlns:torznab,attr"`
	Channel tnChannel `xml:"channel"`
}

func writeXML(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(v)
}

type tnCaps struct {
	XMLName xml.Name `xml:"caps"`
	Xmlns   string   `xml:"xmlns:torznab,attr"`
	Server  struct {
		Title string `xml:"title,attr"`
	} `xml:"server"`
	Limits struct {
		Max     int `xml:"max,attr"`
		Default int `xml:"default,attr"`
	} `xml:"limits"`
	Searching struct {
		Search struct {
			Available       string `xml:"available,attr"`
			SupportedParams string `xml:"supportedParams,attr"`
		} `xml:"search"`
		TVSearch struct {
			Available       string `xml:"available,attr"`
			SupportedParams string `xml:"supportedParams,attr"`
		} `xml:"tv-search"`
	} `xml:"searching"`
	Categories struct {
		Category struct {
			ID   string `xml:"id,attr"`
			Name string `xml:"name,attr"`
		} `xml:"category"`
	} `xml:"categories"`
}

func writeCaps(w http.ResponseWriter) {
	c := tnCaps{Xmlns: "http://torznab.com/schemas/2015/feed"}
	c.Server.Title = "puchflix-go"
	c.Limits.Max = 100
	c.Limits.Default = 50
	c.Searching.Search.Available = "yes"
	c.Searching.Search.SupportedParams = "q"
	c.Searching.TVSearch.Available = "yes"
	c.Searching.TVSearch.SupportedParams = "q,season,ep"
	c.Categories.Category.ID = "5070"
	c.Categories.Category.Name = "TV/Anime"
	writeXML(w, c)
}

// Handler expone un indexador Torznab compatible con Prowlarr/Sonarr.
// Cada release entrega un .torrent envoltorio para que Sonarr lo pase a su cliente
// de descarga; nuestro shim qBittorrent (sonarr/qbit.go) lo traduce a aria2.
func Handler(svc *service.Service, cfg *config.Config) http.HandlerFunc {
	var cacheMu sync.Mutex
	var cacheBody []byte
	var cacheAt time.Time
	var cacheKey string
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("t") {
		case "caps":
			writeCaps(w)
		case "search", "tvsearch":
			if strings.TrimSpace(q.Get("q")) == "" {
				// RSS / test de Sonarr: respuesta cacheada 5 min (armarla cuesta ~15-25 s)
				key := baseURL(r, cfg) + "|" + q.Get("cat")
				cacheMu.Lock()
				if len(cacheBody) > 0 && cacheKey == key && time.Since(cacheAt) < 5*time.Minute {
					body := cacheBody
					cacheMu.Unlock()
					w.Header().Set("Content-Type", "application/xml; charset=utf-8")
					w.Header().Set("X-Cache", "HIT")
					_, _ = w.Write(body)
					return
				}
				cacheMu.Unlock()
				rec := &captureWriter{hdr: http.Header{}}
				handleSearch(rec, r, svc, cfg)
				cacheMu.Lock()
				cacheBody, cacheAt, cacheKey = rec.body.Bytes(), time.Now(), key
				cacheMu.Unlock()
				for k, v := range rec.hdr {
					w.Header()[k] = v
				}
				_, _ = w.Write(rec.body.Bytes())
				return
			}
			handleSearch(w, r, svc, cfg)
		default:
			http.Error(w, "t no soportado (usa caps, search o tvsearch)", http.StatusBadRequest)
		}
	}
}

type captureWriter struct {
	hdr  http.Header
	body bytes.Buffer
}

func (c *captureWriter) Header() http.Header         { return c.hdr }
func (c *captureWriter) Write(p []byte) (int, error) { return c.body.Write(p) }
func (c *captureWriter) WriteHeader(int)             {}

func handleSearch(w http.ResponseWriter, r *http.Request, svc *service.Service, cfg *config.Config) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	ep := atoi(q.Get("ep"))
	base := baseURL(r, cfg)

	rss := tnRSS{Version: "2.0", Xmlns: "http://torznab.com/schemas/2015/feed"}
	rss.Channel.Title = "puchflix-go"
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()

	type tryItem struct {
		hit model.SearchResult
		ep  int
	}
	var tries []tryItem
	if query == "" {
		// Sonarr llama t=tvsearch sin q para validar el indexador: devolver últimos episodios
		recent, err := svc.RecentEpisodes(ctx, 168)
		if err == nil {
			for i := 0; i < len(recent) && i < 5; i++ {
				tries = append(tries, tryItem{recent[i].Anime, 0})
			}
		}
	} else {
		results, err := svc.Search(ctx, query, "")
		if err == nil && len(results) > 0 {
			tries = append(tries, tryItem{pickHit(results, query), ep})
		}
	}

	enabled := map[string]bool{}
	for _, s := range cfg.DownloadServers {
		enabled[s] = true
	}
	rank := func(canon string) int {
		if canon == cfg.PreferredServer {
			return -1
		}
		for i, s := range cfg.DownloadServers {
			if s == canon {
				return i
			}
		}
		return len(cfg.DownloadServers) + 1
	}
	const maxItems = 60

	for _, tr := range tries {
		if query != "" && len(rss.Channel.Items) > 0 {
			break
		}
		hit := tr.hit
		synonyms := synonymsOf(hit)
		info, err := svc.AnimeInfo(ctx, service.InfoQuery{MalID: hit.MalID, Title: hit.Title, Synonyms: synonyms})
		if err != nil || info == nil || len(info.Sources) == 0 {
			continue
		}
		numbers := []int{}
		if tr.ep > 0 {
			numbers = []int{tr.ep}
		} else if query == "" {
			numbers = latestEpisodeNumbers(info, 1)
		} else {
			numbers = latestEpisodeNumbers(info, 2)
		}

		// tamaño estimado del episodio (Sonarr exige > ~96 MB por episodio de 24 min)
		const estSize int64 = 350 << 20
		for _, n := range numbers {
			if len(rss.Channel.Items) >= maxItems {
				break
			}
			filename := sonarr.SafeFilename(fmt.Sprintf("%s S%02dE%02d [1080p].mp4", info.Title, 1, n))
			type cand struct {
				srv  model.Server
				can  string
				rank int
			}
			var cands []cand
			seen := map[string]string{}
			jkFallback := map[string]model.Server{}
			for _, src := range info.Sources {
				links, err := svc.Episode(ctx, service.EpisodeQuery{
					AnimeURL:    src.URL,
					Episode:     n,
					MalID:       hit.MalID,
					Title:       hit.Title,
					Synonyms:    synonyms,
					IncludeMega: false,
				})
				if err != nil || links == nil {
					continue
				}
				all := append([]model.Server{}, links.Sub...)
				all = append(all, links.Dub...)
				all = append(all, links.DownloadsSub...)
				all = append(all, links.DownloadsDub...)
				for _, s := range all {
					canon := resolver.CanonicalServer(s.Server, s.URL)
					if len(enabled) > 0 && !enabled[canon] {
						continue
					}
					if canon == "jkplayer" {
						// preferir um/umv (HLS convertibles con ffmpeg); tengu usa segmentos sin extensión
						if strings.Contains(s.URL, "/tengu") {
							if _, ok := seen["jkplayer"]; ok {
								continue
							}
							if _, exists := jkFallback["jkplayer"]; exists {
								continue
							}
							jkFallback["jkplayer"] = s
							continue
						}
						if old, ok := seen["jkplayer"]; ok && strings.Contains(old, "/tengu") {
							for i := range cands {
								if cands[i].can == "jkplayer" {
									cands[i].srv = s
								}
							}
							seen[canon] = s.URL
							continue
						}
					}
					if seen[canon] != "" {
						continue
					}
					seen[canon] = s.URL
					cands = append(cands, cand{s, canon, rank(canon)})
				}
			}
			sort.SliceStable(cands, func(a, b int) bool { return cands[a].rank < cands[b].rank })
			// si sólo había JKPlayer tengu, usarlo igual (puede fallar el remux HLS)
			if _, ok := seen["jkplayer"]; !ok {
				if s, exist := jkFallback["jkplayer"]; exist {
					cands = append(cands, cand{s, "jkplayer", rank("jkplayer")})
				}
			}

			for _, c := range cands {
				if len(rss.Channel.Items) >= maxItems {
					break
				}
				payload := sonarr.Payload{
					Server: c.can, URL: c.srv.URL, Filename: filename,
					Title: info.Title, Episode: n,
				}
				token, err := sonarr.Sign(cfg.DLSecret, payload)
				if err != nil {
					continue
				}
				torrentURL := base + "/sonarr/torrent/" + token + ".torrent"
				dlURL := base + "/api/v1/dl?t=" + token
				meta := sonarr.TorrentMeta{DLURL: dlURL, File: filename, Server: c.can, Title: info.Title, Episode: n, Size: estSize}
				_, infoHash := sonarr.BuildTorrent(meta, 16384)
				display := c.srv.Server
				if display == "" {
					display = c.can
				}
				title := fmt.Sprintf("%s S%02dE%02d [1080p] [%s]", info.Title, 1, n, display)
				sum := md5.Sum([]byte(torrentURL))
				rss.Channel.Items = append(rss.Channel.Items, tnItem{
					Title:   title,
					GUID:    hex.EncodeToString(sum[:]),
					Link:    torrentURL,
					PubDate: time.Now().UTC().Format(time.RFC1123Z),
					Enclosure: tnEnclosure{
						URL:    torrentURL,
						Length: estSize,
						Type:   "application/x-bittorrent",
					},
					Attrs: []tnAttr{
						{Name: "category", Value: "5070"},
						{Name: "season", Value: "1"},
						{Name: "episode", Value: strconv.Itoa(n)},
						{Name: "ep", Value: strconv.Itoa(n)},
						{Name: "infohash", Value: infoHash},
						{Name: "seeders", Value: "100"},
						{Name: "peers", Value: "100"},
					},
				})
			}
		}
	}
	writeXML(w, rss)
}

func pickHit(results []model.SearchResult, q string) model.SearchResult {
	for _, r := range results {
		if util.Normalize(r.Title) == util.Normalize(q) {
			return r
		}
	}
	for _, r := range results {
		if util.TitlesMatch(r.Title, q) || util.TitlesMatch(r.TitleRomaji, q) || util.TitlesMatch(r.TitleEnglish, q) {
			return r
		}
	}
	return results[0]
}

func synonymsOf(r model.SearchResult) []string {
	var out []string
	for _, s := range []string{r.TitleEnglish, r.TitleRomaji, r.TitleNative} {
		if s != "" && s != r.Title {
			out = append(out, s)
		}
	}
	return append(out, r.Synonyms...)
}

func latestEpisodeNumbers(info *model.AnimeInfo, limit int) []int {
	seen := map[int]bool{}
	var nums []int
	for _, ep := range info.Episodes {
		if ep.Number > 0 && !seen[ep.Number] {
			seen[ep.Number] = true
			nums = append(nums, ep.Number)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(nums)))
	if len(nums) > limit {
		nums = nums[:limit]
	}
	return nums
}

func baseURL(r *http.Request, cfg *config.Config) string {
	if cfg.PublicBaseURL != "" {
		return cfg.PublicBaseURL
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

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
