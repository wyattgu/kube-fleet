package cluster

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func TestVerifyIdentity(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "kubernetes"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(parsed.RawSubjectPublicKeyInfo)
	fingerprint := "sha256:" + hex.EncodeToString(hash[:])
	client := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "system:node:master3"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	cd, err := x509.CreateCertificate(rand.Reader, client, parsed, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	clientPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cd})
	check := func(server, name, hash string) error {
		return verifyIdentity(server, name, "10.100.5.111", "10.100.5.109:6443", hash, caPEM, clientPEM)
	}
	for _, server := range []string{"https://10.100.5.109:6443", "https://10.100.5.111:6443"} {
		if err := check(server, "master3", fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	if check("https://10.100.5.110:6443", "master3", fingerprint) == nil ||
		check("https://10.100.5.111:6443", "master2", fingerprint) == nil ||
		check("https://10.100.5.111:6443", "master3", "sha256:wrong") == nil {
		t.Fatal("accepted mismatched identity")
	}
}
