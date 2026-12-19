package main

import (
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/bwmarrin/discordgo"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Token      string   `yaml:"token"`
	Prefix     string   `yaml:"prefix"`
	ChannelIDs []string `yaml:"channel_ids"`
}

func loadConfig(path string) (Config, error) {
	cfg := Config{Prefix: "g!"}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Token == "" {
		return cfg, errors.New("token is required")
	}
	if cfg.Prefix == "" {
		return cfg, errors.New("prefix must not be empty")
	}
	return cfg, nil
}

// commands maps a command name to its handler. Add new commands here.
var commands = map[string]func(args []string) string{
	"ping":    func([]string) string { return "pong!" },
	"weather": weatherCommand,
	"dig":     digCommand,
	"whois":   whoisCommand,
	"stock":   stockCommand,
}

// respond returns the reply for a message, or "" if it isn't a known command.
// The prefix is case-insensitive because phones capitalize the first letter.
func respond(prefix, content string) string {
	if len(content) < len(prefix) || !strings.EqualFold(content[:len(prefix)], prefix) {
		return ""
	}
	fields := strings.Fields(content[len(prefix):])
	if len(fields) == 0 {
		return ""
	}
	handler, ok := commands[strings.ToLower(fields[0])]
	if !ok {
		return ""
	}
	return handler(fields[1:])
}

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("loading config: %v", err)
	}

	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		log.Fatalf("creating session: %v", err)
	}
	session.Identify.Intents = discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentMessageContent

	session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
		if m.Author == nil || m.Author.Bot {
			return
		}
		if len(cfg.ChannelIDs) > 0 && !slices.Contains(cfg.ChannelIDs, m.ChannelID) {
			return
		}
		if reply := respond(cfg.Prefix, m.Content); reply != "" {
			if _, err := s.ChannelMessageSend(m.ChannelID, reply); err != nil {
				log.Printf("sending reply: %v", err)
			}
		}
	})

	if err := session.Open(); err != nil {
		log.Fatalf("connecting to Discord: %v", err)
	}
	defer session.Close()
	log.Printf("bot running, prefix %q", cfg.Prefix)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
}
