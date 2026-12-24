package main

import (
	"strings"
	"testing"
)

func stubFlips(t *testing.T, seq ...bool) {
	t.Helper()
	orig := flipCoin
	i := 0
	flipCoin = func() bool { v := seq[i%len(seq)]; i++; return v }
	t.Cleanup(func() { flipCoin = orig })
}

func TestCoinflip(t *testing.T) {
	stubFlips(t, true, false, false)
	tests := []struct {
		name  string
		ctx   cmdContext
		args  []string
		want  string
		flips []bool
	}{
		{"single heads", cmdContext{}, nil, "Heads (1)", []bool{true}},
		{"single tails", cmdContext{}, nil, "Tails (0)", []bool{false}},
		{"multiple", cmdContext{}, []string{"3"}, "Heads (1), Tails (0), Tails (0)\nHeads: 1, Tails: 2", []bool{true, false, false}},
		{"one explicit", cmdContext{}, []string{"1"}, "Tails (0)", []bool{false}},
		{"at default limit", cmdContext{}, []string{"10"}, "", nil},
		{"over default limit", cmdContext{}, []string{"11"}, "Usage: `coinflip` or `coinflip <1-10>`.", nil},
		{"custom limit allows", cmdContext{MaxCoinflips: 20}, []string{"20"}, "", nil},
		{"custom limit rejects", cmdContext{MaxCoinflips: 5}, []string{"6"}, "Usage: `coinflip` or `coinflip <1-5>`.", nil},
		{"zero", cmdContext{}, []string{"0"}, "Usage: `coinflip` or `coinflip <1-10>`.", nil},
		{"negative", cmdContext{}, []string{"-3"}, "Usage: `coinflip` or `coinflip <1-10>`.", nil},
		{"not a number", cmdContext{}, []string{"abc"}, "Usage: `coinflip` or `coinflip <1-10>`.", nil},
		{"extra args", cmdContext{}, []string{"2", "3"}, "Usage: `coinflip` or `coinflip <1-10>`.", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.flips != nil {
				stubFlips(t, tt.flips...)
			}
			got := coinflipCommand(tt.ctx, tt.args)
			if tt.want == "" {
				if !strings.Contains(got, "Heads:") {
					t.Errorf("expected a tally in %q", got)
				}
				return
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCoinflipRandom(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		seen[coinflipCommand(cmdContext{}, nil)] = true
	}
	if !seen["Heads (1)"] || !seen["Tails (0)"] || len(seen) != 2 {
		t.Errorf("unexpected results from real RNG: %v", seen)
	}
}
