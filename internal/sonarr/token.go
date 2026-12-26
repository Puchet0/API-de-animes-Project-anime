// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package sonarr

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// Payload describe una descarga a resolver por /api/v1/dl.
type Payload struct {
	Server   string `json:"s"`
	URL      string `json:"u"`
	Filename string `json:"f"`
	Title    string `json:"t,omitempty"`
	Episode  int    `json:"e,omitempty"`
}

// Sign firma el payload: base64url(json) + "." + hmac-sha256 hex.
func Sign(secret string, p Payload) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(b)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

// Verify valida la firma y devuelve el payload.
func Verify(secret, token string) (*Payload, error) {
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return nil, fmt.Errorf("token inválido")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	if !hmac.Equal([]byte(sig), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return nil, fmt.Errorf("firma inválida")
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, err
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// SafeFilename deja un nombre de archivo apto para Sonarr/aria2.
func SafeFilename(s string) string {
	repl := strings.NewReplacer("/", " ", "\\", " ", ":", " -", "*", "", "?", "", "\"", "", "<", "", ">", "", "|", "", "\n", " ", "\r", " ")
	out := strings.Join(strings.Fields(repl.Replace(s)), " ")
	if out == "" {
		out = "video"
	}
	if len(out) > 180 {
		out = out[:180]
	}
	return out
}
