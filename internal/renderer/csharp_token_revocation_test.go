package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestCsharpRestAccessTokenRevocation is the regression check for security
// audit P2#15: C# access JWTs were stateless, so a password change, a role
// demotion and account deletion only took effect at token expiry (up to
// 60 minutes), while the Go bridge revokes immediately. The generated C#
// must now carry the `tv` claim (password-hash fingerprint, same derivation
// as Go's authn.Fingerprint: first 16 lowercase hex chars of
// SHA-256(passwordHash)) at issuance — every path funnels through
// GenerateJwtToken — and revalidate it per request in JwtBearerEvents.
// OnTokenValidated, including the strict rule that a token without `tv`
// (minted before the check existed) is rejected, not passed through to
// expiry. On the pre-fix templates every assertion below fails.
func TestCsharpRestAccessTokenRevocation(t *testing.T) {
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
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
  Item:
    fields:
      id: uuid [primary]
      name: string [required, max:255]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
  endpoints:
    login: true
    me: true
    setup: true
    reset: true
    refresh: true
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}

	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, []string{"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest"}, nil)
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

	// The fingerprint derivation lives in the domain layer, byte-identical
	// to Go's: lowercase hex, first 16 chars of SHA-256(passwordHash).
	authSvc, ok := byPath["src/Application/Generated/AuthService.g.cs"]
	if !ok {
		t.Fatal("generated AuthService.g.cs is missing")
	}
	for _, want := range []string{
		"public string TokenVersion(User entity)",
		"Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(passwordHash)))[..16].ToLowerInvariant()",
		// Reset revokes refresh sessions (pre-existing); tv covers access.
		"RevokeAllAsync(entity.Id, cancellationToken)",
	} {
		if !strings.Contains(authSvc, want) {
			t.Errorf("generated AuthService.g.cs is missing %q", want)
		}
	}
	if n := strings.Count(authSvc, "private static string TokenFingerprint"); n != 1 {
		t.Errorf("TokenFingerprint defined %d times, want exactly 1 (unconditional, shared by tv and verify/reset tokens)", n)
	}

	iauthSvc, ok := byPath["src/Application/Services/IAuthService.g.cs"]
	if !ok {
		t.Fatal("generated IAuthService.g.cs is missing")
	}
	if !strings.Contains(iauthSvc, "string TokenVersion(User entity);") {
		t.Errorf("generated IAuthService.g.cs is missing the TokenVersion contract:\n%s", iauthSvc)
	}

	// Issuance: GenerateJwtToken is the single funnel for login, refresh
	// and the OAuth callback, so the tv claim must be minted there.
	authCtrl, ok := byPath["src/WebApi/Controllers/UserController.g.cs"]
	if !ok {
		t.Fatal("generated UserController.g.cs is missing")
	}
	if !strings.Contains(authCtrl, `new Claim("tv", _authService.TokenVersion(entity))`) {
		t.Errorf("generated auth controller does not mint the tv claim:\n%s", authCtrl)
	}
	if n := strings.Count(authCtrl, "GenerateJwtToken(entity)"); n < 2 {
		t.Errorf("GenerateJwtToken(entity) called %d times (login + refresh at least), want >= 2 so no issuance path bypasses tv", n)
	}

	// Per-request revalidation in the JwtBearer pipeline: load the live
	// account by sub, compare tv and the live role, fail closed. A missing
	// tv claim must be rejected (strict parity with the Go middleware),
	// which the IsNullOrEmpty(tv) condition pins.
	svcExt, ok := byPath["src/WebApi/Extensions/ServiceCollectionExtensions.g.cs"]
	if !ok {
		t.Fatal("generated ServiceCollectionExtensions.g.cs is missing")
	}
	for _, want := range []string{
		"OnTokenValidated = async context =>",
		`principal?.FindFirst("sub")?.Value`,
		`principal?.FindFirst("tv")?.Value`,
		"Guid.TryParse(subject, out var parsedGuidId)",
		"await authService.GetByIdAsync(userId, context.HttpContext.RequestAborted)",
		"string.IsNullOrEmpty(tv)",
		"authService.TokenVersion(entity)",
		`context.Response.Headers["X-Token-Expired"] = "true"`,
		`context.Fail("Access token is no longer valid for this account")`,
		// Live role from the account, not trusted from the claim.
		// Convert.ToString over the lifted access compiles for enum and
		// string roles alike (a second `?.` would be CS0023 on an enum).
		"Convert.ToString(entity?.Role)",
		"roleMismatch",
	} {
		if !strings.Contains(svcExt, want) {
			t.Errorf("generated ServiceCollectionExtensions.g.cs is missing %q", want)
		}
	}
}
