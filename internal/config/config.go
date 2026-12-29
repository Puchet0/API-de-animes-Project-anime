// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package config

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
)

// Config reúne la configuración del proceso (cargada de .env + entorno).
type Config struct {
	Addr            string
	APIKeys         []string
	PublicBaseURL   string
	Providers       []string // sitios habilitados: animeav1, jkanime, tioanime
	DownloadServers []string // servidores habilitados para descargas/releases (en orden de preferencia)
	PreferredServer string   // servidor principal (por defecto mediafire)
	IncludeMega     bool
	FFmpegPath      string
	DLSecret        string
	Aria2URL        string
	Aria2Secret     string
	Aria2Dir        string // directorio tal como lo ve aria2 (se pasa en aria2.addUri)
	SonarrDir       string // el mismo directorio tal como lo ve Sonarr (content_path)
	QBUser          string
	QBPass          string
	CacheDir        string   // caché en disco: portadas y metadatos AniList (24h)
	AllowedIPs      []string // CIDRs con acceso al backend (defensa en profundidad; vacío = todos)
	AllowedOrigins  []string // orígenes CORS permitidos (vacío = ninguno salvo ALLOWED_ORIGINS=*)
}

var defaults = map[string]string{
	"ADDR":             ":8090",
	"PROVIDERS":        "animeav1,jkanime,tioanime",
	"DOWNLOAD_SERVERS": "mediafire,mixdrop,mp4upload,yourupload,jkplayer",
	"PREFERRED_SERVER": "mediafire",
	"INCLUDE_MEGA":     "false",
	"Aria2Dir":         "/downloads/aria2",
	"QB_USERNAME":      "sonarr",
	"QB_PASSWORD":      "cambia-esta-clave",
	"CACHE_DIR":        "./cache",
	"ALLOWED_IPS":      "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,::1/128,fc00::/7,fe80::/10",
	"ALLOWED_ORIGINS":  "https://puchflix-anime.puchet.dpdns.org",
}

// Load lee .env (junto al ejecutable o al cwd) y el entorno del proceso.
func Load() *Config {
	loadDotEnv(".env")
	if exe, err := os.Executable(); err == nil {
		loadDotEnv(filepath.Join(filepath.Dir(exe), "..", ".env"))
	}
	get := func(key string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		return defaults[key]
	}
	cfg := &Config{
		Addr:            get("ADDR"),
		APIKeys:         splitCSV(os.Getenv("API_KEYS")),
		PublicBaseURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"),
		Providers:       splitCSV(get("PROVIDERS")),
		DownloadServers: splitCSV(get("DOWNLOAD_SERVERS")),
		PreferredServer: strings.ToLower(strings.TrimSpace(get("PREFERRED_SERVER"))),
		IncludeMega:     strings.EqualFold(get("INCLUDE_MEGA"), "true"),
		FFmpegPath:      strings.TrimSpace(os.Getenv("FFMPEG_PATH")),
		DLSecret:        strings.TrimSpace(os.Getenv("DL_SECRET")),
		Aria2URL:        strings.TrimSpace(os.Getenv("ARIA2_RPC_URL")),
		Aria2Secret:     strings.TrimSpace(os.Getenv("ARIA2_RPC_SECRET")),
		Aria2Dir:        strings.TrimSpace(os.Getenv("ARIA2_DIR")),
		SonarrDir:       strings.TrimSpace(os.Getenv("SONARR_ARIA2_DIR")),
		QBUser:          get("QB_USERNAME"),
		QBPass:          get("QB_PASSWORD"),
		CacheDir:        get("CACHE_DIR"),
		AllowedIPs:      splitCSV(get("ALLOWED_IPS")),
		AllowedOrigins:  splitCSV(get("ALLOWED_ORIGINS")),
	}
	if cfg.Aria2Dir == "" {
		cfg.Aria2Dir = "/downloads/aria2"
	}
	if cfg.SonarrDir == "" {
		cfg.SonarrDir = cfg.Aria2Dir
	}
	if cfg.DLSecret == "" {
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		cfg.DLSecret = base64.RawURLEncoding.EncodeToString(buf)
	}
	return cfg
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if k == "" {
			continue
		}
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Has lista si un valor está en la lista.
func Has(list []string, v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	for _, x := range list {
		if strings.ToLower(x) == v {
			return true
		}
	}
	return false
}
