package bastion

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

// Only the public TLS gateway may upgrade. No cookies, URL tickets or
// authorization headers are forwarded into the session network.
func stream(s *Server) http.HandlerFunc {
	target := &url.URL{Scheme: "https", Host: "session-gateway:8081"}
	proxy := httputil.ReverseProxy{Transport: s.Client.Transport, Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(target)
		req.Out.URL.Path = "/connect"
		req.Out.Header.Del("Authorization")
		req.Out.Header.Del("Cookie")
	}}
	return func(w http.ResponseWriter, req *http.Request) {
		name, fp := Peer(req)
		if name != "gateway" || !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") || req.URL.RawQuery != "" || req.Header.Get("Sec-WebSocket-Protocol") != "" || !s.Config.Ready(req.Context()) {
			http.Error(w, "denied", 403)
			return
		}
		ok := false
		Background(func() {
			c := NewRequest(w, req, s.Pool, s.Name)
			c.Platform(s.Client, "peers/verify", M{"name": name, "fingerprint": fp}, nil, "")
			ok = true
		})
		if !ok {
			http.Error(w, "unavailable", 503)
			return
		}
		proxy.ServeHTTP(w, req)
	}
}
