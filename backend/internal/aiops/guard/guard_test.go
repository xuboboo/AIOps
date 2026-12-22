package guard

import (
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"testing"
)

func TestQuotesNestedAndOutbound(t *testing.T) {
	for _, test := range []struct{ text, tag string }{
		{`{"n":[{"pass\u0077ord":"synthetic"}]}`, "L4"},
		{"token=synthetic", "L4"}, {"postgres://example:user@db.invalid", "L4"},
		{"alice@example.test", "L3"}, {"192.0.2.2", "L2"}, {"清空目录", "write"}, {`{"broken":`, "unparsed"},
	} {
		if !slices.Contains(Classify(test.text), test.tag) {
			t.Fatal("missed", test.tag)
		}
	}
	valid := SafeRequest{1, []Fact{{"R1", "T02", "E1", "metric", "high"}}}
	if !Final(JSON(valid)) || Final([]byte(`{"facts":[],"extra":"x"}`)) {
		t.Fatal("outbound allowlist")
	}
	valid.Facts[0].Alias = "untrusted"
	if Final(JSON(valid)) {
		t.Fatal("invalid alias")
	}
	if Output([]byte(`{"code":"check_load","evidence":["E2"]}`), map[string]bool{"E1": true}) {
		t.Fatal("invented citation")
	}
}
