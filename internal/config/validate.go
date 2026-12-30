package config

import (
	"fmt"
	"kube-fleet/internal/protocol"
	"net"
	"regexp"
)

func ValidateCluster(spec protocol.Spec, nodes []protocol.Node) error {
	if !regexp.MustCompile(`^v1\.[0-9]+\.[0-9]+$`).MatchString(spec.Version) {
		return fmt.Errorf("invalid Kubernetes version")
	}
	if _, _, err := net.SplitHostPort(spec.Endpoint); err != nil {
		return fmt.Errorf("endpoint must include host and port")
	}
	if spec.Network != "calico" && spec.Network != "cilium" && spec.Network != "flannel" {
		return fmt.Errorf("unsupported network")
	}
	names, ips := map[string]bool{}, map[string]bool{}
	cp := 0
	for _, n := range nodes {
		if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`).MatchString(n.Name) || names[n.Name] || net.ParseIP(n.IP) == nil || ips[n.IP] {
			return fmt.Errorf("invalid or duplicate node %q", n.Name)
		}
		names[n.Name] = true
		ips[n.IP] = true
		switch n.Role {
		case "control-plane":
			cp++
		case "worker":
		default:
			return fmt.Errorf("invalid role %q", n.Role)
		}
	}
	if cp == 0 || cp%2 == 0 {
		return fmt.Errorf("control-plane count must be positive and odd")
	}
	return nil
}
