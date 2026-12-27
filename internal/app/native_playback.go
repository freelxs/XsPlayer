package app

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/freelxs/jstv-player/internal/catvod"
	"github.com/freelxs/jstv-player/internal/nativeplayer"
)

// NativeStatus is what the directory page shows while desktop playback
// runs in the native libmpv window.
type NativeStatus struct {
	Active bool   `json:"active"`
	VodID  string `json:"vodId,omitempty"`
	Flag   string `json:"flag,omitempty"`
	Title  string `json:"title,omitempty"`
	Index  int    `json:"index"`
	Notice string `json:"notice,omitempty"`
}

type nativeItem struct {
	builtinItem
}

type nativeQueue struct {
	playlistID string
	vodID      string
	flag       string
	items      []nativeItem
	index      int
	skipIntro  int
	skipOutro  int
	progressID string
	lineAt     int
	reresolved bool
	failed     bool
	introDone  bool
	outroDone  bool
	lastErr    string
}

type nativeRuntime struct {
	mu      sync.Mutex
	session *nativeplayer.Session
	queue   *nativeQueue
	notice  string
	stop    chan struct{}
	factory nativeplayer.Factory
	host    nativeplayer.Host
}

func (p *Player) nativeReady() bool {
	if p.webMode.Load() || p.desktop.KeepAwake == nil {
		return false
	}
	if p.native.factory != nil {
		return true
	}
	return nativeplayer.Compiled()
}

func (p *Player) nativeFactory() nativeplayer.Factory {
	if p.native.factory != nil {
		return p.native.factory
	}
	return nativeplayer.DefaultFactory()
}

func (p *Player) nativeHost() nativeplayer.Host {
	if p.native.host != nil {
		return p.native.host
	}
	return nativeplayer.DefaultHost()
}

// NativePlaybackStatus reports whether the native window is playing.
func (p *Player) NativePlaybackStatus() NativeStatus {
	p.native.mu.Lock()
	defer p.native.mu.Unlock()
	st := NativeStatus{Notice: p.native.notice}
	if p.native.session != nil && p.native.session.Active() && p.native.queue != nil {
		st.Active = true
		st.VodID = p.native.queue.vodID
		st.Flag = p.native.queue.flag
		st.Index = p.native.queue.index
		if p.native.queue.index >= 0 && p.native.queue.index < len(p.native.queue.items) {
			st.Title = p.native.queue.items[p.native.queue.index].Title
		}
	}
	return st
}

// NativeJump switches the native window to another episode of the current line.
func (p *Player) NativeJump(index int) error {
	if p.webMode.Load() {
		return errors.New("网页模式请使用浏览器播放")
	}
	p.native.mu.Lock()
	q := p.native.queue
	p.native.mu.Unlock()
	if q == nil {
		return errors.New("当前没有原生播放")
	}
	return p.playNativeIndex(index, false)
}

func (p *Player) prepareNativeQueue(playlistID, vodID, flag string, items []builtinItem, start, skipIntro, skipOutro int, progressID string) {
	copied := make([]nativeItem, len(items))
	for i, item := range items {
		copied[i] = nativeItem{builtinItem: item}
	}
	p.native.mu.Lock()
	p.native.queue = &nativeQueue{
		playlistID: playlistID,
		vodID:      vodID,
		flag:       flag,
		items:      copied,
		index:      start,
		skipIntro:  skipIntro,
		skipOutro:  skipOutro,
		progressID: progressID,
	}
	p.native.notice = ""
	p.native.mu.Unlock()
}

func (p *Player) startPreparedNative() bool {
	if !p.nativeReady() {
		return false
	}
	p.native.mu.Lock()
	q := p.native.queue
	p.native.mu.Unlock()
	if q == nil || len(q.items) == 0 {
		return false
	}
	if err := p.ensureNativeSession(); err != nil {
		p.native.mu.Lock()
		p.native.notice = "无法启动原生播放窗口，已改用内置网页播放器：" + err.Error()
		p.native.mu.Unlock()
		p.log(p.NativePlaybackStatus().Notice)
		return false
	}
	if err := p.playNativeIndex(q.index, true); err != nil {
		p.log("原生播放失败: " + err.Error())
		p.closeNative()
		p.native.mu.Lock()
		p.native.notice = "无法启动原生播放窗口，已改用内置网页播放器：" + err.Error()
		p.native.mu.Unlock()
		return false
	}
	p.closeBuiltinWindow()
	return true
}

func (p *Player) ensureNativeSession() error {
	p.native.mu.Lock()
	if p.native.session != nil && p.native.session.Active() {
		p.native.mu.Unlock()
		return nil
	}
	factory := p.nativeFactory()
	host := p.nativeHost()
	p.native.mu.Unlock()
	session := nativeplayer.NewSession(factory, host)
	p.native.mu.Lock()
	p.native.session = session
	p.native.mu.Unlock()
	return nil
}

func (p *Player) playNativeIndex(index int, resume bool) error {
	p.native.mu.Lock()
	q := p.native.queue
	session := p.native.session
	p.native.mu.Unlock()
	if q == nil || session == nil {
		return errors.New("当前没有原生播放")
	}
	if index < 0 || index >= len(q.items) {
		return errors.New("剧集不存在")
	}
	item := q.items[index]
	url, progressID, position, fallbacks, media, err := p.resolveNativeItem(item)
	if err != nil {
		return err
	}
	p.native.mu.Lock()
	q.index = index
	q.lineAt = 0
	q.reresolved = false
	q.failed = false
	q.introDone = false
	q.outroDone = false
	q.lastErr = ""
	if progressID != "" {
		q.progressID = progressID
	}
	if len(fallbacks) > 0 {
		q.items[index].Fallbacks = fallbacks
	}
	q.items[index].URL = url
	q.items[index].Media = media
	start := time.Duration(0)
	if resume && position > 0 {
		start = time.Duration(position * float64(time.Second))
	} else if item.Position > 0 {
		start = time.Duration(item.Position * float64(time.Second))
	}
	title := item.Title
	p.native.mu.Unlock()

	if err := session.Play(title, url, start); err != nil {
		return err
	}
	p.bindNativeHUD()
	p.setBuiltinAwake(true)
	p.updateNowPlaying(builtinPlayerState{Title: title, Playing: true, HasPrev: index > 0, HasNext: index+1 < len(q.items)})
	p.startNativeMonitor()
	if q.playlistID != "" && index+1 < len(q.items) {
		if pl := p.eps.get(q.playlistID); pl != nil {
			go p.prefetchEpisode(pl, index+1)
		}
	}
	return nil
}

func (p *Player) resolveNativeItem(item nativeItem) (url, progressID string, position float64, fallbacks []string, media string, err error) {
	raw := item.URL
	if strings.Contains(raw, "/ep/") {
		id, n, ok := parseEpPath(mustPath(raw))
		pl := p.eps.get(id)
		if !ok || pl == nil {
			return "", "", 0, nil, "", errors.New("这一集解析失败")
		}
		resolved, st, rerr := p.resolveEpisodeStream(pl, n)
		if rerr != nil {
			if looksExpiredPlayback(0, rerr.Error()) && p.allowEpisodeReresolve(pl, n) {
				p.dropEpisodeCache(pl, n)
				resolved, st, rerr = p.resolveEpisodeStream(pl, n)
			}
			if rerr != nil {
				return "", "", 0, nil, "", rerr
			}
		}
		kind, kerr := catvod.InspectStream(nil, resolved, nil)
		if kerr != nil {
			kind = mediaKind(resolved)
		}
		progressID, position = p.newProgressSession(pl.subID, pl.api, pl.vodID, HistoryEntry{Flag: pl.flag, Index: n, Name: pl.eps[n].Name, ShowName: pl.show, Picture: p.lookupVodPicture(pl.api, pl.vodID)}, pl.generation)
		if st != nil {
			fallbacks = p.proxiedFallbacks(st.Fallbacks)
		}
		return resolved, progressID, position, fallbacks, kind, nil
	}
	return raw, item.ProgressID, item.Position, item.Fallbacks, item.Media, nil
}

func mustPath(raw string) string {
	if i := strings.Index(raw, "/ep/"); i >= 0 {
		path := raw[i:]
		if q := strings.IndexAny(path, "?#"); q >= 0 {
			path = path[:q]
		}
		return path
	}
	return raw
}

func (p *Player) bindNativeHUD() {
	p.native.mu.Lock()
	session := p.native.session
	q := p.native.queue
	p.native.mu.Unlock()
	if session == nil || q == nil {
		return
	}
	speed := ""
	if p.proxy != nil {
		speed = nativeplayer.FormatSpeed(p.proxy.DownloadSpeed())
	}
	title := ""
	if q.index >= 0 && q.index < len(q.items) {
		title = q.items[q.index].Title
	}
	session.SetHUD(nativeplayer.HUD{
		Title:     title,
		Speed:     speed,
		Failed:    q.failed,
		FailMsg:   q.lastErr,
		HasPrev:   q.index > 0,
		HasNext:   q.index+1 < len(q.items),
		LineCount: 1 + len(q.items[max(q.index, 0)].Fallbacks),
		OnPrev:    func() { _ = p.playNativeIndex(q.index-1, false) },
		OnNext:    func() { _ = p.playNativeIndex(q.index+1, false) },
		OnRetry:   func() { _ = p.playNativeIndex(q.index, false) },
		OnSwitch:  func() { p.switchNativeLine() },
		OnExternal: func() {
			p.openNativeExternal()
		},
		OnClose:  func() { p.closeNative() },
		OnToggle: func() { _ = session.PlayPause() },
		OnSeek:   func(pos time.Duration) { _ = session.Seek(pos) },
	})
}

func (p *Player) switchNativeLine() {
	p.native.mu.Lock()
	q := p.native.queue
	session := p.native.session
	p.native.mu.Unlock()
	if q == nil || session == nil || q.index < 0 || q.index >= len(q.items) {
		return
	}
	item := q.items[q.index]
	lines := append([]string{item.URL}, item.Fallbacks...)
	if len(lines) <= 1 {
		return
	}
	next := (q.lineAt + 1) % len(lines)
	snap := session.Snapshot()
	p.native.mu.Lock()
	q.lineAt = next
	q.failed = false
	p.native.mu.Unlock()
	_ = session.Play(item.Title, lines[next], snap.Position)
	p.bindNativeHUD()
}

func (p *Player) openNativeExternal() {
	p.native.mu.Lock()
	q := p.native.queue
	p.native.mu.Unlock()
	if q == nil || q.index < 0 || q.index >= len(q.items) {
		return
	}
	item := q.items[q.index]
	players := p.AvailableExternalPlayers()
	if len(players) == 0 {
		p.log("没有可用的外部播放器")
		return
	}
	_ = p.OpenWithPlayer(players[0].ID, item.URL, item.Title)
}

func (p *Player) startNativeMonitor() {
	p.native.mu.Lock()
	if p.native.stop != nil {
		p.native.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	p.native.stop = stop
	p.native.mu.Unlock()
	go p.monitorNative(stop)
}

func (p *Player) monitorNative(stop <-chan struct{}) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			p.tickNative()
		}
	}
}

func (p *Player) tickNative() {
	p.native.mu.Lock()
	session := p.native.session
	q := p.native.queue
	p.native.mu.Unlock()
	if session == nil || q == nil || !session.Active() {
		return
	}
	snap := session.Snapshot()
	if p.proxy != nil {
		hud := session.HUD()
		hud.Speed = nativeplayer.FormatSpeed(p.proxy.DownloadSpeed())
		session.SetHUD(hud)
	}
	pos := snap.Position.Seconds()
	dur := snap.Duration.Seconds()
	if q.progressID != "" && dur > 0 {
		_ = p.ReportProgress(q.progressID, pos, dur, snap.Paused || snap.EOF)
	}
	if !q.introDone && nativeplayer.ShouldSkipIntro(snap.Position, snap.Duration, q.skipIntro) && snap.Position < 2*time.Second {
		q.introDone = true
		_ = session.Seek(time.Duration(q.skipIntro) * time.Second)
	} else if snap.Position >= 2*time.Second {
		q.introDone = true
	}
	if !q.outroDone && nativeplayer.ShouldSkipOutro(snap.Position, snap.Duration, q.skipOutro) {
		q.outroDone = true
		if q.progressID != "" && dur > 0 {
			_ = p.ReportProgress(q.progressID, pos, dur, true)
		}
		if q.index+1 < len(q.items) {
			_ = p.playNativeIndex(q.index+1, false)
			return
		}
	}
	if snap.EOF && q.index+1 < len(q.items) {
		if q.progressID != "" && dur > 0 {
			_ = p.ReportProgress(q.progressID, pos, dur, true)
		}
		_ = p.playNativeIndex(q.index+1, false)
		return
	}
	if snap.Err != "" && !q.failed {
		p.handleNativeError(snap.Err)
		return
	}
	p.updateNowPlaying(builtinPlayerState{
		Title:    session.HUD().Title,
		Playing:  !snap.Paused && !snap.EOF,
		Position: pos,
		Duration: dur,
		HasPrev:  q.index > 0,
		HasNext:  q.index+1 < len(q.items),
	})
}

func (p *Player) handleNativeError(msg string) {
	p.native.mu.Lock()
	q := p.native.queue
	p.native.mu.Unlock()
	if q == nil {
		return
	}
	if !q.reresolved && looksExpiredPlayback(http.StatusForbidden, msg) && q.playlistID != "" {
		q.reresolved = true
		if pl := p.eps.get(q.playlistID); pl != nil && p.allowEpisodeReresolve(pl, q.index) {
			p.dropEpisodeCache(pl, q.index)
			if err := p.playNativeIndex(q.index, true); err == nil {
				return
			}
		}
	}
	item := q.items[q.index]
	lines := append([]string{item.URL}, item.Fallbacks...)
	if q.lineAt+1 < len(lines) {
		p.switchNativeLine()
		return
	}
	p.native.mu.Lock()
	q.failed = true
	q.lastErr = msg
	if q.lastErr == "" {
		q.lastErr = "播放失败"
	}
	p.native.mu.Unlock()
	p.bindNativeHUD()
}

func (p *Player) closeNative() {
	p.native.mu.Lock()
	session := p.native.session
	stop := p.native.stop
	q := p.native.queue
	p.native.session = nil
	p.native.stop = nil
	p.native.queue = nil
	p.native.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if session != nil {
		if q != nil && q.progressID != "" {
			snap := session.Snapshot()
			if snap.Duration > 0 {
				_ = p.ReportProgress(q.progressID, snap.Position.Seconds(), snap.Duration.Seconds(), true)
			}
		}
		session.Close()
	}
	p.setBuiltinAwake(false)
	p.clearNowPlaying()
}

func (p *Player) nativeMediaCommand(cmd mygo.MediaCommand, pos time.Duration) bool {
	p.native.mu.Lock()
	session := p.native.session
	q := p.native.queue
	active := session != nil && session.Active()
	p.native.mu.Unlock()
	if !active {
		return false
	}
	switch cmd {
	case mygo.MediaPlay:
		_ = session.PlayMedia()
	case mygo.MediaPause:
		_ = session.PauseMedia()
	case mygo.MediaNext:
		if q != nil {
			_ = p.playNativeIndex(q.index+1, false)
		}
	case mygo.MediaPrevious:
		if q != nil {
			_ = p.playNativeIndex(q.index-1, false)
		}
	case mygo.MediaStop:
		p.closeNative()
	case mygo.MediaSeek:
		_ = session.Seek(pos)
	default:
		return false
	}
	return true
}
