package agent

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"kube-fleet/internal/cluster"
	"kube-fleet/internal/progress"
	"kube-fleet/internal/protocol"
	"kube-fleet/internal/system"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Result struct {
	Restart bool   `json:"restart,omitempty"`
	ID      string `json:"id"`
	Output  string `json:"output"`
	Error   string `json:"error"`
}

func Run(ctx context.Context, dir, server string) error {
	if !strings.HasPrefix(server, "https://") {
		return fmt.Errorf("HTTPS required")
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key"))
	if err != nil {
		return err
	}
	c, err := client(filepath.Join(dir, "ca.crt"), &cert)
	if err != nil {
		return err
	}
	server = strings.TrimRight(server, "/")
	spool := filepath.Join(dir, "result.json")
	for {
		if len(cert.Certificate) > 0 {
			leaf, e := x509.ParseCertificate(cert.Certificate[0])
			if e != nil {
				return e
			}
			if time.Until(leaf.NotAfter) < 48*time.Hour {
				keyBytes, e := os.ReadFile(filepath.Join(dir, "client.key"))
				if e != nil {
					return e
				}
				block, _ := pem.Decode(keyBytes)
				if block == nil {
					return fmt.Errorf("invalid client key")
				}
				key, e := x509.ParseECPrivateKey(block.Bytes)
				if e != nil {
					return e
				}
				der, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: leaf.Subject.CommonName}}, key)
				if e != nil {
					return e
				}
				var res struct {
					Certificate string `json:"certificate"`
				}
				e = request(c, "POST", server+"/renew", "", map[string]string{"csr": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))}, &res)
				if e != nil {
					sleep(ctx)
					continue
				}
				if _, e = tls.X509KeyPair([]byte(res.Certificate), keyBytes); e != nil {
					return e
				}
				if e = write(filepath.Join(dir, "client.crt"), []byte(res.Certificate)); e != nil {
					return e
				}
				cert, e = tls.LoadX509KeyPair(filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key"))
				if e != nil {
					return e
				}
				c.CloseIdleConnections()
				c, e = client(filepath.Join(dir, "ca.crt"), &cert)
				if e != nil {
					return e
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if b, e := os.ReadFile(spool); e == nil {
			var res Result
			if err = json.Unmarshal(b, &res); err != nil {
				return err
			}
			var ok bool
			if err = request(c, "POST", server+"/result", "", res, &ok); err != nil {
				sleep(ctx)
				continue
			}
			if err = os.Remove(spool); err != nil {
				return err
			}
			if res.Restart {
				cmd := exec.CommandContext(ctx, "systemctl", "--no-block", "restart", "kube-fleet-agent")
				if err = cmd.Run(); err != nil {
					return fmt.Errorf("restart agent: %w", err)
				}
				return nil
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		var task *protocol.Task
		if err = request(c, "GET", server+"/task", "", nil, &task); err != nil || task == nil {
			if errors.Is(err, ErrRevoked) {
				return nil
			}
			sleep(ctx)
			continue
		}
		finish := progress.Start("task", "id", task.ID, "kind", task.Kind, "node", task.Name)
		var output string
		if task.Kind == "system-install" || task.Kind == "check" {
			err = system.Capture()
		}
		if err != nil {
			// Report the snapshot failure without running the requested operation.
		} else if task.Kind == "agent-upgrade" {
			err = upgrade(ctx, c, server, task.Profile, task.Digest)
		} else if task.Kind == "uninstall-check" {
			output, err = cluster.UninstallCheck(ctx, *task)
		} else if task.Kind == "uninstall-reset" {
			output, err = cluster.UninstallReset(ctx, *task)
		} else if task.Kind == "uninstall-restore" {
			err = system.RestoreSystem(ctx)
		} else if task.Kind == "system-install" {
			switch task.Profile {
			case "apt":
				err = system.Apt(ctx, task.Packages)
			case "runtime":
				err = system.Runtime(ctx)
			case "kubernetes":
				parts := strings.Split(task.Spec.Version, ".")
				if len(parts) != 3 {
					err = fmt.Errorf("invalid version")
				} else {
					err = system.Kubernetes(ctx, strings.Join(parts[:2], "."), task.Spec.AptVersion)
				}
			default:
				err = fmt.Errorf("unsupported system profile")
			}
		} else {
			output, err = cluster.Run(ctx, *task)
		}
		finish(err)
		res := Result{ID: task.ID, Output: output, Restart: task.Kind == "agent-upgrade" && err == nil}
		if err != nil {
			res.Error = err.Error()
		}
		b, e := json.Marshal(res)
		if e != nil {
			return e
		}
		if e = write(spool, b); e != nil {
			return e
		}
	}
}
func sleep(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
	}
}
