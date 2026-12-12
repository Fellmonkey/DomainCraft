package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestGoRestBcryptCostMatchesCSharp pins password-hash parity between the
// Go and C# stacks: Go minted hashes at bcrypt.DefaultCost (10) while the
// C# bridge's BcryptPasswordHasher uses work factor 12. New Go hashes — and
// the anti-enumeration dummy, whose compare must cost the same — use the
// shared cost 12.
func TestGoRestBcryptCostMatchesCSharp(t *testing.T) {
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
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
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}

	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	var authn string
	for _, f := range files {
		if f.Path == "internal/authn/authn.go" {
			authn = f.Content
		}
	}
	if authn == "" {
		t.Fatal("generated internal/authn/authn.go is missing")
	}
	for _, want := range []string{
		"const bcryptCost = 12",
		"bcrypt.GenerateFromPassword([]byte(password), bcryptCost)",
		"bcrypt.GenerateFromPassword([]byte(\"domaincraft-dummy-password\"), bcryptCost)",
	} {
		if !strings.Contains(authn, want) {
			t.Errorf("generated authn.go missing %q:\n%s", want, authn)
		}
	}
	if strings.Contains(authn, "bcrypt.DefaultCost") {
		t.Errorf("generated authn.go still uses bcrypt.DefaultCost (10):\n%s", authn)
	}

	// The parity target itself: the C# hasher's work factor stays 12.
	csharpHasher, err := os.ReadFile(filepath.Join("..", "..", "bridges", "csharp", "persistence", "efcore", "templates", "BcryptPasswordHasher.cs.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(csharpHasher), "const int WorkFactor = 12") {
		t.Errorf("C# BcryptPasswordHasher work factor drifted from 12:\n%s", csharpHasher)
	}
}
