package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/seed"
)

// TestComposeSecretsFailClosed is the regression check for the public
// dev-secrets shipped in the generated docker-compose files (security audit
// P1#2/#12/#15/#16): POSTGRES_PASSWORD=postgres and a fixed JWT secret that
// passed the startup length-only fail-fast. Both stacks' compose files must
// require ${VAR:?…} interpolation (compose refuses to start without the env),
// the startup code must denylist the old public JWT stub, and the C#
// appsettings default must not enable Include Error Detail.
func TestComposeSecretsFailClosed(t *testing.T) {
	project := kitchenSinkProject(t)

	t.Run("csharp-rest", func(t *testing.T) {
		byPath := renderBridgeFiles(t, []string{"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest"}, project)

		compose := mustFile(t, byPath, "docker-compose.yml")
		for _, want := range []string{
			"${POSTGRES_PASSWORD:?POSTGRES_PASSWORD env var is required}",
			"${Jwt__Secret:?Jwt__Secret env var is required}",
		} {
			if !strings.Contains(compose, want) {
				t.Errorf("docker-compose.yml missing fail-closed interpolation %q:\n%s", want, compose)
			}
		}
		if n := strings.Count(compose, "${POSTGRES_PASSWORD:?"); n < 2 {
			t.Errorf("docker-compose.yml interpolates POSTGRES_PASSWORD %d times, want >=2 (service env + connection string):\n%s", n, compose)
		}
		for _, literal := range []string{
			"YourSuperSecretKeyThatIsAtLeast32CharactersLong!",
			"POSTGRES_PASSWORD: postgres",
			"Password=postgres",
		} {
			if strings.Contains(compose, literal) {
				t.Errorf("docker-compose.yml still contains literal dev-secret %q:\n%s", literal, compose)
			}
		}

		startup := mustFile(t, byPath, "src/WebApi/Extensions/ServiceCollectionExtensions.g.cs")
		for _, want := range []string{
			`jwtSecret == "YourSuperSecretKeyThatIsAtLeast32CharactersLong!"`,
			"string.IsNullOrEmpty(jwtSecret)",
			"jwtSecret.Length < 32",
			`ValidAlgorithms = ["HS256"]`,
		} {
			if !strings.Contains(startup, want) {
				t.Errorf("ServiceCollectionExtensions.g.cs missing %q", want)
			}
		}

		appsettings := mustFile(t, byPath, "src/WebApi/appsettings.json")
		if strings.Contains(appsettings, "Include Error Detail") {
			t.Errorf("appsettings.json must not enable Include Error Detail:\n%s", appsettings)
		}
	})

	t.Run("go-rest", func(t *testing.T) {
		byPath := renderBridgeFiles(t, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, project)

		compose := mustFile(t, byPath, "docker-compose.yml")
		for _, want := range []string{
			"${POSTGRES_PASSWORD:?POSTGRES_PASSWORD env var is required}",
			"${JWT_SECRET:?JWT_SECRET env var is required}",
		} {
			if !strings.Contains(compose, want) {
				t.Errorf("docker-compose.yml missing fail-closed interpolation %q:\n%s", want, compose)
			}
		}
		if n := strings.Count(compose, "${POSTGRES_PASSWORD:?"); n < 2 {
			t.Errorf("docker-compose.yml interpolates POSTGRES_PASSWORD %d times, want >=2 (service env + DATABASE_URL):\n%s", n, compose)
		}
		for _, literal := range []string{
			"YourSuperSecretKeyThatIsAtLeast32CharactersLong!",
			"POSTGRES_PASSWORD: postgres",
			"postgres:postgres@",
		} {
			if strings.Contains(compose, literal) {
				t.Errorf("docker-compose.yml still contains literal dev-secret %q:\n%s", literal, compose)
			}
		}

		app := mustFile(t, byPath, "internal/app/app.go")
		for _, want := range []string{
			`cfg.JWTSecret == "YourSuperSecretKeyThatIsAtLeast32CharactersLong!"`,
			`cfg.JWTSecret == ""`,
			"len(cfg.JWTSecret) < 32",
		} {
			if !strings.Contains(app, want) {
				t.Errorf("internal/app/app.go missing %q", want)
			}
		}

		middleware := mustFile(t, byPath, "internal/httpapi/middleware.go")
		if !strings.Contains(middleware, "Strict-Transport-Security") {
			t.Errorf("internal/httpapi/middleware.go missing Strict-Transport-Security HSTS header")
		}
	})
}

func kitchenSinkProject(t testing.TB) *ir.Project {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "compliance-suite", "kitchen-sink.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	schema, err := parser.ParseYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func renderBridgeFiles(t testing.TB, paths []string, project *ir.Project) map[string]string {
	t.Helper()
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Kitchen-sink carries seed data: seed templates dereference .SeedData, so
	// set the same normalized seed/mock the disk renderer + goldens use.
	r.SetSeedData(seed.Normalize(project))
	r.SetMockData(seed.Generate(project, seed.Options{}))
	files, err := r.RenderMemory(project, nil)
	if err != nil {
		t.Fatalf("RenderMemory(%v): %v", paths, err)
	}
	byPath := make(map[string]string, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Content
	}
	return byPath
}

func mustFile(t testing.TB, byPath map[string]string, path string) string {
	t.Helper()
	content, ok := byPath[path]
	if !ok {
		t.Fatalf("generated file %s is missing", path)
	}
	return content
}
