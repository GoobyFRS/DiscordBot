package main

import "testing"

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
	}
	for _, tt := range tests {
		if got := respond(tt.prefix, tt.content); got != tt.want {
			t.Errorf("respond(%q, %q) = %q, want %q", tt.prefix, tt.content, got, tt.want)
		}
	}
}

func TestExampleConfig(t *testing.T) {
	cfg, err := loadConfig("config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Prefix != "g!" || len(cfg.ChannelIDs) != 0 {
		t.Errorf("unexpected example config: %+v", cfg)
	}
}
