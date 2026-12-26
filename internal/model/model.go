// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package model

type SearchResult struct {
	Title        string   `json:"title"`
	TitleEnglish string   `json:"titleEnglish,omitempty"`
	TitleRomaji  string   `json:"titleRomaji,omitempty"`
	TitleNative  string   `json:"titleNative,omitempty"`
	Synonyms     []string `json:"synonyms,omitempty"`
	MalID        int      `json:"malId,omitempty"`
	AniListID    int      `json:"anilistId,omitempty"`
	Cover        string   `json:"cover,omitempty"`
	Banner       string   `json:"banner,omitempty"`
	Format       string   `json:"format,omitempty"`
	Status       string   `json:"status,omitempty"`
	SeasonYear   int      `json:"seasonYear,omitempty"`
	Episodes     int      `json:"episodes,omitempty"`
	Score        float64  `json:"score,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Description  string   `json:"description,omitempty"`
	URL          string   `json:"url,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	Slug         string   `json:"slug,omitempty"`
}

type EpisodeRef struct {
	Number   int    `json:"number"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
	Provider string `json:"provider,omitempty"`
}

type Source struct {
	Provider     string `json:"provider"`
	URL          string `json:"url"`
	EpisodeCount int    `json:"episodeCount"`
}

type AnimeInfo struct {
	Title         string       `json:"title"`
	TitleEnglish  string       `json:"titleEnglish,omitempty"`
	MalID         int          `json:"malId,omitempty"`
	Cover         string       `json:"cover,omitempty"`
	Description   string       `json:"description,omitempty"`
	Genres        []string     `json:"genres,omitempty"`
	EpisodesCount int          `json:"episodesCount,omitempty"`
	Episodes      []EpisodeRef `json:"episodes"`
	Sources       []Source     `json:"sources,omitempty"`
	URL           string       `json:"url,omitempty"`
	Provider      string       `json:"provider,omitempty"`
	Slug          string       `json:"slug,omitempty"`
}

type RecentEpisode struct {
	ID       int          `json:"id"`
	Episode  int          `json:"episode"`
	AiringAt int64        `json:"airingAt"`
	Anime    SearchResult `json:"anime"`
}

type Server struct {
	Server   string `json:"server"`
	URL      string `json:"url"`
	Provider string `json:"provider,omitempty"`
	Quality  string `json:"quality,omitempty"`
}

type EpisodeLinks struct {
	Title        string   `json:"title,omitempty"`
	Provider     string   `json:"provider"`
	Episode      int      `json:"episode"`
	Sub          []Server `json:"sub"`
	Dub          []Server `json:"dub"`
	DownloadsSub []Server `json:"downloadsSub,omitempty"`
	DownloadsDub []Server `json:"downloadsDub,omitempty"`
	SourceURL    string   `json:"sourceUrl,omitempty"`
}
