package catvod

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	rangeChunk     = 1 << 20
	rangeDelivery  = 32 << 10
	rangeWorkers   = 6
	rangeMinLength = 2 << 20
	segmentAhead   = 2
	segmentLimit   = 8 << 20
)

// SetNetworkAcceleration toggles VOD range chunking and HLS prefetch.
// Live grants stay unaccelerated even when this is enabled.
func (p *HeaderProxy) SetNetworkAcceleration(enabled bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.networkAccel = enabled
	p.mu.Unlock()
	if !enabled {
		p.cancelAllAccel()
	}
}

// NetworkAcceleration reports whether VOD acceleration is currently enabled.
func (p *HeaderProxy) NetworkAcceleration() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.networkAccel
}

// DownloadSpeed returns upstream read throughput in bytes per second over the
// last second. The value is safe to query from another goroutine.
func (p *HeaderProxy) DownloadSpeed() int64 {
	if p == nil {
		return 0
	}
	return p.meter.speed(time.Now())
}

func (p *HeaderProxy) accelAllowed(resource proxyResource) bool {
	return p != nil && p.NetworkAcceleration() && !resource.Renewable
}

type downloadMeter struct {
	mu      sync.Mutex
	buckets [10]struct{ tick, bytes int64 }
}

func (m *downloadMeter) add(now time.Time, n int) {
	if m == nil || n <= 0 {
		return
	}
	tick := now.UnixMilli() / 100
	m.mu.Lock()
	defer m.mu.Unlock()
	b := &m.buckets[tick%10]
	if b.tick != tick {
		b.tick, b.bytes = tick, 0
	}
	b.bytes += int64(n)
}

func (m *downloadMeter) speed(now time.Time) int64 {
	if m == nil {
		return 0
	}
	tick := now.UnixMilli() / 100
	m.mu.Lock()
	defer m.mu.Unlock()
	var total int64
	for _, b := range m.buckets {
		if tick >= b.tick && tick-b.tick < 10 {
			total += b.bytes
		}
	}
	return total
}

type meteredBody struct {
	io.ReadCloser
	meter *downloadMeter
}

func (b *meteredBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.meter.add(time.Now(), n)
	}
	return n, err
}

type accelSession struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	next    map[string]string
	first   map[string]string
	pending map[string]*segmentPrefetch
	rangeMu sync.Mutex
}

func (p *HeaderProxy) accelSession(id string) *accelSession {
	if p == nil || id == "" {
		return nil
	}
	p.accelMu.Lock()
	defer p.accelMu.Unlock()
	if p.accelSessions == nil {
		p.accelSessions = map[string]*accelSession{}
	}
	if s := p.accelSessions[id]; s != nil {
		return s
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &accelSession{
		ctx:     ctx,
		cancel:  cancel,
		next:    map[string]string{},
		first:   map[string]string{},
		pending: map[string]*segmentPrefetch{},
	}
	p.accelSessions[id] = s
	return s
}

func (p *HeaderProxy) cancelSessionAccel(id string) {
	if p == nil || id == "" {
		return
	}
	p.accelMu.Lock()
	s := p.accelSessions[id]
	delete(p.accelSessions, id)
	p.accelMu.Unlock()
	if s != nil {
		s.close()
	}
}

func (p *HeaderProxy) cancelAllAccel() {
	if p == nil {
		return
	}
	p.accelMu.Lock()
	sessions := p.accelSessions
	p.accelSessions = map[string]*accelSession{}
	p.accelMu.Unlock()
	for _, s := range sessions {
		s.close()
	}
}

func (p *HeaderProxy) cancelOtherAccel(keep string) {
	if p == nil {
		return
	}
	p.accelMu.Lock()
	var stale []*accelSession
	for id, s := range p.accelSessions {
		if id != keep {
			stale = append(stale, s)
			delete(p.accelSessions, id)
		}
	}
	p.accelMu.Unlock()
	for _, s := range stale {
		s.close()
	}
}

func (s *accelSession) close() {
	if s == nil {
		return
	}
	s.cancel()
	s.mu.Lock()
	pending := s.pending
	s.pending = map[string]*segmentPrefetch{}
	s.next = map[string]string{}
	s.first = map[string]string{}
	s.mu.Unlock()
	for _, item := range pending {
		item.cancel()
	}
}

func passthroughStatus(code int) bool {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusGone, http.StatusTooManyRequests:
		return true
	}
	return false
}

func (p *HeaderProxy) mediaHTTPClient(base *http.Client, resource proxyResource, initial *url.URL, dialRewrite func(string) string) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	allowedLoopback := AllowedLoopbackAddr(initial)
	if client.Transport == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if !resource.AllowLAN {
			tr.Proxy = nil
		}
		tr.DialContext = RestrictedDialContext(resource.AllowLAN, allowedLoopback, dialRewrite)
		client.Transport = tr
	} else if baseTr, ok := client.Transport.(*http.Transport); ok {
		tr := baseTr.Clone()
		if !resource.AllowLAN {
			tr.Proxy = nil
		}
		tr.DialContext = RestrictedDialContext(resource.AllowLAN, allowedLoopback, dialRewrite)
		client.Transport = tr
	}
	previousCheck := base.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if previousCheck != nil {
			if err := previousCheck(next, via); err != nil {
				return err
			}
		} else if len(via) >= 10 {
			return http.ErrUseLastResponse
		}
		if !resource.AllowLAN && !sameOrigin(initial, next.URL) && restrictedNetworkURL(next.URL.String()) {
			return errRedirectBlocked
		}
		return nil
	}
	return &client
}

var errRedirectBlocked = errString("redirect to local/LAN address blocked")

type errString string

func (e errString) Error() string { return string(e) }

func applyProxyHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", defaultMediaUserAgent)
	}
	req.Header.Del("Accept-Encoding")
}
