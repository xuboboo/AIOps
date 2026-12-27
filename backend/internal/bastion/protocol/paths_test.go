package protocol

import "testing"

func TestSafePath(t *testing.T) {
	for _, tc := range []struct {
		root, name, want string
		ok               bool
	}{
		{"/srv/app", ".", "/srv/app", true},
		{"/srv/app", "sub/file.txt", "/srv/app/sub/file.txt", true},
		{"/srv/app", "../etc/passwd", "", false},
		{"/srv/app", "/srv/app/x", "/srv/app/x", true},
		{"/srv/app", "/srv/other", "", false},
		{"/", "/etc/hosts", "/etc/hosts", true},
		{"relative", "x", "", false},
		{"/srv", "a\x00b", "", false},
	} {
		got, ok := SafePath(tc.root, tc.name)
		if got != tc.want || ok != tc.ok {
			t.Errorf("SafePath(%q,%q)=%q,%v want %q,%v", tc.root, tc.name, got, ok, tc.want, tc.ok)
		}
	}
	if got := RelativePath("/srv/app", "/srv/app/sub/file.txt"); got != "sub/file.txt" {
		t.Fatal(got)
	}
	if got := RelativePath("/", "/etc/hosts"); got != "etc/hosts" {
		t.Fatal(got)
	}
}
