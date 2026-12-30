// Package cluster executes a small allowlist of local Kubernetes operations.
package cluster

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"kube-fleet/internal/kubeconfig"
	"kube-fleet/internal/progress"
	"kube-fleet/internal/protocol"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func command(ctx context.Context, name string, args ...string) (out string, retErr error) {
	finish := progress.Start(name)
	defer func() { finish(retErr) }()
	cmd := exec.CommandContext(ctx, name, args...)
	if name == "kubeadm" {
		phases := &progress.PhaseWriter{}
		cmd.Stdout = phases
		cmd.Stderr = phases
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("%s failed: %w", name, err)
		}
		return "", nil
	}
	b, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s failed: %w (inspect local system logs)", name, err)
	}
	return string(b), nil
}
func Run(ctx context.Context, t protocol.Task) (string, error) {
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("root required")
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`).MatchString(t.Name) {
		return "", fmt.Errorf("invalid node name")
	}
	switch t.Kind {
	case "issue-join":
		b, err := exec.CommandContext(ctx, "kubeadm", "token", "create", "--ttl", "30m").Output()
		if err != nil {
			return "", fmt.Errorf("create join token: %w", err)
		}
		token := strings.TrimSpace(string(b))
		if !regexp.MustCompile(`^[a-z0-9]{6}\.[a-z0-9]{16}$`).MatchString(token) {
			return "", fmt.Errorf("invalid generated token")
		}
		return token, nil
	case "drain-node", "delete-node":
		if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`).MatchString(t.Profile) {
			return "", fmt.Errorf("invalid target node")
		}
		args := []string{"--kubeconfig", "/etc/kubernetes/admin.conf"}
		if t.Kind == "drain-node" {
			args = append(args, "drain", t.Profile, "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=10m")
		} else {
			args = append(args, "delete", "node", t.Profile, "--ignore-not-found=true")
		}
		_, err := command(ctx, "kubectl", args...)
		return "", err
	case "remove-worker":
		_, err := UninstallReset(ctx, t)
		return "", err
	case "check":
		for _, bin := range []string{"kubeadm", "kubelet", "kubectl", "containerd"} {
			if _, err := exec.LookPath(bin); err != nil {
				return "", fmt.Errorf("missing %s; run system profiles first", bin)
			}
		}
		st, err := os.Stat("/run/containerd/containerd.sock")
		if err != nil || st.Mode()&os.ModeSocket == 0 {
			return "", fmt.Errorf("containerd socket unavailable")
		}
		out, err := exec.CommandContext(ctx, "kubeadm", "version", "-o", "short").Output()
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(string(out)) != t.Spec.Version {
			return "", fmt.Errorf("kubeadm version does not match cluster")
		}
		return "", nil
	case "init":
		if _, err := os.Stat("/etc/kubernetes/admin.conf"); err == nil {
			return "", fmt.Errorf("cluster already exists; inspect before retry")
		}
		if err := validateJoin(t); err != nil {
			return "", err
		}
		args := []string{"init", "--kubernetes-version", t.Spec.Version, "--control-plane-endpoint", t.Spec.Endpoint, "--apiserver-advertise-address", t.IP, "--node-name", t.Name, "--cri-socket", "unix:///run/containerd/containerd.sock", "--pod-network-cidr", t.Spec.PodCIDR, "--service-cidr", t.Spec.ServiceCIDR, "--token", t.Token, "--upload-certs", "--certificate-key", t.CertKey}
		if t.Spec.ReplaceProxy {
			args = append(args, "--skip-phases=addon/kube-proxy")
		}
		if _, err := command(ctx, "kubeadm", args...); err != nil {
			return "", err
		}
		if err := kubeconfig.Root(); err != nil {
			return "", err
		}
		slog.Info("root kubeconfig ready", "path", "/root/.kube/config")
		b, err := os.ReadFile("/etc/kubernetes/pki/ca.crt")
		if err != nil {
			return "", err
		}
		block, _ := pem.Decode(b)
		if block == nil {
			return "", fmt.Errorf("invalid CA")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", err
		}
		hash := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
		return "sha256:" + hex.EncodeToString(hash[:]), nil
	case "join":
		if _, err := os.Stat("/etc/kubernetes/kubelet.conf"); err == nil {
			return "", fmt.Errorf("node already joined; inspect before retry")
		}
		if err := validateJoin(t); err != nil {
			return "", err
		}
		args := []string{"join", t.Spec.Endpoint, "--token", t.Token, "--discovery-token-ca-cert-hash", t.CAHash, "--node-name", t.Name, "--cri-socket", "unix:///run/containerd/containerd.sock"}
		if t.CertKey != "" {
			args = append(args, "--control-plane", "--certificate-key", t.CertKey, "--apiserver-advertise-address", t.IP)
		}
		_, err := command(ctx, "kubeadm", args...)
		if err == nil && t.CertKey != "" {
			err = kubeconfig.Root()
			if err == nil {
				slog.Info("root kubeconfig ready", "path", "/root/.kube/config")
			}
		}
		return "", err
	case "network":
		// Chart and values must be preinstalled, trusted local artifacts on the first control plane.
		if !filepath.IsAbs(t.Spec.Chart) || !filepath.IsAbs(t.Spec.Values) {
			return "", fmt.Errorf("absolute local chart and values paths required")
		}
		release, ns := "", ""
		switch t.Spec.Network {
		case "calico":
			release, ns = "calico", "tigera-operator"
		case "cilium":
			release, ns = "cilium", "kube-system"
		case "flannel":
			release, ns = "flannel", "kube-flannel"
		default:
			return "", fmt.Errorf("unsupported network")
		}
		if t.Spec.CRDChart != "" {
			if !filepath.IsAbs(t.Spec.CRDChart) {
				return "", fmt.Errorf("absolute CRD chart required")
			}
			// CRDs can exceed the Kubernetes Secret size limit for Helm releases.
			// Render locally and apply with server-side field ownership.
			render := exec.CommandContext(ctx, "helm", "template", t.Spec.Network+"-crds", t.Spec.CRDChart, "--kube-version", strings.TrimPrefix(t.Spec.Version, "v"), "--api-versions", "admissionregistration.k8s.io/v1/MutatingAdmissionPolicy")
			manifest, err := render.Output()
			if err != nil {
				return "", fmt.Errorf("CRD rendering failed: %w", err)
			}
			apply := exec.CommandContext(ctx, "kubectl", "--kubeconfig", "/etc/kubernetes/admin.conf", "apply", "--server-side", "--field-manager=kube-fleet", "-f", "-")
			apply.Stdin = bytes.NewReader(manifest)
			if _, err = apply.CombinedOutput(); err != nil {
				return "", fmt.Errorf("CRD server-side apply failed: %w", err)
			}
		}
		if ns == "kube-flannel" {
			// Helm creates the namespace; apply the privileged label before installation.
			if _, err := command(ctx, "kubectl", "--kubeconfig", "/etc/kubernetes/admin.conf", "create", "namespace", ns); err != nil {
				if _, err = command(ctx, "kubectl", "--kubeconfig", "/etc/kubernetes/admin.conf", "get", "namespace", ns); err != nil {
					return "", err
				}
			}
			if _, err := command(ctx, "kubectl", "--kubeconfig", "/etc/kubernetes/admin.conf", "label", "namespace", ns, "pod-security.kubernetes.io/enforce=privileged", "--overwrite"); err != nil {
				return "", err
			}
		}
		_, err := command(ctx, "helm", "upgrade", "--install", release, t.Spec.Chart, "--namespace", ns, "--create-namespace", "--kubeconfig", "/etc/kubernetes/admin.conf", "-f", t.Spec.Values, "--wait", "--timeout", "10m")
		return "", err
	case "verify":
		_, err := command(ctx, "kubectl", "--kubeconfig", "/etc/kubernetes/admin.conf", "wait", "--for=condition=Ready", "nodes", "--all", "--timeout=5m")
		if err != nil {
			return "", err
		}
		_, err = command(ctx, "kubectl", "--kubeconfig", "/etc/kubernetes/admin.conf", "-n", "kube-system", "rollout", "status", "deployment/coredns", "--timeout=5m")
		return "", err
	default:
		return "", fmt.Errorf("unsupported operation %q", t.Kind)
	}
}
func validateJoin(t protocol.Task) error {
	if !regexp.MustCompile(`^[a-z0-9]{6}\.[a-z0-9]{16}$`).MatchString(t.Token) || (t.CertKey != "" && !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(t.CertKey)) {
		return fmt.Errorf("invalid bootstrap credentials")
	}
	if t.Kind == "join" && !strings.HasPrefix(t.CAHash, "sha256:") {
		return fmt.Errorf("missing CA hash")
	}
	return nil
}
