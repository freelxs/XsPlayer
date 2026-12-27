//go:build nolibmpv

package nativeplayer

// Compiled reports whether this build includes the libmpv-backed engine.
func Compiled() bool { return false }

// DefaultFactory refuses to load libmpv. Docker and --web builds use this stub.
func DefaultFactory() Factory {
	return func() (Engine, error) {
		return nil, ErrUnavailable
	}
}

// DefaultHost is a no-op host for headless builds.
func DefaultHost() Host { return stubHost{} }

type stubHost struct{}

func (stubHost) OpenWindow(string, Engine, *HUD) error { return ErrUnavailable }
func (stubHost) SetTitle(string)                       {}
func (stubHost) Focus()                                {}
func (stubHost) Close()                                {}
func (stubHost) Alive() bool                           { return false }
