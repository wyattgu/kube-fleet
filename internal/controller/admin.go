package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
	"kube-fleet/internal/system"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// adminListen exposes root-only administration over a Unix socket.
func (s *Server) adminListen() (net.Listener, error) {
	path := filepath.Join(s.dir, "admin.sock")
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("admin path is not a socket")
		}
		if err = os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		l.Close()
		os.Remove(path)
		return nil, err
	}
	go func() { _ = http.Serve(l, http.HandlerFunc(s.admin)) }()
	return l, nil
}
func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return
	}
	switch r.URL.Path {
	case "/artifact-info", "/rollout-agent", "/bootstrap-token", "/revoke-bootstrap", "/registrations", "/nodes", "/approve-node", "/remove-node", "/publish-agent", "/publish-fleet":
		s.nodeAdmin(w, r)
	case "/cancel-uninstall":
		s.cancelUninstall(w, r)
	case "/uninstall":
		s.queueUninstall(w, r)
	case "/apply":
		if len(s.s.UninstallJobs) > 0 {
			http.Error(w, "uninstall already started", 409)
			return
		}
		var cfg config.File
		if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&cfg) != nil {
			http.Error(w, "invalid config", 400)
			return
		}
		if !s.Matches(cfg.Cluster, cfg.Nodes) {
			http.Error(w, "cluster or nodes differ from initialized state", 409)
			return
		}
		raw, _ := json.Marshal(cfg.System)
		hash := sha256.Sum256(raw)
		fingerprint := hex.EncodeToString(hash[:])
		if s.s.ApplyHash != "" {
			if s.s.ApplyHash == fingerprint {
				json.NewEncoder(w).Encode(map[string]string{"status": "already applied"})
				return
			}
			http.Error(w, "system configuration changed; existing apply requires manual review", 409)
			return
		}
		if s.s.ClusterEnabled == nil || *s.s.ClusterEnabled {
			http.Error(w, "cluster already started", 409)
			return
		}
		if cfg.System.Runtime != "" && cfg.System.Runtime != "containerd" {
			http.Error(w, "invalid runtime", 400)
			return
		}
		if len(cfg.System.Packages) > 0 {
			if err := system.ValidatePackages(cfg.System.Packages); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
		}
		var tasks []protocol.Task
		add := func(profile string, packages []string) {
			for _, n := range s.s.Nodes {
				tasks = append(tasks, protocol.Task{ID: random(12), Kind: "system-install", Profile: profile, Packages: packages, Spec: s.s.Spec, Name: n.Name, IP: n.IP})
			}
		}
		if len(cfg.System.Packages) > 0 {
			add("apt", cfg.System.Packages)
		}
		if cfg.System.Runtime == "containerd" {
			add("runtime", nil)
		}
		if cfg.System.KubernetesPackages {
			add("kubernetes", nil)
		}
		if len(s.s.SystemJobs) > 0 {
			http.Error(w, "system queue already exists", 409)
			return
		}
		for _, task := range tasks {
			s.s.SystemJobs = append(s.s.SystemJobs, Job{Task: task, Status: "pending"})
		}
		s.s.ApplyHash = fingerprint
		s.s.AutoStart = len(tasks) > 0
		if len(tasks) == 0 {
			*s.s.ClusterEnabled = true
		}
		if err := save(s.dir, &s.s); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		json.NewEncoder(w).Encode(map[string]int{"queued": len(tasks)})
	default:
		http.NotFound(w, r)
	}
}
func Admin(dir, path string, body any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "admin.sock"))
	}}}
	defer client.CloseIdleConnections()
	resp, err := client.Post("http://localhost"+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("controller: %s", strings.TrimSpace(string(out)))
	}
	return out, nil
}
