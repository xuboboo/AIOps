package bastion

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type sessionOccupancy struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Scopes []string `json:"scopes"`
}

func acquireSessionOccupancy(r *Request, server, job, group, delegation, mode string, ttl int) sessionOccupancy {
	if ttl < 30 {
		ttl = 30
	}
	if ttl > 3600 {
		ttl = 3600
	}
	var out sessionOccupancy
	r.System("occupancies/acquire", M{"group_id": group, "job_id": job, "delegation_id": delegation,
		"mode": mode, "scopes": []string{"server:" + server}, "ttl_seconds": ttl}, &out)
	return out
}

func settleSessionOccupancy(r *Request, row M, state, reason string) {
	id := Str(row, "occupancy_id")
	if id == "" {
		return
	}
	outcome := "succeeded"
	if OneOf(reason, "unknown", "disconnected", "connection", "storage") {
		outcome = "unknown"
	} else if state != "closed" {
		outcome = "denied"
	}
	var out sessionOccupancy
	r.System("occupancies/release", M{"occupancy_id": id, "job_id": Str(row, "id"), "outcome": outcome}, &out)
}
