package fleet

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
	"kube-fleet/internal/config"
)

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func valuesDocument(path string) (*yaml.Node, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("invalid values document")
	}
	return &doc, nil
}

// renderValues synchronizes the CNI values file with cluster.yaml. The values
// file remains operator-editable for all other settings; PodCIDR and Cilium's
// kube-proxy replacement are managed from cluster.yaml.
func renderValues(cfg config.File) error {
	doc, err := valuesDocument(cfg.Cluster.Values)
	if err != nil {
		return fmt.Errorf("read values %s: %w", cfg.Cluster.Values, err)
	}
	root := doc.Content[0]
	switch cfg.Cluster.Network {
	case "calico":
		pools := mappingValue(mappingValue(mappingValue(root, "installation"), "calicoNetwork"), "ipPools")
		if pools == nil || pools.Kind != yaml.SequenceNode || len(pools.Content) == 0 {
			return fmt.Errorf("values missing installation.calicoNetwork.ipPools[0]")
		}
		cidr := mappingValue(pools.Content[0], "cidr")
		if cidr == nil || cidr.Kind != yaml.ScalarNode {
			return fmt.Errorf("values missing installation.calicoNetwork.ipPools[0].cidr")
		}
		cidr.Tag = "!!str"
		cidr.Value = cfg.Cluster.PodCIDR
	case "cilium":
		operator := mappingValue(mappingValue(root, "ipam"), "operator")
		list := mappingValue(operator, "clusterPoolIPv4PodCIDRList")
		if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) == 0 {
			return fmt.Errorf("values missing ipam.operator.clusterPoolIPv4PodCIDRList[0]")
		}
		list.Content[0].Tag = "!!str"
		list.Content[0].Value = cfg.Cluster.PodCIDR
		want := "false"
		if cfg.Cluster.ReplaceProxy {
			want = "true"
		}
		kpr := mappingValue(root, "kubeProxyReplacement")
		if kpr == nil {
			root.Content = append(root.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "kubeProxyReplacement"},
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: want},
			)
		} else if kpr.Kind == yaml.ScalarNode {
			kpr.Tag = "!!str"
			kpr.Value = want
		}
	default:
		return fmt.Errorf("unsupported network %q", cfg.Cluster.Network)
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	return atomicFile(cfg.Cluster.Values, out, 0600)
}

// checkValues verifies that the rendered values file agrees with cluster.yaml.
func checkValues(cfg config.File) (string, error) {
	doc, err := valuesDocument(cfg.Cluster.Values)
	if err != nil {
		return "", err
	}
	root := doc.Content[0]
	switch cfg.Cluster.Network {
	case "calico":
		pools := mappingValue(mappingValue(mappingValue(root, "installation"), "calicoNetwork"), "ipPools")
		if pools == nil || pools.Kind != yaml.SequenceNode || len(pools.Content) == 0 {
			return "", fmt.Errorf("missing installation.calicoNetwork.ipPools[0]")
		}
		cidr := mappingValue(pools.Content[0], "cidr")
		if cidr == nil || cidr.Kind != yaml.ScalarNode {
			return "", fmt.Errorf("missing installation.calicoNetwork.ipPools[0].cidr")
		}
		if cidr.Value != cfg.Cluster.PodCIDR {
			return "", fmt.Errorf("CIDR %s differs from cluster.yaml %s", cidr.Value, cfg.Cluster.PodCIDR)
		}
	case "cilium":
		list := mappingValue(mappingValue(mappingValue(root, "ipam"), "operator"), "clusterPoolIPv4PodCIDRList")
		if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) == 0 {
			return "", fmt.Errorf("missing ipam.operator.clusterPoolIPv4PodCIDRList[0]")
		}
		if list.Content[0].Value != cfg.Cluster.PodCIDR {
			return "", fmt.Errorf("CIDR %s differs from cluster.yaml %s", list.Content[0].Value, cfg.Cluster.PodCIDR)
		}
		want := "false"
		if cfg.Cluster.ReplaceProxy {
			want = "true"
		}
		kpr := mappingValue(root, "kubeProxyReplacement")
		if kpr == nil || kpr.Value != want {
			return "", fmt.Errorf("kubeProxyReplacement differs from replaceProxy=%t", cfg.Cluster.ReplaceProxy)
		}
	default:
		return "", fmt.Errorf("unsupported network %q", cfg.Cluster.Network)
	}
	return "synced with " + cfg.Cluster.PodCIDR, nil
}
