package platform

import "testing"

func TestGlobalAlertmanagerPermissionsAreExact(t *testing.T) {
	for _, p := range []string{"alert.alertmanager.read", "alert.alertmanager.configure", "alert.alertmanager.silence"} {
		if !globalGroupPermission(p) {
			t.Errorf("%s should be allowed on a group resource", p)
		}
	}
	for _, p := range []string{"", "alert.alertmanager.create", "alert.alertmanager.delete", "alert.source.read", "alert.rule.read", "asset.server.read", "platform.group.read", "delivery.release.read"} {
		if globalGroupPermission(p) {
			t.Errorf("%s must not be allowed on a group resource", p)
		}
	}
}
