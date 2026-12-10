package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func csharpChainRenderer(t *testing.T) *Renderer {
	t.Helper()
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, []string{
		"csharp/core",
		"csharp/domain",
		"csharp/persistence/efcore",
		"csharp/transport/rest",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFallbackLatestStable(t *testing.T) {
	cases := []struct {
		name     string
		versions []string
		maxMajor int
		want     string
	}{
		{"cap picks highest at or below major", []string{"9.0.10", "10.0.1"}, 10, "10.0.1"},
		{"cap excludes above major", []string{"9.0.10", "10.0.1"}, 9, "9.0.10"},
		{"uncapped picks highest", []string{"9.0.10", "10.0.1"}, 0, "10.0.1"},
		{"prerelease skipped", []string{"10.0.0-rc.1", "9.0.0"}, 10, "9.0.0"},
		{"no fit returns empty", []string{"10.0.0"}, 9, ""},
		{"empty list", nil, 10, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := fallbackLatestStable(c.versions, c.maxMajor); got != c.want {
				t.Fatalf("fallbackLatestStable(%v, %d) = %q, want %q", c.versions, c.maxMajor, got, c.want)
			}
		})
	}
}

func TestFallbackFrameworkMajor(t *testing.T) {
	cases := map[string]int{
		"net10.0":        10,
		"net9.0":         9,
		"netstandard2.0": 0,
		"":               0,
		"aspnetcore8.0":  0,
	}
	for fw, want := range cases {
		if got := fallbackFrameworkMajor(fw); got != want {
			t.Fatalf("fallbackFrameworkMajor(%q) = %d, want %d", fw, got, want)
		}
	}
}

// TestFallbackPackagesCoverage guards the checked-in fallback table: every
// package ID declared by the bundled C# chain must have an entry, or the
// browser preview silently emits Version="" for it again.
func TestFallbackPackagesCoverage(t *testing.T) {
	r := csharpChainRenderer(t)
	data, err := parsedFallback()
	if err != nil {
		t.Fatalf("parse fallback data: %v", err)
	}
	if len(data.Packages) == 0 {
		t.Fatal("fallback data is empty")
	}
	for _, src := range r.sources {
		for key, id := range src.config.RegistryPackages {
			if len(data.Packages[id]) == 0 {
				t.Errorf("package %s (key %s from %s) has no fallback versions; run make regenerate-packages-fallback", id, key, src.dir)
			}
		}
	}
}

func TestFallbackPackagesSelectsByPlatformMajor(t *testing.T) {
	r := csharpChainRenderer(t)
	project := memoryTestProject(t)

	pkgs := r.FallbackPackages(project)
	if len(pkgs) == 0 {
		t.Fatal("FallbackPackages returned nothing for the csharp chain")
	}
	// Default platform resolves through the bridge target_framework (net10.0).
	if v := pkgs["ef_core"]; !strings.HasPrefix(v, "10.") {
		t.Fatalf("ef_core fallback for default platform = %q, want net10 major", v)
	}
	for key, v := range pkgs {
		if v == "" {
			t.Errorf("fallback version for %s is empty", key)
		}
	}

	project.Platform = "net9.0"
	pkgs9 := r.FallbackPackages(project)
	if v := pkgs9["ef_core"]; !strings.HasPrefix(v, "9.") {
		t.Fatalf("ef_core fallback for net9.0 = %q, want net9 major", v)
	}
}
