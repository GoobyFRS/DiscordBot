package main

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
)

// maxRolls keeps the longest reply well under Discord's 2000-character limit.
const maxRolls = 100

var (
	rollUsage = fmt.Sprintf("Usage: `roll <d4|d6|d8|d10|d12|d20> [1-%d]`, e.g. `roll d20 2`.", maxRolls)

	// dice maps each supported die to its number of sides.
	dice = map[string]int{"d4": 4, "d6": 6, "d8": 8, "d10": 10, "d12": 12, "d20": 20}

	// rollDie returns 1 to sides. It is a variable so tests can stub it.
	rollDie = func(sides int) int { return rand.IntN(sides) + 1 }
)

func rollCommand(args []string) string {
	if len(args) < 1 || len(args) > 2 {
		return rollUsage
	}
	sides, ok := dice[strings.ToLower(args[0])]
	if !ok {
		return rollUsage
	}
	count := 1
	if len(args) == 2 {
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 1 || n > maxRolls {
			return rollUsage
		}
		count = n
	}

	results := make([]string, count)
	sum := 0
	for i := range results {
		n := rollDie(sides)
		sum += n
		results[i] = strconv.Itoa(n)
	}
	return fmt.Sprintf("%s\nSum: %d", strings.Join(results, ", "), sum)
}
