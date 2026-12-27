package web

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const SecretDir = "/run/secrets/"

func Read(name string) []byte { b, err := os.ReadFile(SecretDir + name); Must(err); return b }
func Roots() *x509.CertPool {
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(Read("ca.crt")) {
		panic("invalid trust root")
	}
	return ca
}
func MTLS() *tls.Config {
	pair, err := tls.LoadX509KeyPair(SecretDir+"tls.crt", SecretDir+"tls.key")
	Must(err)
	roots := Roots()
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, RootCAs: roots, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}
}
func Client() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: MTLS(), MaxIdleConnsPerHost: 12, IdleConnTimeout: 45 * time.Second, TLSHandshakeTimeout: 4 * time.Second}, Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func Peer(r *http.Request) (string, string) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return "", ""
	}
	cert := r.TLS.VerifiedChains[0][0]
	if len(cert.URIs) != 1 || Now().After(cert.NotAfter) || Now().Before(cert.NotBefore) {
		return "", ""
	}
	const prefix = "spiffe://aiops.local/module/"
	raw := cert.URIs[0].String()
	name := strings.TrimPrefix(raw, prefix)
	if raw == name || !validID.MatchString(name) {
		return "", ""
	}
	return name, Digest(cert.Raw)
}
func DBPool(ctx context.Context) *pgxpool.Pool {
	cfg, err := pgxpool.ParseConfig(strings.TrimSpace(string(Read("db_runtime"))))
	Must(err)
	cfg.MaxConns = 8
	cfg.MinConns = 0
	cfg.MaxConnLifetime = 30 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	Must(err)
	return pool
}
func Signal() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}
func Serve(ctx context.Context, address string, handler http.Handler, tlsConfig *tls.Config) {
	s := &http.Server{Handler: handler, Addr: address, TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = s.Shutdown(shutdown)
	}()
	log.Printf("listening %s", address)
	var err error
	if tlsConfig == nil {
		err = s.ListenAndServe()
	} else {
		err = s.ListenAndServeTLS("", "")
	}
	if !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
func Probe(args []string, addr string) {
	if len(args) < 2 || args[1] != "probe" {
		return
	}
	client := Client()
	res, err := client.Get("https://" + addr + "/readyz")
	if err != nil {
		fmt.Println("probe connection failed")
		os.Exit(1)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		os.Exit(1)
	}
	fmt.Printf("ready settings=%s\n", res.Header.Get("X-Settings-Version"))
	os.Exit(0)
}
