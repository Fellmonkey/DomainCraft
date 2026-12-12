package ir

import (
	"reflect"
	"testing"
)

func testEntity() Entity {
	category := Entity{
		Name: "Category",
		Fields: []Field{
			{Name: "id", DatabaseType: "uuid", IsPrimary: true},
			{Name: "name", DatabaseType: "string"},
			{Name: "slug", DatabaseType: "string"},
			{Name: "sortOrder", DatabaseType: "int"},
		},
	}
	return Entity{
		Name: "Product",
		Fields: []Field{
			{Name: "id", DatabaseType: "uuid", IsPrimary: true},
			{Name: "name", DatabaseType: "string"},
			{Name: "description", DatabaseType: "text"},
			{Name: "price", DatabaseType: "decimal"},
			{Name: "stock", DatabaseType: "int"},
			{Name: "active", DatabaseType: "boolean"},
			{Name: "status", DatabaseType: "Status"},
			{Name: "sku", DatabaseType: "string"},
			{Name: "tags", DatabaseType: "array(string)"},
			{Name: "meta", DatabaseType: "jsonb"},
			{Name: "config", DatabaseType: "json"},
			{Name: "internalNotes", DatabaseType: "string", IsHidden: true},
			{Name: "categoryId", DatabaseType: "uuid", IsRelation: true, RelationTarget: "Category"},
			{Name: "createdAt", DatabaseType: "datetime"}, // feature field
		},
		RelationsOut: []Relation{
			{FieldName: "categoryId", TargetEntity: &category, NavigationName: "Category", IsMany: false},
		},
	}
}

func TestSearchableSortableFilterableFields(t *testing.T) {
	t.Parallel()
	e := testEntity()

	names := func(fields []Field) []string {
		var out []string
		for _, f := range fields {
			out = append(out, f.Name)
		}
		return out
	}

	if got := names(e.SearchableFields()); !reflect.DeepEqual(got, []string{"name", "description", "sku"}) {
		t.Errorf("SearchableFields = %v, want [name description sku]", got)
	}
	if got := names(e.SortableFields()); !reflect.DeepEqual(got, []string{"name", "description", "price", "stock", "active", "sku", "createdAt"}) {
		t.Errorf("SortableFields = %v", got)
	}
	// Filterable adds the enum and the audit timestamp createdAt (the one
	// feature-field exception); excludes arrays/json/relations/other
	// feature fields/primary.
	if got := names(e.FilterableFields()); !reflect.DeepEqual(got, []string{"name", "description", "price", "stock", "active", "status", "sku", "createdAt"}) {
		t.Errorf("FilterableFields = %v", got)
	}
}

func TestFilterOperators(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		dbType string
		want   []FilterOp
	}{
		{"string", "string", []FilterOp{OpEq, OpNe, OpContains, OpStartsWith, OpEndsWith, OpIn}},
		{"boolean", "boolean", []FilterOp{OpEq, OpNe}},
		{"decimal", "decimal", []FilterOp{OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn}},
		{"uuid", "uuid", []FilterOp{OpEq, OpNe, OpIn}},
		{"enum_status", "Status", []FilterOp{OpEq, OpNe, OpIn}},
		{"array_string", "array(string)", nil},
		{"jsonb", "jsonb", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := Field{DatabaseType: c.dbType}
			got := f.FilterOperators()
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("FilterOperators(%q) = %v, want %v", c.dbType, got, c.want)
			}
		})
	}
}

func TestAllFilterOperators(t *testing.T) {
	t.Parallel()
	got := (Project{}).AllFilterOperators()
	want := []FilterOp{OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn, OpContains, OpStartsWith, OpEndsWith}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AllFilterOperators() = %v, want %v", got, want)
	}
}

func TestFilterablePaths(t *testing.T) {
	t.Parallel()
	e := testEntity()
	paths := e.FilterablePaths()

	byPath := map[string]FilterPathSpec{}
	for _, p := range paths {
		byPath[p.Path] = p
	}

	if p, ok := byPath["sku"]; !ok || p.Kind != SegmentScalar {
		t.Errorf("sku path missing or wrong kind: %+v", p)
	}
	if p, ok := byPath["category.name"]; !ok || p.Kind != SegmentRelation {
		t.Errorf("category.name path missing or wrong kind: %+v", p)
	}
	if p, ok := byPath["meta"]; !ok || p.Kind != SegmentJSON || len(p.Operators) != 10 {
		t.Errorf("meta (jsonb) path missing or wrong: %+v", p)
	}
	if p, ok := byPath["config"]; !ok || p.Kind != SegmentJSON || len(p.Operators) != 6 {
		t.Errorf("config (json) path missing or wrong (want 6 text ops): %+v", p)
	}

	// Deterministic sorted order.
	for i := 1; i < len(paths); i++ {
		if paths[i-1].Path >= paths[i].Path {
			t.Errorf("paths not sorted: %q >= %q", paths[i-1].Path, paths[i].Path)
		}
	}
}

func TestQuerySchema(t *testing.T) {
	t.Parallel()
	e := testEntity()
	q := e.QuerySchema()

	// The single entry point must match the individual lists exactly.
	if !reflect.DeepEqual(q.Searchable, e.SearchableFields()) {
		t.Errorf("QuerySchema.Searchable != SearchableFields()")
	}
	if !reflect.DeepEqual(q.Sortable, e.SortableFields()) {
		t.Errorf("QuerySchema.Sortable != SortableFields()")
	}
	if !reflect.DeepEqual(q.Filterable, e.FilterablePaths()) {
		t.Errorf("QuerySchema.Filterable != FilterablePaths()")
	}

	if len(q.Searchable) == 0 || len(q.Sortable) == 0 || len(q.Filterable) == 0 {
		t.Errorf("QuerySchema should be non-empty for the test entity: %+v", q)
	}
}

// TestAuditTimestampsAreSortable is the regression check for
// sort=-createdAt / sort=-updatedAt being rejected with 400: the audit
// timestamps are ordinary datetime columns, so they must be sortable like
// any user datetime field, while every other feature field stays excluded
// from sorting. The audit pair is also filterable (the one feature-field
// exception in spec/query.md) with the datetime operator set; every other
// feature field stays out of the filterable surface.
func TestAuditTimestampsAreSortable(t *testing.T) {
	t.Parallel()

	fieldNames := func(fields []Field) map[string]bool {
		out := make(map[string]bool, len(fields))
		for _, f := range fields {
			out[f.Name] = true
		}
		return out
	}

	e := Entity{
		Name: "Product",
		Fields: []Field{
			{Name: "id", DatabaseType: "uuid", IsPrimary: true},
			{Name: "name", DatabaseType: "string"},
			{Name: "createdAt", DatabaseType: "datetime"},   // audit feature field
			{Name: "updatedAt", DatabaseType: "datetime"},   // audit feature field
			{Name: "createdBy", DatabaseType: "uuid"},       // audit_log feature field
			{Name: "updatedBy", DatabaseType: "uuid"},       // audit_log feature field
			{Name: "deletedAt", DatabaseType: "datetime"},   // soft_delete feature field
			{Name: "version", DatabaseType: "int"},          // optimistic_lock feature field
		},
	}

	sortable := fieldNames(e.SortableFields())
	for _, want := range []string{"name", "createdAt", "updatedAt"} {
		if !sortable[want] {
			t.Errorf("SortableFields() missing %q, got %v", want, e.SortableFields())
		}
	}
	for _, excluded := range []string{"createdBy", "updatedBy", "deletedAt", "version"} {
		if sortable[excluded] {
			t.Errorf("SortableFields() must exclude feature field %q", excluded)
		}
	}

	byPath := make(map[string]FilterPathSpec)
	for _, p := range e.FilterablePaths() {
		byPath[p.Path] = p
	}
	for _, want := range []string{"createdAt", "updatedAt"} {
		p, ok := byPath[want]
		if !ok {
			t.Errorf("FilterablePaths() missing audit timestamp %q, got %v", want, e.FilterablePaths())
			continue
		}
		if p.Kind != SegmentScalar {
			t.Errorf("FilterablePaths()[%q].Kind = %q, want %q", want, p.Kind, SegmentScalar)
		}
		// Datetime operator set, same as an ordinary datetime field.
		wantOps := []FilterOp{OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn}
		if !reflect.DeepEqual(p.Operators, wantOps) {
			t.Errorf("FilterablePaths()[%q].Operators = %v, want %v", want, p.Operators, wantOps)
		}
	}
	for _, excluded := range []string{"createdBy", "updatedBy", "deletedAt", "version"} {
		if _, ok := byPath[excluded]; ok {
			t.Errorf("FilterablePaths() must exclude feature field %q", excluded)
		}
	}

	// Without the audit feature there are no such fields to expose.
	plain := Entity{
		Name: "Plain",
		Fields: []Field{
			{Name: "id", DatabaseType: "uuid", IsPrimary: true},
			{Name: "name", DatabaseType: "string"},
		},
	}
	if got := fieldNames(plain.SortableFields()); got["createdAt"] || got["updatedAt"] {
		t.Errorf("entity without audit must not expose createdAt/updatedAt as sortable, got %v", got)
	}
	for _, p := range plain.FilterablePaths() {
		if p.Path == "createdAt" || p.Path == "updatedAt" {
			t.Errorf("entity without audit must not expose %q as filterable", p.Path)
		}
	}
}

func TestCursorField(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		pkType string
		want   bool
	}{
		{"int", "int", true},
		{"bigint", "bigint", true},
		{"uuid", "uuid", false},
		{"string", "string", false},
		{"date", "date", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := Entity{Fields: []Field{{Name: "id", DatabaseType: c.pkType, IsPrimary: true}}}
			got := e.CursorField()
			if (got != nil) != c.want {
				t.Errorf("CursorField(pk=%s) = %v, want non-nil=%v", c.pkType, got != nil, c.want)
			}
		})
	}

	// No PK -> nil.
	if got := (Entity{Fields: []Field{{Name: "name"}}}).CursorField(); got != nil {
		t.Errorf("CursorField() with no PK = %v, want nil", got)
	}
}
