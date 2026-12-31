package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

func makeCert(t *testing.T, template, parent *x509.Certificate, key, signer *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestGradeCert(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: now.Add(-1000 * day), NotAfter: now.Add(1000 * day),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	ca := makeCert(t, caTemplate, caTemplate, key, key)
	trusted := x509.NewCertPool()
	trusted.AddCert(ca)

	tests := []struct {
		name       string
		start, end time.Duration
		host       string
		roots      *x509.CertPool
		want       sslGrade
	}{
		{"healthy", -day, 90 * day, "example.com", trusted, sslGrade{"A", "Valid, expires in 90 days."}},
		{"30 days", -day, 30 * day, "example.com", trusted, sslGrade{"A", "Valid, expires in 30 days."}},
		{"29 days", -day, 29 * day, "example.com", trusted, sslGrade{"B", "Expires in 29 days."}},
		{"13 days", -day, 13 * day, "example.com", trusted, sslGrade{"C", "Expires in 13 days."}},
		{"6 days", -day, 6 * day, "example.com", trusted, sslGrade{"D", "Expires in 6 days."}},
		{"expired", -9 * day, -day, "example.com", trusted, sslGrade{"F", "Expired on 2026-05-31."}},
		{"future", day, 9 * day, "example.com", trusted, sslGrade{"F", "Not valid until 2026-06-02."}},
		{"wrong host", -day, 90 * day, "other.com", trusted, sslGrade{"F", "Certificate is not valid for this domain."}},
		{"untrusted", -day, 90 * day, "example.com", x509.NewCertPool(), sslGrade{"F", "Issued by an untrusted authority."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			leaf := makeCert(t, &x509.Certificate{
				SerialNumber: big.NewInt(2), DNSNames: []string{"example.com"},
				NotBefore: now.Add(tt.start), NotAfter: now.Add(tt.end),
				ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			}, ca, key, key)
			if got := gradeCert([]*x509.Certificate{leaf}, tt.host, now, tt.roots); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSSLCheckCommandErrors(t *testing.T) {
	if got := sslCheckCommand([]string{"https://example.com"}); got != sslUsage {
		t.Errorf("got %q, want usage", got)
	}
	orig := fetchCerts
	t.Cleanup(func() { fetchCerts = orig })
	fetchCerts = func(context.Context, string) ([]*x509.Certificate, error) {
		return nil, errors.New("connection refused")
	}
	if got := sslCheckCommand([]string{"example.com"}); !strings.HasPrefix(got, "Could not open a TLS connection") {
		t.Errorf("got %q", got)
	}
}
