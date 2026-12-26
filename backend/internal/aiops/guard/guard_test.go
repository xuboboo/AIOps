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

// A model may wrap its reading in words; it may not add a field, cite what it
// was not given, answer twice, or return anything but the three readings.
func TestInterpret(t *testing.T) {
	known := map[string]bool{"E1": true, "E3": true}
	code, evidence, ok := Interpret([]byte("结论如下：\n```json\n{\"code\":\"verify_dependency\",\"evidence\":[\"E3\",\"E1\"]}\n```"), known)
	if !ok || code != "verify_dependency" || !slices.Equal(evidence, []string{"E3", "E1"}) {
		t.Fatal(code, evidence, ok)
	}
	if code, evidence, ok := Interpret([]byte(`{"code":"insufficient","evidence":[]}`), known); !ok || code != "insufficient" || len(evidence) != 0 {
		t.Fatal(code, evidence, ok)
	}
	for _, raw := range []string{
		`{"code":"check_load","evidence":["E2"]}`,
		`{"code":"restart","evidence":["E1"]}`,
		`{"code":"check_load","evidence":["E1"],"note":"x"}`,
		`{"code":"insufficient","evidence":["E1"],"command":"ls"}`,
		`{"code":"check_load","evidence":["E1","E3","E1","E3"]}`,
		`{"code":"check_load"}`,
		`{"code":"check_load","evidence":["E1"]} {"code":"insufficient","evidence":[]}`,
		`没有结论`,
		``,
	} {
		if _, _, ok := Interpret([]byte(raw), known); ok {
			t.Fatal("accepted", raw)
		}
	}
	// What a run sends is the same set of facts Final accepts, one by one.
	if !Eligible(Fact{"R1", "T02", "E1", "metric", "high"}) || !Eligible(Fact{"R2", "T05", "E4", "alert", "recovered"}) {
		t.Fatal("eligible fact refused")
	}
	for _, f := range []Fact{{"host-01", "T02", "E1", "metric", "high"}, {"R1", "T01", "E1", "metric", "high"}, {"R1", "T02", "E1", "document", "high"}, {"R1", "T02", "E1", "metric", "up"}, {"R1", "T07", "E9", "document", ""}} {
		if Eligible(f) {
			t.Fatal("ineligible fact accepted", f)
		}
	}
}
