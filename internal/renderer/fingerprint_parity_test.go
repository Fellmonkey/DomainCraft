package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestSecretFingerprintParityFullHex is the regression check for the
// runtime-config wire contract drifting between bridges: the C#
// integration admin API returns the full SHA-256 hex of the secret in
// secretFingerprint (the admin UI shows the last 4 itself), while the Go
// bridge truncated to the last 4 hex chars server-side. The same secret
// therefore had different fingerprints per stack, and the Go value
// collided at 16 bits. Both bridges must emit the full hex digest.
func TestSecretFingerprintParityFullHex(t *testing.T) {
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
  runtime_config: true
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
  providers: [google]
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}
	if !project.HasRuntimeConfig() {
		t.Fatal("test project must have runtime_config enabled")
	}

	// --- Go stack: full hex, no server-side truncation ---
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	goR, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	goFiles, err := goR.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	var goFingerprintSrc string
	for _, f := range goFiles {
		if strings.Contains(f.Content, "func SecretFingerprint(") {
			goFingerprintSrc = f.Content
			break
		}
	}
	if goFingerprintSrc == "" {
		t.Fatal("generated Go SecretFingerprint function not found")
	}
	if !strings.Contains(goFingerprintSrc, "hex.EncodeToString(sum[:])") {
		t.Errorf("Go SecretFingerprint must return the full SHA-256 hex:\n%s", goFingerprintSrc)
	}
	if strings.Contains(goFingerprintSrc, "h[len(h)-4:]") {
		t.Errorf("Go SecretFingerprint still truncates server-side (drifted from the C# contract):\n%s", goFingerprintSrc)
	}

	// --- C# stack: full hex (the reference behaviour) ---
	csFiles, err := csharpChainRenderer(t).RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	var csFingerprintSrc string
	for _, f := range csFiles {
		if strings.Contains(f.Content, "private static string Fingerprint(string secret)") {
			csFingerprintSrc = f.Content
			break
		}
	}
	if csFingerprintSrc == "" {
		t.Fatal("generated C# Fingerprint helper not found")
	}
	if !strings.Contains(csFingerprintSrc, "Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(secret))).ToLowerInvariant()") {
		t.Errorf("C# Fingerprint must stay the full lowercase SHA-256 hex:\n%s", csFingerprintSrc)
	}
}
