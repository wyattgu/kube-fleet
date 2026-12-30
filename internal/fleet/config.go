// Package fleet implements the simplified installation workflow.
package fleet

import (
	_ "embed"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
	"kube-fleet/internal/config"
	"kube-fleet/internal/protocol"
)

const (
	Home       = "/etc/kube-fleet"
	ConfigPath = Home + "/cluster.yaml"
	NodePath   = Home + "/node.yaml"
	BundleDir  = Home + "/bundles"
	Binary     = "/usr/local/bin/controller"
)

type NodeConfig struct {
	Server    string `yaml:"server"`
	Name      string `yaml:"name"`
	IP        string `yaml:"ip"`
	CAFile    string `yaml:"caFile"`
	TokenFile string `yaml:"tokenFile"`
}

//go:embed templates/calico-values.yaml
var calicoValues []byte

//go:embed templates/cilium-values.yaml
var ciliumValues []byte

const controllerUnit = `[Unit]
Description=Kube Fleet Controller
After=network-online.target
Wants=network-online.target
[Service]
User=root
UMask=0077
ExecStart=/usr/local/bin/controller serve
Restart=on-failure
RestartSec=5
[Install]
WantedBy=multi-user.target
`
const nodeUnit = `[Unit]
Description=Kube Fleet Node
After=network-online.target
Wants=network-online.target
[Service]
User=root
UMask=0077
ExecStart=/usr/local/bin/controller node
Restart=on-failure
RestartSec=5
[Install]
WantedBy=multi-user.target
`

func LocalIP() (string, error) {
	// UDP connect selects the local route without sending a packet.
	c, err := net.Dial("udp4", "192.0.2.1:80")
	if err != nil {
		return "", fmt.Errorf("cannot determine local IPv4 address: %w", err)
	}
	defer c.Close()
	a, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok || a.IP.IsLoopback() || a.IP.IsUnspecified() {
		return "", fmt.Errorf("local IPv4 address unavailable")
	}
	return a.IP.String(), nil
}

func Generate(network string) error {
	if err := requireRoot(); err != nil {
		return err
	}
	var valuesPath, chart, crdChart string
	var values []byte
	switch network {
	case "calico":
		valuesPath, chart, crdChart, values = Home+"/calico-values.yaml", "/opt/kube-fleet/tigera.tgz", "/opt/kube-fleet/native-crds.tgz", calicoValues
	case "cilium":
		valuesPath, chart, crdChart, values = Home+"/cilium-values.yaml", "/opt/kube-fleet/cilium.tgz", "", ciliumValues
	default:
		return fmt.Errorf("network must be calico or cilium")
	}
	if _, err := os.Lstat(ConfigPath); err == nil {
		return fmt.Errorf("%s already exists; edit it directly", ConfigPath)
	} else if !os.IsNotExist(err) {
		return err
	}
	ip, err := LocalIP()
	if err != nil {
		return err
	}
	cfg := config.File{
		StateDir: Home + "/controller", Listen: net.JoinHostPort(ip, "8443"), TLSHost: ip,
		System:  config.System{Packages: []string{"golang-go", "git", "curl"}, Runtime: "containerd", KubernetesPackages: true},
		Cluster: protocol.Spec{Version: "v1.37.4", AptVersion: "1.37.4-1.1", Endpoint: net.JoinHostPort(ip, "6443"), Network: network, PodCIDR: "10.244.0.0/16", ServiceCIDR: "10.96.0.0/12", Chart: chart, CRDChart: crdChart, Values: valuesPath},
		Nodes:   []protocol.Node{{Name: "master1", IP: ip, Role: "control-plane"}},
	}
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(Home, 0700); err != nil {
		return err
	}
	files := []struct {
		path string
		data []byte
	}{
		{valuesPath, values},
		{Home + "/generated/kube-fleet-controller.service", []byte(controllerUnit)},
		{Home + "/generated/kube-fleet-node.service", []byte(nodeUnit)},
		{ConfigPath, b},
	}
	// Never overwrite operator-edited files.
	for _, f := range files {
		if _, err = os.Lstat(f.path); err == nil {
			return fmt.Errorf("%s already exists", f.path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	for _, f := range files {
		if err = writeNew(f.path, f.data, 0600); err != nil {
			return err
		}
	}
	return nil
}

func writeNew(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
func atomicFile(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".fleet-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(b)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func requireRoot() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root privileges required")
	}
	return nil
}
