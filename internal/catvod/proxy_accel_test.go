package catvod

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func accelPayload(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte((i >> 15) ^ (i >> 7) ^ (i % 251))
	}
	return data
}

func startAccelProxy(t *testing.T) *HeaderProxy {
	t.Helper()
	p := &HeaderProxy{}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	p.SetNetworkAcceleration(true)
	return p
}

func waitUntil(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestStrongETagConcurrentRange(t *testing.T) {
	payload := accelPayload(10*rangeChunk + 197)
	var extra atomic.Int32
	var peak atomic.Int32
	var active atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture-v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("If-Range") != "" {
			extra.Add(1)
			if r.Header.Get("If-Range") != `"fixture-v1"` {
				t.Errorf("chunk request lost strong If-Range: %q", r.Header.Get("If-Range"))
			}
			n := active.Add(1)
			defer active.Add(-1)
			for {
				old := peak.Load()
				if n <= old || peak.CompareAndSwap(old, n) {
					break
				}
			}
		}
		http.ServeContent(w, r, "clip.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer up.Close()
	p := startAccelProxy(t)
	resp, err := http.Get(p.WrapAlways(up.URL+"/clip.bin", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, payload) {
		t.Fatalf("accelerated body mismatch: status=%d len=%d", resp.StatusCode, len(got))
	}
	if extra.Load() < 2 {
		t.Fatalf("expected concurrent range chunks, extra=%d", extra.Load())
	}
	if peak.Load() < 2 || peak.Load() > rangeWorkers {
		t.Fatalf("worker window peak=%d", peak.Load())
	}
}

func TestWeakETagFallsBackToSingleConnection(t *testing.T) {
	payload := accelPayload(4 * rangeChunk)
	var extra atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `W/"weak"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("If-Range") != "" || (r.Header.Get("Range") != "" && r.Header.Get("Range") != "bytes=0-") {
			extra.Add(1)
		}
		http.ServeContent(w, r, "clip.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer up.Close()
	p := startAccelProxy(t)
	resp, err := http.Get(p.WrapAlways(up.URL+"/clip.bin", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(got, payload) {
		t.Fatalf("weak etag fallback corrupted body: %d", len(got))
	}
	if extra.Load() != 0 {
		t.Fatalf("weak etag issued %d extra range requests", extra.Load())
	}
}

func TestUpstreamIgnoringRangeFallsBack(t *testing.T) {
	payload := accelPayload(4 * rangeChunk)
	var extra atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture-v1"`)
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
		if r.Header.Get("Range") != "" {
			extra.Add(1)
		}
		_, _ = w.Write(payload)
	}))
	defer up.Close()
	p := startAccelProxy(t)
	req, _ := http.NewRequest(http.MethodGet, p.WrapAlways(up.URL+"/clip.bin", nil), nil)
	req.Header.Set("Range", "bytes=0-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(got, payload) {
		t.Fatalf("ignored range fallback corrupted body: %d", len(got))
	}
	if extra.Load() != 1 {
		t.Fatalf("ignored range should keep the original request only, extra=%d", extra.Load())
	}
}

func TestMultipartRangeBypassesAccelerator(t *testing.T) {
	payload := accelPayload(4 * rangeChunk)
	var extra atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture-v1"`)
		if strings.Contains(r.Header.Get("Range"), ",") {
			w.Header().Set("Content-Type", "multipart/byteranges; boundary=fixture")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("--fixture\r\nContent-Range: bytes 0-3/" + fmt.Sprint(len(payload)) + "\r\n\r\nAAAA\r\n--fixture--\r\n"))
			return
		}
		if r.Header.Get("If-Range") != "" {
			extra.Add(1)
		}
		http.ServeContent(w, r, "clip.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer up.Close()
	p := startAccelProxy(t)
	req, _ := http.NewRequest(http.MethodGet, p.WrapAlways(up.URL+"/clip.bin", nil), nil)
	req.Header.Set("Range", "bytes=0-3,8-11")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if extra.Load() != 0 {
		t.Fatalf("multipart range launched accelerator chunks: %d", extra.Load())
	}
	if resp.StatusCode != http.StatusPartialContent || !strings.Contains(resp.Header.Get("Content-Type"), "multipart/byteranges") {
		t.Fatalf("multipart status=%d type=%q body=%q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
}

func TestHLSVODPrefetchesTwoSegments(t *testing.T) {
	var hits [4]atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vod.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\na.ts\n#EXTINF:4,\nb.ts\n#EXTINF:4,\nc.ts\n#EXTINF:4,\nd.ts\n#EXT-X-ENDLIST\n")
		case "/a.ts", "/b.ts", "/c.ts", "/d.ts":
			idx := int(r.URL.Path[1] - 'a')
			hits[idx].Add(1)
			_, _ = io.WriteString(w, r.URL.Path)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	p := startAccelProxy(t)
	root := p.WrapAlways(up.URL+"/vod.m3u8", nil)
	resp, err := http.Get(root)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) < 9 {
		t.Fatalf("rewritten playlist: %s", body)
	}
	seg := func(i int) string { return lines[2+i*2] }
	r1, err := http.Get(seg(0))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r1.Body)
	r1.Body.Close()
	if string(got) != "/a.ts" {
		t.Fatalf("first segment %q", got)
	}
	waitUntil(t, 2*time.Second, "prefetch of next two segments", func() bool {
		return hits[1].Load() == 1 && hits[2].Load() == 1
	})
	if hits[3].Load() != 0 {
		t.Fatalf("prefetched beyond two segments: d.ts hits=%d", hits[3].Load())
	}
	r2, err := http.Get(seg(1))
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(r2.Body)
	r2.Body.Close()
	if string(got) != "/b.ts" {
		t.Fatalf("cached segment %q", got)
	}
	if hits[1].Load() != 1 {
		t.Fatalf("prefetch cache missed, b.ts hits=%d", hits[1].Load())
	}
}

func TestLiveHLSBypassesPrefetch(t *testing.T) {
	var second atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\na.ts\n#EXTINF:4,\nb.ts\n")
		case "/a.ts":
			_, _ = io.WriteString(w, "a")
		case "/b.ts":
			second.Add(1)
			_, _ = io.WriteString(w, "b")
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	p := startAccelProxy(t)
	if err := p.GrantLive(up.URL+"/live.m3u8", nil, false); err != nil {
		t.Fatal(err)
	}
	root, err := p.WrapGranted(up.URL+"/live.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(root)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	r1, err := http.Get(lines[2])
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, r1.Body)
	r1.Body.Close()
	time.Sleep(150 * time.Millisecond)
	if second.Load() != 0 {
		t.Fatalf("live playlist prefetched next segment: %d", second.Load())
	}
}

func TestSeekAndResetCancelPrefetch(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vod.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\na.ts\n#EXTINF:4,\nb.ts\n#EXTINF:4,\nc.ts\n#EXTINF:4,\nd.ts\n#EXTINF:4,\ne.ts\n#EXT-X-ENDLIST\n")
		case "/a.ts":
			_, _ = io.WriteString(w, "a")
		case "/b.ts":
			close(started)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(4 * time.Second):
			}
		default:
			_, _ = io.WriteString(w, r.URL.Path)
		}
	}))
	defer up.Close()
	p := startAccelProxy(t)
	root := p.WrapAlways(up.URL+"/vod.m3u8", nil)
	resp, err := http.Get(root)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	r1, err := http.Get(lines[2])
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, r1.Body)
	r1.Body.Close()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("prefetch did not start")
	}
	p.Reset()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Reset did not cancel in-flight prefetch")
	}
}

func TestHLSSeekCancelsStalePrefetch(t *testing.T) {
	var started, canceled, ahead atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vod.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\na.ts\n#EXTINF:4,\nb.ts\n#EXTINF:4,\nc.ts\n#EXTINF:4,\nd.ts\n#EXTINF:4,\ne.ts\n#EXTINF:4,\nf.ts\n#EXT-X-ENDLIST\n")
		case "/c.ts":
			started.Add(1)
			<-r.Context().Done()
			canceled.Add(1)
		case "/e.ts", "/f.ts":
			ahead.Add(1)
			_, _ = io.WriteString(w, r.URL.Path)
		default:
			_, _ = io.WriteString(w, r.URL.Path)
		}
	}))
	defer up.Close()
	p := startAccelProxy(t)
	root := p.WrapAlways(up.URL+"/vod.m3u8", nil)
	resp, err := http.Get(root)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	seg := func(i int) string { return lines[2+i*2] }
	r1, err := http.Get(seg(0))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, r1.Body)
	r1.Body.Close()
	waitUntil(t, 2*time.Second, "pending c.ts prefetch", func() bool { return started.Load() == 1 })
	rSeek, err := http.Get(seg(3))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rSeek.Body)
	rSeek.Body.Close()
	if string(got) != "/d.ts" {
		t.Fatalf("seek target %q", got)
	}
	waitUntil(t, 2*time.Second, "cancel stale prefetch and fetch new window", func() bool {
		return canceled.Load() == 1 && ahead.Load() == 2
	})
}

func TestAuthStatusPassthrough(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusGone, http.StatusTooManyRequests} {
		t.Run(fmt.Sprintf("%d", code), func(t *testing.T) {
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("ETag", `"fixture-v1"`)
				w.Header().Set("X-Fixture", "keep")
				http.Error(w, "upstream-status", code)
			}))
			defer up.Close()
			p := startAccelProxy(t)
			resp, err := http.Get(p.WrapAlways(up.URL+"/clip.bin", nil))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != code {
				t.Fatalf("status=%d want %d", resp.StatusCode, code)
			}
			if !strings.Contains(string(body), "upstream-status") {
				t.Fatalf("rewrote error body: %q", body)
			}
			if hits.Load() != 1 {
				t.Fatalf("accelerator retried status %d: hits=%d", code, hits.Load())
			}
		})
	}
}

func TestClientDisconnectReleasesRangeWorkers(t *testing.T) {
	payload := accelPayload(8 * rangeChunk)
	started := make(chan struct{}, rangeWorkers)
	ended := make(chan struct{}, rangeWorkers)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture-v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("If-Range") != "" {
			started <- struct{}{}
			w.Header().Set("Content-Range", "bytes 0-0/"+fmt.Sprint(len(payload)))
			select {
			case <-r.Context().Done():
				ended <- struct{}{}
			case <-time.After(4 * time.Second):
			}
			return
		}
		http.ServeContent(w, r, "clip.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer up.Close()
	p := startAccelProxy(t)
	before := runtime.NumGoroutine()
	resp, err := http.Get(p.WrapAlways(up.URL+"/clip.bin", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, resp.Body, rangeChunk); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < rangeWorkers; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("range workers did not start")
		}
	}
	resp.Body.Close()
	for i := 0; i < rangeWorkers; i++ {
		select {
		case <-ended:
		case <-time.After(2 * time.Second):
			t.Fatal("range worker outlived client disconnect")
		}
	}
	waitUntil(t, 2*time.Second, "goroutine cleanup", func() bool {
		return runtime.NumGoroutine() <= before+8
	})
}

func TestLiveGrantDisablesRangeAcceleration(t *testing.T) {
	payload := accelPayload(4 * rangeChunk)
	var extra atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture-v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("If-Range") != "" {
			extra.Add(1)
		}
		http.ServeContent(w, r, "clip.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer up.Close()
	p := startAccelProxy(t)
	if err := p.GrantLive(up.URL+"/clip.bin", nil, false); err != nil {
		t.Fatal(err)
	}
	wrapped, err := p.WrapGranted(up.URL+"/clip.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(got, payload) {
		t.Fatal("live body mismatch")
	}
	if extra.Load() != 0 {
		t.Fatalf("live grant used range acceleration: %d", extra.Load())
	}
}

func TestDownloadSpeedTracksUpstreamReads(t *testing.T) {
	var m downloadMeter
	start := time.Unix(100, 0)
	m.add(start, 100)
	m.add(start.Add(400*time.Millisecond), 50)
	if got := m.speed(start.Add(900 * time.Millisecond)); got != 150 {
		t.Fatalf("window speed=%d", got)
	}
	if got := m.speed(start.Add(1500 * time.Millisecond)); got != 0 {
		t.Fatalf("idle speed=%d", got)
	}

	payload := bytes.Repeat([]byte("n"), 64<<10)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer up.Close()
	p := startAccelProxy(t)
	resp, err := http.Get(p.WrapAlways(up.URL+"/clip.bin", nil))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if p.DownloadSpeed() <= 0 {
		t.Fatal("DownloadSpeed did not observe upstream reads")
	}
}

func TestVODPlaylistGuards(t *testing.T) {
	for _, body := range []string{
		"#EXTM3U\na.ts\nb.ts\n",
		"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\na.m3u8\n#EXT-X-ENDLIST\n",
		"#EXTM3U\n#EXT-X-BYTERANGE:100@0\na.ts\n#EXT-X-ENDLIST\n",
		"#EXTM3U\n#EXT-X-I-FRAMES-ONLY\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST\n",
	} {
		if isVODPlaylist([]byte(body)) {
			t.Errorf("unsafe prefetch for %q", body)
		}
	}
	if !isVODPlaylist([]byte("#EXTM3U\n#EXTINF:4,\na.ts\n#EXT-X-ENDLIST\n")) {
		t.Fatal("vod playlist rejected")
	}
}
