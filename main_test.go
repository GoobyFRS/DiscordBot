package main

import (
	"os"
	"testing"
	"time"
)

func TestRespond(t *testing.T) {
	tests := []struct{ prefix, content, want string }{
		{"g!", "g!ping", "pong!"},
		{"g!", "G!Ping", "pong!"},
		{"?", "?ping", "pong!"},
		{"?", "g!ping", ""},
		{"g!", "ping", ""},
		{"g!", "g!", ""},
		{"g!", "g!unknown", ""},
		{"g!", "", ""},
		{"g!", "g!weather", "Please provide a 5-digit US zip code, e.g. `weather 90210`."},
		{"g!", "g!weather abc", "Please provide a 5-digit US zip code, e.g. `weather 90210`."},
		{"g!", "g!   ping", "pong!"},
		{"g!", "g!ping\nextra", "pong!"},
		{"g!", "g! \n ", ""},
	}
	for _, tt := range tests {
		if got := respond(tt.prefix, tt.content, cmdContext{}, nil); got != tt.want {
			t.Errorf("respond(%q, %q) = %q, want %q", tt.prefix, tt.content, got, tt.want)
		}
	}
}

func TestExampleConfig(t *testing.T) {
	cfg, err := loadConfig("config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Prefix != "g!" || len(cfg.ChannelIDs) != 0 || cfg.UserCommandsPerSecond != 2 || cfg.MaxRemindersPerUser != 10 {
		t.Errorf("unexpected example config: %+v", cfg)
	}
}

func TestLoadConfigTimezone(t *testing.T) {
	path := t.TempDir() + "/config.yaml"
	for tz, wantErr := range map[string]bool{"": false, "America/Los_Angeles": false, "Mars/Olympus": true} {
		if err := os.WriteFile(path, []byte("token: x\ntimezone: \""+tz+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); (err != nil) != wantErr {
			t.Errorf("timezone %q: err = %v, wantErr %v", tz, err, wantErr)
		}
	}
}

func TestLoadConfigLimits(t *testing.T) {
	path := t.TempDir() + "/config.yaml"
	tests := []struct {
		yaml              string
		wantRate, wantMax int
		wantErr           bool
	}{
		{"", 2, 10, false},
		{"user_commands_per_second: 5\nmax_reminders_per_user: 3", 5, 3, false},
		{"user_commands_per_second: 0\nmax_reminders_per_user: 0", 0, 0, false},
		{"user_commands_per_second: -1", 0, 0, true},
		{"max_reminders_per_user: -1", 0, 0, true},
	}
	for _, tt := range tests {
		if err := os.WriteFile(path, []byte("token: x\n"+tt.yaml+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(path)
		if (err != nil) != tt.wantErr {
			t.Errorf("%q: err = %v, wantErr %v", tt.yaml, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && (cfg.UserCommandsPerSecond != tt.wantRate || cfg.MaxRemindersPerUser != tt.wantMax) {
			t.Errorf("%q: got rate %d max %d", tt.yaml, cfg.UserCommandsPerSecond, cfg.MaxRemindersPerUser)
		}
	}
}

func TestLoadConfigMaxCoinflips(t *testing.T) {
	path := t.TempDir() + "/config.yaml"
	for yaml, want := range map[string]int{"": 10, "max_coinflips: 50": 50, "max_coinflips: 100": 100} {
		if err := os.WriteFile(path, []byte("token: x\n"+yaml+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(path)
		if err != nil || cfg.MaxCoinflips != want {
			t.Errorf("%q: got %d, err %v, want %d", yaml, cfg.MaxCoinflips, err, want)
		}
	}
	for _, yaml := range []string{"max_coinflips: 0", "max_coinflips: -1", "max_coinflips: 101"} {
		if err := os.WriteFile(path, []byte("token: x\n"+yaml+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); err == nil {
			t.Errorf("%q: expected error", yaml)
		}
	}
}

func TestRespondRateLimited(t *testing.T) {
	l := newRateLimiter(2, time.Second)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	alice := cmdContext{AuthorID: "alice"}
	bob := cmdContext{AuthorID: "bob"}

	for i, want := range []string{"pong!", "pong!", ""} {
		if got := respond("g!", "g!ping", alice, l); got != want {
			t.Errorf("alice call %d = %q, want %q", i+1, got, want)
		}
	}
	if got := respond("g!", "g!ping", bob, l); got != "pong!" {
		t.Errorf("bob = %q, want pong! (limits are per user)", got)
	}
	// Non-commands don't use up the limit.
	now = now.Add(1001 * time.Millisecond)
	respond("g!", "hello", alice, l)
	respond("g!", "g!nope", alice, l)
	for i, want := range []string{"pong!", "pong!", ""} {
		if got := respond("g!", "g!ping", alice, l); got != want {
			t.Errorf("after window, alice call %d = %q, want %q", i+1, got, want)
		}
	}
}

func TestRespondRawArgs(t *testing.T) {
	var got cmdContext
	commands["capture"] = func(ctx cmdContext, _ []string) string { got = ctx; return "ok" }
	t.Cleanup(func() { delete(commands, "capture") })
	respond("g!", "g!capture a  b\nc", cmdContext{}, nil)
	if got.RawArgs != " a  b\nc" {
		t.Errorf("RawArgs = %q", got.RawArgs)
	}
}
