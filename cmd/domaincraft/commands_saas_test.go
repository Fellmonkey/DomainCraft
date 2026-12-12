package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const saasBaselineDomain = `project:
  name: SaaSShop
database: postgresql
auth:
  type: jwt
  entity: User
  roles: [Admin, User]
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, email]
      password: string [required, hidden]
      role: string [required, default:User]
`

const saasFullDomain = `project:
  name: SaaSShop
  deploy:
    target: fly
  jobs:
    - name: dailyDigest
      schedule: "0 3 * * *"
  email:
    provider: smtp
    from: "no-reply@example.com"
  cors:
    enabled: true
    origins: ["http://localhost:5173"]
database: postgresql
auth:
  type: jwt
  entity: User
  roles: [Admin, User]
  providers: [google, github]
  endpoints:
    verify: true
    reset: true
    refresh: true
actions:
  stripeWebhook:
    webhook: true
    path: webhooks/stripe
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, email]
      password: string [required, hidden]
      role: string [required, default:User]
      emailConfirmed: boolean [required, default:false]
  Workspace:
    fields:
      id: uuid [primary]
      name: string [required]
  Membership:
    fields:
      id: uuid [primary]
      workspaceId: relation(Workspace) [required]
      userId: relation(User) [required]
      status: string [required, default:Active]
  Project:
    fields:
      id: uuid [primary]
      name: string [required]
      workspaceId: relation(Workspace) [required]
    scope:
      via: Membership
      tenant: workspaceId
      key: workspaceId
      user: userId
      active_field: status
      active_value: Active
    permissions:
      read: ["@Owner", Admin]
      create: ["@Owner", Admin]
      update: ["@Owner", Admin]
      delete: ["@Owner", Admin]
  Subscription:
    fields:
      id: uuid [primary]
      workspaceId: relation(Workspace) [required]
    actions:
      cancel:
        roles: [Admin]
        input:
          reason: string [optional, max:255]
`

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// The snapshot records absolute invocation state; generated sources are
		// the A/B surface.
		if strings.HasPrefix(filepath.ToSlash(rel), ".domaincraft/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("read generated tree: %v", err)
	}
	return files
}

// TestGenerateSaaSBlocksAB is the A/B gate for the SaaS base blocks
// (auth.providers, project.jobs, project.email, project.deploy.target):
// variant A (no blocks) must not emit any SaaS surface, variant B (all
// blocks) must emit the full wired surface, and B must be deterministic.
func TestGenerateSaaSBlocksAB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"versions":["10.0.0"]}`))
	}))
	defer srv.Close()
	bridgeDir := copyCSharpBridges(t, srv.URL+"/{id}/index.json")

	t.Run("A baseline emits no SaaS surface", func(t *testing.T) {
		output := t.TempDir()
		generateFixture(t, saasBaselineDomain, bridgeDir, output)
		files := readTree(t, output)
		joined := ""
		for _, content := range files {
			joined += content + "\n"
		}
		for _, marker := range []string{
			"AddGoogle", "AddGitHub", "SmtpEmailService", "LoginOrRegisterExternalAsync",
			"DailyDigestJob", "Microsoft.AspNetCore.Authentication.Google", "AspNet.Security.OAuth.GitHub",
			"RequestPasswordResetAsync", "VerifyEmailAsync", "verify-email", "forgot-password",
			"CreateRefreshTokenAsync", "RefreshAsync", "IRefreshTokenStore", "auth_refresh_tokens",
			"actions/cancel", "IsInScopeAsync", "webhooks/stripe", "OnStripeWebhookAsync",
		} {
			if strings.Contains(joined, marker) {
				t.Errorf("baseline output contains %q; SaaS blocks leaked into the no-blocks variant", marker)
			}
		}
		for _, path := range []string{"fly.toml", "railway.toml", "render.yaml", filepath.ToSlash(filepath.Join("src", "Application", "Jobs", "DailyDigestJob.cs"))} {
			if _, ok := files[path]; ok {
				t.Errorf("baseline output contains %s", path)
			}
		}
	})

	t.Run("B full blocks emit the wired surface", func(t *testing.T) {
		output := t.TempDir()
		generateFixture(t, saasFullDomain, bridgeDir, output)
		files := readTree(t, output)

		wantContains := map[string][]string{
			"src/WebApi/Extensions/ServiceCollectionExtensions.g.cs": {
				".AddGoogle(", ".AddGitHub(", ".AddCookie()", "AddScoped<DailyDigestJob>()", `"not-configured"`,
			},
			"src/WebApi/Controllers/UserController.g.cs": {
				`oauth/google`, `oauth/github-callback`, "OAuthGoogleCallback", "OAuthGitHubCallback",
				"LoginOrRegisterExternalAsync", `AuthenticateAsync("GitHub")`,
				`"verify-email"`, `"resend-verification"`, `"forgot-password"`, `"reset-password"`,
				`"refresh"`, `"logout"`, "refreshToken", "RefreshAsync", "CreateRefreshTokenAsync",
				"auth/callback#token=",
			},
			"src/Application/Services/IAuthService.g.cs": {
				"LoginOrRegisterExternalAsync",
				"RequestEmailVerificationAsync", "VerifyEmailAsync",
				"RequestPasswordResetAsync", "ResetPasswordAsync",
				"CreateRefreshTokenAsync", "RefreshAsync", "RevokeRefreshTokenAsync",
			},
			"src/Application/Generated/AuthService.g.cs": {
				"CreateAuthToken", `"verify-email"`, `"reset-password"`,
				"CreateRefreshTokenAsync", "RedeemAsync", "RevokeAllAsync",
			},
			"src/Infrastructure/Persistence/AuthRefreshToken.g.cs": {
				"auth_refresh_tokens", "TokenHash", "token_hash",
			},
			"src/Infrastructure/Persistence/DomainDbContext.g.cs": {
				"DbSet<AuthRefreshToken> AuthRefreshTokens",
			},
			"src/WebApi/Controllers/CustomController.cs": {
				"webhooks/incoming", "Ping",
			},
			"src/Application/Jobs/DailyDigestJob.cs": {
				"class DailyDigestJob", "ExecuteAsync",
			},
			"src/Infrastructure/Email/SmtpEmailService.g.cs": {
				"SmtpClient", "SendMailAsync",
			},
			"src/Infrastructure/DependencyInjection.g.cs": {
				"IEmailService, SmtpEmailService",
				"IRefreshTokenStore, RefreshTokenStore",
			},
			"src/WebApi/Extensions/ApplicationBuilderExtensions.g.cs": {
				`RecurringJob.AddOrUpdate<DailyDigestJob>("dailyDigest", job => job.ExecuteAsync(), "0 3 * * *")`,
				"GenerateCreateScript", "AdminDashboardAuthorizationFilter",
				"ValidationProblemDetailsMiddleware",
			},
			"src/WebApi/Controllers/SubscriptionsController.g.cs": {
				`"{id}/actions/cancel"`, "CancelAsync",
			},
			"src/Application/Generated/ProjectService.g.cs": {
				"IsInScopeAsync",
			},
			"src/Infrastructure/Repositories/ProjectRepository.g.cs": {
				"ScopeOnly", "_context.Set<Membership>()",
			},
			"src/WebApi/Controllers/ProjectActionsController.g.cs": {
				`"webhooks/stripe"`, "StripeWebhookAsync",
			},
			"src/WebApi/WebApi.csproj": {
				"Microsoft.AspNetCore.Authentication.Google", "AspNet.Security.OAuth.GitHub", "Hangfire",
			},
			"src/WebApi/appsettings.json": {
				`"Google"`, `"GitHub"`, `"Smtp"`, `"FrontendUrl": "http://localhost:5173"`,
			},
			"fly.toml": {
				"internal_port = 8080", "fly deploy",
			},
		}
		for path, markers := range wantContains {
			content, ok := files[path]
			if !ok {
				t.Errorf("missing generated file %s", path)
				continue
			}
			for _, marker := range markers {
				if !strings.Contains(content, marker) {
					t.Errorf("%s does not contain %q", path, marker)
				}
			}
		}
		for _, path := range []string{"railway.toml", "render.yaml"} {
			if _, ok := files[path]; ok {
				t.Errorf("fly target emitted %s", path)
			}
		}

		// The same providers reach the TypeScript client contract.
		tsOut := t.TempDir()
		generateFixture(t, saasFullDomain, filepath.Join("..", "..", "bridges", "typescript", "core"), tsOut)
		typesData, err := os.ReadFile(filepath.Join(tsOut, "src", "generated", "types.ts"))
		if err != nil {
			t.Fatalf("read ts types: %v", err)
		}
		if !strings.Contains(string(typesData), `AuthProviders = ["google", "github"] as const`) {
			t.Errorf("ts types missing AuthProviders const:\n%s", typesData)
		}
		for _, marker := range []string{"VerifyEmailRequest", "ForgotPasswordRequest", "ResetPasswordRequest"} {
			if !strings.Contains(string(typesData), marker) {
				t.Errorf("ts types missing %q for enabled verify/reset endpoints", marker)
			}
		}
		// Cookie refresh contract: even with refresh enabled there is no
		// refresh-token body field and no RefreshRequest type — the raw
		// token rides in the httpOnly cookie instead.
		for _, marker := range []string{"RefreshRequest", "refreshToken:"} {
			if strings.Contains(string(typesData), marker) {
				t.Errorf("ts types contain %q; cookie refresh must not expose a token body", marker)
			}
		}
		tsBase := t.TempDir()
		generateFixture(t, saasBaselineDomain, filepath.Join("..", "..", "bridges", "typescript", "core"), tsBase)
		baseTypes, err := os.ReadFile(filepath.Join(tsBase, "src", "generated", "types.ts"))
		if err != nil {
			t.Fatalf("read baseline ts types: %v", err)
		}
		if strings.Contains(string(baseTypes), "AuthProviders") {
			t.Errorf("baseline ts types contain AuthProviders; providers leaked into the no-providers variant")
		}
		if strings.Contains(string(baseTypes), "refreshToken:") || strings.Contains(string(baseTypes), "RefreshRequest") {
			t.Errorf("baseline ts types contain a refresh-token body; refresh leaked into the no-refresh variant")
		}

		// Determinism: a second run over the same model is byte-identical.
		output2 := t.TempDir()
		generateFixture(t, saasFullDomain, bridgeDir, output2)
		files2 := readTree(t, output2)
		if len(files) != len(files2) {
			t.Fatalf("file count differs between runs: %d vs %d", len(files), len(files2))
		}
		paths := make([]string, 0, len(files))
		for path := range files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			if files[path] != files2[path] {
				t.Errorf("generated file %s differs between runs", path)
			}
		}
	})
}

// saasBridgeDir returns the copied C# bridge chain backed by a stub NuGet
// registry, for the regression guards below.
func saasBridgeDir(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"versions":["10.0.0"]}`))
	}))
	t.Cleanup(srv.Close)
	return copyCSharpBridges(t, srv.URL+"/{id}/index.json")
}

// TestGeneratedOAuthPlaceholderGuardsEmptyClientID guards the TCK-caught
// failure where OAuth providers declared without credentials made every
// request fail in options validation (empty ClientId): the generated
// registration must fall back to a non-empty placeholder, with real
// credentials still winning when configured.
func TestGeneratedOAuthPlaceholderGuardsEmptyClientID(t *testing.T) {
	bridgeDir := saasBridgeDir(t)
	output := t.TempDir()
	generateFixture(t, saasFullDomain, bridgeDir, output)

	data, err := os.ReadFile(filepath.Join(output, "src", "WebApi", "Extensions", "ServiceCollectionExtensions.g.cs"))
	if err != nil {
		t.Fatalf("read service extensions: %v", err)
	}
	for _, marker := range []string{`"not-configured"`, `IsNullOrWhiteSpace(configuration["Authentication:Google:ClientId"])`, `IsNullOrWhiteSpace(configuration["Authentication:GitHub:ClientSecret"])`} {
		if !strings.Contains(string(data), marker) {
			t.Errorf("service extensions missing %q (empty OAuth credentials must not break options validation)", marker)
		}
	}
}

// TestGeneratedSchemaInitGuardsHangfireSchema guards the TCK-caught failure
// where Hangfire schema objects (installed by recurring-job registration
// before DB init) made EnsureCreated skip domain table creation entirely:
// the generated init must check the public schema and run the create
// script, and the dashboard must be Admin-gated instead of local-only.
func TestGeneratedSchemaInitGuardsHangfireSchema(t *testing.T) {
	bridgeDir := saasBridgeDir(t)
	output := t.TempDir()
	generateFixture(t, saasFullDomain, bridgeDir, output)

	data, err := os.ReadFile(filepath.Join(output, "src", "WebApi", "Extensions", "ApplicationBuilderExtensions.g.cs"))
	if err != nil {
		t.Fatalf("read application extensions: %v", err)
	}
	for _, marker := range []string{
		`schemaname = 'public'`, "GenerateCreateScript()",
		"AdminDashboardAuthorizationFilter", `IsInRole("Admin")`, "GetHttpContext()",
	} {
		if !strings.Contains(string(data), marker) {
			t.Errorf("application extensions missing %q (schema init must not be skipped when only Hangfire tables exist)", marker)
		}
	}
}
