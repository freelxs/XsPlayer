package nativeplayer

import (
	"sync"
	"time"
)

// Session reuses one engine and one window while the user switches episodes.
type Session struct {
	mu      sync.Mutex
	factory Factory
	host    Host
	engine  Engine
	hud     HUD
	opens   int
	closed  bool
}

// NewSession binds a factory and window host. Either may be nil in tests that
// only exercise reuse counters through Play.
func NewSession(factory Factory, host Host) *Session {
	return &Session{factory: factory, host: host}
}

// Play opens url on the existing engine, creating the engine and window once.
func (s *Session) Play(title, url string, start time.Duration) error {
	if s == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.closed = false
		s.engine = nil
	}
	if s.engine == nil {
		if s.factory == nil {
			return ErrUnavailable
		}
		engine, err := s.factory()
		if err != nil {
			return err
		}
		s.engine = engine
		if s.host != nil {
			if err := s.host.OpenWindow(title, engine, &s.hud); err != nil {
				_ = engine.Close()
				s.engine = nil
				return err
			}
		}
	} else if s.host != nil {
		if !s.host.Alive() {
			if err := s.host.OpenWindow(title, s.engine, &s.hud); err != nil {
				return err
			}
		} else {
			s.host.SetTitle(title)
			s.host.Focus()
		}
	}
	s.hud.Title = title
	s.opens++
	return s.engine.Open(url, start)
}

// Snapshot returns the current engine snapshot, or a zero value when idle.
func (s *Session) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	engine := s.engine
	s.mu.Unlock()
	if engine == nil {
		return Snapshot{}
	}
	return engine.Snapshot()
}

// PlayPause toggles pause using the latest snapshot.
func (s *Session) PlayPause() error {
	engine := s.engineRef()
	if engine == nil {
		return ErrUnavailable
	}
	if engine.Snapshot().Paused {
		return engine.Play()
	}
	return engine.Pause()
}

func (s *Session) PlayMedia() error {
	engine := s.engineRef()
	if engine == nil {
		return ErrUnavailable
	}
	return engine.Play()
}

func (s *Session) PauseMedia() error {
	engine := s.engineRef()
	if engine == nil {
		return ErrUnavailable
	}
	return engine.Pause()
}

func (s *Session) Seek(pos time.Duration) error {
	engine := s.engineRef()
	if engine == nil {
		return ErrUnavailable
	}
	return engine.Seek(pos)
}

// SetHUD replaces overlay callbacks and labels.
func (s *Session) SetHUD(hud HUD) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.hud = hud
	s.mu.Unlock()
}

// HUD returns a copy of the overlay state.
func (s *Session) HUD() HUD {
	if s == nil {
		return HUD{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hud
}

// OpenCount is how many times Play succeeded in creating or reusing the engine.
func (s *Session) OpenCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opens
}

// Active reports whether an engine is currently held.
func (s *Session) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.engine != nil && !s.closed
}

// Close shuts the engine and window. The session can Play again afterwards.
func (s *Session) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	engine := s.engine
	host := s.host
	s.engine = nil
	s.closed = true
	s.mu.Unlock()
	if engine != nil {
		_ = engine.Close()
	}
	if host != nil {
		host.Close()
	}
}

func (s *Session) engineRef() Engine {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.engine
}
