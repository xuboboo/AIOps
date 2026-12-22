package platformv1

// SSHEndpoint is an attested destination. It includes no credential or
// reusable authorization. There is no interface accepting a client URL.
type SSHEndpoint struct {
	Server     string `json:"server_id"`
	Account    string `json:"account_id"`
	User       string `json:"username"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	HostKey    string `json:"host_key"`
	Region     string `json:"region"`
	Version    int    `json:"credential_version"`
	Generation int    `json:"generation"`
	Principal  string `json:"principal"`
}
type SSHQuery struct {
	Server  string `json:"server_id"`
	Account string `json:"account_id"`
	Group   string `json:"group_id"`
}
type SSHCertRequest struct {
	Endpoint   SSHEndpoint `json:"endpoint"`
	Job        string      `json:"job_id"`
	Delegation string      `json:"delegation_id"`
	Claim      *Claim      `json:"claim,omitempty"`
	Public     []byte      `json:"public_key"`
}
