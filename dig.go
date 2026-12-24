package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"time"
)

const maxDigRecords = 20

var (
	labelPattern = regexp.MustCompile(`^[a-z0-9_-]{1,63}$`)
	tldPattern   = regexp.MustCompile(`^[a-z]+$`)
	// lookupIP is a variable so tests can stub it.
	lookupIP = func(ctx context.Context, name string) ([]net.IP, error) {
		return net.DefaultResolver.LookupIP(ctx, "ip4", name)
	}
	// lookupIP6 is the AAAA counterpart of lookupIP.
	lookupIP6 = func(ctx context.Context, name string) ([]net.IP, error) {
		return net.DefaultResolver.LookupIP(ctx, "ip6", name)
	}
)

func digCommand(args []string) string {
	return digRecords(args, "dig", "A", lookupIP)
}

func digv6Command(args []string) string {
	return digRecords(args, "digv6", "AAAA", lookupIP6)
}

// digRecords resolves the single domain in args and formats the addresses.
// cmd and recordType are used only in messages.
func digRecords(args []string, cmd, recordType string, lookup func(context.Context, string) ([]net.IP, error)) string {
	name, ok := parseDomain(args)
	if !ok {
		return fmt.Sprintf("Please provide a domain name, e.g. `%s example.com`.", cmd)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addrs, err := lookup(ctx, name+".")
	var dnsErr *net.DNSError
	if err != nil {
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return fmt.Sprintf("No %s records found for `%s`.", recordType, name)
		}
		log.Printf("%s %s: %v", cmd, name, err)
		return "DNS lookup failed. Try again later."
	}
	if len(addrs) == 0 {
		return fmt.Sprintf("No %s records found for `%s`.", recordType, name)
	}

	var lines []string
	for i, ip := range addrs {
		if i == maxDigRecords {
			lines = append(lines, fmt.Sprintf("...and %d more", len(addrs)-maxDigRecords))
			break
		}
		lines = append(lines, ip.String())
	}
	return fmt.Sprintf("**%s**\n```\n%s\n```", name, strings.Join(lines, "\n"))
}

// parseDomain returns the normalized name from a single argument, or false.
func parseDomain(args []string) (string, bool) {
	if len(args) != 1 {
		return "", false
	}
	name := strings.ToLower(strings.TrimSuffix(args[0], "."))
	return name, validDomain(name)
}

// validDomain expects a lowercase name without a trailing dot.
func validDomain(name string) bool {
	if len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return strings.HasPrefix(tld, "xn--") || tldPattern.MatchString(tld)
}
