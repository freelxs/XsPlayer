package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"strings"

	"github.com/freelxs/jstv-player/internal/externalplayer"
)

// ExternalPlayerOption is one player the recovery panel can launch without
// changing the saved player setting.
type ExternalPlayerOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func looksExpiredPlayback(status int, msg string) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusGone:
		return true
	}
	lower := strings.ToLower(msg)
	for _, hint := range []string{"expired", "过期", "http 401", "http 403", "http 410", "status 401", "status 403", "status 410"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func (p *Player) allowEpisodeReresolve(pl *playlist, n int) bool {
	if pl == nil {
		return false
	}
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.reresolved == nil {
		pl.reresolved = map[int]bool{}
	}
	if pl.reresolved[n] {
		return false
	}
	pl.reresolved[n] = true
	return true
}

func (p *Player) dropEpisodeCache(pl *playlist, n int) {
	if pl == nil {
		return
	}
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.pending != nil {
		delete(pl.pending, n)
	}
}

// AvailableExternalPlayers lists installed players the current platform can
// launch. The built-in player is omitted because recovery is already inside it.
func (p *Player) AvailableExternalPlayers() []ExternalPlayerOption {
	var out []ExternalPlayerOption
	switch runtime.GOOS {
	case "darwin":
		if externalplayer.FindExe("/Applications/IINA.app/Contents/MacOS/iina-cli", "iina") != "" {
			out = append(out, ExternalPlayerOption{ID: "iina", Name: "IINA"})
		}
		if externalplayer.FindSenPlayer() != "" {
			out = append(out, ExternalPlayerOption{ID: "senplayer", Name: "SenPlayer"})
		}
	case "windows":
		if externalplayer.FindPotPlayer() != "" {
			out = append(out, ExternalPlayerOption{ID: "potplayer", Name: "PotPlayer"})
		}
	}
	if externalplayer.FindExe(externalplayer.MpvCandidates()...) != "" {
		out = append(out, ExternalPlayerOption{ID: "mpv", Name: "mpv"})
	}
	if s := p.GetSettings(); s.Player == "custom" && strings.TrimSpace(s.CustomPlayer) != "" {
		out = append(out, ExternalPlayerOption{ID: "custom", Name: "自定义播放器"})
	}
	return out
}

func (p *Player) allowedPlaybackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if p.proxy != nil {
		if base, err := url.Parse(p.proxy.BaseURL()); err == nil && base.Host != "" && u.Host == base.Host {
			return strings.HasPrefix(u.Path, "/p/")
		}
	}
	if p.eps.base != "" {
		if base, err := url.Parse(p.eps.base); err == nil && base.Host != "" && u.Host == base.Host {
			return strings.HasPrefix(u.Path, "/ep/") || strings.HasPrefix(u.Path, "/playlist/")
		}
	}
	return false
}

// OpenWithPlayer launches one already-authorized local playback URL in an
// external player. It does not change the saved player setting.
func (p *Player) OpenWithPlayer(player, media, title string) error {
	if p.webMode.Load() {
		return errors.New("网页模式不能启动本机播放器")
	}
	player = strings.TrimSpace(player)
	if player == "" || player == "builtin" {
		return errors.New("请选择外部播放器")
	}
	if !p.allowedPlaybackURL(media) {
		return errors.New("只能打开当前播放会话里的本地代理地址")
	}
	return p.launch(player, media, title)
}

func (p *Player) servePlayerRecovery(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/player/players":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(p.AvailableExternalPlayers())
		return true
	case "/player/open-external":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return true
		}
		var req struct {
			Player string `json:"player"`
			URL    string `json:"url"`
			Title  string `json:"title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "请求无效", http.StatusBadRequest)
			return true
		}
		if err := p.OpenWithPlayer(req.Player, req.URL, req.Title); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	default:
		return false
	}
}

// WebRefresh re-resolves the current browser episode once.
func (p *Player) WebRefresh(ctx context.Context, id string, index int) (*WebPlayback, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !p.webMode.Load() {
		return nil, errors.New("仅网页模式可用")
	}
	pl := p.eps.get(id)
	if pl == nil || index < 0 || index >= len(pl.eps) {
		return nil, errors.New("没有这一集")
	}
	if !p.allowEpisodeReresolve(pl, index) {
		return nil, errors.New("这一集已经重新解析过")
	}
	p.dropEpisodeCache(pl, index)
	return p.WebAdvance(nil, id, index)
}
