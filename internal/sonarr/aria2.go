// API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
package sonarr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Aria2 habla JSON-RPC con el aria2 del servidor (ARIA2_RPC_URL / ARIA2_RPC_SECRET).
type Aria2 struct {
	URL    string
	Secret string
	HTTP   *http.Client
}

type Aria2File struct {
	Index           string `json:"index"`
	Path            string `json:"path"`
	Length          string `json:"length"`
	CompletedLength string `json:"completedLength"`
	Selected        string `json:"selected"`
}

type Aria2Status struct {
	GID             string      `json:"gid"`
	Status          string      `json:"status"`
	TotalLength     string      `json:"totalLength"`
	CompletedLength string      `json:"completedLength"`
	DownloadSpeed   string      `json:"downloadSpeed"`
	ErrorMessage    string      `json:"errorMessage"`
	Files           []Aria2File `json:"files"`
}

func NewAria2(rpcURL, secret string) *Aria2 {
	return &Aria2{URL: rpcURL, Secret: secret, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (a *Aria2) Configured() bool { return a != nil && strings.TrimSpace(a.URL) != "" }

func (a *Aria2) params(extra ...any) []any {
	out := []any{}
	if a.Secret != "" {
		out = append(out, "token:"+a.Secret)
	}
	return append(out, extra...)
}

func (a *Aria2) call(ctx context.Context, method string, extra ...any) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "puchflix",
		"method":  method,
		"params":  a.params(extra...),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("aria2: respuesta inválida (%d): %.120s", resp.StatusCode, raw)
	}
	if envelope.Error != nil {
		return nil, fmt.Errorf("aria2: %s", envelope.Error.Message)
	}
	return envelope.Result, nil
}

func (a *Aria2) Version(ctx context.Context) (string, error) {
	raw, err := a.call(ctx, "aria2.getVersion")
	if err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(raw, &v)
	return v.Version, nil
}

func (a *Aria2) AddURI(ctx context.Context, uri string, opts map[string]string) (string, error) {
	raw, err := a.call(ctx, "aria2.addUri", []string{uri}, opts)
	if err != nil {
		return "", err
	}
	var gid string
	_ = json.Unmarshal(raw, &gid)
	return gid, nil
}

func (a *Aria2) TellStatus(ctx context.Context, gid string) (*Aria2Status, error) {
	raw, err := a.call(ctx, "aria2.tellStatus", gid)
	if err != nil {
		return nil, err
	}
	var st Aria2Status
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (a *Aria2) tellList(ctx context.Context, method string, extra ...any) ([]Aria2Status, error) {
	raw, err := a.call(ctx, method, extra...)
	if err != nil {
		return nil, err
	}
	var list []Aria2Status
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (a *Aria2) TellActive(ctx context.Context) ([]Aria2Status, error) {
	return a.tellList(ctx, "aria2.tellActive")
}

func (a *Aria2) TellWaiting(ctx context.Context) ([]Aria2Status, error) {
	return a.tellList(ctx, "aria2.tellWaiting", 0, 1000)
}

func (a *Aria2) TellStopped(ctx context.Context) ([]Aria2Status, error) {
	return a.tellList(ctx, "aria2.tellStopped", 0, 1000)
}

func (a *Aria2) Remove(ctx context.Context, gid string) error {
	_, err := a.call(ctx, "aria2.forceRemove", gid)
	return err
}

func (a *Aria2) RemoveResult(ctx context.Context, gid string) error {
	_, err := a.call(ctx, "aria2.removeDownloadResult", gid)
	return err
}

func (a *Aria2) Pause(ctx context.Context, gid string) error {
	_, err := a.call(ctx, "aria2.forcePause", gid)
	return err
}

func (a *Aria2) Unpause(ctx context.Context, gid string) error {
	_, err := a.call(ctx, "aria2.unpause", gid)
	return err
}
