package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

const digUsage = "Please provide a domain name, e.g. `dig example.com`."

func stubLookup(t *testing.T, fn func(ctx context.Context, name string) ([]net.IP, error)) *[]string {
	t.Helper()
	var names []string
	orig := lookupIP
	lookupIP = func(ctx context.Context, name string) ([]net.IP, error) {
		names = append(names, name)
		return fn(ctx, name)
	}
	t.Cleanup(func() { lookupIP = orig })
	return &names
}

func TestDig(t *testing.T) {
	notFound := &net.DNSError{Err: "no such host", Name: "example.com.", IsNotFound: true}
	timeout := &net.DNSError{Err: "i/o timeout", Name: "example.com.", IsTimeout: true}
	ok := func(ips ...string) func(context.Context, string) ([]net.IP, error) {
		return func(context.Context, string) ([]net.IP, error) {
			var out []net.IP
			for _, s := range ips {
				out = append(out, net.ParseIP(s))
			}
			return out, nil
		}
	}
	fail := func(err error) func(context.Context, string) ([]net.IP, error) {
		return func(context.Context, string) ([]net.IP, error) { return nil, err }
	}

	tests := []struct {
		name     string
		args     []string
		lookup   func(context.Context, string) ([]net.IP, error)
		want     string
		wantName string // lookup name, "" if the resolver must not be called
	}{
		{
			name:     "success",
			args:     []string{"example.com"},
			lookup:   ok("93.184.216.34", "1.2.3.4"),
			want:     "**example.com**\n```\n93.184.216.34\n1.2.3.4\n```",
			wantName: "example.com.",
		},
		{
			name:     "uppercase and trailing dot",
			args:     []string{"Example.COM."},
			lookup:   ok("93.184.216.34"),
			want:     "**example.com**\n```\n93.184.216.34\n```",
			wantName: "example.com.",
		},
		{
			name: "no args",
			args: nil,
			want: digUsage,
		},
		{
			name: "extra args",
			args: []string{"example.com", "extra"},
			want: digUsage,
		},
		{
			name: "url",
			args: []string{"https://example.com"},
			want: digUsage,
		},
		{
			name: "ip address",
			args: []string{"1.1.1.1"},
			want: digUsage,
		},
		{
			name: "single label",
			args: []string{"localhost"},
			want: digUsage,
		},
		{
			name: "double trailing dot",
			args: []string{"example.com.."},
			want: digUsage,
		},
		{
			name: "bad characters",
			args: []string{"exa mple.com"},
			want: digUsage,
		},
		{
			name:     "idn tld",
			args:     []string{"xn--fiqs8s.xn--p1ai"},
			lookup:   ok("1.2.3.4"),
			want:     "**xn--fiqs8s.xn--p1ai**\n```\n1.2.3.4\n```",
			wantName: "xn--fiqs8s.xn--p1ai.",
		},
		{
			name:     "not found",
			args:     []string{"example.com"},
			lookup:   fail(notFound),
			want:     "No A records found for `example.com`.",
			wantName: "example.com.",
		},
		{
			name:     "empty result",
			args:     []string{"example.com"},
			lookup:   ok(),
			want:     "No A records found for `example.com`.",
			wantName: "example.com.",
		},
		{
			name:     "timeout",
			args:     []string{"example.com"},
			lookup:   fail(timeout),
			want:     "DNS lookup failed. Try again later.",
			wantName: "example.com.",
		},
		{
			name:     "other error",
			args:     []string{"example.com"},
			lookup:   fail(errors.New("resolver down")),
			want:     "DNS lookup failed. Try again later.",
			wantName: "example.com.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := tt.lookup
			if lookup == nil {
				lookup = fail(errors.New("resolver must not be called"))
			}
			names := stubLookup(t, lookup)
			if got := digCommand(tt.args); got != tt.want {
				t.Errorf("digCommand(%q) = %q, want %q", tt.args, got, tt.want)
			}
			wantCalls := 0
			if tt.wantName != "" {
				wantCalls = 1
			}
			if len(*names) != wantCalls {
				t.Fatalf("resolver called %d times, want %d", len(*names), wantCalls)
			}
			if wantCalls == 1 && (*names)[0] != tt.wantName {
				t.Errorf("resolver name = %q, want %q", (*names)[0], tt.wantName)
			}
		})
	}
}

func TestDigRecordCap(t *testing.T) {
	var ips []net.IP
	for i := 1; i <= 25; i++ {
		ips = append(ips, net.IPv4(10, 0, 0, byte(i)))
	}
	stubLookup(t, func(context.Context, string) ([]net.IP, error) { return ips, nil })

	got := digCommand([]string{"example.com"})
	lines := strings.Split(got, "\n")
	// Header, opening fence, 20 records, "...and N more", closing fence.
	if len(lines) != 24 {
		t.Fatalf("got %d lines, want 24:\n%s", len(lines), got)
	}
	if lines[22] != "...and 5 more" {
		t.Errorf("summary line = %q, want %q", lines[22], "...and 5 more")
	}
	if lines[21] != "10.0.0.20" {
		t.Errorf("last record = %q, want %q", lines[21], "10.0.0.20")
	}
	if !strings.HasSuffix(got, "\n```") {
		t.Errorf("reply not closed with code fence: %q", got)
	}
}
