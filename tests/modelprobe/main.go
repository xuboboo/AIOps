// Independent HTTPS health endpoint for the disposable acceptance network.
// Record only counts. Reject inference and never echo content or headers.
package main

import (
	"crypto/subtle"
	"crypto/tls"
	"fmt"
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
		if r.Method != "GET" || r.URL.RequestURI() != "/ready" || r.ContentLength != 0 {
			fmt.Println("unexpected")
			w.WriteHeader(403)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+string(key))) != 1 {
			fmt.Println("unauthorized")
			w.WriteHeader(401)
			return
		}
		fmt.Println("probe")
		w.WriteHeader(204)
	})
	s := http.Server{Handler: h, Addr: ":8443", TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}, ReadTimeout: 3 * time.Second, WriteTimeout: 2 * time.Second, MaxHeaderBytes: 8192}
	if s.ListenAndServeTLS(dir+"tls.crt", dir+"tls.key") != nil {
		os.Exit(1)
	}
}
