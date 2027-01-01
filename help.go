package main

import (
	"fmt"
	"strings"
)

const repoURL = "https://github.com/GoobyFRS/DiscordBot"

// helpLines lists each command's syntax and summary. %s is the prefix.
var helpLines = []string{
	"%sping - check the bot is alive",
	"%sweather <zip> - current weather for a US zip code",
	"%sdig <domain> - A (IPv4) records",
	"%sdigv6 <domain> - AAAA (IPv6) records",
	"%swhois <domain> - registrar and key dates",
	"%sstock <ticker> - US stock or ETF price",
	"%semail <domain> - mail, DMARC and spamlist check",
	"%ssslcheck <domain> - A-F grade for a TLS certificate",
	"%scoinflip [n] - flip a coin, or n coins",
	"%sroll <die> [n] - roll a d4, d6, d8, d10, d12 or d20 n times",
	"%sbirdfact - random bird fact",
	"%sremind YYYY-MM-DD at HHMM <message> - set a reminder",
	"%sticketpanel - post the Open Ticket button (support staff only)",
	"%shelp - show this message",
}

func helpCommand(ctx cmdContext, _ []string) string {
	var b strings.Builder
	b.WriteString("**Commands**\n```\n")
	for _, l := range helpLines {
		b.WriteString(strings.ReplaceAll(l, "%s", ctx.Prefix))
		b.WriteByte('\n')
	}
	b.WriteString("```\n")
	// Angle brackets stop Discord from adding a link preview.
	fmt.Fprintf(&b, "Source: <%s>", repoURL)
	return b.String()
}
