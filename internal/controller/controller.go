package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Node struct {
	protocol.Node
	Enrollment string `json:"enrollment"`
	Dynamic    bool   `json:"dynamic,omitempty"`
	Removed    bool   `json:"removed,omitempty"`
}
type Job struct {
	Task   protocol.Task `json:"task"`
	Status string        `json:"status"`
	Error  string        `json:"error,omitempty"`
}
type State struct {
	BootstrapTokens map[string]time.Time    `json:"bootstrapTokens,omitempty"`
	Registrations   map[string]Registration `json:"registrations,omitempty"`
	ApplyHash       string                  `json:"applyHash,omitempty"`
	AutoStart       bool                    `json:"autoStart,omitempty"`
	UninstallJobs   []Job                   `json:"uninstallJobs,omitempty"`
	SystemJobs      []Job                   `json:"systemJobs,omitempty"`
	ClusterEnabled  *bool                   `json:"clusterEnabled,omitempty"`
	Spec            protocol.Spec           `json:"spec"`
	Nodes           []Node                  `json:"nodes"`
	Jobs            []Job                   `json:"jobs"`
	CAHash          string                  `json:"caHash"`
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func write(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func save(dir string, s *State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return write(filepath.Join(dir, "state.json"), b)
}
func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		panic(err)
	}
	return n
}
func Init(dir string, c config.File) error {
	var err error
	if err = config.ValidateCluster(c.Cluster, c.Nodes); err != nil {
		return err
	}
	if c.Cluster.AptVersion == "" || c.Cluster.PodCIDR == "" || c.Cluster.ServiceCIDR == "" || c.Cluster.Chart == "" || c.Cluster.Values == "" {
		return fmt.Errorf("aptVersion, CIDRs, chart and values required")
	}
	if c.Cluster.ReplaceProxy && c.Cluster.Network != "cilium" {
		return fmt.Errorf("replaceProxy requires cilium")
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create new state directory: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "kube-fleet CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{"ca.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), "ca.key": pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})} {
		if err = write(filepath.Join(dir, name), data); err != nil {
			return err
		}
	}
	sk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	sc := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: c.TLSHost}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip := net.ParseIP(c.TLSHost); ip != nil {
		sc.IPAddresses = []net.IP{ip}
	} else {
		sc.DNSNames = []string{c.TLSHost}
	}
	sd, err := x509.CreateCertificate(rand.Reader, sc, ca, &sk.PublicKey, key)
	if err != nil {
		return err
	}
	sb, err := x509.MarshalECPrivateKey(sk)
	if err != nil {
		return err
	}
	if err = write(filepath.Join(dir, "server.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: sd})); err != nil {
		return err
	}
	if err = write(filepath.Join(dir, "server.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sb})); err != nil {
		return err
	}
	enabled := false
	s := State{Spec: c.Cluster, ClusterEnabled: &enabled}
	for _, n := range c.Nodes {
		s.Nodes = append(s.Nodes, Node{Node: n, Enrollment: random(32)})
	}
	add := func(n protocol.Node, kind string) {
		s.Jobs = append(s.Jobs, Job{Task: protocol.Task{ID: random(12), Kind: kind, Spec: c.Cluster, Name: n.Name, IP: n.IP}, Status: "pending"})
	}
	for _, n := range c.Nodes {
		add(n, "check")
	}
	var first protocol.Node
	for _, n := range c.Nodes {
		if n.Role == "control-plane" {
			first = n
			break
		}
	}
	add(first, "init")
	add(first, "network")
	for _, role := range []string{"control-plane", "worker"} {
		for _, n := range c.Nodes {
			if n.Role == role && n.Name != first.Name {
				add(n, "join")
			}
		}
	}
	add(first, "verify")
	return save(dir, &s)
}

type Server struct {
	mu  sync.Mutex
	dir string
	s   State
	ca  *x509.Certificate
	key *ecdsa.PrivateKey
}

func Open(dir string) (*Server, error) {
	s := &Server{dir: dir}
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &s.s); err != nil {
		return nil, err
	}
	if s.s.ClusterEnabled == nil {
		return nil, fmt.Errorf("unsupported controller state format; preserve the state and migrate it before starting")
	}

	b, err = os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, err
	}
	p, _ := pem.Decode(b)
	if p == nil {
		return nil, fmt.Errorf("invalid CA")
	}
	s.ca, err = x509.ParseCertificate(p.Bytes)
	if err != nil {
		return nil, err
	}
	b, err = os.ReadFile(filepath.Join(dir, "ca.key"))
	if err != nil {
		return nil, err
	}
	p, _ = pem.Decode(b)
	if p == nil {
		return nil, fmt.Errorf("invalid key")
	}
	s.key, err = x509.ParseECPrivateKey(p.Bytes)
	return s, err
}
func (s *Server) Serve(addr string) error {
	unlock, err := Lock(s.dir)
	if err != nil {
		return err
	}
	defer unlock()
	fresh, e := Open(s.dir)
	if e != nil {
		return e
	}
	s.s = fresh.s
	b, err := os.ReadFile(filepath.Join(s.dir, "ca.crt"))
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(b)
	admin, err := s.adminListen()
	if err != nil {
		return err
	}
	defer admin.Close()
	defer os.Remove(filepath.Join(s.dir, "admin.sock"))
	srv := http.Server{Addr: addr, Handler: s, ReadHeaderTimeout: 10 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: pool}}
	return srv.ListenAndServeTLS(filepath.Join(s.dir, "server.crt"), filepath.Join(s.dir, "server.key"))
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "POST" && r.URL.Path == "/register" {
		s.register(w, r)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/bootstrap/agent" || r.URL.Path == "/bootstrap/fleet") {
		s.serveArtifact(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/enroll" {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		idx := -1
		for i, n := range s.s.Nodes {
			if n.Enrollment != "" && token == n.Enrollment {
				idx = i
				break
			}
		}
		if idx < 0 {
			http.Error(w, "unauthorized", 401)
			return
		}
		var req struct {
			CSR string `json:"csr"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		block, _ := pem.Decode([]byte(req.CSR))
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
		cert := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: s.s.Nodes[idx].Name}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(0, 1, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, s.ca, csr.PublicKey, s.key)
		if err != nil {
			http.Error(w, "sign failed", 500)
			return
		}
		s.s.Nodes[idx].Enrollment = ""
		if err = save(s.dir, &s.s); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))})
		return
	}
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		http.Error(w, "unauthorized", 401)
		return
	}
	name := r.TLS.PeerCertificates[0].Subject.CommonName
	found := false
	for _, n := range s.s.Nodes {
		if n.Name == name && !n.Removed {
			found = true
		}
	}
	if !found {
		http.Error(w, "unknown node", 403)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/artifact/agent" {
		s.managedArtifact(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/renew" {
		var req struct {
			CSR string `json:"csr"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		block, _ := pem.Decode([]byte(req.CSR))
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
		cert := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(0, 1, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, s.ca, csr.PublicKey, s.key)
		if err != nil {
			http.Error(w, "sign failed", 500)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))})
		return
	}
	if r.Method == "GET" && r.URL.Path == "/task" {
		jobs := s.s.Jobs
		if len(s.s.UninstallJobs) > 0 {
			jobs = s.s.UninstallJobs
		}
		for i, job := range s.s.SystemJobs {
			if len(s.s.UninstallJobs) > 0 {
				break
			}
			if job.Status != "succeeded" {
				jobs = s.s.SystemJobs[i:]
				break
			}
		}
		if len(s.s.UninstallJobs) == 0 && len(jobs) > 0 && jobs[0].Task.Kind != "system-install" && s.s.ClusterEnabled != nil && !*s.s.ClusterEnabled {
			json.NewEncoder(w).Encode(nil)
			return
		}
		for i := range jobs {
			j := &jobs[i]
			if j.Status == "succeeded" {
				continue
			}
			if j.Status != "pending" || j.Task.Name != name {
				json.NewEncoder(w).Encode(nil)
				return
			}
			t := j.Task
			if t.Kind == "init" {
				t.Token = random(3) + "." + random(8)
				t.CertKey = random(32)
				j.Task.Token = t.Token
				j.Task.CertKey = t.CertKey
			}
			if t.Kind == "join" && t.Token == "" {
				for _, prev := range s.s.Jobs {
					if prev.Task.Kind == "init" {
						t.Token = prev.Task.Token
						t.CAHash = s.s.CAHash
						if s.s.Nodes[0].Name == name {
							break
						}
					}
				}
				for _, n := range s.s.Nodes {
					if n.Name == name && n.Role == "control-plane" {
						for _, p := range s.s.Jobs {
							if p.Task.Kind == "init" {
								t.CertKey = p.Task.CertKey
							}
						}
					}
				}
			}
			j.Status = "running"
			if err := save(s.dir, &s.s); err != nil {
				http.Error(w, "save failed", 500)
				return
			}
			json.NewEncoder(w).Encode(t)
			return
		}
		json.NewEncoder(w).Encode(nil)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/result" {
		var res struct {
			ID     string `json:"id"`
			Output string `json:"output"`
			Error  string `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&res) != nil {
			http.Error(w, "bad result", 400)
			return
		}
		for _, jobs := range [][]Job{s.s.SystemJobs, s.s.Jobs, s.s.UninstallJobs} {
			for i := range jobs {
				j := &jobs[i]
				if j.Task.ID == res.ID && j.Task.Name == name && j.Status == "running" {
					if res.Error != "" {
						j.Status = "failed"
						j.Error = res.Error
					} else {
						j.Status = "succeeded"
						if j.Task.Kind == "init" {
							s.s.CAHash = strings.TrimSpace(res.Output)
						}
						if err := s.completeNodeTask(j.Task, res.Output); err != nil {
							j.Status = "failed"
							j.Error = err.Error()
						}
					}
					if s.s.AutoStart && s.s.ClusterEnabled != nil && !*s.s.ClusterEnabled {
						ready := true
						for _, job := range s.s.SystemJobs {
							if job.Status != "succeeded" {
								ready = false
							}
						}
						if ready {
							*s.s.ClusterEnabled = true
							s.s.AutoStart = false
						}
					}
					if err := save(s.dir, &s.s); err != nil {
						http.Error(w, "save failed", 500)
						return
					}
					json.NewEncoder(w).Encode(true)
					return
				}
				if j.Task.ID == res.ID && j.Task.Name == name && (j.Status == "succeeded" || j.Status == "failed") {
					json.NewEncoder(w).Encode(true)
					return
				}
			}
		}
	}
	http.Error(w, "not found", 404)
}
