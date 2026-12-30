// Package kubeconfig installs a default administrator config without replacing an existing one.
package kubeconfig

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Install copies src to dest with mode 0600. Existing files are preserved.
func Install(src, dest string) (bool, error) {
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer in.Close()
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return false, err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dest)
		return false, err
	}
	if err = out.Close(); err != nil {
		os.Remove(dest)
		return false, err
	}
	return true, nil
}
func Root() error {
	installed, err := Install("/etc/kubernetes/admin.conf", "/root/.kube/config")
	if err != nil {
		return fmt.Errorf("install root kubeconfig: %w", err)
	}
	_ = installed
	return nil
}
