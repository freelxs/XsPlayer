package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freelxs/jstv-player/internal/catvod"
)

func TestHomeSnapshotPersistsAcrossRestartWithoutSecrets(t *testing.T) {
	dir := t.TempDir()
	p := newPlayer(dir)
	sub, err := p.AddSubscription("示例订阅", "https://example.com/fixture.js")
	if err != nil {
		t.Fatal(err)
	}
	p.StopSource()

	home := catvod.M{
		"class": []any{catvod.M{"type_id": "1", "type_name": "示例分类"}},
		"list": []any{catvod.M{
			"vod_id":   "demo-1",
			"vod_name": "示例条目",
			"vod_pic":  "https://example.com/placeholder.png",
			"cookie":   "session=secret-cookie",
			"token":    "secret-token",
		}},
		"headers": map[string]any{"Cookie": "secret-cookie", "Authorization": "Bearer secret"},
	}
	p.persistHomeSnapshot("/spider/demo/3", home)

	path := snapshotFile(dir, sub.Active, "/spider/demo/3")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, leak := range []string{"secret-cookie", "secret-token", "Bearer secret", "Authorization"} {
		if strings.Contains(text, leak) {
			t.Fatalf("snapshot persisted secret %q: %s", leak, text)
		}
	}

	restarted := newPlayer(dir)
	defer restarted.StopSource()
	got, err := restarted.HomeSnapshot("/spider/demo/3")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Home == nil {
		t.Fatal("cold start did not return the saved home snapshot")
	}
	list, _ := got.Home["list"].([]any)
	if len(list) != 1 {
		t.Fatalf("snapshot list = %#v", got.Home["list"])
	}
	item, _ := list[0].(map[string]any)
	if item["vod_name"] != "示例条目" {
		t.Fatalf("snapshot item = %#v", item)
	}
	if _, ok := item["cookie"]; ok {
		t.Fatal("snapshot returned a cookie field")
	}
}

func TestHomeSnapshotIsolatedBySubscriptionAndURL(t *testing.T) {
	dir := t.TempDir()
	p := newPlayer(dir)
	defer p.StopSource()
	first, err := p.AddSubscription("订阅甲", "https://example.com/a.js")
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.AddSubscription("订阅乙", "https://example.com/b.js")
	if err != nil {
		t.Fatal(err)
	}
	var secondID string
	for _, sub := range second.Subscriptions {
		if sub.Name == "订阅乙" {
			secondID = sub.ID
		}
	}
	if secondID == "" || secondID == first.Active {
		t.Fatalf("expected two subscriptions, got %+v", second.Subscriptions)
	}
	p.settings.Active = first.Active
	p.persistHomeSnapshot("site-a", catvod.M{"list": []any{catvod.M{"vod_name": "甲的首页"}}})

	p.settings.Active = secondID
	if snap, err := p.HomeSnapshot("site-a"); err != nil {
		t.Fatal(err)
	} else if snap != nil && snap.Home != nil {
		t.Fatalf("subscription B saw subscription A snapshot: %#v", snap.Home)
	}

	p.settings.Active = first.Active
	if _, err := p.UpdateSubscription(first.Active, "订阅甲", "https://example.com/a-changed.js"); err != nil {
		t.Fatal(err)
	}
	if snap, err := p.HomeSnapshot("site-a"); err != nil {
		t.Fatal(err)
	} else if snap != nil && snap.Home != nil {
		t.Fatalf("changed subscription URL still returned the old snapshot: %#v", snap.Home)
	}
}

func TestHomeSnapshotBoundsSizeAndKeepsLastGoodCopy(t *testing.T) {
	dir := t.TempDir()
	p := newPlayer(dir)
	defer p.StopSource()
	if _, err := p.AddSubscription("示例订阅", "https://example.com/fixture.js"); err != nil {
		t.Fatal(err)
	}
	p.persistHomeSnapshot("site", catvod.M{"list": []any{catvod.M{"vod_name": "保留条目"}}})

	huge := strings.Repeat("x", homeSnapshotMaxBytes+8)
	p.persistHomeSnapshot("site", catvod.M{"list": []any{catvod.M{"vod_name": huge}}})

	got, err := p.HomeSnapshot("site")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Home == nil {
		t.Fatal("oversized write removed the previous snapshot")
	}
	list, _ := got.Home["list"].([]any)
	item, _ := list[0].(map[string]any)
	if item["vod_name"] != "保留条目" {
		t.Fatalf("oversized snapshot replaced the bounded copy: %#v", item["vod_name"])
	}

	settings := p.GetSettings()
	sub, _ := settings.active()
	info, err := os.Stat(snapshotFile(dir, sub.ID, "site"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > homeSnapshotMaxBytes {
		t.Fatalf("snapshot file grew past the size bound: %d", info.Size())
	}
}

func TestHomeSnapshotSurvivesFailedRefresh(t *testing.T) {
	dir := t.TempDir()
	p := newPlayer(dir)
	defer p.StopSource()
	if _, err := p.AddSubscription("示例订阅", "https://example.com/fixture.js"); err != nil {
		t.Fatal(err)
	}
	p.persistHomeSnapshot("site", catvod.M{"class": []any{catvod.M{"type_id": "1", "type_name": "示例"}}})

	_, err := p.cachedCatalog("site", "home", nil, func() (catvod.M, error) {
		return nil, errString("源暂时不可用")
	})
	if err == nil {
		t.Fatal("expected refresh failure")
	}
	got, snapErr := p.HomeSnapshot("site")
	if snapErr != nil {
		t.Fatal(snapErr)
	}
	if got == nil || got.Home == nil {
		t.Fatal("failed refresh discarded the home snapshot")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestHomeSnapshotFileIsAtomicJSON(t *testing.T) {
	dir := t.TempDir()
	p := newPlayer(dir)
	defer p.StopSource()
	sub, err := p.AddSubscription("示例订阅", "https://example.com/fixture.js")
	if err != nil {
		t.Fatal(err)
	}
	p.persistHomeSnapshot("site", catvod.M{"list": []any{}})
	raw, err := os.ReadFile(filepath.Join(dir, "subs", sub.Active, "catalog", snapshotName("site")))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["subId"] != sub.Active || decoded["url"] != "https://example.com/fixture.js" {
		t.Fatalf("snapshot identity = %#v", decoded)
	}
}
