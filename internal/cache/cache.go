// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package cache

import (
	"sync"
	"time"
)

type entry struct {
	value  []byte
	expiry time.Time
}

// Cache es una caché en memoria con TTL y tope de entradas.
type Cache struct {
	mu      sync.RWMutex
	items   map[string]entry
	maxSize int
}

func New(maxSize int) *Cache {
	if maxSize <= 0 {
		maxSize = 512
	}
	return &Cache{items: map[string]entry{}, maxSize: maxSize}
}

func (c *Cache) Get(key string) ([]byte, bool) {
	c.mu.RLock()
	e, ok := c.items[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.expiry) {
		return nil, false
	}
	return e.value, true
}

func (c *Cache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.items)
}

func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = map[string]entry{}
}

func (c *Cache) Set(key string, value []byte, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.maxSize {
		now := time.Now()
		for k, v := range c.items {
			if now.After(v.expiry) {
				delete(c.items, k)
			}
		}
		if len(c.items) >= c.maxSize {
			// descarta la entrada más vieja por expiración
			var oldestKey string
			var oldest time.Time
			first := true
			for k, v := range c.items {
				if first || v.expiry.Before(oldest) {
					oldestKey, oldest, first = k, v.expiry, false
				}
			}
			delete(c.items, oldestKey)
		}
	}
	c.items[key] = entry{value: value, expiry: time.Now().Add(ttl)}
}
