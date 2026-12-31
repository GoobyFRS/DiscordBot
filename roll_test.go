package main

import "testing"

func TestRoll(t *testing.T) {
	orig := rollDie
	t.Cleanup(func() { rollDie = orig })

	tests := []struct {
		name  string
		args  []string
		rolls []int
		want  string
	}{
		{"one roll", []string{"d20", "1"}, []int{17}, "17\nSum: 17"},
		{"count defaults to one", []string{"d6"}, []int{4}, "4\nSum: 4"},
		{"several rolls", []string{"D8", "3"}, []int{2, 8, 5}, "2, 8, 5\nSum: 15"},
		{"no args", nil, nil, rollUsage},
		{"unsupported die", []string{"d7", "1"}, nil, rollUsage},
		{"missing d", []string{"20", "1"}, nil, rollUsage},
		{"zero", []string{"d6", "0"}, nil, rollUsage},
		{"negative", []string{"d6", "-1"}, nil, rollUsage},
		{"over limit", []string{"d6", "101"}, nil, rollUsage},
		{"not a number", []string{"d6", "abc"}, nil, rollUsage},
		{"extra args", []string{"d6", "1", "2"}, nil, rollUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i := 0
			rollDie = func(int) int { n := tt.rolls[i]; i++; return n }
			if got := rollCommand(tt.args); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRollMaxFitsDiscord(t *testing.T) {
	orig := rollDie
	t.Cleanup(func() { rollDie = orig })
	rollDie = func(sides int) int { return sides }
	if got := rollCommand([]string{"d20", "100"}); got == rollUsage || len(got) > 2000 {
		t.Errorf("unexpected reply of %d characters: %q", len(got), got)
	}
}

func TestRollDieRange(t *testing.T) {
	for name, sides := range dice {
		seen := map[int]bool{}
		for range 5000 {
			n := rollDie(sides)
			if n < 1 || n > sides {
				t.Fatalf("%s rolled %d", name, n)
			}
			seen[n] = true
		}
		if len(seen) != sides {
			t.Errorf("%s produced %d distinct values, want %d", name, len(seen), sides)
		}
	}
}
