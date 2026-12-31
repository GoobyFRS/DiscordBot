package main

import (
	"context"
	"net"
	"testing"
)

// stubEmailDNS serves the given records; names in broken time out, others don't exist.
func stubEmailDNS(t *testing.T, mx []string, records map[string]string, broken string) {
	t.Helper()
	origMX, origTXT, origHost := lookupMX, lookupTXT, lookupHost
	t.Cleanup(func() { lookupMX, lookupTXT, lookupHost = origMX, origTXT, origHost })
	lookup := func(_ context.Context, name string) ([]string, error) {
		if name == broken {
			return nil, &net.DNSError{Name: name, IsTimeout: true}
		}
		if record, ok := records[name]; ok {
			return []string{"unrelated", record}, nil
		}
		return nil, &net.DNSError{Name: name, IsNotFound: true}
	}
	lookupTXT, lookupHost = lookup, lookup
	lookupMX = func(_ context.Context, name string) ([]*net.MX, error) {
		if broken == "mx" {
			return nil, &net.DNSError{Name: name, IsTimeout: true}
		}
		if len(mx) == 0 {
			return nil, &net.DNSError{Name: name, IsNotFound: true}
		}
		var out []*net.MX
		for _, host := range mx {
			out = append(out, &net.MX{Host: host})
		}
		return out, nil
	}
}

func TestEmailUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"a.com", "b.com"}, {"https://a.com"}, {"1.2.3.4"}} {
		if got := emailCommand(args); got != emailUsage {
			t.Errorf("emailCommand(%q) = %q, want usage", args, got)
		}
	}
}

func TestEmailReport(t *testing.T) {
	stubEmailDNS(t, []string{"mx.example.com."}, map[string]string{
		"example.com.":        "v=spf1 include:x.com -all",
		"_dmarc.example.com.": "v=DMARC1; p=reject",
	}, "")
	want := "**example.com**\n```\nReceiving: Allowed\nSending:   Allowed (SPF found)\nDMARC:     Found\nSpamlist:  Not listed\n```"
	if got := emailCommand([]string{"Example.com"}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	stubEmailDNS(t, nil, nil, "mx")
	if got := emailCommand([]string{"example.com"}); got != emailFailed {
		t.Errorf("MX timeout: got %q", got)
	}
}

func TestCheckMX(t *testing.T) {
	for want, mx := range map[string][]string{
		"Allowed":                  {"a.", "b."},
		"Disallowed (null MX)":     {"."},
		"Unlikely (no MX records)": nil,
	} {
		stubEmailDNS(t, mx, nil, "")
		if got, err := checkMX(t.Context(), "example.com"); got != want || err != nil {
			t.Errorf("mx %v: got %q, %v, want %q", mx, got, err, want)
		}
	}
}

func TestEmailRecordChecks(t *testing.T) {
	const dbl = "a.example.com.dbl.spamhaus.org."
	tests := []struct {
		name         string
		check        func(context.Context, string) string
		record, data string
		broken       string
		want         string
	}{
		{"spf missing", checkSPF, "", "", "", "Unprotected (no SPF record)"},
		{"spf blocks all", checkSPF, "a.example.com.", "V=SPF1  -ALL", "", "Disallowed (SPF blocks all senders)"},
		{"spf timeout", checkSPF, "", "", "a.example.com.", emailUnknown},
		{"dmarc missing", checkDMARC, "", "", "", "Missing"},
		{"dmarc inherited", checkDMARC, "_dmarc.example.com.", "v=DMARC1; p=none", "", "Found"},
		{"dmarc timeout", checkDMARC, "", "", "_dmarc.a.example.com.", emailUnknown},
		{"listed", checkSpamlist, dbl, "127.0.1.2", "", "LISTED (Spamhaus)"},
		{"refused", checkSpamlist, dbl, "127.255.255.254", "", "Unknown (Spamhaus refused the query)"},
		{"spamlist timeout", checkSpamlist, "", "", dbl, emailUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubEmailDNS(t, nil, map[string]string{tt.record: tt.data}, tt.broken)
			if got := tt.check(t.Context(), "a.example.com"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
