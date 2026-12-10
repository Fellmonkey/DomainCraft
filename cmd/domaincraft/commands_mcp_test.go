package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/appdir"
)

const mcpValidYAML = `project:
  name: Parity App
database: postgresql
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required]
`

// warning-only: Superuser is not declared in auth.roles (warning), but the
// model is still valid — CLI validate and MCP must both accept it, and MCP
// must surface the warning instead of dropping it.
const mcpWarningYAML = `project:
  name: Parity Warning
database: postgresql
auth:
  type: jwt
  roles: [User]
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required]
      password: string [required, hidden]
  Widget:
    fields:
      id: uuid [primary]
      name: string [required]
    permissions:
      create: [Superuser]
`

// relation to a missing entity: hard validation error, CLI refuses.
const mcpInvalidYAML = `project:
  name: Parity Broken
database: postgresql
entities:
  User:
    fields:
      id: uuid [primary]
      teamId: relation(Team) [optional, on_delete:set_null]
`

// runMCPCommandAB feeds one initialize + one tools/call into `domaincraft mcp`
// and returns the raw stdout (the JSON-RPC channel) plus the tool payload.
func runMCPCommandAB(t *testing.T, domainPath, tool string, extra map[string]any) (string, map[string]any) {
	t.Helper()
	// Root PersistentPreRun may consult the update cache under ~/.domaincraft;
	// isolate it like the bridges tests do.
	appdir.SetBaseForTesting(t.TempDir())
	t.Cleanup(func() { appdir.SetBaseForTesting("") })
	args := map[string]any{"domainPath": domainPath}
	maps.Copy(args, extra)
	call, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		t.Fatalf("marshal call: %v", err)
	}
	input := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-03-26\"}}\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + string(call) + "\n"

	cmd := newRootCommand()
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetIn(strings.NewReader(input))
	cmd.SetArgs([]string{"mcp", "--domain", domainPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("mcp command failed: %v\nstderr: %s", err, stderr.String())
	}
	raw := stdout.String()
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 JSON-RPC lines on stdout, got %d:\n%s", len(lines), raw)
	}
	var msg struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &msg); err != nil {
		t.Fatalf("stdout line 2 is not JSON-RPC: %v\n%s", err, lines[1])
	}
	if msg.Result.IsError {
		t.Fatalf("tool returned isError: %s", msg.Result.Content[0].Text)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(msg.Result.Content[0].Text), &payload); err != nil {
		t.Fatalf("tool text payload is not JSON: %v", err)
	}
	return raw, payload
}

// TestValidateParityCLIvsMCPAB pins the contract-gate promise: the MCP tool
// and the CLI validate command must agree on every fixture — an agent-scoped
// validation that diverges from CI validation is worse than none.
func TestValidateParityCLIvsMCPAB(t *testing.T) {
	cases := []struct {
		name         string
		yaml         string
		wantOK       bool
		wantErr      int // minimum hard-error count MCP must report when invalid
		wantWarnings int // minimum warning count MCP must surface
	}{
		{"valid model", mcpValidYAML, true, 0, 0},
		{"warning only", mcpWarningYAML, true, 0, 1},
		{"broken relation", mcpInvalidYAML, false, 1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			domainPath := filepath.Join(workDir, "domain.yaml")
			if err := os.WriteFile(domainPath, []byte(tc.yaml), 0o644); err != nil {
				t.Fatalf("write domain: %v", err)
			}

			cliCmd := newRootCommand()
			cliCmd.SetOut(&bytes.Buffer{})
			cliCmd.SetErr(&bytes.Buffer{})
			cliCmd.SetArgs([]string{"validate", "--domain", domainPath})
			cliErr := cliCmd.Execute()
			cliOK := cliErr == nil
			if cliOK != tc.wantOK {
				t.Fatalf("CLI validate ok = %v (err=%v), want %v", cliOK, cliErr, tc.wantOK)
			}

			_, payload := runMCPCommandAB(t, domainPath, "validate_domain", nil)
			mcpValid, _ := payload["valid"].(bool)
			if mcpValid != cliOK {
				t.Errorf("A/B parity broken: CLI valid=%v, MCP valid=%v (payload %v)", cliOK, mcpValid, payload)
			}
			if errs, _ := payload["errors"].([]any); len(errs) < tc.wantErr {
				t.Errorf("MCP errors = %v, want at least %d", payload["errors"], tc.wantErr)
			}
			if warns, _ := payload["warnings"].([]any); len(warns) < tc.wantWarnings {
				t.Errorf("MCP warnings = %v, want at least %d", payload["warnings"], tc.wantWarnings)
			}
		})
	}
}

// TestMCPCommandDeterminismAB: two identical mcp invocations must produce
// byte-identical stdout.
func TestMCPCommandDeterminismAB(t *testing.T) {
	workDir := t.TempDir()
	domainPath := filepath.Join(workDir, "domain.yaml")
	if err := os.WriteFile(domainPath, []byte(mcpValidYAML), 0o644); err != nil {
		t.Fatalf("write domain: %v", err)
	}
	rawA, _ := runMCPCommandAB(t, domainPath, "explain_entity", map[string]any{"entity": "User"})
	rawB, _ := runMCPCommandAB(t, domainPath, "explain_entity", map[string]any{"entity": "User"})
	if rawA != rawB {
		t.Fatalf("identical MCP invocations diverged:\nA: %s\nB: %s", rawA, rawB)
	}
}
