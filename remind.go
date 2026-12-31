package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	remindUsage    = "Usage: `remind YYYY-MM-DD at HHMM <message>` (24-hour time), e.g. `remind 2026-12-25 at 0900 Open presents`."
	remindPast     = "That time has already passed."
	remindMaxAhead = 5 * 365 * 24 * time.Hour
	remindMaxText  = 1500
)

// reminder is one scheduled message. It is stored as JSON so reminders survive restarts.
type reminder struct {
	ID        int64     `json:"id"`
	ChannelID string    `json:"channel_id"`
	UserID    string    `json:"user_id"`
	Text      string    `json:"text"`
	At        time.Time `json:"at"`
}

var errTooManyReminders = errors.New("too many pending reminders")

// reminderStore keeps pending reminders in memory and in a JSON file,
// and calls send when each one is due.
type reminderStore struct {
	mu     sync.Mutex
	path   string
	max    int // per user; 0 = no limit
	send   func(reminder) error
	now    func() time.Time
	list   []reminder
	nextID int64
	timers map[int64]*time.Timer
}

// reminders is set in main; nil means reminders are not running.
var reminders *reminderStore

// openReminders loads saved reminders from path (missing file is fine)
// and schedules them. maxPerUser caps pending reminders per user; 0 = no limit. Reminders that came due while the bot was down fire right away.
func openReminders(path string, maxPerUser int, send func(reminder) error) (*reminderStore, error) {
	s := &reminderStore{path: path, max: maxPerUser, send: send, now: time.Now, timers: map[int64]*time.Timer{}}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &s.list); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.list {
		s.nextID = max(s.nextID, r.ID)
		s.schedule(r)
	}
	return s, nil
}

// add saves and schedules a new reminder, or returns errTooManyReminders
// if the user already has the maximum pending.
func (s *reminderStore) add(r reminder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.max > 0 {
		pending := 0
		for _, old := range s.list {
			if old.UserID == r.UserID {
				pending++
			}
		}
		if pending >= s.max {
			return errTooManyReminders
		}
	}
	s.nextID++
	r.ID = s.nextID
	s.list = append(s.list, r)
	if err := s.save(); err != nil {
		s.list = s.list[:len(s.list)-1]
		return err
	}
	s.schedule(r)
	return nil
}

// stop cancels all timers. Saved reminders stay in the file.
func (s *reminderStore) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.timers {
		t.Stop()
		delete(s.timers, id)
	}
}

// schedule must be called with mu held.
func (s *reminderStore) schedule(r reminder) {
	s.timers[r.ID] = time.AfterFunc(max(r.At.Sub(s.now()), 0), func() { s.fire(r.ID) })
}

func (s *reminderStore) fire(id int64) {
	s.mu.Lock()
	if _, ok := s.timers[id]; !ok { // stopped
		s.mu.Unlock()
		return
	}
	delete(s.timers, id)
	i := slices.IndexFunc(s.list, func(r reminder) bool { return r.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return
	}
	r := s.list[i]
	s.mu.Unlock()

	// Send outside the lock; Discord calls can be slow.
	if err := s.send(r); err != nil {
		log.Printf("sending reminder %d: %v", r.ID, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = slices.DeleteFunc(s.list, func(r reminder) bool { return r.ID == id })
	if err := s.save(); err != nil {
		log.Printf("saving reminders: %v", err)
	}
}

// save must be called with mu held.
func (s *reminderStore) save() error {
	return saveJSON(s.path, s.list)
}

// saveJSON writes v to path atomically.
func saveJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".save-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

const remindLayout = "2006-01-02 1504"

// parseRemind reads "YYYY-MM-DD [at] HHMM message..." in loc. The message keeps
// its line breaks. Times that don't exist in loc, such as 02:30 on the day
// clocks spring forward, are rejected rather than shifted.
func parseRemind(raw string, loc *time.Location) (time.Time, string, error) {
	date, rest := cutField(raw)
	clock, rest := cutField(rest)
	if strings.EqualFold(clock, "at") {
		clock, rest = cutField(rest)
	}
	text := strings.TrimSpace(rest)
	if date == "" || clock == "" || text == "" {
		return time.Time{}, "", errors.New("missing date, time or message")
	}
	input := date + " " + clock
	at, err := time.ParseInLocation(remindLayout, input, loc)
	if err != nil {
		return time.Time{}, "", err
	}
	if at.Format(remindLayout) != input {
		return time.Time{}, "", fmt.Errorf("%s does not exist in %s", input, loc)
	}
	return at, text, nil
}

// cutField splits off the first whitespace-separated word of s.
func cutField(s string) (field, rest string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

func remindCommand(ctx cmdContext, _ []string) string {
	if reminders == nil {
		return "Reminders are unavailable right now."
	}
	loc := ctx.Location
	if loc == nil {
		loc = time.Local
	}
	at, text, err := parseRemind(ctx.RawArgs, loc)
	if err != nil {
		return remindUsage
	}
	now := reminders.now()
	if !at.After(now) {
		return remindPast
	}
	if at.Sub(now) > remindMaxAhead {
		return "Reminders can be at most 5 years ahead."
	}
	if len(text) > remindMaxText {
		return fmt.Sprintf("Reminder text is too long (max %d characters).", remindMaxText)
	}
	r := reminder{ChannelID: ctx.ChannelID, UserID: ctx.AuthorID, Text: text, At: at}
	err = reminders.add(r)
	if errors.Is(err, errTooManyReminders) {
		return fmt.Sprintf("You already have %d pending reminders. Wait for one to fire first.", reminders.max)
	}
	if err != nil {
		log.Printf("adding reminder: %v", err)
		return "Could not save the reminder. Try again later."
	}
	return fmt.Sprintf("Reminder set for <t:%d:F> (<t:%d:R>).", at.Unix(), at.Unix())
}

// reminderMessage is the text sent when a reminder is due.
func reminderMessage(r reminder) string {
	return fmt.Sprintf("<@%s> Reminder: %s", r.UserID, r.Text)
}
