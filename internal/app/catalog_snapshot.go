package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/freelxs/jstv-player/internal/atomicfile"
	"github.com/freelxs/jstv-player/internal/catvod"
)

const (
	homeSnapshotMaxBytes = 256 << 10
	homeSnapshotMaxFiles = 32
	homeSnapshotStaleAge = 24 * time.Hour
)

// HomeSnapshot is the last saved home catalog for one site of the active
// subscription. It never includes cookies, tokens, or request headers.
type HomeSnapshot struct {
	Home    catvod.M `json:"home"`
	SavedAt int64    `json:"savedAt,omitempty"`
	Stale   bool     `json:"stale,omitempty"`
}

type homeSnapshotFile struct {
	SubID   string   `json:"subId"`
	URL     string   `json:"url"`
	API     string   `json:"api"`
	SavedAt int64    `json:"savedAt"`
	Home    catvod.M `json:"home"`
}

func snapshotName(api string) string {
	sum := sha256.Sum256([]byte(api))
	return hex.EncodeToString(sum[:16]) + ".json"
}

func snapshotFile(dir, subID, api string) string {
	return filepath.Join(dir, "subs", subID, "catalog", snapshotName(api))
}

func snapshotDir(dir, subID string) string {
	return filepath.Join(dir, "subs", subID, "catalog")
}

// HomeSnapshot returns the last saved home catalog for api in the active
// subscription. A missing or mismatched snapshot is not an error.
func (p *Player) HomeSnapshot(api string) (*HomeSnapshot, error) {
	settings := p.GetSettings()
	sub, ok := settings.active()
	if !ok || strings.TrimSpace(api) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(snapshotFile(p.dir, sub.ID, api))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(raw) > homeSnapshotMaxBytes {
		return nil, nil
	}
	var file homeSnapshotFile
	if json.Unmarshal(raw, &file) != nil || file.Home == nil {
		return nil, nil
	}
	if file.SubID != sub.ID || file.URL != sub.URL || file.API != api {
		return nil, nil
	}
	home := sanitizeCatalogValue(file.Home)
	cleaned, _ := home.(map[string]any)
	if cleaned == nil {
		return nil, nil
	}
	out := &HomeSnapshot{Home: cleaned, SavedAt: file.SavedAt}
	if file.SavedAt > 0 && time.Since(time.Unix(file.SavedAt, 0)) > homeSnapshotStaleAge {
		out.Stale = true
	}
	return out, nil
}

func (p *Player) persistHomeSnapshot(api string, home catvod.M) {
	if home == nil || strings.TrimSpace(api) == "" {
		return
	}
	settings := p.GetSettings()
	sub, ok := settings.active()
	if !ok || sub.ID == "" || strings.ContainsAny(sub.ID, `/\.`) {
		return
	}
	cleaned, _ := sanitizeCatalogValue(home).(map[string]any)
	if cleaned == nil {
		return
	}
	file := homeSnapshotFile{
		SubID:   sub.ID,
		URL:     sub.URL,
		API:     api,
		SavedAt: time.Now().Unix(),
		Home:    cleaned,
	}
	data, err := json.Marshal(file)
	if err != nil || len(data) > homeSnapshotMaxBytes {
		return
	}
	dir := snapshotDir(p.dir, sub.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		p.log("保存首页快照失败: " + err.Error())
		return
	}
	if err := atomicfile.Write(filepath.Join(dir, snapshotName(api)), append(data, '\n'), 0o600); err != nil {
		p.log("保存首页快照失败: " + err.Error())
		return
	}
	p.boundHomeSnapshots(dir)
}

func (p *Player) boundHomeSnapshots(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type snap struct {
		path string
		mod  time.Time
	}
	var files []snap
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, snap{path: filepath.Join(dir, entry.Name()), mod: info.ModTime()})
	}
	if len(files) <= homeSnapshotMaxFiles {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, old := range files[:len(files)-homeSnapshotMaxFiles] {
		_ = os.Remove(old.path)
	}
}

func (p *Player) dropHomeSnapshots(subID string) {
	if subID == "" || strings.ContainsAny(subID, `/\.`) {
		return
	}
	_ = os.RemoveAll(snapshotDir(p.dir, subID))
}

func sanitizeCatalogValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return sanitizeCatalogMap(x)
	case []any:
		out := make([]any, 0, len(x))
		for _, item := range x {
			out = append(out, sanitizeCatalogValue(item))
		}
		return out
	default:
		return v
	}
}

func sanitizeCatalogMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		if secretCatalogKey(key) {
			continue
		}
		out[key] = sanitizeCatalogValue(value)
	}
	return out
}

func secretCatalogKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.ReplaceAll(k, "-", "")
	k = strings.ReplaceAll(k, "_", "")
	switch k {
	case "cookie", "cookies", "token", "tokens", "authorization", "password", "passwd",
		"secret", "session", "sessionid", "apikey", "headers", "header", "setcookie":
		return true
	}
	return strings.Contains(k, "cookie") || strings.Contains(k, "token") || strings.Contains(k, "password") || strings.Contains(k, "secret")
}
