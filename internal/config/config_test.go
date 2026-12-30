package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	const input = `
stateDir: /etc/kube-fleet/controller
listen: 10.0.0.1:8443
tlsHost: 10.0.0.1
system:
  runtime: containerd
  kubernetesPackages: true
cluster:
  version: v1.37.4
  aptVersion: 1.37.4-1.1
  endpoint: 10.0.0.1:6443
  network: calico
  podCIDR: 10.244.0.0/16
  serviceCIDR: 10.96.0.0/12
  chart: /opt/kube-fleet/tigera.tgz
  values: /etc/kube-fleet/calico-values.yaml
nodes:
  - name: master1
    ip: 10.0.0.1
    role: control-plane
`
	path := filepath.Join(t.TempDir(), "cluster.yaml")
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Cluster.Version != "v1.37.4" || c.Cluster.PodCIDR != "10.244.0.0/16" || len(c.Nodes) != 1 || c.System.Runtime != "containerd" {
		t.Fatalf("unexpected config: %+v", c)
	}
}
