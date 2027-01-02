package torrentstream

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent/metainfo"
)

const DefaultTrackerListURL = "https://github.com/XIU2/TrackersListCollection/raw/refs/heads/master/best.txt"

// ParseTrackerList keeps unique announce URLs from a public tracker list.
func ParseTrackerList(raw string) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Host == "" {
			continue
		}
		switch strings.ToLower(u.Scheme) {
		case "udp", "http", "https", "ws", "wss":
		default:
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return out
}

// AppendTrackers adds announce URLs to a magnet without dropping existing ones.
func AppendTrackers(magnet string, trackers []string) string {
	parsed, err := metainfo.ParseMagnetUri(magnet)
	if err != nil {
		return magnet
	}
	seen := map[string]bool{}
	for _, tr := range parsed.Trackers {
		seen[tr] = true
	}
	for _, tr := range trackers {
		tr = strings.TrimSpace(tr)
		if tr == "" || seen[tr] {
			continue
		}
		seen[tr] = true
		parsed.Trackers = append(parsed.Trackers, tr)
	}
	return parsed.String()
}

// TrackerListOptions control fetch, cache, and timeout.
type TrackerListOptions struct {
	URL     string
	Cache   string
	TTL     time.Duration
	Timeout time.Duration
	Client  *http.Client
}

// TrackerList fetches and caches a public tracker list. A slow or offline
// network never blocks playback: Get returns the last cache or an empty list.
type TrackerList struct {
	opts TrackerListOptions

	mu      sync.Mutex
	memory  []string
	fetched time.Time
}

func NewTrackerList(opts TrackerListOptions) *TrackerList {
	if opts.URL == "" {
		opts.URL = DefaultTrackerListURL
	}
	if opts.TTL <= 0 {
		opts.TTL = 12 * time.Hour
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 4 * time.Second
	}
	return &TrackerList{opts: opts}
}

func (t *TrackerList) Get() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.memory) > 0 && time.Since(t.fetched) < t.opts.TTL {
		return append([]string(nil), t.memory...)
	}
	if cached, ok := t.readCache(false); ok {
		t.memory = cached
		t.fetched = time.Now()
		return append([]string(nil), cached...)
	}
	fetched := t.fetch()
	if len(fetched) > 0 {
		t.memory = fetched
		t.fetched = time.Now()
		t.writeCache(fetched)
		return append([]string(nil), fetched...)
	}
	if stale, ok := t.readCache(true); ok {
		t.memory = stale
		return append([]string(nil), stale...)
	}
	return nil
}

func (t *TrackerList) readCache(allowStale bool) ([]string, bool) {
	if t.opts.Cache == "" {
		return nil, false
	}
	info, err := os.Stat(t.opts.Cache)
	if err != nil {
		return nil, false
	}
	if !allowStale && time.Since(info.ModTime()) > t.opts.TTL {
		return nil, false
	}
	body, err := os.ReadFile(t.opts.Cache)
	if err != nil {
		return nil, false
	}
	list := ParseTrackerList(string(body))
	if len(list) == 0 {
		return nil, false
	}
	return list, true
}

func (t *TrackerList) writeCache(list []string) {
	if t.opts.Cache == "" || len(list) == 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(t.opts.Cache), 0o700)
	_ = os.WriteFile(t.opts.Cache, []byte(strings.Join(list, "\n")+"\n"), 0o600)
}

func (t *TrackerList) fetch() []string {
	client := t.opts.Client
	if client == nil {
		client = &http.Client{Timeout: t.opts.Timeout}
	}
	req, err := http.NewRequest(http.MethodGet, t.opts.URL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "XsPlayer-torrentstream")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	return ParseTrackerList(string(body))
}
