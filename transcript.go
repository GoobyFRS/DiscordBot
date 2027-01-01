package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"
)

const (
	transcriptPageSize = 100 // Discord's most messages per request
	transcriptMaxPages = 50
	transcriptHeader   = "Discord conversation (times in UTC)\n"
	transcriptLineMax  = deskNoteMax - len(transcriptHeader)
)

// transcriptNote is part of a conversation that fits in one worknote.
type transcriptNote struct {
	text   string
	lastID string // the last message it covers
}

// saveTranscript copies a thread's new messages to GoobyDesk as worknotes.
// It records its progress, so it can be called again after a failure.
func (d *ticketDesk) saveTranscript(t ticket) error {
	messages, err := d.threadMessages(t.ThreadID, t.SavedThrough)
	if err != nil {
		return err
	}
	for _, note := range transcriptNotes(messages) {
		if err := d.desk.addNote(t.Number, note.text); err != nil {
			return err
		}
		d.saved(d.store.update(t.ThreadID, func(t *ticket) { t.SavedThrough = note.lastID }))
	}
	return nil
}

// threadMessages returns a thread's messages after one ID, oldest first. An
// empty ID means from the start.
func (d *ticketDesk) threadMessages(threadID, after string) ([]*discordgo.Message, error) {
	if after == "" {
		after = "0"
	}
	var all []*discordgo.Message
	for range transcriptMaxPages {
		page, err := d.session.ChannelMessages(threadID, transcriptPageSize, "", after, "")
		if err != nil {
			return nil, err
		}
		slices.Reverse(page) // Discord sends each page newest first
		all = append(all, page...)
		if len(page) < transcriptPageSize {
			break
		}
		after = page[len(page)-1].ID
	}
	return all, nil
}

// transcriptNotes formats people's messages, split to fit GoobyDesk's note limit.
func transcriptNotes(messages []*discordgo.Message) []transcriptNote {
	var notes []transcriptNote
	length := 0 // characters in the last note
	for _, m := range messages {
		if m.Author == nil || m.Author.Bot || (m.Type != discordgo.MessageTypeDefault && m.Type != discordgo.MessageTypeReply) {
			continue
		}
		line := []rune(transcriptLine(m))
		if len(line) > transcriptLineMax {
			line = append(line[:transcriptLineMax-2], '…', '\n')
		}
		if len(notes) == 0 || length+len(line) > deskNoteMax {
			notes = append(notes, transcriptNote{text: transcriptHeader})
			length = len(transcriptHeader)
		}
		last := &notes[len(notes)-1]
		last.text += string(line)
		last.lastID = m.ID
		length += len(line)
	}
	return notes
}

func transcriptLine(m *discordgo.Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s: %s", m.Timestamp.UTC().Format("2006-01-02 15:04"), m.Author.Username, m.Content)
	for _, a := range m.Attachments {
		fmt.Fprintf(&b, " [file: %s]", a.Filename)
	}
	if m.Content == "" && len(m.Attachments) == 0 {
		b.WriteString("[no text]")
	}
	b.WriteByte('\n')
	return b.String()
}
