package main

import (
	"github.com/xuboboo/AIOps/backend/internal/platform"
	"github.com/xuboboo/AIOps/backend/pkg/web"
	"os"
)

func main() {
	web.Probe(os.Args, "localhost:8443")
	ctx, cancel := web.Signal()
	defer cancel()
	pool := web.DBPool(ctx)
	defer pool.Close()
	key := web.Read("vault_key")
	if len(key) != 32 {
		panic("invalid vault key")
	}
	web.Serve(ctx, ":8443", platform.New(ctx, pool, key), web.MTLS())
}
