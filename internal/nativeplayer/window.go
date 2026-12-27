//go:build !nolibmpv

package nativeplayer

import (
	"sync"
	"time"

	player "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type nativeHost struct {
	mu  sync.Mutex
	win *mygo.Window
	hud *HUD
}

// DefaultHost opens a MyGo Content window for native playback.
func DefaultHost() Host { return &nativeHost{} }

func (h *nativeHost) OpenWindow(title string, engine Engine, hud *HUD) error {
	raw, _ := engine.(*mpvEngine)
	var viewPlayer *player.Player
	if raw != nil {
		viewPlayer = raw.raw()
	}
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		h.mu.Lock()
		h.hud = hud
		if h.win != nil {
			h.win.SetTitle(title)
			h.win.Show()
			h.win.Focus()
			h.mu.Unlock()
			return
		}
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:  title,
			Width:  1100,
			Height: 650,
			Content: ui.View(func() {
				h.view(viewPlayer)
			}),
		})
		w.OnClosed(func() {
			h.mu.Lock()
			if h.win == w {
				h.win = nil
			}
			h.mu.Unlock()
			if hud != nil && hud.OnClose != nil {
				hud.OnClose()
			}
		})
		h.win = w
		h.mu.Unlock()
	})
	<-done
	return nil
}

func (h *nativeHost) SetTitle(title string) {
	h.mu.Lock()
	w := h.win
	h.mu.Unlock()
	if w != nil {
		w.SetTitle(title)
	}
}

func (h *nativeHost) Focus() {
	h.mu.Lock()
	w := h.win
	h.mu.Unlock()
	if w != nil {
		w.Show()
		w.Focus()
	}
}

func (h *nativeHost) Close() {
	h.mu.Lock()
	w := h.win
	h.win = nil
	h.mu.Unlock()
	if w != nil {
		w.Close()
	}
}

func (h *nativeHost) Alive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.win != nil
}

func (h *nativeHost) view(p *player.Player) {
	hud := ui.NewSignalFunc(HUD{}, func(a, b HUD) bool { return false })
	pos := ui.NewSignal(0.0)
	ui.Effect(func() {
		h.mu.Lock()
		current := HUD{}
		if h.hud != nil {
			current = *h.hud
		}
		h.mu.Unlock()
		hud.Set(current)
	})
	ui.Box().Style(s.Size(s.Fill), s.Background(s.RGB(0, 0, 0))).Children(func() {
		if p != nil {
			player.View(p).Style(s.Size(s.Fill))
		}
		ui.Overlay(func() {
			ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Padding(12), s.Gap(6),
				s.Background(s.RGBA(0, 0, 0, 0.55))).Children(func() {
				ui.Text(func() string { return hud.Get().Title }).Style(s.TextColor(s.RGB(255, 255, 255)), s.FontSize(14))
				ui.Text(func() string {
					speed := hud.Get().Speed
					if speed == "" {
						return ""
					}
					return "下载 " + speed
				}).Style(s.TextColor(s.RGB(186, 230, 253)), s.FontSize(12))
			})
			ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Padding(12), s.Gap(8),
				s.Background(s.RGBA(0, 0, 0, 0.62))).Children(func() {
				ui.Show(func() bool { return hud.Get().Failed }, func() {
					ui.Text(func() string { return hud.Get().FailMsg }).Style(s.TextColor(s.RGB(254, 202, 202)))
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Button("重试").OnClick(func() {
							if fn := hud.Get().OnRetry; fn != nil {
								fn()
							}
						})
						ui.Button("换线路").OnClick(func() {
							if fn := hud.Get().OnSwitch; fn != nil {
								fn()
							}
						})
						ui.Button("外部播放器").OnClick(func() {
							if fn := hud.Get().OnExternal; fn != nil {
								fn()
							}
						})
					})
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Button("上一集").OnClick(func() {
						if fn := hud.Get().OnPrev; fn != nil {
							fn()
						}
					})
					ui.Button(func() string {
						if p != nil && p.Snapshot().Paused {
							return "播放"
						}
						return "暂停"
					}).OnClick(func() {
						if fn := hud.Get().OnToggle; fn != nil {
							fn()
						}
					})
					ui.Button("下一集").OnClick(func() {
						if fn := hud.Get().OnNext; fn != nil {
							fn()
						}
					})
					ui.Slider(pos, 0, 1).Label("进度").Style(s.Grow(1))
					ui.Button("全屏").OnClick(func() {
						h.mu.Lock()
						w := h.win
						h.mu.Unlock()
						if w != nil {
							w.ToggleFullScreen()
						}
					})
					ui.Button("关闭").OnClick(func() {
						if fn := hud.Get().OnClose; fn != nil {
							fn()
						}
					})
				})
			})
		})
	})
	if p != nil {
		go func() {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for range ticker.C {
				if !h.Alive() {
					return
				}
				snap := p.Snapshot()
				if snap.Duration > 0 {
					pos.Set(snap.Position.Seconds() / snap.Duration.Seconds())
				}
				h.mu.Lock()
				current := HUD{}
				if h.hud != nil {
					current = *h.hud
				}
				h.mu.Unlock()
				hud.Set(current)
			}
		}()
	}
}
