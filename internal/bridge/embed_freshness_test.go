package bridge

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domaincraft "github.com/DomainCraft/DomainCraft"
	"github.com/DomainCraft/DomainCraft/internal/appdir"
)

// stubBinaryBuildTime pins the binary build stamp used by embeddedCacheIsStale.
func stubBinaryBuildTime(t *testing.T, tm time.Time) {
	t.Helper()
	original := binaryBuildTimeFn
	t.Cleanup(func() { binaryBuildTimeFn = original })
	binaryBuildTimeFn = func() time.Time { return tm }
}

// seedCachedOfficialBridge materializes the embedded copy of an official
// bridge, plants a marker only a real cache would carry, and rewrites the
// cache metadata timestamps. It returns the cache directory.
func seedCachedOfficialBridge(t *testing.T, entry RegistryEntry, clonedAt, lastCheckedAt time.Time, pin string) string {
	t.Helper()
	if ok, err := TryMaterializeEmbedded(entry, nil); err != nil || !ok {
		t.Fatalf("materialize embedded: ok=%v err=%v", ok, err)
	}
	cacheDir := CachePath(entry)
	if err := os.WriteFile(filepath.Join(cacheDir, "stale-marker.txt"), []byte("cached content"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := ReadMeta(entry)
	if err != nil || meta == nil {
		t.Fatalf("ReadMeta after materialize: meta=%+v err=%v", meta, err)
	}
	meta.ClonedAt = clonedAt
	meta.LastCheckedAt = lastCheckedAt
	meta.Pin = pin
	if err := WriteMeta(entry, meta); err != nil {
		t.Fatal(err)
	}
	return cacheDir
}

func markerPresent(t *testing.T, cacheDir string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(cacheDir, "stale-marker.txt"))
	if err == nil {
		return true
	}
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	t.Fatalf("stat marker: %v", err)
	return false
}

// TestEnsureBridgeStaleCacheFallsBackToEmbedded is the regression for the
// shadowed-embedded bug: a cache cloned by an older binary (before this
// binary was built) must not shadow the embedded copy this binary ships,
// even when a recent update probe touched LastCheckedAt — a probe proves a
// check happened, not that the content is current.
func TestEnsureBridgeStaleCacheFallsBackToEmbedded(t *testing.T) {
	// No t.Parallel: the cache base and binaryBuildTimeFn are package globals.
	appdir.SetBaseForTesting(t.TempDir())
	t.Cleanup(func() { appdir.SetBaseForTesting("") })

	entry := *Default().ByID("csharp-core")
	buildTime := time.Now().UTC().Truncate(time.Second)
	stubBinaryBuildTime(t, buildTime)

	cacheDir := seedCachedOfficialBridge(t, entry,
		buildTime.Add(-48*time.Hour), // content acquired before this binary existed
		buildTime.Add(time.Hour),     // ...but probed recently: must not launder it
		"")

	path, err := EnsureBridge(entry, nil)
	if err != nil {
		t.Fatalf("EnsureBridge: %v", err)
	}
	if path != cacheDir {
		t.Fatalf("EnsureBridge = %q, want cache dir %q", path, cacheDir)
	}
	if markerPresent(t, cacheDir) {
		t.Fatal("stale cache survived: marker file from the old cache is still there")
	}
	embedded, err := domaincraft.Bridges.ReadFile(embeddedBridgeRel(entry.Path) + "/bridge.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := os.ReadFile(filepath.Join(cacheDir, "bridge.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cached, embedded) {
		t.Fatal("cache content is not the embedded copy after stale refresh")
	}
}

// TestEnsureBridgeFreshCacheIsKept pins the other side: a cache acquired by
// this binary or later (a --update-bridges refresh under this or a newer
// binary) is used as-is, and an explicit pin always wins over the embedded
// baseline.
func TestEnsureBridgeFreshCacheIsKept(t *testing.T) {
	tests := []struct {
		name    string
		cloned  func(buildTime time.Time) time.Time
		pin     string
		wantErr bool
	}{
		{name: "acquired after the binary was built", cloned: func(bt time.Time) time.Time { return bt.Add(48 * time.Hour) }},
		{name: "acquired exactly when the binary was built", cloned: func(bt time.Time) time.Time { return bt }},
		{name: "pinned old cache", cloned: func(bt time.Time) time.Time { return bt.Add(-48 * time.Hour) }, pin: "v1.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appdir.SetBaseForTesting(t.TempDir())
			t.Cleanup(func() { appdir.SetBaseForTesting("") })

			entry := *Default().ByID("csharp-core")
			buildTime := time.Now().UTC().Truncate(time.Second)
			stubBinaryBuildTime(t, buildTime)

			cacheDir := seedCachedOfficialBridge(t, entry, tt.cloned(buildTime), buildTime, tt.pin)
			path, err := EnsureBridge(entry, nil)
			if err != nil {
				t.Fatalf("EnsureBridge: %v", err)
			}
			if path != cacheDir {
				t.Fatalf("EnsureBridge = %q, want %q", path, cacheDir)
			}
			if !markerPresent(t, cacheDir) {
				t.Fatal("fresh cache was replaced by the embedded copy")
			}
		})
	}
}

// TestEnsureBridgeKeepsCacheWhenBinaryBuildTimeUnknown fixes the no-signal
// behaviour: a build with no vcs.time, no pseudo-version timestamp and no
// executable file (WASM, stripped embeddings) keeps the legacy cache-first
// resolution instead of guessing an age for the binary.
func TestEnsureBridgeKeepsCacheWhenBinaryBuildTimeUnknown(t *testing.T) {
	appdir.SetBaseForTesting(t.TempDir())
	t.Cleanup(func() { appdir.SetBaseForTesting("") })

	entry := *Default().ByID("csharp-core")
	stubBinaryBuildTime(t, time.Time{})

	cacheDir := seedCachedOfficialBridge(t, entry,
		time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{}, "")
	if _, err := EnsureBridge(entry, nil); err != nil {
		t.Fatalf("EnsureBridge: %v", err)
	}
	if !markerPresent(t, cacheDir) {
		t.Fatal("cache was replaced although the binary build time is unknown")
	}
}

// TestEmbeddedCacheIsStale covers the predicate's edges directly: missing or
// corrupt metadata proves nothing (stale), community bridges and bridges not
// embedded in this binary are never stale-checked.
func TestEmbeddedCacheIsStale(t *testing.T) {
	buildTime := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		entry     func() RegistryEntry
		buildTime time.Time
		seed      func(t *testing.T, entry RegistryEntry)
		want      bool
	}{
		{
			name:      "content older than the binary",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-core") },
			buildTime: buildTime,
			seed: func(t *testing.T, entry RegistryEntry) {
				seedCachedOfficialBridge(t, entry, buildTime.Add(-time.Hour), buildTime, "")
			},
			want: true,
		},
		{
			name:      "content newer than the binary",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-core") },
			buildTime: buildTime,
			seed: func(t *testing.T, entry RegistryEntry) {
				seedCachedOfficialBridge(t, entry, buildTime.Add(time.Hour), buildTime, "")
			},
		},
		{
			name:      "pinned content is never stale",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-core") },
			buildTime: buildTime,
			seed: func(t *testing.T, entry RegistryEntry) {
				seedCachedOfficialBridge(t, entry, buildTime.Add(-time.Hour), buildTime, "v1.2.3")
			},
		},
		{
			name:      "no build-time signal keeps cache-first",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-core") },
			buildTime: time.Time{},
			seed: func(t *testing.T, entry RegistryEntry) {
				seedCachedOfficialBridge(t, entry, buildTime.Add(-time.Hour), buildTime, "")
			},
		},
		{
			name:      "legacy cache without metadata proves nothing",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-core") },
			buildTime: buildTime,
			seed: func(t *testing.T, entry RegistryEntry) {
				dir := CachePath(entry)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "bridge.yaml"), []byte("name: old\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
		{
			name:      "corrupt metadata proves nothing",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-core") },
			buildTime: buildTime,
			seed: func(t *testing.T, entry RegistryEntry) {
				dir := CachePath(entry)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "bridge.yaml"), []byte("name: old\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, MetaFileName), []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
		{
			name:      "community bridge has no embedded copy to prefer",
			entry:     func() RegistryEntry { return cacheEntry("community", "owner/community") },
			buildTime: buildTime,
			seed:      func(_ *testing.T, _ RegistryEntry) {},
		},
		{
			name:      "deprecated monolith is not embedded",
			entry:     func() RegistryEntry { return *Default().ByID("csharp-restful") },
			buildTime: buildTime,
			seed:      func(_ *testing.T, _ RegistryEntry) {},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appdir.SetBaseForTesting(t.TempDir())
			t.Cleanup(func() { appdir.SetBaseForTesting("") })
			stubBinaryBuildTime(t, tt.buildTime)

			entry := tt.entry()
			tt.seed(t, entry)
			if got := embeddedCacheIsStale(entry); got != tt.want {
				t.Errorf("embeddedCacheIsStale(%q) = %v, want %v", entry.ID, got, tt.want)
			}
		})
	}
}

// TestEnsureBridgeForceUpdateKeepsRefreshedCache pins the --update-bridges
// workflow across a binary upgrade: the forced update runs before the stale
// drop, applies the newer upstream content, and that refreshed cache (not
// the embedded copy) is what generation then uses.
func TestEnsureBridgeForceUpdateKeepsRefreshedCache(t *testing.T) {
	if !gitAvailable() {
		t.Skip("git not installed")
	}
	// No t.Parallel: the cache base, binaryBuildTimeFn and httpGetBodyFn are globals.
	root := t.TempDir()
	appdir.SetBaseForTesting(root)
	t.Cleanup(func() { appdir.SetBaseForTesting("") })

	remote, src := newRemoteWithBridge(t, root, "main", "")

	entry := *Default().ByID("csharp-core")
	buildTime := time.Now().UTC().Truncate(time.Second)
	stubBinaryBuildTime(t, buildTime)

	cacheDir := CachePath(entry)
	testGit(t, root, "clone", "-q", remote, cacheDir)
	if err := WriteMeta(entry, newMetaFromCache(entry)); err != nil {
		t.Fatal(err)
	}
	// Backdate the acquisition: under the pre-fix order this cache predates
	// the binary and would be dropped before the update could run.
	meta, err := ReadMeta(entry)
	if err != nil || meta == nil {
		t.Fatalf("ReadMeta: meta=%+v err=%v", meta, err)
	}
	meta.ClonedAt = buildTime.Add(-48 * time.Hour)
	meta.LastCheckedAt = buildTime.Add(-48 * time.Hour)
	if err := WriteMeta(entry, meta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "stale-marker.txt"), []byte("cached content"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Publish a newer bridge upstream and point the GitHub probes at it.
	writeBridgeYAML(t, src, "2.0.0")
	testGit(t, src, "add", ".")
	testGit(t, src, "commit", "-q", "-m", "bump version")
	testGit(t, src, "push", "-q", "origin", "main")
	stubGitHubAPI(t, testGit(t, remote, "rev-parse", "HEAD"), "name: b\ncontract_version: 2\n")

	opts := &EnsureOptions{
		Force: true,
		ConfirmUpdate: func(RegistryEntry, *Update) (bool, error) {
			return true, nil
		},
	}
	path, err := EnsureBridge(entry, opts)
	if err != nil {
		t.Fatalf("EnsureBridge(force): %v", err)
	}
	if path != cacheDir {
		t.Fatalf("EnsureBridge = %q, want %q", path, cacheDir)
	}
	data, err := os.ReadFile(filepath.Join(cacheDir, "bridge.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"2.0.0"`) {
		t.Fatalf("cache was not updated to the upstream version: %q", data)
	}
	if !markerPresent(t, cacheDir) {
		t.Fatal("refreshed cache was replaced by the embedded copy")
	}
	after, err := ReadMeta(entry)
	if err != nil || after == nil {
		t.Fatalf("ReadMeta: meta=%+v err=%v", after, err)
	}
	if after.ClonedAt.Before(buildTime) {
		t.Fatalf("applied update did not refresh ClonedAt: %v (binary built %v)", after.ClonedAt, buildTime)
	}
}

func TestPseudoVersionTime(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    string // RFC3339; empty means no result
	}{
		{name: "plain pseudo", version: "v0.8.1-0.20261211185356-e1bf7c6dbdd1", want: "2026-12-11T18:53:56Z"},
		{name: "dirty pseudo", version: "v0.8.1-0.20261211185356-e1bf7c6dbdd1+dirty", want: "2026-12-11T18:53:56Z"},
		{name: "clean tag", version: "v0.8.1"},
		{name: "devel", version: "(devel)"},
		{name: "empty", version: ""},
		{name: "short stamp", version: "v0.8.1-0.20261211-e1bf7c6dbdd1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := pseudoVersionTime(tt.version)
			if tt.want == "" {
				if ok {
					t.Errorf("pseudoVersionTime(%q) = %v, true; want false", tt.version, got)
				}
				return
			}
			if !ok || got.Format(time.RFC3339) != tt.want {
				t.Errorf("pseudoVersionTime(%q) = %v, %v; want %s", tt.version, got, ok, tt.want)
			}
		})
	}
}
