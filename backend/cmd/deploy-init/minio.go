package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func mcBinary() string {
	if p := os.Getenv("AIOPS_MC"); p != "" {
		return p
	}
	return "/mc"
}

func redact(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}

type mcRunner struct {
	ctx     context.Context
	binary  string
	env     []string
	secrets []string
}

func newMCRunner(root string) (*mcRunner, error) {
	rootUser, err := readSecretTrim(root, "minio/root-user")
	if err != nil {
		return nil, fmt.Errorf("read minio root user: %w", err)
	}
	rootPassword, err := readSecretTrim(root, "minio/root-password")
	if err != nil {
		return nil, fmt.Errorf("read minio root password: %w", err)
	}
	host := "https://" + url.UserPassword(rootUser, rootPassword).String() + "@minio:9000"
	env := append(os.Environ(),
		"MC_HOST_local="+host,
		"SSL_CERT_FILE="+filepath.Join(root, "minio", "ca.crt"),
		"MC_CONFIG_DIR=/tmp/mc",
		"HOME=/tmp",
	)
	return &mcRunner{ctx: context.Background(), binary: mcBinary(), env: env, secrets: []string{rootPassword}}, nil
}

// run executes mc with fixed arguments (never a shell). The stderr returned to
// the caller is redacted; callers only print it after redaction.
func (m *mcRunner) run(stdin string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(m.ctx, m.binary, args...)
	cmd.Env = m.env
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := redact(stdout.String(), m.secrets...)
	errText := redact(stderr.String(), m.secrets...)
	return out, errText, err
}

func (m *mcRunner) must(args ...string) error {
	_, stderr, err := m.run("", args...)
	if err != nil {
		return fmt.Errorf("mc %s failed: %s", args[0], shortError(stderr, err))
	}
	return nil
}

func (m *mcRunner) exists(args ...string) bool {
	_, _, err := m.run("", args...)
	return err == nil
}

func shortError(stderr string, err error) string {
	line := strings.TrimSpace(stderr)
	if i := strings.LastIndex(line, "\n"); i >= 0 {
		line = line[i+1:]
	}
	if len(line) > 220 {
		line = line[:220]
	}
	if line == "" {
		if err != nil {
			return err.Error()
		}
		return "unknown error"
	}
	return line
}

func storagePolicy(name string) map[string]any {
	bucket := "aiops-" + name
	statements := []any{
		map[string]any{
			"Effect":   "Allow",
			"Action":   []string{"s3:GetBucketLocation", "s3:ListBucket"},
			"Resource": []string{"arn:aws:s3:::" + bucket},
		},
		map[string]any{
			"Effect":   "Allow",
			"Action":   []string{"s3:GetObject", "s3:PutObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"},
			"Resource": []string{"arn:aws:s3:::" + bucket + "/*"},
		},
	}
	if name == "bastion" {
		statements = append(statements, map[string]any{
			"Effect":   "Allow",
			"Action":   []string{"s3:DeleteObject"},
			"Resource": []string{"arn:aws:s3:::" + bucket + "/casts/*"},
		})
	}
	return map[string]any{"Version": "2012-10-17", "Statement": statements}
}

// runMinIO is the one-shot `minio-init` job. It waits for MinIO to answer its
// TLS readiness endpoint, then provisions exactly the buckets, users and
// policies that scripts/shared.py initialize() creates. All steps are
// idempotent so the job can run on every `docker compose up`.
func runMinIO(root string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	m, err := newMCRunner(root)
	if err != nil {
		return err
	}
	m.ctx = ctx
	if err := os.MkdirAll("/tmp/mc", 0o700); err != nil && !errors.Is(err, os.ErrPermission) {
		// /tmp is a tmpfs in the compose init container; a pre-existing but
		// unwritable directory is reported with a clean error below.
		return fmt.Errorf("create mc config directory: %w", err)
	}

	// Wait for the MinIO service (the compose healthcheck normally already did).
	ready := false
	for attempt := 0; attempt < 60; attempt++ {
		if ctx.Err() != nil {
			break
		}
		if _, _, err := m.run("", "ready", "local"); err == nil {
			ready = true
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	if !ready {
		return errors.New("minio did not become ready (check the minio service logs)")
	}

	// Old deployments may still have these storage users; d0 disabled them.
	for _, name := range RetiredStore {
		user := "app-" + name
		if m.exists("admin", "user", "info", "local", user) {
			if _, stderr, err := m.run("", "admin", "user", "disable", "local", user); err != nil {
				return fmt.Errorf("disable retired storage user %s: %s", user, shortError(stderr, err))
			}
		}
	}

	for _, name := range StoreModules {
		bucket := "aiops-" + name
		user := "app-" + name
		secret, err := readSecretTrim(root, "install/storage-"+name)
		if err != nil {
			return fmt.Errorf("read storage credential for %s: %w", name, err)
		}
		m.secrets = append(m.secrets, secret)
		if err := m.must("mb", "--ignore-existing", "local/"+bucket); err != nil {
			return err
		}
		policy, err := json.Marshal(storagePolicy(name))
		if err != nil {
			return err
		}
		policyFile := filepath.Join("/tmp", "policy-"+name+".json")
		if err := os.WriteFile(policyFile, policy, 0o600); err != nil {
			return fmt.Errorf("write policy for %s: %w", name, err)
		}
		// mc's admin API treats policy creation as an upsert. If an older mc
		// reports "already exists", confirm the policy is present and continue.
		if _, stderr, err := m.run("", "admin", "policy", "create", "local", user, policyFile); err != nil {
			if !m.exists("admin", "policy", "info", "local", user) {
				return fmt.Errorf("create storage policy for %s: %s", user, shortError(stderr, err))
			}
		}
		if !m.exists("admin", "user", "info", "local", user) {
			if _, stderr, err := m.run("", "admin", "user", "add", "local", user, secret); err != nil {
				return fmt.Errorf("create storage user %s: %s", user, shortError(stderr, err))
			}
		}
		if _, stderr, err := m.run("", "admin", "policy", "attach", "local", user, "--user", user); err != nil {
			// Attach is idempotent in current mc. If an older mc rejects an
			// already-attached policy, verify that the user really has it.
			info, _, infoErr := m.run("", "admin", "user", "info", "local", user)
			if infoErr != nil || !strings.Contains(info, user) {
				return fmt.Errorf("attach storage policy to %s: %s", user, shortError(stderr, err))
			}
		}
	}
	fmt.Printf("deploy-init: minio storage ready (%d buckets/users/policies)\n", len(StoreModules))
	return nil
}
