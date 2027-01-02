package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

func TestMagnetSiteBookmarksRoundTrip(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	sites, err := p.AddMagnetSite("示例站", "https://example.com/library")
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 1 || sites[0].Name != "示例站" {
		t.Fatalf("%+v", sites)
	}
	if _, err := p.AddMagnetSite("坏地址", "javascript:alert(1)"); err == nil {
		t.Fatal("accepted a non-http site")
	}
	sites, err = p.UpdateMagnetSite(sites[0].ID, "示例站 2", "https://example.org/")
	if err != nil {
		t.Fatal(err)
	}
	if sites[0].URL != "https://example.org/" {
		t.Fatalf("%+v", sites)
	}
	sites, err = p.RemoveMagnetSite(sites[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 0 {
		t.Fatalf("%+v", sites)
	}
}

func TestSaveSettingsKeepsMagnetSites(t *testing.T) {
	p := newPlayer(t.TempDir())
	defer p.StopSource()
	if _, err := p.AddMagnetSite("示例站", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	s := p.GetSettings()
	s.MagnetSites = nil
	s.DisableMagnetTrackers = true
	s.MagnetTrackerListURL = "https://example.com/trackers.txt"
	if err := p.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	got := p.GetSettings()
	if len(got.MagnetSites) != 1 {
		t.Fatalf("magnet sites lost: %+v", got.MagnetSites)
	}
	if !got.DisableMagnetTrackers || got.MagnetTrackerListURL != "https://example.com/trackers.txt" {
		t.Fatalf("%+v", got)
	}
}

func TestMagnetNavigationAndSiteURL(t *testing.T) {
	if !magnetNavigation("magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb") {
		t.Fatal("magnet uri")
	}
	if magnetNavigation("https://example.com/") {
		t.Fatal("http is not magnet")
	}
	if magnet, ok := magnetFromConsole("xsplayer-magnet:magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); !ok || magnet == "" {
		t.Fatal("console magnet")
	}
	if _, ok := magnetFromConsole("hello"); ok {
		t.Fatal("plain console text is not a magnet")
	}
	if err := magnetSiteURLError("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareMagnetPlaybackLoopbackRange(t *testing.T) {
	payload := make([]byte, 96<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	copy(payload[:8], []byte("XSPMAG01"))
	seedDir := t.TempDir()
	name := "clip.mp4"
	if err := os.WriteFile(filepath.Join(seedDir, name), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{Name: name, PieceLength: 16 << 10, Length: int64(len(payload))}
	if err := info.GeneratePieces(func(metainfo.FileInfo) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(payload)), nil
	}); err != nil {
		t.Fatal(err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = seedDir
	cfg.Seed = true
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableIPv6 = true
	cfg.ListenPort = 0
	cfg.NoDefaultPortForwarding = true
	cfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{ClientBaseDir: seedDir, DisableMmap: true})
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	tor, _, err := seeder.AddTorrentSpec(torrent.TorrentSpecFromMetaInfo(&mi))
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	tor.DownloadAll()

	p := newPlayer(t.TempDir())
	defer p.StopSource()
	s := p.GetSettings()
	s.DisableMagnetTrackers = true
	if err := p.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	done := make(chan error, 1)
	var streamURL string
	go func() {
		st, _, prepErr := p.prepareMagnetPlayback(ctx, mi.Magnet(nil, nil).String(), -1)
		streamURL = st.URL
		done <- prepErr
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		p.magnetMu.Lock()
		engine := p.magnet
		p.magnetMu.Unlock()
		if engine != nil {
			engine.AddClientPeer(seeder)
			if engine.Status().InfoHash != "" {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wrapped, err := p.proxy.WrapGranted(streamURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, wrapped, nil)
	req.Header.Set("Range", "bytes=0-1023")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !bytes.Equal(body[:8], []byte("XSPMAG01")) {
		t.Fatalf("body %q", body[:8])
	}
}
