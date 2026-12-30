package config

import "testing"

func TestExample(t *testing.T) {
	c, err := Load("../../examples/cluster.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Cluster.Version != "v1.37.4" || c.Cluster.PodCIDR != "10.244.0.0/16" || len(c.Nodes) != 3 || c.System.Runtime != "containerd" {
		t.Fatalf("unexpected config: %+v", c)
	}
}
