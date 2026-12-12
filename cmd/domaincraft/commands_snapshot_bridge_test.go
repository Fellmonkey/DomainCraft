package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/bridge"
	"github.com/DomainCraft/DomainCraft/internal/snapshot"
)

// TestSnapshotBridgeRefIsStableWithoutAbsolutePath pins the bridge identifier
// persisted in snapshot.json: official bridges are recorded by registry ID
// (from the resolver's monorepo/cache location, however the ref was spelled),
// community bridges as owner/repo@ref exactly as entered, and local paths as
// entered — a relative path stays relative, with no machine-local absolute
// prefix from the resolver's cache/monorepo locations.
func TestSnapshotBridgeRefIsStableWithoutAbsolutePath(t *testing.T) {
	t.Parallel()

	monorepoRest, err := filepath.Abs(filepath.Join("..", "..", "bridges", "csharp", "transport", "rest"))
	if err != nil {
		t.Fatal(err)
	}
	goRestCache := bridge.CachePath(*bridge.Default().ByID("go-rest"))
	csharpRestCache := bridge.CachePath(*bridge.Default().ByID("csharp-rest"))

	tests := []struct {
		name     string
		userRef  string
		resolved string
		want     string
	}{
		{name: "registry ID resolved to monorepo", userRef: "csharp-rest", resolved: monorepoRest, want: "csharp-rest"},
		{name: "registry ID resolved to cache", userRef: "go-rest", resolved: goRestCache, want: "go-rest"},
		{name: "monorepo-relative path of official bridge", userRef: "bridges/csharp/transport/rest", resolved: monorepoRest, want: "csharp-rest"},
		{name: "absolute path of official bridge", userRef: monorepoRest, resolved: monorepoRest, want: "csharp-rest"},
		{name: "cache path alone still derives the ID (fallback)", userRef: csharpRestCache, resolved: csharpRestCache, want: "csharp-rest"},
		{name: "community owner/repo with pin", userRef: "alice/my-bridge@v1.2.3", resolved: `C:\Users\someone\.domaincraft\bridges\alice__my-bridge`, want: "alice/my-bridge@v1.2.3"},
		{name: "community owner/repo without pin", userRef: "alice/my-bridge", resolved: `C:\Users\someone\.domaincraft\bridges\alice__my-bridge`, want: "alice/my-bridge"},
		{name: "local parent-relative path as entered", userRef: "../my-bridge", resolved: "../my-bridge", want: "../my-bridge"},
		{name: "local dot-relative path as entered", userRef: "./my-bridge", resolved: "./my-bridge", want: "./my-bridge"},
		{name: "local absolute path as entered", userRef: `D:\bridges\mine`, resolved: `D:\bridges\mine`, want: `D:\bridges\mine`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := snapshotBridgeRef(tt.userRef, tt.resolved); got != tt.want {
				t.Errorf("snapshotBridgeRef(%q, %q) = %q, want %q", tt.userRef, tt.resolved, got, tt.want)
			}
		})
	}
}

// TestGenerateSnapshotBridgeRefKeepsEnteredRelativePath drives the whole
// generate pipeline with a local bridge addressed by relative path: the
// snapshot must record that relative ref verbatim, never the absolute
// temp-dir path the resolver worked against.
func TestGenerateSnapshotBridgeRefKeepsEnteredRelativePath(t *testing.T) {
	root := t.TempDir()
	bridgeDir := filepath.Join(root, "fixture-bridge")
	mustWriteFile(t, filepath.Join(bridgeDir, "bridge.yaml"),
		"name: fixture-bridge\nversion: \"1.0.0\"\noutput_dir: generated\ntemplates:\n"+
			"  - for: entity\n    source: templates/generated.tmpl\n    target: \"src/{{ .Entity.Name }}.g.txt\"\n")
	mustWriteFile(t, filepath.Join(bridgeDir, "templates", "generated.tmpl"), "generated {{ .Entity.Name }}\n")

	domainPath := filepath.Join(root, "domain.yaml")
	mustWriteFile(t, domainPath, pruneDomainText(pruneEntity("Keep")))
	output := filepath.Join(root, "out")

	// The bridge is addressed relative to the working directory.
	t.Chdir(root)

	oldVersion := version
	version = "dev"
	t.Cleanup(func() { version = oldVersion })

	cmd := newRootCommand()
	var stdout, stderr strings.Builder
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{
		"generate", "--domain", domainPath, "--bridge", "./fixture-bridge",
		"--output", output, "--non-interactive",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("generate: %v\nstderr:\n%s", err, stderr.String())
	}

	snap := readPruneSnapshot(t, output)
	if snap.Bridge != "./fixture-bridge" {
		t.Errorf("snapshot bridge = %q, want entered relative ref %q", snap.Bridge, "./fixture-bridge")
	}
	raw, err := os.ReadFile(snapshot.Path(output))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), root) {
		t.Errorf("snapshot.json leaks the machine-local absolute path %q:\n%s", root, raw)
	}
}
