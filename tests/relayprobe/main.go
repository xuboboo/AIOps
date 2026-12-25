// Independent HTTPS relay and probe endpoint for the disposable acceptance
// network. Records counts only. Never echoes content or headers.
package main

import (
	"crypto/subtle"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

func main() {
	const dir = "/run/secrets/"
	key, err := os.ReadFile(dir + "key")
	if err != nil || len(key) < 24 {
		os.Exit(1)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+string(key))) != 1 {
			fmt.Println("unauthorized")
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.RequestURI() == "/ready":
			fmt.Println("probe")
			w.WriteHeader(204)
		case r.Method == "POST" && r.URL.RequestURI() == "/deliver" && r.Header.Get("Idempotency-Key") != "":
			io.Copy(io.Discard, io.LimitReader(r.Body, 64<<10))
			fmt.Println("deliver")
			w.WriteHeader(202)
		default:
			fmt.Println("unexpected")
			w.WriteHeader(403)
		}
	})
	s := http.Server{Handler: h, Addr: ":8443", TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}, ReadTimeout: 3 * time.Second, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 2 * time.Second, MaxHeaderBytes: 8192}
	if s.ListenAndServeTLS(dir+"tls.crt", dir+"tls.key") != nil {
		os.Exit(1)
	}
}
