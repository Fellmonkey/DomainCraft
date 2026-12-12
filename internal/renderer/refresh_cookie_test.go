package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// refreshCookieProject is a JWT-auth model with refresh sessions enabled
// (spec/auth.md): the shape every cookie assertion below renders from.
func refreshCookieProject(t testing.TB) *ir.Project {
	t.Helper()
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
  cors:
    enabled: true
    origins: ["http://localhost:5173"]
database: postgresql
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      role: string [default:User]
auth:
  type: jwt
  entity: User
  roles: [Admin, User]
  endpoints:
    login: true
    register: true
    me: true
    setup: true
    refresh: true
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func renderChainMemory(t testing.TB, paths ...string) []MemoryFile {
	t.Helper()
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Packages are caller-supplied (empty = no versions inlined): rendering
	// must stay offline and hermetic.
	files, err := r.RenderMemory(refreshCookieProject(t), map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func findRendered(t testing.TB, files []MemoryFile, suffix string) string {
	t.Helper()
	for _, f := range files {
		if strings.HasSuffix(f.Path, suffix) {
			return f.Content
		}
	}
	t.Fatalf("no rendered file with suffix %q", suffix)
	return ""
}

func assertContains(t testing.TB, content, want string) {
	t.Helper()
	if !strings.Contains(content, want) {
		t.Errorf("generated code missing %q", want)
	}
}

func assertNotContains(t testing.TB, content, unwanted string) {
	t.Helper()
	if strings.Contains(content, unwanted) {
		t.Errorf("generated code still contains %q (cookie contract violated)", unwanted)
	}
}

// The refresh token must travel only in the httpOnly dc_refresh cookie
// (spec/auth.md): generated servers set it with the hardened flags and
// never return it in a body; the generated TS client keeps the access
// token in memory and refreshes by cookie. Before the cookie contract
// both servers returned `refreshToken` in JSON and the client persisted
// both tokens in localStorage.
func TestRefreshCookiesAndInMemoryAccessToken(t *testing.T) {
	// --- C# server: cookie flags + Origin CSRF check, no body token ---
	csharp := findRendered(t, renderChainMemory(t,
		"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest",
	), "Controller.g.cs")
	if csharp == "" {
		t.Fatal("generated C# auth controller is empty")
	}
	for _, want := range []string{
		`RefreshCookieName = "dc_refresh"`,
		"HttpOnly = true",
		"SameSiteMode.Lax",
		"X-Forwarded-Proto",
		`Path = "/api/user"`,
		"Cross-origin refresh is not allowed",
		"ClearRefreshCookie",
	} {
		assertContains(t, csharp, want)
	}
	assertNotContains(t, csharp, "new { token, refreshToken }")

	// --- Go server: same cookie, same contract ---
	goAuth := findRendered(t, renderChainMemory(t,
		"go/core", "go/domain", "go/persistence", "go/rest",
	), "httpapi/auth.go")
	for _, want := range []string{
		`refreshCookieName = "dc_refresh"`,
		"HttpOnly: true",
		"SameSiteLaxMode",
		"RefreshTokenTTL",
		"/api/user",
		"refreshOriginAllowed",
		"Cross-origin refresh is not allowed",
	} {
		assertContains(t, goAuth, want)
	}
	assertNotContains(t, goAuth, `"refreshToken"`)

	// --- TypeScript client (react chain): memory-only access token,
	// cookie refresh, no localStorage token writes, no body types ---
	tsFiles := renderChainMemory(t, "typescript/core", "typescript/client", "typescript/react")
	client := findRendered(t, tsFiles, "/client.ts")
	assertNotContains(t, client, "localStorage.setItem")
	assertNotContains(t, client, "export function setRefreshToken")
	assertNotContains(t, client, "export function getRefreshToken")
	assertContains(t, client, `credentials: "include"`)

	types := findRendered(t, tsFiles, "/types.ts")
	assertNotContains(t, types, "refreshToken?:")
	assertNotContains(t, types, "interface RefreshRequest")

	reactAuth := findRendered(t, tsFiles, "/auth.ts")
	assertNotContains(t, reactAuth, "getRefreshToken")
	assertNotContains(t, reactAuth, "res.refreshToken")

	// --- Vue adapter consumes the same client surface ---
	vueFiles := renderChainMemory(t, "typescript/core", "typescript/client", "typescript/vue")
	vueAuth := findRendered(t, vueFiles, "/auth.ts")
	assertNotContains(t, vueAuth, "getRefreshToken")
	assertNotContains(t, vueAuth, "setRefreshToken")
	assertContains(t, vueAuth, `credentials: "include"`)
}
