package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// ticket links a Discord thread to a GoobyDesk ticket. Only open tickets are kept.
type ticket struct {
	ThreadID string `json:"thread_id"`
	GuildID  string `json:"guild_id"`
	UserID   string `json:"user_id"`
	// Number is the GoobyDesk ticket number, or "" if GoobyDesk doesn't have it yet.
	Number string `json:"number,omitempty"`
	// Status is the last GoobyDesk status posted in the thread.
	Status    string `json:"status,omitempty"`
	ClaimedBy string `json:"claimed_by,omitempty"`
	// SavedThrough is the last message already copied to GoobyDesk, so a
	// repeated close doesn't copy it twice.
	SavedThrough string     `json:"saved_through,omitempty"`
	OpenedAt     time.Time  `json:"opened_at"`
	Request      deskTicket `json:"request"`
}

// ticketStore keeps open tickets in memory and in a JSON file.
type ticketStore struct {
	mu   sync.Mutex
	path string
	max  int // per user; 0 = no limit
	list []ticket
	// opening counts tickets being created per user, so quick repeats can't pass the limit.
	opening map[string]int
	// busy holds threads being changed, so two actions can't overlap.
	busy map[string]bool
}

// openTicketStore loads saved tickets from path. A missing file is fine.
func openTicketStore(path string, maxPerUser int) (*ticketStore, error) {
	s := &ticketStore{path: path, max: maxPerUser, opening: map[string]int{}, busy: map[string]bool{}}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &s.list); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
	}
	return s, nil
}

// atLimit must be called with mu held.
func (s *ticketStore) atLimit(userID string) bool {
	if s.max <= 0 {
		return false
	}
	open := s.opening[userID]
	for _, t := range s.list {
		if t.UserID == userID {
			open++
		}
	}
	return open >= s.max
}

// full reports whether the user already has the most tickets allowed.
func (s *ticketStore) full(userID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.atLimit(userID)
}

// reserve holds a place for a new ticket. Call release when it is saved or abandoned.
func (s *ticketStore) reserve(userID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.atLimit(userID) {
		return false
	}
	s.opening[userID]++
	return true
}

func (s *ticketStore) release(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opening[userID]--; s.opening[userID] <= 0 {
		delete(s.opening, userID)
	}
}

func (s *ticketStore) add(t ticket) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replace(append(slices.Clone(s.list), t))
}

// get returns the open ticket for a thread.
func (s *ticketStore) get(threadID string) (ticket, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(threadID); i >= 0 {
		return s.list[i], true
	}
	return ticket{}, false
}

func (s *ticketStore) all() []ticket {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}

// update changes one ticket. It does nothing if the ticket is gone. The change
// is kept in memory even if saving fails, because it has already happened.
func (s *ticketStore) update(threadID string, change func(*ticket)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(threadID)
	if i < 0 {
		return nil
	}
	change(&s.list[i])
	return saveJSON(s.path, s.list)
}

// remove forgets a ticket and reports whether it was there.
func (s *ticketStore) remove(threadID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(threadID)
	if i < 0 {
		return false, nil
	}
	s.list = slices.Delete(s.list, i, i+1)
	return true, saveJSON(s.path, s.list)
}

// lock claims a thread for one action, or returns false if another is running.
func (s *ticketStore) lock(threadID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[threadID] {
		return false
	}
	s.busy[threadID] = true
	return true
}

func (s *ticketStore) unlock(threadID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, threadID)
}

// index must be called with mu held.
func (s *ticketStore) index(threadID string) int {
	return slices.IndexFunc(s.list, func(t ticket) bool { return t.ThreadID == threadID })
}

// replace saves a new list, keeping the old one on failure. It must be called with mu held.
func (s *ticketStore) replace(list []ticket) error {
	if err := saveJSON(s.path, list); err != nil {
		return err
	}
	s.list = list
	return nil
}
