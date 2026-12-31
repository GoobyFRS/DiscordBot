package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Variables so tests can point them at a local httptest server.
var (
	githubBaseURL       = "https://api.github.com/repos/"
	youtubeFeedURL      = "https://www.youtube.com/feeds/videos.xml?playlist_id="
	minecraftVersionURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"
)

var (
	repoPattern           = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	youtubeChannelPattern = regexp.MustCompile(`^UC[\w-]{22}$`)
	versionPattern        = regexp.MustCompile(`v?\d+(\.\d+)+.*$`)
)

const (
	defaultCheckMinutes = 15
	// minCheckMinutes keeps polling polite; GitHub allows 60 requests an hour without a token.
	minCheckMinutes = 5
	maxSeen         = 50
)

// AnnounceConfig is the announcements section of the config. An empty ChannelID turns it off.
type AnnounceConfig struct {
	ChannelID        string   `yaml:"channel_id"`
	CheckMinutes     int      `yaml:"check_minutes"`
	GitHubRepos      []string `yaml:"github_repos"`
	YouTubeChannelID string   `yaml:"youtube_channel_id"`
	MinecraftJava    bool     `yaml:"minecraft_java"`
}

func (c AnnounceConfig) validate() error {
	if c.CheckMinutes < minCheckMinutes {
		return fmt.Errorf("check_minutes must be at least %d", minCheckMinutes)
	}
	for _, repo := range c.GitHubRepos {
		if !repoPattern.MatchString(repo) {
			return fmt.Errorf("github_repos: %q must look like owner/name", repo)
		}
	}
	if c.YouTubeChannelID != "" && !youtubeChannelPattern.MatchString(c.YouTubeChannelID) {
		return errors.New("youtube_channel_id must be the ID starting with UC, not a handle or URL")
	}
	return nil
}

// announcement is one item a source has published.
type announcement struct {
	Key       string // unique within its source
	Published time.Time
	Message   string
}

// announceSource is one thing to watch. Name is its key in the state file.
type announceSource struct {
	Name  string
	Fetch func() ([]announcement, error)
}

// sources lists what the config asks to watch. Add new kinds of source here.
func (c AnnounceConfig) sources() []announceSource {
	var list []announceSource
	for _, repo := range c.GitHubRepos {
		list = append(list, announceSource{"github:" + repo, func() ([]announcement, error) { return latestRelease(repo) }})
	}
	if id := c.YouTubeChannelID; id != "" {
		list = append(list, announceSource{"youtube:" + id, func() ([]announcement, error) { return youtubeVideos(id) }})
	}
	if c.MinecraftJava {
		list = append(list, announceSource{"minecraft-java", latestMinecraft})
	}
	return list
}

// latestRelease returns a repo's latest stable release, or nothing if it has none.
// GitHub's "latest" already skips drafts and prereleases.
func latestRelease(repo string) ([]announcement, error) {
	var release struct {
		Tag       string    `json:"tag_name"`
		URL       string    `json:"html_url"`
		Published time.Time `json:"published_at"`
	}
	err := getJSON(githubBaseURL+repo+"/releases/latest", &release)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if release.Tag == "" {
		return nil, errors.New("release has no tag")
	}
	version, url := release.Tag, release.URL
	// MeshCore releases each version once per component (repeater-v1.2.3,
	// companion-v1.2.3). Keying on the version alone gives one post for all of them.
	if v := versionPattern.FindString(release.Tag); v != "" && v != release.Tag {
		version, url = v, "https://github.com/"+repo+"/releases"
	}
	return []announcement{{
		Key:       version,
		Published: release.Published,
		Message:   fmt.Sprintf("**New release: %s %s**\n%s", repo, version, url),
	}}, nil
}

// youtubeVideos returns a channel's recent full videos. It reads the playlist YouTube
// keeps for each channel's Videos tab (UULF instead of UC), which leaves out Shorts
// and livestreams. YouTube doesn't document that playlist.
func youtubeVideos(channelID string) ([]announcement, error) {
	var feed struct {
		Entries []struct {
			ID    string `xml:"id"`
			Title string `xml:"title"`
			Link  struct {
				URL string `xml:"href,attr"`
			} `xml:"link"`
			Published time.Time `xml:"published"`
		} `xml:"entry"`
	}
	err := fetch(youtubeFeedURL+"UULF"+strings.TrimPrefix(channelID, "UC"), func(r io.Reader) error { return xml.NewDecoder(r).Decode(&feed) })
	if err != nil {
		return nil, err
	}
	var items []announcement
	for _, e := range feed.Entries {
		items = append(items, announcement{
			Key:       e.ID,
			Published: e.Published,
			Message:   fmt.Sprintf("**New video: %s**\n%s", e.Title, e.Link.URL),
		})
	}
	return items, nil
}

func latestMinecraft() ([]announcement, error) {
	var manifest struct {
		Latest struct {
			Release string `json:"release"`
		} `json:"latest"`
		Versions []struct {
			ID       string    `json:"id"`
			Released time.Time `json:"releaseTime"`
		} `json:"versions"`
	}
	if err := getJSON(minecraftVersionURL, &manifest); err != nil {
		return nil, err
	}
	for _, v := range manifest.Versions {
		if v.ID == manifest.Latest.Release {
			return []announcement{{
				Key:       v.ID,
				Published: v.Released,
				Message:   fmt.Sprintf("**New release: Minecraft Java Edition %s**", v.ID),
			}}, nil
		}
	}
	return nil, errors.New("latest release missing from version list")
}

// sourceState records what has been announced for one source.
type sourceState struct {
	Newest time.Time `json:"newest"`
	Seen   []string  `json:"seen"`
}

func (st *sourceState) record(a announcement) {
	if a.Published.After(st.Newest) {
		st.Newest = a.Published
	}
	st.Seen = append(st.Seen, a.Key)
	if len(st.Seen) > maxSeen {
		st.Seen = st.Seen[len(st.Seen)-maxSeen:]
	}
}

// announcer checks its sources and sends a message for each new item.
type announcer struct {
	path    string
	sources []announceSource
	send    func(message string) error
	state   map[string]*sourceState
}

// openAnnouncer loads saved state from path; a missing file is fine.
func openAnnouncer(path string, sources []announceSource, send func(string) error) (*announcer, error) {
	a := &announcer{path: path, sources: sources, send: send, state: map[string]*sourceState{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &a.state); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return a, nil
}

// run checks right away and then once per interval, forever.
func (a *announcer) run(interval time.Duration) {
	for {
		a.check()
		time.Sleep(interval)
	}
}

// check polls every source once. A failing source is logged and tried again next time.
func (a *announcer) check() {
	for _, src := range a.sources {
		items, err := src.Fetch()
		if err != nil {
			log.Printf("announce %s: %v", src.Name, err)
			continue
		}
		slices.SortFunc(items, func(x, y announcement) int { return x.Published.Compare(y.Published) })

		st := a.state[src.Name]
		if st == nil {
			// First check of this source: note what already exists without posting it.
			st = &sourceState{}
			a.state[src.Name] = st
			if len(items) > 0 {
				st.record(items[len(items)-1])
			} else {
				log.Printf("announce %s: nothing published yet; check the name if that's wrong", src.Name)
			}
			a.save()
			continue
		}
		for _, item := range items {
			// Older items can resurface when a newer one is deleted, so check the date too.
			if !item.Published.After(st.Newest) || slices.Contains(st.Seen, item.Key) {
				continue
			}
			if err := a.send(item.Message); err != nil {
				log.Printf("announce %s: sending %s: %v", src.Name, item.Key, err)
				break // not recorded, so it is retried next time
			}
			st.record(item)
			a.save()
		}
	}
}

func (a *announcer) save() {
	if err := saveJSON(a.path, a.state); err != nil {
		log.Printf("saving announcements: %v", err)
	}
}
