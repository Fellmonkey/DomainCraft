package validator

import (
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/testutil"
)

// tenantSchema builds a minimal multi-entity schema for scope validation:
// User (auth) <- Membership -> Workspace <- Project (scoped).
func tenantSchema(t *testing.T) *parser.ParsedSchema {
	t.Helper()
	mk := func(name string, defs ...string) *parser.ParsedEntity {
		fields := make(map[string]*parser.ParsedField, len(defs)/2)
		order := make([]string, 0, len(defs)/2)
		for i := 0; i+1 < len(defs); i += 2 {
			fields[defs[i]] = testutil.MustParsedField(t, defs[i], defs[i+1])
			order = append(order, defs[i])
		}
		return &parser.ParsedEntity{Name: name, Fields: fields, FieldOrder: order}
	}
	return &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		Auth:        &parser.AuthConfig{Type: "jwt", Entity: "User", Roles: []string{"Admin", "Member"}},
		EntityOrder: []string{"User", "Workspace", "Membership", "Project"},
		Entities: map[string]*parser.ParsedEntity{
			"User": mk("User",
				"id", "uuid [primary]",
				"email", "string [required]",
				"password", "string [required]"),
			"Workspace": mk("Workspace",
				"id", "uuid [primary]",
				"name", "string [required]"),
			"Membership": mk("Membership",
				"id", "uuid [primary]",
				"workspaceId", "relation(Workspace) [required]",
				"userId", "relation(User) [required]",
				"status", "string [required, default:Active]"),
			"Project": mk("Project",
				"id", "uuid [primary]",
				"name", "string [required]",
				"workspaceId", "relation(Workspace) [required]"),
		},
		Enums: map[string][]string{},
	}
}

func TestValidateEntityActions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		mutate  func(*parser.ParsedSchema)
		wantErr string
		wantWarn string
	}{
		{"reserved operation name", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Actions = []parser.ParsedAction{{Name: "delete", Method: "POST"}}
		}, "collides with a built-in operation", ""},
		{"output other entity unsupported", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Actions = []parser.ParsedAction{{Name: "clone", Method: "POST", Output: "Workspace"}}
		}, "is not supported", ""},
		{"bad method", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Actions = []parser.ParsedAction{{Name: "archive", Method: "FETCH"}}
		}, "must be one of", ""},
		{"undeclared role warns", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Actions = []parser.ParsedAction{{Name: "archive", Method: "POST", Roles: []string{"Superuser"}}}
		}, "", "is not declared in auth.roles"},
		{"valid action", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Actions = []parser.ParsedAction{{
				Name: "archive", Method: "POST", Roles: []string{"Admin"},
				Input: []*parser.ParsedField{testutil.MustParsedField(t, "reason", "string [optional]")},
			}}
		}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := tenantSchema(t)
			tt.mutate(schema)
			errs := New(schema).Validate()
			if tt.wantErr != "" && !hasValidationError(errs, tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, errs)
			}
			if tt.wantWarn != "" && !hasWarning(errs, tt.wantWarn) {
				t.Fatalf("expected warning containing %q, got %v", tt.wantWarn, errs)
			}
			if tt.wantErr == "" && tt.wantWarn == "" {
				if got := nonWarnings(errs); len(got) != 0 {
					t.Fatalf("expected valid, got %v", got)
				}
			}
		})
	}
}

func TestValidateEntityScope(t *testing.T) {
	t.Parallel()
	validScope := &parser.ParsedScope{
		Via: "Membership", Tenant: "workspaceId", Key: "workspaceId", User: "userId",
		ActiveField: "status", ActiveValue: "Active",
	}
	tests := []struct {
		name    string
		mutate  func(*parser.ParsedSchema)
		wantErr string
	}{
		{"valid chain", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Scope = validScope
		}, ""},
		{"via entity missing", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Scope = &parser.ParsedScope{Via: "Ghost", Tenant: "workspaceId", Key: "workspaceId", User: "userId"}
		}, "does not exist"},
		{"tenant field not a relation", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Scope = &parser.ParsedScope{Via: "Membership", Tenant: "name", Key: "workspaceId", User: "userId"}
		}, "must be a single relation field"},
		{"key points at wrong entity", func(s *parser.ParsedSchema) {
			s.Entities["Project"].Scope = &parser.ParsedScope{Via: "Membership", Tenant: "workspaceId", Key: "userId", User: "workspaceId"}
		}, "must be a single relation to"},
		{"active pair incomplete", func(s *parser.ParsedSchema) {
			sc := *validScope
			sc.ActiveValue = ""
			s.Entities["Project"].Scope = &sc
		}, "together"},
		{"scope without auth", func(s *parser.ParsedSchema) {
			s.Auth.Type = "none"
			s.Entities["Project"].Scope = validScope
		}, "requires auth"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := tenantSchema(t)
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

func TestValidateProjectActions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		actions []parser.ParsedAction
		wantErr string
	}{
		{"valid webhook", []parser.ParsedAction{{Name: "stripeWebhook", Webhook: true, Path: "webhooks/stripe"}}, ""},
		{"non-webhook unsupported", []parser.ParsedAction{{Name: "manual", Path: "manual"}}, "webhook receivers only"},
		{"dirty path", []parser.ParsedAction{{Name: "stripeWebhook", Webhook: true, Path: "/Bad Path/"}}, "clean route segment"},
		{"duplicate path", []parser.ParsedAction{
			{Name: "stripeWebhook", Webhook: true, Path: "webhooks/stripe"},
			{Name: "otherHook", Webhook: true, Path: "webhooks/stripe"},
		}, "duplicate webhook path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema := tenantSchema(t)
			schema.ProjectActions = tt.actions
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
