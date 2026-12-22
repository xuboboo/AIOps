package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

type Runtime struct {
	Version        int
	Settings       int
	Reconcile      int  `json:"reconcile_seconds"`
	OutboxSeconds  int  `json:"outbox_seconds"`
	OutboxLimit    int  `json:"outbox_limit"`
	Retries        int  `json:"max_retries"`
	Cleanup        int  `json:"cleanup_seconds"`
	LockMinutes    int  `json:"lock_minutes"`
	Failures       int  `json:"login_failures"`
	PasswordLength int  `json:"min_password"`
	Heartbeat      int  `json:"heartbeat_seconds"`
	MaxJobs        int  `json:"max_jobs"`
	Budget         int  `json:"max_investigation"`
	ExternalModels bool `json:"external_models"`
}

func (v Runtime) Valid() bool {
	return v.Version > 0 && v.Settings > 0 && v.Reconcile >= 1 && v.Reconcile <= 10 && v.OutboxSeconds > 0 && v.OutboxSeconds <= 60 && v.OutboxLimit > 0 && v.OutboxLimit <= 500 && v.Retries >= 1 && v.Retries <= 30 && v.Cleanup >= 1 && v.Cleanup <= 300 && v.LockMinutes > 0 && v.Failures >= 1 && v.Failures <= 20 && v.PasswordLength >= 12 && v.PasswordLength <= 64 && v.Heartbeat >= 5 && v.MaxJobs > 0 && v.Budget > 0
}

type Config struct {
	snapshot atomic.Pointer[Runtime]
	pool     *pgxpool.Pool
	name     string
}

func Watch(ctx context.Context, pool *pgxpool.Pool, name string) *Config {
	cfg := &Config{pool: pool, name: name}
	cfg.reload(ctx)
	go cfg.listen(ctx)
	return cfg
}
func (cfg *Config) load(ctx context.Context) (Runtime, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	current := "version"
	if cfg.name == "platform" {
		current = "(SELECT max(version) FROM platform_settings WHERE body ? 'title' AND body ? 'maintenance')"
	}
	var v Runtime
	var b []byte
	err := cfg.pool.QueryRow(ctx, "SELECT version,body,"+current+" FROM runtime_config WHERE EXISTS(SELECT 1 FROM migrations) ORDER BY version DESC LIMIT 1").Scan(&v.Version, &b, &v.Settings)
	if err != nil {
		return v, err
	}
	if json.Unmarshal(b, &v) != nil || !v.Valid() {
		return v, errors.New("invalid runtime configuration")
	}
	return v, nil
}
func (cfg *Config) reload(ctx context.Context) {
	v, err := cfg.load(ctx)
	if err != nil {
		cfg.snapshot.Store(nil)
		return
	}
	cfg.snapshot.Store(&v)
}
func (cfg *Config) listen(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := cfg.pool.Acquire(ctx)
		if err == nil {
			_, err = conn.Exec(ctx, "LISTEN "+cfg.name+"_settings_changed")
			for err == nil && ctx.Err() == nil {
				cfg.reload(ctx)
				d := time.Second
				if v := cfg.snapshot.Load(); v != nil {
					d = time.Duration(v.Reconcile) * time.Second
				}
				sub, cancel := context.WithTimeout(ctx, d)
				_, err = conn.Conn().WaitForNotification(sub)
				if sub.Err() == context.DeadlineExceeded {
					err = nil
				}
				cancel()
			}
			conn.Release()
		}
		cfg.snapshot.Store(nil)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
func (cfg *Config) Current() Runtime {
	v := cfg.snapshot.Load()
	if v == nil {
		Fail(503, "settings", "无法读取有效配置")
	}
	return *v
}
func (cfg *Config) Ready(ctx context.Context) bool {
	snap := cfg.snapshot.Load()
	if snap == nil {
		return false
	}
	loaded, err := cfg.load(ctx)
	return err == nil && loaded == *snap
}
func (cfg *Config) Probes(mux *http.ServeMux, check func(context.Context) bool) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { Write(w, 200, M{"alive": true}) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !cfg.Ready(r.Context()) || check != nil && !check(r.Context()) {
			Write(w, 503, M{"ready": false})
			return
		}
		snap := cfg.snapshot.Load()
		if snap == nil {
			Write(w, 503, M{"ready": false})
			return
		}
		w.Header().Set("X-Settings-Version", strconv.Itoa(snap.Settings))
		Write(w, 200, M{"ready": true, "config_version": snap.Version, "settings_version": snap.Settings})
	})
}
func (cfg *Config) Notify(c *C, version int) {
	c.Exec("SELECT pg_notify($1,$2)", cfg.name+"_settings_changed", fmt.Sprint(version))
}
