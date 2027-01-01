package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

const testKey = "gdk_0123456789ab_0123456789012345678901234567890123456789012"

// fakeDiscord answers Discord's REST API and records each request as "METHOD path body".
type fakeDiscord struct {
	mu    sync.Mutex
	calls []string
	// fail maps a "METHOD path" prefix to a Discord error code to return.
	fail map[string]int
	// messages is the thread's history, oldest first.
	messages []*discordgo.Message
}

func (f *fakeDiscord) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	_, path, _ := strings.Cut(r.URL.Path, "/api/v"+discordgo.APIVersion)
	call := r.Method + " " + path
	f.mu.Lock()
	defer f.mu.Unlock()
	// Undo Go's JSON escaping of mentions, so tests can search for them.
	text := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(body))
	f.calls = append(f.calls, call+" "+text)
	status, reply := 200, `{"id":"thread1"}`
	if r.Method == "GET" && strings.HasSuffix(path, "/messages") {
		page := []*discordgo.Message{}
		for _, m := range f.messages {
			if m.ID > r.URL.Query().Get("after") && len(page) < 100 {
				page = append(page, m)
			}
		}
		slices.Reverse(page)
		data, _ := json.Marshal(page)
		reply = string(data)
	}
	for prefix, code := range f.fail {
		if strings.HasPrefix(call, prefix) {
			status, reply = 403, fmt.Sprintf(`{"code":%d,"message":"no"}`, code)
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
}

// find returns the recorded calls that contain every part.
func (f *fakeDiscord) find(parts ...string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []string
	for _, c := range f.calls {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(c, p) }) {
			found = append(found, c)
		}
	}
	return found
}

func (f *fakeDiscord) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

// fakeDesk is a GoobyDesk server holding one ticket.
type fakeDesk struct {
	mu      sync.Mutex
	code    int // if set, every request gets this status
	status  string
	created []map[string]string
	// writes records notes, assignments and status changes as "action value".
	writes []string
	// failOn is an action that gets an error.
	failOn string
}

func (f *fakeDesk) set(code int, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.code, f.status = code, status
}

func (f *fakeDesk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer "+testKey {
		w.WriteHeader(401)
		return
	}
	if f.code != 0 {
		w.WriteHeader(f.code)
		io.WriteString(w, `{"error":"no"}`)
		return
	}
	reply := map[string]any{"ticket": map[string]any{"ticket_number": "TKT-2027-0001", "ticket_status": f.status,
		"ticket_worknotes": []any{map[string]string{"note": "SECRET"}}}}
	if action, ok := strings.CutPrefix(r.URL.Path, "/mcp-api/v1/tickets/TKT-2027-0001/"); ok && r.Method == "POST" {
		if action == f.failOn {
			w.WriteHeader(500)
			return
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		for _, value := range body {
			f.writes = append(f.writes, action+" "+value)
		}
		json.NewEncoder(w).Encode(reply)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /mcp-api/v1/tickets":
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		f.created = append(f.created, body)
		w.WriteHeader(201)
	case "GET /mcp-api/v1/tickets/TKT-2027-0001":
	default:
		w.WriteHeader(404)
		io.WriteString(w, "<html>")
		return
	}
	json.NewEncoder(w).Encode(reply)
}

func newTestDesk(t *testing.T) (*ticketDesk, *fakeDiscord, *fakeDesk) {
	t.Helper()
	discord, desk := &fakeDiscord{fail: map[string]int{}}, &fakeDesk{status: "open"}
	server := httptest.NewServer(desk)
	t.Cleanup(server.Close)
	session, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	session.Client = &http.Client{Transport: discord}
	d, err := openTicketDesk(filepath.Join(t.TempDir(), "tickets.json"), TicketConfig{
		ChannelID: "support", StaffRoleID: "staff", MaxOpenPerUser: 1, GoobyDeskURL: server.URL, GoobyDeskAPIKey: testKey,
		Technicians: map[string]string{"s1": "alice"}}, session)
	if err != nil {
		t.Fatal(err)
	}
	return d, discord, desk
}

// interact sends an interaction through JSON, the way Discord delivers it.
func interact(t *testing.T, d *ticketDesk, channel, user, role, data string, kind int) {
	t.Helper()
	raw := fmt.Sprintf(`{"id":"i1","application_id":"app","token":"tok","type":%d,"guild_id":"g","channel_id":%q,
		"member":{"nick":"Nick","roles":[%q],"user":{"id":%q,"username":"user"}},"data":%s}`, kind, channel, role, user, data)
	var i discordgo.Interaction
	if err := json.Unmarshal([]byte(raw), &i); err != nil {
		t.Fatal(err)
	}
	d.handleInteraction(nil, &discordgo.InteractionCreate{Interaction: &i})
}

func click(t *testing.T, d *ticketDesk, channel, user, role, id string) {
	interact(t, d, channel, user, role, fmt.Sprintf(`{"custom_id":%q,"component_type":2}`, id), 3)
}

func submitForm(t *testing.T, d *ticketDesk, user, subject, description string) {
	field := func(id, value string) string {
		return fmt.Sprintf(`{"type":1,"components":[{"type":4,"custom_id":%q,"value":%q}]}`, id, value)
	}
	interact(t, d, "support", user, "", fmt.Sprintf(`{"custom_id":"ticket:form:high","components":[%s,%s]}`,
		field("subject", subject), field("description", description)), 5)
}

func wantCall(t *testing.T, f *fakeDiscord, parts ...string) {
	t.Helper()
	if len(f.find(parts...)) == 0 {
		t.Errorf("no Discord call contains %q; got:\n%s", parts, strings.Join(f.find(), "\n"))
	}
}

func TestTicketOpenFlow(t *testing.T) {
	d, discord, desk := newTestDesk(t)
	click(t, d, "support", "u1", "", ticketOpenID)
	wantCall(t, discord, "/callback", ticketUrgencyID+"planning", `"flags":64`)
	click(t, d, "support", "u1", "", ticketUrgencyID+"high")
	wantCall(t, discord, "/callback", ticketFormID+"high", `"max_length":512`)

	submitForm(t, d, "u1", "Printer jam", "It is\nstuck @everyone")
	wantCall(t, discord, "POST /channels/support/threads", `"type":12`, `"invitable":false`)
	wantCall(t, discord, "PUT /channels/thread1/thread-members/u1")
	wantCall(t, discord, "POST /channels/thread1/messages", "Printer jam", ticketClaimID, ticketCloseID, `"users":["u1"]`, `"roles":["staff"]`)
	wantCall(t, discord, "PATCH", "@original", "<#thread1>")
	wantCall(t, discord, "POST /channels/thread1/messages", "TKT-2027-0001")
	wantCall(t, discord, "PATCH /channels/thread1", "TKT-2027-0001 Printer jam")

	want := map[string]string{"ticket_subject": "Printer jam", "ticket_body": "It is\nstuck @everyone", "requestor_name": "Nick",
		"ticket_impact": "low", "ticket_urgency": "high", "request_type": "Request", "ticket_source": "discord"}
	if len(desk.created) != 1 || fmt.Sprint(desk.created[0]) != fmt.Sprint(want) {
		t.Errorf("created %v, want one %v", desk.created, want)
	}

	if fmt.Sprint(desk.writes) != "[notes Opened in Discord by user ID u1: https://discord.com/channels/g/thread1]" {
		t.Errorf("writes = %q", desk.writes)
	}

	// The open ticket survives a restart and counts toward the limit.
	store, err := openTicketStore(d.store.path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := store.get("thread1"); !ok || got.Number != "TKT-2027-0001" || !store.full("u1") || store.full("u2") {
		t.Errorf("reloaded ticket = %+v, %v", got, ok)
	}
	discord.reset()
	submitForm(t, d, "u1", "Another", "Second ticket")
	wantCall(t, discord, "already have 1 open")
	if len(discord.find("/threads")) != 0 {
		t.Error("opened a thread over the limit")
	}
}

func TestTicketFormRejectsBlankText(t *testing.T) {
	d, discord, _ := newTestDesk(t)
	submitForm(t, d, "u1", "a    ", "fine text")
	wantCall(t, discord, "at least 4")
	if len(d.store.all()) != 0 {
		t.Error("ticket was opened")
	}
}

func TestTicketThreadFailureLeavesNothingOpen(t *testing.T) {
	d, discord, desk := newTestDesk(t)
	discord.fail["PUT /channels/thread1/thread-members"] = 50013
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	wantCall(t, discord, "DELETE /channels/thread1")
	wantCall(t, discord, "Could not open a ticket")
	if d.store.full("u1") || len(desk.created) != 0 {
		t.Error("failed ticket was kept")
	}
}

func TestTicketRetry(t *testing.T) {
	for code, text := range map[int]string{400: "not in GoobyDesk yet", 502: "may have saved it"} {
		d, discord, desk := newTestDesk(t)
		desk.set(code, "open")
		submitForm(t, d, "u1", "Printer jam", "It is stuck")
		wantCall(t, discord, text, ticketRetryID)

		desk.set(0, "open")
		click(t, d, "thread1", "u1", "", ticketRetryID)
		wantCall(t, discord, "Only support staff")
		if len(desk.created) != 0 {
			t.Fatal("non-staff retried")
		}
		click(t, d, "thread1", "s1", "staff", ticketRetryID)
		click(t, d, "thread1", "s1", "staff", ticketRetryID)
		wantCall(t, discord, "already in GoobyDesk")
		if len(desk.created) != 1 {
			t.Errorf("created %d tickets, want 1", len(desk.created))
		}
	}
}

func TestTicketClaimAndClose(t *testing.T) {
	d, discord, desk := newTestDesk(t)
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	discord.reset()
	desk.writes = nil
	discord.messages = []*discordgo.Message{chat("1", "bob", "hello"), chat("2", "amy", "hi")}
	for _, id := range []string{ticketClaimID, ticketCloseID} {
		click(t, d, "thread1", "u1", "", id)
	}
	if got := discord.find("Only support staff"); len(got) != 2 {
		t.Errorf("non-staff clicks got %q", got)
	}
	click(t, d, "thread1", "s1", "staff", ticketClaimID)
	wantCall(t, discord, "POST /channels/thread1/messages", "s1", "claimed", `"allowed_mentions":{"parse":null`)

	discord.fail["PATCH /channels/thread1"] = 50013
	click(t, d, "thread1", "s1", "staff", ticketCloseID)
	wantCall(t, discord, "Could not close the thread")
	if len(d.store.all()) != 1 {
		t.Fatal("ticket forgotten though closing failed")
	}
	clear(discord.fail)
	click(t, d, "thread1", "s1", "staff", ticketCloseID)
	wantCall(t, discord, "PATCH /channels/thread1", `"archived":true`, `"locked":true`)
	if len(d.store.all()) != 0 {
		t.Error("closed ticket is still saved")
	}
	click(t, d, "thread1", "s1", "staff", ticketCloseID)
	wantCall(t, discord, ticketGone)
	// Closing twice copied the conversation once.
	want := []string{"assign alice", "notes " + transcriptHeader + "[2027-01-02 03:04] bob: hello\n[2027-01-02 03:04] amy: hi\n", "status Closed", "status Closed"}
	if !slices.Equal(desk.writes, want) {
		t.Errorf("writes = %q, want %q", desk.writes, want)
	}
}

func TestTicketCloseNeedsGoobyDesk(t *testing.T) {
	for _, action := range []string{"notes", "status"} {
		d, discord, desk := newTestDesk(t)
		submitForm(t, d, "u1", "Printer jam", "It is stuck")
		discord.messages = []*discordgo.Message{chat("1", "bob", "hello")}
		desk.failOn = action
		click(t, d, "thread1", "s1", "staff", ticketCloseID)
		wantCall(t, discord, "still open")
		if len(d.store.all()) != 1 || len(discord.find(`"locked":true`)) != 0 {
			t.Errorf("%s failed but the thread was closed", action)
		}
	}
	// A ticket deleted in GoobyDesk can still be closed.
	d, discord, desk := newTestDesk(t)
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	desk.set(404, "")
	click(t, d, "thread1", "s1", "staff", ticketCloseID)
	wantCall(t, discord, `"archived":true`)
}

func TestTicketClaimWithoutUsername(t *testing.T) {
	d, discord, _ := newTestDesk(t)
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	click(t, d, "thread1", "s2", "staff", ticketClaimID)
	wantCall(t, discord, "<@s2> claimed")
	wantCall(t, discord, "was not assigned in GoobyDesk", `"flags":64`)
}

func TestTicketClaimBeforeRetry(t *testing.T) {
	d, _, desk := newTestDesk(t)
	desk.set(400, "open")
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	click(t, d, "thread1", "s1", "staff", ticketClaimID)
	desk.set(0, "open")
	click(t, d, "thread1", "s1", "staff", ticketRetryID)
	if !slices.Contains(desk.writes, "assign alice") {
		t.Errorf("writes = %q", desk.writes)
	}
}

// chat returns a message as Discord sends it.
func chat(id, user, text string) *discordgo.Message {
	return &discordgo.Message{ID: id, Author: &discordgo.User{Username: user}, Content: text,
		Timestamp: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func TestTranscript(t *testing.T) {
	d, discord, _ := newTestDesk(t)
	for n := range 250 {
		discord.messages = append(discord.messages, chat(fmt.Sprintf("%03d", n+1), "bob", strings.Repeat("é", 100)))
	}
	discord.messages[1].Author.Bot = true
	discord.messages[2].Type = discordgo.MessageTypeChannelPinnedMessage
	discord.messages[3].Content = strings.Repeat("x", 9000)
	discord.messages[4].Content = ""
	discord.messages[4].Attachments = []*discordgo.MessageAttachment{{Filename: "log.txt", URL: "https://secret.example"}}
	messages, err := d.threadMessages("thread1", "")
	if err != nil || len(messages) != 250 || messages[0].ID != "001" || messages[249].ID != "250" {
		t.Fatalf("got %d messages, err %v", len(messages), err)
	}
	notes := transcriptNotes(messages)
	all := ""
	for _, n := range notes {
		if got := len([]rune(n.text)); got > deskNoteMax {
			t.Errorf("note is %d characters", got)
		}
		all += n.text
	}
	if got := strings.Count(all, "] bob: "); got != 248 {
		t.Errorf("got %d messages in notes, want 248", got)
	}
	if !strings.Contains(all, "[file: log.txt]") || strings.Contains(all, "secret.example") {
		t.Error("attachment should be listed by name only")
	}
	if last := notes[len(notes)-1].lastID; last != "250" {
		t.Errorf("lastID = %q", last)
	}
}

func TestTicketPoll(t *testing.T) {
	d, discord, desk := newTestDesk(t)
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	discord.reset()

	quiet := func(why string) {
		t.Helper()
		d.poll()
		if got := discord.find(); len(got) != 0 {
			t.Errorf("%s: unexpected calls %q", why, got)
		}
	}
	desk.set(0, "Open")
	quiet("only the case changed")
	desk.set(500, "")
	quiet("GoobyDesk is down")

	desk.set(0, "In-Progress")
	d.poll()
	wantCall(t, discord, "messages", "In-Progress")
	if len(discord.find("SECRET")) != 0 {
		t.Error("worknotes reached Discord")
	}
	discord.reset()
	quiet("status already posted")

	desk.set(404, "")
	d.poll()
	wantCall(t, discord, "no longer exists")
	discord.reset()
	quiet("deletion already posted")

	discord.messages = []*discordgo.Message{chat("1", "bob", "bye")}
	desk.set(0, "Closed")
	d.poll()
	wantCall(t, discord, "was closed in GoobyDesk")
	if !strings.HasSuffix(desk.writes[len(desk.writes)-1], "bob: bye\n") {
		t.Errorf("writes = %q", desk.writes)
	}
	wantCall(t, discord, `"archived":true`)
	if len(d.store.all()) != 0 {
		t.Error("closed ticket is still saved")
	}
}

func TestTicketThreadDeleted(t *testing.T) {
	d, discord, desk := newTestDesk(t)
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	discord.fail["POST /channels/thread1"] = discordgo.ErrCodeUnknownChannel
	desk.set(0, "In-Progress")
	d.poll()
	if d.store.full("u1") {
		t.Error("ticket with a deleted thread still counts")
	}

	// The same when the ticket was closed in GoobyDesk.
	d, discord, desk = newTestDesk(t)
	submitForm(t, d, "u1", "Printer jam", "It is stuck")
	discord.fail["GET /channels/thread1/messages"] = discordgo.ErrCodeUnknownChannel
	desk.set(0, "Closed")
	d.poll()
	if d.store.full("u1") {
		t.Error("closed ticket with a deleted thread still counts")
	}
}

func TestTicketStoreLimits(t *testing.T) {
	s, err := openTicketStore(filepath.Join(t.TempDir(), "tickets.json"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.reserve("u") || s.reserve("u") {
		t.Error("want exactly one reservation")
	}
	s.release("u")
	if !s.reserve("u") {
		t.Error("released place was not reusable")
	}
	if !s.lock("t") || s.lock("t") {
		t.Error("want exactly one lock")
	}
}

func TestTicketPanelCommand(t *testing.T) {
	if got := ticketPanelCommand(cmdContext{}, nil); got != "Tickets are turned off." {
		t.Errorf("got %q", got)
	}
	d, discord, _ := newTestDesk(t)
	tickets = d
	defer func() { tickets = nil }()
	if got := ticketPanelCommand(cmdContext{AuthorRoles: []string{"other"}}, nil); !strings.Contains(got, "Only support staff") || len(discord.find()) != 0 {
		t.Errorf("non-staff got %q", got)
	}
	if got := ticketPanelCommand(cmdContext{AuthorRoles: []string{"staff"}, ChannelID: "other"}, nil); got != "Ticket panel posted in <#support>." {
		t.Errorf("got %q", got)
	}
	wantCall(t, discord, "POST /channels/support/messages", ticketOpenID)
}

func TestCleanText(t *testing.T) {
	tests := []struct {
		in, want string
		limit    int
		lines    bool
	}{
		{"  hi\tthere ", "hi there", 48, false},
		{"a\r\nb\nc", "a\nb\nc", 48, true},
		{"a\nb", "a b", 48, false},
		{"👩\u200d💻 pc\u200b", "👩💻 pc", 48, false},
		{"ééééé", "éé", 2, false},
	}
	for _, tt := range tests {
		if got := cleanText(tt.in, tt.limit, tt.lines); got != tt.want {
			t.Errorf("cleanText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTicketConfig(t *testing.T) {
	path := t.TempDir() + "/config.yaml"
	good := "channel_id: '1', staff_role_id: '2', goobydesk_url: 'https://desk.example.com', goobydesk_api_key: " + testKey
	tests := map[string]bool{ // fields: valid
		"":   true,
		good: true,
		strings.Replace(good, "https://desk.example.com", "http://localhost:8000", 1): true,
		strings.Replace(good, "https:", "http:", 1):                                   false,
		strings.Replace(good, "staff_role_id: '2', ", "", 1):                          false,
		strings.Replace(good, testKey, "nope", 1):                                     false,
		good + ", technicians: {'1': 'alice'}":                                        true,
		good + ", technicians: {'1': 'a b'}":                                          false,
		good + ", max_open_per_user: -1":                                              false,
	}
	for fields, valid := range tests {
		if err := os.WriteFile(path, []byte("token: x\ntickets: {"+fields+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(path)
		if (err == nil) != valid {
			t.Errorf("%q: err = %v, want valid %v", fields, err, valid)
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Error("error includes the API key")
		}
		if fields == good && cfg.Tickets.MaxOpenPerUser != defaultMaxOpenTickets {
			t.Errorf("default max = %d", cfg.Tickets.MaxOpenPerUser)
		}
	}
}
