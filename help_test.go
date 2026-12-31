package main

import (
	"strings"
	"testing"
)

func TestHelp(t *testing.T) {
	got := respond("?", "?help", cmdContext{}, nil)
	for name := range commands {
		if !strings.Contains(got, "?"+name) {
			t.Errorf("help is missing command %q:\n%s", name, got)
		}
	}
	if strings.Contains(got, "g!") || strings.Contains(got, "%s") {
		t.Errorf("help should use the configured prefix only:\n%s", got)
	}
	if !strings.Contains(got, "<"+repoURL+">") {
		t.Errorf("help is missing the repo link:\n%s", got)
	}
	if len(got) > 2000 {
		t.Errorf("help is %d characters, over Discord's limit", len(got))
	}
}
