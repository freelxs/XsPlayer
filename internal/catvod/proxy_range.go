package catvod

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

func canAccelerateRange(req *http.Request, resp *http.Response) bool {
	if req == nil || resp == nil || req.Method != http.MethodGet {
		return false
	}
	if resp.ContentLength < rangeMinLength {
		return false
	}
	if resp.Header.Get("Content-Encoding") != "" || isHLSResponse(resp) {
		return false
	}
	if strings.Contains(req.Header.Get("Range"), ",") {
		return false
	}
	if !hasStrongETag(resp.Header) {
		return false
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		var start, end, total int64
		return parseContentRange(resp.Header.Get("Content-Range"), &start, &end, &total) && end-start+1 == resp.ContentLength
	case http.StatusOK:
		return req.Header.Get("Range") == "" && strings.EqualFold(resp.Header.Get("Accept-Ranges"), "bytes")
	default:
		return false
	}
}

func hasStrongETag(h http.Header) bool {
	tags := h.Values("ETag")
	if len(tags) != 1 {
		return false
	}
	tag := tags[0]
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' || strings.HasPrefix(tag, "W/") {
		return false
	}
	for i := 1; i < len(tag)-1; i++ {
		if tag[i] <= ' ' || tag[i] == '"' || tag[i] == 0x7f {
			return false
		}
	}
	return true
}

func parseContentRange(value string, start, end, total *int64) bool {
	_, err := fmt.Sscanf(value, "bytes %d-%d/%d", start, end, total)
	return err == nil && *start >= 0 && *end >= *start && *total > *end &&
		value == fmt.Sprintf("bytes %d-%d/%d", *start, *end, *total)
}

func isHLSResponse(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "mpegurl") {
		return true
	}
	if resp.Request != nil && resp.Request.URL != nil {
		path := strings.ToLower(resp.Request.URL.Path)
		return strings.HasSuffix(path, ".m3u8") || strings.HasSuffix(path, ".m3u")
	}
	return false
}

func copyProxyMediaHeaders(dst, src http.Header) {
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := src.Get(k); v != "" {
			dst.Set(k, v)
		}
	}
}

// serveAcceleratedRange writes the current response with concurrent 1 MiB
// follow-up chunks. It returns false when the caller should keep the original
// single-connection copy path and no bytes have been written yet.
func (p *HeaderProxy) serveAcceleratedRange(w http.ResponseWriter, req *http.Request, resp *http.Response, body io.Reader, resource proxyResource, client *http.Client, target string, headers map[string]string) bool {
	if !canAccelerateRange(req, resp) {
		return false
	}
	session := p.accelSession(resource.Session)
	if session == nil || !session.rangeMu.TryLock() {
		return false
	}
	defer session.rangeMu.Unlock()

	start, end, total := int64(0), resp.ContentLength-1, resp.ContentLength
	if resp.StatusCode == http.StatusPartialContent {
		if !parseContentRange(resp.Header.Get("Content-Range"), &start, &end, &total) {
			return false
		}
	}

	copyProxyMediaHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	first := int64(rangeChunk)
	if remain := end - start + 1; remain < first {
		first = remain
	}
	if _, err := io.CopyN(w, body, first); err != nil {
		return true
	}
	if start+first > end {
		return true
	}

	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(session.ctx, cancel)
	defer stop()
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()

	type chunk struct {
		start int64
		data  []byte
		ready chan int
	}
	offset := start + first
	startRead := func(slot *chunk) {
		slot.start = offset
		slot.data = slot.data[:min(int64(rangeChunk), end-offset+1)]
		offset += int64(len(slot.data))
		ready := make(chan int, (len(slot.data)+rangeDelivery-1)/rangeDelivery+1)
		slot.ready = ready
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer close(ready)
			if !p.fetchRangeChunk(ctx, client, target, headers, resp, slot.start, slot.data, total, ready) {
				ready <- 0
			}
		}()
	}

	var window [rangeWorkers]chunk
	for i := range window {
		if offset > end {
			break
		}
		window[i].data = make([]byte, min(int64(rangeChunk), end-offset+1))
		startRead(&window[i])
	}
	deliveredParallel := false
	for i := 0; ; i = (i + 1) % len(window) {
		slot := &window[i]
		if slot.ready == nil {
			return true
		}
		pos := 0
	readChunk:
		for {
			select {
			case upto, open := <-slot.ready:
				if !open {
					break readChunk
				}
				if upto == 0 {
					cancel()
					workers.Wait()
					if !deliveredParallel && pos == 0 && slot.start == start+first {
						_, _ = io.Copy(w, body)
					} else {
						p.resumeRange(w, req, client, target, headers, resp, slot.start+int64(pos), end, total)
					}
					return true
				}
				if !deliveredParallel {
					if closer, ok := body.(io.Closer); ok {
						_ = closer.Close()
					} else {
						_ = resp.Body.Close()
					}
					deliveredParallel = true
				}
				if _, err := w.Write(slot.data[pos:upto]); err != nil {
					return true
				}
				pos = upto
			case <-ctx.Done():
				return true
			}
		}
		if slot.start+int64(len(slot.data)) > end {
			return true
		}
		if offset <= end {
			startRead(slot)
		}
	}
}

func rangeRequest(ctx context.Context, target string, headers map[string]string, original *http.Response, start, end int64) *http.Request {
	part, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	applyProxyHeaders(part, headers)
	part.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	part.Header.Set("If-Range", original.Header.Get("ETag"))
	return part
}

func validRange(resp, original *http.Response, start, end, total int64) bool {
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Encoding") != "" ||
		!hasStrongETag(resp.Header) || resp.Header.Get("ETag") != original.Header.Get("ETag") ||
		resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, end, total) ||
		(resp.ContentLength >= 0 && resp.ContentLength != end-start+1) {
		return false
	}
	modified := original.Header.Get("Last-Modified")
	return modified == "" || resp.Header.Get("Last-Modified") == modified
}

func (p *HeaderProxy) fetchRangeChunk(parent context.Context, client *http.Client, target string, headers map[string]string, original *http.Response, start int64, buf []byte, total int64, ready chan<- int) bool {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	end := start + int64(len(buf)) - 1
	pos := 0
	resp, err := client.Do(rangeRequest(ctx, target, headers, original, start, end))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	resp.Body = &meteredBody{resp.Body, &p.meter}
	if !validRange(resp, original, start, end, total) {
		return false
	}
	for pos < len(buf) {
		next := min(len(buf), pos+rangeDelivery)
		_, err = io.ReadFull(resp.Body, buf[pos:next])
		if err != nil {
			return false
		}
		pos = next
		select {
		case ready <- pos:
		case <-ctx.Done():
			return false
		}
	}
	return true
}

func (p *HeaderProxy) resumeRange(w http.ResponseWriter, req *http.Request, client *http.Client, target string, headers map[string]string, original *http.Response, start, end, total int64) {
	if start > end {
		return
	}
	resp, err := client.Do(rangeRequest(req.Context(), target, headers, original, start, end))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	resp.Body = &meteredBody{resp.Body, &p.meter}
	if validRange(resp, original, start, end, total) {
		_, _ = io.CopyN(w, resp.Body, end-start+1)
	}
}
