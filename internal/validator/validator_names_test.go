package validator

import (
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/parser"
)

func hasWarning(errs []ValidationError, substr string) bool {
	for _, e := range errs {
		if e.Warning && strings.Contains(e.Message, substr) {
			return true
		}
	}
	return false
}

// Entity/enum names that collide with BCL types reachable via implicit
// usings (Task, TaskStatus, ...) must warn at validation time: the C#
// bridge cannot compile them unambiguously today (CS0104), and the author
// should learn that from `domaincraft validate`, not from dotnet build.
func TestValidateReservedTypeNameWarnings(t *testing.T) {
	t.Parallel()

	t.Run("entity named Task warns", func(t *testing.T) {
		t.Parallel()
		schema := schemaWithFields(t, "Task",
			"id", "uuid [primary]",
			"title", "string [required]",
		)
		schema.Auth = &parser.AuthConfig{Type: "none"}
		if !hasWarning(New(schema).Validate(), "collides with a BCL type name") {
			t.Fatalf("expected BCL collision warning for entity Task, got %v", New(schema).Validate())
		}
	})

	t.Run("enum named TaskStatus warns", func(t *testing.T) {
		t.Parallel()
		schema := schemaWithFields(t, "Item",
			"id", "uuid [primary]",
			"status", "enum(TaskStatus) [required]",
		)
		schema.Enums = map[string][]string{"TaskStatus": {"Todo", "Done"}}
		schema.Auth = &parser.AuthConfig{Type: "none"}
		if !hasWarning(New(schema).Validate(), "collides with a BCL type name") {
			t.Fatalf("expected BCL collision warning for enum TaskStatus, got %v", New(schema).Validate())
		}
	})

	t.Run("ordinary names do not warn", func(t *testing.T) {
		t.Parallel()
		schema := schemaWithFields(t, "WorkItem",
			"id", "uuid [primary]",
			"status", "enum(WorkStatus) [required]",
		)
		schema.Enums = map[string][]string{"WorkStatus": {"Todo", "Done"}}
		schema.Auth = &parser.AuthConfig{Type: "none"}
		if hasWarning(New(schema).Validate(), "collides with a BCL type name") {
			t.Fatalf("unexpected BCL collision warning for WorkItem/WorkStatus: %v", New(schema).Validate())
		}
	})
}
