package agent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Enroll(dir, server, ca, token string) error {
	if !strings.HasPrefix(server, "https://") {
		return fmt.Errorf("HTTPS required")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create new agent directory: %w", err)
	}
	c, err := client(ca, nil)
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err = write(filepath.Join(dir, "client.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})); err != nil {
		return err
	}
	cb, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "agent"}}, key)
	if err != nil {
		return err
	}
	var res struct {
		Certificate string `json:"certificate"`
	}
	if err = request(c, "POST", strings.TrimRight(server, "/")+"/enroll", token, map[string]string{"csr": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: cb}))}, &res); err != nil {
		return err
	}
	if _, err = tls.X509KeyPair([]byte(res.Certificate), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})); err != nil {
		return err
	}
	if err = write(filepath.Join(dir, "client.crt"), []byte(res.Certificate)); err != nil {
		return err
	}
	b, err := os.ReadFile(ca)
	if err != nil {
		return err
	}
	return write(filepath.Join(dir, "ca.crt"), b)
}
