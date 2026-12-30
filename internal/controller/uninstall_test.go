package controller

import (
	"bytes"
	"encoding/json"
	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemovalOrder(t *testing.T) {
	nodes := []protocol.Node{{Name: "master1", Role: "control-plane"}, {Name: "master2", Role: "control-plane"}, {Name: "worker1", Role: "worker"}, {Name: "master3", Role: "control-plane"}}
	order := RemovalOrder(nodes)
	for i, want := range []string{"worker1", "master3", "master2", "master1"} {
		if order[i].Name != want {
			t.Fatalf("order %v", order)
		}
	}
}
func TestQueueUninstall(t *testing.T) {
	spec := protocol.Spec{Endpoint: "10.0.0.1:6443"}
	nodes := []protocol.Node{{Name: "master1", Role: "control-plane"}, {Name: "master2", Role: "control-plane"}, {Name: "master3", Role: "control-plane"}}
	cfg := config.File{Cluster: spec, Nodes: nodes}
	s := Server{dir: t.TempDir(), s: State{CAHash: "sha256:test", Spec: spec, Jobs: []Job{{Status: "succeeded"}}}}
	for _, n := range nodes {
		s.s.Nodes = append(s.s.Nodes, Node{Node: n})
	}
	send := func(confirm string) int {
		b, _ := json.Marshal(UninstallRequest{Config: cfg, Mode: "cluster", Confirm: confirm})
		w := httptest.NewRecorder()
		s.queueUninstall(w, httptest.NewRequest(http.MethodPost, "/uninstall", bytes.NewReader(b)))
		return w.Code
	}
	if send("wrong") != 400 || len(s.s.UninstallJobs) != 0 {
		t.Fatal("accepted invalid confirmation")
	}
	s.s.Jobs[0].Status = "running"
	if send("DELETE:10.0.0.1:6443:cluster") != 409 {
		t.Fatal("accepted running install")
	}
	s.s.Jobs[0].Status = "succeeded"
	if send("DELETE:10.0.0.1:6443:cluster") != 200 {
		t.Fatal("queue failed")
	}
	if len(s.s.UninstallJobs) != 6 {
		t.Fatal("unexpected tasks")
	}
	for i, j := range s.s.UninstallJobs {
		if i < 3 && j.Task.Kind != "uninstall-check" {
			t.Fatal("reset before preflight")
		}
		if i >= 3 && j.Task.Kind != "uninstall-reset" {
			t.Fatal("unexpected task")
		}
	}
	if send("DELETE:10.0.0.1:6443:cluster") != 409 {
		t.Fatal("accepted duplicate")
	}
}

func TestCancelUninstall(t *testing.T) {
	s := Server{dir: t.TempDir(), s: State{Spec: protocol.Spec{Endpoint: "api:6443"}, UninstallJobs: []Job{{Task: protocol.Task{Kind: "uninstall-check"}, Status: "failed"}, {Task: protocol.Task{Kind: "uninstall-reset"}, Status: "pending"}}}}
	cancel := func() int {
		w := httptest.NewRecorder()
		s.cancelUninstall(w, httptest.NewRequest(http.MethodPost, "/cancel-uninstall", bytes.NewBufferString(`{"confirm":"CANCEL:api:6443"}`)))
		return w.Code
	}
	s.s.UninstallJobs[1].Status = "running"
	if cancel() != 409 {
		t.Fatal("cancelled destructive task")
	}
	s.s.UninstallJobs[1].Status = "pending"
	if cancel() != 200 || len(s.s.UninstallJobs) != 0 {
		t.Fatal("cancel failed")
	}
}

func TestReplaceFailedPreflight(t *testing.T) {
	check := Job{Task: protocol.Task{Kind: "uninstall-check"}, Status: "failed"}
	reset := Job{Task: protocol.Task{Kind: "uninstall-reset"}, Status: "pending"}
	if !replaceableUninstall([]Job{check, reset}) {
		t.Fatal("failed preflight should be replaceable")
	}
	for _, status := range []string{"running", "succeeded", "failed"} {
		reset.Status = status
		if replaceableUninstall([]Job{check, reset}) {
			t.Fatalf("replaced dispatched reset: %s", status)
		}
	}
	check.Status = "running"
	reset.Status = "pending"
	if replaceableUninstall([]Job{check, reset}) {
		t.Fatal("replaced running task")
	}
}
