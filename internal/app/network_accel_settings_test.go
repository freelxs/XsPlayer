package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNetworkAccelerationDefaultsOnAndWiresToProxy(t *testing.T) {
	dir := t.TempDir()
	p := newPlayer(dir)
	if p.proxy == nil {
		t.Fatal("proxy not started")
	}
	if p.GetSettings().DisableNetworkAcceleration {
		t.Fatal("VOD acceleration should default on")
	}
	if !p.proxy.NetworkAcceleration() {
		t.Fatal("startup did not enable proxy acceleration")
	}
	s := p.GetSettings()
	s.DisableNetworkAcceleration = true
	if err := p.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if p.proxy.NetworkAcceleration() {
		t.Fatal("saving the toggle did not disable proxy acceleration")
	}
	again := newPlayer(dir)
	if !again.GetSettings().DisableNetworkAcceleration || again.proxy.NetworkAcceleration() {
		t.Fatal("disabled acceleration was not restored from settings.json")
	}
}

func TestLegacySettingsKeepNetworkAccelerationEnabled(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"player":"builtin"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := newPlayer(dir)
	if p.GetSettings().DisableNetworkAcceleration || p.proxy == nil || !p.proxy.NetworkAcceleration() {
		t.Fatal("legacy settings.json disabled VOD acceleration")
	}
}
