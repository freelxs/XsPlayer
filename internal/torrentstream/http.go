package torrentstream

import (
	"fmt"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
)

type streamServer struct {
	mu     sync.Mutex
	ln     net.Listener
	srv    *http.Server
	token  string
	file   *torrent.File
	base   string
	closed bool
}

func startStreamServer() (*streamServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &streamServer{ln: ln, token: randomToken()}
	mux := http.NewServeMux()
	mux.HandleFunc("/s/", s.serve)
	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() { _ = s.srv.Serve(ln) }()
	s.base = "http://" + ln.Addr().String()
	return s, nil
}

func (s *streamServer) setFile(file *torrent.File) string {
	s.mu.Lock()
	s.file = file
	token := s.token
	base := s.base
	s.mu.Unlock()
	name := "stream.bin"
	if file != nil {
		name = path.Base(strings.ReplaceAll(file.DisplayPath(), "\\", "/"))
		if name == "." || name == "/" || name == "" {
			name = "stream.bin"
		}
	}
	return fmt.Sprintf("%s/s/%s/%s", base, token, name)
}

func (s *streamServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
	s.mu.Lock()
	file := s.file
	token := s.token
	s.mu.Unlock()
	if len(parts) != 2 || parts[0] != token || file == nil {
		http.NotFound(w, r)
		return
	}
	reader := file.NewReader()
	defer reader.Close()
	reader.SetContext(r.Context())
	reader.SetResponsive()
	reader.SetReadahead(8 << 20)
	name := path.Base(strings.ReplaceAll(file.DisplayPath(), "\\", "/"))
	if ctype := mime.TypeByExtension(path.Ext(name)); ctype != "" {
		w.Header().Set("Content-Type", ctype)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, time.Time{}, reader)
}

func (s *streamServer) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	srv := s.srv
	s.file = nil
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}
