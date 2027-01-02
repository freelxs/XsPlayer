package torrentstream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

const (
	defaultMetadataTimeout = 90 * time.Second
	defaultCacheLimit      = 4 << 30
	headerTailPieces       = 2
)

// Options configure the streaming engine.
type Options struct {
	DataDir         string
	CacheLimitBytes int64
	DisableDHT      bool
	DisableTrackers bool
	MetadataTimeout time.Duration
	AllowUpload     bool
	TrackerList     *TrackerList
	AppendTrackers  bool
}

// Session is a resolved magnet ready for HTTP playback.
type Session struct {
	InfoHash  string     `json:"infoHash"`
	Title     string     `json:"title"`
	StreamURL string     `json:"streamUrl"`
	Files     []FileInfo `json:"files"`
	Selected  int        `json:"selected"`
}

// Status is a live snapshot for the UI while metadata or pieces arrive.
type Status struct {
	State         string     `json:"state"`
	InfoHash      string     `json:"infoHash,omitempty"`
	Title         string     `json:"title,omitempty"`
	Error         string     `json:"error,omitempty"`
	Peers         int        `json:"peers"`
	DownloadBps   int64      `json:"downloadBps"`
	BytesComplete int64      `json:"bytesComplete"`
	BytesTotal    int64      `json:"bytesTotal"`
	Files         []FileInfo `json:"files,omitempty"`
	Selected      int        `json:"selected"`
	StreamURL     string     `json:"streamUrl,omitempty"`
}

// Engine owns one torrent client, one HTTP stream, and bounded disk cache.
type Engine struct {
	opts Options

	mu       sync.Mutex
	client   *torrent.Client
	storage  storage.ClientImplCloser
	http     *streamServer
	torrent  *torrent.Torrent
	file     *torrent.File
	session  Session
	status   Status
	lastByte int64
	lastAt   time.Time
	closed   bool
}

func New(opts Options) (*Engine, error) {
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errors.New("torrent cache directory is required")
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, err
	}
	if opts.CacheLimitBytes <= 0 {
		opts.CacheLimitBytes = defaultCacheLimit
	}
	if opts.MetadataTimeout <= 0 {
		opts.MetadataTimeout = defaultMetadataTimeout
	}
	httpSrv, err := startStreamServer()
	if err != nil {
		return nil, err
	}
	e := &Engine{opts: opts, http: httpSrv, status: Status{State: "idle", Selected: -1}}
	return e, nil
}

func (e *Engine) Start(ctx context.Context, magnet string) (*Session, error) {
	return e.StartFile(ctx, magnet, -1)
}

func (e *Engine) StartFile(ctx context.Context, magnet string, fileIndex int) (*Session, error) {
	magnet = strings.TrimSpace(magnet)
	if !strings.HasPrefix(strings.ToLower(magnet), "magnet:") {
		return nil, errors.New("请输入 magnet: 磁力链接")
	}
	if _, err := metainfo.ParseMagnetUri(magnet); err != nil {
		return nil, fmt.Errorf("磁力链接无效: %w", err)
	}
	if e.opts.AppendTrackers && e.opts.TrackerList != nil {
		magnet = AppendTrackers(magnet, e.opts.TrackerList.Get())
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, errors.New("torrent engine closed")
	}
	e.stopLocked()
	e.status = Status{State: "resolving", Selected: -1}
	if err := e.ensureClientLocked(); err != nil {
		e.status = Status{State: "error", Error: err.Error(), Selected: -1}
		e.mu.Unlock()
		return nil, err
	}
	client := e.client
	e.mu.Unlock()

	spec, err := torrent.TorrentSpecFromMagnetUri(magnet)
	if err != nil {
		e.setError(err)
		return nil, err
	}
	tor, _, err := client.AddTorrentSpec(spec)
	if err != nil {
		e.setError(err)
		return nil, err
	}

	if ctx == nil {
		ctx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(ctx, e.opts.MetadataTimeout)
	defer cancel()
	e.mu.Lock()
	e.torrent = tor
	e.status.InfoHash = tor.InfoHash().HexString()
	e.mu.Unlock()

	select {
	case <-tor.GotInfo():
	case <-waitCtx.Done():
		tor.Drop()
		err := errors.New("磁力元数据解析超时")
		e.setError(err)
		return nil, err
	}

	files := listFiles(tor)
	chosen, ok := SelectPlayableFile(files, fileIndex)
	if !ok {
		tor.Drop()
		err := errors.New("种子里没有可播放的视频文件")
		e.setError(err)
		return nil, err
	}
	file := tor.Files()[chosen.Index]
	prepareStreaming(tor, file)

	streamURL := e.http.setFile(file)
	if err := waitReadable(waitCtx, file); err != nil {
		tor.Drop()
		e.http.setFile(nil)
		e.setError(err)
		return nil, err
	}

	title := tor.Name()
	if title == "" {
		title = chosen.Path
	}
	session := Session{
		InfoHash:  tor.InfoHash().HexString(),
		Title:     title,
		StreamURL: streamURL,
		Files:     files,
		Selected:  chosen.Index,
	}

	e.mu.Lock()
	e.torrent = tor
	e.file = file
	e.session = session
	e.status = Status{
		State:         "streaming",
		InfoHash:      session.InfoHash,
		Title:         session.Title,
		Files:         files,
		Selected:      chosen.Index,
		StreamURL:     streamURL,
		BytesTotal:    file.Length(),
		BytesComplete: file.BytesCompleted(),
	}
	e.lastByte = file.BytesCompleted()
	e.lastAt = time.Now()
	e.mu.Unlock()
	return &session, nil
}

func (e *Engine) SelectFile(index int) (*Session, error) {
	e.mu.Lock()
	tor := e.torrent
	magnet := ""
	if tor != nil {
		magnet = tor.Metainfo().Magnet(nil, nil).String()
	}
	e.mu.Unlock()
	if tor == nil {
		return nil, errors.New("当前没有磁力会话")
	}
	return e.StartFile(context.Background(), magnet, index)
}

func (e *Engine) AddClientPeer(cl *torrent.Client) {
	e.mu.Lock()
	tor := e.torrent
	e.mu.Unlock()
	if tor != nil && cl != nil {
		tor.AddClientPeer(cl)
	}
}

func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.status
	if e.torrent != nil {
		stats := e.torrent.Stats()
		st.Peers = stats.ActivePeers
		if st.Peers == 0 {
			st.Peers = stats.TotalPeers
		}
		if e.file != nil {
			st.BytesComplete = e.file.BytesCompleted()
			st.BytesTotal = e.file.Length()
			now := time.Now()
			if !e.lastAt.IsZero() {
				elapsed := now.Sub(e.lastAt).Seconds()
				if elapsed > 0 {
					st.DownloadBps = int64(float64(st.BytesComplete-e.lastByte) / elapsed)
				}
			}
			e.lastByte = st.BytesComplete
			e.lastAt = now
			if st.BytesTotal > 0 && st.BytesComplete < st.BytesTotal && st.State == "streaming" {
				st.State = "buffering"
			}
		}
	}
	return st
}

func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopLocked()
	e.status = Status{State: "idle", Selected: -1}
	enforceCacheLimit(e.opts.DataDir, e.opts.CacheLimitBytes)
}

func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.stopLocked()
	client := e.client
	store := e.storage
	httpSrv := e.http
	e.client = nil
	e.storage = nil
	e.http = nil
	e.mu.Unlock()
	if httpSrv != nil {
		httpSrv.close()
	}
	if client != nil {
		client.Close()
	}
	if store != nil {
		_ = store.Close()
	}
	enforceCacheLimit(e.opts.DataDir, e.opts.CacheLimitBytes)
}

func (e *Engine) ensureClientLocked() error {
	if e.client != nil {
		return nil
	}
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = e.opts.DataDir
	cfg.NoDHT = e.opts.DisableDHT
	cfg.DisableTrackers = e.opts.DisableTrackers
	cfg.DisableIPv6 = true
	cfg.ListenPort = 0
	cfg.NoDefaultPortForwarding = true
	cfg.Seed = false
	cfg.NoUpload = !e.opts.AllowUpload
	cfg.DisableAggressiveUpload = true
	store := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: e.opts.DataDir,
		DisableMmap:   true,
	})
	cfg.DefaultStorage = store
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		_ = store.Close()
		return err
	}
	e.client = cl
	e.storage = store
	return nil
}

func (e *Engine) stopLocked() {
	if e.http != nil {
		e.http.setFile(nil)
	}
	if e.torrent != nil {
		e.torrent.Drop()
		e.torrent = nil
	}
	e.file = nil
	e.session = Session{}
}

func (e *Engine) setError(err error) {
	e.mu.Lock()
	e.status = Status{State: "error", Error: err.Error(), Selected: -1}
	e.mu.Unlock()
}

func listFiles(tor *torrent.Torrent) []FileInfo {
	raw := tor.Files()
	out := make([]FileInfo, 0, len(raw))
	for i, f := range raw {
		path := f.DisplayPath()
		out = append(out, FileInfo{
			Index:    i,
			Path:     path,
			Length:   f.Length(),
			Playable: IsPlayableVideo(path) || IsPlayableVideo(f.Path()),
		})
	}
	return out
}

func prepareStreaming(tor *torrent.Torrent, file *torrent.File) {
	for _, f := range tor.Files() {
		f.SetPriority(torrent.PiecePriorityNone)
	}
	file.SetPriority(torrent.PiecePriorityNormal)
	begin := file.BeginPieceIndex()
	end := file.EndPieceIndex()
	for i := begin; i < end && i < begin+headerTailPieces; i++ {
		tor.Piece(i).SetPriority(torrent.PiecePriorityHigh)
	}
	for i := end - headerTailPieces; i < end; i++ {
		if i >= begin {
			tor.Piece(i).SetPriority(torrent.PiecePriorityHigh)
		}
	}
}

func waitReadable(ctx context.Context, file *torrent.File) error {
	reader := file.NewReader()
	defer reader.Close()
	reader.SetContext(ctx)
	reader.SetResponsive()
	reader.SetReadahead(1 << 20)
	buf := make([]byte, 1024)
	_, err := reader.Read(buf)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("等待视频数据超时")
		}
		return err
	}
	return nil
}

func randomToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// IsMagnetURI reports a magnet link the player can accept.
func IsMagnetURI(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Scheme, "magnet")
}

// CacheDir is the per-user torrent download folder.
func CacheDir(dataDir string) string {
	return filepath.Join(dataDir, "magnet-cache")
}
