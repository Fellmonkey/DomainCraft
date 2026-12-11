package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestGoRestCreatePresetsDeclaredDefaults is the regression check for the
// go-rest create path rejecting fields that declare a default in domain.yaml
// (POST without `status` against a required enum with default:Active failed
// REQUIRED while csharp-rest silently applied the default). The create
// handler must preset defaults before validation and ApplyInput, and the
// full-update path must keep its full-DTO semantics (no preset).
func TestGoRestCreatePresetsDeclaredDefaults(t *testing.T) {
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
database: postgresql
enums:
  ProjectStatus:
    - Active
    - Archived
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
  Project:
    fields:
      id: uuid [primary]
      name: string [required, max:255]
      status: enum(ProjectStatus) [required, default:Active]
      seats: int [required, default:1]
      active: boolean [default:true]
      label: string [required, default:"pending"]
auth:
  type: jwt
  roles: [Admin, User]
  entity: User
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}

	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	r, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]string, len(files))
	for _, f := range files {
		byPath[f.Path] = f.Content
	}

	httpSrc, ok := byPath["internal/httpapi/project.go"]
	if !ok {
		t.Fatal("generated internal/httpapi/project.go is missing")
	}
	createStart := strings.Index(httpSrc, "func (d *Deps) createProject")
	updateStart := strings.Index(httpSrc, "func (d *Deps) updateProject")
	if createStart < 0 || updateStart < 0 || updateStart < createStart {
		t.Fatalf("create/update handlers not found (create=%d, update=%d)", createStart, updateStart)
	}
	createSrc := httpSrc[createStart:updateStart]
	presetAt := strings.Index(createSrc, "e.ApplyDefaults(in)")
	validateAt := strings.Index(createSrc, "store.ValidateProjectInput(in, false)")
	applyAt := strings.Index(createSrc, "e.ApplyInput(in)")
	if presetAt < 0 || validateAt < 0 || applyAt < 0 {
		t.Fatalf("create path is missing preset/validate/apply steps:\n%s", createSrc)
	}
	if !(presetAt < validateAt && validateAt < applyAt) {
		t.Errorf("create path order = preset(%d) < validate(%d) < apply(%d), want preset before validation before ApplyInput:\n%s",
			presetAt, validateAt, applyAt, createSrc)
	}

	updateSrc := httpSrc[updateStart:]
	if strings.Contains(updateSrc, "e.ApplyDefaults(in)") {
		t.Errorf("full-update path must not preset defaults (full DTO semantics):\n%s", updateSrc[:strings.Index(updateSrc, "func (d *Deps) patchProject")])
	}

	modelSrc, ok := byPath["internal/domain/project.go"]
	if !ok {
		t.Fatal("generated internal/domain/project.go is missing")
	}
	defaultsStart := strings.Index(modelSrc, "func (e *Project) ApplyDefaults")
	if defaultsStart < 0 {
		t.Fatalf("generated ApplyDefaults is missing:\n%s", modelSrc)
	}
	defaultsSrc := modelSrc[defaultsStart:]
	if end := strings.Index(defaultsSrc, "\n// --- query schema"); end >= 0 {
		defaultsSrc = defaultsSrc[:end]
	}
	for _, want := range []string{
		`e.Status = ProjectStatus(StatusWireDefault)`,
		`in.Status = &StatusWireDefault`,
		`in.Seats = &SeatsDefault`,
		`in.Active = &ActiveDefault`,
		`in.Label = &LabelDefault`,
	} {
		if !strings.Contains(defaultsSrc, want) {
			t.Errorf("generated ApplyDefaults is missing %q:\n%s", want, defaultsSrc)
		}
	}
}
