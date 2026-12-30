package fleet

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"

	"kube-fleet/internal/config"
)

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func Flight(w io.Writer) error {
	var checks []Check
	add := func(name, status, detail string) { checks = append(checks, Check{name, status, detail}) }
	if runtime.GOOS != "linux" {
		add("OS", "FAIL", "Debian Linux required")
	} else {
		b, err := os.ReadFile("/etc/os-release")
		if err != nil || !strings.Contains(string(b), "ID=debian") {
			add("OS", "FAIL", "Debian required")
		} else {
			add("OS", "OK", "Debian")
		}
	}
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		add("Architecture", "OK", runtime.GOARCH)
	} else {
		add("Architecture", "FAIL", runtime.GOARCH)
	}
	if os.Geteuid() == 0 {
		add("Privileges", "OK", "root")
	} else {
		add("Privileges", "FAIL", "run as root")
	}
	for _, bin := range []string{"apt-get", "systemctl", "modprobe", "sysctl"} {
		if p, err := exec.LookPath(bin); err == nil {
			add(bin, "OK", p)
		} else {
			add(bin, "FAIL", "missing")
		}
	}
	if runtime.GOOS == "linux" {
		var st syscall.Statfs_t
		if err := syscall.Statfs("/", &st); err == nil {
			free := uint64(st.Bavail) * uint64(st.Bsize) / (1024 * 1024)
			if free < 4096 {
				add("Disk", "FAIL", fmt.Sprintf("%d MiB available; need at least 4096", free))
			} else {
				add("Disk", "OK", fmt.Sprintf("%d MiB available", free))
			}
		} else {
			add("Disk", "WARN", err.Error())
		}
		if b, err := os.ReadFile("/proc/swaps"); err == nil && len(strings.Fields(string(b))) > 5 {
			add("Swap", "FAIL", "disable swap or explicitly configure kubelet before installation")
		} else {
			add("Swap", "OK", "no active swap detected")
		}
		client := http.Client{Timeout: 5 * time.Second}
		for _, url := range []string{"https://pkgs.k8s.io", "https://quay.io/v2/"} {
			resp, err := client.Head(url)
			if err != nil {
				add("Network", "WARN", url+" "+err.Error())
			} else {
				resp.Body.Close()
				add("Network", "OK", url)
			}
		}
	}
	if ip, err := LocalIP(); err == nil {
		add("Local route", "OK", ip)
	} else {
		add("Local route", "FAIL", err.Error())
	}
	if _, err := os.Stat(ConfigPath); os.IsNotExist(err) {
		add("Configuration", "INFO", "run controller generate")
	} else if err != nil {
		add("Configuration", "FAIL", err.Error())
	} else {
		cfg, err := config.Load(ConfigPath)
		if err != nil {
			add("Configuration", "FAIL", err.Error())
		} else {
			add("Configuration", "OK", ConfigPath)
			if detail, e := checkValues(cfg); e != nil {
				add("Values sync", "WARN", fmt.Sprintf("%v; run controller init to re-render", e))
			} else {
				add("Values sync", "OK", detail)
			}
			if len(cfg.Nodes) > 0 {
				if cfg.Nodes[0].Role == "control-plane" && hasLocalIP(cfg.Nodes[0].IP) {
					add("First control plane", "OK", cfg.Nodes[0].IP)
				} else {
					add("First control plane", "FAIL", "first node IP must be local to Controller")
				}
			}
			for _, path := range []string{cfg.Cluster.Chart, cfg.Cluster.CRDChart, cfg.Cluster.Values} {
				if path == "" {
					continue
				}
				if _, err := os.Stat(path); err != nil {
					if path == cfg.Cluster.Values || (cfg.Cluster.Network != "calico" && cfg.Cluster.Network != "cilium") {
						add("Asset", "FAIL", path+" is missing")
					} else {
						add("Asset", "INFO", path+" will be downloaded by init")
					}
				} else {
					add("Asset", "OK", path)
				}
			}
			if _, err := os.Stat(cfg.StateDir); err == nil {
				add("Controller state", "INFO", "existing state; verify ownership before init")
			}
		}
	}
	bad := false
	for _, c := range checks {
		fmt.Fprintf(w, "[%-4s] %-20s %s\n", c.Status, c.Name, c.Detail)
		if c.Status == "FAIL" {
			bad = true
		}
	}
	if bad {
		return fmt.Errorf("flight checks failed")
	}
	return nil
}
func hasLocalIP(ip string) bool {
	target := net.ParseIP(ip)
	if target == nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		host, _, err := net.ParseCIDR(a.String())
		if err == nil && host.Equal(target) {
			return true
		}
	}
	return false
}
