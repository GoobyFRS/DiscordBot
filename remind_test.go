package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// stubReminders installs a store backed by a temp file with a fixed clock.
// Sent reminders arrive on the returned channel.
func stubReminders(t *testing.T) (*reminderStore, chan reminder) {
	t.Helper()
	sent := make(chan reminder, 10)
	s, err := openReminders(filepath.Join(t.TempDir(), "reminders.json"), 10, func(r reminder) error {
		sent <- r
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return testNow }
	orig := reminders
	reminders = s
	t.Cleanup(func() {
		s.stop()
		reminders = orig
	})
	return s, sent
}

func TestParseRemind(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		args     string
		wantAt   time.Time
		wantText string
		wantErr  bool
	}{
		{"with at", "2026-12-25 at 0900 Open presents", time.Date(2026, 12, 25, 9, 0, 0, 0, ny), "Open presents", false},
		{"AT uppercase", "2026-12-25 AT 2359 x", time.Date(2026, 12, 25, 23, 59, 0, 0, ny), "x", false},
		{"without at", "2026-12-25 1730 call mom", time.Date(2026, 12, 25, 17, 30, 0, 0, ny), "call mom", false},
		{"missing message", "2026-12-25 at 0900", time.Time{}, "", true},
		{"three-digit time", "2026-12-25 at 900 x", time.Time{}, "", true},
		{"colon time", "2026-12-25 at 09:00 x", time.Time{}, "", true},
		{"hour 24", "2026-12-25 at 2400 x", time.Time{}, "", true},
		{"bad date", "2026-02-30 at 0900 x", time.Time{}, "", true},
		{"us date", "12/25/2026 at 0900 x", time.Time{}, "", true},
		{"empty", "", time.Time{}, "", true},
		{"keeps line breaks", "2026-12-25 at 0900  buy:\n- milk\n- eggs  ", time.Date(2026, 12, 25, 9, 0, 0, 0, ny), "buy:\n- milk\n- eggs", false},
		{"newline before message", "2026-12-25 at 0900\nhi", time.Date(2026, 12, 25, 9, 0, 0, 0, ny), "hi", false},
		{"spring forward gap", "2027-03-14 at 0230 x", time.Time{}, "", true},
		{"spring forward after gap", "2027-03-14 at 0300 x", time.Date(2027, 3, 14, 3, 0, 0, 0, ny), "x", false},
		{"fall back repeated hour", "2027-11-07 at 0130 x", time.Date(2027, 11, 7, 1, 30, 0, 0, ny), "x", false},
		{"minute 60", "2026-12-25 at 0960 x", time.Time{}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at, text, err := parseRemind(tt.args, ny)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !at.Equal(tt.wantAt) || text != tt.wantText {
				t.Errorf("got (%v, %q), want (%v, %q)", at, text, tt.wantAt, tt.wantText)
			}
		})
	}
}

func TestRemindCommand(t *testing.T) {
	ctx := cmdContext{ChannelID: "c1", AuthorID: "u1", Location: time.UTC}
	tests := []struct{ args, want string }{
		{"", remindUsage},
		{"2026-12-25 at 0900", remindUsage},
		{"2026-12-21 at 1000 now", remindPast},
		{"2026-12-20 at 1200 yesterday", remindPast},
		{"2032-01-01 at 0000 far", "Reminders can be at most 5 years ahead."},
		{"2026-12-25 at 0900 " + strings.Repeat("a", remindMaxText+1), "Reminder text is too long (max 1500 characters)."},
		{"2026-12-25 at 0900 Open presents", "Reminder set for <t:1798189200:F> (<t:1798189200:R>)."},
	}
	for _, tt := range tests {
		s, _ := stubReminders(t)
		ctx.RawArgs = tt.args
		if got := remindCommand(ctx, nil); got != tt.want {
			t.Errorf("remind %q = %q, want %q", tt.args, got, tt.want)
		}
		if strings.HasPrefix(tt.want, "Reminder set") != (len(s.list) == 1) {
			t.Errorf("remind %q: stored %d reminders", tt.args, len(s.list))
		}
	}
}

func TestRemindPerUserLimit(t *testing.T) {
	s, _ := stubReminders(t)
	s.max = 2
	args := "2026-12-25 at 0900 x"
	alice := cmdContext{ChannelID: "c", AuthorID: "alice", Location: time.UTC, RawArgs: args}
	bob := cmdContext{ChannelID: "c", AuthorID: "bob", Location: time.UTC, RawArgs: args}
	for i := range 2 {
		if got := remindCommand(alice, nil); !strings.HasPrefix(got, "Reminder set") {
			t.Fatalf("alice reminder %d: %q", i+1, got)
		}
	}
	if got := remindCommand(alice, nil); got != "You already have 2 pending reminders. Wait for one to fire first." {
		t.Errorf("third alice reminder = %q", got)
	}
	if got := remindCommand(bob, nil); !strings.HasPrefix(got, "Reminder set") {
		t.Errorf("bob reminder = %q (limit is per user)", got)
	}
	if len(s.list) != 3 {
		t.Errorf("stored %d reminders, want 3", len(s.list))
	}
}

func TestRemindNoLimit(t *testing.T) {
	s, _ := stubReminders(t)
	s.max = 0
	ctx := cmdContext{AuthorID: "u", Location: time.UTC, RawArgs: "2026-12-25 at 0900 x"}
	for range 25 {
		if got := remindCommand(ctx, nil); !strings.HasPrefix(got, "Reminder set") {
			t.Fatalf("got %q", got)
		}
	}
}

func TestRemindCommandUnavailable(t *testing.T) {
	orig := reminders
	reminders = nil
	t.Cleanup(func() { reminders = orig })
	if got := remindCommand(cmdContext{RawArgs: "2026-12-25 0900 x"}, nil); got != "Reminders are unavailable right now." {
		t.Errorf("got %q", got)
	}
}

func TestReminderFiresAndIsRemoved(t *testing.T) {
	s, sent := stubReminders(t)
	r := reminder{ChannelID: "c1", UserID: "u1", Text: "hi", At: testNow.Add(10 * time.Millisecond)}
	if err := s.add(r); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-sent:
		if got.Text != "hi" || got.ChannelID != "c1" || got.UserID != "u1" || got.ID != 1 {
			t.Errorf("sent %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reminder did not fire")
	}
	// fire removes and saves after sending; wait for it.
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.list)
		s.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reminder not removed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "[]" {
		t.Errorf("file = %s, want []", data)
	}
}

func TestRemindersSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reminders.json")
	future := time.Now().Add(time.Hour).Truncate(time.Second)
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	saved := []reminder{
		{ID: 3, ChannelID: "c", UserID: "u", Text: "later", At: future},
		{ID: 7, ChannelID: "c", UserID: "u", Text: "missed", At: past},
	}
	data, _ := json.Marshal(saved)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	sent := make(chan reminder, 10)
	s, err := openReminders(path, 0, func(r reminder) error { sent <- r; return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)

	select {
	case got := <-sent:
		if got.Text != "missed" {
			t.Errorf("fired %q first, want missed", got.Text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("overdue reminder did not fire on load")
	}
	if err := s.add(reminder{Text: "new", At: future}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if last := s.list[len(s.list)-1]; last.ID != 8 {
		t.Errorf("new ID = %d, want 8", last.ID)
	}
}

func TestOpenRemindersBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reminders.json")
	os.WriteFile(path, []byte("not json"), 0o644)
	if _, err := openReminders(path, 0, func(reminder) error { return nil }); err == nil {
		t.Error("want error for corrupt file")
	}
}

func TestReminderMessage(t *testing.T) {
	got := reminderMessage(reminder{UserID: "42", Text: "stretch"})
	if got != "<@42> Reminder: stretch" {
		t.Errorf("got %q", got)
	}
}
