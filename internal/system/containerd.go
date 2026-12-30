package system

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func Runtime(ctx context.Context) error {
	if err := root(); err != nil {
		return err
	}
	for _, p := range []string{"/etc/containerd/config.toml", "/etc/sysctl.d/90-kube-fleet.conf", "/etc/modules-load.d/kube-fleet.conf"} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return fmt.Errorf("refusing to overwrite %s", p)
		}
	}
	if err := Apt(ctx, []string{"ca-certificates", "containerd", "conntrack", "socat", "ipset"}); err != nil {
		return err
	}
	write := func(p, s string) error { return os.WriteFile(p, []byte(s), 0644) }
	if err := write("/etc/modules-load.d/kube-fleet.conf", "overlay\nbr_netfilter\n"); err != nil {
		return err
	}
	for _, m := range []string{"overlay", "br_netfilter"} {
		if err := run(ctx, "modprobe", m); err != nil {
			return err
		}
	}
	if err := write("/etc/sysctl.d/90-kube-fleet.conf", "net.bridge.bridge-nf-call-iptables = 1\nnet.bridge.bridge-nf-call-ip6tables = 1\nnet.ipv4.ip_forward = 1\n"); err != nil {
		return err
	}
	if err := run(ctx, "sysctl", "--system"); err != nil {
		return err
	}
	// Debian may create its own default config during package installation.
	if err := os.MkdirAll(filepath.Dir("/etc/containerd/config.toml"), 0755); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, "containerd", "config", "default").Output()
	if err != nil {
		return err
	}
	s := string(out)
	if !regexp.MustCompile(`SystemdCgroup\s*=\s*false`).MatchString(s) {
		return fmt.Errorf("unsupported containerd config")
	}
	s = regexp.MustCompile(`SystemdCgroup\s*=\s*false`).ReplaceAllString(s, "SystemdCgroup = true")
	s = strings.ReplaceAll(s, `bin_dir = "/usr/lib/cni"`, `bin_dir = "/opt/cni/bin"`)
	if err = write("/etc/containerd/config.toml", s); err != nil {
		return err
	}
	if err = run(ctx, "systemctl", "enable", "--now", "containerd"); err != nil {
		return err
	}
	return run(ctx, "systemctl", "restart", "containerd")
}
