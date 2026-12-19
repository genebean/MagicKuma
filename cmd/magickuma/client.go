package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/genebean/magickuma/internal/magic"
)

func request(ctx context.Context, cmd, origin, tokenFile string, data []byte) error {
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("expected HTTPS origin")
	}
	method := "PUT"
	u.Path = "/api/v1/monitors"
	if cmd == "status" {
		method = "GET"
		u.Path = "/api/v1/status"
	}
	token, e := os.ReadFile(tokenFile)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(data))
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	h := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := h.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var problem struct{ Error, Message, Path string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&problem)
		err := fmt.Errorf("HTTP %d %s %s %s", resp.StatusCode, problem.Error, problem.Path, problem.Message)
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
			return errors.Join(errRejected, err)
		}
		return err
	}
	return printResponse(cmd, resp, os.Stdout)
}

// A reverse proxy may return an HTML login page with HTTP 200.
func printResponse(cmd string, resp *http.Response, out io.Writer) error {
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return errors.New("expected a MagicKuma JSON response; check the proxy route")
	}
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if len(b) > limit {
		return errors.New("response exceeds 4 MiB")
	}
	if cmd == "publish" {
		var receipt struct {
			AcceptedAt time.Time `json:"acceptedAt"`
			Changed    *bool     `json:"changed"`
		}
		if magic.Decode(b, &receipt) != nil || receipt.AcceptedAt.IsZero() || receipt.Changed == nil {
			return errors.New("missing or invalid MagicKuma publication receipt")
		}
	} else {
		var status struct {
			Last     *time.Time        `json:"lastPublication"`
			Stale    *bool             `json:"stale"`
			Declared *int              `json:"declared"`
			Pending  map[string]string `json:"pendingRetirement"`
		}
		if magic.Decode(b, &status) != nil || status.Last == nil || status.Stale == nil || status.Declared == nil || *status.Declared < 0 {
			return errors.New("missing or invalid MagicKuma status")
		}
	}
	_, err = out.Write(b)
	return err
}
