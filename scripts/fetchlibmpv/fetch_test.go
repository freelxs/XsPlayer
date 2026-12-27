package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFetchWindowsDLLPreservesBinaryBytes(t *testing.T) {
	payload := []byte("MZ-fixture\r\nlibmpv\x00binary\n")
	sum := sha256.Sum256(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)

	root := t.TempDir()
	manifest := writeManifest(t, root, map[string]fileEntry{
		"windows-amd64": {Name: "mpv-2.dll", URL: server.URL + "/mpv-2.dll", SHA256: hex.EncodeToString(sum[:])},
	})
	cache := filepath.Join(root, "cache")
	if err := fetch(options{
		platform:  "windows/amd64",
		root:      root,
		manifest:  manifest,
		cacheRoot: cache,
		client:    server.Client(),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(cache, "libmpv", "mpv-2.dll"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("downloaded DLL was rewritten: %q", got)
	}
}

func TestFetchRejectsSHA256Mismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("wrong-bytes"))
	}))
	t.Cleanup(server.Close)

	root := t.TempDir()
	manifest := writeManifest(t, root, map[string]fileEntry{
		"windows-amd64": {Name: "mpv-2.dll", URL: server.URL, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	})
	err := fetch(options{
		platform:  "windows/amd64",
		root:      root,
		manifest:  manifest,
		cacheRoot: filepath.Join(root, "cache"),
		client:    server.Client(),
	})
	if err == nil {
		t.Fatal("expected SHA-256 mismatch")
	}
}

func writeManifest(t *testing.T, root string, files map[string]fileEntry) string {
	t.Helper()
	path := filepath.Join(root, "mygo-plugin.json")
	data, err := json.Marshal(pluginManifest{Libraries: []pluginLibrary{{Name: "mpv", Files: files}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
