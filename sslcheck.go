package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net"
	"time"
)

const sslUsage = "Please provide a domain name, e.g. `sslcheck example.com`."

// fetchCerts is a variable so tests can stub it. It returns the certificate chain
// the server presents on port 443, without checking whether it is trusted.
var fetchCerts = func(ctx context.Context, domain string) ([]*x509.Certificate, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(domain, "443"))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// Verification is done in gradeCert so the grade can explain the failure.
	tlsConn := tls.Client(conn, &tls.Config{ServerName: domain, InsecureSkipVerify: true})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return tlsConn.ConnectionState().PeerCertificates, nil
}

// sslGrade is a letter grade with a short reason.
type sslGrade struct {
	Letter string
	Reason string
}

func sslCheckCommand(args []string) string {
	domain, ok := parseDomain(args)
	if !ok {
		return sslUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	certs, err := fetchCerts(ctx, domain)
	if err != nil {
		log.Printf("sslcheck %s: %v", domain, err)
		return fmt.Sprintf("Could not open a TLS connection to `%s` on port 443.", domain)
	}
	if len(certs) == 0 {
		return fmt.Sprintf("`%s` sent no certificate.", domain)
	}
	g := gradeCert(certs, domain, time.Now(), nil)
	return fmt.Sprintf("**%s** `%s`: %s", g.Letter, domain, g.Reason)
}

// gradeCert grades the leaf certificate for host. A nil roots uses the system pool.
// Problems that make the cert unsafe to use grade F. Otherwise the grade depends on
// how many days are left.
func gradeCert(certs []*x509.Certificate, host string, now time.Time, roots *x509.CertPool) sslGrade {
	leaf := certs[0]
	switch {
	case now.Before(leaf.NotBefore):
		return sslGrade{"F", "Not valid until " + leaf.NotBefore.Format("2006-01-02") + "."}
	case now.After(leaf.NotAfter):
		return sslGrade{"F", "Expired on " + leaf.NotAfter.Format("2006-01-02") + "."}
	}
	if err := leaf.VerifyHostname(host); err != nil {
		return sslGrade{"F", "Certificate is not valid for this domain."}
	}
	intermediates := x509.NewCertPool()
	for _, c := range certs[1:] {
		intermediates.AddCert(c)
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		DNSName:       host,
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   now,
	})
	if err != nil {
		var unknown x509.UnknownAuthorityError
		if errors.As(err, &unknown) {
			return sslGrade{"F", "Issued by an untrusted authority."}
		}
		return sslGrade{"F", "Certificate chain is not trusted."}
	}

	days := int(leaf.NotAfter.Sub(now).Hours() / 24)
	switch {
	case days < 7:
		return sslGrade{"D", fmt.Sprintf("Expires in %d days.", days)}
	case days < 14:
		return sslGrade{"C", fmt.Sprintf("Expires in %d days.", days)}
	case days < 30:
		return sslGrade{"B", fmt.Sprintf("Expires in %d days.", days)}
	default:
		return sslGrade{"A", fmt.Sprintf("Valid, expires in %d days.", days)}
	}
}
