package renderer

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/DomainCraft/DomainCraft/internal/ir"
)

// packages_fallback.json pins NuGet versions per package ID for the
// browser (js/wasm) renderer, which cannot resolve versions over the
// network. Regenerate with `make regenerate-packages-fallback` (or
// `go run ./cmd/packages-fallback-gen`) at release time; the coverage test
// in packages_fallback_test.go fails when a bundled bridge declares a
// package ID with no entry here.
//
//go:embed packages_fallback.json
var fallbackJSON []byte

type fallbackData struct {
	GeneratedAt string              `json:"generated_at"`
	Packages    map[string][]string `json:"packages"`
}

var parsedFallback = sync.OnceValues(func() (fallbackData, error) {
	var data fallbackData
	err := json.Unmarshal(fallbackJSON, &data)
	if data.Packages == nil {
		data.Packages = map[string][]string{}
	}
	return data, err
})

// FallbackPackages returns pinned versions for every registry package in
// this renderer's chain, selected for the project's framework with the
// same latest-stable-at-or-below-major rule the native resolver uses
// (internal/packages is deliberately not imported here: it pulls
// network/clone code into the wasm binary — see findEmbeddedBridge).
// Unknown package IDs simply stay absent (templates render "").
func (r *Renderer) FallbackPackages(project *ir.Project) map[string]string {
	merged := make(map[string]string)
	for _, src := range r.sources {
		maps.Copy(merged, src.config.RegistryPackages)
	}
	if len(merged) == 0 {
		return nil
	}
	data, err := parsedFallback()
	if err != nil || len(data.Packages) == 0 {
		return nil
	}
	framework := r.targetFramework(project)
	major := fallbackFrameworkMajor(framework)
	result := make(map[string]string, len(merged))
	for _, key := range slices.Sorted(maps.Keys(merged)) {
		versions := data.Packages[merged[key]]
		if v := fallbackLatestStable(versions, major); v != "" {
			result[key] = v
		} else if v := fallbackLatestStable(versions, 0); v != "" {
			result[key] = v
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// fallbackFrameworkMajor mirrors packages.MaxMajorForFramework.
func fallbackFrameworkMajor(framework string) int {
	if !strings.HasPrefix(framework, "net") {
		return 0
	}
	major := strings.TrimPrefix(framework, "net")
	if i := strings.IndexAny(major, ".-+ "); i >= 0 {
		major = major[:i]
	}
	return fallbackNumericPrefix(major)
}

func fallbackNumericPrefix(component string) int {
	i := 0
	for i < len(component) && component[i] >= '0' && component[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0
	}
	n, err := strconv.ParseInt(component[:i], 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return int(n)
}

// fallbackLatestStable mirrors packages.latestStable (stable = no prerelease
// dash; maxMajor <= 0 means uncapped).
func fallbackLatestStable(versions []string, maxMajor int) string {
	best := ""
	for _, v := range versions {
		if strings.Contains(v, "-") {
			continue
		}
		if maxMajor > 0 && fallbackNumericPrefix(v) > maxMajor {
			continue
		}
		if best == "" || fallbackVersionGreater(v, best) {
			best = v
		}
	}
	return best
}

// fallbackVersionGreater mirrors packages.VersionGreater (dotted-numeric).
func fallbackVersionGreater(a, b string) bool {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	maxLen := max(len(aParts), len(bParts))
	for i := range maxLen {
		var ai, bi int
		if i < len(aParts) {
			ai = fallbackNumericPrefix(aParts[i])
		}
		if i < len(bParts) {
			bi = fallbackNumericPrefix(bParts[i])
		}
		if ai > bi {
			return true
		}
		if ai < bi {
			return false
		}
	}
	return false
}
