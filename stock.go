package main

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
)

const (
	stockUsage       = "Please provide a US stock ticker, e.g. `stock AAPL`."
	stockUnavailable = "Stock prices are unavailable right now. Try again later."
)

var (
	// stockBaseURL is a variable so tests can point it at a local httptest server.
	stockBaseURL  = "https://query1.finance.yahoo.com/v8/finance/chart/"
	tickerPattern = regexp.MustCompile(`^[A-Z]{1,5}(-[A-Z])?$`)
)

func stockCommand(args []string) string {
	if len(args) != 1 {
		return stockUsage
	}
	symbol := normalizeTicker(args[0])
	if !tickerPattern.MatchString(symbol) {
		return stockUsage
	}
	quote, err := getStock(symbol)
	if errors.Is(err, errNotFound) {
		return fmt.Sprintf("Ticker `%s` not found.", symbol)
	}
	if err != nil {
		log.Printf("stock %s: %v", symbol, err)
		return stockUnavailable
	}
	return quote
}

// normalizeTicker uppercases, drops one leading $, and turns . into - (BRK.B to BRK-B).
func normalizeTicker(s string) string {
	s = strings.TrimPrefix(strings.ToUpper(s), "$")
	return strings.ReplaceAll(s, ".", "-")
}

func getStock(symbol string) (string, error) {
	var chart struct {
		Chart struct {
			Result []struct {
				Meta struct {
					LongName  string  `json:"longName"`
					ShortName string  `json:"shortName"`
					Price     float64 `json:"regularMarketPrice"`
					PrevClose float64 `json:"chartPreviousClose"`
					High      float64 `json:"regularMarketDayHigh"`
					Low       float64 `json:"regularMarketDayLow"`
					Time      int64   `json:"regularMarketTime"`
				} `json:"meta"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := getJSON(stockBaseURL+symbol+"?range=1d&interval=1d", &chart); err != nil {
		return "", fmt.Errorf("stock lookup: %w", err)
	}
	if len(chart.Chart.Result) == 0 {
		return "", errors.New("stock lookup: empty result")
	}
	m := chart.Chart.Result[0].Meta
	if m.Price == 0 {
		return "", errors.New("stock lookup: missing price")
	}

	name := m.LongName
	if name == "" {
		name = m.ShortName
	}
	if name == "" {
		name = symbol
	}
	// Amounts use 4 decimals for prices under $1, otherwise 2.
	decimals := 2
	if m.Price < 1 {
		decimals = 4
	}

	lines := []string{
		fmt.Sprintf("**%s (%s)**", name, symbol),
		fmt.Sprintf("Price: $%.*f", decimals, m.Price),
	}
	if m.PrevClose > 0 {
		change := m.Price - m.PrevClose
		pct := change / m.PrevClose * 100
		lines = append(lines, fmt.Sprintf("Change: %+.*f (%+.2f%%)", decimals, change, pct))
	}
	if m.High > 0 && m.Low > 0 {
		lines = append(lines, fmt.Sprintf("Day High/Low: $%.*f / $%.*f", decimals, m.High, decimals, m.Low))
	}
	if m.Time > 0 {
		lines = append(lines, fmt.Sprintf("As of: <t:%d:f>", m.Time))
	}
	return strings.Join(lines, "\n"), nil
}
