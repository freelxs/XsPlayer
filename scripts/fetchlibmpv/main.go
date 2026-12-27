package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type pluginManifest struct {
	Libraries []pluginLibrary `json:"libraries"`
}

type pluginLibrary struct {
	Name  string               `json:"name"`
	Files map[string]fileEntry `json:"files"`
}

type fileEntry struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

type options struct {
	platform  string
	root      string
	manifest  string
	cacheRoot string
	client    *http.Client
}

func main() {
	if os.Getenv("JSTV_SKIP_LIBMPV_FETCH") == "1" {
		return
	}
	if len(os.Args) != 2 || strings.TrimSpace(os.Args[1]) == "" {
		fmt.Fprintf(os.Stderr, "Usage: fetch-libmpv.sh <platform>\n")
		os.Exit(2)
	}
	root, err := os.Getwd()
	if err != nil {
		fatal(err)
	}
	manifest, err := defaultManifest()
	if err != nil {
		fatal(err)
	}
	if err := fetch(options{
		platform:  os.Args[1],
		root:      root,
		manifest:  manifest,
		cacheRoot: defaultCacheRoot(),
		client:    &http.Client{Timeout: 5 * time.Minute},
	}); err != nil {
		fatal(err)
	}
}

func fetch(opts options) error {
	if opts.client == nil {
		opts.client = http.DefaultClient
	}
	manifest, err := readManifest(opts.manifest)
	if err != nil {
		return err
	}
	cache := filepath.Join(opts.cacheRoot, "libmpv")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}
	switch opts.platform {
	case "darwin/universal", "darwin":
		if err := fetchPlatform(opts, manifest, "darwin-arm64", filepath.Join(opts.root, "resources", "darwin-arm64", "libmpv.dylib"), cache); err != nil {
			return err
		}
		return fetchPlatform(opts, manifest, "darwin-amd64", filepath.Join(opts.root, "resources", "darwin-amd64", "libmpv.dylib"), cache)
	case "windows/amd64", "windows":
		return fetchPlatform(opts, manifest, "windows-amd64", filepath.Join(cache, "mpv-2.dll"), cache)
	case "linux/amd64", "linux":
		return fetchPlatform(opts, manifest, "linux-amd64", filepath.Join(cache, "libmpv.so"), cache)
	case "linux/arm64":
		return fetchPlatform(opts, manifest, "linux-arm64", filepath.Join(cache, "libmpv.so"), cache)
	default:
		return fmt.Errorf("unsupported platform: %s", opts.platform)
	}
}

func fetchPlatform(opts options, manifest pluginManifest, platform, dest, cache string) error {
	entry, err := manifestFile(manifest, platform)
	if err != nil {
		return err
	}
	want := strings.ToLower(strings.TrimSpace(entry.SHA256))
	if len(want) != 64 {
		return fmt.Errorf("invalid sha256 for %s", platform)
	}
	archive := filepath.Join(cache, filepath.Base(entry.URL))
	if err := ensureArchive(opts.client, entry.URL, archive, want, platform); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return copyFile(archive, dest)
}

func ensureArchive(client *http.Client, rawURL, archive, want, platform string) error {
	if _, err := os.Stat(archive); err != nil {
		if err := download(client, rawURL, archive); err != nil {
			return err
		}
	}
	got, err := fileSHA256(archive)
	if err != nil {
		return err
	}
	if got != want {
		_ = os.Remove(archive)
		return fmt.Errorf("libmpv SHA-256 mismatch for %s: got %s want %s", platform, got, want)
	}
	return nil
}

func download(client *http.Client, rawURL, dest string) error {
	resp, err := client.Get(rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", rawURL, resp.StatusCode)
	}
	tmp := dest + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, dest)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dest string) error {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if srcAbs == destAbs {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func readManifest(path string) (pluginManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return pluginManifest{}, err
	}
	var manifest pluginManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return pluginManifest{}, err
	}
	return manifest, nil
}

func manifestFile(manifest pluginManifest, platform string) (fileEntry, error) {
	for _, lib := range manifest.Libraries {
		if entry, ok := lib.Files[platform]; ok {
			return entry, nil
		}
	}
	return fileEntry{}, fmt.Errorf("manifest has no libmpv for %s", platform)
}

func defaultManifest() (string, error) {
	if path := strings.TrimSpace(os.Getenv("JSTV_LIBMPV_MANIFEST")); path != "" {
		return path, nil
	}
	cmd := exec.Command(goBin(), "list", "-m", "-f", "{{.Dir}}", "github.com/arixbit/mygo-player")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("locate mygo-player module: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	path := filepath.Join(dir, "internal", "desktopmpv", "mygo-plugin.json")
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("missing mygo-player manifest: %s", path)
	}
	return path, nil
}

func defaultCacheRoot() string {
	if root := strings.TrimSpace(os.Getenv("JSTV_CACHE_ROOT")); root != "" {
		return root
	}
	if root := strings.TrimSpace(os.Getenv("RUNNER_TEMP")); root != "" {
		return filepath.Join(root, "jstv-player-cache")
	}
	if root := strings.TrimSpace(os.Getenv("TMPDIR")); root != "" {
		return filepath.Join(root, "jstv-player-cache")
	}
	return filepath.Join(os.TempDir(), "jstv-player-cache")
}

func goBin() string {
	if bin := strings.TrimSpace(os.Getenv("GO_BIN")); bin != "" {
		return bin
	}
	return "go"
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
