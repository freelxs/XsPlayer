package app

import (
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/freelxs/jstv-player/internal/torrentstream"
)

const magnetConsolePrefix = "xsplayer-magnet:"

const magnetClickScript = `(() => {
  const magnetOf = (value) => {
    const raw = String(value || '').trim();
    return raw.toLowerCase().startsWith('magnet:') ? raw : '';
  };
  const take = (value) => {
    const magnet = magnetOf(value);
    if (!magnet) return false;
    console.log('xsplayer-magnet:' + magnet);
    location.href = magnet;
    return true;
  };
  document.addEventListener('click', (event) => {
    const link = event.target && event.target.closest && event.target.closest('a[href]');
    if (!link) return;
    if (take(link.getAttribute('href'))) {
      event.preventDefault();
      event.stopPropagation();
    }
  }, true);
  const open = window.open;
  window.open = function(url, ...rest) {
    if (take(url)) return null;
    return open.call(this, url, ...rest);
  };
})()`

func magnetNavigation(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Scheme, "magnet")
}

func magnetFromConsole(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, magnetConsolePrefix) {
		return "", false
	}
	magnet := strings.TrimSpace(strings.TrimPrefix(text, magnetConsolePrefix))
	return magnet, torrentstream.IsMagnetURI(magnet)
}

func (p *Player) openMagnetSitePage(title, pageURL string) {
	if p.webMode.Load() {
		return
	}
	adBlock := !p.GetSettings().DisableAdBlock
	rules := p.activeContentRules()
	mygo.RunOnMain(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:  title,
			Width:  1100,
			Height: 700,
			Page: mygo.PageOptions{
				Untrusted:     true,
				Session:       mygo.NewEphemeralSession(),
				ContentRules:  rules,
				PreloadScript: magnetClickScript,
				ZoomControl:   true,
			},
		})
		page := w.Page()
		page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
			if magnetNavigation(req.URL) {
				go p.playMagnetFromPage(req.URL)
				return nil
			}
			_, external := thirdPartyPageWindowOptions(adBlock, req)
			if external {
				go mygo.Shell.OpenExternal(req.URL)
			}
			return nil
		})
		page.OnConsoleMessage(func(m mygo.ConsoleMessage) {
			if magnet, ok := magnetFromConsole(m.Text); ok {
				go p.playMagnetFromPage(magnet)
			}
		})
		page.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if magnetNavigation(e.URL) {
				e.PreventDefault()
				go p.playMagnetFromPage(e.URL)
			}
		})
		page.OnWillDownload(func(e *mygo.DownloadEvent) {
			e.PreventDefault()
		})
		page.LoadURL(pageURL)
	})
}

func (p *Player) playMagnetFromPage(magnet string) {
	if !torrentstream.IsMagnetURI(magnet) {
		return
	}
	p.magnetMu.Lock()
	if magnet == p.lastPageMagnet && time.Since(p.lastPageMagnetAt) < 2*time.Second {
		p.magnetMu.Unlock()
		return
	}
	p.lastPageMagnet = magnet
	p.lastPageMagnetAt = time.Now()
	p.magnetMu.Unlock()
	if _, err := p.PlayMagnet(magnet, -1); err != nil {
		p.log("磁力页播放失败: " + err.Error())
	}
}
