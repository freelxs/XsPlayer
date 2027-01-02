package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/freelxs/jstv-player/internal/catvod"
	"github.com/freelxs/jstv-player/internal/torrentstream"
)

// MagnetSite is a user-saved page that may contain magnet links.
type MagnetSite struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// MagnetPlayResult is returned after a magnet is resolved for playback.
type MagnetPlayResult struct {
	Title    string                   `json:"title"`
	InfoHash string                   `json:"infoHash"`
	Files    []torrentstream.FileInfo `json:"files"`
	Selected int                      `json:"selected"`
	Status   torrentstream.Status     `json:"status"`
	Web      *WebPlayback             `json:"web,omitempty"`
}

func (p *Player) magnetEngine() (*torrentstream.Engine, error) {
	p.magnetMu.Lock()
	defer p.magnetMu.Unlock()
	if p.magnet != nil {
		return p.magnet, nil
	}
	s := p.GetSettings()
	opts := torrentstream.Options{
		DataDir:         torrentstream.CacheDir(p.dir),
		CacheLimitBytes: 4 << 30,
		AppendTrackers:  !s.DisableMagnetTrackers,
		TrackerList: torrentstream.NewTrackerList(torrentstream.TrackerListOptions{
			URL:     magnetTrackerURL(s),
			Cache:   filepath.Join(torrentstream.CacheDir(p.dir), "trackers.txt"),
			TTL:     12 * time.Hour,
			Timeout: 4 * time.Second,
		}),
	}
	engine, err := torrentstream.New(opts)
	if err != nil {
		return nil, err
	}
	p.magnet = engine
	return engine, nil
}

func magnetTrackerURL(s Settings) string {
	if u := strings.TrimSpace(s.MagnetTrackerListURL); u != "" {
		return u
	}
	return torrentstream.DefaultTrackerListURL
}

func (p *Player) closeMagnet() {
	p.magnetMu.Lock()
	engine := p.magnet
	p.magnet = nil
	p.magnetMu.Unlock()
	if engine != nil {
		engine.Close()
	}
}

// PlayMagnet resolves a magnet URI and starts sequential streaming playback.
func (p *Player) PlayMagnet(magnet string, fileIndex int) (*MagnetPlayResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	stream, session, err := p.prepareMagnetPlayback(ctx, magnet, fileIndex)
	if err != nil {
		return nil, err
	}
	result := &MagnetPlayResult{
		Title:    session.Title,
		InfoHash: session.InfoHash,
		Files:    session.Files,
		Selected: session.Selected,
		Status:   p.MagnetStatus(),
	}
	if p.webMode.Load() {
		web, err := p.magnetWebPlayback(stream, session.Title)
		if err != nil {
			return nil, err
		}
		result.Web = web
		return result, nil
	}
	if err := p.Open(stream, session.Title); err != nil {
		return nil, err
	}
	return result, nil
}

func (p *Player) prepareMagnetPlayback(ctx context.Context, magnet string, fileIndex int) (catvod.Stream, *torrentstream.Session, error) {
	if !torrentstream.IsMagnetURI(magnet) {
		return catvod.Stream{}, nil, errors.New("请输入 magnet: 磁力链接")
	}
	engine, err := p.magnetEngine()
	if err != nil {
		return catvod.Stream{}, nil, err
	}
	session, err := engine.StartFile(ctx, magnet, fileIndex)
	if err != nil {
		return catvod.Stream{}, nil, err
	}
	if p.proxy == nil {
		return catvod.Stream{}, nil, errors.New("本地播放代理未启动")
	}
	if err := p.proxy.Grant(session.StreamURL, nil, false); err != nil {
		return catvod.Stream{}, nil, err
	}
	p.log("磁力流: " + session.Title)
	return catvod.Stream{Name: session.Title, URL: session.StreamURL, Direct: true}, session, nil
}

func (p *Player) magnetWebPlayback(stream catvod.Stream, title string) (*WebPlayback, error) {
	if p.proxy == nil {
		return nil, errors.New("本地播放代理未启动")
	}
	q, html, err := p.browserQuality(stream)
	if err != nil {
		return nil, err
	}
	if html {
		return nil, errors.New("磁力流没有返回可播放的媒体")
	}
	return &WebPlayback{Action: "play", Title: title, URL: q.URL, Media: q.Media, Index: 0, Count: 1}, nil
}

// MagnetStatus reports live torrent metadata, peers, and buffer progress.
func (p *Player) MagnetStatus() torrentstream.Status {
	p.magnetMu.Lock()
	engine := p.magnet
	p.magnetMu.Unlock()
	if engine == nil {
		return torrentstream.Status{State: "idle", Selected: -1}
	}
	return engine.Status()
}

// StopMagnet drops the current torrent session and keeps the engine ready.
func (p *Player) StopMagnet() {
	p.magnetMu.Lock()
	engine := p.magnet
	p.magnetMu.Unlock()
	if engine != nil {
		engine.Stop()
	}
}

// ListMagnetSites returns the saved magnet site bookmarks.
func (p *Player) ListMagnetSites() []MagnetSite {
	s := p.GetSettings()
	return append([]MagnetSite(nil), s.MagnetSites...)
}

// AddMagnetSite stores a user-supplied magnet site bookmark.
func (p *Player) AddMagnetSite(name, rawURL string) ([]MagnetSite, error) {
	site, err := normalizeMagnetSite(name, rawURL)
	if err != nil {
		return nil, err
	}
	site.ID = newSubID()
	_, err = p.editSubs(func(s *Settings) error {
		s.MagnetSites = append(s.MagnetSites, site)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p.ListMagnetSites(), nil
}

// UpdateMagnetSite edits a saved magnet site bookmark.
func (p *Player) UpdateMagnetSite(id, name, rawURL string) ([]MagnetSite, error) {
	site, err := normalizeMagnetSite(name, rawURL)
	if err != nil {
		return nil, err
	}
	_, err = p.editSubs(func(s *Settings) error {
		for i := range s.MagnetSites {
			if s.MagnetSites[i].ID == id {
				site.ID = id
				s.MagnetSites[i] = site
				return nil
			}
		}
		return errors.New("找不到该磁力站点")
	})
	if err != nil {
		return nil, err
	}
	return p.ListMagnetSites(), nil
}

// RemoveMagnetSite deletes a saved magnet site bookmark.
func (p *Player) RemoveMagnetSite(id string) ([]MagnetSite, error) {
	_, err := p.editSubs(func(s *Settings) error {
		out := s.MagnetSites[:0]
		found := false
		for _, site := range s.MagnetSites {
			if site.ID == id {
				found = true
				continue
			}
			out = append(out, site)
		}
		if !found {
			return errors.New("找不到该磁力站点")
		}
		s.MagnetSites = append([]MagnetSite(nil), out...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p.ListMagnetSites(), nil
}

// OpenMagnetSite opens a saved site. Desktop uses a standalone window; web
// mode returns the address so the browser can open a new tab.
func (p *Player) OpenMagnetSite(id string) (string, error) {
	var site MagnetSite
	for _, item := range p.ListMagnetSites() {
		if item.ID == id {
			site = item
			break
		}
	}
	if site.URL == "" {
		return "", errors.New("找不到该磁力站点")
	}
	if p.webMode.Load() {
		return site.URL, nil
	}
	p.openMagnetSitePage(site.Name, site.URL)
	return site.URL, nil
}

func normalizeMagnetSite(name, rawURL string) (MagnetSite, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return MagnetSite{}, errors.New("磁力站点需要 http 或 https 地址")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = u.Host
	}
	if len(name) > 40 {
		name = name[:40]
	}
	return MagnetSite{Name: name, URL: u.String()}, nil
}

func magnetSiteURLError(raw string) error {
	_, err := normalizeMagnetSite("", raw)
	return err
}

func formatMagnetStatus(st torrentstream.Status) string {
	switch st.State {
	case "resolving":
		return "正在解析磁力元数据…"
	case "buffering", "streaming":
		return fmt.Sprintf("节点 %d · %.1f MB/s · 已缓冲 %s / %s", st.Peers, float64(st.DownloadBps)/(1<<20), formatBytes(st.BytesComplete), formatBytes(st.BytesTotal))
	case "error":
		if st.Error != "" {
			return st.Error
		}
		return "磁力播放失败"
	default:
		return ""
	}
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	if n < 1<<30 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
}
