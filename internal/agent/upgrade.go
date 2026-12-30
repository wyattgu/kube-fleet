package agent

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
)

// upgrade replaces only the installed agent binary after validating its pinned digest.
func upgrade(ctx context.Context, c *http.Client, server, arch, expected string) error {
	if os.Geteuid() != 0 || runtime.GOOS != "linux" || arch != runtime.GOARCH {
		return fmt.Errorf("root and matching Linux architecture required")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || exe != "/usr/local/bin/agent" {
		return fmt.Errorf("unexpected agent executable path")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", server+"/artifact/agent?arch="+url.QueryEscape(arch), nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("artifact HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (64<<20)+1))
	if err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	if len(data) > 64<<20 || hex.EncodeToString(hash[:]) != expected {
		return fmt.Errorf("artifact digest mismatch")
	}
	f, err := os.CreateTemp(filepath.Dir(exe), ".agent-upgrade-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Chmod(0755); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	binary, err := elf.Open(f.Name())
	if err != nil {
		return fmt.Errorf("invalid ELF: %w", err)
	}
	machine := binary.Machine
	binary.Close()
	if (arch == "amd64" && machine != elf.EM_X86_64) || (arch == "arm64" && machine != elf.EM_AARCH64) {
		return fmt.Errorf("ELF architecture mismatch")
	}
	return os.Rename(f.Name(), exe)
}
