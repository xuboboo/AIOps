package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunSecretsInitializesAlertmanagerAndReusesOperatorConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ADMIN_INITIAL_PASSWORD", "Initial-Passw0rd-For-Test!")
	t.Setenv("ADMIN_USERNAME", "admin")
	if err := runSecrets(root); err != nil {
		t.Fatalf("runSecrets: %v", err)
	}
	dir := filepath.Join(root, "alertmanager")
	tokenPath := filepath.Join(dir, "webhook-token")
	configPath := filepath.Join(dir, "config", "alertmanager.yml")
	token1, err := os.ReadFile(tokenPath)
	if err != nil || len(strings.TrimSpace(string(token1))) < 24 {
		t.Fatalf("webhook token not initialized: %v (len %d)", err, len(strings.TrimSpace(string(token1))))
	}
	config1, err := os.ReadFile(configPath)
	if err != nil || !strings.Contains(string(config1), "aiops_null") {
		t.Fatalf("bootstrap config missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); err != nil {
		t.Fatalf("alertmanager storage dir missing: %v", err)
	}
	// T05 replaces this file with a UI-managed policy. Re-running init-secrets
	// must not overwrite the generated config or rotate the bearer token.
	const managed = "global:\n  resolve_timeout: 5m\nroute:\n  receiver: t05_managed_test\nreceivers:\n  - name: t05_managed_test\n"
	if err := os.WriteFile(configPath, []byte(managed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runSecrets(root); err != nil {
		t.Fatalf("second runSecrets: %v", err)
	}
	config2, _ := os.ReadFile(configPath)
	token2, _ := os.ReadFile(tokenPath)
	if string(config2) != managed || string(token1) != string(token2) {
		t.Fatal("re-running secrets overwrote the T05-managed Alertmanager config or rotated its token")
	}
}
