package system

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"time"
)

func Kubernetes(ctx context.Context, minor, version string) error {
	if err := root(); err != nil {
		return err
	}
	if !regexp.MustCompile(`^v1\.[0-9]+$`).MatchString(minor) || !regexp.MustCompile(`^[0-9A-Za-z.+:~_-]+$`).MatchString(version) {
		return fmt.Errorf("valid minor and exact apt version required")
	}
	keyPath := "/etc/apt/keyrings/kube-fleet.gpg"
	listPath := "/etc/apt/sources.list.d/kube-fleet.list"
	for _, p := range []string{keyPath, listPath} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return fmt.Errorf("refusing to overwrite %s", p)
		}
	}
	if err := Apt(ctx, []string{"ca-certificates", "gpg"}); err != nil {
		return err
	}
	_, statErr := os.Stat("/etc/apt/keyrings")
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if err := os.MkdirAll("/etc/apt/keyrings", 0755); err != nil {
		return err
	}
	// A restrictive systemd umask must not prevent APT's sandbox from reading the keyring.
	if os.IsNotExist(statErr) {
		if err := os.Chmod("/etc/apt/keyrings", 0755); err != nil {
			return err
		}
	}
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get("https://pkgs.k8s.io/core:/stable:/" + minor + "/deb/Release.key")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("repository key HTTP %d", resp.StatusCode)
	}
	key, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "kube-fleet-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(key); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	if err = run(ctx, "gpg", "--batch", "--dearmor", "--output", keyPath, tmp.Name()); err != nil {
		return err
	}
	if err = os.Chmod(keyPath, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(listPath, []byte("deb [signed-by="+keyPath+"] https://pkgs.k8s.io/core:/stable:/"+minor+"/deb/ /\n"), 0644); err != nil {
		return err
	}
	if err = run(ctx, "apt-get", "update"); err != nil {
		return err
	}
	if err = run(ctx, "apt-get", "install", "-y", "kubelet="+version, "kubeadm="+version, "kubectl="+version); err != nil {
		return err
	}
	if err = run(ctx, "apt-mark", "hold", "kubelet", "kubeadm", "kubectl"); err != nil {
		return err
	}
	return run(ctx, "systemctl", "enable", "--now", "kubelet")
}
