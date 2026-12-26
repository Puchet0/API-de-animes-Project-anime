// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package sonarr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Qbit expone una API compatible con qBittorrent WebUI v2 para que Sonarr cree
// "torrents" que en realidad descarga aria2 por HTTP. Sonarr los muestra en la cola
// como cualquier torrent, con el progreso real que reporta aria2.
type Qbit struct {
	ARIA     *Aria2
	Aria2Dir string // dir que se pasa a aria2.addUri (vista de aria2)
	Dir      string // el mismo dir tal como lo ve Sonarr (save_path/content_path)
	User     string
	Pass     string
	Client   *http.Client

	mu    sync.Mutex
	items map[string]*qbitItem
	cats  map[string]bool
}

type qbitItem struct {
	Hash     string
	GID      string
	Name     string
	Category string
	Added    time.Time
	Done     bool
	Size     int64
	State    string
}

func NewQbit(aria *Aria2, aria2Dir, sonarrDir, user, pass string) *Qbit {
	if sonarrDir == "" {
		sonarrDir = aria2Dir
	}
	return &Qbit{
		ARIA:     aria,
		Aria2Dir: aria2Dir,
		Dir:      sonarrDir,
		User:     user,
		Pass:     pass,
		Client:   &http.Client{Timeout: 30 * time.Second},
		items:    map[string]*qbitItem{},
		cats:     map[string]bool{},
	}
}

func (q *Qbit) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v2/auth/login", q.login)
	mux.HandleFunc("GET /api/v2/app/webapiVersion", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "2.11.4") })
	mux.HandleFunc("GET /api/v2/app/version", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "v5.0.0") })
	mux.HandleFunc("GET /api/v2/app/preferences", q.preferences)
	mux.HandleFunc("POST /api/v2/torrents/add", q.add)
	mux.HandleFunc("GET /api/v2/torrents/info", q.info)
	mux.HandleFunc("GET /api/v2/torrents/files", q.files)
	mux.HandleFunc("GET /api/v2/torrents/properties", q.properties)
	mux.HandleFunc("POST /api/v2/torrents/delete", q.delete)
	mux.HandleFunc("POST /api/v2/torrents/createCategory", q.createCategory)
	mux.HandleFunc("GET /api/v2/torrents/categories", q.categories)
	mux.HandleFunc("/api/v2/", q.fallback)
}

func (q *Qbit) login(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user, pass := r.FormValue("username"), r.FormValue("password")
	if q.User != "" && (user != q.User || pass != q.Pass) {
		http.Error(w, "Fails.", http.StatusForbidden)
		return
	}
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	http.SetCookie(w, &http.Cookie{Name: "SID", Value: hex.EncodeToString(buf), Path: "/"})
	io.WriteString(w, "Ok.")
}

func (q *Qbit) preferences(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"save_path":                         q.Dir,
		"dht":                               true,
		"max_ratio":                         -1,
		"max_ratio_enabled":                 false,
		"max_seeding_time":                  -1,
		"max_seeding_time_enabled":          false,
		"max_inactive_seeding_time":         -1,
		"max_inactive_seeding_time_enabled": false,
		"queueing_enabled":                  false,
		"max_ratio_act":                     0,
	})
}

func (q *Qbit) add(w http.ResponseWriter, r *http.Request) {
	var torrent []byte
	// 1) archivo .torrent (multipart, campo "torrents")
	if err := r.ParseMultipartForm(8 << 20); err == nil {
		if f, _, err := r.FormFile("torrents"); err == nil {
			torrent, _ = io.ReadAll(io.LimitReader(f, 8<<20))
			f.Close()
		}
	}
	// 2) o una URL de .torrent (campo "urls")
	if len(torrent) == 0 {
		if u := strings.TrimSpace(r.FormValue("urls")); u != "" {
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u, nil)
			if err == nil {
				if resp, err := q.Client.Do(req); err == nil {
					torrent, _ = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
					resp.Body.Close()
				}
			}
		}
	}
	if len(torrent) == 0 {
		http.Error(w, "Fails.", http.StatusBadRequest)
		return
	}
	meta, err := ParseTorrent(torrent)
	if err != nil {
		http.Error(w, "Fails.", http.StatusBadRequest)
		return
	}
	if !q.ARIA.Configured() {
		http.Error(w, "Fails: aria2 no configurado", http.StatusBadGateway)
		return
	}
	opts := map[string]string{
		"dir":                q.Aria2Dir,
		"out":                meta.File,
		"allow-overwrite":    "true",
		"auto-file-renaming": "false",
	}
	ctx, cancel := contextWithTimeout(r, 20*time.Second)
	defer cancel()
	gid, err := q.ARIA.AddURI(ctx, meta.DLURL, opts)
	if err != nil {
		http.Error(w, "Fails.", http.StatusBadGateway)
		return
	}
	cat := r.FormValue("category")
	q.mu.Lock()
	q.items[strings.ToLower(meta.Hash)] = &qbitItem{
		Hash: strings.ToLower(meta.Hash), GID: gid, Name: meta.File,
		Category: cat, Added: time.Now(),
	}
	q.mu.Unlock()
	io.WriteString(w, "Ok.")
}

type qbitTorrentJSON struct {
	Hash                     string  `json:"hash"`
	Name                     string  `json:"name"`
	Size                     int64   `json:"size"`
	Progress                 float64 `json:"progress"`
	Eta                      int64   `json:"eta"`
	State                    string  `json:"state"`
	Category                 string  `json:"category"`
	SavePath                 string  `json:"save_path"`
	ContentPath              string  `json:"content_path"`
	RootPath                 string  `json:"root_path"`
	Ratio                    float64 `json:"ratio"`
	DlSpeed                  int64   `json:"dlspeed"`
	Upspeed                  int64   `json:"upspeed"`
	NumSeeds                 int     `json:"num_seeds"`
	NumLeechs                int     `json:"num_leechs"`
	Priority                 int     `json:"priority"`
	AddedOn                  int64   `json:"added_on"`
	RatioLimit               float64 `json:"ratio_limit"`
	SeedingTimeLimit         int     `json:"seeding_time_limit"`
	InactiveSeedingTimeLimit int     `json:"inactive_seeding_time_limit"`
	LastActivity             int64   `json:"last_activity"`
	AmountLeft               int64   `json:"amount_left"`
	Completed                int64   `json:"completed"`
}

func (q *Qbit) info(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r, 40*time.Second)
	defer cancel()
	q.mu.Lock()
	list := make([]*qbitItem, 0, len(q.items))
	for _, it := range q.items {
		list = append(list, it)
	}
	q.mu.Unlock()
	sort.Slice(list, func(a, b int) bool { return list[a].Added.Before(list[b].Added) })

	out := []qbitTorrentJSON{}
	for _, it := range list {
		t := qbitTorrentJSON{
			Hash: it.Hash, Name: it.Name, Size: it.Size, State: "downloading",
			Category: it.Category, SavePath: q.Dir, ContentPath: q.Dir + "/" + it.Name,
			RootPath: "", Eta: 8640000, AddedOn: it.Added.Unix(), LastActivity: time.Now().Unix(),
			RatioLimit: -2, SeedingTimeLimit: -2, InactiveSeedingTimeLimit: -2,
		}
		if st, err := q.ARIA.TellStatus(ctx, it.GID); err == nil {
			total, _ := strconv.ParseInt(st.TotalLength, 10, 64)
			done, _ := strconv.ParseInt(st.CompletedLength, 10, 64)
			speed, _ := strconv.ParseInt(st.DownloadSpeed, 10, 64)
			t.Size = total
			t.Completed = done
			t.AmountLeft = total - done
			t.DlSpeed = speed
			if total > 0 {
				t.Progress = float64(done) / float64(total)
			}
			if speed > 0 && total > done {
				t.Eta = (total - done) / speed
			}
			switch st.Status {
			case "active":
				t.State = "downloading"
			case "waiting":
				t.State = "queuedDL"
			case "paused":
				t.State = "pausedDL"
			case "complete":
				// pausedUP + ratio_limit 0 => Sonarr considera que cumplió el seed limit:
				// CanMoveFiles/CanBeRemoved=true -> importa MOVIENDO (borra el original) y
				// luego pide borrar el torrent al cliente.
				t.State = "pausedUP"
				t.Progress = 1
				t.Eta = 8640000
				t.RatioLimit = 0
				it.Done = true
			case "error":
				t.State = "error"
			case "removed":
				t.State = "error"
			default:
				t.State = "downloading"
			}
		} else if it.Done {
			t.State = "pausedUP"
			t.Progress = 1
			t.RatioLimit = 0
		} else {
			t.State = "error"
		}
		out = append(out, t)
	}
	writeJSON(w, out)
}

func (q *Qbit) files(w http.ResponseWriter, r *http.Request) {
	hash := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("hash")))
	q.mu.Lock()
	it := q.items[hash]
	q.mu.Unlock()
	if it == nil {
		writeJSON(w, []any{})
		return
	}
	ctx, cancel := contextWithTimeout(r, 20*time.Second)
	defer cancel()
	progress := 0.0
	size := it.Size
	if st, err := q.ARIA.TellStatus(ctx, it.GID); err == nil {
		total, _ := strconv.ParseInt(st.TotalLength, 10, 64)
		done, _ := strconv.ParseInt(st.CompletedLength, 10, 64)
		if total > 0 {
			progress = float64(done) / float64(total)
			size = total
		}
		if st.Status == "complete" {
			progress = 1
		}
	} else if it.Done {
		progress = 1
	}
	writeJSON(w, []map[string]any{{
		"name": it.Name, "size": size, "progress": progress, "priority": 1,
		"is_seed": false, "piece_range": []int{0, 0}, "availability": 1,
	}})
}

func (q *Qbit) properties(w http.ResponseWriter, r *http.Request) {
	hash := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("hash")))
	writeJSON(w, map[string]any{"hash": hash, "save_path": q.Dir, "seeding_time": 0})
}

func (q *Qbit) delete(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	hashes := strings.Split(strings.ToLower(r.FormValue("hashes")), ",")
	ctx, cancel := contextWithTimeout(r, 20*time.Second)
	defer cancel()
	q.mu.Lock()
	for _, h := range hashes {
		h = strings.TrimSpace(h)
		if it, ok := q.items[h]; ok {
			if q.ARIA.Configured() && it.GID != "" {
				_ = q.ARIA.Remove(ctx, it.GID)
				_ = q.ARIA.RemoveResult(ctx, it.GID)
			}
			delete(q.items, h)
		}
	}
	q.mu.Unlock()
	io.WriteString(w, "Ok.")
}

func (q *Qbit) createCategory(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if c := strings.TrimSpace(r.FormValue("category")); c != "" {
		q.mu.Lock()
		q.cats[c] = true
		q.mu.Unlock()
	}
	io.WriteString(w, "Ok.")
}

func (q *Qbit) categories(w http.ResponseWriter, _ *http.Request) {
	q.mu.Lock()
	out := map[string]any{}
	for c := range q.cats {
		out[c] = map[string]any{"name": c, "savePath": ""}
	}
	q.mu.Unlock()
	writeJSON(w, out)
}

// fallback responde "Ok." a los POST que Sonarr hace y no implementamos (pause, resume, setCategory, tags...).
func (q *Qbit) fallback(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		io.WriteString(w, "Ok.")
		return
	}
	writeJSON(w, map[string]any{})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func contextWithTimeout(r *http.Request, d time.Duration) (ctx context.Context, cancel context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}
