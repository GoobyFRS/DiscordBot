package main

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
)

const (
	defaultMaxCoinflips = 10
	// hardMaxCoinflips keeps the longest reply well under Discord's 2000-character limit.
	hardMaxCoinflips = 100
)

// flipCoin returns true for heads. It is a variable so tests can stub it.
var flipCoin = func() bool { return rand.IntN(2) == 1 }

func coinflipCommand(ctx cmdContext, args []string) string {
	limit := ctx.MaxCoinflips
	if limit <= 0 {
		limit = defaultMaxCoinflips
	}
	count := 1
	if len(args) > 1 {
		return coinflipUsage(limit)
	}
	if len(args) == 1 {
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 || n > limit {
			return coinflipUsage(limit)
		}
		count = n
	}

	if count == 1 {
		return coinSide(flipCoin())
	}
	results := make([]string, count)
	heads := 0
	for i := range results {
		h := flipCoin()
		if h {
			heads++
		}
		results[i] = coinSide(h)
	}
	return fmt.Sprintf("%s\nHeads: %d, Tails: %d", strings.Join(results, ", "), heads, count-heads)
}

func coinSide(heads bool) string {
	if heads {
		return "Heads (1)"
	}
	return "Tails (0)"
}

func coinflipUsage(limit int) string {
	return fmt.Sprintf("Usage: `coinflip` or `coinflip <1-%d>`.", limit)
}
