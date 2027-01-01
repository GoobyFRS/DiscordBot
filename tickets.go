package main

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bwmarrin/discordgo"
)

const (
	defaultMaxOpenTickets = 3
	ticketPollInterval    = time.Minute
	ticketArchiveMinutes  = 7 * 24 * 60 // Discord's longest auto-archive time

	// GoobyDesk's field limits, in characters.
	ticketSubjectMin = 4
	ticketSubjectMax = 48
	ticketBodyMin    = 4
	ticketBodyMax    = 512
	ticketNameMin    = 2
	ticketNameMax    = 24

	ticketOpenID    = "ticket:open"
	ticketUrgencyID = "ticket:urgency:" // followed by the urgency
	ticketFormID    = "ticket:form:"    // followed by the urgency
	ticketClaimID   = "ticket:claim"
	ticketCloseID   = "ticket:close"
	ticketRetryID   = "ticket:retry"

	// ticketDeleted is the status shown when GoobyDesk no longer has the ticket.
	ticketDeleted = "deleted"

	ticketBusy = "Another action on this ticket is still running. Try again in a moment."
	ticketGone = "This ticket is no longer open."
)

// ticketUrgencies are GoobyDesk's choices, with what each means.
var ticketUrgencies = []struct{ value, label, meaning string }{
	{"planning", "Planning", "no deadline"},
	{"low", "Low", "next business day"},
	{"medium", "Medium", "today"},
	{"high", "High", "right now"},
}

// TicketConfig sets up helpdesk tickets. An empty ChannelID turns them off.
type TicketConfig struct {
	ChannelID   string `yaml:"channel_id"`
	StaffRoleID string `yaml:"staff_role_id"`
	// MaxOpenPerUser caps open tickets per user. 0 = no limit.
	MaxOpenPerUser  int    `yaml:"max_open_per_user"`
	GoobyDeskURL    string `yaml:"goobydesk_url"`
	GoobyDeskAPIKey string `yaml:"goobydesk_api_key"`
	// Technicians maps Discord user IDs to GoobyDesk usernames.
	Technicians map[string]string `yaml:"technicians"`
}

func (c TicketConfig) validate() error {
	if c.ChannelID == "" {
		return nil
	}
	if c.StaffRoleID == "" {
		return errors.New("staff_role_id is required")
	}
	if c.MaxOpenPerUser < 0 {
		return errors.New("max_open_per_user must not be negative")
	}
	if err := validateDeskURL(c.GoobyDeskURL); err != nil {
		return err
	}
	if !deskKeyPattern.MatchString(c.GoobyDeskAPIKey) {
		return errors.New("goobydesk_api_key is missing or malformed")
	}
	for userID, username := range c.Technicians {
		if !deskUserPattern.MatchString(username) {
			return fmt.Errorf("technicians: %q is not a GoobyDesk username (Discord user %s)", username, userID)
		}
	}
	return nil
}

// ticketDesk runs the ticket panel, ticket threads and GoobyDesk sync.
type ticketDesk struct {
	cfg     TicketConfig
	session *discordgo.Session
	desk    *deskClient
	store   *ticketStore
}

// tickets is set in main; nil means tickets are turned off.
var tickets *ticketDesk

func openTicketDesk(path string, cfg TicketConfig, session *discordgo.Session) (*ticketDesk, error) {
	store, err := openTicketStore(path, cfg.MaxOpenPerUser)
	if err != nil {
		return nil, err
	}
	return &ticketDesk{cfg: cfg, session: session, desk: newDeskClient(cfg.GoobyDeskURL, cfg.GoobyDeskAPIKey), store: store}, nil
}

func (d *ticketDesk) isStaff(roles []string) bool {
	return slices.Contains(roles, d.cfg.StaffRoleID)
}

// ticketPanelCommand posts the Open Ticket button in the support channel.
func ticketPanelCommand(ctx cmdContext, _ []string) string {
	if tickets == nil {
		return "Tickets are turned off."
	}
	if !tickets.isStaff(ctx.AuthorRoles) {
		return "Only support staff can post the ticket panel."
	}
	_, err := tickets.session.ChannelMessageSendComplex(tickets.cfg.ChannelID, &discordgo.MessageSend{
		Content: "**Need help?**\nOpen a ticket to talk to support in a private thread. The conversation is saved with your ticket.",
		Components: []discordgo.MessageComponent{buttonRow(
			discordgo.Button{Label: "Open Ticket", Style: discordgo.PrimaryButton, CustomID: ticketOpenID})},
	})
	if err != nil {
		log.Printf("posting ticket panel: %v", err)
		return "Could not post the ticket panel. Check my permissions in the support channel."
	}
	if ctx.ChannelID == tickets.cfg.ChannelID {
		return "" // the panel itself is the reply
	}
	return fmt.Sprintf("Ticket panel posted in <#%s>.", tickets.cfg.ChannelID)
}

func buttonRow(buttons ...discordgo.MessageComponent) discordgo.ActionsRow {
	return discordgo.ActionsRow{Components: buttons}
}

// handleInteraction routes button clicks and submitted forms.
func (d *ticketDesk) handleInteraction(_ *discordgo.Session, ic *discordgo.InteractionCreate) {
	i := ic.Interaction
	if i.Member == nil || i.Member.User == nil { // not in a server
		return
	}
	switch i.Type {
	case discordgo.InteractionMessageComponent:
		id := i.MessageComponentData().CustomID
		if urgency, ok := strings.CutPrefix(id, ticketUrgencyID); ok {
			d.showForm(i, urgency)
			return
		}
		switch id {
		case ticketOpenID:
			d.askUrgency(i)
		case ticketClaimID:
			d.staffAction(i, d.claim)
		case ticketCloseID:
			d.staffAction(i, d.close)
		case ticketRetryID:
			d.staffAction(i, d.retry)
		}
	case discordgo.InteractionModalSubmit:
		data := i.ModalSubmitData()
		if urgency, ok := strings.CutPrefix(data.CustomID, ticketFormID); ok {
			d.submit(i, urgency, modalValues(data))
		}
	}
}

func (d *ticketDesk) respond(i *discordgo.Interaction, kind discordgo.InteractionResponseType, data *discordgo.InteractionResponseData) bool {
	if err := d.session.InteractionRespond(i, &discordgo.InteractionResponse{Type: kind, Data: data}); err != nil {
		log.Printf("answering ticket interaction: %v", err)
		return false
	}
	return true
}

// whisper answers an interaction with a message only that user sees.
func (d *ticketDesk) whisper(i *discordgo.Interaction, text string, components ...discordgo.MessageComponent) {
	d.respond(i, discordgo.InteractionResponseChannelMessageWithSource, &discordgo.InteractionResponseData{
		Content: text, Components: components, Flags: discordgo.MessageFlagsEphemeral})
}

func (d *ticketDesk) limitMessage() string {
	return fmt.Sprintf("You already have %d open tickets. Use one of those, or ask staff to close one.", d.cfg.MaxOpenPerUser)
}

// askUrgency comes before the form because forms only hold text fields.
func (d *ticketDesk) askUrgency(i *discordgo.Interaction) {
	if d.store.full(i.Member.User.ID) {
		d.whisper(i, d.limitMessage())
		return
	}
	var text strings.Builder
	var buttons []discordgo.MessageComponent
	text.WriteString("When do you need help?")
	for _, u := range ticketUrgencies {
		fmt.Fprintf(&text, "\n- **%s**: %s", u.label, u.meaning)
		buttons = append(buttons, discordgo.Button{Label: u.label, Style: discordgo.SecondaryButton, CustomID: ticketUrgencyID + u.value})
	}
	d.whisper(i, text.String(), buttonRow(buttons...))
}

func (d *ticketDesk) showForm(i *discordgo.Interaction, urgency string) {
	d.respond(i, discordgo.InteractionResponseModal, &discordgo.InteractionResponseData{
		CustomID: ticketFormID + urgency,
		Title:    "Open a ticket",
		Components: []discordgo.MessageComponent{
			buttonRow(discordgo.TextInput{CustomID: "subject", Label: "Subject", Style: discordgo.TextInputShort,
				Required: true, MinLength: ticketSubjectMin, MaxLength: ticketSubjectMax}),
			buttonRow(discordgo.TextInput{CustomID: "description", Label: "What do you need help with?", Style: discordgo.TextInputParagraph,
				Required: true, MinLength: ticketBodyMin, MaxLength: ticketBodyMax}),
		},
	})
}

// modalValues returns a submitted form's text by field ID.
func modalValues(data discordgo.ModalSubmitInteractionData) map[string]string {
	values := map[string]string{}
	for _, c := range data.Components {
		row, ok := c.(*discordgo.ActionsRow)
		if !ok {
			continue
		}
		for _, c := range row.Components {
			if input, ok := c.(*discordgo.TextInput); ok {
				values[input.CustomID] = input.Value
			}
		}
	}
	return values
}

// cleanText drops characters GoobyDesk refuses, such as emoji joiners, and
// shortens the text to limit characters.
func cleanText(s string, limit int, multiline bool) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case multiline && r == '\n':
			return r
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	s = strings.TrimSpace(s)
	if runes := []rune(s); len(runes) > limit {
		s = strings.TrimSpace(string(runes[:limit]))
	}
	return s
}

// requestorName picks the user's most familiar name that GoobyDesk accepts.
func requestorName(m *discordgo.Member) string {
	for _, name := range []string{m.Nick, m.User.GlobalName, m.User.Username} {
		if name = cleanText(name, ticketNameMax, false); len([]rune(name)) >= ticketNameMin {
			return name
		}
	}
	return "Discord user"
}

// submit opens the thread, then creates the GoobyDesk ticket. The thread comes
// first so users still get help while GoobyDesk is down.
func (d *ticketDesk) submit(i *discordgo.Interaction, urgency string, values map[string]string) {
	userID := i.Member.User.ID
	request := deskTicket{
		Subject:       cleanText(values["subject"], ticketSubjectMax, false),
		Body:          cleanText(values["description"], ticketBodyMax, true),
		RequestorName: requestorName(i.Member),
		Impact:        "low",
		Urgency:       urgency,
		RequestType:   "Request",
		Source:        "discord",
	}
	if len([]rune(request.Subject)) < ticketSubjectMin || len([]rune(request.Body)) < ticketBodyMin {
		d.whisper(i, "The subject and description each need at least 4 letters or numbers.")
		return
	}
	// The form was opened from the urgency message, so this updates that message.
	if !d.respond(i, discordgo.InteractionResponseDeferredMessageUpdate, nil) {
		return
	}
	answer := func(text string) {
		_, err := d.session.InteractionResponseEdit(i, &discordgo.WebhookEdit{
			Content: &text, Components: &[]discordgo.MessageComponent{}})
		if err != nil {
			log.Printf("answering ticket form: %v", err)
		}
	}
	if !d.store.reserve(userID) {
		answer(d.limitMessage())
		return
	}
	threadID, err := d.openThread(i.GuildID, userID, request)
	d.store.release(userID)
	if err != nil {
		log.Printf("opening ticket thread: %v", err)
		answer("Could not open a ticket. Please tell the support staff.")
		return
	}
	answer(fmt.Sprintf("Your ticket is open: <#%s>", threadID))

	if d.store.lock(threadID) {
		defer d.store.unlock(threadID)
		d.sendToDesk(threadID)
	}
}

// openThread creates and saves a private thread, and adds the user and staff to it.
func (d *ticketDesk) openThread(guildID, userID string, request deskTicket) (string, error) {
	thread, err := d.session.ThreadStartComplex(d.cfg.ChannelID, &discordgo.ThreadStart{
		Name: request.Subject, Type: discordgo.ChannelTypeGuildPrivateThread, AutoArchiveDuration: ticketArchiveMinutes})
	if err != nil {
		return "", err
	}
	// abandon removes a thread nobody could use.
	abandon := func(err error) (string, error) {
		if _, removeErr := d.store.remove(thread.ID); removeErr != nil {
			log.Printf("saving tickets: %v", removeErr)
		}
		if _, deleteErr := d.session.ChannelDelete(thread.ID); deleteErr != nil {
			log.Printf("deleting unused ticket thread: %v", deleteErr)
		}
		return "", err
	}
	if err := d.store.add(ticket{ThreadID: thread.ID, GuildID: guildID, UserID: userID, OpenedAt: time.Now().UTC(), Request: request}); err != nil {
		return abandon(err)
	}
	if err := d.session.ThreadMemberAdd(thread.ID, userID); err != nil {
		return abandon(err)
	}
	_, err = d.session.ChannelMessageSendComplex(thread.ID, &discordgo.MessageSend{
		Content: fmt.Sprintf("<@%s> opened a ticket. <@&%s> will help you here.", userID, d.cfg.StaffRoleID),
		// User text goes in an embed, where it can't ping anyone.
		Embeds: []*discordgo.MessageEmbed{{
			Title:       request.Subject,
			Description: request.Body,
			Fields:      []*discordgo.MessageEmbedField{{Name: "Urgency", Value: request.Urgency}},
		}},
		Components: []discordgo.MessageComponent{buttonRow(
			discordgo.Button{Label: "Claim", Style: discordgo.PrimaryButton, CustomID: ticketClaimID},
			discordgo.Button{Label: "Close", Style: discordgo.DangerButton, CustomID: ticketCloseID})},
		AllowedMentions: &discordgo.MessageAllowedMentions{Users: []string{userID}, Roles: []string{d.cfg.StaffRoleID}},
	})
	if err != nil {
		return abandon(err)
	}
	return thread.ID, nil
}

// post sends a message to a ticket thread without pinging anyone.
func (d *ticketDesk) post(threadID, text string, components ...discordgo.MessageComponent) error {
	_, err := d.session.ChannelMessageSendComplex(threadID, &discordgo.MessageSend{
		Content: text, Components: components, AllowedMentions: &discordgo.MessageAllowedMentions{}})
	if err != nil {
		log.Printf("posting in ticket thread %s: %v", threadID, err)
	}
	return err
}

func (d *ticketDesk) saved(err error) {
	if err != nil {
		log.Printf("saving tickets: %v", err)
	}
}

// sendToDesk creates the GoobyDesk ticket and posts the result in the thread.
// The caller must hold the thread's lock.
func (d *ticketDesk) sendToDesk(threadID string) {
	t, ok := d.store.get(threadID)
	if !ok || t.Number != "" {
		return
	}
	record, err := d.desk.createTicket(t.Request)
	if err != nil {
		log.Printf("creating GoobyDesk ticket for thread %s: %v", threadID, err)
		text := "This ticket is not in GoobyDesk yet. You can still talk here. Staff can send it again."
		if errors.Is(err, errDeskUnclear) {
			text = "GoobyDesk did not confirm this ticket, but may have saved it. You can still talk here. Staff: check GoobyDesk before sending it again."
		}
		d.post(threadID, text, buttonRow(discordgo.Button{Label: "Send to GoobyDesk again", Style: discordgo.SecondaryButton, CustomID: ticketRetryID}))
		return
	}
	d.saved(d.store.update(threadID, func(t *ticket) { t.Number, t.Status = record.Number, record.Status }))
	d.post(threadID, fmt.Sprintf("Saved in GoobyDesk as **%s**.", record.Number))
	link := fmt.Sprintf("Opened in Discord by user ID %s: https://discord.com/channels/%s/%s", t.UserID, t.GuildID, threadID)
	if err := d.desk.addNote(record.Number, link); err != nil {
		log.Printf("adding Discord link to %s: %v", record.Number, err)
	}
	if t.ClaimedBy != "" { // claimed before GoobyDesk had the ticket
		if text := d.assign(record.Number, t.ClaimedBy); text != "" {
			d.post(threadID, text)
		}
	}
	if _, err := d.session.ChannelEdit(threadID, &discordgo.ChannelEdit{Name: record.Number + " " + t.Request.Subject}); err != nil {
		log.Printf("renaming ticket thread %s: %v", threadID, err)
	}
}

// staffAction runs a button's action if a staff member clicked it. The action
// returns a message for that person only, or "".
func (d *ticketDesk) staffAction(i *discordgo.Interaction, action func(t ticket, staffID string) string) {
	if !d.isStaff(i.Member.Roles) {
		d.whisper(i, "Only support staff can do that.")
		return
	}
	// Discord allows 3 seconds to answer, and GoobyDesk can take longer.
	if !d.respond(i, discordgo.InteractionResponseDeferredMessageUpdate, nil) {
		return
	}
	text := ticketBusy
	if d.store.lock(i.ChannelID) {
		defer d.store.unlock(i.ChannelID)
		if t, ok := d.store.get(i.ChannelID); ok {
			text = action(t, i.Member.User.ID)
		} else {
			text = ticketGone
		}
	}
	if text == "" {
		return
	}
	_, err := d.session.FollowupMessageCreate(i, false, &discordgo.WebhookParams{Content: text, Flags: discordgo.MessageFlagsEphemeral})
	if err != nil {
		log.Printf("answering ticket button: %v", err)
	}
}

func (d *ticketDesk) claim(t ticket, staffID string) string {
	if t.ClaimedBy == staffID {
		return "You already claimed this ticket."
	}
	d.saved(d.store.update(t.ThreadID, func(t *ticket) { t.ClaimedBy = staffID }))
	d.post(t.ThreadID, fmt.Sprintf("<@%s> claimed this ticket.", staffID))
	if t.Number == "" || t.Status == ticketDeleted {
		return ""
	}
	return d.assign(t.Number, staffID)
}

// assign gives a GoobyDesk ticket to a staff member. It returns "" or what went wrong.
func (d *ticketDesk) assign(number, staffID string) string {
	username := d.cfg.Technicians[staffID]
	if username == "" {
		return fmt.Sprintf("%s was not assigned in GoobyDesk, because <@%s> has no GoobyDesk username in my config.", number, staffID)
	}
	if err := d.desk.assign(number, username); err != nil {
		log.Printf("assigning %s: %v", number, err)
		return fmt.Sprintf("Could not assign %s in GoobyDesk. Assign it there instead.", number)
	}
	return ""
}

func (d *ticketDesk) retry(t ticket, _ string) string {
	if t.Number != "" {
		return fmt.Sprintf("This ticket is already in GoobyDesk as %s.", t.Number)
	}
	d.sendToDesk(t.ThreadID)
	return ""
}

func (d *ticketDesk) close(t ticket, staffID string) string {
	if t.Number != "" {
		err := d.saveTranscript(t)
		if err == nil {
			err = d.desk.closeTicket(t.Number)
		}
		if err != nil && !errors.Is(err, errDeskNotFound) { // a deleted ticket has nothing to close
			log.Printf("closing %s: %v", t.Number, err)
			return fmt.Sprintf("Could not save the conversation and close %s in GoobyDesk, so this ticket is still open. Try again soon.", t.Number)
		}
	}
	text := fmt.Sprintf("<@%s> closed this ticket.", staffID)
	if err := d.closeThread(t.ThreadID, text); err != nil {
		return "Could not close the thread. Check that I have the Manage Threads permission."
	}
	return ""
}

// closeThread locks and archives a thread and forgets its ticket. Locking comes
// first, so a missing permission shows up before the message is posted.
func (d *ticketDesk) closeThread(threadID, text string) error {
	yes := true
	if _, err := d.session.ChannelEdit(threadID, &discordgo.ChannelEdit{Locked: &yes}); err != nil {
		if d.forgetIfMissing(threadID, err) {
			return nil
		}
		log.Printf("locking ticket thread %s: %v", threadID, err)
		return err
	}
	d.post(threadID, text)
	if _, err := d.session.ChannelEdit(threadID, &discordgo.ChannelEdit{Archived: &yes, Locked: &yes}); err != nil {
		log.Printf("archiving ticket thread %s: %v", threadID, err)
	}
	_, err := d.store.remove(threadID)
	d.saved(err)
	return nil
}

// forgetIfMissing drops a ticket whose thread was deleted in Discord.
func (d *ticketDesk) forgetIfMissing(threadID string, err error) bool {
	var rest *discordgo.RESTError
	if !errors.As(err, &rest) || rest.Message == nil || rest.Message.Code != discordgo.ErrCodeUnknownChannel {
		return false
	}
	d.forget(threadID)
	return true
}

func (d *ticketDesk) forget(threadID string) {
	t, _ := d.store.get(threadID)
	removed, err := d.store.remove(threadID)
	d.saved(err)
	if removed {
		log.Printf("ticket thread %s was deleted; GoobyDesk ticket %q is unchanged", threadID, t.Number)
	}
}

func (d *ticketDesk) handleThreadDelete(_ *discordgo.Session, e *discordgo.ThreadDelete) {
	d.forget(e.ID)
}

// run checks GoobyDesk for status changes until the program exits.
func (d *ticketDesk) run(interval time.Duration) {
	for {
		d.poll()
		time.Sleep(interval)
	}
}

func (d *ticketDesk) poll() {
	for _, t := range d.store.all() {
		if t.Number != "" && d.store.lock(t.ThreadID) {
			d.syncStatus(t.ThreadID)
			d.store.unlock(t.ThreadID)
		}
	}
}

// syncStatus posts a changed GoobyDesk status, and closes the thread when the
// ticket is closed. The caller must hold the thread's lock.
func (d *ticketDesk) syncStatus(threadID string) {
	t, ok := d.store.get(threadID) // it may have changed since the list was read
	if !ok {
		return
	}
	record, err := d.desk.getTicket(t.Number)
	if errors.Is(err, errDeskNotFound) {
		record, err = deskRecord{Status: ticketDeleted}, nil
	}
	if err != nil {
		log.Printf("checking GoobyDesk ticket %s: %v", t.Number, err)
		return
	}
	if strings.EqualFold(record.Status, "closed") {
		// On failure the ticket stays saved, so the next check tries again.
		if err := d.saveTranscript(t); err != nil && !errors.Is(err, errDeskNotFound) {
			if d.forgetIfMissing(threadID, err) {
				return
			}
			log.Printf("saving conversation to %s: %v", t.Number, err)
			return
		}
		_ = d.closeThread(threadID, fmt.Sprintf("**%s** was closed in GoobyDesk.", t.Number))
		return
	}
	if strings.EqualFold(record.Status, t.Status) {
		return
	}
	text := fmt.Sprintf("GoobyDesk status: **%s**", record.Status)
	if record.Status == ticketDeleted {
		text = fmt.Sprintf("**%s** no longer exists in GoobyDesk. You can still talk here.", t.Number)
	}
	if err := d.post(threadID, text); err != nil {
		d.forgetIfMissing(threadID, err)
		return
	}
	d.saved(d.store.update(threadID, func(t *ticket) { t.Status = record.Status }))
}
