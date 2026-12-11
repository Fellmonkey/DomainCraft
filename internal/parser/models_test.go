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
