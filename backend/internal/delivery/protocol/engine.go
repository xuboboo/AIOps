package protocol

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"io"
	"strings"
)

type EngineRequest struct {
	Action string `json:"action"`
	Input  []byte `json:"input"`
	Digest string `json:"digest"`
}
type EngineResult struct {
	Data     []byte `json:"data,omitempty"`
	Code     string `json:"code"`
	Digest   string `json:"digest"`
	Manifest string `json:"manifest"`
}

func ELF(data []byte) bool {
	return len(data) >= 1024 && len(data) <= 3<<20 && bytes.Equal(data[:6], []byte{127, 'E', 'L', 'F', 2, 1}) && data[18] == 62 && data[19] == 0
}

// Extract only the descriptor, never paths. Check every content-addressed blob
// and compare the sole manifest with the BuildKit metadata supplied by the host.
func OCI(data []byte, manifest string) bool {
	if len(data) > 5<<20 || !HashRE.MatchString(manifest) {
		return false
	}
	files := map[string]bool{}
	var index struct{ Manifests []struct{ Digest string } }
	reader := tar.NewReader(bytes.NewReader(data))
	for i := 0; i < 64; i++ {
		h, err := reader.Next()
		if err == io.EOF {
			return len(index.Manifests) == 1 && index.Manifests[0].Digest == "sha256:"+manifest && files[manifest]
		}
		if err != nil || h.Size > 5<<20 {
			return false
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return false
		}
		b, e := io.ReadAll(reader)
		if e != nil {
			return false
		}
		name := strings.TrimPrefix(h.Name, "./")
		if name == "index.json" {
			if index.Manifests != nil || json.Unmarshal(b, &index) != nil {
				return false
			}
		} else if sum, ok := strings.CutPrefix(name, "blobs/sha256/"); ok {
			if !HashRE.MatchString(sum) || files[sum] || Digest(b) != sum {
				return false
			}
			files[sum] = true
		} else if !OneOf(name, "oci-layout", "manifest.json") {
			return false
		}
	}
	return false
}
