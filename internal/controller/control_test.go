//go:build integration

package controller_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"kube-fleet/internal/agent"
	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnrollmentAndTask(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	b := []byte(`{"cluster":{"version":"v1.37.0","aptVersion":"1.37.0-1.1","endpoint":"api.internal:6443","network":"calico","podCIDR":"10.244.0.0/16","serviceCIDR":"10.96.0.0/12","chart":"/charts/tigera.tgz","values":"/charts/values.yaml"},"nodes":[{"name":"cp1","ip":"10.0.0.1","role":"control-plane"}]}`)
	if err := os.WriteFile(configPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	var initial config.File
	if err := json.Unmarshal(b, &initial); err != nil {
		t.Fatal(err)
	}
	initial.TLSHost = "127.0.0.1"
	if err := controller.Init(state, initial); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(state, "state.json")
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["clusterEnabled"] = true
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(stateFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := controller.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ExportEnrollmentFiles(); err != nil {
		t.Fatal(err)
	}
	tokenBytes, err := os.ReadFile(filepath.Join(state, "enrollment", "cp1.token"))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(tokenBytes))
	ca, err := os.ReadFile(filepath.Join(state, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	pair, err := tls.LoadX509KeyPair(filepath.Join(state, "server.crt"), filepath.Join(state, "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(s)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: pool, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()
	agentDir := filepath.Join(dir, "agent")
	if err = agent.Enroll(agentDir, srv.URL, filepath.Join(state, "ca.crt"), token); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(agentDir, "client.crt"), filepath.Join(agentDir, "client.key"))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}}
	resp, err := client.Get(srv.URL + "/task")
	if err != nil {
		t.Fatal(err)
	}
	var task struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	}
	err = json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()
	if err != nil || task.Kind != "check" {
		t.Fatalf("task: %+v %v", task, err)
	}
	body := `{"id":"` + task.ID + `","output":"","error":""}`
	resp, err = client.Post(srv.URL+"/result", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(out) != "true\n" {
		t.Fatalf("result %d %s", resp.StatusCode, out)
	}
	jobs, err := controller.Status(state)
	if err != nil || jobs[0].Status != "succeeded" {
		t.Fatalf("status %v %v", jobs, err)
	}
}
