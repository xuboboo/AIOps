package knowledge

import (
	"strings"
	"testing"
)

func TestStableLineLocation(t *testing.T) {
	text := "# 排查\r\n## 连接池\n```sh\n# 忽略\n```\nERROR_403\n# 尾声\n"
	h, b := parseLines("md", text)
	if len(h) != 8 || h[5] != "排查 / 连接池" || h[6] != "尾声" || strings.Join(b, "\n") != text {
		t.Fatal(h)
	}
	h, _ = parseLines("txt", text)
	if h[0] != "" {
		t.Fatal("txt parsed as markdown")
	}
	if !strings.Contains(clip(strings.Repeat("温度", 500)+"FAIL", "fail", 64), "FAIL") {
		t.Fatal("lost match")
	}
}
func TestNoCombiningGroupsAcrossAncestors(t *testing.T) {
	s := scope{groups: []string{"a", "b"}, folders: map[string]map[string]any{"p": {"name": "a", "restricted_to": []string{"a"}}, "c": {"parent": "p", "name": "b", "restricted_to": []string{"b"}}}}
	if _, ok := s.path("c", nil); ok {
		t.Fatal("mixed rights")
	}
	if p, ok := s.path("p", []string{"a"}); !ok || p != "a" {
		t.Fatal(p)
	}
}
