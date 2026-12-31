package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"
)

const (
	emailUsage  = "Please provide a domain name, e.g. `email example.com`."
	emailFailed = "Email check failed. Try again later."
	// spamhausDBL is a domain blocklist. Listed names resolve to 127.0.1.x.
	spamhausDBL = "dbl.spamhaus.org"
	// emailUnknown is shown when a lookup failed, so a DNS outage isn't reported as a missing record.
	emailUnknown = "Unknown (lookup failed)"
)

// These are variables so tests can stub them.
var (
	lookupMX   = net.DefaultResolver.LookupMX
	lookupTXT  = net.DefaultResolver.LookupTXT
	lookupHost = net.DefaultResolver.LookupHost
)

func emailCommand(args []string) string {
	domain, ok := parseDomain(args)
	if !ok {
		return emailUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	receiving, err := checkMX(ctx, domain)
	if err != nil {
		log.Printf("email %s: mx: %v", domain, err)
		return emailFailed
	}
	return fmt.Sprintf("**%s**\n```\nReceiving: %s\nSending:   %s\nDMARC:     %s\nSpamlist:  %s\n```",
		domain, receiving, checkSPF(ctx, domain), checkDMARC(ctx, domain), checkSpamlist(ctx, domain))
}

func checkMX(ctx context.Context, domain string) (string, error) {
	mx, err := lookupMX(ctx, domain+".")
	if err != nil && !isNotFound(err) {
		return "", err
	}
	if len(mx) == 0 {
		// Not a firm no: senders may fall back to the domain's A record.
		return "Unlikely (no MX records)", nil
	}
	// RFC 7505: a single "." MX means the domain accepts no mail.
	if len(mx) == 1 && mx[0].Host == "." {
		return "Disallowed (null MX)", nil
	}
	return "Allowed", nil
}

func checkSPF(ctx context.Context, domain string) string {
	record, err := findTXT(ctx, domain, "v=spf1")
	if err != nil {
		log.Printf("email %s: spf: %v", domain, err)
		return emailUnknown
	}
	if record == "" {
		return "Unprotected (no SPF record)"
	}
	// "v=spf1 -all" authorizes no servers at all.
	if fields := strings.Fields(strings.ToLower(record)); len(fields) == 2 && fields[1] == "-all" {
		return "Disallowed (SPF blocks all senders)"
	}
	return "Allowed (SPF found)"
}

// checkDMARC tries the domain, then its parents, since subdomains inherit the policy.
func checkDMARC(ctx context.Context, domain string) string {
	for name := domain; strings.Contains(name, "."); _, name, _ = strings.Cut(name, ".") {
		record, err := findTXT(ctx, "_dmarc."+name, "v=dmarc1")
		if err != nil {
			log.Printf("email %s: dmarc: %v", domain, err)
			return emailUnknown
		}
		if record != "" {
			return "Found"
		}
	}
	return "Missing"
}

func checkSpamlist(ctx context.Context, domain string) string {
	addrs, err := lookupHost(ctx, domain+"."+spamhausDBL+".")
	if err != nil {
		if isNotFound(err) {
			return "Not listed"
		}
		log.Printf("email %s: spamlist: %v", domain, err)
		return emailUnknown
	}
	for _, addr := range addrs {
		if strings.HasPrefix(addr, "127.0.1.") {
			return "LISTED (Spamhaus)"
		}
	}
	// Spamhaus answers 127.255.255.x when it refuses a query, e.g. from a public resolver.
	log.Printf("email %s: spamlist: unexpected answer %v", domain, addrs)
	return "Unknown (Spamhaus refused the query)"
}

// findTXT returns the first TXT record starting with the lowercase prefix, or "" if there is none.
func findTXT(ctx context.Context, name, prefix string) (string, error) {
	records, err := lookupTXT(ctx, name+".")
	if err != nil && !isNotFound(err) {
		return "", err
	}
	for _, record := range records {
		if strings.HasPrefix(strings.ToLower(record), prefix) {
			return record, nil
		}
	}
	return "", nil
}

// isNotFound reports whether a DNS lookup failed because the record doesn't exist.
func isNotFound(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}
