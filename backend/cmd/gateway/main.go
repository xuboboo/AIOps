// The gateway is the only public listener. The catalog can select installed
// service names only. It cannot supply a URL, executable rule or filesystem path.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

type Route struct {
	ID        string
	Port      int
	Callbacks []string
}

var serviceID = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)

type proxy struct {
	client *http.Client
	assets http.Handler
}

func (p *proxy) routes(ctx context.Context) ([]Route, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://platform:8443/internal/platform/v1/routes", nil)
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("catalog unavailable")
	}
	var out []Route
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out)
	return out, err
}
func validPath(r *http.Request) bool {
	s := r.URL.Path
	return r.URL.RawPath == "" && !strings.ContainsAny(s, "\\\x00%") && !strings.Contains(s, "//") &&
		(s == "/" || path.Clean(s) == strings.TrimSuffix(s, "/"))
}
func selectRoute(s string, routes []Route) string {
	for _, route := range routes {
		if !serviceID.MatchString(route.ID) || route.Port != 8080 {
			continue
		}
		prefix := "/api/" + route.ID + "/v1/"
		if strings.HasPrefix(s, prefix) && len(s) > len(prefix) {
			return route.ID + ":8080"
		}
		for _, callback := range route.Callbacks {
			if s == callback && strings.HasPrefix(s, "/hooks/"+route.ID+"/") {
				return route.ID + ":8080"
			}
		}
	}
	return ""
}
func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := RequestID(r)
	inbound := "https"
	wsScheme := "wss"
	if r.TLS == nil {
		inbound = "http"
		wsScheme = "ws"
	}
	w.Header().Set("X-Request-ID", id)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; connect-src 'self' "+wsScheme+"://"+r.Host)
	deny := func(code int) {
		Write(w, code, Problem{Status: code, Code: "gateway.route.denied", Message: http.StatusText(code), RequestID: id})
	}
	if !validPath(r) {
		deny(400)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin != inbound+"://"+r.Host {
			deny(403)
			return
		}
	}
	s := r.URL.Path
	host := ""
	switch {
	case strings.HasPrefix(s, "/api/v1/"):
		host = "platform:8443"
	case strings.HasPrefix(s, "/api/") || strings.HasPrefix(s, "/hooks/"):
		routes, err := p.routes(r.Context())
		if err != nil {
			deny(503)
			return
		}
		host = selectRoute(s, routes)
		if host == "" {
			deny(404)
			return
		}
	case strings.HasPrefix(s, "/internal") || strings.HasPrefix(s, "/health") || strings.HasPrefix(s, "/ready") || s == "/modules.json":
		deny(404)
		return
	default:
		if r.Method != "GET" && r.Method != "HEAD" {
			deny(405)
			return
		}
		if strings.HasPrefix(s, "/assets/") && path.Ext(s) != "" {
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
			p.assets.ServeHTTP(w, r)
			return
		}
		if path.Ext(s) != "" {
			deny(404)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, "/www/index.html")
		return
	}
	if r.ContentLength > 8<<20 {
		deny(413)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	for key := range r.Header {
		switch strings.ToLower(key) {
		case "authorization", "accept", "content-type", "content-length", "if-match", "idempotency-key", "user-agent", "sec-websocket-key", "sec-websocket-version", "sec-websocket-protocol", "upgrade", "connection", "x-hub-signature-256", "x-github-delivery", "x-github-event", "x-event-id", "x-signature", "x-timestamp", "content-encoding":
		case "cookie":
			if !strings.HasPrefix(s, "/api/v1/auth/") {
				r.Header.Del(key)
			}
		default:
			r.Header.Del(key)
		}
	}
	target := &url.URL{Scheme: "https", Host: host}
	forward := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Header.Set("X-Request-ID", id)
			pr.Out.Header.Set("X-Forwarded-Proto", inbound)
		},
		Transport: p.client.Transport, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { deny(503) },
	}
	forward.ServeHTTP(w, r)
}

func gatewayScheme() string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("AIOPS_GATEWAY_SCHEME")), "https") {
		return "https"
	}
	return "http"
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "probe" {
		scheme := gatewayScheme()
		client := &http.Client{Timeout: 4 * time.Second}
		if scheme == "https" {
			client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: Roots(), MinVersion: tls.VersionTLS12}}
		}
		res, err := client.Get(scheme + "://localhost/api/v1/auth/options")
		if err != nil || res.StatusCode != 200 {
			os.Exit(1)
		}
		res.Body.Close()
		return
	}
	ctx, cancel := Signal()
	defer cancel()
	p := &proxy{client: Client(), assets: http.FileServer(http.Dir("/www"))}
	if gatewayScheme() == "https" {
		pair, err := tls.LoadX509KeyPair(SecretDir+"public.crt", SecretDir+"public.key")
		Must(err)
		Serve(ctx, ":443", p, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
		return
	}
	Serve(ctx, ":80", p, nil)
}
