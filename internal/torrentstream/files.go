package torrentstream

import (
	"path"
	"strings"
)

// FileInfo is one file inside a torrent after metadata is available.
type FileInfo struct {
	Index    int    `json:"index"`
	Path     string `json:"path"`
	Length   int64  `json:"length"`
	Playable bool   `json:"playable"`
}

var playableExt = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".webm": true, ".avi": true,
	".mov": true, ".wmv": true, ".flv": true, ".ts": true, ".m2ts": true,
	".mpg": true, ".mpeg": true, ".3gp": true, ".ogv": true,
}

// IsPlayableVideo reports a container the existing players can open.
func IsPlayableVideo(name string) bool {
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(name, "\\", "/")))
	return playableExt[ext]
}

func playableFile(f FileInfo) bool {
	return f.Playable || IsPlayableVideo(f.Path)
}

// SelectPlayableFile picks a requested index, or the largest playable video.
func SelectPlayableFile(files []FileInfo, index int) (FileInfo, bool) {
	if index >= 0 {
		for _, f := range files {
			if f.Index == index && playableFile(f) {
				f.Playable = true
				return f, true
			}
		}
		return FileInfo{}, false
	}
	var best FileInfo
	found := false
	for _, f := range files {
		if !playableFile(f) {
			continue
		}
		f.Playable = true
		if !found || f.Length > best.Length || (f.Length == best.Length && f.Index < best.Index) {
			best = f
			found = true
		}
	}
	return best, found
}
