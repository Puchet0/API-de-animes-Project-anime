// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"puchflix-go/internal/anilist"
	"puchflix-go/internal/model"
	"puchflix-go/internal/provider"
	"puchflix-go/internal/resolver"
	"puchflix-go/internal/util"
)

// Policy filtra los servidores de descarga y define la prioridad (mediafire primero).
type Policy struct {
	Enabled   map[string]bool
	Order     []string
	Preferred string
}

func (p Policy) rank(server, rawURL string) (int, bool) {
	if len(p.Enabled) == 0 {
		return 0, true
	}
	canon := resolver.CanonicalServer(server, rawURL)
	if !p.Enabled[canon] {
		return 0, false
	}
	if canon == p.Preferred {
		return -1, true
	}
	for i, s := range p.Order {
		if s == canon {
			return i, true
		}
	}
	return len(p.Order) + 1, true
}

// FilterServers aplica la política: solo servidores habilitados, con el preferido primero.
func (p Policy) FilterServers(list []model.Server) []model.Server {
	if len(p.Enabled) == 0 {
		return list
	}
	type ranked struct {
		srv  model.Server
		rank int
	}
	var keep []ranked
	for _, s := range list {
		if r, ok := p.rank(s.Server, s.URL); ok {
			keep = append(keep, ranked{s, r})
		}
	}
	sort.SliceStable(keep, func(a, b int) bool { return keep[a].rank < keep[b].rank })
	out := make([]model.Server, len(keep))
	for i, k := range keep {
		out[i] = k.srv
	}
	return out
}

type Service struct {
	al        *anilist.Client
	providers []provider.Provider
	policy    Policy
}

func New(al *anilist.Client, policy Policy, providers ...provider.Provider) *Service {
	return &Service{al: al, providers: providers, policy: policy}
}

type InfoQuery struct {
	URL      string
	MalID    int
	Title    string
	Synonyms []string
}

type EpisodeQuery struct {
	AnimeURL       string
	Episode        int
	MalID          int
	Title          string
	Synonyms       []string
	IncludeMega    bool
	ExcludeServers []string
}

type URLRef struct {
	Provider string `json:"provider"`
	URL      string `json:"url"`
}

// ---------- helpers ----------

func variants(title string, synonyms []string) []string {
	all := append([]string{title}, synonyms...)
	return variantsAll(all)
}

func variantsAll(list []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		key := strings.ToLower(s)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, s)
	}
	for _, s := range list {
		add(s)
	}
	// variantes con letras lookalike pasadas a latín (PSYЯEN -> PSYREN)
	for _, s := range append([]string{}, out...) {
		add(util.LatinLookalikes(s))
	}
	for _, s := range append([]string{}, out...) {
		add(strings.ToLower(s))
	}
	return out
}

// titlesFor arma las variantes de búsqueda; si hay malId, completa con los títulos de AniList
// (inglés, romaji, nativo, sinónimos) para que los scrapers que usan otro nombre también aparezcan.
func (s *Service) titlesFor(ctx context.Context, title string, synonyms []string, malID int) []string {
	all := append([]string{title}, synonyms...)
	if malID != 0 {
		if m, err := s.al.ByMal(ctx, malID); err == nil && m != nil {
			all = append(all, m.Title.English, m.Title.Romaji, m.Title.Native)
			all = append(all, m.Synonyms...)
		}
	}
	return variantsAll(all)
}

func hostOf(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			return strings.ToLower(strings.TrimPrefix(rest[:j], "www."))
		}
		return rest
	}
	return ""
}

func providerForHost(p provider.Provider, rawURL string) bool {
	h := hostOf(rawURL)
	switch p.ID() {
	case "animeav1":
		return strings.Contains(h, "animeav1.")
	case "jkanime":
		return strings.Contains(h, "jkanime.")
	case "tioanime":
		return strings.Contains(h, "tioanime.")
	}
	return false
}

// mergeInfos fusiona fichas de varios proveedores (sources + episodios deduplicados).
func mergeInfos(list []*model.AnimeInfo) (*model.AnimeInfo, error) {
	var merged *model.AnimeInfo
	seenEp := map[string]bool{}
	for _, info := range list {
		if info == nil {
			continue
		}
		if merged == nil {
			merged = &model.AnimeInfo{
				Title:        info.Title,
				TitleEnglish: info.TitleEnglish,
				MalID:        info.MalID,
				Cover:        info.Cover,
				Description:  info.Description,
				Genres:       info.Genres,
				URL:          info.URL,
				Provider:     info.Provider,
				Slug:         info.Slug,
			}
		}
		if merged.MalID == 0 {
			merged.MalID = info.MalID
		}
		if merged.Cover == "" {
			merged.Cover = info.Cover
		}
		if merged.Description == "" {
			merged.Description = info.Description
		}
		if len(merged.Genres) == 0 {
			merged.Genres = info.Genres
		}
		merged.Sources = append(merged.Sources, model.Source{
			Provider:     info.Provider,
			URL:          info.URL,
			EpisodeCount: len(info.Episodes),
		})
		for _, ep := range info.Episodes {
			key := fmt.Sprintf("%d|%s", ep.Number, ep.Provider)
			if seenEp[key] {
				continue
			}
			seenEp[key] = true
			merged.Episodes = append(merged.Episodes, ep)
		}
	}
	if merged == nil {
		return nil, fmt.Errorf("anime no encontrado en ningún proveedor")
	}
	sort.SliceStable(merged.Episodes, func(a, b int) bool {
		if merged.Episodes[a].Number != merged.Episodes[b].Number {
			return merged.Episodes[a].Number < merged.Episodes[b].Number
		}
		return merged.Episodes[a].Provider < merged.Episodes[b].Provider
	})
	merged.EpisodesCount = len(merged.Episodes)
	return merged, nil
}

// bestMatch busca en un proveedor por las variantes y devuelve el mejor resultado.
func compactTitle(s string) string {
	return strings.ReplaceAll(util.Normalize(s), " ", "")
}

// titleScore compara el título de un resultado con las variantes conocidas (títulos, sinónimos, AniList).
// 1000 = compacto igual ("DAN DA DAN" == "Dandadan"), 950 exacto normalizado,
// 700-899 contiene, 600 fuzzy por tokens, 0 = no coincide.
func titleScore(resultTitle string, titles []string) int {
	nr := util.Normalize(resultTitle)
	cr := compactTitle(resultTitle)
	if nr == "" || cr == "" {
		return 0
	}
	best := 0
	for _, t := range titles {
		nt := util.Normalize(t)
		ct := compactTitle(t)
		if nt == "" || ct == "" {
			continue
		}
		score := 0
		switch {
		case cr == ct:
			score = 1000
		case nr == nt:
			score = 950
		case min(len(cr), len(ct)) >= 4 && (strings.Contains(cr, ct) || strings.Contains(ct, cr)):
			diff := len(cr) - len(ct)
			if diff < 0 {
				diff = -diff
			}
			score = 890 - diff*5
			if score < 700 {
				score = 700
			}
		case util.TitlesMatch(resultTitle, t):
			score = 600
		}
		if score > best {
			best = score
		}
	}
	return best
}

func bestMatch(ctx context.Context, p provider.Provider, titles []string, malID int) *model.SearchResult {
	var best *model.SearchResult
	bestScore := 0
	for _, t := range titles {
		results, err := p.Search(ctx, t)
		if err != nil || len(results) == 0 {
			continue
		}
		for i := range results {
			if malID != 0 && results[i].MalID != 0 && results[i].MalID == malID {
				return &results[i]
			}
			score := titleScore(results[i].Title, titles)
			if score > bestScore {
				bestScore = score
				best = &results[i]
			}
			if score >= 1000 {
				return &results[i]
			}
		}
	}
	if bestScore >= 600 {
		return best
	}
	return nil
}

// ---------- búsqueda ----------

func (s *Service) Search(ctx context.Context, q, source string) ([]model.SearchResult, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, fmt.Errorf("q es obligatorio")
	}
	if source != "" && source != "all" {
		p := s.Provider(source)
		if p == nil {
			return nil, fmt.Errorf("proveedor desconocido: %s", source)
		}
		return p.Search(ctx, q)
	}
	media, err := s.al.Search(ctx, q)
	if err == nil && len(media) > 0 {
		out := make([]model.SearchResult, 0, len(media))
		for _, m := range media {
			out = append(out, m.ToSearchResult())
		}
		return out, nil
	}
	// fallback: scrapear los 3 proveedores en paralelo
	return s.scrapeSearch(ctx, q), nil
}

func (s *Service) scrapeSearch(ctx context.Context, q string) []model.SearchResult {
	type res struct {
		idx  int
		list []model.SearchResult
	}
	ch := make(chan res, len(s.providers))
	for i, p := range s.providers {
		go func(i int, p provider.Provider) {
			list, _ := p.Search(ctx, q)
			ch <- res{idx: i, list: list}
		}(i, p)
	}
	byIdx := make([][]model.SearchResult, len(s.providers))
	for range s.providers {
		r := <-ch
		byIdx[r.idx] = r.list
	}
	seen := map[string]bool{}
	var out []model.SearchResult
	for _, list := range byIdx {
		for _, r := range list {
			if !util.TitlesMatch(r.Title, q) {
				continue
			}
			key := util.Normalize(r.Title) + "|" + r.Provider
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, r)
		}
	}
	return out
}

func (s *Service) Season(ctx context.Context) (string, int, []model.SearchResult, error) {
	season, year, media, err := s.al.CurrentSeason(ctx)
	if err != nil {
		return "", 0, nil, err
	}
	out := make([]model.SearchResult, 0, len(media))
	for _, m := range media {
		out = append(out, m.ToSearchResult())
	}
	return season, year, out, nil
}

// ---------- ficha ----------

func (s *Service) AnimeInfo(ctx context.Context, q InfoQuery) (*model.AnimeInfo, error) {
	if strings.TrimSpace(q.URL) != "" {
		for _, p := range s.providers {
			if providerForHost(p, q.URL) {
				return p.Info(ctx, q.URL)
			}
		}
		return nil, fmt.Errorf("URL de proveedor no soportado: %s", q.URL)
	}
	titles := s.titlesFor(ctx, q.Title, q.Synonyms, q.MalID)
	if len(titles) == 0 {
		return nil, fmt.Errorf("se requiere url o title")
	}

	type item struct {
		idx  int
		info *model.AnimeInfo
	}
	ch := make(chan item, len(s.providers))
	var wg sync.WaitGroup
	for i, p := range s.providers {
		wg.Add(1)
		go func(i int, p provider.Provider) {
			defer wg.Done()
			m := bestMatch(ctx, p, titles, q.MalID)
			if m == nil {
				return
			}
			info, err := p.Info(ctx, m.URL)
			if err != nil || info == nil {
				return
			}
			ch <- item{idx: i, info: info}
		}(i, p)
	}
	wg.Wait()
	close(ch)

	byIdx := make([]*model.AnimeInfo, len(s.providers))
	for it := range ch {
		byIdx[it.idx] = it.info
	}
	return mergeInfos(byIdx)
}

// AnimeInfoMultiURL lee varias fichas (una por proveedor) y las fusiona.
func (s *Service) AnimeInfoMultiURL(ctx context.Context, urls []URLRef) (*model.AnimeInfo, error) {
	if len(urls) == 0 {
		return nil, fmt.Errorf("se requiere al menos una url")
	}
	infos := make([]*model.AnimeInfo, len(urls))
	var wg sync.WaitGroup
	for i, ref := range urls {
		wg.Add(1)
		go func(i int, ref URLRef) {
			defer wg.Done()
			for _, p := range s.providers {
				if providerForHost(p, ref.URL) || (ref.Provider != "" && p.ID() == ref.Provider) {
					if info, err := p.Info(ctx, ref.URL); err == nil {
						infos[i] = info
					}
					return
				}
			}
		}(i, ref)
	}
	wg.Wait()
	return mergeInfos(infos)
}

// RecentEpisodes devuelve los episodios emitidos en las últimas `hours` horas.
func (s *Service) RecentEpisodes(ctx context.Context, hours int) ([]model.RecentEpisode, error) {
	schedules, err := s.al.RecentEpisodes(ctx, hours)
	if err != nil {
		return nil, err
	}
	out := make([]model.RecentEpisode, 0, len(schedules))
	for _, sc := range schedules {
		out = append(out, model.RecentEpisode{
			ID:       sc.ID,
			Episode:  sc.Episode,
			AiringAt: sc.AiringAt,
			Anime:    sc.Media.ToSearchResult(),
		})
	}
	return out, nil
}

// ---------- episodio ----------

func (s *Service) Episode(ctx context.Context, q EpisodeQuery) (*model.EpisodeLinks, error) {
	if q.Episode <= 0 {
		return nil, fmt.Errorf("episode es obligatorio")
	}
	titles := s.titlesFor(ctx, q.Title, q.Synonyms, q.MalID)

	type item struct {
		idx   int
		links *model.EpisodeLinks
	}
	ch := make(chan item, len(s.providers))
	var wg sync.WaitGroup
	for i, p := range s.providers {
		wg.Add(1)
		go func(i int, p provider.Provider) {
			defer wg.Done()
			var animeURL string
			if q.AnimeURL != "" && providerForHost(p, q.AnimeURL) {
				animeURL = q.AnimeURL
			} else if len(titles) > 0 {
				if m := bestMatch(ctx, p, titles, q.MalID); m != nil {
					animeURL = m.URL
				}
			}
			if animeURL == "" {
				return
			}
			links, err := p.Episode(ctx, animeURL, q.Episode)
			if err != nil || links == nil {
				return
			}
			ch <- item{idx: i, links: links}
		}(i, p)
	}
	wg.Wait()
	close(ch)

	byIdx := make([]*model.EpisodeLinks, len(s.providers))
	for it := range ch {
		byIdx[it.idx] = it.links
	}
	merged := &model.EpisodeLinks{Episode: q.Episode}
	seen := map[string]bool{}
	var sources []string
	appendUnique := func(dst *[]model.Server, list []model.Server) {
		for _, srv := range list {
			key := srv.Provider + "|" + srv.Server + "|" + srv.URL
			if seen[key] {
				continue
			}
			seen[key] = true
			*dst = append(*dst, srv)
		}
	}
	for _, l := range byIdx {
		if l == nil {
			continue
		}
		if merged.Title == "" {
			merged.Title = l.Title
		}
		if merged.SourceURL == "" {
			merged.SourceURL = l.SourceURL
		}
		sources = append(sources, l.Provider)
		appendUnique(&merged.Sub, l.Sub)
		appendUnique(&merged.Dub, l.Dub)
		appendUnique(&merged.DownloadsSub, l.DownloadsSub)
		appendUnique(&merged.DownloadsDub, l.DownloadsDub)
	}
	if merged.Sub == nil {
		merged.Sub = []model.Server{}
	}
	if merged.Dub == nil {
		merged.Dub = []model.Server{}
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("sin servidores para el episodio %d", q.Episode)
	}
	// Filtros: igual que el original, Mega queda excluido salvo includeMega=true.
	excluded := map[string]bool{}
	for _, part := range q.ExcludeServers {
		token := strings.ReplaceAll(util.Normalize(part), " ", "")
		if token != "" {
			excluded[token] = true
		}
	}
	if !q.IncludeMega {
		excluded["mega"] = true
	}
	if len(excluded) > 0 {
		merged.Sub = filterServers(merged.Sub, excluded)
		merged.Dub = filterServers(merged.Dub, excluded)
		merged.DownloadsSub = filterServers(merged.DownloadsSub, excluded)
		merged.DownloadsDub = filterServers(merged.DownloadsDub, excluded)
	}
	// Política de servidores de descarga (DOWNLOAD_SERVERS / PREFERRED_SERVER)
	merged.DownloadsSub = s.policy.FilterServers(merged.DownloadsSub)
	merged.DownloadsDub = s.policy.FilterServers(merged.DownloadsDub)
	if merged.DownloadsSub == nil {
		merged.DownloadsSub = []model.Server{}
	}
	if merged.DownloadsDub == nil {
		merged.DownloadsDub = []model.Server{}
	}
	merged.Provider = strings.Join(sources, ",")
	return merged, nil
}

func filterServers(list []model.Server, excluded map[string]bool) []model.Server {
	out := make([]model.Server, 0, len(list))
	for _, srv := range list {
		token := strings.ReplaceAll(util.Normalize(srv.Server), " ", "")
		if token == "" {
			token = strings.ReplaceAll(util.Normalize(providerSlug(srv.URL)), " ", "")
		}
		if excluded[token] {
			continue
		}
		if strings.Contains(token, "mega") && excluded["mega"] {
			continue
		}
		out = append(out, srv)
	}
	return out
}

func providerSlug(rawURL string) string {
	if i := strings.Index(rawURL, "://"); i >= 0 {
		rest := rawURL[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	return rawURL
}

func (s *Service) Provider(id string) provider.Provider {
	for _, p := range s.providers {
		if p.ID() == id {
			return p
		}
	}
	return nil
}

// HostProvider devuelve el id del proveedor dueño de una URL (o "").
func (s *Service) HostProvider(rawURL string) string {
	for _, p := range s.providers {
		if providerForHost(p, rawURL) {
			return p.ID()
		}
	}
	return ""
}
