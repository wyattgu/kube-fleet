package fleet

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kube-fleet/internal/config"
	"kube-fleet/internal/controller"
)

// StatusOptions configures post-install cluster verification.
type StatusOptions struct {
	ConfigPath string
	Kubeconfig string
	StateDir   string
	JSON       bool
}

type StatusCluster struct {
	Version       string `json:"version"`
	Endpoint      string `json:"endpoint"`
	Network       string `json:"network"`
	PodCIDR       string `json:"podCIDR"`
	ServiceCIDR   string `json:"serviceCIDR"`
	ExpectedNodes int    `json:"expectedNodes"`
	ControlPlanes int    `json:"controlPlanes"`
	Kubeconfig    string `json:"kubeconfig"`
}

type StatusSummary struct {
	OK      int  `json:"ok"`
	Warn    int  `json:"warn"`
	Fail    int  `json:"fail"`
	Healthy bool `json:"healthy"`
}

type StatusNode struct {
	Name       string   `json:"name"`
	Ready      bool     `json:"ready"`
	Roles      []string `json:"roles"`
	Version    string   `json:"version"`
	InternalIP string   `json:"internalIP"`
	Conditions []string `json:"conditions,omitempty"`
}

type StatusJobs struct {
	Total              int      `json:"total"`
	Succeeded          int      `json:"succeeded"`
	Failed             int      `json:"failed"`
	Active             int      `json:"active"`
	UninstallTotal     int      `json:"uninstallTotal"`
	UninstallSucceeded int      `json:"uninstallSucceeded"`
	FailedJobs         []string `json:"failedJobs,omitempty"`
}

type StatusPods struct {
	Total    int      `json:"total"`
	Running  int      `json:"running"`
	Abnormal []string `json:"abnormal,omitempty"`
}

type StatusEtcd struct {
	Members   int               `json:"members"`
	Endpoints map[string]string `json:"endpoints,omitempty"`
}

type StatusReport struct {
	GeneratedAt string        `json:"generatedAt"`
	Cluster     StatusCluster `json:"cluster"`
	Checks      []Check       `json:"checks"`
	Summary     StatusSummary `json:"summary"`
	Nodes       []StatusNode  `json:"nodes"`
	Jobs        StatusJobs    `json:"jobs"`
	Pods        StatusPods    `json:"pods"`
	Etcd        StatusEtcd    `json:"etcd"`
}

type kubeList[T any] struct {
	Items []T `json:"items"`
}

type kubeNode struct {
	Metadata struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
	} `json:"metadata"`
	Status struct {
		Addresses []struct {
			Type    string `json:"type"`
			Address string `json:"address"`
		} `json:"addresses"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
		NodeInfo struct {
			KubeletVersion string `json:"kubeletVersion"`
		} `json:"nodeInfo"`
	} `json:"status"`
}

type kubePod struct {
	Metadata struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Labels    map[string]string `json:"labels"`
	} `json:"metadata"`
	Status struct {
		Phase             string `json:"phase"`
		ContainerStatuses []struct {
			Ready bool `json:"ready"`
			State struct {
				Waiting *struct {
					Reason  string `json:"reason"`
					Message string `json:"message"`
				} `json:"waiting"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

type kubeDeployment struct {
	Status struct {
		Replicas      int `json:"replicas"`
		ReadyReplicas int `json:"readyReplicas"`
	} `json:"status"`
}

type kubeDaemonSet struct {
	Status struct {
		DesiredNumberScheduled int `json:"desiredNumberScheduled"`
		NumberReady            int `json:"numberReady"`
	} `json:"status"`
}

type kubeComponentStatus struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Conditions []struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	} `json:"conditions"`
}

type kubeIPPool struct {
	Spec struct {
		CIDR string `json:"cidr"`
	} `json:"spec"`
}

// Status performs post-install verification of controller state, Kubernetes
// control plane, system workloads, etcd and Calico networking.
func Status(ctx context.Context, w io.Writer, opts StatusOptions) error {
	if opts.ConfigPath == "" {
		opts.ConfigPath = ConfigPath
	}
	if opts.Kubeconfig == "" {
		opts.Kubeconfig = "/etc/kubernetes/admin.conf"
	}
	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	if opts.StateDir == "" {
		opts.StateDir = cfg.StateDir
	}
	report := StatusReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Cluster: StatusCluster{
			Version:       cfg.Cluster.Version,
			Endpoint:      cfg.Cluster.Endpoint,
			Network:       cfg.Cluster.Network,
			PodCIDR:       cfg.Cluster.PodCIDR,
			ServiceCIDR:   cfg.Cluster.ServiceCIDR,
			ExpectedNodes: len(cfg.Nodes),
			Kubeconfig:    opts.Kubeconfig,
		},
		Etcd: StatusEtcd{Endpoints: map[string]string{}},
	}
	for _, n := range cfg.Nodes {
		if n.Role == "control-plane" {
			report.Cluster.ControlPlanes++
		}
	}
	add := func(name, status, detail string) {
		report.Checks = append(report.Checks, Check{name, status, detail})
	}
	checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	// Tier 1: local controller state and orchestration.
	add("Configuration", "OK", fmt.Sprintf("%s: %s, %s, %d nodes (%d control-plane)",
		opts.ConfigPath, cfg.Cluster.Version, cfg.Cluster.Endpoint, len(cfg.Nodes), report.Cluster.ControlPlanes))
	checkService(add, "Controller service", "kube-fleet-controller")
	checkService(add, "Node service", "kube-fleet-node")
	if err := checkTCP(cfg.Listen); err != nil {
		add("Controller API", "FAIL", fmt.Sprintf("%s: %v", cfg.Listen, err))
	} else {
		add("Controller API", "OK", cfg.Listen)
	}
	checkJobs(add, opts.StateDir, &report.Jobs)

	// Tier 2: Kubernetes API, nodes, control plane components and etcd.
	if b, err := kubectl(checkCtx, opts.Kubeconfig, "get", "--raw=/readyz"); err != nil || strings.TrimSpace(string(b)) != "ok" {
		detail := "API server not ready"
		if err != nil {
			detail = err.Error()
		}
		add("API server", "FAIL", detail)
		finishReport(&report)
		return writeStatus(w, report, opts.JSON)
	}
	add("API server", "OK", "/readyz ok")

	pods, err := listKubePods(checkCtx, opts.Kubeconfig)
	if err != nil {
		add("Kubernetes pods", "FAIL", err.Error())
	} else {
		checkNodes(add, checkCtx, opts.Kubeconfig, cfg, &report.Nodes)
		checkControlPlanePods(add, pods, report.Cluster.ControlPlanes)
		checkSystemPods(add, pods, &report.Pods)
		checkComponents(add, checkCtx, opts.Kubeconfig)
		checkWorkloads(add, checkCtx, opts.Kubeconfig)
		checkCNI(add, checkCtx, opts.Kubeconfig, cfg, &report.Nodes)
	}
	checkEtcd(add, checkCtx, cfg, &report.Etcd)
	checkCertificates(add, checkCtx)

	finishReport(&report)
	if err := writeStatus(w, report, opts.JSON); err != nil {
		return err
	}
	if report.Summary.Fail > 0 {
		return fmt.Errorf("status checks failed: %d FAIL", report.Summary.Fail)
	}
	return nil
}

func finishReport(r *StatusReport) {
	for _, c := range r.Checks {
		switch c.Status {
		case "OK":
			r.Summary.OK++
		case "WARN":
			r.Summary.Warn++
		case "FAIL":
			r.Summary.Fail++
		}
	}
	r.Summary.Healthy = r.Summary.Fail == 0
}

func writeStatus(w io.Writer, r StatusReport, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	fmt.Fprintf(w, "=== controller status (%s) ===\n", r.GeneratedAt)
	c := r.Cluster
	fmt.Fprintf(w, "Cluster: version=%s endpoint=%s network=%s podCIDR=%s serviceCIDR=%s nodes=%d control-planes=%d\n",
		c.Version, c.Endpoint, c.Network, c.PodCIDR, c.ServiceCIDR, c.ExpectedNodes, c.ControlPlanes)
	for _, chk := range r.Checks {
		fmt.Fprintf(w, "[%-4s] %-22s %s\n", chk.Status, chk.Name, chk.Detail)
	}
	fmt.Fprintf(w, "Summary: OK=%d WARN=%d FAIL=%d healthy=%t\n", r.Summary.OK, r.Summary.Warn, r.Summary.Fail, r.Summary.Healthy)
	if len(r.Nodes) > 0 {
		fmt.Fprintln(w, "\nNodes:")
		fmt.Fprintf(w, "%-16s %-10s %-16s %-10s %s\n", "NAME", "STATUS", "ROLES", "VERSION", "INTERNAL-IP")
		for _, n := range r.Nodes {
			state := "NotReady"
			if n.Ready {
				state = "Ready"
			}
			fmt.Fprintf(w, "%-16s %-10s %-16s %-10s %s\n", n.Name, state, strings.Join(n.Roles, ","), n.Version, n.InternalIP)
		}
	}
	fmt.Fprintf(w, "\nJobs: total=%d succeeded=%d failed=%d active=%d uninstall=%d/%d\n",
		r.Jobs.Total, r.Jobs.Succeeded, r.Jobs.Failed, r.Jobs.Active, r.Jobs.UninstallSucceeded, r.Jobs.UninstallTotal)
	fmt.Fprintf(w, "Pods: total=%d running=%d abnormal=%d\n", r.Pods.Total, r.Pods.Running, len(r.Pods.Abnormal))
	for _, p := range r.Pods.Abnormal {
		fmt.Fprintf(w, "  - %s\n", p)
	}
	if len(r.Etcd.Endpoints) > 0 {
		keys := make([]string, 0, len(r.Etcd.Endpoints))
		for k := range r.Etcd.Endpoints {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprint(w, "Etcd:")
		for _, k := range keys {
			fmt.Fprintf(w, " %s=%s", k, r.Etcd.Endpoints[k])
		}
		fmt.Fprintf(w, " members=%d\n", r.Etcd.Members)
	}
	return nil
}

func checkService(add func(string, string, string), name, unit string) {
	b, err := exec.Command("systemctl", "is-active", unit).Output()
	state := strings.TrimSpace(string(b))
	if err != nil || state != "active" {
		add(name, "FAIL", fmt.Sprintf("%s is %s", unit, state))
		return
	}
	add(name, "OK", unit+" active")
}

func checkTCP(addr string) error {
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return err
	}
	return c.Close()
}

func checkJobs(add func(string, string, string), stateDir string, out *StatusJobs) {
	jobs, err := controller.Status(stateDir)
	if err != nil {
		add("Install tasks", "FAIL", err.Error())
		return
	}
	uninstall := 0
	uninstallOK := 0
	for _, j := range jobs {
		if j.Task.Kind == "uninstall-reset" || j.Task.Kind == "uninstall-restore" || j.Task.Kind == "uninstall-check" {
			uninstall++
			if j.Status == "succeeded" {
				uninstallOK++
			}
			continue
		}
		out.Total++
		switch j.Status {
		case "succeeded":
			out.Succeeded++
		case "failed":
			out.Failed++
			out.FailedJobs = append(out.FailedJobs, fmt.Sprintf("%s/%s: %s", j.Task.Name, j.Task.Kind, j.Error))
		default:
			out.Active++
		}
	}
	out.UninstallTotal = uninstall
	out.UninstallSucceeded = uninstallOK
	switch {
	case out.Failed > 0:
		add("Install tasks", "FAIL", fmt.Sprintf("%d/%d succeeded, %d failed, %d active; %s",
			out.Succeeded, out.Total, out.Failed, out.Active, strings.Join(out.FailedJobs, "; ")))
	case out.Active > 0:
		add("Install tasks", "WARN", fmt.Sprintf("%d/%d succeeded, %d active", out.Succeeded, out.Total, out.Active))
	case out.Total == 0:
		add("Install tasks", "WARN", "no install tasks found")
	default:
		add("Install tasks", "OK", fmt.Sprintf("%d/%d succeeded", out.Succeeded, out.Total))
	}
	if uninstall > 0 {
		status := "OK"
		if uninstallOK < uninstall {
			status = "WARN"
		}
		add("Uninstall state", status, fmt.Sprintf("%d/%d restore tasks succeeded", uninstallOK, uninstall))
	}
}

func kubectl(ctx context.Context, kubeconfig string, args ...string) ([]byte, error) {
	p, err := exec.LookPath("kubectl")
	if err != nil {
		return nil, fmt.Errorf("kubectl not found")
	}
	cmdArgs := append([]string{"--kubeconfig", kubeconfig, "--request-timeout=10s"}, args...)
	b, err := exec.CommandContext(ctx, p, cmdArgs...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("kubectl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(b)))
	}
	return b, nil
}

func kubectlJSON[T any](ctx context.Context, kubeconfig string, out *T, args ...string) error {
	b, err := kubectl(ctx, kubeconfig, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func listKubePods(ctx context.Context, kubeconfig string) ([]kubePod, error) {
	var list kubeList[kubePod]
	if err := kubectlJSON(ctx, kubeconfig, &list, "get", "pods", "-A", "-o", "json"); err != nil {
		return nil, err
	}
	return list.Items, nil
}

func checkNodes(add func(string, string, string), ctx context.Context, kubeconfig string, cfg config.File, out *[]StatusNode) {
	var list kubeList[kubeNode]
	if err := kubectlJSON(ctx, kubeconfig, &list, "get", "nodes", "-o", "json"); err != nil {
		add("Nodes", "FAIL", err.Error())
		return
	}
	expected := map[string]bool{}
	for _, n := range cfg.Nodes {
		expected[n.Name] = true
	}
	ready := 0
	for _, item := range list.Items {
		sn := StatusNode{Roles: []string{}}
		sn.Name = item.Metadata.Name
		sn.Version = item.Status.NodeInfo.KubeletVersion
		for k := range item.Metadata.Labels {
			if role, ok := strings.CutPrefix(k, "node-role.kubernetes.io/"); ok && role != "" {
				sn.Roles = append(sn.Roles, role)
			}
		}
		sort.Strings(sn.Roles)
		for _, a := range item.Status.Addresses {
			if a.Type == "InternalIP" {
				sn.InternalIP = a.Address
			}
		}
		for _, c := range item.Status.Conditions {
			if c.Type == "Ready" {
				sn.Ready = c.Status == "True"
			} else if c.Status != "False" {
				sn.Conditions = append(sn.Conditions, c.Type+"="+c.Status)
			}
		}
		if sn.Ready {
			ready++
		}
		*out = append(*out, sn)
	}
	sort.Slice(*out, func(i, j int) bool { return (*out)[i].Name < (*out)[j].Name })
	var missing, abnormal []string
	for name := range expected {
		found := false
		for _, n := range *out {
			if n.Name == name {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, name)
		}
	}
	for _, n := range *out {
		if !n.Ready {
			abnormal = append(abnormal, n.Name)
		}
	}
	sort.Strings(missing)
	sort.Strings(abnormal)
	detail := fmt.Sprintf("%d/%d Ready (expected %d)", ready, len(*out), len(expected))
	if len(missing) > 0 {
		detail += "; missing: " + strings.Join(missing, ",")
	}
	if len(abnormal) > 0 {
		detail += "; NotReady: " + strings.Join(abnormal, ",")
	}
	status := "OK"
	if len(missing) > 0 || len(abnormal) > 0 || ready < len(expected) {
		status = "FAIL"
	}
	add("Nodes", status, detail)
}

func checkControlPlanePods(add func(string, string, string), pods []kubePod, expected int) {
	components := []struct {
		label string
		name  string
	}{
		{"etcd", "etcd"},
		{"kube-apiserver", "kube-apiserver"},
		{"kube-controller-manager", "kube-controller-manager"},
		{"kube-scheduler", "kube-scheduler"},
	}
	var bad []string
	for _, comp := range components {
		count := 0
		for _, p := range pods {
			if p.Metadata.Namespace == "kube-system" && p.Metadata.Labels["component"] == comp.label && podHealthy(p) {
				count++
			}
		}
		if count != expected {
			bad = append(bad, fmt.Sprintf("%s=%d/%d", comp.name, count, expected))
		}
	}
	if len(bad) > 0 {
		add("Control-plane pods", "FAIL", strings.Join(bad, ", "))
	} else {
		add("Control-plane pods", "OK", fmt.Sprintf("etcd/apiserver/controller-manager/scheduler all %d/%d", expected, expected))
	}
}

func podHealthy(p kubePod) bool {
	if p.Status.Phase == "Succeeded" {
		return true
	}
	if p.Status.Phase != "Running" {
		return false
	}
	for _, cs := range p.Status.ContainerStatuses {
		if !cs.Ready {
			return false
		}
	}
	return true
}

func checkSystemPods(add func(string, string, string), pods []kubePod, out *StatusPods) {
	for _, p := range pods {
		out.Total++
		if podHealthy(p) {
			out.Running++
			continue
		}
		reason := p.Status.Phase
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				reason = cs.State.Waiting.Reason
			}
		}
		out.Abnormal = append(out.Abnormal, fmt.Sprintf("%s/%s (%s)", p.Metadata.Namespace, p.Metadata.Name, reason))
	}
	sort.Strings(out.Abnormal)
	if len(out.Abnormal) > 0 {
		status := "WARN"
		// Unhealthy pods in core namespaces block a healthy install.
		for _, p := range pods {
			if !podHealthy(p) && (p.Metadata.Namespace == "kube-system" || p.Metadata.Namespace == "tigera-operator") {
				status = "FAIL"
				break
			}
		}
		add("System pods", status, fmt.Sprintf("%d/%d healthy; abnormal: %s", out.Running, out.Total, strings.Join(out.Abnormal, ", ")))
	} else {
		add("System pods", "OK", fmt.Sprintf("%d/%d healthy", out.Running, out.Total))
	}
}

func checkComponents(add func(string, string, string), ctx context.Context, kubeconfig string) {
	var list kubeList[kubeComponentStatus]
	if err := kubectlJSON(ctx, kubeconfig, &list, "get", "cs", "-o", "json"); err != nil {
		add("ComponentStatus", "INFO", "endpoint unavailable on this Kubernetes version")
		return
	}
	var bad []string
	for _, item := range list.Items {
		for _, c := range item.Conditions {
			if c.Type == "Healthy" && c.Status != "True" {
				bad = append(bad, item.Metadata.Name)
			}
		}
	}
	if len(bad) > 0 {
		add("ComponentStatus", "FAIL", "unhealthy: "+strings.Join(bad, ","))
	} else {
		add("ComponentStatus", "OK", fmt.Sprintf("%d healthy", len(list.Items)))
	}
}

func checkWorkloads(add func(string, string, string), ctx context.Context, kubeconfig string) {
	var coredns kubeDeployment
	if err := kubectlJSON(ctx, kubeconfig, &coredns, "get", "deploy", "coredns", "-n", "kube-system", "-o", "json"); err != nil {
		add("CoreDNS", "FAIL", err.Error())
	} else if coredns.Status.Replicas == 0 || coredns.Status.ReadyReplicas < coredns.Status.Replicas {
		add("CoreDNS", "FAIL", fmt.Sprintf("%d/%d ready", coredns.Status.ReadyReplicas, coredns.Status.Replicas))
	} else {
		add("CoreDNS", "OK", fmt.Sprintf("%d/%d ready", coredns.Status.ReadyReplicas, coredns.Status.Replicas))
	}

	var deploys kubeList[struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Status struct {
			Replicas      int `json:"replicas"`
			ReadyReplicas int `json:"readyReplicas"`
		} `json:"status"`
	}]
	if err := kubectlJSON(ctx, kubeconfig, &deploys, "get", "deploy", "-A", "-o", "json"); err != nil {
		add("System deployments", "FAIL", err.Error())
	} else {
		var bad []string
		checked := 0
		for _, d := range deploys.Items {
			ns := d.Metadata.Namespace
			if ns != "kube-system" && ns != "calico-system" && ns != "tigera-operator" {
				continue
			}
			checked++
			if d.Status.ReadyReplicas < d.Status.Replicas {
				bad = append(bad, fmt.Sprintf("%s/%s %d/%d", ns, d.Metadata.Name, d.Status.ReadyReplicas, d.Status.Replicas))
			}
		}
		if len(bad) > 0 {
			add("System deployments", "FAIL", strings.Join(bad, ", "))
		} else {
			add("System deployments", "OK", fmt.Sprintf("%d deployments ready", checked))
		}
	}
}

func checkCNI(add func(string, string, string), ctx context.Context, kubeconfig string, cfg config.File, nodes *[]StatusNode) {
	switch cfg.Cluster.Network {
	case "calico":
		var ds kubeDaemonSet
		if err := kubectlJSON(ctx, kubeconfig, &ds, "get", "ds", "calico-node", "-n", "calico-system", "-o", "json"); err != nil {
			add("Calico daemon", "FAIL", err.Error())
		} else if ds.Status.DesiredNumberScheduled == 0 || ds.Status.NumberReady < ds.Status.DesiredNumberScheduled {
			add("Calico daemon", "FAIL", fmt.Sprintf("%d/%d ready", ds.Status.NumberReady, ds.Status.DesiredNumberScheduled))
		} else {
			add("Calico daemon", "OK", fmt.Sprintf("calico-system/calico-node %d/%d ready", ds.Status.NumberReady, ds.Status.DesiredNumberScheduled))
		}
		var pools kubeList[kubeIPPool]
		if err := kubectlJSON(ctx, kubeconfig, &pools, "get", "ippools.crd.projectcalico.org", "-o", "json"); err != nil {
			add("Calico IPPool", "FAIL", err.Error())
		} else if len(pools.Items) == 0 {
			add("Calico IPPool", "FAIL", "no IPPool found")
		} else {
			var cidrs []string
			for _, p := range pools.Items {
				cidrs = append(cidrs, p.Spec.CIDR)
			}
			status := "OK"
			if cfg.Cluster.PodCIDR != "" && !contains(cidrs, cfg.Cluster.PodCIDR) {
				status = "WARN"
			}
			add("Calico IPPool", status, strings.Join(cidrs, ", "))
		}
	case "cilium":
		var ds kubeDaemonSet
		if err := kubectlJSON(ctx, kubeconfig, &ds, "get", "ds", "cilium", "-n", "kube-system", "-o", "json"); err != nil {
			add("Cilium daemon", "FAIL", err.Error())
		} else if ds.Status.DesiredNumberScheduled == 0 || ds.Status.NumberReady < ds.Status.DesiredNumberScheduled {
			add("Cilium daemon", "FAIL", fmt.Sprintf("%d/%d ready", ds.Status.NumberReady, ds.Status.DesiredNumberScheduled))
		} else {
			add("Cilium daemon", "OK", fmt.Sprintf("kube-system/cilium %d/%d ready", ds.Status.NumberReady, ds.Status.DesiredNumberScheduled))
		}
		var cns kubeList[struct {
			Spec struct {
				IPAM struct {
					PodCIDRs []string `json:"podCIDRs"`
				} `json:"ipam"`
			} `json:"spec"`
		}]
		if err := kubectlJSON(ctx, kubeconfig, &cns, "get", "ciliumnodes.cilium.io", "-o", "json"); err != nil {
			add("Cilium nodes", "FAIL", err.Error())
		} else if len(*nodes) > 0 && len(cns.Items) != len(*nodes) {
			add("Cilium nodes", "FAIL", fmt.Sprintf("%d CiliumNode (expected %d)", len(cns.Items), len(*nodes)))
		} else {
			cniStatus, detail := "OK", fmt.Sprintf("%d CiliumNode", len(cns.Items))
			if cfg.Cluster.PodCIDR != "" {
				_, pool, err := net.ParseCIDR(cfg.Cluster.PodCIDR)
				if err != nil {
					cniStatus, detail = "WARN", "invalid cluster.yaml podCIDR: "+cfg.Cluster.PodCIDR
				} else {
					var cidrs, bad []string
					for _, item := range cns.Items {
						for _, cidr := range item.Spec.IPAM.PodCIDRs {
							cidrs = append(cidrs, cidr)
							ip, _, e := net.ParseCIDR(cidr)
							if e != nil || !pool.Contains(ip) {
								bad = append(bad, cidr)
							}
						}
					}
					if len(bad) > 0 {
						cniStatus, detail = "WARN", fmt.Sprintf("IPAM %s outside cluster.yaml %s", strings.Join(bad, ", "), cfg.Cluster.PodCIDR)
					} else if len(cidrs) > 0 {
						detail = fmt.Sprintf("%d CiliumNode, IPAM %s", len(cns.Items), strings.Join(cidrs, ", "))
					}
				}
			}
			add("Cilium nodes", cniStatus, detail)
		}
		if cfg.Cluster.ReplaceProxy {
			var kp kubeList[struct{}]
			if err := kubectlJSON(ctx, kubeconfig, &kp, "get", "ds", "kube-proxy", "-n", "kube-system", "-o", "json"); err == nil && len(kp.Items) > 0 {
				add("Cilium kube-proxy", "FAIL", "replaceProxy enabled but kube-proxy DaemonSet exists")
			} else {
				add("Cilium kube-proxy", "OK", "replaced by Cilium")
			}
		}
	default:
		add("CNI", "INFO", "no built-in checks for "+cfg.Cluster.Network)
	}
}

func contains(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}

func checkEtcd(add func(string, string, string), ctx context.Context, cfg config.File, out *StatusEtcd) {
	ca, err := os.ReadFile("/etc/kubernetes/pki/etcd/ca.crt")
	if err != nil {
		add("etcd health", "FAIL", err.Error())
		return
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		add("etcd health", "FAIL", "invalid etcd CA")
		return
	}
	cert, err := tls.LoadX509KeyPair("/etc/kubernetes/pki/etcd/server.crt", "/etc/kubernetes/pki/etcd/server.key")
	if err != nil {
		cert, err = tls.LoadX509KeyPair("/etc/kubernetes/pki/etcd/apiserver-etcd-client.crt", "/etc/kubernetes/pki/etcd/apiserver-etcd-client.key")
		if err != nil {
			add("etcd health", "FAIL", err.Error())
			return
		}
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			RootCAs: pool, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12,
		}},
	}
	var endpoints []string
	for _, n := range cfg.Nodes {
		if n.Role == "control-plane" {
			endpoints = append(endpoints, net.JoinHostPort(n.IP, "2379"))
		}
	}
	bad := 0
	for _, ep := range endpoints {
		resp, err := client.Get("https://" + ep + "/health")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.Contains(string(body), `"health":"true"`) {
				out.Endpoints[ep] = "healthy"
				continue
			}
		}
		out.Endpoints[ep] = "FAIL"
		bad++
	}
	if bad > 0 {
		add("etcd health", "FAIL", fmt.Sprintf("%d/%d endpoints unhealthy", bad, len(endpoints)))
	} else {
		add("etcd health", "OK", fmt.Sprintf("%d/%d endpoints healthy", len(endpoints), len(endpoints)))
	}
	resp, err := client.Post("https://"+endpoints[0]+"/v3/cluster/member/list", "application/json", bytes.NewBufferString("{}"))
	if err != nil {
		add("etcd members", "FAIL", err.Error())
		return
	}
	defer resp.Body.Close()
	var members struct {
		Members []json.RawMessage `json:"members"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&members); err != nil {
		add("etcd members", "FAIL", err.Error())
		return
	}
	out.Members = len(members.Members)
	status := "OK"
	if len(members.Members) != len(endpoints) {
		status = "FAIL"
	}
	add("etcd members", status, fmt.Sprintf("%d members (expected %d)", len(members.Members), len(endpoints)))
}

var residualRe = regexp.MustCompile(`^(\d+)([dmyh])$`)

func parseResidualDays(s string) (int, bool) {
	m := residualRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	switch m[2] {
	case "y":
		return n * 365, true
	case "m":
		return n * 30, true
	case "d":
		return n, true
	case "h":
		return 0, true
	}
	return 0, false
}

func checkCertificates(add func(string, string, string), ctx context.Context) {
	b, err := exec.CommandContext(ctx, "kubeadm", "certs", "check-expiration").Output()
	if err != nil {
		add("Certificates", "INFO", "kubeadm certs check-expiration unavailable")
		return
	}
	minDays := -1
	for _, line := range strings.Split(string(b), "\n") {
		for _, field := range strings.Fields(line) {
			if d, ok := parseResidualDays(field); ok && (minDays < 0 || d < minDays) {
				minDays = d
			}
		}
	}
	if minDays < 0 {
		add("Certificates", "INFO", "could not parse kubeadm certificate expiration")
		return
	}
	status := "OK"
	if minDays < 30 {
		status = "WARN"
	}
	add("Certificates", status, fmt.Sprintf("shortest residual validity: %d days", minDays))
}
