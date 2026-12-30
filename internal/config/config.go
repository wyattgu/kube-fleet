package config

import (
	"fmt"
	"gopkg.in/yaml.v3"
	"kube-fleet/internal/protocol"
	"os"
)

type System struct {
	Packages           []string `yaml:"packages" json:"packages"`
	Runtime            string   `yaml:"runtime" json:"runtime"`
	KubernetesPackages bool     `yaml:"kubernetesPackages" json:"kubernetesPackages"`
}
type File struct {
	StateDir string          `yaml:"stateDir"`
	Listen   string          `yaml:"listen"`
	TLSHost  string          `yaml:"tlsHost"`
	System   System          `yaml:"system"`
	Cluster  protocol.Spec   `yaml:"cluster"`
	Nodes    []protocol.Node `yaml:"nodes"`
}

func Load(path string) (File, error) {
	var c File
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err = d.Decode(&c); err != nil {
		return c, err
	}
	if c.StateDir == "" {
		c.StateDir = "/etc/kube-fleet/controller"
	}
	if c.Listen == "" || c.TLSHost == "" {
		return c, fmt.Errorf("listen and tlsHost required")
	}
	if c.System.Runtime != "" && c.System.Runtime != "containerd" {
		return c, fmt.Errorf("runtime must be containerd")
	}
	if err = ValidateCluster(c.Cluster, c.Nodes); err != nil {
		return c, err
	}
	return c, nil
}
