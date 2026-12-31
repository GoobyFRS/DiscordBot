package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// stubURL points *base at a local server that answers every request with status and body.
func stubURL(t *testing.T, base *string, status int, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	orig := *base
	*base = srv.URL + "/"
	t.Cleanup(func() {
		*base = orig
		srv.Close()
	})
}

func TestLatestRelease(t *testing.T) {
	tests := []struct{ tag, wantKey, wantURL string }{
		{"v1.1.1", "v1.1.1", "https://example.com/tag"},
		{"v2.7.26.54e0d8d", "v2.7.26.54e0d8d", "https://example.com/tag"},
		{"v0.9.3-beta", "v0.9.3-beta", "https://example.com/tag"},
		{"nightly", "nightly", "https://example.com/tag"},
		{"room-server-v1.19.0", "v1.19.0", "https://github.com/o/r/releases"},
		{"companion-v1.19.0", "v1.19.0", "https://github.com/o/r/releases"},
	}
	for _, tt := range tests {
		stubURL(t, &githubBaseURL, http.StatusOK,
			`{"tag_name":"`+tt.tag+`","html_url":"https://example.com/tag","published_at":"2026-12-03T10:15:47Z"}`)
		got, err := latestRelease("o/r")
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: got %v, err %v", tt.tag, got, err)
		}
		want := "**New release: o/r " + tt.wantKey + "**\n" + tt.wantURL
		if got[0].Key != tt.wantKey || got[0].Message != want {
			t.Errorf("%s: got %+v, want message %q", tt.tag, got[0], want)
		}
	}

	stubURL(t, &githubBaseURL, http.StatusNotFound, "")
	if got, err := latestRelease("o/r"); err != nil || len(got) != 0 {
		t.Errorf("no releases: got %v, err %v", got, err)
	}
	stubURL(t, &githubBaseURL, http.StatusForbidden, "")
	if _, err := latestRelease("o/r"); err == nil {
		t.Error("rate limited: expected error")
	}
}

func TestYouTubeVideos(t *testing.T) {
	stubURL(t, &youtubeFeedURL, http.StatusOK, `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns:media="http://search.yahoo.com/mrss/" xmlns="http://www.w3.org/2005/Atom">
 <id>yt:channel:x</id><title>Channel</title>
 <entry><id>yt:video:abc</id><title>Mesh &amp; more</title>
  <link rel="alternate" href="https://www.youtube.com/watch?v=abc"/>
  <published>2026-12-01T00:00:00+00:00</published>
  <media:group><media:title>other</media:title></media:group></entry>
</feed>`)
	got, err := youtubeVideos("UCx")
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, err %v", got, err)
	}
	if got[0].Key != "yt:video:abc" || got[0].Published.IsZero() ||
		got[0].Message != "**New video: Mesh & more**\nhttps://www.youtube.com/watch?v=abc" {
		t.Errorf("got %+v", got[0])
	}

	// The videos-only playlist is requested, not the whole channel.
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		io.WriteString(w, "<feed></feed>")
	}))
	defer srv.Close()
	youtubeFeedURL = srv.URL + "/" // restored by stubURL's cleanup
	if _, err := youtubeVideos("UCx"); err != nil || path != "/UULFx" {
		t.Errorf("requested %q, err %v, want /UULFx", path, err)
	}

	// YouTube's feed sometimes 404s; that must not look like an empty channel.
	stubURL(t, &youtubeFeedURL, http.StatusNotFound, "")
	if _, err := youtubeVideos("x"); err == nil {
		t.Error("404: expected error")
	}
}

func TestLatestMinecraft(t *testing.T) {
	stubURL(t, &minecraftVersionURL, http.StatusOK, `{"latest":{"release":"26.4.1","snapshot":"27w01a"},"versions":[
		{"id":"27w01a","releaseTime":"2027-01-05T00:00:00+00:00"},
		{"id":"26.4.1","releaseTime":"2026-12-17T14:36:40+00:00"}]}`)
	got, err := latestMinecraft()
	if err != nil || len(got) != 1 || got[0].Key != "26.4.1" ||
		got[0].Message != "**New release: Minecraft Java Edition 26.4.1**" {
		t.Errorf("got %v, err %v", got, err)
	}
}

func TestAnnouncer(t *testing.T) {
	item := func(key string, day int) announcement {
		return announcement{Key: key, Published: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC), Message: key}
	}
	path := t.TempDir() + "/state.json"
	var items []announcement
	var fetchErr, sendErr error
	var sent []string
	open := func() *announcer {
		t.Helper()
		src := announceSource{"test", func() ([]announcement, error) { return slices.Clone(items), fetchErr }}
		a, err := openAnnouncer(path, []announceSource{src}, func(m string) error {
			if sendErr == nil {
				sent = append(sent, m)
			}
			return sendErr
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	step := func(name string, want ...string) {
		t.Helper()
		sent = nil
		a.check()
		if !slices.Equal(sent, want) {
			t.Errorf("%s: sent %v, want %v", name, sent, want)
		}
	}

	fetchErr = errors.New("down")
	step("failed first fetch")
	fetchErr = nil
	items = []announcement{item("b", 2), item("a", 1)}
	step("existing items are not posted")
	items = []announcement{item("d", 4), item("c", 3), item("b", 2)}
	step("new items, oldest first", "c", "d")
	step("no repeats")
	items = []announcement{item("d", 5)}
	step("same key published again")
	items = []announcement{item("old", 1)}
	step("older item resurfaces")
	items = []announcement{item("e", 6)}
	sendErr = errors.New("no permission")
	step("send fails")
	sendErr = nil
	a = open()
	step("retried after restart", "e")
	a = open()
	step("remembered after restart")
}

func TestAnnouncerFirstReleaseEver(t *testing.T) {
	var items []announcement
	var sent []string
	src := announceSource{"test", func() ([]announcement, error) { return items, nil }}
	a, err := openAnnouncer(t.TempDir()+"/state.json", []announceSource{src}, func(m string) error {
		sent = append(sent, m)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.check()
	items = []announcement{{Key: "v1", Published: time.Unix(1000, 0), Message: "v1"}}
	a.check()
	if !slices.Equal(sent, []string{"v1"}) {
		t.Errorf("sent %v, want [v1]", sent)
	}
}

func TestLoadConfigAnnouncements(t *testing.T) {
	cfg, err := loadConfig("config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if ac := cfg.Announcements; ac.ChannelID != "" || ac.CheckMinutes != 15 || len(ac.sources()) != 7 {
		t.Errorf("unexpected example announcements: %+v", ac)
	}

	path := t.TempDir() + "/config.yaml"
	for yaml, wantErr := range map[string]string{
		"":                                   "",
		"announcements: {channel_id: \"1\"}": "",
		"announcements: {check_minutes: 4}":  "check_minutes",
		"announcements: {github_repos: [GoobyDesk]}":         "github_repos",
		"announcements: {youtube_channel_id: \"@GoobyFRS\"}": "youtube_channel_id",
	} {
		if err := os.WriteFile(path, []byte("token: x\n"+yaml+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := loadConfig(path)
		if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
			t.Errorf("%q: err = %v, want %q", yaml, err, wantErr)
		}
	}
}
