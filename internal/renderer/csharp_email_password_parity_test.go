package renderer

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestCsharpRestEmailNormalizationAndPasswordPolicy is the regression check
// for the C# auth parity gap with the Go bridge: the Go auth service
// normalizes every email (trim + lowercase) at every entrypoint and enforces
// an 8–72 BYTE password policy, while csharp-rest had neither — User@x.com
// and user@x.com became two accounts under the case-sensitive unique index,
// login/reset/OAuth missed accounts registered in another casing, a
// 1-character password was accepted, and >72-byte passwords were silently
// truncated by bcrypt. The generated AuthService and the auth entity's CRUD
// controller must carry NormalizeEmail at every email entrypoint and
// ValidatePassword in register/setup/reset plus the CRUD password branch.
func TestCsharpRestEmailNormalizationAndPasswordPolicy(t *testing.T) {
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
database: postgresql
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      role: string [required, default:User]
  Product:
    fields:
      id: uuid [primary]
      title: string [required, max:255]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
  providers: [google]
  endpoints:
    verify: true
    reset: true
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}

	r := csharpChainRenderer(t)
	files, err := r.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]string, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Content
	}

	segment := func(src, from, to string) string {
		t.Helper()
		start := strings.Index(src, from)
		if start < 0 {
			t.Fatalf("generated source is missing %q", from)
		}
		rest := src[start:]
		if to != "" {
			if end := strings.Index(rest[len(from):], to); end >= 0 {
				return rest[:len(from)+end]
			}
		}
		return rest
	}
	mustContain := func(label, seg string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(seg, want) {
				t.Errorf("%s is missing %q:\n%s", label, want, seg)
			}
		}
	}
	mustPrecede := func(label, seg, first, second string) {
		t.Helper()
		a, b := strings.Index(seg, first), strings.Index(seg, second)
		if a < 0 || b < 0 || a >= b {
			t.Errorf("%s order = %q(%d) before %q(%d), want %q first:\n%s", label, first, a, second, b, first, seg)
		}
	}

	// --- AuthService: helpers + every email entrypoint ---
	authSrc, ok := byPath["src/Application/Generated/AuthService.g.cs"]
	if !ok {
		t.Fatalf("generated AuthService.g.cs is missing (files: %v)", sortedKeys(byPath))
	}
	mustContain("NormalizeEmail definition", authSrc,
		"private static string NormalizeEmail(string? email)",
		`.Trim().ToLowerInvariant()`)
	mustContain("ValidatePassword definition", authSrc,
		"private static void ValidatePassword(string? password)",
		"Encoding.UTF8.GetByteCount(password ?? \"\")",
		"byteCount < 8",
		"byteCount > 72",
		`throw new HookException("password must be at least 8 characters")`,
		`throw new HookException("password must be at most 72 bytes")`)

	normalize := "email = NormalizeEmail(email);"
	mustContain("LoginAsync", segment(authSrc, "LoginAsync(string email", "EmailExistsAsync"),
		normalize, "e.Email == email")
	mustContain("EmailExistsAsync", segment(authSrc, "EmailExistsAsync(string email", "RegisterAsync"),
		normalize)
	mustContain("RegisterAsync", segment(authSrc, "RegisterAsync(string email", "GetByIdAsync"),
		normalize, "ValidatePassword(password);", "Email = email,")
	mustContain("LoginOrRegisterExternalAsync", segment(authSrc, "LoginOrRegisterExternalAsync(string email", "SetupFirstAdminAsync"),
		normalize)
	setup := segment(authSrc, "SetupFirstAdminAsync(string email", "RequestEmailVerificationAsync")
	mustContain("SetupFirstAdminAsync", setup,
		normalize, "ValidatePassword(password);", "Email = email,")
	mustPrecede("SetupFirstAdminAsync validates before the any-account check", setup,
		"ValidatePassword(password);", "_repository.AnyAsync")
	mustContain("RequestEmailVerificationAsync (resend)", segment(authSrc, "RequestEmailVerificationAsync(string email", "VerifyEmailAsync"),
		normalize)
	mustContain("RequestPasswordResetAsync (forgot)", segment(authSrc, "RequestPasswordResetAsync(string email", "ResetPasswordAsync"),
		normalize)
	reset := segment(authSrc, "ResetPasswordAsync(string token", "AuthSigningKey")
	mustContain("ResetPasswordAsync", reset, "ValidatePassword(newPassword);")
	mustPrecede("ResetPasswordAsync validates after token verification (Go order)", reset,
		"ValidateAuthTokenAsync", "ValidatePassword(newPassword);")

	// --- CRUD controller for the auth entity: email + password branch ---
	ctrlSrc, ok := byPath["src/WebApi/Controllers/UsersController.g.cs"]
	if !ok {
		t.Fatalf("generated UsersController.g.cs is missing (files: %v)", sortedKeys(byPath))
	}
	mustContain("controller helpers", ctrlSrc,
		"private static string NormalizeEmail(string? email)",
		"private static void ValidatePassword(string? password)",
		"Encoding.UTF8.GetByteCount(password ?? \"\")")

	create := segment(ctrlSrc, "private void MapCreateRequestToEntity", "private void MapUpdateRequestToEntity")
	mustContain("MapCreateRequestToEntity", create,
		"entity.Email = NormalizeEmail(entity.Email);",
		"ValidatePassword(request.Password);")
	mustPrecede("MapCreateRequestToEntity validates before hashing", create,
		"ValidatePassword(request.Password);", "_passwordHasher.HashPassword(request.Password)")

	update := segment(ctrlSrc, "private void MapUpdateRequestToEntity", "private void ApplyPatch")
	mustContain("MapUpdateRequestToEntity", update,
		"entity.Email = NormalizeEmail(entity.Email);",
		"ValidatePassword(request.Password);")
	mustPrecede("MapUpdateRequestToEntity validates before hashing", update,
		"ValidatePassword(request.Password);", "_passwordHasher.HashPassword(request.Password)")

	patch := segment(ctrlSrc, "private void ApplyPatch", "GetCurrentUserId")
	mustContain("ApplyPatch (auth email)", patch,
		"entity.Email = emailEl.Deserialize<string>()",
		"entity.Email = NormalizeEmail(entity.Email);")

	// Scoping: a non-auth entity's controller must not grow the helpers.
	productSrc, ok := byPath["src/WebApi/Controllers/ProductsController.g.cs"]
	if !ok {
		t.Fatalf("generated ProductsController.g.cs is missing")
	}
	if strings.Contains(productSrc, "NormalizeEmail") || strings.Contains(productSrc, "ValidatePassword") {
		t.Errorf("non-auth ProductsController must not contain NormalizeEmail/ValidatePassword:\n%s", productSrc)
	}
}

func sortedKeys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}
