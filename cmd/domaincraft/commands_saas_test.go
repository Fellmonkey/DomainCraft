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
database: postgresql
auth:
  type: jwt
  entity: User
  roles: [Admin, User]
  providers: [google, github]
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, email]
      password: string [required, hidden]
      role: string [required, default:User]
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
		} {
			if strings.Contains(joined, marker) {
				t.Errorf("baseline output contains %q; SaaS blocks leaked into the no-blocks variant", marker)
			}
		}
		for _, path := range []string{"fly.toml", "railway.toml", "render.yaml", filepath.ToSlash(filepath.Join("src", "Application", "Jobs", "Jobs.cs"))} {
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
				".AddGoogle(", ".AddGitHub(", ".AddCookie()", "AddScoped<DailyDigestJob>()",
			},
			"src/WebApi/Controllers/UserController.g.cs": {
				`oauth/google`, `oauth/github-callback`, "OAuthGoogleCallback", "OAuthGitHubCallback",
				"LoginOrRegisterExternalAsync", `AuthenticateAsync("GitHub")`,
			},
			"src/Application/Services/IAuthService.g.cs": {
				"LoginOrRegisterExternalAsync",
			},
			"src/Application/Jobs/Jobs.cs": {
				"class DailyDigestJob", "ExecuteAsync",
			},
			"src/Infrastructure/Email/SmtpEmailService.g.cs": {
				"SmtpClient", "SendMailAsync",
			},
			"src/Infrastructure/DependencyInjection.g.cs": {
				"IEmailService, SmtpEmailService",
			},
			"src/WebApi/Extensions/ApplicationBuilderExtensions.g.cs": {
				`RecurringJob.AddOrUpdate<DailyDigestJob>("dailyDigest", job => job.ExecuteAsync(), "0 3 * * *")`,
			},
			"src/WebApi/WebApi.csproj": {
				"Microsoft.AspNetCore.Authentication.Google", "AspNet.Security.OAuth.GitHub", "Hangfire",
			},
			"src/WebApi/appsettings.json": {
				`"Google"`, `"GitHub"`, `"Smtp"`,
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
