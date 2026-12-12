package renderer

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestCORSDenyByDefaultWhenOriginsEmpty is the regression check for audit
// P2#11: with no CORS origins configured, both generated stacks used to
// allow every origin unconditionally. The fixed contract is identical in
// both stacks:
//
//   - origins set (allowlist or an explicit "*") -> unchanged behavior;
//   - origins empty/missing + development environment -> the previous
//     allow-all (still WITHOUT credentials) plus a loud startup warning;
//   - origins empty/missing outside development -> deny-all (no origin is
//     allowed) plus a loud startup warning.
func TestCORSDenyByDefaultWhenOriginsEmpty(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cors string // project.cors block, "" = missing entirely
	}{
		{name: "missing", cors: ""},
		{name: "empty origins", cors: "  cors:\n    enabled: true\n"},
		{name: "allowlist", cors: "  cors:\n    enabled: true\n    origins: [\"https://app.example.com\"]\n"},
		{name: "explicit wildcard", cors: "  cors:\n    enabled: true\n    origins: [\"*\"]\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			project := corsTestProject(t, tc.cors)
			fsys := os.DirFS(filepath.Join("..", "..", "bridges"))

			csFiles := renderChainFiles(t, fsys, []string{
				"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest",
			}, project)
			csSrc, ok := csFiles["src/WebApi/Extensions/ServiceCollectionExtensions.g.cs"]
			if !ok {
				t.Fatal("generated ServiceCollectionExtensions.g.cs is missing")
			}
			corsRegion := corsRegionOf(t, csSrc, "// CORS")

			goFiles := renderChainFiles(t, fsys, []string{
				"go/core", "go/domain", "go/persistence", "go/rest",
			}, project)
			mwSrc, ok := goFiles["internal/httpapi/middleware.go"]
			if !ok {
				t.Fatal("generated internal/httpapi/middleware.go is missing")
			}
			cfgSrc, ok := goFiles["internal/config/config.go"]
			if !ok {
				t.Fatal("generated internal/config/config.go is missing")
			}

			switch tc.name {
			case "missing", "empty origins":
				assertCSDenyByDefault(t, corsRegion)
				assertGoDenyByDefault(t, mwSrc)
				if strings.Contains(cfgSrc, "CORS_ALLOWED_ORIGINS\", \"") {
					t.Errorf("go config must not bake a default origin when none is declared:\n%s", cfgSrc)
				}
			case "allowlist":
				assertCSOriginsUnchanged(t, corsRegion, "https://app.example.com")
				assertGoOriginsUnchanged(t, mwSrc, cfgSrc, "https://app.example.com")
			case "explicit wildcard":
				assertCSOriginsUnchanged(t, corsRegion, "*")
				assertGoOriginsUnchanged(t, mwSrc, cfgSrc, "*")
			}
		})
	}
}

func corsTestProject(t *testing.T, corsBlock string) *ir.Project {
	t.Helper()
	yamlText := `project:
  name: Shop
` + corsBlock + `database: postgresql
entities:
  Product:
    fields:
      id: uuid [primary]
      title: string [required, max:255]
`
	schema, err := parser.ParseYAML([]byte(yamlText))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func renderChainFiles(t *testing.T, fsys fs.FS, chain []string, project *ir.Project) map[string]string {
	t.Helper()
	r, err := NewFromFS(fsys, chain, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]string, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Content
	}
	return byPath
}

// corsRegionOf cuts the CORS registration out of the C# service extensions
// so assertions about the policy branches cannot be fooled by matching text
// elsewhere in the file.
func corsRegionOf(t *testing.T, src, marker string) string {
	t.Helper()
	start := strings.Index(src, marker)
	if start < 0 {
		t.Fatalf("CORS block (%q) not found in generated C#:\n%s", marker, src)
	}
	rest := src[start:]
	if end := strings.Index(rest, "\n        return services;"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

func assertCSDenyByDefault(t *testing.T, corsRegion string) {
	t.Helper()
	for _, want := range []string{
		"environment.IsDevelopment()",
		"CORS allow-all is active (development only)",
		"SetIsOriginAllowed(_ => false)",
		"policy.AllowAnyOrigin()",
	} {
		if !strings.Contains(corsRegion, want) {
			t.Errorf("generated C# CORS policy is missing %q:\n%s", want, corsRegion)
		}
	}
	devAt := strings.Index(corsRegion, "environment.IsDevelopment()")
	allowAt := strings.Index(corsRegion, "policy.AllowAnyOrigin()")
	denyAt := strings.Index(corsRegion, "SetIsOriginAllowed(_ => false)")
	if devAt >= 0 && allowAt >= 0 && denyAt >= 0 && (devAt >= allowAt || allowAt >= denyAt) {
		t.Errorf("C# CORS branches out of order (dev=%d, allow-all=%d, deny-all=%d):\n%s", devAt, allowAt, denyAt, corsRegion)
	}
	// Credentials guard: the development allow-all and deny-all branches
	// must never allow credentials (only the runtime/compile-time
	// allowlist branches may).
	if envAt := strings.Index(corsRegion, "environment.IsDevelopment()"); envAt >= 0 &&
		strings.Contains(corsRegion[envAt:], "AllowCredentials") {
		t.Errorf("generated C# env-dependent CORS branches must not allow credentials:\n%s", corsRegion[envAt:])
	}
}

func assertCSOriginsUnchanged(t *testing.T, corsRegion, origin string) {
	t.Helper()
	if !strings.Contains(corsRegion, `"`+origin+`"`) {
		t.Errorf("generated C# CORS policy is missing declared origin %q:\n%s", origin, corsRegion)
	}
	if strings.Contains(corsRegion, "SetIsOriginAllowed(_ => false)") {
		t.Errorf("declared origins must not produce a deny-all policy:\n%s", corsRegion)
	}
	if !strings.Contains(corsRegion, "AllowCredentials") {
		t.Errorf("allowlist CORS policy must keep AllowCredentials:\n%s", corsRegion)
	}
}

func assertGoDenyByDefault(t *testing.T, mwSrc string) {
	t.Helper()
	corsStart := strings.Index(mwSrc, "func CORS(")
	if corsStart < 0 {
		t.Fatalf("generated CORS middleware not found:\n%s", mwSrc)
	}
	corsSrc := mwSrc[corsStart:]
	if end := strings.Index(corsSrc, "// filterPreflightHeaders"); end >= 0 {
		corsSrc = corsSrc[:end]
	}
	for _, want := range []string{
		`os.Getenv("APP_ENV") == "development"`,
		"CORS allow-all is active (development only)",
		"CORS deny-all is active",
		"originAllowed(origins, origin, allowAll)",
		"func originAllowed(origins []string, origin string, allowAll bool)",
		"return allowAll, allowAll",
	} {
		if !strings.Contains(mwSrc, want) {
			t.Errorf("generated Go CORS middleware is missing %q:\n%s", want, mwSrc)
		}
	}
	// Credentials guard: credentials are set only for an explicitly
	// echoed origin, never on the wildcard (allow-all) branch.
	wildAt := strings.Index(corsSrc, "if wildcard {")
	if wildAt < 0 {
		t.Fatalf("generated Go CORS wildcard branch not found:\n%s", corsSrc)
	}
	elseAt := strings.Index(corsSrc[wildAt:], "} else {")
	if elseAt < 0 {
		t.Fatalf("generated Go CORS wildcard else branch not found:\n%s", corsSrc)
	}
	if strings.Contains(corsSrc[wildAt:wildAt+elseAt], "Allow-Credentials") {
		t.Errorf("generated Go CORS wildcard branch must not allow credentials:\n%s", corsSrc)
	}
	if !strings.Contains(corsSrc, `Access-Control-Allow-Credentials", "true"`) {
		t.Errorf("generated Go CORS allowlist branch must keep credentials:\n%s", corsSrc)
	}
}

func assertGoOriginsUnchanged(t *testing.T, mwSrc, cfgSrc, origin string) {
	t.Helper()
	if !strings.Contains(mwSrc, `o == origin || o == "*"`) {
		t.Errorf("generated Go originAllowed must keep the declared-origin loop:\n%s", mwSrc)
	}
	if !strings.Contains(cfgSrc, `CORS_ALLOWED_ORIGINS", "`+origin+`"`) {
		t.Errorf("generated Go config is missing declared origin %q as the baked default:\n%s", origin, cfgSrc)
	}
}
