package controller

import (
	"encoding/json"
	"fmt"
	"io"
	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
	"net/http"
)

type UninstallRequest struct {
	Config  config.File `json:"config"`
	Mode    string      `json:"mode"`
	Confirm string      `json:"confirm"`
}

func UninstallConfirmation(endpoint, mode string) (string, error) {
	switch mode {
	case "full", "cluster", "legacy-cluster":
		return "DELETE:" + endpoint + ":" + mode, nil
	default:
		return "", fmt.Errorf("mode must be full, cluster or legacy-cluster")
	}
}

// RemovalOrder keeps the first control plane and API endpoint alive until last.
func RemovalOrder(nodes []protocol.Node) []protocol.Node {
	var workers, controls []protocol.Node
	for _, n := range nodes {
		if n.Role == "worker" {
			workers = append(workers, n)
		} else if n.Role == "control-plane" {
			controls = append(controls, n)
		}
	}
	order := append([]protocol.Node{}, workers...)
	for i := len(controls) - 1; i >= 0; i-- {
		order = append(order, controls[i])
	}
	return order
}

func (s *Server) queueUninstall(w http.ResponseWriter, r *http.Request) {
	var req UninstallRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	confirmation, err := UninstallConfirmation(s.s.Spec.Endpoint, req.Mode)
	if err != nil || req.Confirm != confirmation {
		http.Error(w, "explicit confirmation required", 400)
		return
	}
	if !s.Matches(req.Config.Cluster, req.Config.Nodes) {
		http.Error(w, "configuration differs from initialized cluster", 409)
		return
	}
	if len(s.s.UninstallJobs) > 0 && !replaceableUninstall(s.s.UninstallJobs) {
		http.Error(w, "uninstall already active or reset started; inspect status", 409)
		return
	}
	for _, jobs := range [][]Job{s.s.SystemJobs, s.s.Jobs} {
		for _, j := range jobs {
			if j.Status != "succeeded" {
				http.Error(w, "installation must be fully successful before automatic uninstall", 409)
				return
			}
		}
	}
	if s.s.CAHash == "" {
		http.Error(w, "cluster CA hash unavailable", 409)
		return
	}
	var active []protocol.Node
	for _, n := range s.s.Nodes {
		if !n.Removed {
			active = append(active, n.Node)
		}
	}
	order := RemovalOrder(active)
	var next []Job
	add := func(n protocol.Node, kind string) {
		next = append(next, Job{Task: protocol.Task{ID: random(12), Kind: kind, Profile: req.Mode, Spec: s.s.Spec, Name: n.Name, IP: n.IP, CAHash: s.s.CAHash}, Status: "pending"})
	}
	for _, n := range order {
		add(n, "uninstall-check")
	}
	for _, n := range order {
		add(n, "uninstall-reset")
	}
	if req.Mode == "full" {
		for _, n := range order {
			add(n, "uninstall-restore")
		}
	}
	previous := s.s.UninstallJobs
	s.s.UninstallJobs = next
	if err = save(s.dir, &s.s); err != nil {
		s.s.UninstallJobs = previous
		http.Error(w, "save failed", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]int{"queued": len(next)})
}

// replaceableUninstall permits replacing a failed preflight only when no
// destructive task has ever been dispatched and no task is running.
func replaceableUninstall(jobs []Job) bool {
	failed := false
	for _, j := range jobs {
		if j.Task.Kind == "uninstall-check" {
			switch j.Status {
			case "failed":
				failed = true
			case "pending", "succeeded":
			default:
				return false
			}
		} else if (j.Task.Kind != "uninstall-reset" && j.Task.Kind != "uninstall-restore") || j.Status != "pending" {
			return false
		}
	}
	return failed
}

// cancelUninstall only clears a queue before any destructive task has started.
func (s *Server) cancelUninstall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm string `json:"confirm"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req) != nil || req.Confirm != "CANCEL:"+s.s.Spec.Endpoint {
		http.Error(w, "explicit cancellation confirmation required", 400)
		return
	}
	if len(s.s.UninstallJobs) == 0 {
		http.Error(w, "no uninstall queued", 409)
		return
	}
	for _, j := range s.s.UninstallJobs {
		if j.Status == "running" || (j.Task.Kind != "uninstall-check" && j.Status != "pending") {
			http.Error(w, "uninstall already started or task running", 409)
			return
		}
	}
	s.s.UninstallJobs = nil
	if err := save(s.dir, &s.s); err != nil {
		http.Error(w, "save failed", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "cancelled"})
}
