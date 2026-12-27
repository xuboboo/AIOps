package controlledssh

import "testing"

func TestPublishDirectory(t *testing.T) {
	for _, raw := range []string{"/artifacts", "/opt/apps/service", "/srv/release/2026"} {
		if !publishDirectory(raw) {
			t.Errorf("canonical publish directory rejected: %q", raw)
		}
	}
	for _, raw := range []string{"/", "", "relative", "/opt/../etc", "/opt//app/", "/opt/app\n"} {
		if publishDirectory(raw) {
			t.Errorf("unsafe publish directory accepted: %q", raw)
		}
	}
}
