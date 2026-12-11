package parser

import (
	"strings"
	"testing"
)

const saasYAML = `project:
  name: SaaS Shop
  deploy:
    target: fly
  jobs:
    - name: dailyDigest
      schedule: "0 3 * * *"
  email:
    provider: smtp
    from: "no-reply@example.com"
auth:
  type: jwt
  roles: [Admin, User]
  providers: [google, github]
  endpoints:
    verify: true
    reset: true
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, email]
      password: string [required, hidden]
`

func TestParseSaaSBlocks(t *testing.T) {
	t.Parallel()
	schema, err := ParseRawSchema([]byte(saasYAML))
	if err != nil {
		t.Fatalf("ParseRawSchema() error = %v", err)
	}
	if got := schema.Project.Deploy.Target; got != "fly" {
		t.Errorf("Deploy.Target = %q, want fly", got)
	}
	if len(schema.Project.Jobs) != 1 || schema.Project.Jobs[0].Name != "dailyDigest" || schema.Project.Jobs[0].Schedule != "0 3 * * *" {
		t.Errorf("Jobs = %+v, want one dailyDigest job", schema.Project.Jobs)
	}
	if schema.Project.Email == nil || schema.Project.Email.Provider != "smtp" || schema.Project.Email.From != "no-reply@example.com" {
		t.Errorf("Email = %+v, want smtp sender", schema.Project.Email)
	}
	if len(schema.Auth.Providers) != 2 || schema.Auth.Providers[0] != "google" || schema.Auth.Providers[1] != "github" {
		t.Errorf("Auth.Providers = %v, want [google github]", schema.Auth.Providers)
	}
	if !schema.Auth.Endpoints.HasVerify() || !schema.Auth.Endpoints.HasReset() {
		t.Errorf("verify/reset endpoints must parse as enabled: verify=%v reset=%v",
			schema.Auth.Endpoints.HasVerify(), schema.Auth.Endpoints.HasReset())
	}
}

func TestParseSaaSBlocksAbsentUseDefaults(t *testing.T) {
	t.Parallel()
	schema, err := ParseRawSchema([]byte(`project:
  name: Plain
entities:
  User:
    fields:
      id: uuid [primary]
`))
	if err != nil {
		t.Fatalf("ParseRawSchema() error = %v", err)
	}
	if got := schema.Project.Deploy.Target; got != "docker" {
		t.Errorf("Deploy.Target = %q, want docker default", got)
	}
	if len(schema.Project.Jobs) != 0 || schema.Project.Email != nil || len(schema.Auth.Providers) != 0 {
		t.Errorf("absent SaaS blocks must stay empty: jobs=%v email=%v providers=%v",
			schema.Project.Jobs, schema.Project.Email, schema.Auth.Providers)
	}
	// Verify/reset are opt-in: absent keys must stay disabled so existing
	// models generate byte-identical auth code.
	if schema.Auth.Endpoints.HasVerify() || schema.Auth.Endpoints.HasReset() {
		t.Errorf("absent verify/reset endpoints must stay disabled: verify=%v reset=%v",
			schema.Auth.Endpoints.HasVerify(), schema.Auth.Endpoints.HasReset())
	}
}

func TestParseRuntimeConfigFlag(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		yaml string
		want bool
	}{
		{"enabled", "project:\n  name: X\n  runtime_config: true\nentities:\n  User:\n    fields:\n      id: uuid [primary]\n", true},
		{"explicitly disabled", "project:\n  name: X\n  runtime_config: false\nentities:\n  User:\n    fields:\n      id: uuid [primary]\n", false},
		{"absent stays disabled", "project:\n  name: X\nentities:\n  User:\n    fields:\n      id: uuid [primary]\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			schema, err := ParseRawSchema([]byte(tt.yaml))
			if err != nil {
				t.Fatalf("ParseRawSchema() error = %v", err)
			}
			if schema.Project.RuntimeConfig != tt.want {
				t.Errorf("Project.RuntimeConfig = %v, want %v", schema.Project.RuntimeConfig, tt.want)
			}
		})
	}
}

func TestParseRuntimeConfigUnknownProjectKeyRejected(t *testing.T) {
	t.Parallel()
	_, err := ParseRawSchema([]byte("project:\n  name: X\n  runtimeconfig: true\nentities:\n  User:\n    fields:\n      id: uuid [primary]\n"))
	if err == nil {
		t.Fatal("expected unknown project key error, got nil")
	}
	if !strings.Contains(err.Error(), "not found in type parser.ProjectConfig") {
		t.Fatalf("error = %q, want it to name parser.ProjectConfig", err.Error())
	}
}

func TestParseActionsAndScope(t *testing.T) {
	t.Parallel()
	raw, err := ParseRawSchema([]byte(`project:
  name: TenantApp
auth:
  type: jwt
  entity: User
  roles: [Admin, Member]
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
    actions:
      archive:
        roles: [Admin]
        input:
          reason: string [optional, max:255]
          notify: boolean [optional]
    scope:
      via: Membership
      tenant: workspaceId
      key: workspaceId
      user: userId
      active_field: status
      active_value: Active
`))
	if err != nil {
		t.Fatalf("ParseRawSchema() error = %v", err)
	}
	schema, err := New(raw).Parse()
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(schema.ProjectActions) != 1 || schema.ProjectActions[0].Name != "stripeWebhook" || !schema.ProjectActions[0].Webhook || schema.ProjectActions[0].Path != "webhooks/stripe" {
		t.Fatalf("ProjectActions = %+v, want one stripeWebhook", schema.ProjectActions)
	}
	project := schema.Entities["Project"]
	if len(project.Actions) != 1 || project.Actions[0].Name != "archive" || project.Actions[0].Method != "POST" {
		t.Fatalf("Project.Actions = %+v, want one archive/POST", project.Actions)
	}
	if len(project.Actions[0].Input) != 2 || project.Actions[0].Input[0].Name != "reason" || project.Actions[0].Input[1].Name != "notify" {
		t.Fatalf("action input order lost: %+v", project.Actions[0].Input)
	}
	if project.Scope == nil || project.Scope.Via != "Membership" || project.Scope.ActiveValue != "Active" {
		t.Fatalf("Project.Scope = %+v, want Membership scope", project.Scope)
	}
}

func TestParseActionsRejectUnknownKeys(t *testing.T) {
	t.Parallel()
	base := "project:\n  name: X\nentities:\n  Item:\n    fields:\n      id: uuid [primary]\n"
	for name, snippet := range map[string]string{
		"action key": "    actions:\n      cancel:\n        transactional: true\n",
		"scope key":  "    scope:\n      via: Membership\n      bogus: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseRawSchema([]byte(base + snippet)); err == nil {
				t.Fatalf("expected unknown-key error, got nil")
			}
		})
	}
}

func TestParseSaaSBlocksRejectUnknownKeys(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{"unknown job key", `project:
  name: X
  jobs:
    - name: a
      schedule: "0 3 * * *"
      handler: nope
entities:
  User:
    fields:
      id: uuid [primary]
`, "unknown job key"},
		{"unknown email key", `project:
  name: X
  email:
    provider: smtp
    host: smtp.example.com
entities:
  User:
    fields:
      id: uuid [primary]
`, "unknown email key"},
		{"unknown deploy key", `project:
  name: X
  deploy:
    region: iad
entities:
  User:
    fields:
      id: uuid [primary]
`, "not found in type parser"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseRawSchema([]byte(tt.yaml)); err == nil {
				t.Fatalf("ParseRawSchema() expected error containing %q, got nil", tt.wantErr)
			} else if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ParseRawSchema() error = %q, want it to contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}
