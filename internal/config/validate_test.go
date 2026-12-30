package config

import (
	"kube-fleet/internal/protocol"
	"testing"
)

func TestValidateCluster(t *testing.T) {
	spec := protocol.Spec{Version: "v1.37.4", Endpoint: "10.0.0.1:6443", Network: "calico"}
	nodes := []protocol.Node{{Name: "cp1", IP: "10.0.0.1", Role: "control-plane"}}
	if err := ValidateCluster(spec, nodes); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		spec  protocol.Spec
		nodes []protocol.Node
	}{
		{protocol.Spec{Version: "latest", Endpoint: spec.Endpoint, Network: spec.Network}, nodes},
		{protocol.Spec{Version: spec.Version, Endpoint: "api", Network: spec.Network}, nodes},
		{protocol.Spec{Version: spec.Version, Endpoint: spec.Endpoint, Network: "unknown"}, nodes},
		{spec, append(append([]protocol.Node{}, nodes...), nodes[0])},
		{spec, []protocol.Node{{Name: "cp1", IP: "10.0.0.1", Role: "worker"}}},
		{spec, append(append([]protocol.Node{}, nodes...), protocol.Node{Name: "cp2", IP: "10.0.0.2", Role: "control-plane"})},
	}
	for i, tc := range cases {
		if ValidateCluster(tc.spec, tc.nodes) == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}
