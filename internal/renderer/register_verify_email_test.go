package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestRegisterSendsVerifyEmailAndOutboxOnInsertAuth is the regression check
// for the register flow never sending the verification mail: both bridges
// only mailed on resend, so a freshly registered account stayed unconfirmed
// (login locked) with no token ever issued. It also pins the two companion
// fixes: log mailers must print bodies only in Development (verify/reset
// tokens must not leak into production logs), and the Go auth insert must
// stage the UserCreated outbox event in the same transaction as the insert
// (the auth path bypassed the entity CRUD path that writes it).
func TestRegisterSendsVerifyEmailAndOutboxOnInsertAuth(t *testing.T) {
	build := func() *ir.Project {
		t.Helper()
		schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
  events:
    outbox: true
database: postgresql
enums:
  UserRole:
    - Admin
    - User
entities:
  User:
    features: [event_sourced]
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:120]
      role: enum(UserRole) [required, default:User]
      emailConfirmed: boolean [required, default:false]
    permissions:
      read: [Admin, "*"]
      create: ["*"]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
  endpoints:
    verify: true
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
	render := func(r *Renderer) map[string]string {
		t.Helper()
		files, err := r.RenderMemory(build(), nil)
		if err != nil {
			t.Fatal(err)
		}
		byPath := make(map[string]string, len(files))
		for _, f := range files {
			byPath[f.Path] = f.Content
		}
		return byPath
	}
	segment := func(src, start, end string) string {
		t.Helper()
		i := strings.Index(src, start)
		if i < 0 {
			t.Fatalf("segment start %q not found in:\n%s", start, src)
		}
		j := strings.Index(src[i:], end)
		if j < 0 {
			t.Fatalf("segment end %q not found after %q in:\n%s", end, start, src)
		}
		return src[i : i+j]
	}
	mustContainInOrder := func(seg, what string, wants ...string) {
		t.Helper()
		prev := -1
		for _, w := range wants {
			at := strings.Index(seg, w)
			if at < 0 {
				t.Errorf("%s: missing %q:\n%s", what, w, seg)
				return
			}
			if at <= prev {
				t.Errorf("%s: %q out of order:\n%s", what, w, seg)
				return
			}
			prev = at
		}
	}

	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))

	// --- C# (csharp-rest) ---
	csFiles := render(csharpChainRenderer(t))
	authSrc, ok := csFiles["src/Application/Generated/AuthService.g.cs"]
	if !ok {
		t.Fatal("generated AuthService.g.cs is missing")
	}
	registerSrc := segment(authSrc, "RegisterAsync(string email", "GetByIdAsync(object id")
	mustContainInOrder(registerSrc, "csharp register", "RegisterCoreAsync(email, password, sendVerificationEmail: true, cancellationToken)")
	mustContainInOrder(registerSrc, "csharp register", "CommitAsync(cancellationToken)", "SendVerificationEmailAsync(entity, cancellationToken)")
	resendSrc := segment(authSrc, "RequestEmailVerificationAsync(string email", "VerifyEmailAsync(string token")
	if !strings.Contains(resendSrc, "SendVerificationEmailAsync(entity, cancellationToken)") {
		t.Errorf("csharp resend must reuse the shared send helper:\n%s", resendSrc)
	}
	if !strings.Contains(authSrc, "private async Task SendVerificationEmailAsync(User entity") {
		t.Errorf("csharp shared send helper definition is missing:\n%s", authSrc)
	}
	csMailSrc, ok := csFiles["src/Infrastructure/Email/InMemoryEmailService.g.cs"]
	if !ok {
		t.Fatal("generated InMemoryEmailService.g.cs is missing")
	}
	mustContainInOrder(csMailSrc, "csharp in-memory mailer", "IWebHostEnvironment", "IsDevelopment()", "Body={Body}")
	if !strings.Contains(csMailSrc, "BodyLength={BodyLength}") {
		t.Errorf("csharp in-memory mailer must log only the body length outside Development:\n%s", csMailSrc)
	}

	// --- Go (go-rest) ---
	goRenderer, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	goFiles := render(goRenderer)
	goAuthSrc, ok := goFiles["internal/domain/auth_service.go"]
	if !ok {
		t.Fatal("generated internal/domain/auth_service.go is missing")
	}
	goRegisterSrc := segment(goAuthSrc, "func (s *AuthService) Register(ctx context.Context", "// SetupFirstAdmin")
	mustContainInOrder(goRegisterSrc, "go register", "s.Store.InsertAuth(ctx, user)", `s.sendAuthEmail(ctx, user, authn.PurposeVerifyEmail, "Verify your email")`)

	storeAuthSrc, ok := goFiles["internal/store/auth.go"]
	if !ok {
		t.Fatal("generated internal/store/auth.go is missing")
	}
	insertSrc := segment(storeAuthSrc, "func (s *Store) InsertAuth(ctx context.Context", "// UpdateAuth")
	mustContainInOrder(insertSrc, "go InsertAuth", "s.WithTx(ctx, func(tx DBTX) error", "s.insertUser(ctx, tx, user)", `s.WriteOutbox(ctx, tx, "UserCreated", "User"`, "events.UserCreatedEvent{")

	goMailSrc, ok := goFiles["internal/email/email.go"]
	if !ok {
		t.Fatal("generated internal/email/email.go is missing")
	}
	mustContainInOrder(goMailSrc, "go log mailer", `os.Getenv("APP_ENV") == "development"`, `"body", body`)
	if !strings.Contains(goMailSrc, `"body_len", len(body)`) {
		t.Errorf("go log mailer must keep the metadata-only line outside development:\n%s", goMailSrc)
	}
}
