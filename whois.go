package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strings"
	"time"
)

const (
	whoisIANA     = "whois.iana.org"
	whoisTimeout  = 10 * time.Second
	whoisMaxBytes = 64 << 10
	whoisMaxValue = 150
	whoisUsage    = "Please provide a domain name, e.g. `whois example.com`."
	whoisFailed   = "WHOIS lookup failed. Try again later."
)

// whoisLabels lists the fields to show, in display order.
var whoisLabels = []string{
	"Registrar URL",
	"Updated Date",
	"Creation Date",
	"Registry Expiry Date",
	"Registrar",
	"Registrar IANA ID",
	"Registrar Abuse Contact Email",
}

// queryWhois is a variable so tests can stub it.
var queryWhois = func(ctx context.Context, server, query string) (string, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(server, "43"))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return "", err
		}
	}
	if _, err := io.WriteString(conn, query+"\r\n"); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(conn, whoisMaxBytes))
	return string(data), err
}

func whoisCommand(args []string) string {
	domain, ok := parseDomain(args)
	if !ok {
		return whoisUsage
	}
	tld := domain[strings.LastIndex(domain, ".")+1:]

	ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
	defer cancel()
	ianaResp, err := queryWhois(ctx, whoisIANA, tld)
	if err != nil {
		log.Printf("whois %s: iana: %v", domain, err)
		return whoisFailed
	}
	server := parseWhois(ianaResp, "whois")["whois"]
	if server == "" {
		return fmt.Sprintf("WHOIS isn't available for `.%s` domains.", tld)
	}

	resp, err := queryWhois(ctx, server, domain)
	if err != nil {
		log.Printf("whois %s: %s: %v", domain, server, err)
		return whoisFailed
	}
	found := parseWhois(resp, whoisLabels...)
	var lines []string
	for _, label := range whoisLabels {
		if found[label] != "" {
			lines = append(lines, label+": "+found[label])
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf("No WHOIS details found for `%s`.", domain)
	}
	return fmt.Sprintf("**%s**\n```\n%s\n```", domain, strings.Join(lines, "\n"))
}

// parseWhois returns the first non-empty value for each wanted label.
func parseWhois(resp string, labels ...string) map[string]string {
	found := make(map[string]string)
	for _, line := range strings.Split(resp, "\n") {
		label, value, ok := strings.Cut(line, ":")
		label = strings.TrimSpace(label)
		if !ok || !slices.Contains(labels, label) || found[label] != "" {
			continue
		}
		found[label] = sanitizeWhois(value)
	}
	return found
}

// sanitizeWhois removes invalid UTF-8 and backticks, then cuts to whoisMaxValue runes.
func sanitizeWhois(value string) string {
	value = strings.ReplaceAll(strings.ToValidUTF8(value, ""), "`", "")
	value = strings.TrimSpace(value)
	if runes := []rune(value); len(runes) > whoisMaxValue {
		value = string(runes[:whoisMaxValue])
	}
	return value
}
