package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestAuthRateLimitingPolicyEmittedInBothStacks is the regression check for
// the auth rate-limit audit finding (P2#10): login/register/forgot/reset
// shared only the general "api" bucket, so forgot-password sent one email
// per request (mail bomb) and credential stuffing was never throttled
// per account. Both stacks must emit a dedicated "auth" policy — 10
// requests/60s per IP + normalized email — enforced before the handlers
// run, layered on top of the unchanged "api" limiter (the compliance
// suite pins that api exhaustion also rejects login).
func TestAuthRateLimitingPolicyEmittedInBothStacks(t *testing.T) {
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
	if !project.HasRateLimit() {
		t.Fatal("test project must have rate limiting enabled by parser default")
	}

	// --- C# stack ---
	csFiles, err := csharpChainRenderer(t).RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	csByPath := make(map[string]string, len(csFiles))
	for _, f := range csFiles {
		csByPath[f.Path] = f.Content
	}
	svcSrc, ok := csByPath["src/WebApi/Extensions/ServiceCollectionExtensions.g.cs"]
	if !ok {
		t.Fatal("generated ServiceCollectionExtensions.g.cs is missing")
	}
	for _, want := range []string{
		"AuthRateLimitingMiddleware",
		"PermitLimit = 10",
		"Window = TimeSpan.FromSeconds(60)",
		"ToLowerInvariant()",
		`ip + "|" + email`,
		`"forgot-password"`, `"reset-password"`, `"verify-email"`, `"resend-verification"`,
		"Status429TooManyRequests",
	} {
		if !strings.Contains(svcSrc, want) {
			t.Errorf("csharp auth policy missing %q", want)
		}
	}
	// The shared "api" policy stays: auth routes must keep counting into it.
	if !strings.Contains(svcSrc, `AddFixedWindowLimiter("api"`) && !strings.Contains(svcSrc, `AddSlidingWindowLimiter("api"`) {
		t.Error(`csharp "api" rate-limit policy is gone`)
	}
	appSrc, ok := csByPath["src/WebApi/Extensions/ApplicationBuilderExtensions.g.cs"]
	if !ok {
		t.Fatal("generated ApplicationBuilderExtensions.g.cs is missing")
	}
	rateAt := strings.Index(appSrc, "app.UseRateLimiter();")
	authAt := strings.Index(appSrc, "app.UseAuthRateLimiting();")
	if rateAt < 0 || authAt < 0 || authAt < rateAt {
		t.Errorf("UseAuthRateLimiting must follow UseRateLimiter in the pipeline (rate=%d auth=%d)", rateAt, authAt)
	}

	// --- Go stack ---
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	goR, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	goFiles, err := goR.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	goByPath := make(map[string]string, len(goFiles))
	for _, f := range goFiles {
		goByPath[f.Path] = f.Content
	}
	mwSrc, ok := goByPath["internal/httpapi/middleware.go"]
	if !ok {
		t.Fatal("generated internal/httpapi/middleware.go is missing")
	}
	for _, want := range []string{
		"func (l *RateLimiter) AuthMiddleware",
		`key += "|" + email`,
		"strings.ToLower(strings.TrimSpace(probe.Email))",
		"http.StatusTooManyRequests",
	} {
		if !strings.Contains(mwSrc, want) {
			t.Errorf("go auth policy missing %q", want)
		}
	}
	authSrc, ok := goByPath["internal/httpapi/auth.go"]
	if !ok {
		t.Fatal("generated internal/httpapi/auth.go is missing")
	}
	for _, want := range []string{
		`NewRateLimiter("fixed", 10, 60, d.Cfg.TrustedProxies)`,
		`"POST /api/user/login", authLimiter.AuthMiddleware`,
		`"POST /api/user/register", authLimiter.AuthMiddleware`,
		`"POST /api/user/setup", authLimiter.AuthMiddleware`,
		`"POST /api/user/verify-email", authLimiter.AuthMiddleware`,
		`"POST /api/user/resend-verification", authLimiter.AuthMiddleware`,
		`"POST /api/user/forgot-password", authLimiter.AuthMiddleware`,
		`"POST /api/user/reset-password", authLimiter.AuthMiddleware`,
	} {
		if !strings.Contains(authSrc, want) {
			t.Errorf("go auth routes missing %q", want)
		}
	}
	// The global "api" limiter stays wired for every route.
	routerSrc, ok := goByPath["internal/httpapi/router.go"]
	if !ok {
		t.Fatal("generated internal/httpapi/router.go is missing")
	}
	if !strings.Contains(routerSrc, "NewRateLimiter(") || !strings.Contains(routerSrc, ").Middleware,") {
		t.Error(`go global "api" rate limiter is no longer wired in the router`)
	}
}
