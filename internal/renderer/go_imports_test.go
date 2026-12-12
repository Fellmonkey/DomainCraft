package renderer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestGoRestConditionalImports is the regression check for generated Go
// projects that failed `go build ./...` with unused imports on plain feature
// combinations (auth without OAuth providers, a string or missing role on
// the auth entity, no auth at all, file fields without auth). Imports are
// asserted iff the symbol is used, per template condition:
//
//   - auth_http: context/subtle/fmt/url/time only with OAuth providers,
//     encoding/json only with providers or the refresh endpoints;
//   - entity_http: the internal/domain import only for an enum role field
//     on the auth entity (the only domain.* use);
//   - files_http: crypto/sha256 + encoding/hex only with auth (fileOwnerTag);
//   - httputil: context only with auth (withClaims);
//   - domain ports: errors only with auth (the sentinel vars).
func TestGoRestConditionalImports(t *testing.T) {
	type importCheck struct {
		file string
		path string
		want bool // import present?
	}
	type caseDef struct {
		name       string
		yaml       string
		checks     []importCheck
		absentFile string
	}

	authEnum := `
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      role: enum(UserRole) [default:User]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
`
	plainHead := "project:\n  name: %s\ndatabase: postgresql\nenums:\n  UserRole:\n    - Admin\n    - User\n"

	cases := []caseDef{
		{
			name: "auth-plain-enum-role",
			yaml: fmt.Sprintf(plainHead, "Plainapp") + authEnum,
			checks: []importCheck{
				{"internal/httpapi/auth.go", "context", false},
				{"internal/httpapi/auth.go", "crypto/subtle", false},
				{"internal/httpapi/auth.go", "encoding/json", false},
				{"internal/httpapi/auth.go", "fmt", false},
				{"internal/httpapi/auth.go", "net/url", false},
				{"internal/httpapi/auth.go", "time", false},
				{"internal/httpapi/auth.go", "errors", true},
				{"internal/httpapi/auth.go", "plainapp/internal/domain", true},
				{"internal/httpapi/user.go", "plainapp/internal/domain", true},
				{"internal/domain/ports.go", "errors", true},
			},
		},
		{
			name: "auth-string-role",
			yaml: `project:
  name: Stringapp
database: postgresql
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      role: string [required, default:"User"]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
`,
			checks: []importCheck{
				{"internal/httpapi/user.go", "stringapp/internal/domain", false},
				{"internal/httpapi/auth.go", "context", false},
				{"internal/httpapi/auth.go", "time", false},
			},
		},
		{
			name: "auth-no-role",
			yaml: `project:
  name: Noroleapp
database: postgresql
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
`,
			checks: []importCheck{
				{"internal/httpapi/user.go", "noroleapp/internal/domain", false},
				{"internal/httpapi/auth.go", "encoding/json", false},
			},
		},
		{
			name: "auth-refresh-no-providers",
			yaml: fmt.Sprintf(plainHead, "Refreshapp") + authEnum + `  endpoints:
    refresh: true
`,
			// Cookie refresh (stage 3 of the cookie contract) uses fmt/time/url
			// in the refresh+logout handlers even without OAuth providers.
			checks: []importCheck{
				{"internal/httpapi/auth.go", "io", true},
				{"internal/httpapi/auth.go", "encoding/json", true},
				{"internal/httpapi/auth.go", "context", false},
				{"internal/httpapi/auth.go", "crypto/subtle", false},
				{"internal/httpapi/auth.go", "fmt", true},
				{"internal/httpapi/auth.go", "net/url", true},
				{"internal/httpapi/auth.go", "time", true},
			},
		},
		{
			name: "auth-oauth-no-refresh",
			yaml: fmt.Sprintf(plainHead, "Oauthapp") + authEnum + `  providers: [google]
`,
			checks: []importCheck{
				{"internal/httpapi/auth.go", "context", true},
				{"internal/httpapi/auth.go", "crypto/subtle", true},
				{"internal/httpapi/auth.go", "encoding/json", true},
				{"internal/httpapi/auth.go", "fmt", true},
				{"internal/httpapi/auth.go", "net/url", true},
				{"internal/httpapi/auth.go", "time", true},
			},
		},
		{
			name: "no-auth",
			yaml: `project:
  name: Noauthapp
database: postgresql
entities:
  Widget:
    fields:
      id: uuid [primary]
      name: string [required, max:255]
`,
			absentFile: "internal/httpapi/auth.go",
			checks: []importCheck{
				{"internal/domain/ports.go", "errors", false},
				{"internal/httpapi/httputil.go", "context", false},
				{"internal/httpapi/httputil.go", "encoding/json", true},
			},
		},
		{
			name: "files-no-auth",
			yaml: `project:
  name: Filesapp
database: postgresql
entities:
  Doc:
    fields:
      id: uuid [primary]
      title: string [required]
      attachment: file [optional]
`,
			checks: []importCheck{
				{"internal/httpapi/files.go", "crypto/sha256", false},
				{"internal/httpapi/files.go", "encoding/hex", false},
				{"internal/domain/ports.go", "errors", false},
				{"internal/httpapi/httputil.go", "context", false},
			},
		},
		{
			name: "files-with-auth",
			yaml: `project:
  name: Filesauthapp
database: postgresql
enums:
  UserRole:
    - Admin
    - User
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      role: enum(UserRole) [default:User]
  Doc:
    fields:
      id: uuid [primary]
      title: string [required]
      attachment: file [optional]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
`,
			checks: []importCheck{
				{"internal/httpapi/files.go", "crypto/sha256", true},
				{"internal/httpapi/files.go", "encoding/hex", true},
			},
		},
	}

	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema, err := parser.ParseYAML([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			project, err := ir.Build(schema)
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
			if tc.absentFile != "" {
				if _, ok := byPath[tc.absentFile]; ok {
					t.Errorf("generated %s must not exist in this combination", tc.absentFile)
				}
			}
			for _, chk := range tc.checks {
				src, ok := byPath[chk.file]
				if !ok {
					t.Errorf("generated %s is missing", chk.file)
					continue
				}
				got := hasImport(src, chk.path)
				if got != chk.want {
					t.Errorf("%s: import %q present=%v, want %v\nimport block:\n%s", chk.file, chk.path, got, chk.want, importBlock(src))
				}
			}
		})
	}
}

// importBlock returns the first import(...) block of a generated Go file.
func importBlock(src string) string {
	start := strings.Index(src, "import (")
	if start < 0 {
		return ""
	}
	end := strings.Index(src[start:], "\n)")
	if end < 0 {
		return src[start:]
	}
	return src[start : start+end+2]
}

// hasImport reports whether the file's import block imports path.
func hasImport(src, path string) bool {
	return strings.Contains(importBlock(src), `"`+path+`"`)
}
