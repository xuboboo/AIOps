package module

import . "github.com/xuboboo/AIOps/backend/pkg/web"

func (r *Request) ConfigureHook(kind, id, ref, method string) {
	r.Platform("hooks/configure", M{"item": r.Item(kind, "manage", id), "reference": ref, "method": method}, nil)
}
func (r *Request) VerifyHook(id string) {
	Permit(r.Peer == "gateway")
	signature := r.R.Header.Get("X-Signature")
	if signature == "" {
		signature = r.R.Header.Get("X-Hub-Signature-256")
	}
	Require(len(r.Raw()) <= 4<<20, "回调报文过大")
	r.Platform("hooks/verify", M{"id": id, "payload": r.Raw(), "signature": signature, "timestamp": r.R.Header.Get("X-Timestamp")}, nil)
}
