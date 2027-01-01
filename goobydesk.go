package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	deskReadTimeout = 15 * time.Second
	// GoobyDesk sends email and notifications before it answers writes.
	deskWriteTimeout = 60 * time.Second
	deskMaxResponse  = 4 << 20
	deskNoteMax      = 8000 // characters
)

var (
	errDeskNotFound = errors.New("GoobyDesk has no ticket with that number")
	// errDeskUnclear means a write may or may not have happened, so repeating it could duplicate it.
	errDeskUnclear = errors.New("GoobyDesk did not confirm the request")

	deskKeyPattern    = regexp.MustCompile(`^gdk_[0-9a-f]{12}_[A-Za-z0-9_-]{43}$`)
	deskUserPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)
	deskNumberPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
)

// deskTicket holds the fields GoobyDesk needs to create a ticket.
type deskTicket struct {
	Subject       string `json:"ticket_subject"`
	Body          string `json:"ticket_body"`
	RequestorName string `json:"requestor_name"`
	Impact        string `json:"ticket_impact"`
	Urgency       string `json:"ticket_urgency"`
	RequestType   string `json:"request_type"`
	Source        string `json:"ticket_source"`
}

// deskRecord is the part of a saved ticket the bot uses. Worknotes are left out
// on purpose, so they can't end up in Discord.
type deskRecord struct {
	Number string `json:"ticket_number"`
	Status string `json:"ticket_status"`
}

// deskClient calls GoobyDesk's API. Requests are never retried.
type deskClient struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

func newDeskClient(baseURL, apiKey string) *deskClient {
	return &deskClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		// A redirect could send the key or the ticket somewhere else.
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// validateDeskURL rejects addresses that would send the API key unencrypted to another machine.
func validateDeskURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("goobydesk_url must look like https://goobydesk.example.com")
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		if u.Scheme == "http" {
			return nil
		}
	}
	if u.Scheme != "https" {
		return errors.New("goobydesk_url must use https unless it is localhost")
	}
	return nil
}

func (c *deskClient) createTicket(t deskTicket) (deskRecord, error) {
	r, err := c.do(http.MethodPost, "/tickets", t, http.StatusCreated)
	if err == nil && !deskNumberPattern.MatchString(r.Number) {
		err = errDeskUnclear
	}
	return r, err
}

func (c *deskClient) getTicket(number string) (deskRecord, error) {
	r, err := c.do(http.MethodGet, "/tickets/"+url.PathEscape(number), nil, http.StatusOK)
	if err == nil && r.Number != number {
		err = errors.New("GoobyDesk returned an unexpected response")
	}
	return r, err
}

// addNote appends a worknote, which only GoobyDesk staff can read.
func (c *deskClient) addNote(number, note string) error {
	_, err := c.do(http.MethodPost, "/tickets/"+url.PathEscape(number)+"/notes", map[string]string{"note": note}, http.StatusOK)
	return err
}

// closeTicket closes a ticket. Closing it again is harmless.
func (c *deskClient) closeTicket(number string) error {
	_, err := c.do(http.MethodPost, "/tickets/"+url.PathEscape(number)+"/status", map[string]string{"status": "Closed"}, http.StatusOK)
	return err
}

func (c *deskClient) assign(number, username string) error {
	_, err := c.do(http.MethodPost, "/tickets/"+url.PathEscape(number)+"/assign", map[string]string{"assignee": username}, http.StatusOK)
	return err
}

// do sends one request and returns the ticket in the reply. Errors never
// include the API key or GoobyDesk's response text.
func (c *deskClient) do(method, path string, body any, want int) (deskRecord, error) {
	write := method != http.MethodGet
	timeout := deskReadTimeout
	var payload io.Reader
	if write {
		timeout = deskWriteTimeout
		data, err := json.Marshal(body)
		if err != nil {
			return deskRecord{}, err
		}
		payload = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/mcp-api/v1"+path, payload)
	if err != nil {
		return deskRecord{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if write {
		req.Header.Set("Content-Type", "application/json")
	}

	// unclear marks a failure after the request may have been acted on.
	unclear := func(err error) error {
		if write {
			return fmt.Errorf("%w: %v", errDeskUnclear, err)
		}
		return err
	}
	resp, err := c.http.Do(req)
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" { // never connected, so nothing was saved
		return deskRecord{}, err
	}
	if err != nil {
		return deskRecord{}, unclear(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, deskMaxResponse))
	if err != nil {
		return deskRecord{}, unclear(err)
	}

	switch {
	case resp.StatusCode == want:
		var reply struct {
			Ticket *deskRecord `json:"ticket"`
		}
		if err := json.Unmarshal(data, &reply); err != nil || reply.Ticket == nil {
			return deskRecord{}, unclear(errors.New("GoobyDesk returned an unexpected response"))
		}
		return *reply.Ticket, nil
	case resp.StatusCode == http.StatusNotFound && json.Valid(data):
		return deskRecord{}, errDeskNotFound
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		// A missing route answers with an HTML page.
		return deskRecord{}, errors.New("GoobyDesk's API was not found; check goobydesk_url and the GoobyDesk version")
	case resp.StatusCode == http.StatusUnauthorized:
		return deskRecord{}, errors.New("GoobyDesk rejected the API key; it may be expired or revoked")
	case resp.StatusCode == http.StatusForbidden:
		return deskRecord{}, errors.New("the GoobyDesk account lacks the ITSM technician role")
	case resp.StatusCode >= 500:
		return deskRecord{}, unclear(fmt.Errorf("GoobyDesk returned HTTP %d", resp.StatusCode))
	default:
		return deskRecord{}, fmt.Errorf("GoobyDesk refused the request with HTTP %d", resp.StatusCode)
	}
}
