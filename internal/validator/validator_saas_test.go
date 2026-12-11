package validator

import (
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/testutil"
)

func saasAuthSchema(t *testing.T) *parser.ParsedSchema {
	t.Helper()
	schema := schemaWithFields(t, "User",
		"id", "uuid [primary]",
		"email", "string",
		"password", "string",
	)
	schema.Auth = &parser.AuthConfig{Type: "jwt", Entity: "User", Roles: []string{"Admin", "User"}}
	return schema
}

func hasValidationError(errs []ValidationError, substr string) bool {
	for _, e := range errs {
		if !e.Warning && strings.Contains(e.Message, substr) {
			return true
		}
	}
	return false
}

func hasValidationWarning(errs []ValidationError, substr string) bool {
	for _, e := range errs {
		if e.Warning && strings.Contains(e.Message, substr) {
			return true
		}
	}
	return false
}

func TestValidateSaaSBlocksRejectInvalid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		mutate  func(*parser.ParsedSchema)
		wantErr string
	}{
		{"unknown oauth provider", func(s *parser.ParsedSchema) {
			s.Auth.Providers = []string{"gitlab"}
		}, "unknown auth.providers entry"},
		{"duplicate oauth provider", func(s *parser.ParsedSchema) {
			s.Auth.Providers = []string{"google", "google"}
		}, "duplicate provider"},
		{"providers without jwt", func(s *parser.ParsedSchema) {
			s.Auth.Type = "none"
			s.Auth.Providers = []string{"google"}
		}, "auth.providers requires"},
		{"job with bad name", func(s *parser.ParsedSchema) {
			s.Project.Jobs = []parser.JobConfig{{Name: "not-a-name", Schedule: "0 3 * * *"}}
		}, "is not a valid identifier"},
		{"job with bad cron", func(s *parser.ParsedSchema) {
			s.Project.Jobs = []parser.JobConfig{{Name: "digest", Schedule: "@daily"}}
		}, "must be a five-field cron expression"},
		{"duplicate job name", func(s *parser.ParsedSchema) {
			s.Project.Jobs = []parser.JobConfig{{Name: "digest", Schedule: "0 3 * * *"}, {Name: "digest", Schedule: "0 4 * * *"}}
		}, "duplicate job name"},
		{"unknown email provider", func(s *parser.ParsedSchema) {
			s.Project.Email = &parser.EmailConfig{Provider: "pigeon"}
		}, "unknown email.provider"},
		{"unknown deploy target", func(s *parser.ParsedSchema) {
			s.Project.Deploy = &parser.DeployConfig{Target: "heroku"}
		}, "unknown deploy.target"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := saasAuthSchema(t)
			tt.mutate(schema)
			errs := New(schema).Validate()
			if !hasValidationError(errs, tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, errs)
			}
		})
	}
}

func TestValidateAuthLifecycleEndpoints(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		mutate  func(*parser.ParsedSchema)
		wantErr string // empty = valid
	}{
		{"verify without jwt", func(s *parser.ParsedSchema) {
			s.Auth.Type = "none"
			s.Auth.Endpoints.Verify = new(true)
		}, "auth.endpoints.verify/reset require auth.type"},
		{"reset without jwt", func(s *parser.ParsedSchema) {
			s.Auth.Type = "none"
			s.Auth.Endpoints.Reset = new(true)
		}, "auth.endpoints.verify/reset require auth.type"},
		{"verify without emailConfirmed field", func(s *parser.ParsedSchema) {
			s.Auth.Endpoints.Verify = new(true)
		}, "emailConfirmed"},
		{"verify with emailConfirmed field", func(s *parser.ParsedSchema) {
			s.Auth.Endpoints.Verify = new(true)
			s.Entities["User"].Fields["emailConfirmed"] = testutil.MustParsedField(t, "emailConfirmed", "boolean [required, default:false]")
			s.Entities["User"].FieldOrder = append(s.Entities["User"].FieldOrder, "emailConfirmed")
		}, ""},
		{"reset alone needs no extra field", func(s *parser.ParsedSchema) {
			s.Auth.Endpoints.Reset = new(true)
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := saasAuthSchema(t)
			tt.mutate(schema)
			errs := New(schema).Validate()
			if tt.wantErr == "" {
				if got := nonWarnings(errs); len(got) != 0 {
					t.Fatalf("expected valid, got %v", got)
				}
				return
			}
			if !hasValidationError(errs, tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, errs)
			}
		})
	}
}

func TestValidateRuntimeConfigRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		mutate   func(*parser.ParsedSchema)
		wantErr  string // non-warning substring; empty = no hard error
		wantWarn string // warning substring; empty = no such warning
	}{
		{"enabled with configured non-jwt auth is an error", func(s *parser.ParsedSchema) {
			s.Project.RuntimeConfig = true
			s.Auth.Type = "oauth2"
		}, "project.runtime_config requires auth.type", ""},
		{"enabled with auth disabled (parser default none) is valid storage-only", func(s *parser.ParsedSchema) {
			s.Project.RuntimeConfig = true
			s.Auth.Type = "none"
		}, "", ""},
		{"enabled with jwt but no Admin role warns", func(s *parser.ParsedSchema) {
			s.Project.RuntimeConfig = true
			s.Auth.Roles = []string{"User"}
		}, "", "does not declare \"Admin\""},
		{"enabled with jwt and Admin is valid without storage", func(s *parser.ParsedSchema) {
			s.Project.RuntimeConfig = true
		}, "", ""},
		{"disabled without Admin does not warn", func(s *parser.ParsedSchema) {
			s.Auth.Roles = []string{"User"}
		}, "", ""},
		{"enabled without any auth block is valid", func(s *parser.ParsedSchema) {
			s.Project.RuntimeConfig = true
			s.Auth = nil
		}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := saasAuthSchema(t)
			tt.mutate(schema)
			errs := New(schema).Validate()
			if tt.wantErr != "" {
				if !hasValidationError(errs, tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, errs)
				}
			} else if got := nonWarnings(errs); len(got) != 0 {
				t.Fatalf("expected no hard errors, got %v", got)
			}
			if tt.wantWarn != "" {
				if !hasValidationWarning(errs, tt.wantWarn) {
					t.Fatalf("expected warning containing %q, got %v", tt.wantWarn, errs)
				}
			} else if hasValidationWarning(errs, "runtime_config") {
				t.Fatalf("unexpected runtime_config warning: %v", errs)
			}
		})
	}
}

func TestValidateSaaSBlocksAcceptValid(t *testing.T) {
	t.Parallel()
	schema := saasAuthSchema(t)
	schema.Auth.Providers = []string{"google", "github"}
	schema.Project.Jobs = []parser.JobConfig{{Name: "dailyDigest", Schedule: "0 3 * * *"}}
	schema.Project.Email = &parser.EmailConfig{Provider: "smtp", From: "no-reply@example.com"}
	schema.Project.Deploy = &parser.DeployConfig{Target: "fly"}

	errs := nonWarnings(New(schema).Validate())
	if len(errs) != 0 {
		t.Fatalf("valid SaaS blocks produced errors: %v", errs)
	}
}
