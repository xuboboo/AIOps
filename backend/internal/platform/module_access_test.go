package platform

import "testing"

func TestStarterPermissions(t *testing.T) {
	for _, p := range []string{"asset.server.create", "aiops.group.analyze", "automation.group.jobs", "itsm.group.apply", "delivery.group.pipelines"} {
		if !starterPermission(p) {
			t.Errorf("expected starter %q", p)
		}
	}
	for _, p := range []string{"", "platform.group.create", "automation.group.run", "aiops.group.configure", "bastion.server.connect", "asset.server.read", "asset.group.create", "itsm.group.review", "delivery.pipeline.build", "knowledge.library.write", "module.*.create", "asset.x.create.more"} {
		if starterPermission(p) {
			t.Errorf("unexpected starter %q", p)
		}
	}
}
