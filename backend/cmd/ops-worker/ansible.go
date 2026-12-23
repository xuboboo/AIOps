package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
)

// The approved playbook invokes one operation through a private socket.
// Ansible never receives SSH material, user YAML or an inventory from the client.
func play(ctx context.Context, name string, check func(context.Context, string) (controlledssh.Reading, string)) (controlledssh.Reading, string) {
	var val controlledssh.Reading
	if !controlledssh.IsCheck(name) {
		return val, "policy"
	}
	dir, err := os.MkdirTemp("", "play-")
	if err != nil {
		return val, "check_failed"
	}
	defer os.RemoveAll(dir)
	socket := dir + "/op.sock"
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return val, "check_failed"
	}
	defer listener.Close()
	type obj = map[string]any
	book := []obj{{"hosts": "localhost", "connection": "local", "gather_facts": false,
		"vars": obj{"ansible_python_interpreter": "/usr/local/bin/python"},
		"tasks": []obj{{"name": name, "ansible.builtin.uri": obj{
			"url": "http://localhost/" + name, "unix_socket": socket, "use_proxy": false, "method": "POST", "timeout": 45, "follow_redirects": "none"}}}}}
	data, err := json.Marshal(book)
	if err != nil || os.Mkdir(dir+"/project", 0700) != nil || os.WriteFile(dir+"/project/play.json", data, 0600) != nil {
		return val, "check_failed"
	}
	var mu sync.Mutex
	called := false
	reason := "check_failed"
	srv := http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if called || ctx.Err() != nil || r.Method != "POST" || r.URL.Path != "/"+name {
			w.WriteHeader(403)
			return
		}
		called = true
		defer func() {
			if recover() != nil {
				reason = "authorization"
				w.WriteHeader(500)
			}
		}()
		val, reason = check(ctx, name)
		if reason != "" {
			w.WriteHeader(502)
			return
		}
		w.WriteHeader(200)
	})}
	go srv.Serve(listener)
	cmd := exec.CommandContext(ctx, "/usr/local/bin/ansible-runner", "run", dir, "-p", "play.json", "--quiet")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + dir, "LANG=C.UTF-8", "PYTHONDONTWRITEBYTECODE=1", "ANSIBLE_NOCOLOR=1", "ANSIBLE_LOCAL_TEMP=" + dir + "/local", "ANSIBLE_REMOTE_TEMP=" + dir + "/remote"}
	err = cmd.Run()
	srv.Close()
	mu.Lock()
	defer mu.Unlock()
	if ctx.Err() != nil {
		return val, "stopped"
	}
	if err != nil && reason == "" {
		return val, "check_failed"
	}
	return val, reason
}
