package cluster

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"kube-fleet/internal/protocol"
	"kube-fleet/internal/system"
	"os"
	"os/exec"
)

// UninstallCheck verifies the target cluster before any destructive operation.
func UninstallCheck(ctx context.Context, t protocol.Task) (string, error) {
	if os.Geteuid() != 0 {
		return "", fmt.Errorf("root required")
	}
	if t.Profile != "full" && t.Profile != "cluster" && t.Profile != "legacy-cluster" {
		return "", fmt.Errorf("invalid uninstall mode")
	}
	if t.Profile == "full" {
		if err := system.CheckFullRestore(ctx); err != nil {
			return "", err
		}
	}
	if t.Profile == "cluster" {
		if err := system.CheckRestore(t.Profile == "full"); err != nil {
			return "", err
		}
	}
	b, err := exec.CommandContext(ctx, "kubectl", "config", "view", "--kubeconfig", "/etc/kubernetes/kubelet.conf", "--minify", "-o", "json").Output()
	if err != nil {
		return "", fmt.Errorf("cannot identify cluster from kubelet.conf: %w", err)
	}
	var cfg struct {
		Clusters []struct {
			Cluster struct {
				Server string `json:"server"`
			} `json:"cluster"`
		} `json:"clusters"`
	}
	if err = json.Unmarshal(b, &cfg); err != nil {
		return "", err
	}
	if len(cfg.Clusters) != 1 {
		return "", fmt.Errorf("invalid kubelet cluster configuration")
	}
	ca, err := os.ReadFile("/etc/kubernetes/pki/ca.crt")
	if err != nil {
		return "", fmt.Errorf("read cluster CA: %w", err)
	}
	client, err := os.ReadFile("/var/lib/kubelet/pki/kubelet-client-current.pem")
	if err != nil {
		return "", fmt.Errorf("read kubelet client certificate: %w", err)
	}
	if err = verifyIdentity(cfg.Clusters[0].Cluster.Server, t.Name, t.IP, t.Spec.Endpoint, t.CAHash, ca, client); err != nil {
		return "", err
	}
	return "preflight passed", nil
}

// verifyIdentity accepts kubeadm's local control-plane API address only when
// the kubelet certificate is signed by the pinned cluster CA.
func verifyIdentity(server, name, ip, endpoint, caHash string, caPEM, clientPEM []byte) error {
	if server != "https://"+endpoint && server != "https://"+ip+":6443" {
		return fmt.Errorf("cluster API endpoint does not match")
	}
	block, _ := pem.Decode(caPEM)
	if block == nil {
		return fmt.Errorf("invalid cluster CA")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(ca.RawSubjectPublicKeyInfo)
	if caHash != "sha256:"+hex.EncodeToString(hash[:]) {
		return fmt.Errorf("cluster CA fingerprint does not match")
	}
	block, _ = pem.Decode(clientPEM)
	if block == nil {
		return fmt.Errorf("invalid kubelet client certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	if cert.Subject.CommonName != "system:node:"+name {
		return fmt.Errorf("kubelet certificate identity does not match node %s", name)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err = cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("verify kubelet client certificate: %w", err)
	}
	return nil
}

// UninstallReset resets a dedicated node after all nodes passed preflight.
func UninstallReset(ctx context.Context, t protocol.Task) (string, error) {
	if _, err := UninstallCheck(ctx, t); err != nil {
		return "", err
	}
	// Remove the root kubeconfig only when it is the installed admin.conf.
	admin, _ := os.ReadFile("/etc/kubernetes/admin.conf")
	rootConfig, _ := os.ReadFile("/root/.kube/config")
	removeRoot := len(admin) > 0 && bytes.Equal(admin, rootConfig)
	if t.Profile != "legacy-cluster" && system.RootConfigExisted() {
		removeRoot = false
	}
	if _, err := command(ctx, "systemctl", "stop", "kubelet"); err != nil {
		return "", err
	}
	if _, err := command(ctx, "kubeadm", "reset", "--force", "--cri-socket", "unix:///run/containerd/containerd.sock"); err != nil {
		return "", err
	}
	if err := system.CleanRuntimeContainers(ctx); err != nil {
		return "", err
	}
	paths := []string{"/etc/kubernetes", "/var/lib/kubelet", "/var/lib/etcd", "/etc/cni/net.d", "/var/lib/cni", "/var/lib/calico", "/run/calico", "/run/flannel", "/var/lib/cilium", "/run/cilium"}
	if err := system.UnmountPaths(paths); err != nil {
		return "", err
	}
	if err := system.EnsureNoMounts(paths); err != nil {
		return "", err
	}
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return "", fmt.Errorf("remove %s: %w", p, err)
		}
	}
	if removeRoot {
		if err := os.Remove("/root/.kube/config"); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return "cluster files removed; inspect host networking", nil
}
