//go:build !nolibmpv

package nativeplayer

import (
	"time"

	player "github.com/arixbit/mygo-player"
)

// Compiled reports whether this build includes the libmpv-backed engine.
func Compiled() bool { return true }

type mpvEngine struct {
	p *player.Player
}

// DefaultFactory loads libmpv and creates a player. It does not open a window.
func DefaultFactory() Factory {
	return func() (Engine, error) {
		p, err := player.New(player.Options{
			OnEndFile: nil,
		})
		if err != nil {
			return nil, err
		}
		return &mpvEngine{p: p}, nil
	}
}

func (e *mpvEngine) Open(url string, start time.Duration) error {
	return e.p.Open(url, player.OpenOptions{
		StartTime:           start,
		NetworkAcceleration: false,
	})
}

func (e *mpvEngine) Snapshot() Snapshot {
	s := e.p.Snapshot()
	errText := ""
	if s.Err != nil {
		errText = s.Err.Error()
	}
	return Snapshot{
		State:         stateName(s),
		Position:      s.Position,
		Duration:      s.Duration,
		Paused:        s.Paused,
		EOF:           s.EOF,
		Buffering:     s.Buffering,
		Err:           errText,
		DownloadSpeed: s.DownloadSpeed,
	}
}

func (e *mpvEngine) Play() error  { return e.p.Play() }
func (e *mpvEngine) Pause() error { return e.p.Pause() }
func (e *mpvEngine) Seek(pos time.Duration) error {
	return e.p.Seek(pos)
}
func (e *mpvEngine) Close() error { return e.p.Close() }

func (e *mpvEngine) raw() *player.Player { return e.p }

func stateName(s player.Snapshot) string {
	switch {
	case s.Err != nil:
		return "error"
	case s.EOF:
		return "ended"
	case s.Buffering:
		return "buffering"
	case s.Paused:
		return "paused"
	default:
		return "playing"
	}
}
