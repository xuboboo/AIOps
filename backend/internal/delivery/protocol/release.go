package protocol

import p "github.com/xuboboo/AIOps/backend/pkg/platformv1"

type ReleaseInput struct {
	Endpoint    p.SSHEndpoint `json:"endpoint"`
	Application string        `json:"application_id"`
	Environment string        `json:"environment_id"`
	Directory   string        `json:"directory"`
	Previous    string        `json:"previous"`
	Digest      string        `json:"digest"`
	Content     []byte        `json:"content"`
}
type ReleaseOutput struct {
	Claim  p.Claim `json:"claim"`
	Code   string  `json:"code"`
	Digest string  `json:"digest"`
}
