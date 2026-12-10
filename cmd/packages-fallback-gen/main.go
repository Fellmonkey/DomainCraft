//go:build !js && !wasm

// Regenerates internal/renderer/packages_fallback.json: pinned NuGet
// versions per package ID for the browser (js/wasm) renderer, which cannot
// resolve versions over the network. Run manually at release time:
//
//	go run ./cmd/packages-fallback-gen
//
// The checked-in JSON is the source of truth for wasm builds; the coverage
// test in internal/renderer fails when a bundled bridge declares a package
// ID with no fallback entry. Versions are resolved through the same
// latest-stable-per-framework-major selection the CLI uses.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/DomainCraft/DomainCraft/internal/packages"
	"go.yaml.in/yaml/v3"
)

// csharpChain is the bundled C# chain in base-first order. Keep in sync
// with bridges/csharp layout; the coverage test asserts every ID declared
// by bundled bridges has a fallback entry, so a missed layer fails CI.
var csharpChain = []string{
	"bridges/csharp/core",
	"bridges/csharp/domain",
	"bridges/csharp/persistence/efcore",
	"bridges/csharp/transport/rest",
}

var frameworks = []string{"net9.0", "net10.0"}

type bridgeManifest struct {
	RegistryPackages map[string]string `yaml:"registry_packages"`
	RegistryURL      string            `yaml:"registry_url"`
}

type fallbackFile struct {
	GeneratedAt string              `json:"generated_at"`
	Source      string              `json:"source"`
	Packages    map[string][]string `json:"packages"`
}

func main() {
	root := flag.String("root", ".", "repository root containing bridges/")
	out := flag.String("out", "internal/renderer/packages_fallback.json", "output path (relative to root)")
	flag.Parse()

	merged := make(map[string]string)
	registryURL := ""
	for i, dir := range csharpChain {
		data, err := os.ReadFile(filepath.Join(*root, dir, "bridge.yaml")) //nolint:gosec // maintainer tool; dir is a fixed repo-relative chain under --root
		if err != nil {
			fatalf("read %s: %v", dir, err)
		}
		var m bridgeManifest
		if err := yaml.Unmarshal(data, &m); err != nil {
			fatalf("parse %s/bridge.yaml: %v", dir, err)
		}
		maps.Copy(merged, m.RegistryPackages)
		if i == len(csharpChain)-1 && m.RegistryURL != "" {
			registryURL = m.RegistryURL
		}
	}
	if registryURL == "" {
		// Mirror the renderer: adapter first, then any base with a URL.
		for _, dir := range slices.Backward(csharpChain) {
			data, err := os.ReadFile(filepath.Join(*root, dir, "bridge.yaml")) //nolint:gosec // maintainer tool; dir is a fixed repo-relative chain under --root
			if err != nil {
				fatalf("read %s: %v", dir, err)
			}
			var m bridgeManifest
			if err := yaml.Unmarshal(data, &m); err != nil {
				fatalf("parse %s/bridge.yaml: %v", dir, err)
			}
			if m.RegistryURL != "" {
				registryURL = m.RegistryURL
				break
			}
		}
	}
	if registryURL == "" {
		fatalf("no registry_url in csharp chain")
	}

	ids := make([]string, 0, len(merged))
	seen := make(map[string]bool)
	for _, id := range merged {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)

	pkgs := make(map[string][]string, len(ids))
	for _, id := range ids {
		versionSet := make(map[string]bool)
		for _, fw := range frameworks {
			v, err := packages.ResolveVersionForFramework(registryURL, id, fw)
			if err != nil {
				fatalf("resolve %s for %s: %v", id, fw, err)
			}
			versionSet[v] = true
		}
		versions := make([]string, 0, len(versionSet))
		for v := range versionSet {
			versions = append(versions, v)
		}
		slices.SortFunc(versions, func(a, b string) int {
			switch {
			case packages.VersionGreater(a, b):
				return 1
			case packages.VersionGreater(b, a):
				return -1
			default:
				return 0
			}
		})
		pkgs[id] = versions
		fmt.Fprintf(os.Stderr, "%s: %v\n", id, versions)
	}

	doc := fallbackFile{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Source:      registryURL,
		Packages:    pkgs,
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fatalf("marshal: %v", err)
	}
	outPath := filepath.Join(*root, *out)
	if err := os.WriteFile(outPath, append(data, '\n'), 0o644); err != nil { //nolint:gosec // checked-in generated JSON uses the repo's 0644 convention
		fatalf("write %s: %v", outPath, err)
	}
	fmt.Fprintf(os.Stderr, "wrote %s (%d packages)\n", outPath, len(pkgs))
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "packages-fallback-gen: "+format+"\n", args...)
	os.Exit(1)
}
