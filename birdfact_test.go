package main

import (
	"slices"
	"testing"
	"unicode/utf8"
)

func TestParseFacts(t *testing.T) {
	got := parseFacts("Owls hoot.\r\n\n  Ducks quack.  \n \nCrows caw.")
	want := []string{"Owls hoot.", "Ducks quack.", "Crows caw."}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBirdFact(t *testing.T) {
	orig := birdFacts
	t.Cleanup(func() { birdFacts = orig })

	birdFacts = nil
	if got := birdFactCommand(nil); got != "No bird facts yet." {
		t.Errorf("empty list: got %q", got)
	}

	birdFacts = []string{"a", "b"}
	seen := map[string]bool{}
	for range 200 {
		seen[birdFactCommand(nil)] = true
	}
	if !seen["a"] || !seen["b"] || len(seen) != 2 {
		t.Errorf("unexpected facts: %v", seen)
	}
}

func TestBirdFactsFitDiscord(t *testing.T) {
	for i, f := range birdFacts {
		if n := utf8.RuneCountInString(f); n > 2000 {
			t.Errorf("fact %d is %d characters, over Discord's limit", i+1, n)
		}
	}
}
