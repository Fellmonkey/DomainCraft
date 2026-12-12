package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestCsharpRestOAuthRequiresVerifiedEmail is the regression check for the
// csharp-rest OAuth callback signing in (find-or-create) on the provider
// email without verifying ownership: an unverified address registered at
// the provider would take over the matching local account. The Go bridge
// already required email_verified (Google claim; GitHub verified list,
// primary first) — the C# callback must fail closed the same way, before
// LoginOrRegisterExternalAsync, and the correlation (state) cookie must
// be configured explicitly instead of the framework defaults on both
// provider schemes.
func TestCsharpRestOAuthRequiresVerifiedEmail(t *testing.T) {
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
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
  providers: [google, github]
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
	// RenderMemory takes caller-supplied package versions; templates index
	// the chain's registry packages, so seed every key with a dummy version.
	pkgs := map[string]string{}
	for _, key := range []string{
		"bcrypt", "dapr", "di_abstractions", "ef_core", "ef_core_design",
		"ef_core_inmemory", "ef_core_relational", "hangfire",
		"hangfire_postgresql", "healthchecks_npgsql", "identity_model",
		"json_serialization", "jwt_bearer", "logging_abstractions",
		"mvc_testing", "npgsql", "npgsql_ef", "oauth_github", "oauth_google",
		"otel_aspnetcore", "otel_hosting", "otel_jaeger", "serilog",
		"serilog_console", "serilog_settings", "swashbuckle",
		"swashbuckle_annotations", "test_sdk", "testcontainers",
		"versioning", "versioning_api_explorer", "xunit", "xunit_runner",
	} {
		pkgs[key] = "1.0.0"
	}
	files, err := r.RenderMemory(project, pkgs)
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]string, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Content
	}

	controllerSrc, ok := byPath["src/WebApi/Controllers/UserController.g.cs"]
	if !ok {
		t.Fatal("generated UserController.g.cs is missing")
	}
	for _, scheme := range []string{"Google", "GitHub"} {
		start := strings.Index(controllerSrc, "OAuth"+scheme+"Callback()")
		if start < 0 {
			t.Fatalf("OAuth%sCallback not found in controller:\n%s", scheme, controllerSrc)
		}
		rest := controllerSrc[start:]
		end := strings.Index(rest, "\n    public async Task<IActionResult> OAuth")
		if end < 0 {
			end = strings.Index(rest, "\n    private string GenerateJwtToken")
		}
		if end < 0 {
			end = len(rest)
		}
		callbackSrc := rest[:end]

		for _, want := range []string{
			`FindFirstValue("email_verified")`,
			"bool.TryParse(emailVerified",
			"External account email is not verified",
		} {
			if !strings.Contains(callbackSrc, want) {
				t.Errorf("OAuth%sCallback is missing %q:\n%s", scheme, want, callbackSrc)
			}
		}
		checkAt := strings.Index(callbackSrc, `FindFirstValue("email_verified")`)
		loginAt := strings.Index(callbackSrc, "LoginOrRegisterExternalAsync(email)")
		if checkAt < 0 || loginAt < 0 || checkAt > loginAt {
			t.Errorf("OAuth%sCallback must check email_verified before LoginOrRegisterExternalAsync (check=%d, login=%d):\n%s",
				scheme, checkAt, loginAt, callbackSrc)
		}
	}

	extensionsSrc, ok := byPath["src/WebApi/Extensions/ServiceCollectionExtensions.g.cs"]
	if !ok {
		t.Fatal("generated ServiceCollectionExtensions.g.cs is missing")
	}
	googleStart := strings.Index(extensionsSrc, ".AddGoogle(")
	githubStart := strings.Index(extensionsSrc, ".AddGitHub(")
	cookieStart := strings.Index(extensionsSrc, ".AddCookie()")
	if googleStart < 0 || githubStart < 0 || cookieStart < 0 || !(googleStart < githubStart && githubStart < cookieStart) {
		t.Fatalf("provider registrations not found in order (google=%d, github=%d, cookie=%d)",
			googleStart, githubStart, cookieStart)
	}
	googleBlock := extensionsSrc[googleStart:githubStart]
	githubBlock := extensionsSrc[githubStart:cookieStart]

	for _, want := range []string{
		`options.ClaimActions.MapJsonKey("email_verified", "email_verified", ClaimValueTypes.Boolean)`,
	} {
		if !strings.Contains(googleBlock, want) {
			t.Errorf("Google registration is missing %q:\n%s", want, googleBlock)
		}
	}
	for _, want := range []string{
		"options.Events.OnCreatingTicket = async context =>",
		"options.UserEmailsEndpoint",
		"context.Backchannel.SendAsync",
		`"verified"`,
		`"primary"`,
		"primaryVerifiedEmail",
		`new Claim("email_verified", "true", ClaimValueTypes.Boolean`,
		"identity.RemoveClaim(claim)",
	} {
		if !strings.Contains(githubBlock, want) {
			t.Errorf("GitHub registration is missing %q:\n%s", want, githubBlock)
		}
	}

	// Both schemes must pin the correlation (state) cookie explicitly:
	// HttpOnly, Secure on https (SameAsRequest), SameSite=Lax, Go-style
	// name and OAuth-subtree path, 10-minute lifetime.
	for _, block := range []struct {
		name, src string
	}{
		{"google", googleBlock},
		{"github", githubBlock},
	} {
		for _, want := range []string{
			"options.CorrelationCookie.HttpOnly = true;",
			"options.CorrelationCookie.SameSite = SameSiteMode.Lax;",
			"options.CorrelationCookie.SecurePolicy = CookieSecurePolicy.SameAsRequest;",
			"options.CorrelationCookie.Expiration = TimeSpan.FromMinutes(10);",
			`options.CorrelationCookie.Path = "/api/user/oauth";`,
		} {
			if !strings.Contains(block.src, want) {
				t.Errorf("%s correlation cookie is missing %q:\n%s", block.name, want, block.src)
			}
		}
	}
	if !strings.Contains(googleBlock, `options.CorrelationCookie.Name = "oauth_state_google";`) {
		t.Errorf("Google correlation cookie name missing:\n%s", googleBlock)
	}
	if !strings.Contains(githubBlock, `options.CorrelationCookie.Name = "oauth_state_github";`) {
		t.Errorf("GitHub correlation cookie name missing:\n%s", githubBlock)
	}
}
