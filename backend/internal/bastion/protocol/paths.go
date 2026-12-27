package protocol

import (
	"path"
	"strings"
)

// SafePath resolves a session file path inside the policy's SFTP root
// without consulting the remote filesystem. Callers that hold a live SFTP
// client must also resolve symlinks (RealPath) before touching the target.
func SafePath(root, name string) (string, bool) {
	if root == "" {
		root = "/"
	}
	if len(root) > 1024 || len(name) > 1024 || !strings.HasPrefix(root, "/") ||
		strings.ContainsAny(root, "\x00\r\n") || strings.ContainsAny(name, "\x00\r\n") {
		return "", false
	}
	root = path.Clean(root)
	if !strings.HasPrefix(root, "/") {
		return "", false
	}
	var resolved string
	if strings.HasPrefix(name, "/") {
		resolved = path.Clean(name)
	} else {
		resolved = path.Clean(path.Join(root, name))
	}
	if root != "/" && resolved != root && !strings.HasPrefix(resolved, root+"/") {
		return "", false
	}
	if !strings.HasPrefix(resolved, "/") {
		return "", false
	}
	return resolved, true
}

// RelativePath is the stable, user-facing path stored in operation logs.
func RelativePath(root, absolute string) string {
	root = path.Clean("/" + root)
	absolute = path.Clean(absolute)
	if root == "/" {
		rel := strings.TrimPrefix(absolute, "/")
		if rel == "" {
			return "."
		}
		return rel
	}
	if absolute == root {
		return "."
	}
	return strings.TrimPrefix(absolute, root+"/")
}
