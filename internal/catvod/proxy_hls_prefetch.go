package catvod

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

func isVODPlaylist(raw []byte) bool {
	if !bytes.Contains(raw, []byte("#EXT-X-ENDLIST")) {
		return false
	}
	end := false
	for line := range bytes.Lines(raw) {
		line = bytes.TrimSpace(line)
		switch {
		case bytes.Equal(line, []byte("#EXT-X-ENDLIST")):
			end = true
		case bytes.HasPrefix(line, []byte("#EXT-X-STREAM-INF:")),
			bytes.HasPrefix(line, []byte("#EXT-X-BYTERANGE:")),
			bytes.HasPrefix(line, []byte("#EXT-X-I-FRAMES-ONLY")):
			return false
		}
	}
	return end
}

func playlistSegmentIDs(body []byte) []string {
	var ids []string
	for line := range bytes.Lines(body) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if id := proxyIDFromURL(string(line)); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func proxyIDFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/p/"), "/")
	if len(parts) != 2 || parts[0] == "" {
		return ""
	}
	return parts[0]
}

func (p *HeaderProxy) indexVODPlaylist(resource proxyResource, body []byte) {
	if !p.accelAllowed(resource) || !isVODPlaylist(body) {
		return
	}
	ids := playlistSegmentIDs(body)
	if len(ids) == 0 {
		return
	}
	session := p.accelSession(resource.Session)
	if session == nil {
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	first := ids[0]
	for i, id := range ids {
		session.first[id] = first
		if i+1 < len(ids) {
			session.next[id] = ids[i+1]
		}
	}
}

func (p *HeaderProxy) servePrefetched(w http.ResponseWriter, r *http.Request, id string, resource proxyResource) bool {
	if r.Method != http.MethodGet || !p.accelAllowed(resource) {
		return false
	}
	if rg := r.Header.Get("Range"); rg != "" && rg != "bytes=0-" {
		return false
	}
	session := p.accelSession(resource.Session)
	if session == nil {
		return false
	}
	session.mu.Lock()
	item := session.pending[id]
	if item != nil {
		delete(session.pending, id)
	}
	session.mu.Unlock()
	if item == nil {
		return false
	}
	return item.serve(w, r)
}

func (p *HeaderProxy) schedulePrefetch(resourceID string, resource proxyResource) {
	if !p.accelAllowed(resource) {
		return
	}
	session := p.accelSession(resource.Session)
	if session == nil {
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	first, indexed := session.first[resourceID]
	if !indexed {
		return
	}
	var ahead [segmentAhead]string
	next := session.next[resourceID]
	for i := range ahead {
		if next == "" {
			break
		}
		ahead[i] = next
		next = session.next[next]
	}
	for id, item := range session.pending {
		stale := session.first[id] == first && !containsID(ahead[:], id)
		if stale || item.expired() {
			delete(session.pending, id)
			item.cancel()
		}
	}
	var want []string
	for _, id := range ahead {
		if id == "" || len(session.pending)+len(want) >= segmentAhead {
			break
		}
		if session.pending[id] != nil {
			continue
		}
		want = append(want, id)
	}
	session.mu.Unlock()
	baseClient, _, dialRewrite, _ := p.upstream()
	type readyPrefetch struct {
		id     string
		target proxyResource
	}
	var ready []readyPrefetch
	for _, id := range want {
		if target, ok := p.resource(id); ok {
			ready = append(ready, readyPrefetch{id: id, target: target})
		}
	}
	session.mu.Lock()
	for _, item := range ready {
		if session.pending[item.id] != nil || len(session.pending) >= segmentAhead {
			continue
		}
		ctx, cancel := context.WithTimeout(session.ctx, 30*time.Second)
		prefetch := &segmentPrefetch{ready: make(chan struct{}), cancel: cancel}
		session.pending[item.id] = prefetch
		go p.fetchPrefetch(ctx, baseClient, dialRewrite, item.target, prefetch)
	}
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

type segmentPrefetch struct {
	cancel context.CancelFunc
	ready  chan struct{}

	mu      sync.Mutex
	expires time.Time
	header  http.Header
	status  int
	data    []byte
}

func (r *segmentPrefetch) expired() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.expires.IsZero() && time.Now().After(r.expires)
}

func (r *segmentPrefetch) serve(w http.ResponseWriter, req *http.Request) bool {
	defer r.cancel()
	select {
	case <-req.Context().Done():
		return true
	case <-r.ready:
	}
	r.mu.Lock()
	data := r.data
	header := r.header
	status := r.status
	expired := !r.expires.IsZero() && time.Now().After(r.expires)
	r.data = nil
	r.mu.Unlock()
	if expired || status == 0 || len(data) == 0 {
		return false
	}
	if header != nil {
		copyProxyMediaHeaders(w.Header(), header)
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if w.Header().Get("Content-Length") == "" {
		w.Header().Set("Content-Length", itoa(len(data)))
	}
	w.WriteHeader(status)
	_, _ = w.Write(data)
	return true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func (p *HeaderProxy) fetchPrefetch(ctx context.Context, base *http.Client, dialRewrite func(string) string, resource proxyResource, item *segmentPrefetch) {
	defer item.cancel()
	fail := func() {
		item.mu.Lock()
		item.data = nil
		item.status = 0
		item.expires = time.Now()
		item.mu.Unlock()
		select {
		case <-item.ready:
		default:
			close(item.ready)
		}
	}
	tu, err := url.Parse(resource.URL)
	if err != nil || (tu.Scheme != "http" && tu.Scheme != "https") {
		fail()
		return
	}
	if !resource.AllowLAN && AllowedLoopbackAddr(tu) == "" && restrictedNetworkURL(resource.URL) {
		fail()
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resource.URL, nil)
	if err != nil {
		fail()
		return
	}
	applyProxyHeaders(req, resource.Headers)
	client := p.mediaHTTPClient(base, resource, tu, dialRewrite)
	resp, err := client.Do(req)
	if err != nil {
		fail()
		return
	}
	defer resp.Body.Close()
	resp.Body = &meteredBody{resp.Body, &p.meter}
	if passthroughStatus(resp.StatusCode) || resp.StatusCode != http.StatusOK ||
		resp.ContentLength > segmentLimit || resp.Header.Get("Content-Encoding") != "" {
		fail()
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, segmentLimit+1))
	if err != nil || len(data) == 0 || len(data) > segmentLimit || playlistMagic(data) {
		fail()
		return
	}
	item.mu.Lock()
	item.header = resp.Header.Clone()
	item.status = resp.StatusCode
	item.data = data
	item.expires = time.Now().Add(30 * time.Second)
	item.mu.Unlock()
	select {
	case <-item.ready:
	default:
		close(item.ready)
	}
}
