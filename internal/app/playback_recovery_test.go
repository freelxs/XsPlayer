package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freelxs/jstv-player/internal/catvod"
)

func TestLooksExpiredPlayback(t *testing.T) {
	for _, tc := range []struct {
		status int
		msg    string
		want   bool
	}{
		{401, "", true},
		{403, "", true},
		{410, "", true},
		{404, "not found", false},
		{502, "expired or unknown stream", true},
		{200, "token expired", true},
		{200, "播放失败", false},
	} {
		if got := looksExpiredPlayback(tc.status, tc.msg); got != tc.want {
			t.Fatalf("looksExpiredPlayback(%d, %q) = %v, want %v", tc.status, tc.msg, got, tc.want)
		}
	}
}

func TestEpisodeReresolveOnceGuard(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	pl := &playlist{
		generation: p.generation(),
		api:        "fixture",
		flag:       "A",
		eps:        []catvod.Episode{{Name: "示例第1集", ID: "e1"}},
	}
	id := p.eps.add(pl)

	if !p.allowEpisodeReresolve(pl, 0) {
		t.Fatal("first re-resolve should be allowed")
	}
	if p.allowEpisodeReresolve(pl, 0) {
		t.Fatal("second re-resolve of the same episode must be blocked")
	}

	req := httptest.NewRequest(http.MethodGet, p.eps.epURL(id, 0)+"?direct=1&refresh=1", nil)
	rec := httptest.NewRecorder()
	p.serveEpisodes(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("refresh after the guard should not resolve again")
	}
	body, _ := io.ReadAll(rec.Body)
	if !strings.Contains(string(body), "重新解析") && rec.Code != http.StatusTooManyRequests && rec.Code != http.StatusConflict {
		t.Fatalf("guard response = %d %q", rec.Code, body)
	}
}

func TestBuiltinRecoveryPanelActions(t *testing.T) {
	page := builtinPlaylistPage([]builtinItem{{Title: "示例", URL: "http://127.0.0.1:1/ep/x/0"}})
	for _, snippet := range []string{
		`id="recover"`,
		"重试",
		"换线路",
		"外部播放器",
		"refresh=1",
		"player/players",
		"player/open-external",
	} {
		if !strings.Contains(page, snippet) {
			t.Fatalf("builtin recovery page missing %q", snippet)
		}
	}
}

func TestOpenWithPlayerDoesNotChangeSettings(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	before := p.GetSettings().Player
	players := p.AvailableExternalPlayers()
	raw, _ := json.Marshal(players)
	if strings.Contains(string(raw), "http") {
		t.Fatalf("player list leaked a URL: %s", raw)
	}
	err := p.OpenWithPlayer("mpv", "https://evil.example/video.mp4", "示例")
	if err == nil {
		t.Fatal("foreign playback URL was accepted")
	}
	if p.GetSettings().Player != before {
		t.Fatal("opening an external player changed the saved player setting")
	}
}

func TestAvailableExternalPlayersStayOnPlatform(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	for _, item := range p.AvailableExternalPlayers() {
		if item.ID == "" || item.Name == "" {
			t.Fatalf("incomplete player option: %+v", item)
		}
	}
}
