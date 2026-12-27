package nativeplayer

import (
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeEngine struct {
	mu     sync.Mutex
	opens  []string
	starts []time.Duration
	closed bool
	snap   Snapshot
}

func (f *fakeEngine) Open(url string, start time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens = append(f.opens, url)
	f.starts = append(f.starts, start)
	f.snap = Snapshot{State: "playing", Position: start, Duration: 120 * time.Second}
	return nil
}
func (f *fakeEngine) Snapshot() Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}
func (f *fakeEngine) Play() error  { return nil }
func (f *fakeEngine) Pause() error { return nil }
func (f *fakeEngine) Seek(time.Duration) error {
	return nil
}
func (f *fakeEngine) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

type fakeHost struct {
	opens  int
	titles []string
	alive  bool
	closed int
}

func (h *fakeHost) OpenWindow(title string, _ Engine, _ *HUD) error {
	h.opens++
	h.titles = append(h.titles, title)
	h.alive = true
	return nil
}
func (h *fakeHost) SetTitle(title string) { h.titles = append(h.titles, title) }
func (h *fakeHost) Focus()                {}
func (h *fakeHost) Close()                { h.closed++; h.alive = false }
func (h *fakeHost) Alive() bool           { return h.alive }

func TestSessionReusesEngineAndWindow(t *testing.T) {
	engine := &fakeEngine{}
	created := 0
	host := &fakeHost{}
	session := NewSession(func() (Engine, error) {
		created++
		return engine, nil
	}, host)
	if err := session.Play("示例 第1集", "http://127.0.0.1/p/one", 0); err != nil {
		t.Fatal(err)
	}
	if err := session.Play("示例 第2集", "http://127.0.0.1/p/two", 12*time.Second); err != nil {
		t.Fatal(err)
	}
	if created != 1 {
		t.Fatalf("created %d engines, want 1", created)
	}
	if host.opens != 1 {
		t.Fatalf("opened %d windows, want 1", host.opens)
	}
	if session.OpenCount() != 2 {
		t.Fatalf("open count %d", session.OpenCount())
	}
	if len(engine.opens) != 2 || engine.opens[1] != "http://127.0.0.1/p/two" {
		t.Fatalf("opens %#v", engine.opens)
	}
	if engine.starts[1] != 12*time.Second {
		t.Fatalf("resume %s", engine.starts[1])
	}
	session.Close()
	if !engine.closed || host.closed != 1 {
		t.Fatal("close did not release engine and window")
	}
}

func TestSessionFactoryError(t *testing.T) {
	session := NewSession(func() (Engine, error) {
		return nil, errors.New("missing libmpv")
	}, &fakeHost{})
	if err := session.Play("示例", "http://127.0.0.1/p/one", 0); err == nil {
		t.Fatal("expected factory error")
	}
	if session.Active() {
		t.Fatal("failed session stayed active")
	}
}

func TestSkipAndSpeedHelpers(t *testing.T) {
	if !ShouldSkipIntro(2*time.Second, 120*time.Second, 30) {
		t.Fatal("intro skip missed")
	}
	if ShouldSkipIntro(40*time.Second, 120*time.Second, 30) {
		t.Fatal("intro skip fired after the mark")
	}
	if !ShouldSkipOutro(100*time.Second, 120*time.Second, 25) {
		t.Fatal("outro skip missed")
	}
	if ShouldSkipOutro(10*time.Second, 20*time.Second, 15) {
		t.Fatal("short clip should keep the ending")
	}
	if FormatSpeed(0) != "" || FormatSpeed(512) != "512 B/s" || FormatSpeed(2048) != "2.0 KB/s" {
		t.Fatalf("speed labels: %q %q %q", FormatSpeed(0), FormatSpeed(512), FormatSpeed(2048))
	}
}

func TestStubUnavailable(t *testing.T) {
	if Compiled() {
		engine, err := DefaultFactory()()
		if err == nil {
			_ = engine.Close()
			t.Skip("libmpv is present; stub path is covered by nolibmpv builds")
		}
		return
	}
	if _, err := DefaultFactory()(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("stub factory: %v", err)
	}
}
