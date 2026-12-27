package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"runtime"
	"testing"
	"time"
)

func testArchive(files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0)})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestUnpackSourceRejectsTraversal(t *testing.T) {
	for _, name := range []string{"../escape", "/abs", "a/../../b", "a\\b"} {
		if err := unpackSource(testArchive(map[string]string{name: "x"}), t.TempDir()); err == nil {
			t.Errorf("unsafe archive path accepted: %q", name)
		}
	}
}

// TestNativeTree runs only in the real build-runner image (Linux with
// /usr/local/go/bin/go). It exercises an actual multi-file, module-aware
// compile with a generated parameter map.
func TestNativeTree(t *testing.T) {
	if runtime.GOOS != "linux" || !toolchain() {
		t.Skip("requires the build-runner Linux Go 1.26.12 toolchain")
	}
	archive := testArchive(map[string]string{
		"go.mod": "module example.test/app\n\ngo 1.24\n",
		"main.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(AIOpsBuildParams[\"version\"], helper()) }\n",
		"lib.go":  "package main\n\nfunc helper() string { return \"built\" }\n",
	})
	res := nativeTree(archive, ".", map[string]string{"version": "v1.2.3"})
	if res.Code != "" {
		t.Fatalf("nativeTree failed: %+v", res)
	}
	if len(res.Data) == 0 || res.Digest == "" {
		t.Fatal("nativeTree returned no binary or digest")
	}
}
