// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package util

import (
	"encoding/json"
	"net/url"
	"path"
	"strings"
	"unicode"
)

// Balanced devuelve la sección balanceada que empieza en start (que debe ser open),
// respetando strings JSON/JS y escapes. Devuelve "" si no está balanceada.
func Balanced(s string, start int, open, close byte) string {
	if start < 0 || start >= len(s) || s[start] != open {
		return ""
	}
	depth := 0
	var quote byte
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return ""
}

// SectionAfter busca `marker` y devuelve la sección balanceada que abre con `open`.
func SectionAfter(s, marker string, open, close byte) string {
	idx := strings.Index(s, marker)
	if idx < 0 {
		return ""
	}
	start := idx + len(marker)
	for start < len(s) && s[start] != open {
		if s[start] != ' ' && s[start] != '\t' && s[start] != '\r' && s[start] != '\n' && s[start] != ':' {
			return ""
		}
		start++
	}
	if start >= len(s) {
		return ""
	}
	return Balanced(s, start, open, close)
}

// SvelteData extrae el literal `data: [...]` de kit.start(...) de una página SvelteKit.
func SvelteData(html string) string {
	idx := strings.Index(html, "kit.start(")
	if idx < 0 {
		return ""
	}
	return SectionAfter(html[idx:], "data:", '[', ']')
}

// UnescapeJS convierte escapes básicos de un string JS a su valor real.
func UnescapeJS(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'u':
				if i+4 < len(s) {
					i += 4
				}
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ParseJSONLoose intenta parsear un literal JSON/JS laxo: quotes simples, comas finales, void 0.
func ParseJSONLoose(lit string) (any, error) {
	fixed := strings.ReplaceAll(lit, "void 0", "null")
	// comas finales antes de ] o }
	fixed = strings.ReplaceAll(fixed, ",]", "]")
	fixed = strings.ReplaceAll(fixed, ",}", "}")
	var v any
	if err := json.Unmarshal([]byte(fixed), &v); err == nil {
		return v, nil
	}
	// quotes simples → dobles (solo si no contiene dobles)
	if strings.Contains(fixed, "'") && !strings.Contains(fixed, `"`) {
		fixed = strings.ReplaceAll(fixed, "'", `"`)
		if err := json.Unmarshal([]byte(fixed), &v); err == nil {
			return v, nil
		}
	}
	return nil, json.Unmarshal([]byte(fixed), &v)
}

var accentReplacer = strings.NewReplacer(
	"á", "a", "à", "a", "ä", "a", "â", "a", "ã", "a",
	"é", "e", "è", "e", "ë", "e", "ê", "e",
	"í", "i", "ì", "i", "ï", "i", "î", "i",
	"ó", "o", "ò", "o", "ö", "o", "ô", "o", "õ", "o",
	"ú", "u", "ù", "u", "ü", "u", "û", "u",
	"ñ", "n", "ç", "c",
	"Á", "a", "É", "e", "Í", "i", "Ó", "o", "Ú", "u", "Ñ", "n", "Ç", "c",
)

// Normalize pasa a minúsculas, quita acentos y deja solo letras y números separados por espacios.
func Normalize(s string) string {
	s = accentReplacer.Replace(strings.ToLower(s))
	var b strings.Builder
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

var stopwords = map[string]bool{
	"the": true, "and": true, "of": true, "no": true, "wa": true, "ga": true, "wo": true,
	"season": true, "part": true, "cour": true, "ova": true, "ona": true, "movie": true,
	"de": true, "la": true, "el": true, "los": true, "las": true, "en": true, "y": true,
	"a": true,
}

// Tokens separa en tokens significativos (>=3 chars, sin stopwords).
func Tokens(s string) []string {
	var out []string
	for _, t := range strings.Fields(Normalize(s)) {
		if len(t) < 3 || stopwords[t] {
			continue
		}
		out = append(out, t)
	}
	return out
}

// TitlesMatch compara dos títulos de forma difusa (romaji vs inglés, signos, acentos).
func TitlesMatch(a, b string) bool {
	na, nb := Normalize(a), Normalize(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb || strings.Contains(na, nb) || strings.Contains(nb, na) {
		return true
	}
	// mismo título con/sin espacios: "DAN DA DAN" == "Dandadan"
	ca, cb := strings.ReplaceAll(na, " ", ""), strings.ReplaceAll(nb, " ", "")
	if ca == cb {
		return true
	}
	if min(len(ca), len(cb)) >= 4 && (strings.Contains(ca, cb) || strings.Contains(cb, ca)) {
		return true
	}
	ta, tb := Tokens(a), Tokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	set := make(map[string]bool, len(ta))
	for _, t := range ta {
		set[t] = true
	}
	matched, matchedLen := 0, 0
	for _, t := range tb {
		if set[t] {
			matched++
			matchedLen += len(t)
			continue
		}
		// coincidencia parcial por prefijo (frieren/frieren2, kimetsu/kimetsu2)
		for _, x := range ta {
			if len(x) >= 4 && len(t) >= 4 &&
				strings.HasPrefix(x, t[:4]) && strings.HasPrefix(t, x[:4]) {
				matched++
				matchedLen += min(len(x), len(t))
				break
			}
		}
	}
	base := len(ta)
	if len(tb) < base {
		base = len(tb)
	}
	// tokens muy cortos (<=3: "dan", "ova"…) no alcanzan para dar por bueno un título:
	// evita que "DAN DA DAN" empareje con "Grow Up Show: Himiwari no Circus-dan".
	return float64(matched)/float64(base) >= 0.6 && matchedLen >= 4
}

// SlugFromURL devuelve el último segmento no numérico de la ruta.
func SlugFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	clean := strings.TrimSuffix(u.Path, "/")
	segs := strings.Split(clean, "/")
	for i := len(segs) - 1; i >= 0; i-- {
		s := segs[i]
		if s == "" {
			continue
		}
		if isNumeric(s) {
			continue
		}
		return strings.TrimSuffix(s, ".html")
	}
	return ""
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// Absolutize resuelve una URL relativa contra una base.
func Absolutize(base, ref string) string {
	if ref == "" {
		return ""
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// Ext devuelve la extensión sin punto (para nombres de archivo).
func Ext(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return strings.TrimPrefix(path.Ext(u.Path), ".")
	}
	return ""
}

// LatinLookalikes reemplaza letras cirílicas/griegas visualmente equivalentes a latinas
// (AniList escribe "PSYЯEN" con Я cirílica).
func LatinLookalikes(value string) string {
	return strings.NewReplacer(
		"Я", "R", "А", "A", "В", "B", "Е", "E", "К", "K", "М", "M", "Н", "H",
		"О", "O", "Р", "P", "С", "C", "Т", "T", "У", "Y", "Х", "X",
		"Α", "A", "Β", "B", "Ε", "E", "Ζ", "Z", "Η", "H", "Ι", "I", "Κ", "K",
		"Μ", "M", "Ν", "N", "Ο", "O", "Ρ", "P", "Τ", "T", "Υ", "Y", "Χ", "X",
	).Replace(value)
}

// FindMp4URL busca una URL http(s) que termine en .mp4 como extensión real
// (no en un host como www.mp4upload.com).
func FindMp4URL(s string) string {
	const needle = ".mp4"
	for from := 0; ; {
		idx := strings.Index(s[from:], needle)
		if idx < 0 {
			return ""
		}
		end := from + idx + len(needle)
		okDelim := end >= len(s)
		if !okDelim {
			c := s[end]
			okDelim = !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.')
		}
		if okDelim {
			head := s[:from+idx]
			if h := strings.LastIndex(head, "http"); h >= 0 {
				cand := s[h:end]
				if !strings.ContainsAny(cand, " 	\r\n\"'<>\\") {
					return cand
				}
			}
		}
		from += idx + 1
	}
}
