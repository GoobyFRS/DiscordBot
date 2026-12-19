package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

const whoisExample = "Registrar URL: http://porkbun.com\n" +
	"Updated Date: 2026-11-27T21:18:41Z\n" +
	"Creation Date: 2020-10-07T20:22:05Z\n" +
	"Registry Expiry Date: 2027-10-07T20:22:05Z\n" +
	"Registrar: Porkbun LLC\n" +
	"Registrar IANA ID: 1861\n" +
	"Registrar Abuse Contact Email: abuse@porkbun.com\n"

const whoisExampleReply = "**example.com**\n```\n" +
	"Registrar URL: http://porkbun.com\n" +
	"Updated Date: 2026-11-27T21:18:41Z\n" +
	"Creation Date: 2020-10-07T20:22:05Z\n" +
	"Registry Expiry Date: 2027-10-07T20:22:05Z\n" +
	"Registrar: Porkbun LLC\n" +
	"Registrar IANA ID: 1861\n" +
	"Registrar Abuse Contact Email: abuse@porkbun.com\n" +
	"```"

// stubWhois replaces queryWhois with fn and returns the "server query" pairs it receives.
func stubWhois(t *testing.T, fn func(server, query string) (string, error)) *[]string {
	t.Helper()
	var calls []string
	orig := queryWhois
	queryWhois = func(_ context.Context, server, query string) (string, error) {
		calls = append(calls, server+" "+query)
		return fn(server, query)
	}
	t.Cleanup(func() { queryWhois = orig })
	return &calls
}

// whoisServers answers the IANA query with ianaResp and the registry query with resp.
func whoisServers(ianaResp, resp string) func(server, query string) (string, error) {
	return func(server, query string) (string, error) {
		if server == whoisIANA {
			return ianaResp, nil
		}
		return resp, nil
	}
}

func TestWhois(t *testing.T) {
	const ianaCom = "refer: whois.verisign-grs.com\nwhois: whois.verisign-grs.com\n"
	failErr := errors.New("connection refused")

	tests := []struct {
		name     string
		args     []string
		iana     func(server, query string) (string, error)
		want     string
		wantCall []string
	}{
		{
			name:     "success",
			args:     []string{"example.com"},
			iana:     whoisServers(ianaCom, whoisExample),
			want:     whoisExampleReply,
			wantCall: []string{"whois.iana.org com", "whois.verisign-grs.com example.com"},
		},
		{
			name:     "uppercase and trailing dot",
			args:     []string{"Example.COM."},
			iana:     whoisServers(ianaCom, whoisExample),
			want:     whoisExampleReply,
			wantCall: []string{"whois.iana.org com", "whois.verisign-grs.com example.com"},
		},
		{
			name: "fields in response order, others ignored",
			args: []string{"example.com"},
			iana: whoisServers(ianaCom, "Domain Name: EXAMPLE.COM\r\n"+
				"   Registrar WHOIS Server: whois.porkbun.com\r\n"+
				"  Registrar:   Porkbun LLC  \r\n"+
				"Registrar Abuse Contact Phone: +1.5555555555\r\n"+
				"This is prose, no fields here.\r\n"+
				"Updated Date: 2026-11-27T21:18:41Z\r\n"+
				"Registrar URL: https://porkbun.com/a:b\r\n"),
			want: "**example.com**\n```\n" +
				"Registrar URL: https://porkbun.com/a:b\n" +
				"Updated Date: 2026-11-27T21:18:41Z\n" +
				"Registrar: Porkbun LLC\n" +
				"```",
			wantCall: []string{"whois.iana.org com", "whois.verisign-grs.com example.com"},
		},
		{
			name: "empty field skipped, first non-empty value wins",
			args: []string{"example.com"},
			iana: whoisServers(ianaCom, "Creation Date:\n"+
				"Creation Date: 2020-10-07T20:22:05Z\n"+
				"Creation Date: 1999-01-01\n"+
				"Registrar IANA ID:\n"+
				"Registrar: Porkbun LLC\n"),
			want: "**example.com**\n```\n" +
				"Creation Date: 2020-10-07T20:22:05Z\n" +
				"Registrar: Porkbun LLC\n" +
				"```",
			wantCall: []string{"whois.iana.org com", "whois.verisign-grs.com example.com"},
		},
		{
			name: "no args",
			args: nil,
			want: whoisUsage,
		},
		{
			name: "extra args",
			args: []string{"example.com", "extra"},
			want: whoisUsage,
		},
		{
			name: "url",
			args: []string{"https://example.com"},
			want: whoisUsage,
		},
		{
			name: "single label",
			args: []string{"localhost"},
			want: whoisUsage,
		},
		{
			name: "bad characters",
			args: []string{"exa mple.com"},
			want: whoisUsage,
		},
		{
			name:     "tld without whois server",
			args:     []string{"example.dev"},
			iana:     whoisServers("whois:        \nstatus: ACTIVE\n", whoisExample),
			want:     "WHOIS isn't available for `.dev` domains.",
			wantCall: []string{"whois.iana.org dev"},
		},
		{
			name:     "empty whois line does not take next line",
			args:     []string{"example.uk"},
			iana:     whoisServers("whois:\nRegistrar: Not Me\n", whoisExample),
			want:     "WHOIS isn't available for `.uk` domains.",
			wantCall: []string{"whois.iana.org uk"},
		},
		{
			name:     "whois line absent",
			args:     []string{"example.xyz"},
			iana:     whoisServers("refer: whois.nic.xyz\n", whoisExample),
			want:     "WHOIS isn't available for `.xyz` domains.",
			wantCall: []string{"whois.iana.org xyz"},
		},
		{
			name:     "no fields in response",
			args:     []string{"example.com"},
			iana:     whoisServers(ianaCom, "No match for \"EXAMPLE.COM\".\n"),
			want:     "No WHOIS details found for `example.com`.",
			wantCall: []string{"whois.iana.org com", "whois.verisign-grs.com example.com"},
		},
		{
			name:     "iana query fails",
			args:     []string{"example.com"},
			iana:     func(server, query string) (string, error) { return "", failErr },
			want:     whoisFailed,
			wantCall: []string{"whois.iana.org com"},
		},
		{
			name: "registry query fails",
			args: []string{"example.com"},
			iana: func(server, query string) (string, error) {
				if server == whoisIANA {
					return ianaCom, nil
				}
				return "", failErr
			},
			want:     whoisFailed,
			wantCall: []string{"whois.iana.org com", "whois.verisign-grs.com example.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fn := tt.iana
			if fn == nil {
				fn = func(string, string) (string, error) { return "", errors.New("must not be called") }
			}
			calls := stubWhois(t, fn)
			if got := whoisCommand(tt.args); got != tt.want {
				t.Errorf("whoisCommand(%q) = %q, want %q", tt.args, got, tt.want)
			}
			if strings.Join(*calls, "|") != strings.Join(tt.wantCall, "|") {
				t.Errorf("queries = %q, want %q", *calls, tt.wantCall)
			}
		})
	}
}

func TestWhoisSanitize(t *testing.T) {
	long := strings.Repeat("é", 200)
	resp := "Registrar: bad`value\xff ok\n" +
		"Registrar URL: " + long + "\n"
	stubWhois(t, whoisServers("whois: whois.verisign-grs.com\n", resp))

	got := whoisCommand([]string{"example.com"})
	if !utf8.ValidString(got) {
		t.Fatalf("reply is not valid UTF-8: %q", got)
	}
	if strings.Count(got, "`") != 6 {
		t.Errorf("backticks in values not removed: %q", got)
	}
	want := "Registrar URL: " + strings.Repeat("é", whoisMaxValue)
	if !strings.Contains(got, want+"\n") {
		t.Errorf("URL value not cut to %d runes: %q", whoisMaxValue, got)
	}
	if !strings.Contains(got, "Registrar: badvalue ok\n") {
		t.Errorf("invalid bytes or backticks not cleaned: %q", got)
	}
}
