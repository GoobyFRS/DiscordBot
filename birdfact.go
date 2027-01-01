package main

import (
	_ "embed"
	"math/rand/v2"
	"strings"
)

// birdFactsFile holds one fact per line. It is built into the binary, so
// rebuild the bot after editing it.
//
//go:embed birdfacts.txt
var birdFactsFile string

var birdFacts = parseFacts(birdFactsFile)

// parseFacts returns the non-blank lines of text.
func parseFacts(text string) []string {
	var facts []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			facts = append(facts, line)
		}
	}
	return facts
}

func birdFactCommand([]string) string {
	if len(birdFacts) == 0 {
		return "No bird facts yet."
	}
	return birdFacts[rand.IntN(len(birdFacts))]
}
