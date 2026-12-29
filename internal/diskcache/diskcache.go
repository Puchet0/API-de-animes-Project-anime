// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package diskcache

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Item es una entrada del manifiesto: archivo en disco + momento de guardado.
type Item struct {
	File        string    `json:"file"`
	CachedAt    time.Time `json:"cachedAt"`
	ContentType string    `json:"contentType,omitempty"`
	Size        int64     `json:"size,omitempty"`
}

// Store es una caché en disco con TTL: key -> archivo, persistida en manifest.json.
type Store struct {
	dir      string
	ttl      time.Duration
	mu       sync.RWMutex
	items    map[string]Item
	manifest string
}

// Open crea (si falta) el directorio y carga el manifiesto existente.
func Open(dir string, ttl time.Duration) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, ttl: ttl, items: map[string]Item{}, manifest: filepath.Join(dir, "manifest.json")}
	if b, err := os.ReadFile(s.manifest); err == nil {
		_ = json.Unmarshal(b, &s.items)
	}
	return s, nil
}

func keyHash(key string) string {
	h := sha1.Sum([]byte(key))
	return hex.EncodeToString(h[:16])
}

func (s *Store) filePath(it Item) string { return filepath.Join(s.dir, it.File) }

// Get devuelve el contenido si sigue vigente (dentro del TTL).
func (s *Store) Get(key string) ([]byte, Item, bool) {
	s.mu.RLock()
	it, ok := s.items[key]
	s.mu.RUnlock()
	if !ok || time.Since(it.CachedAt) > s.ttl {
		return nil, Item{}, false
	}
	b, err := os.ReadFile(s.filePath(it))
	if err != nil {
		return nil, Item{}, false
	}
	return b, it, true
}

// GetAny devuelve el contenido aunque haya expirado (respaldo si el origen falla).
func (s *Store) GetAny(key string) ([]byte, Item, bool) {
	s.mu.RLock()
	it, ok := s.items[key]
	s.mu.RUnlock()
	if !ok {
		return nil, Item{}, false
	}
	b, err := os.ReadFile(s.filePath(it))
	if err != nil {
		return nil, Item{}, false
	}
	return b, it, true
}

// Put guarda el contenido como <hash><ext> y actualiza el manifiesto.
func (s *Store) Put(key string, data []byte, contentType, ext string) (Item, error) {
	if ext == "" {
		ext = ".bin"
	}
	name := keyHash(key) + ext
	if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o644); err != nil {
		return Item{}, err
	}
	it := Item{File: name, CachedAt: time.Now(), ContentType: contentType, Size: int64(len(data))}
	s.mu.Lock()
	old, had := s.items[key]
	s.items[key] = it
	err := s.saveLocked()
	s.mu.Unlock()
	if had && old.File != name {
		_ = os.Remove(filepath.Join(s.dir, old.File))
	}
	return it, err
}

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.items, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.manifest + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.manifest)
}

// Stats devuelve cantidad de entradas y bytes totales.
func (s *Store) Stats() (int, int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var total int64
	for _, it := range s.items {
		total += it.Size
	}
	return len(s.items), total
}
