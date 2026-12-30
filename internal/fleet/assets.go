package fleet

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"kube-fleet/internal/config"
)

func command(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download exceeds limit")
	}
	return b, nil
}
func ensureHelm(ctx context.Context) (string, error) {
	if p, err := exec.LookPath("helm"); err == nil {
		if out, e := exec.CommandContext(ctx, p, "version", "--short").CombinedOutput(); e != nil {
			return "", fmt.Errorf("existing Helm %s is not executable: %w (%s)", p, e, strings.TrimSpace(string(out)))
		}
		return p, nil
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return "", fmt.Errorf("unsupported Helm platform")
	}
	name := "helm-v3.18.6-linux-" + runtime.GOARCH + ".tar.gz"
	base := "https://get.helm.sh/" + name
	sum, err := fetch(ctx, base+".sha256sum", 4096)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(sum))
	if len(fields) == 0 {
		return "", fmt.Errorf("invalid Helm checksum")
	}
	data, err := fetch(ctx, base, 64<<20)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	if hex.EncodeToString(h[:]) != fields[0] {
		return "", fmt.Errorf("Helm checksum mismatch")
	}
	tmp, err := os.CreateTemp("", "helm-*.tgz")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	f, err := os.Open(tmp.Name())
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", e
		}
		if hdr.Name == "linux-"+runtime.GOARCH+"/helm" && hdr.Typeflag == tar.TypeReg {
			if hdr.Size <= 0 || hdr.Size > 128<<20 {
				return "", fmt.Errorf("invalid Helm binary size %d", hdr.Size)
			}
			binary, e := io.ReadAll(tr)
			if e != nil {
				return "", e
			}
			if int64(len(binary)) != hdr.Size {
				return "", fmt.Errorf("incomplete Helm binary: got %d, want %d", len(binary), hdr.Size)
			}
			if e = atomicFile("/usr/local/bin/helm", binary, 0755); e != nil {
				return "", e
			}
			return "/usr/local/bin/helm", nil
		}
	}
	return "", fmt.Errorf("Helm binary missing from archive")
}
func PrepareAssets(ctx context.Context, c config.File) error {
	if _, err := os.Stat(c.Cluster.Values); err != nil {
		return fmt.Errorf("values: %w", err)
	}
	helm, err := ensureHelm(ctx)
	if err != nil {
		return err
	}
	for _, path := range []string{c.Cluster.Chart, c.Cluster.CRDChart} {
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			return fmt.Errorf("chart path must be absolute: %s", path)
		}
		if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() {
			continue
		} else if e != nil && !os.IsNotExist(e) {
			return e
		}
		if c.Cluster.Network != "calico" && c.Cluster.Network != "cilium" {
			return fmt.Errorf("provide local chart %s for %s", path, c.Cluster.Network)
		}
		dir, e := os.MkdirTemp("", "fleet-chart-*")
		if e != nil {
			return e
		}
		e = func() error {
			defer os.RemoveAll(dir)
			var args []string
			switch {
			case c.Cluster.Network == "cilium":
				args = []string{"pull", "oci://quay.io/cilium/charts/cilium", "--version", "1.20.0", "--destination", dir}
			case path == c.Cluster.Chart:
				args = []string{"pull", "oci://quay.io/calico/charts/tigera-operator", "--version", "v3.33.1", "--destination", dir}
			default:
				// A direct release URL avoids modifying the operator's Helm repositories.
				args = []string{"pull", "https://github.com/projectcalico/calico/releases/download/v3.33.1/crd.projectcalico.org.v1-v3.33.1.tgz", "--destination", dir}
			}
			if err := command(ctx, helm, args...); err != nil {
				return err
			}
			files, err := filepath.Glob(filepath.Join(dir, "*.tgz"))
			if err != nil || len(files) != 1 {
				return fmt.Errorf("expected one chart archive")
			}
			b, err := os.ReadFile(files[0])
			if err != nil {
				return err
			}
			return atomicFile(path, b, 0644)
		}()
		if e != nil {
			return fmt.Errorf("prepare %s: %w", path, e)
		}
	}
	return nil
}
