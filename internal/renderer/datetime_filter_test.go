package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestCsharpRestDatetimeFilterParsingAndAuditFilterable is the regression
// check for two datetime-filter bugs found live on kitchen-sink:
//
//   - the C# FilterParser.ParseTerm split on every ':' and demanded exactly
//     3 parts, so an ISO value with a time (2020-01-01T00:00:00Z) was
//     rejected with 400 — the value must be the remainder after the first
//     two colons, like the Go parser;
//   - the C# DateTime coercion parsed with RoundtripKind but a date-only or
//     naive value stays Unspecified, which Npgsql rejects for timestamptz
//     (500 on a valid filter) — Unspecified must be stamped Utc.
//
// It also pins the second half of the audit-sortable work: createdAt /
// updatedAt are filterable (ordinary datetime operators), while createdBy /
// updatedBy / deletedAt / version stay excluded. The Go bridge gets the
// same assertions on its generated ParseTime (date-only / naive accepted
// as UTC) so the two query parsers cannot drift apart again.
func TestCsharpRestDatetimeFilterParsingAndAuditFilterable(t *testing.T) {
	schema, err := parser.ParseYAML([]byte(`project:
  name: Shop
database: postgresql
entities:
  Project:
    features: [audit, audit_log, soft_delete, optimistic_lock]
    fields:
      id: uuid [primary]
      name: string [required, max:255]
      startsAt: datetime [optional]
      budgetedAt: date [optional]
    permissions:
      read: ["*"]
      create: ["*"]
      update: ["*"]
      delete: ["*"]
`))
	if err != nil {
		t.Fatal(err)
	}
	project, err := ir.Build(schema)
	if err != nil {
		t.Fatal(err)
	}

	// IR surface: the audit pair is filterable, other feature fields are not.
	var entity *ir.Entity
	for i := range project.Entities {
		if project.Entities[i].Name == "Project" {
			entity = &project.Entities[i]
		}
	}
	if entity == nil {
		t.Fatal("Project entity missing from IR")
	}
	filterable := make(map[string]ir.FilterPathSpec)
	for _, p := range entity.FilterablePaths() {
		filterable[p.Path] = p
	}
	for _, want := range []string{"createdAt", "updatedAt", "startsAt", "budgetedAt"} {
		if _, ok := filterable[want]; !ok {
			t.Errorf("FilterablePaths() missing %q, got %v", want, entity.FilterablePaths())
		}
	}
	for _, excluded := range []string{"createdBy", "updatedBy", "deletedAt", "version"} {
		if _, ok := filterable[excluded]; ok {
			t.Errorf("FilterablePaths() must exclude feature field %q", excluded)
		}
	}
	if p := filterable["createdAt"]; len(p.Operators) != 7 {
		t.Errorf("createdAt operators = %v, want the 7 ordered datetime operators", p.Operators)
	}

	// C# generated query runtime: 3-part-limited split + Utc coercion.
	csFiles, err := csharpChainRenderer(t).RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	csByPath := make(map[string]string, len(csFiles))
	for _, f := range csFiles {
		csByPath[f.Path] = f.Content
	}
	querySrc, ok := csByPath["src/Application/Query/Query.g.cs"]
	if !ok {
		t.Fatal("generated src/Application/Query/Query.g.cs is missing")
	}
	for _, want := range []string{
		"s.Split(':', 3)",
		"DateTimeStyles.RoundtripKind",
		"DateTimeKind.Unspecified",
		"DateTime.SpecifyKind(parsed, DateTimeKind.Utc)",
	} {
		if !strings.Contains(querySrc, want) {
			t.Errorf("generated Query.g.cs is missing %q", want)
		}
	}
	if strings.Contains(querySrc, "s.Split(':')") {
		t.Error("generated Query.g.cs still splits on every ':' (ISO times with colons are rejected)")
	}

	repoSrc, ok := csByPath["src/Infrastructure/Repositories/ProjectRepository.g.cs"]
	if !ok {
		t.Fatal("generated ProjectRepository.g.cs is missing")
	}
	for _, want := range []string{`["createdAt"]`, `["updatedAt"]`} {
		if !strings.Contains(repoSrc, want) {
			t.Errorf("generated ProjectRepository.g.cs filterable map is missing %q", want)
		}
	}
	for _, excluded := range []string{`["createdBy"]`, `["updatedBy"]`, `["deletedAt"]`, `["version"]`} {
		if strings.Contains(repoSrc, excluded) {
			t.Errorf("generated ProjectRepository.g.cs filterable map must exclude %q", excluded)
		}
	}

	// Go generated query runtime: ParseTime accepts date-only / naive as UTC.
	fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
	goRenderer, err := NewFromFS(fsys, []string{"go/core", "go/domain", "go/persistence", "go/rest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	goFiles, err := goRenderer.RenderMemory(project, nil)
	if err != nil {
		t.Fatal(err)
	}
	goByPath := make(map[string]string, len(goFiles))
	for _, f := range goFiles {
		goByPath[f.Path] = f.Content
	}
	goQuerySrc, ok := goByPath["internal/domain/query.go"]
	if !ok {
		t.Fatal("generated internal/domain/query.go is missing")
	}
	parseTimeStart := strings.Index(goQuerySrc, "// ParseTime parses")
	parseTimeEnd := strings.Index(goQuerySrc, "func validEmail")
	if parseTimeStart < 0 || parseTimeEnd < 0 || parseTimeEnd < parseTimeStart {
		t.Fatal("generated ParseTime not found in internal/domain/query.go")
	}
	parseTimeSrc := goQuerySrc[parseTimeStart:parseTimeEnd]
	for _, want := range []string{`"2006-01-02T15:04:05"`, `"2006-01-02"`, "time.UTC"} {
		if !strings.Contains(parseTimeSrc, want) {
			t.Errorf("generated ParseTime is missing %q (date-only/naive datetime filters regress to 400):\n%s", want, parseTimeSrc)
		}
	}
}
