package torrentstream

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

func TestMagnetLoopbackRangeAndCleanup(t *testing.T) {
	payload := make([]byte, 256<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	copy(payload[:8], []byte("XSPTEST1"))

	seedDir := t.TempDir()
	name := "clip.mp4"
	if err := os.WriteFile(filepath.Join(seedDir, name), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	mi := mustMetaInfo(t, seedDir, name, payload)
	magnet := mi.Magnet(nil, nil).String()

	seeder := startSeeder(t, seedDir, mi)
	defer seeder.Close()

	before := runtime.NumGoroutine()
	engine, err := New(Options{
		DataDir:         t.TempDir(),
		CacheLimitBytes: 8 << 20,
		DisableDHT:      true,
		DisableTrackers: true,
		MetadataTimeout: 15 * time.Second,
		AllowUpload:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	var session *Session
	go func() {
		var startErr error
		session, startErr = engine.Start(ctx, magnet)
		done <- startErr
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		engine.AddClientPeer(seeder)
		if engine.Status().InfoHash != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := <-done; err != nil {
		engine.Close()
		t.Fatal(err)
	}

	if session.StreamURL == "" {
		t.Fatal("missing stream url")
	}
	if len(session.Files) == 0 {
		t.Fatal("expected files after metadata")
	}

	head, err := http.Head(session.StreamURL)
	if err != nil {
		engine.Close()
		t.Fatal(err)
	}
	head.Body.Close()
	if head.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status %d", head.StatusCode)
	}
	if head.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges = %q", head.Header.Get("Accept-Ranges"))
	}

	got := mustRange(t, session.StreamURL, "bytes=0-1048575")
	if len(got) == 0 {
		t.Fatal("empty head range")
	}
	if !bytes.Equal(got[:8], []byte("XSPTEST1")) {
		t.Fatalf("head bytes %q", got[:8])
	}

	mid := mustRange(t, session.StreamURL, "bytes=120000-120031")
	if !bytes.Equal(mid, payload[120000:120032]) {
		t.Fatal("mid range mismatch")
	}
	tailStart := len(payload) - 32
	tail := mustRange(t, session.StreamURL, fmt.Sprintf("bytes=%d-%d", tailStart, len(payload)-1))
	if !bytes.Equal(tail, payload[tailStart:]) {
		t.Fatal("tail range mismatch")
	}

	status := engine.Status()
	if status.State == "" {
		t.Fatal("missing status")
	}

	engine.Stop()
	engine.Close()

	leakDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(leakDeadline) {
		if runtime.NumGoroutine() <= before+8 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("goroutines leaked: before=%d after=%d", before, runtime.NumGoroutine())
}

func TestStartRejectsInvalidMagnet(t *testing.T) {
	engine, err := New(Options{DataDir: t.TempDir(), DisableDHT: true, DisableTrackers: true})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if _, err := engine.Start(context.Background(), "https://example.com/file.mp4"); err == nil {
		t.Fatal("expected invalid magnet error")
	}
}

func mustRange(t *testing.T, rawURL, rng string) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", rng)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && !(rng == "bytes=0-1048575" && resp.StatusCode == http.StatusOK) {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		t.Fatalf("range %s status %d body %s", rng, resp.StatusCode, body)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func mustMetaInfo(t *testing.T, dir, name string, payload []byte) metainfo.MetaInfo {
	t.Helper()
	info := metainfo.Info{
		Name:        name,
		PieceLength: 16 << 10,
		Length:      int64(len(payload)),
	}
	if err := info.GeneratePieces(func(metainfo.FileInfo) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(payload)), nil
	}); err != nil {
		t.Fatal(err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	return metainfo.MetaInfo{InfoBytes: infoBytes}
}

func startSeeder(t *testing.T, dataDir string, mi metainfo.MetaInfo) *torrent.Client {
	t.Helper()
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.Seed = true
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableIPv6 = true
	cfg.ListenPort = 0
	cfg.NoDefaultPortForwarding = true
	cfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: dataDir,
		DisableMmap:   true,
	})
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tor, _, err := cl.AddTorrentSpec(torrent.TorrentSpecFromMetaInfo(&mi))
	if err != nil {
		cl.Close()
		t.Fatal(err)
	}
	select {
	case <-tor.GotInfo():
	case <-time.After(5 * time.Second):
		cl.Close()
		t.Fatal("seeder metadata timeout")
	}
	tor.DownloadAll()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if tor.BytesCompleted() >= tor.Length() {
			return cl
		}
		time.Sleep(20 * time.Millisecond)
	}
	cl.Close()
	t.Fatal("seeder did not complete")
	return nil
}
