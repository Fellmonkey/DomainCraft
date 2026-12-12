package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// refreshReuseSchema is the minimal jwt+refresh model both stacks render.
const refreshReuseSchema = `project:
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
  endpoints:
    refresh: true
    setup: true
`

func renderChainForRefreshTest(t *testing.T, chain []string) map[string]string {
	t.Helper()
	schema, err := parser.ParseYAML([]byte(refreshReuseSchema))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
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

// TestRefreshRedeemAtomicReuseAndSetupLock pins the refresh/setup atomicity
// contract (security audit P2): C# redeem is one guarded ExecuteUpdate
// (a token cannot be redeemed twice), presenting an already-revoked token
// is reuse and revokes every token of the user in BOTH stacks, and the C#
// first-admin setup runs its existence check inside an advisory-lock
// transaction. Fails on the pre-fix templates (read-modify-write redeem,
// no reuse handling, Any-then-Add setup).
func TestRefreshRedeemAtomicReuseAndSetupLock(t *testing.T) {
	// --- C# stack ---
	cs := renderChainForRefreshTest(t, []string{
		"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest",
	})

	store, ok := cs["src/Infrastructure/Security/RefreshTokenStore.g.cs"]
	if !ok {
		t.Fatal("generated RefreshTokenStore.g.cs is missing")
	}
	redeemStart := strings.Index(store, "public async Task<Guid?> RedeemAsync")
	redeemEnd := strings.Index(store[redeemStart:], "public async Task RevokeAsync")
	if redeemStart < 0 || redeemEnd < 0 {
		t.Fatalf("RedeemAsync segment not found (start=%d):\n%s", redeemStart, store)
	}
	redeemSrc := store[redeemStart : redeemStart+redeemEnd]
	for _, want := range []string{
		".ExecuteUpdateAsync(",
		"t.TokenHash == hash && t.RevokedAt == null && t.ExpiresAt > now",
		"RevokeAllAsync(presented.UserId",
		"Refresh token reuse detected for user {UserId}",
	} {
		if !strings.Contains(redeemSrc, want) {
			t.Errorf("csharp RedeemAsync is missing %q:\n%s", want, redeemSrc)
		}
	}
	if strings.Index(redeemSrc, ".ExecuteUpdateAsync(") > strings.Index(redeemSrc, "RevokeAllAsync(presented.UserId") {
		t.Errorf("csharp reuse RevokeAll must run after the failed atomic redeem:\n%s", redeemSrc)
	}
	if strings.Contains(redeemSrc, "token.RevokedAt =") {
		t.Errorf("csharp redeem must not fall back to read-modify-write:\n%s", redeemSrc)
	}

	authService, ok := cs["src/Application/Generated/AuthService.g.cs"]
	if !ok {
		t.Fatal("generated AuthService.g.cs is missing")
	}
	setupStart := strings.Index(authService, "SetupFirstAdminAsync")
	setupEnd := strings.Index(authService[setupStart:], "CreateRefreshTokenAsync")
	if setupStart < 0 || setupEnd < 0 {
		t.Fatalf("SetupFirstAdminAsync segment not found (start=%d):\n%s", setupStart, authService)
	}
	setupSrc := authService[setupStart : setupStart+setupEnd]
	hasGate := strings.Contains(setupSrc, "IAuthSetupGate")
	beginAt := strings.Index(setupSrc, "BeginAsync(cancellationToken)")
	anyAt := strings.Index(setupSrc, "AnyAsync(e => true")
	commitAt := strings.Index(setupSrc, "setupTransaction.CommitAsync(cancellationToken)")
	if !hasGate || beginAt < 0 || anyAt < 0 || commitAt < 0 {
		t.Fatalf("setup must open the IAuthSetupGate transaction and commit it:\n%s", setupSrc)
	}
	if beginAt > anyAt {
		t.Errorf("setup gate must begin (advisory lock) BEFORE the AnyAsync existence check:\n%s", setupSrc)
	}
	if commitAt < anyAt {
		t.Errorf("setup transaction must commit after the insert path:\n%s", setupSrc)
	}

	gate, ok := cs["src/Infrastructure/Security/AuthSetupGate.g.cs"]
	if !ok {
		t.Fatal("generated AuthSetupGate.g.cs is missing")
	}
	for _, want := range []string{
		"BeginTransactionAsync",
		"pg_advisory_xact_lock",
		"918273645",
		"ExecuteSqlRawAsync",
		"public async ValueTask DisposeAsync()",
	} {
		if !strings.Contains(gate, want) {
			t.Errorf("csharp AuthSetupGate is missing %q:\n%s", want, gate)
		}
	}
	if _, ok := cs["src/Application/Security/IAuthSetupGate.g.cs"]; !ok {
		t.Fatal("generated IAuthSetupGate.g.cs is missing")
	}
	di, ok := cs["src/Infrastructure/DependencyInjection.g.cs"]
	if !ok {
		t.Fatal("generated Infrastructure DependencyInjection.g.cs is missing")
	}
	if !strings.Contains(di, "AddScoped<IAuthSetupGate, AuthSetupGate>()") {
		t.Errorf("infrastructure DI must register IAuthSetupGate:\n%s", di)
	}

	// --- Go stack (reuse detection added to the already-atomic rotate) ---
	goFiles := renderChainForRefreshTest(t, []string{
		"go/core", "go/domain", "go/persistence", "go/rest",
	})
	goStore, ok := goFiles["internal/store/auth.go"]
	if !ok {
		t.Fatal("generated internal/store/auth.go is missing")
	}
	rotateStart := strings.Index(goStore, "func (s *Store) RotateRefreshToken")
	rotateEnd := strings.Index(goStore[rotateStart:], "func (s *Store) RevokeRefreshToken")
	if rotateStart < 0 || rotateEnd < 0 {
		t.Fatalf("RotateRefreshToken segment not found (start=%d):\n%s", rotateStart, goStore)
	}
	rotateSrc := goStore[rotateStart : rotateStart+rotateEnd]
	for _, want := range []string{
		`WHERE "token_hash" = $1 AND "revoked_at" IS NULL AND "expires_at" > now()`,
		`SELECT "user_id", "revoked_at", "expires_at" FROM "auth_refresh_tokens" WHERE "token_hash" = $1`,
		`UPDATE "auth_refresh_tokens" SET "revoked_at" = now() WHERE "user_id" = $1 AND "revoked_at" IS NULL`,
		"refresh token reuse detected; all refresh tokens revoked",
	} {
		if !strings.Contains(rotateSrc, want) {
			t.Errorf("go RotateRefreshToken is missing %q:\n%s", want, rotateSrc)
		}
	}
	if !strings.Contains(goStore, "pg_advisory_xact_lock($1)") || !strings.Contains(goStore, "918273645") {
		t.Errorf("go InsertFirstAuth advisory lock regressed:\n%s", goStore)
	}
}
