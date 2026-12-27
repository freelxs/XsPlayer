package app

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/freelxs/jstv-player/internal/nativeplayer"
)

type fakeNativeEngine struct {
	mu    sync.Mutex
	opens []string
	snap  nativeplayer.Snapshot
}

func (f *fakeNativeEngine) Open(url string, start time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens = append(f.opens, url)
	f.snap = nativeplayer.Snapshot{State: "playing", Position: start, Duration: 90 * time.Second}
	return nil
}
func (f *fakeNativeEngine) Snapshot() nativeplayer.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}
func (f *fakeNativeEngine) Play() error              { return nil }
func (f *fakeNativeEngine) Pause() error             { return nil }
func (f *fakeNativeEngine) Seek(time.Duration) error { return nil }
func (f *fakeNativeEngine) Close() error             { return nil }

type fakeNativeHost struct{ opens int }

func (h *fakeNativeHost) OpenWindow(string, nativeplayer.Engine, *nativeplayer.HUD) error {
	h.opens++
	return nil
}
func (h *fakeNativeHost) SetTitle(string) {}
func (h *fakeNativeHost) Focus()          {}
func (h *fakeNativeHost) Close()          {}
func (h *fakeNativeHost) Alive() bool     { return h.opens > 0 }

func TestNativePlaybackReusesWindowAndFallsBack(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	p.desktop = DesktopHooks{KeepAwake: func(string, bool) func() { return func() {} }}

	engine := &fakeNativeEngine{}
	host := &fakeNativeHost{}
	created := 0
	p.native.factory = func() (nativeplayer.Engine, error) {
		created++
		return engine, nil
	}
	p.native.host = host

	p.prepareNativeQueue("pl", "vod-1", "线路", []builtinItem{
		{Title: "示例 第1集", URL: "http://127.0.0.1/p/one"},
		{Title: "示例 第2集", URL: "http://127.0.0.1/p/two"},
	}, 0, 0, 0, "")
	if !p.startPreparedNative() {
		t.Fatal("native playback did not start")
	}
	if err := p.NativeJump(1); err != nil {
		t.Fatal(err)
	}
	if created != 1 || host.opens != 1 {
		t.Fatalf("reuse created=%d windows=%d", created, host.opens)
	}
	if len(engine.opens) != 2 || engine.opens[1] != "http://127.0.0.1/p/two" {
		t.Fatalf("opens %#v", engine.opens)
	}
	st := p.NativePlaybackStatus()
	if !st.Active || st.Index != 1 || st.VodID != "vod-1" {
		t.Fatalf("status %+v", st)
	}

	p.closeNative()
	p.native.factory = func() (nativeplayer.Engine, error) {
		return nil, errors.New("missing libmpv")
	}
	p.prepareNativeQueue("", "", "", []builtinItem{{Title: "示例", URL: "http://127.0.0.1/p/one"}}, 0, 0, 0, "")
	if p.startPreparedNative() {
		t.Fatal("missing libmpv should fall back")
	}
	if p.NativePlaybackStatus().Notice == "" {
		t.Fatal("fallback should notify the user")
	}
}

func TestNativePlaybackStaysOffInWebMode(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	p.webMode.Store(true)
	p.desktop = DesktopHooks{KeepAwake: func(string, bool) func() { return func() {} }}
	p.native.factory = func() (nativeplayer.Engine, error) {
		t.Fatal("web mode initialized the native player")
		return nil, errors.New("unexpected")
	}
	if p.nativeReady() {
		t.Fatal("web mode reported native playback ready")
	}
	if _, err := p.PlayEpisodes(t.Context(), "/api", "v", "示例", "线路", nil, 0, ""); err == nil {
		t.Fatal("web PlayEpisodes succeeded")
	}
	if err := p.NativeJump(0); err == nil {
		t.Fatal("web NativeJump succeeded")
	}
	if p.NativePlaybackStatus().Active {
		t.Fatal("web mode reported native playback")
	}
}

func TestNativeProgressAndSkipFromSnapshot(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	id, pos := p.newProgressSession("sub", "/api", "show", HistoryEntry{Flag: "线路", Index: 0, Name: "第1集"}, p.sourceGeneration)
	if id == "" || pos != 0 {
		t.Fatalf("progress session %s %v", id, pos)
	}
	if err := p.ReportProgress(id, 12, 100, false); err != nil {
		t.Fatal(err)
	}
	if !nativeplayer.ShouldSkipIntro(time.Second, 120*time.Second, 20) {
		t.Fatal("intro skip")
	}
	if nativeplayer.ShouldSkipOutro(10*time.Second, 120*time.Second, 20) {
		t.Fatal("outro skip too early")
	}
}
