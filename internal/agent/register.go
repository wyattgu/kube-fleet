package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Register waits for controller approval. The private key stays on this node.
func Register(ctx context.Context, dir, server, ca, token, name, ip string) error {
	if !strings.HasPrefix(server, "https://") || token == "" || name == "" || ip == "" {
		return fmt.Errorf("HTTPS, token, name and IP required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "client.crt")); err == nil {
		return fmt.Errorf("agent already registered")
	} else if !os.IsNotExist(err) {
		return err
	}
	keyPath := filepath.Join(dir, "client.key")
	var key *ecdsa.PrivateKey
	b, err := os.ReadFile(keyPath)
	if os.IsNotExist(err) {
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		der, e := x509.MarshalECPrivateKey(key)
		if e != nil {
			return e
		}
		b = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
		if err = write(keyPath, b); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		block, _ := pem.Decode(b)
		if block == nil {
			return fmt.Errorf("invalid private key")
		}
		key, err = x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return err
		}
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}}, key)
	if err != nil {
		return err
	}
	csr := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	c, err := client(ca, nil)
	if err != nil {
		return err
	}
	defer c.CloseIdleConnections()
	for {
		var res struct {
			ID          string `json:"id"`
			Certificate string `json:"certificate"`
		}
		err = request(c, "POST", strings.TrimRight(server, "/")+"/register", token, map[string]string{"name": name, "ip": ip, "csr": csr}, &res)
		if err != nil {
			return err
		}
		if res.Certificate != "" {
			if _, err = tls.X509KeyPair([]byte(res.Certificate), b); err != nil {
				return err
			}
			caBytes, e := os.ReadFile(ca)
			if e != nil {
				return e
			}
			for path, data := range map[string][]byte{"ca.crt": caBytes, "server": []byte(server), "client.crt": []byte(res.Certificate)} {
				if err = write(filepath.Join(dir, path), data); err != nil {
					return err
				}
			}
			return nil
		}
		fmt.Fprintf(os.Stderr, "registration pending: %s\n", res.ID)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}

// DetectAddress selects the local address used to reach the controller.
func DetectAddress(server string) (string, error) {
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid controller URL")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	conn, err := net.Dial("udp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP == nil || addr.IP.IsUnspecified() {
		return "", fmt.Errorf("cannot determine local address")
	}
	return addr.IP.String(), nil
}
