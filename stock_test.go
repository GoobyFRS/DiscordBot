package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type stockRequest struct{ path, ua string }

// stubStock serves status and body from a local server, points stockBaseURL at it,
// and returns the requests it received.
func stubStock(t *testing.T, status int, body string) *[]stockRequest {
	t.Helper()
	var mu sync.Mutex
	var reqs []stockRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, stockRequest{r.URL.Path, r.UserAgent()})
		mu.Unlock()
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	orig := stockBaseURL
	stockBaseURL = srv.URL + "/"
	t.Cleanup(func() {
		stockBaseURL = orig
		srv.Close()
	})
	return &reqs
}

func chartJSON(meta string) string {
	return `{"chart":{"result":[{"meta":{` + meta + `}}],"error":null}}`
}

const (
	aaplMeta = `"longName":"Apple Inc.","shortName":"Apple","symbol":"AAPL",` +
		`"regularMarketPrice":337.76,"chartPreviousClose":328.73,` +
		`"regularMarketDayHigh":338.60,"regularMarketDayLow":326.33,"regularMarketTime":1797627600`
	aaplReply = "**Apple Inc. (AAPL)**\nPrice: $337.76\nChange: +9.03 (+2.75%)\n" +
		"Day High/Low: $338.60 / $326.33\nAs of: <t:1797627600:f>"
)

func TestStock(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		status    int
		body      string
		want      string
		wantPaths []string
	}{
		{
			name:      "gain",
			args:      []string{"AAPL"},
			status:    http.StatusOK,
			body:      chartJSON(aaplMeta),
			want:      aaplReply,
			wantPaths: []string{"/AAPL"},
		},
		{
			name:   "loss under $1 uses 4 decimals, short name, no high/low",
			args:   []string{"TINY"},
			status: http.StatusOK,
			body: chartJSON(`"shortName":"Tiny Co","regularMarketPrice":0.5,` +
				`"chartPreviousClose":0.5123,"regularMarketTime":1797627600`),
			want: "**Tiny Co (TINY)**\nPrice: $0.5000\nChange: -0.0123 (-2.40%)\n" +
				"As of: <t:1797627600:f>",
			wantPaths: []string{"/TINY"},
		},
		{
			name:      "mutual fund: no previous close or day range, name falls back to symbol",
			args:      []string{"VFIAX"},
			status:    http.StatusOK,
			body:      chartJSON(`"regularMarketPrice":300,"regularMarketTime":1797627600`),
			want:      "**VFIAX (VFIAX)**\nPrice: $300.00\nAs of: <t:1797627600:f>",
			wantPaths: []string{"/VFIAX"},
		},
		{
			name:      "dollar sign and lowercase are normalized",
			args:      []string{"$aapl"},
			status:    http.StatusOK,
			body:      chartJSON(aaplMeta),
			want:      aaplReply,
			wantPaths: []string{"/AAPL"},
		},
		{
			name:      "dot becomes dash for share classes",
			args:      []string{"brk.b"},
			status:    http.StatusOK,
			body:      chartJSON(`"longName":"Berkshire Hathaway Inc.","regularMarketPrice":400,"regularMarketTime":1797627600`),
			want:      "**Berkshire Hathaway Inc. (BRK-B)**\nPrice: $400.00\nAs of: <t:1797627600:f>",
			wantPaths: []string{"/BRK-B"},
		},
		{
			name:   "no args",
			args:   nil,
			status: http.StatusOK,
			want:   stockUsage,
		},
		{
			name:   "extra args",
			args:   []string{"AAPL", "MSFT"},
			status: http.StatusOK,
			want:   stockUsage,
		},
		{
			name:   "not a ticker",
			args:   []string{"BRK..B"},
			status: http.StatusOK,
			want:   stockUsage,
		},
		{
			name:      "not found shows normalized symbol",
			args:      []string{"$zzzzq"},
			status:    http.StatusNotFound,
			body:      `{"chart":{"result":null,"error":{"code":"Not Found"}}}`,
			want:      "Ticker `ZZZZQ` not found.",
			wantPaths: []string{"/ZZZZQ"},
		},
		{
			name:      "rate limited",
			args:      []string{"AAPL"},
			status:    http.StatusTooManyRequests,
			want:      stockUnavailable,
			wantPaths: []string{"/AAPL"},
		},
		{
			name:      "empty result",
			args:      []string{"AAPL"},
			status:    http.StatusOK,
			body:      `{"chart":{"result":null,"error":null}}`,
			want:      stockUnavailable,
			wantPaths: []string{"/AAPL"},
		},
		{
			name:      "missing price",
			args:      []string{"AAPL"},
			status:    http.StatusOK,
			body:      chartJSON(`"longName":"Apple Inc."`),
			want:      stockUnavailable,
			wantPaths: []string{"/AAPL"},
		},
		{
			name:      "bad json",
			args:      []string{"AAPL"},
			status:    http.StatusOK,
			body:      `{"chart":`,
			want:      stockUnavailable,
			wantPaths: []string{"/AAPL"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reqs := stubStock(t, tt.status, tt.body)
			if got := stockCommand(tt.args); got != tt.want {
				t.Errorf("stockCommand(%q) = %q, want %q", tt.args, got, tt.want)
			}
			var paths []string
			for _, r := range *reqs {
				paths = append(paths, r.path)
			}
			if strings.Join(paths, "|") != strings.Join(tt.wantPaths, "|") {
				t.Errorf("requested paths = %q, want %q", paths, tt.wantPaths)
			}
		})
	}
}

func TestStockInvalidNeverRequests(t *testing.T) {
	for _, arg := range []string{"", "$", "123", "AB-CD", "TOOLONGX", "AB.C.D", "A B", "https://x.com"} {
		reqs := stubStock(t, http.StatusOK, chartJSON(aaplMeta))
		if got := stockCommand([]string{arg}); got != stockUsage {
			t.Errorf("stockCommand(%q) = %q, want usage", arg, got)
		}
		if len(*reqs) != 0 {
			t.Errorf("stockCommand(%q) sent %d requests, want 0", arg, len(*reqs))
		}
	}
}

func TestStockUserAgent(t *testing.T) {
	reqs := stubStock(t, http.StatusOK, chartJSON(aaplMeta))
	stockCommand([]string{"AAPL"})
	if len(*reqs) != 1 || (*reqs)[0].ua != "discord-bot/1.0" {
		t.Errorf("requests = %+v, want one with User-Agent discord-bot/1.0", *reqs)
	}
}
