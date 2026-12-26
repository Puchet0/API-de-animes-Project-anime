// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package resolver

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"puchflix-go/internal/provider"
	"puchflix-go/internal/util"
)

const UA = provider.UserAgent

// Result es el medio directo al que se resolvió un servidor.
type Result struct {
	URL     string
	Referer string
	Kind    string // "http" | "hls"
}

var serverPatterns = []struct{ name, token string }{
	{"mediafire", "mediafire"},
	{"mixdrop", "mixdrop"},
	{"mp4upload", "mp4upload"},
	{"yourupload", "yourupload"},
	{"jkplayer", "jkplayer"},
	{"mega", "mega"},
	{"1fichier", "1fichier"},
	{"voe", "voe"},
	{"streamtape", "streamtape"},
	{"streamwish", "streamwish"},
	{"filemoon", "filemoon"},
	{"byse", "filemoon"},
	{"doodstream", "doodstream"},
	{"hls", "zilla"},
	{"upnshare", "upnshare"},
	{"transferit", "transferit"},
}

// CanonicalServer devuelve el id canónico de un servidor ("MP4Upload (directo)" -> "mp4upload").
func CanonicalServer(name, rawURL string) string {
	src := strings.ToLower(name + " " + rawURL)
	for _, p := range serverPatterns {
		if strings.Contains(src, p.token) {
			return p.name
		}
	}
	tok := strings.ReplaceAll(util.Normalize(name), " ", "")
	if tok != "" {
		return tok
	}
	return "other"
}

func hostOf(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			return strings.TrimPrefix(rest[:j], "www.")
		}
		return strings.TrimPrefix(rest, "www.")
	}
	return strings.TrimPrefix(raw, "www.")
}

func fetchText(ctx context.Context, client *http.Client, rawURL, referer string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("Accept-Language", "es-ES,es;q=0.9,en;q=0.7")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode >= 400 {
		return "", "", fmt.Errorf("HTTP %d en %s", resp.StatusCode, hostOf(rawURL))
	}
	return string(body), resp.Request.URL.String(), nil
}

var (
	reMediafire = regexp.MustCompile(`href="(https://download[^"]+)"`)
	reMixWurl   = regexp.MustCompile(`wurl="([^"]+)"`)
	reYUmp4     = regexp.MustCompile(`https?://[^"' ]*vidcache[^"' ]+\.mp4[^"' ]*`)
	reM3U8      = regexp.MustCompile(`https?://[^"' )]+\.m3u8[^"' )]*`)
	reMp4Id     = regexp.MustCompile(`mp4upload\.com/(?:embed-)?([A-Za-z0-9]+)(?:\.html)?/?$`)
)

// Resolve convierte la URL de un servidor en un medio directo descargable.
func Resolve(ctx context.Context, client *http.Client, serverName, rawURL string) (*Result, error) {
	srv := CanonicalServer(serverName, rawURL)
	switch srv {
	case "mp4upload":
		embed := rawURL
		if m := reMp4Id.FindStringSubmatch(rawURL); m != nil && !strings.Contains(rawURL, "/embed-") {
			embed = "https://www.mp4upload.com/embed-" + m[1] + ".html"
		}
		page, _, err := fetchText(ctx, client, embed, "https://www.mp4upload.com/")
		if err != nil {
			return nil, err
		}
		mp4 := extractVideoSrc(page)
		if mp4 == "" {
			mp4 = util.FindMp4URL(page)
		}
		if mp4 == "" {
			return nil, fmt.Errorf("mp4upload: el embed no tiene .mp4")
		}
		return &Result{URL: mp4, Referer: "https://www.mp4upload.com/", Kind: "http"}, nil
	case "mediafire":
		page, _, err := fetchText(ctx, client, rawURL, "")
		if err != nil {
			return nil, err
		}
		m := reMediafire.FindStringSubmatch(page)
		if m == nil {
			return nil, fmt.Errorf("mediafire: sin enlace de descarga en la página")
		}
		return &Result{URL: m[1], Kind: "http"}, nil
	case "mixdrop":
		page, _, err := fetchText(ctx, client, rawURL, "")
		if err != nil {
			return nil, err
		}
		unpacked := UnpackJS(page)
		m := reMixWurl.FindStringSubmatch(unpacked)
		if m == nil {
			return nil, fmt.Errorf("mixdrop: no se encontró wurl tras unpack")
		}
		u := m[1]
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		return &Result{URL: u, Referer: "https://" + hostOf(rawURL) + "/", Kind: "http"}, nil
	case "yourupload":
		page, _, err := fetchText(ctx, client, rawURL, rawURL)
		if err != nil {
			return nil, err
		}
		m := reYUmp4.FindString(page)
		if m == "" {
			return nil, fmt.Errorf("yourupload: sin mp4 en la página")
		}
		return &Result{URL: m, Referer: rawURL, Kind: "http"}, nil
	case "jkplayer":
		page, _, err := fetchText(ctx, client, rawURL, "https://jkanime.net/")
		if err != nil {
			return nil, err
		}
		m := reM3U8.FindString(page)
		if m == "" {
			return nil, fmt.Errorf("jkplayer: sin m3u8 en la página")
		}
		return &Result{URL: m, Referer: "https://jkanime.net/", Kind: "hls"}, nil
	}
	return nil, fmt.Errorf("servidor no soportado para descarga: %s (%s)", srv, hostOf(rawURL))
}

var reVideoSrc = regexp.MustCompile(`<video[^>]+src="([^"]+)"`)

func extractVideoSrc(page string) string {
	if m := reVideoSrc.FindStringSubmatch(page); m != nil {
		return m[1]
	}
	return ""
}

var reIdent = regexp.MustCompile(`[0-9A-Za-z_$]+`)

// UnpackJS desofusca el patrón eval(function(p,a,c,k,e,d){...}('...',a,c,'k|k|...'.split('|'))).
// Devuelve el texto original si no encuentra el patrón empaquetado.
func UnpackJS(src string) string {
	idx := strings.Index(src, "eval(function(p,a,c,k,e,d)")
	if idx < 0 {
		return src
	}
	rest := src[idx:]
	start := strings.Index(rest, "}('")
	if start < 0 {
		return src
	}
	rest = rest[start+3:]
	// 'payload',radix,count,'words'.split('|')
	q := strings.IndexByte(rest, '\'')
	if q < 0 {
		return src
	}
	payload := rest[:q]
	rest = rest[q+1:]
	var radix, count int
	if _, err := fmt.Sscanf(rest, ",%d,%d,'", &radix, &count); err != nil || radix < 2 {
		return src
	}
	// avanzar hasta el inicio de words
	i := 1
	for i < len(rest) && rest[i] != '\'' {
		i++
	}
	if i >= len(rest) {
		return src
	}
	rest = rest[i+1:]
	end := strings.Index(rest, "'.")
	if end < 0 {
		return src
	}
	words := strings.Split(rest[:end], "|")
	if count > len(words) {
		count = len(words)
	}
	enc := func(n int) string {
		prefix := ""
		for n >= radix {
			d := n % radix
			if d > 35 {
				prefix = string(rune(d+29)) + prefix
			} else {
				prefix = strconv.FormatInt(int64(d), 36) + prefix
			}
			n /= radix
		}
		if n > 35 {
			return string(rune(n+29)) + prefix
		}
		return strconv.FormatInt(int64(n), 36) + prefix
	}
	dict := make(map[string]string, count)
	for j := count - 1; j >= 0; j-- {
		if j < len(words) && words[j] != "" {
			dict[enc(j)] = words[j]
		}
	}
	return reIdent.ReplaceAllStringFunc(payload, func(tok string) string {
		if w, ok := dict[tok]; ok {
			return w
		}
		return tok
	})
}

// StreamHLS transcribe un m3u8 a MP4 fragmentado por stdout usando ffmpeg.
func StreamHLS(ctx context.Context, ffmpegPath string, w io.Writer, m3u8, referer string) error {
	if ffmpegPath == "" {
		return fmt.Errorf("HLS requiere FFMPEG_PATH configurado")
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-user_agent", UA}
	if referer != "" {
		args = append(args, "-referer", referer)
	}
	args = append(args,
		"-allowed_extensions", "ALL",
		"-i", m3u8,
		"-c", "copy",
		"-bsf:a", "aac_adtstoasc",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1",
	)
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	cmd.Stdout = w
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
