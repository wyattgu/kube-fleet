package controller

import (
	"bytes"
	"encoding/json"
	"kube-fleet/internal/config"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestApplyIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	data := []byte(`{"cluster":{"version":"v1.37.0","aptVersion":"1.37.0-1.1","endpoint":"api.internal:6443","network":"calico","podCIDR":"10.244.0.0/16","serviceCIDR":"10.96.0.0/12","chart":"/chart.tgz","values":"/values.yaml"},"nodes":[{"name":"cp1","ip":"10.0.0.1","role":"control-plane"}]}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	var initial config.File
	if err := json.Unmarshal(data, &initial); err != nil {
		t.Fatal(err)
	}
	initial.TLSHost = "127.0.0.1"
	if err := Init(state, initial); err != nil {
		t.Fatal(err)
	}
	s, err := Open(state)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.File{Cluster: s.s.Spec, System: config.System{Packages: []string{"golang-go"}, Runtime: "containerd", KubernetesPackages: true}}
	cfg.Nodes = append(cfg.Nodes, s.s.Nodes[0].Node)
	call := func() int {
		b, _ := json.Marshal(cfg)
		w := httptest.NewRecorder()
		s.admin(w, httptest.NewRequest(http.MethodPost, "/apply", bytes.NewReader(b)))
		return w.Code
	}
	if call() != 200 || len(s.s.SystemJobs) != 3 || !s.s.AutoStart || *s.s.ClusterEnabled {
		t.Fatal("invalid initial apply")
	}
	if call() != 200 || len(s.s.SystemJobs) != 3 {
		t.Fatal("duplicate apply")
	}
	cfg.System.Packages = []string{"git"}
	if call() != 409 {
		t.Fatal("accepted changed applied config")
	}
}
