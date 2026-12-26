// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package sonarr

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Estructura bencode mínima para generar un .torrent válido y "leerlo" de vuelta.
// El torrent es un envoltorio: los datos reales van en la clave x-puchflix y aria2
// descarga por HTTP (el torrent nunca se anuncia a peers).

// TorrentMeta es lo que viaja embebido en el .torrent generado.
type TorrentMeta struct {
	Hash    string `json:"hash"`
	DLURL   string `json:"url"`
	File    string `json:"file"`
	Server  string `json:"server"`
	Title   string `json:"title,omitempty"`
	Episode int    `json:"episode,omitempty"`
	Size    int64  `json:"size,omitempty"`
}

// Bencode codifica los tipos básicos: string, int, int64, []any, map[string]any.
func Bencode(v any) []byte {
	var b strings.Builder
	bencodeInto(&b, v)
	return []byte(b.String())
}

func bencodeInto(b *strings.Builder, v any) {
	switch x := v.(type) {
	case string:
		b.WriteString(strconv.Itoa(len(x)))
		b.WriteByte(':')
		b.WriteString(x)
	case []byte:
		b.WriteString(strconv.Itoa(len(x)))
		b.WriteByte(':')
		b.Write(x)
	case int:
		b.WriteByte('i')
		b.WriteString(strconv.Itoa(x))
		b.WriteByte('e')
	case int64:
		b.WriteByte('i')
		b.WriteString(strconv.FormatInt(x, 10))
		b.WriteByte('e')
	case []any:
		b.WriteByte('l')
		for _, e := range x {
			bencodeInto(b, e)
		}
		b.WriteByte('e')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('d')
		for _, k := range keys {
			bencodeInto(b, k)
			bencodeInto(b, x[k])
		}
		b.WriteByte('e')
	case map[string]string:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('d')
		for _, k := range keys {
			bencodeInto(b, k)
			bencodeInto(b, x[k])
		}
		b.WriteByte('e')
	default:
		bencodeInto(b, fmt.Sprint(x))
	}
}

// InfoDict arma el diccionario info del torrent (single file) y su hash SHA1 (info hash).
// "source" varía por servidor para que cada release tenga un info hash distinto.
func InfoDict(filename string, pieceLen int, source string, size int64) ([]byte, string) {
	if size <= 0 {
		size = 1
	}
	pieces := make([]byte, 20)
	info := map[string]any{
		"length":       size,
		"name":         filename,
		"piece length": pieceLen,
		"pieces":       pieces,
		"source":       source,
	}
	raw := Bencode(info)
	sum := sha1.Sum(raw)
	return raw, hex.EncodeToString(sum[:])
}

// BuildTorrent arma el .torrent completo con la metadata x-puchflix.
func BuildTorrent(meta TorrentMeta, pieceLen int) (torrent []byte, infoHash string) {
	info, hash := InfoDict(meta.File, pieceLen, meta.Server, meta.Size)
	meta.Hash = hash
	x := map[string]any{
		"hash":    hash,
		"url":     meta.DLURL,
		"file":    meta.File,
		"server":  meta.Server,
		"title":   meta.Title,
		"episode": meta.Episode,
	}
	var b strings.Builder
	b.WriteString("d")
	b.WriteString("8:announce")
	bencodeInto(&b, "http://127.0.0.1:1/announce")
	b.WriteString("4:info")
	b.Write(info)
	b.WriteString("10:x-puchflix")
	bencodeInto(&b, x)
	b.WriteString("e")
	return []byte(b.String()), hash
}

// ---------- parser bencode ----------

type bdec struct {
	s string
	i int
}

func (d *bdec) parse() (any, error) {
	if d.i >= len(d.s) {
		return nil, fmt.Errorf("bencode: fin inesperado")
	}
	switch d.s[d.i] {
	case 'i':
		end := strings.IndexByte(d.s[d.i:], 'e')
		if end < 0 {
			return nil, fmt.Errorf("bencode: entero sin fin")
		}
		n, err := strconv.ParseInt(d.s[d.i+1:d.i+end], 10, 64)
		if err != nil {
			return nil, err
		}
		d.i += end + 1
		return n, nil
	case 'l':
		d.i++
		var out []any
		for d.i < len(d.s) && d.s[d.i] != 'e' {
			v, err := d.parse()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		d.i++
		return out, nil
	case 'd':
		d.i++
		out := map[string]any{}
		for d.i < len(d.s) && d.s[d.i] != 'e' {
			k, err := d.parse()
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("bencode: clave no string")
			}
			v, err := d.parse()
			if err != nil {
				return nil, err
			}
			out[ks] = v
		}
		d.i++
		return out, nil
	default:
		c := strings.IndexByte(d.s[d.i:], ':')
		if c < 0 {
			return nil, fmt.Errorf("bencode: string sin ':'")
		}
		n, err := strconv.Atoi(d.s[d.i : d.i+c])
		if err != nil {
			return nil, err
		}
		start := d.i + c + 1
		if start+n > len(d.s) {
			return nil, fmt.Errorf("bencode: string cortado")
		}
		d.i = start + n
		return d.s[start : start+n], nil
	}
}

// ParseTorrent devuelve la metadata x-puchflix de un .torrent generado por nosotros.
func ParseTorrent(data []byte) (*TorrentMeta, error) {
	d := &bdec{s: string(data)}
	v, err := d.parse()
	if err != nil {
		return nil, err
	}
	root, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("torrent inválido")
	}
	x, ok := root["x-puchflix"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("torrent no contiene x-puchflix (no fue generado por puchflix-go)")
	}
	str := func(k string) string {
		s, _ := x[k].(string)
		return s
	}
	num := func(k string) int {
		switch n := x[k].(type) {
		case int64:
			return int(n)
		}
		return 0
	}
	m := &TorrentMeta{
		Hash:    str("hash"),
		DLURL:   str("url"),
		File:    str("file"),
		Server:  str("server"),
		Title:   str("title"),
		Episode: num("episode"),
	}
	if m.Hash == "" || m.DLURL == "" {
		return nil, fmt.Errorf("torrent sin datos de descarga")
	}
	return m, nil
}
