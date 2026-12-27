// Package deployassets embeds the deployment-owned catalogs and SQL migrations
// so the compose initializer can run without a read-only bind of the source tree.
//
// The files stay in their authoritative locations (backend/internal/*/module.json
// and the migrations directories). `scripts/bom.py` hashes every embedded file
// into deploy/bom.lock.json so the built initializer can be compared to the
// repository lock.
package deployassets

import "embed"

// Files contains all module manifests, every migration and the trusted service table.
//
//go:embed backend/internal/*/module.json backend/internal/*/migrations/*.sql backend/pkg/web/migrations/*.sql deploy/trusted-services.json
var Files embed.FS
