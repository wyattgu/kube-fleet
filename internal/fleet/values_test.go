package fleet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
)

func TestRenderValuesCalico(t *testing.T) {
	dir := t.TempDir()
	values := filepath.Join(dir, "calico-values.yaml")
	if err := os.WriteFile(values, calicoValues, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.File{Cluster: protocol.Spec{Network: "calico", PodCIDR: "10.245.0.0/16", Values: values}}
	if err := renderValues(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := checkValues(cfg); err != nil {
		t.Fatalf("values not synced: %v", err)
	}
	b, err := os.ReadFile(values)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "cidr: 10.245.0.0/16") {
		t.Fatalf("CIDR not rendered:\n%s", b)
	}
	cfg.Cluster.PodCIDR = "10.247.0.0/16"
	if _, err := checkValues(cfg); err == nil {
		t.Fatal("expected mismatch when podCIDR changes without re-render")
	}
}

func TestRenderValuesCilium(t *testing.T) {
	dir := t.TempDir()
	values := filepath.Join(dir, "cilium-values.yaml")
	if err := os.WriteFile(values, ciliumValues, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.File{Cluster: protocol.Spec{Network: "cilium", PodCIDR: "10.246.0.0/16", ReplaceProxy: true, Values: values}}
	if err := renderValues(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := checkValues(cfg); err != nil {
		t.Fatalf("values not synced: %v", err)
	}
	b, err := os.ReadFile(values)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "ipam:") || !strings.Contains(string(b), `clusterPoolIPv4PodCIDRList: ["10.246.0.0/16"]`) || !strings.Contains(string(b), `kubeProxyReplacement: "true"`) {
		t.Fatalf("values not rendered:\n%s", b)
	}
	cfg.Cluster.ReplaceProxy = false
	if _, err := checkValues(cfg); err == nil {
		t.Fatal("expected mismatch when replaceProxy changes without re-render")
	}
	if err := renderValues(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := checkValues(cfg); err != nil {
		t.Fatalf("values not synced after re-render: %v", err)
	}
}
