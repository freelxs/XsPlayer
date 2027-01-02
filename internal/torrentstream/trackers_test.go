package torrentstream

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseTrackerListKeepsNonEmptyAnnounceURLs(t *testing.T) {
	raw := strings.Join([]string{
		"",
		"  udp://tracker.example:80/announce  ",
		"# comment",
		"https://tracker.example/announce",
		"not-a-tracker",
		"http://tracker.example/announce",
		"udp://tracker.example:80/announce",
	}, "\n")
	got := ParseTrackerList(raw)
	want := []string{
		"udp://tracker.example:80/announce",
		"https://tracker.example/announce",
		"http://tracker.example/announce",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestTrackerCacheUsesFreshFileWithoutNetwork(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "trackers.txt")
	if err := os.WriteFile(cache, []byte("udp://cached.example:80/announce\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	list := NewTrackerList(TrackerListOptions{
		URL:     "http://127.0.0.1:1/missing",
		Cache:   cache,
		TTL:     time.Hour,
		Timeout: 200 * time.Millisecond,
	})
	got := list.Get()
	if len(got) != 1 || got[0] != "udp://cached.example:80/announce" {
		t.Fatalf("got %v", got)
	}
}

func TestTrackerFetchTimeoutDoesNotBlock(t *testing.T) {
	started := time.Now()
	list := NewTrackerList(TrackerListOptions{
		URL:     "http://127.0.0.1:1/missing",
		Cache:   filepath.Join(t.TempDir(), "trackers.txt"),
		TTL:     time.Hour,
		Timeout: 300 * time.Millisecond,
	})
	got := list.Get()
	if time.Since(started) > 2*time.Second {
		t.Fatalf("timeout blocked for %s", time.Since(started))
	}
	if len(got) != 0 {
		t.Fatalf("expected empty list, got %v", got)
	}
}

func TestTrackerFetchWritesCache(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("udp://live.example:80/announce\nhttps://live.example/announce\n"))
	}))
	defer srv.Close()
	cache := filepath.Join(t.TempDir(), "trackers.txt")
	list := NewTrackerList(TrackerListOptions{
		URL:     srv.URL,
		Cache:   cache,
		TTL:     time.Hour,
		Timeout: 2 * time.Second,
	})
	got := list.Get()
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	body, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "udp://live.example:80/announce") {
		t.Fatalf("cache = %s", body)
	}
}

func TestAppendTrackersToMagnet(t *testing.T) {
	magnet := "magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	got := AppendTrackers(magnet, []string{"udp://tracker.example:80/announce", "https://tracker.example/announce"})
	if !strings.Contains(got, "tr=") {
		t.Fatalf("missing trackers: %s", got)
	}
	if !strings.Contains(got, "xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatalf("lost infohash: %s", got)
	}
}
