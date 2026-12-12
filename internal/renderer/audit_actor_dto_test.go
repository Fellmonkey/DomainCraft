package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestAuditActorFieldsExcludedFromResponseProjections is the regression check
// for the audit_log privacy fix (security audit P2#17): the actor UUIDs
// createdBy/updatedBy must never appear in a response representation — the
// C# response DTO (and its mapper), the Go entity JSON tags, or the TS read
// types — while createdAt stays exposed and the fields themselves remain in
// the stored entity (DB columns, internal assignments).
func TestAuditActorFieldsExcludedFromResponseProjections(t *testing.T) {
	t.Parallel()
	project := auditActorProject(t)
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))

	render := func(t *testing.T, chain []string) map[string]string {
		t.Helper()
		r, err := NewFromFS(fsys, chain, nil)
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
		return byPath
	}
	mustFile := func(t *testing.T, byPath map[string]string, path string) string {
		t.Helper()
		src, ok := byPath[path]
		if !ok {
			t.Fatalf("generated %s is missing", path)
		}
		return src
	}
	between := func(t *testing.T, src, start, end string) string {
		t.Helper()
		i := strings.Index(src, start)
		j := strings.Index(src, end)
		if i < 0 || j < 0 || j < i {
			t.Fatalf("markers %q..%q not found in order", start, end)
		}
		return src[i:j]
	}

	t.Run("csharp-rest response DTO", func(t *testing.T) {
		byPath := render(t, []string{
			"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest",
		})
		controller := mustFile(t, byPath, "src/WebApi/Controllers/ProductsController.g.cs")

		dto := between(t, controller, "public class ProductDto", "public class CreateProductRequest")
		for _, leaked := range []string{"CreatedBy", "UpdatedBy"} {
			if strings.Contains(dto, leaked) {
				t.Errorf("response DTO leaks audit actor %s:\n%s", leaked, dto)
			}
		}
		if !strings.Contains(dto, "CreatedAt") {
			t.Errorf("response DTO must keep CreatedAt:\n%s", dto)
		}

		mapper := between(t, controller, "private ProductDto MapToDto", "private void MapCreateRequestToEntity")
		for _, leaked := range []string{"CreatedBy", "UpdatedBy"} {
			if strings.Contains(mapper, leaked) {
				t.Errorf("MapToDto leaks audit actor %s:\n%s", leaked, mapper)
			}
		}

		// Internal logic stays: the controller still stamps the entity fields.
		if !strings.Contains(controller, "entity.CreatedBy = GetCurrentUserId()") {
			t.Error("controller must still stamp entity.CreatedBy on create")
		}
	})

	t.Run("go-rest entity JSON", func(t *testing.T) {
		byPath := render(t, []string{"go/core", "go/domain", "go/persistence", "go/rest"})
		model := mustFile(t, byPath, "internal/domain/product.go")

		for _, field := range []string{"CreatedBy", "UpdatedBy"} {
			line := ""
			for _, l := range strings.Split(model, "\n") {
				if strings.Contains(l, field+" ") {
					line = l
					break
				}
			}
			if line == "" {
				t.Fatalf("entity field %s missing — it must stay in the stored entity", field)
			}
			if !strings.Contains(line, `json:"-"`) {
				t.Errorf("%s must serialize as json:\"-\", got line: %s", field, line)
			}
		}
		for _, leaked := range []string{`json:"createdBy"`, `json:"updatedBy"`} {
			if strings.Contains(model, leaked) {
				t.Errorf("entity JSON leaks audit actor via %s", leaked)
			}
		}
		if !strings.Contains(model, `json:"createdAt"`) {
			t.Error("entity JSON must keep createdAt")
		}
		// DB surface stays: the pgx column list still scans the audit columns.
		for _, col := range []string{`"created_by"`, `"updated_by"`} {
			if !strings.Contains(model, col) {
				t.Errorf("entity columns must keep DB column %s", col)
			}
		}
	})

	t.Run("ts-core read types", func(t *testing.T) {
		byPath := render(t, []string{"typescript/core"})
		types := mustFile(t, byPath, "src/generated/types.ts")
		for _, leaked := range []string{"createdBy", "updatedBy"} {
			if strings.Contains(types, leaked) {
				t.Errorf("TS read types leak audit actor %q", leaked)
			}
		}
		if !strings.Contains(types, "createdAt") {
			t.Error("TS read types must keep createdAt")
		}
	})
}

func auditActorProject(t *testing.T) *ir.Project {
	t.Helper()
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
database: postgresql
entities:
  Product:
    fields:
      id: uuid [primary]
      title: string [required, max:255]
    features: [audit, audit_log]
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}
	return project
}
