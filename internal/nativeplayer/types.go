package nativeplayer

import (
	"errors"
	"fmt"
	"time"
)

// ErrUnavailable is returned when this build cannot start a native player.
var ErrUnavailable = errors.New("native player unavailable")

// Snapshot is the playback state the app polls for progress, skip, and media keys.
type Snapshot struct {
	State         string
	Position      time.Duration
	Duration      time.Duration
	Paused        bool
	EOF           bool
	Buffering     bool
	Err           string
	DownloadSpeed int64
}

// Engine is one libmpv (or fake) playback instance.
type Engine interface {
	Open(url string, start time.Duration) error
	Snapshot() Snapshot
	Play() error
	Pause() error
	Seek(pos time.Duration) error
	Close() error
}

// Factory creates an engine. Tests inject a fake; desktop uses libmpv.
type Factory func() (Engine, error)

// Host owns the native playback window.
type Host interface {
	OpenWindow(title string, engine Engine, hud *HUD) error
	SetTitle(title string)
	Focus()
	Close()
	Alive() bool
}

// HUD is the overlay state shown on the native window.
type HUD struct {
	Title      string
	Speed      string
	Failed     bool
	FailMsg    string
	HasPrev    bool
	HasNext    bool
	LineCount  int
	OnPrev     func()
	OnNext     func()
	OnRetry    func()
	OnSwitch   func()
	OnExternal func()
	OnClose    func()
	OnToggle   func()
	OnSeek     func(time.Duration)
}

// FormatSpeed renders HeaderProxy download throughput for the HUD.
func FormatSpeed(bps int64) string {
	if bps <= 0 {
		return ""
	}
	if bps < 1024 {
		return fmt.Sprintf("%d B/s", bps)
	}
	if bps < 1024*1024 {
		return fmt.Sprintf("%.1f KB/s", float64(bps)/1024)
	}
	return fmt.Sprintf("%.1f MB/s", float64(bps)/(1024*1024))
}

// ShouldSkipIntro reports whether playback should jump past the opening.
func ShouldSkipIntro(position, duration time.Duration, skipSeconds int) bool {
	if skipSeconds <= 0 || duration <= 0 {
		return false
	}
	skip := time.Duration(skipSeconds) * time.Second
	return position < skip && skip < duration-3*time.Second
}

// ShouldSkipOutro reports whether remaining time is inside the ending skip.
func ShouldSkipOutro(position, duration time.Duration, skipSeconds int) bool {
	if skipSeconds <= 0 || duration <= 0 {
		return false
	}
	skip := time.Duration(skipSeconds) * time.Second
	if duration <= skip+10*time.Second {
		return false
	}
	return duration-position <= skip
}
