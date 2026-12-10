// Package embeddedbridge resolves `extends:` chains entirely inside an
// embedded bridge tree (the `//go:embed bridges` FS). No clone, cache or
// network access exists here by construction.
//
// The package is deliberately separate from internal/bridge: that package
// pulls in the network-backed clone/update code, which must never reach the
// WASM validator binary. Both the browser (cmd/wasm-validator) and the MCP
// server (internal/mcp) resolve bundled bridges through this one resolver.
package embeddedbridge

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Chain resolves ref (a registry ID such as "csharp-rest", or a path inside
// the embedded tree such as "bridges/csharp/transport/rest") into the
// base-first list of bridge directories an fs-based renderer expects.
func Chain(fsys fs.FS, ref string) ([]string, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, fmt.Errorf("no bridge provided")
	}
	seen := make(map[string]bool)
	chain := make([]string, 0, 4)
	for ref != "" {
		dir, err := Find(fsys, ref)
		if err != nil {
			return nil, err
		}
		if seen[dir] {
			return nil, fmt.Errorf("cyclic bridge chain at %q", ref)
		}
		seen[dir] = true
		manifest, err := fs.ReadFile(fsys, path.Join(dir, "bridge.yaml"))
		if err != nil {
			return nil, fmt.Errorf("read bridge %s: %w", dir, err)
		}
		var meta struct {
			Extends string `yaml:"extends"`
		}
		if err := yaml.Unmarshal(manifest, &meta); err != nil {
			return nil, fmt.Errorf("parse bridge %s: %w", dir, err)
		}
		chain = append(chain, dir)
		ref = meta.Extends
	}
	slices.Reverse(chain)
	return chain, nil
}

// Find resolves a registry ID (the bridge.yaml name) or a path inside the
// embedded tree to its directory. Matching by name avoids importing the
// registry package, which pulls the network-backed clone/update code in.
func Find(fsys fs.FS, ref string) (string, error) {
	clean := path.Clean(filepath.ToSlash(ref))
	candidates := []string{path.Join("bridges", clean)}
	if strings.HasPrefix(clean, "bridges/") {
		candidates = append(candidates, clean)
	}
	for _, dir := range candidates {
		if path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../") {
			continue
		}
		if _, err := fs.Stat(fsys, path.Join(dir, "bridge.yaml")); err == nil {
			return dir, nil
		}
	}
	var found string
	err := fs.WalkDir(fsys, "bridges", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "bridge.yaml" {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil
		}
		var meta struct {
			Name string `yaml:"name"`
		}
		if err := yaml.Unmarshal(data, &meta); err == nil && meta.Name == ref {
			found = path.Dir(p)
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("unknown bridge %q", ref)
	}
	return found, nil
}
