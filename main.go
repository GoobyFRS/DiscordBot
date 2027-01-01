package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // so timezone works on hosts without system tzdata

	"github.com/bwmarrin/discordgo"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Token      string   `yaml:"token"`
	Prefix     string   `yaml:"prefix"`
	ChannelIDs []string `yaml:"channel_ids"`
	Timezone   string   `yaml:"timezone"`
	// UserCommandsPerSecond caps commands per user in any one second. 0 = no limit.
	UserCommandsPerSecond int `yaml:"user_commands_per_second"`
	// MaxRemindersPerUser caps pending reminders per user. 0 = no limit.
	MaxRemindersPerUser int `yaml:"max_reminders_per_user"`
	// MaxCoinflips is the most flips one g!coinflip can run (1-100).
	MaxCoinflips int `yaml:"max_coinflips"`
	// Announcements posts new releases and videos to a channel.
	Announcements AnnounceConfig `yaml:"announcements"`
	// Tickets lets users open helpdesk tickets that are saved in GoobyDesk.
	Tickets TicketConfig `yaml:"tickets"`
}

// location returns the configured timezone, or the system's local zone if unset.
func (c Config) location() (*time.Location, error) {
	if c.Timezone == "" {
		return time.Local, nil
	}
	return time.LoadLocation(c.Timezone)
}

func loadConfig(path string) (Config, error) {
	cfg := Config{Prefix: "g!", UserCommandsPerSecond: 2, MaxRemindersPerUser: 10, MaxCoinflips: defaultMaxCoinflips,
		Announcements: AnnounceConfig{CheckMinutes: defaultCheckMinutes},
		Tickets:       TicketConfig{MaxOpenPerUser: defaultMaxOpenTickets}}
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
	if cfg.UserCommandsPerSecond < 0 {
		return cfg, errors.New("user_commands_per_second must not be negative")
	}
	if cfg.MaxRemindersPerUser < 0 {
		return cfg, errors.New("max_reminders_per_user must not be negative")
	}
	if cfg.MaxCoinflips < 1 || cfg.MaxCoinflips > hardMaxCoinflips {
		return cfg, fmt.Errorf("max_coinflips must be between 1 and %d", hardMaxCoinflips)
	}
	if err := cfg.Announcements.validate(); err != nil {
		return cfg, fmt.Errorf("announcements: %w", err)
	}
	if err := cfg.Tickets.validate(); err != nil {
		return cfg, fmt.Errorf("tickets: %w", err)
	}
	if _, err := cfg.location(); err != nil {
		return cfg, fmt.Errorf("timezone: %w", err)
	}
	return cfg, nil
}

// cmdContext describes the message a command came from.
type cmdContext struct {
	ChannelID string
	// Prefix is the configured command prefix.
	Prefix   string
	AuthorID string
	// AuthorRoles are the author's role IDs; empty in direct messages.
	AuthorRoles []string
	Location    *time.Location
	// MaxCoinflips is the configured g!coinflip limit; 0 means the default.
	MaxCoinflips int
	// RawArgs is the message text after the command name, whitespace intact.
	RawArgs string
}

type handler func(ctx cmdContext, args []string) string

// argsOnly adapts a command that needs only its arguments.
func argsOnly(f func(args []string) string) handler {
	return func(_ cmdContext, args []string) string { return f(args) }
}

// commands maps a command name to its handler. Add new commands here.
var commands = map[string]handler{
	"ping":        argsOnly(func([]string) string { return "pong!" }),
	"weather":     argsOnly(weatherCommand),
	"dig":         argsOnly(digCommand),
	"digv6":       argsOnly(digv6Command),
	"whois":       argsOnly(whoisCommand),
	"stock":       argsOnly(stockCommand),
	"remind":      remindCommand,
	"email":       argsOnly(emailCommand),
	"sslcheck":    argsOnly(sslCheckCommand),
	"coinflip":    coinflipCommand,
	"roll":        argsOnly(rollCommand),
	"birdfact":    argsOnly(birdFactCommand),
	"ticketpanel": ticketPanelCommand,
	"help":        helpCommand,
}

// respond returns the reply for a message, or "" if it isn't a known command
// or the author is over the rate limit (a nil limiter allows everything).
// The prefix is case-insensitive because phones capitalize the first letter.
func respond(prefix, content string, ctx cmdContext, limiter *rateLimiter) string {
	if len(content) < len(prefix) || !strings.EqualFold(content[:len(prefix)], prefix) {
		return ""
	}
	name, rest := cutField(content[len(prefix):])
	cmd, ok := commands[strings.ToLower(name)]
	if !ok {
		return ""
	}
	// Over the limit: stay silent, since replying would add to the spam.
	if !limiter.allow(ctx.AuthorID) {
		return ""
	}
	ctx.RawArgs = rest
	ctx.Prefix = prefix
	return cmd(ctx, strings.Fields(rest))
}

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	remindersPath := flag.String("reminders", "reminders.json", "path to saved reminders")
	announcementsPath := flag.String("announcements", "announcements.json", "path to saved announcement state")
	ticketsPath := flag.String("tickets", "tickets.json", "path to saved open tickets")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("loading config: %v", err)
	}
	loc, _ := cfg.location() // validated by loadConfig

	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		log.Fatalf("creating session: %v", err)
	}
	session.Identify.Intents = discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentMessageContent

	// Reminders ping only the user who set them. Sending uses REST, so it works before Open.
	reminders, err = openReminders(*remindersPath, cfg.MaxRemindersPerUser, func(r reminder) error {
		_, err := session.ChannelMessageSendComplex(r.ChannelID, &discordgo.MessageSend{
			Content:         reminderMessage(r),
			AllowedMentions: &discordgo.MessageAllowedMentions{Users: []string{r.UserID}},
		})
		return err
	})
	if err != nil {
		log.Fatalf("loading reminders: %v", err)
	}
	defer reminders.stop()

	limiter := newRateLimiter(cfg.UserCommandsPerSecond, time.Second)
	session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
		if m.Author == nil || m.Author.Bot {
			return
		}
		if len(cfg.ChannelIDs) > 0 && !slices.Contains(cfg.ChannelIDs, m.ChannelID) {
			return
		}
		ctx := cmdContext{ChannelID: m.ChannelID, AuthorID: m.Author.ID, Location: loc, MaxCoinflips: cfg.MaxCoinflips}
		if m.Member != nil {
			ctx.AuthorRoles = m.Member.Roles
		}
		if reply := respond(cfg.Prefix, m.Content, ctx, limiter); reply != "" {
			// Replies never ping anyone, even if they echo user text.
			_, err := s.ChannelMessageSendComplex(m.ChannelID, &discordgo.MessageSend{
				Content:         reply,
				AllowedMentions: &discordgo.MessageAllowedMentions{},
			})
			if err != nil {
				log.Printf("sending reply: %v", err)
			}
		}
	})

	if cfg.Tickets.ChannelID != "" {
		tickets, err = openTicketDesk(*ticketsPath, cfg.Tickets, session)
		if err != nil {
			log.Fatalf("loading tickets: %v", err)
		}
		// Thread deletions are only sent with the Guilds intent.
		session.Identify.Intents |= discordgo.IntentsGuilds
		session.AddHandler(tickets.handleInteraction)
		session.AddHandler(tickets.handleThreadDelete)
	}

	if err := session.Open(); err != nil {
		log.Fatalf("connecting to Discord: %v", err)
	}
	defer session.Close()

	if ac := cfg.Announcements; ac.ChannelID != "" {
		a, err := openAnnouncer(*announcementsPath, ac.sources(), func(message string) error {
			// Announcements never ping anyone.
			_, err := session.ChannelMessageSendComplex(ac.ChannelID, &discordgo.MessageSend{
				Content:         message,
				AllowedMentions: &discordgo.MessageAllowedMentions{},
			})
			return err
		})
		if err != nil {
			log.Fatalf("loading announcements: %v", err)
		}
		go a.run(time.Duration(ac.CheckMinutes) * time.Minute)
	}

	if tickets != nil {
		go tickets.run(ticketPollInterval)
	}

	log.Printf("bot running, prefix %q", cfg.Prefix)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
}
