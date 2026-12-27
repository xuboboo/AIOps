package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// attestedPurposes are the modules that open an SSH session through an account.
var attestedPurposes = []string{"automation", "bastion", "delivery"}

// root is only attestable for the bastion module, where the policy,
// approval and session audit are mandatory. Automation and delivery keep
// their non-root invariant.
func attestNameAllowed(module, name string) bool {
	return module == "bastion" || name != "root"
}

// attestable reports the port of a server record that can carry a host
// attestation, or why it cannot. Address, port and region come from the record
// itself, so the attested identity is exactly the one targetv1 verifies later.
func attestable(server, account Record) (int, string) {
	if server.Kind != "server" || account.Kind != "account" {
		return 0, "只有服务器可以登记主机证明"
	}
	if server.State != "active" || account.State != "active" {
		return 0, "服务器或账号未启用"
	}
	ip, err := netip.ParseAddr(Str(server.Data, "address"))
	if err != nil || ip.Zone() != "" || !ip.IsPrivate() {
		return 0, "服务器的管理地址须为私网 IP，才能绑定主机指纹"
	}
	port, ok := server.Data["port"].(float64)
	if !ok || port < 1 || port > 65535 || port != float64(int(port)) {
		return 0, "服务器端口无效"
	}
	if Str(server.Data, "region") == "" {
		return 0, "服务器缺少网络区域"
	}
	return int(port), ""
}

func attestationRoutes(s *Server) {
	s.API("GET", "accounts/{id}/attestations", "account.attestation", func(r *Request) any {
		v := r.Get("account", r.Resource, "read")
		server := r.Get("", Str(v.Data, "resource_id"), "read")
		_, reason := attestable(server, v)
		var state struct {
			Items []M `json:"items"`
		}
		r.Platform("ssh/attestation", M{"server_id": server.ID, "account_id": v.ID, "group_id": v.Group}, &state)
		return M{"items": state.Items, "purposes": Strings(v.Data, "purposes"), "eligible": reason == "", "reason": reason,
			"server": M{"id": server.ID, "name": server.Name, "address": Str(server.Data, "address"), "port": server.Data["port"], "region": Str(server.Data, "region")}}
	})
	// The administrator confirms the fingerprint they verified out of band and
	// the principal the remote account accepts. Nothing here can change the
	// forced command the remote side enforces.
	s.API("POST", "accounts/{id}/attestations/{module}", "account.attest", func(r *Request) any {
		var in struct {
			HostKey   string `json:"host_key"`
			Principal string
			Days      int
		}
		r.Bind(&in)
		module := r.Param("module")
		v := r.Get("account", r.Resource, "read")
		server := r.Get("", Str(v.Data, "resource_id"), "read")
		port, reason := attestable(server, v)
		Require(OneOf(module, attestedPurposes...) && slices.Contains(Strings(v.Data, "purposes"), module), "账号未登记该用途")
		Require(attestNameAllowed(module, v.Name), "root 账号仅可用于堡垒机")
		Require(reason == "", reason)
		Permit(v.Group == server.Group)
		r.CanCreate("account", v.Group)
		credential := strings.TrimPrefix(Str(v.Data, "reference"), "vault:")
		Require(IsID(credential) && Str(v.Data, "consumer") != "", "账号未关联托管凭据")
		var out struct {
			Expires    time.Time `json:"expires_at"`
			Generation int       `json:"generation"`
		}
		r.Platform("ssh/attest", M{"server_id": server.ID, "account_id": v.ID, "group_id": v.Group, "module": module, "principal": in.Principal, "host_key": in.HostKey,
			"username": v.Name, "address": Str(server.Data, "address"), "port": port, "region": Str(server.Data, "region"),
			"credential_id": credential, "reference_consumer": v.Data["consumer"], "days": in.Days}, &out)
		r.Resource = v.ID
		return out
	})
	s.API("DELETE", "accounts/{id}/attestations/{module}", "account.attest", func(r *Request) any {
		module := r.Param("module")
		v := r.Get("account", r.Resource, "read")
		server := r.Get("", Str(v.Data, "resource_id"), "read")
		Require(OneOf(module, attestedPurposes...), "用途无效")
		Permit(v.Group == server.Group)
		r.CanCreate("account", v.Group)
		var out struct {
			Enabled bool `json:"enabled"`
		}
		r.Platform("ssh/attest", M{"server_id": server.ID, "account_id": v.ID, "group_id": v.Group, "module": module, "disable": true}, &out)
		return nil
	})
}
