package controller

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestDiscoveryApprovalAndWorkerQueue(t *testing.T) {
	cfg := config.File{TLSHost: "127.0.0.1", Cluster: protocol.Spec{Version: "v1.37.4", AptVersion: "1.37.4-1.1", Endpoint: "10.0.0.1:6443", Network: "calico", PodCIDR: "10.244.0.0/16", ServiceCIDR: "10.96.0.0/12", Chart: "/chart", Values: "/values"}, Nodes: []protocol.Node{{Name: "master1", IP: "10.0.0.1", Role: "control-plane"}}}
	dir := filepath.Join(t.TempDir(), "state")
	if err := Init(dir, cfg); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	admin := func(path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		s.admin(w, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b)))
		return w
	}
	tokenResp := admin("/bootstrap-token", map[string]int{"ttl": 1800})
	if tokenResp.Code != 200 {
		t.Fatal(tokenResp.Body.String())
	}
	var tok map[string]string
	_ = json.Unmarshal(tokenResp.Body.Bytes(), &tok)
	for route, data := range map[string]string{"/publish-agent": "standalone", "/publish-fleet": "unified"} {
		if w := admin(route, map[string]any{"arch": "amd64", "data": []byte(data)}); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	for path, want := range map[string]string{"/bootstrap/agent?arch=amd64": "standalone", "/bootstrap/fleet?arch=amd64": "unified"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer "+tok["token"])
		w := httptest.NewRecorder()
		s.serveArtifact(w, r)
		if w.Code != 200 || w.Body.String() != want {
			t.Fatalf("artifact %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	csr := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	register := func(token string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"name": "worker1", "ip": "10.0.0.2", "csr": csr})
		r := httptest.NewRequest(http.MethodPost, "/register", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.register(w, r)
		return w
	}
	if register("bad").Code != 401 {
		t.Fatal("accepted invalid token")
	}
	pending := register(tok["token"])
	if pending.Code != 200 {
		t.Fatal(pending.Body.String())
	}
	var reg map[string]string
	_ = json.Unmarshal(pending.Body.Bytes(), &reg)
	if reg["certificate"] != "" {
		t.Fatal("issued before approval")
	}
	for i := range s.s.Jobs {
		s.s.Jobs[i].Status = "succeeded"
	}
	if admin("/approve-node", map[string]string{"id": reg["id"], "name": "worker1", "ip": "10.0.0.9", "role": "worker"}).Code != 409 {
		t.Fatal("accepted mismatched IP")
	}
	approved := admin("/approve-node", map[string]string{"id": reg["id"], "name": "worker1", "ip": "10.0.0.2", "role": "worker"})
	if approved.Code != 200 {
		t.Fatal(approved.Body.String())
	}
	result := register(tok["token"])
	_ = json.Unmarshal(result.Body.Bytes(), &reg)
	if reg["certificate"] == "" || len(s.s.Nodes) != 2 || !s.Matches(cfg.Cluster, cfg.Nodes) {
		t.Fatal("approval failed")
	}
	found := false
	for _, j := range s.s.Jobs {
		if j.Task.Kind == "issue-join" && j.Task.Profile == "worker1" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing join workflow")
	}
	if admin("/revoke-bootstrap", map[string]string{"token": tok["token"]}).Code != 200 || register(tok["token"]).Code != 401 {
		t.Fatal("revocation failed")
	}
}
