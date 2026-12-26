// Recording front for the real local model in the acceptance deployment.
//
// It stands where the deployment's own inference server stands, under the name
// aiops-inference on port 8000, and forwards every request to the model. One
// line is written per request: the method, the path and the exact body. Headers
// are never written. A test reads the log to see what left the platform, and
// that nothing left it when a reading was stopped.
package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	upstream := strings.TrimRight(os.Getenv("UPSTREAM"), "/")
	if upstream == "" {
		os.Exit(1)
	}
	client := &http.Client{Timeout: 40 * time.Second}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		fmt.Printf("MODEL_REQUEST %s %s %s\n", r.Method, r.URL.RequestURI(), strings.ReplaceAll(strings.TrimSpace(string(body)), "\n", " "))
		req, err := http.NewRequestWithContext(r.Context(), r.Method, upstream+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		req.Header = r.Header.Clone()
		res, err := client.Do(req)
		if err != nil {
			fmt.Println("MODEL_UPSTREAM unreachable")
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		for k, v := range res.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	})
	if err := http.ListenAndServe(":8000", nil); err != nil {
		os.Exit(1)
	}
}
