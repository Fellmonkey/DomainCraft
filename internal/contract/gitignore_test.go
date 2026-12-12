package contract

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/renderer"
	"github.com/DomainCraft/DomainCraft/internal/seed"
)

// renderChainToDir renders proj through a resolved bridge chain into out and
// returns the renderer manifest.
func renderChainToDir(t *testing.T, chain []string, proj *ir.Project, out string) []renderer.RenderedFile {
	t.Helper()
	r, err := renderer.New(chain[0], nil)
	if err != nil {
		t.Fatalf("renderer.New(%s): %v", chain[0], err)
	}
	if len(chain) > 1 {
		bases := slices.Clone(chain[1:])
		slices.Reverse(bases)
		if err := r.AttachBases(bases); err != nil {
			t.Fatalf("AttachBases(%v): %v", bases, err)
		}
	}
	r.SetSeedData(seed.Normalize(proj))
	r.SetMockData(seed.Generate(proj, seed.Options{}))
	_, manifest, err := r.Render(proj, out)
	if err != nil {
		t.Fatalf("Render(%s): %v", chain[0], err)
	}
	return manifest
}

// TestBridgesGenerateGitignore guards the scaffold-once .gitignore both
// backend transports emit: DomainCraft state (.domaincraft/), local env
// files with dev secrets (.env, .env.* except .env.example) and the stack's
// build artifacts stay out of git, and a developer-edited .gitignore is
// never overwritten by regeneration (overwrite: false).
func TestBridgesGenerateGitignore(t *testing.T) {
	t.Parallel()
	proj := loadGoldenProject(t)

	common := []string{".domaincraft/", ".env", ".env.*", "!.env.example"}
	tests := []struct {
		id   string
		want []string
	}{
		{id: "csharp-rest", want: append(slices.Clone(common), "bin/", "obj/", "TestResults/", "*.user")},
		{id: "go-rest", want: append(slices.Clone(common), "/bin/", "*.exe")},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			t.Parallel()
			out := t.TempDir()
			chain := resolveChain(t, bridgeDir(t, tt.id))

			manifest := renderChainToDir(t, chain, proj, out)
			var gitignoreEntry *renderer.RenderedFile
			for i := range manifest {
				if manifest[i].Path == ".gitignore" {
					gitignoreEntry = &manifest[i]
					break
				}
			}
			if gitignoreEntry == nil {
				t.Fatalf("%s manifest has no .gitignore entry; files in out: %v", tt.id, manifestPaths(manifest))
			}
			if !gitignoreEntry.Custom {
				t.Errorf("%s .gitignore manifest entry Custom = false, want true (overwrite: false)", tt.id)
			}

			content := readGitignore(t, out)
			for _, want := range tt.want {
				if !hasGitignoreLine(content, want) {
					t.Errorf("%s .gitignore missing line %q:\n%s", tt.id, want, content)
				}
			}

			// Scaffold-once: a developer-edited .gitignore survives regeneration.
			custom := "# mine\n"
			if err := os.WriteFile(filepath.Join(out, ".gitignore"), []byte(custom), 0o644); err != nil {
				t.Fatal(err)
			}
			renderChainToDir(t, chain, proj, out)
			if got := readGitignore(t, out); got != custom {
				t.Errorf("%s regeneration overwrote a custom .gitignore: got %q, want %q", tt.id, got, custom)
			}
		})
	}
}

func manifestPaths(manifest []renderer.RenderedFile) []string {
	paths := make([]string, 0, len(manifest))
	for _, f := range manifest {
		paths = append(paths, f.Path)
	}
	return paths
}

func readGitignore(t *testing.T, out string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(out, ".gitignore"))
	if err != nil {
		t.Fatalf("read generated .gitignore: %v", err)
	}
	return string(data)
}

func hasGitignoreLine(content, want string) bool {
	for line := range strings.Lines(content) {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
