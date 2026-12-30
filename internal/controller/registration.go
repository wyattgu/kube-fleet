package controller

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"kube-fleet/internal/protocol"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Registration struct {
	Name        string    `json:"name"`
	IP          string    `json:"ip"`
	CSR         string    `json:"csr"`
	TokenHash   string    `json:"tokenHash"`
	Certificate string    `json:"certificate,omitempty"`
	Created     time.Time `json:"created"`
}

func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
func validNode(name, ip string) bool {
	return regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`).MatchString(name) && len(name) <= 253 && net.ParseIP(ip) != nil
}
func (s *Server) bootstrapAuthorized(r *http.Request) bool {
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	expiry, ok := s.s.BootstrapTokens[digest(raw)]
	return raw != "" && ok && time.Now().Before(expiry)
}
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.bootstrapAuthorized(r) {
		http.Error(w, "invalid or expired bootstrap token", 401)
		return
	}
	var req struct {
		Name string `json:"name"`
		IP   string `json:"ip"`
		CSR  string `json:"csr"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req) != nil || !validNode(req.Name, req.IP) {
		http.Error(w, "invalid registration", 400)
		return
	}
	block, _ := pem.Decode([]byte(req.CSR))
	if block == nil {
		http.Error(w, "invalid CSR", 400)
		return
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		http.Error(w, "invalid CSR signature", 400)
		return
	}
	if _, ok := csr.PublicKey.(*ecdsa.PublicKey); !ok {
		http.Error(w, "ECDSA key required", 400)
		return
	}
	id := digest(string(csr.RawSubjectPublicKeyInfo))
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	th := digest(raw)
	if s.s.Registrations == nil {
		s.s.Registrations = map[string]Registration{}
	}
	reg, ok := s.s.Registrations[id]
	if ok && (reg.Name != req.Name || reg.IP != req.IP || reg.TokenHash != th) {
		http.Error(w, "registration mismatch", 409)
		return
	}
	if !ok {
		if len(s.s.Registrations) >= 1000 {
			http.Error(w, "registration limit reached", 429)
			return
		}
		reg = Registration{Name: req.Name, IP: req.IP, CSR: req.CSR, TokenHash: th, Created: time.Now()}
		s.s.Registrations[id] = reg
		if err = save(s.dir, &s.s); err != nil {
			delete(s.s.Registrations, id)
			http.Error(w, "save failed", 500)
			return
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"id": id, "certificate": reg.Certificate})
}
func (s *Server) serveArtifact(w http.ResponseWriter, r *http.Request) {
	if !s.bootstrapAuthorized(r) {
		http.Error(w, "invalid bootstrap token", 401)
		return
	}
	arch := r.URL.Query().Get("arch")
	if arch != "amd64" && arch != "arm64" {
		http.Error(w, "unsupported architecture", 400)
		return
	}
	prefix := "agent-linux-"
	if r.URL.Path == "/bootstrap/fleet" {
		prefix = "fleet-linux-"
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "artifacts", prefix+arch))
	if err != nil {
		http.Error(w, "artifact not published", 404)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-SHA256", digest(string(b)))
	_, _ = w.Write(b)
}

func (s *Server) nodeAdmin(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/artifact-info":
		var req struct {
			Arch string `json:"arch"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		b, err := s.artifact(req.Arch)
		if err != nil {
			http.Error(w, "artifact unavailable", 404)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"sha256": digest(string(b))})
	case "/rollout-agent":
		var req struct {
			Name    string `json:"name"`
			Arch    string `json:"arch"`
			SHA256  string `json:"sha256"`
			Confirm string `json:"confirm"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&req) != nil || req.Confirm != "ROLLOUT:"+req.Name+":"+req.SHA256 {
			http.Error(w, "explicit confirmation required", 400)
			return
		}
		if len(s.s.UninstallJobs) > 0 || !s.installComplete() {
			http.Error(w, "cluster must be idle", 409)
			return
		}
		b, err := s.artifact(req.Arch)
		if err != nil || digest(string(b)) != req.SHA256 {
			http.Error(w, "artifact hash mismatch", 409)
			return
		}
		var target *Node
		for i := range s.s.Nodes {
			n := &s.s.Nodes[i]
			if n.Name == req.Name && !n.Removed {
				target = n
			}
		}
		if target == nil {
			http.Error(w, "unknown node", 404)
			return
		}
		s.s.Jobs = append(s.s.Jobs, Job{Task: protocol.Task{ID: random(12), Kind: "agent-upgrade", Name: target.Name, IP: target.IP, Profile: req.Arch, Digest: req.SHA256}, Status: "pending"})
		if err := save(s.dir, &s.s); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "queued"})
	case "/revoke-bootstrap":
		s.revokeBootstrap(w, r)
	case "/nodes":
		type row struct {
			Name    string `json:"name"`
			IP      string `json:"ip"`
			Role    string `json:"role"`
			Dynamic bool   `json:"dynamic"`
			Removed bool   `json:"removed"`
		}
		rows := []row{}
		for _, n := range s.s.Nodes {
			rows = append(rows, row{n.Name, n.IP, n.Role, n.Dynamic, n.Removed})
		}
		_ = json.NewEncoder(w).Encode(rows)

	case "/bootstrap-token":
		var req struct {
			TTL int `json:"ttl"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req) != nil || req.TTL < 60 || req.TTL > 86400 {
			http.Error(w, "ttl must be 60..86400 seconds", 400)
			return
		}
		token := random(32)
		if s.s.BootstrapTokens == nil {
			s.s.BootstrapTokens = map[string]time.Time{}
		}
		for k, v := range s.s.Registrations {
			if _, ok := s.s.BootstrapTokens[v.TokenHash]; !ok || time.Now().After(s.s.BootstrapTokens[v.TokenHash]) {
				delete(s.s.Registrations, k)
			}
		}
		for k, v := range s.s.BootstrapTokens {
			if time.Now().After(v) {
				delete(s.s.BootstrapTokens, k)
			}
		}
		s.s.BootstrapTokens[digest(token)] = time.Now().Add(time.Duration(req.TTL) * time.Second)
		if err := save(s.dir, &s.s); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": token})
	case "/registrations":
		type row struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			IP       string `json:"ip"`
			Approved bool   `json:"approved"`
		}
		rows := []row{}
		for id, v := range s.s.Registrations {
			rows = append(rows, row{id, v.Name, v.IP, v.Certificate != ""})
		}
		_ = json.NewEncoder(w).Encode(rows)
	case "/approve-node":
		var req struct{ ID, Name, IP, Role string }
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		reg, ok := s.s.Registrations[req.ID]
		if !ok || reg.Name != req.Name || reg.IP != req.IP {
			http.Error(w, "registration identity mismatch", 409)
			return
		}
		if reg.Certificate != "" {
			http.Error(w, "already approved", 409)
			return
		}
		if time.Now().After(s.s.BootstrapTokens[reg.TokenHash]) {
			http.Error(w, "bootstrap token expired", 409)
			return
		}
		if req.Role != "worker" && req.Role != "control-plane" {
			http.Error(w, "invalid role", 400)
			return
		}
		idx := -1
		for i, n := range s.s.Nodes {
			if n.Name == req.Name || n.IP == req.IP {
				if n.Name != req.Name || n.IP != req.IP || n.Role != req.Role || n.Removed || n.Enrollment == "" {
					http.Error(w, "node identity already exists", 409)
					return
				}
				idx = i
			}
		}
		if idx < 0 {
			if req.Role != "worker" {
				http.Error(w, "dynamic control-plane changes require manual planning", 409)
				return
			}
			if len(s.s.UninstallJobs) > 0 || !s.installComplete() {
				http.Error(w, "cluster must be healthy and idle", 409)
				return
			}
		}
		block, _ := pem.Decode([]byte(reg.CSR))
		if block == nil {
			http.Error(w, "invalid CSR", 400)
			return
		}
		csr, err := x509.ParseCertificateRequest(block.Bytes)
		if err != nil || csr.CheckSignature() != nil {
			http.Error(w, "invalid CSR", 400)
			return
		}
		now := time.Now()
		cert := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: req.Name}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(0, 1, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, s.ca, csr.PublicKey, s.key)
		if err != nil {
			http.Error(w, "sign failed", 500)
			return
		}
		reg.Certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		s.s.Registrations[req.ID] = reg
		if idx >= 0 {
			s.s.Nodes[idx].Enrollment = ""
		} else {
			node := protocol.Node{Name: req.Name, IP: req.IP, Role: req.Role}
			s.s.Nodes = append(s.s.Nodes, Node{Node: node, Dynamic: true})
			s.queueWorkerJoin(node)
		}
		if err = save(s.dir, &s.s); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "approved"})
	case "/remove-node":
		var req struct{ Name, Confirm string }
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil || req.Confirm != "DELETE:"+req.Name {
			http.Error(w, "explicit confirmation required", 400)
			return
		}
		if len(s.s.UninstallJobs) > 0 || !s.installComplete() {
			http.Error(w, "cluster must be healthy and idle", 409)
			return
		}
		var target *Node
		for i := range s.s.Nodes {
			n := &s.s.Nodes[i]
			if n.Name == req.Name && n.Dynamic && !n.Removed && n.Role == "worker" {
				target = n
			}
		}
		if target == nil {
			http.Error(w, "only dynamic workers may be removed", 409)
			return
		}
		first := s.firstControl()
		add := func(kind, name, ip, profile string) {
			s.s.Jobs = append(s.s.Jobs, Job{Task: protocol.Task{ID: random(12), Kind: kind, Name: name, IP: ip, Profile: profile, Spec: s.s.Spec, CAHash: s.s.CAHash}, Status: "pending"})
		}
		add("drain-node", first.Name, first.IP, target.Name)
		add("remove-worker", target.Name, target.IP, "legacy-cluster")
		add("delete-node", first.Name, first.IP, target.Name)
		if err := save(s.dir, &s.s); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "queued"})
	case "/publish-agent", "/publish-fleet":
		var req struct {
			Arch string `json:"arch"`
			Data []byte `json:"data"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 90<<20)).Decode(&req) != nil || (req.Arch != "amd64" && req.Arch != "arm64") || len(req.Data) == 0 || len(req.Data) > 64<<20 {
			http.Error(w, "invalid artifact", 400)
			return
		}
		dir := filepath.Join(s.dir, "artifacts")
		if err := os.MkdirAll(dir, 0700); err != nil {
			http.Error(w, "mkdir failed", 500)
			return
		}
		prefix := "agent-linux-"
		if r.URL.Path == "/publish-fleet" {
			prefix = "fleet-linux-"
		}
		if err := write(filepath.Join(dir, prefix+req.Arch), req.Data); err != nil {
			http.Error(w, "publish failed", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"sha256": digest(string(req.Data))})
	}
}
func (s *Server) installComplete() bool {
	if len(s.s.Jobs) == 0 {
		return false
	}
	for _, jobs := range [][]Job{s.s.SystemJobs, s.s.Jobs} {
		for _, j := range jobs {
			if j.Status != "succeeded" {
				return false
			}
		}
	}
	return true
}
func (s *Server) firstControl() protocol.Node {
	for _, n := range s.s.Nodes {
		if n.Role == "control-plane" && !n.Removed {
			return n.Node
		}
	}
	return protocol.Node{}
}
func (s *Server) queueWorkerJoin(node protocol.Node) {
	// Reuse the profiles selected during the original system installation.
	first := s.firstControl()
	seen := map[string]bool{}
	for _, j := range s.s.SystemJobs {
		if j.Task.Name != first.Name || seen[j.Task.Profile] {
			continue
		}
		seen[j.Task.Profile] = true
		t := j.Task
		t.ID = random(12)
		t.Name = node.Name
		t.IP = node.IP
		s.s.SystemJobs = append(s.s.SystemJobs, Job{Task: t, Status: "pending"})
	}
	add := func(kind, name, ip, profile string) {
		s.s.Jobs = append(s.s.Jobs, Job{Task: protocol.Task{ID: random(12), Kind: kind, Name: name, IP: ip, Profile: profile, Spec: s.s.Spec}, Status: "pending"})
	}
	add("check", node.Name, node.IP, "")
	add("issue-join", first.Name, first.IP, node.Name)
	add("join", node.Name, node.IP, "")
	add("verify", first.Name, first.IP, "")
}
func (s *Server) completeNodeTask(t protocol.Task, out string) error {
	if t.Kind == "issue-join" {
		token := strings.TrimSpace(out)
		if !regexp.MustCompile(`^[a-z0-9]{6}\.[a-z0-9]{16}$`).MatchString(token) {
			return fmt.Errorf("invalid join token")
		}
		for i := range s.s.Jobs {
			j := &s.s.Jobs[i]
			if j.Task.Kind == "join" && j.Task.Name == t.Profile && j.Status == "pending" {
				j.Task.Token = token
				j.Task.CAHash = s.s.CAHash
				return nil
			}
		}
		return fmt.Errorf("join target missing")
	}
	if t.Kind == "delete-node" {
		for i := range s.s.Nodes {
			if s.s.Nodes[i].Name == t.Profile && s.s.Nodes[i].Dynamic {
				s.s.Nodes[i].Removed = true
				return nil
			}
		}
		return fmt.Errorf("node missing")
	}
	return nil
}

// Bootstrap token revocation stops future discovery using the supplied token.
func (s *Server) revokeBootstrap(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req) != nil || req.Token == "" {
		http.Error(w, "invalid token", 400)
		return
	}
	delete(s.s.BootstrapTokens, digest(req.Token))
	if err := save(s.dir, &s.s); err != nil {
		http.Error(w, "save failed", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "revoked"})
}

func (s *Server) artifact(arch string) ([]byte, error) {
	if arch != "amd64" && arch != "arm64" {
		return nil, fmt.Errorf("unsupported architecture")
	}
	return os.ReadFile(filepath.Join(s.dir, "artifacts", "agent-linux-"+arch))
}
func (s *Server) managedArtifact(w http.ResponseWriter, r *http.Request) {
	b, err := s.artifact(r.URL.Query().Get("arch"))
	if err != nil {
		http.Error(w, "artifact unavailable", 404)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(b)
}
