package ir

import (
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/lexer"
	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/testutil"
)

func TestBuildCreatesRelations(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Product", "Category"},
		Entities: map[string]*parser.ParsedEntity{
			"Product": {
				Name:       "Product",
				NamePlural: "Products",
				FieldOrder: []string{"id", "categoryId"},
				Fields: map[string]*parser.ParsedField{
					"id":         testutil.MustParsedField(t, "id", "uuid [primary]"),
					"categoryId": testutil.MustParsedField(t, "categoryId", "relation(Category)"),
				},
			},
			"Category": {
				Name:       "Category",
				NamePlural: "Categories",
				FieldOrder: []string{"id"},
				Fields: map[string]*parser.ParsedField{
					"id": testutil.MustParsedField(t, "id", "uuid [primary]"),
				},
			},
		},
	}
	schema.Entities["Product"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if len(projectIR.Entities) != 2 {
		t.Fatalf("got %d entities, want 2", len(projectIR.Entities))
	}

	// After topological sort, Category (no deps) comes before Product (depends on Category).
	categoryIR := projectIR.Entities[0]
	if categoryIR.Name != "Category" {
		t.Fatalf("expected Category first, got %s", categoryIR.Name)
	}
	if len(categoryIR.RelationsIn) != 1 {
		t.Fatalf("expected one incoming relation on Category")
	}

	productIR := projectIR.Entities[1]
	if productIR.Name != "Product" {
		t.Fatalf("expected Product second, got %s", productIR.Name)
	}
	if len(productIR.RelationsOut) != 1 {
		t.Fatalf("expected one outgoing relation")
	}
	if productIR.RelationsOut[0].NavigationName == "" {
		t.Fatalf("navigation name must not be empty")
	}
}

func TestBuildResolvesEnumTypes(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Product"},
		Enums:       map[string][]string{"ProductStatus": {"DRAFT", "PUBLISHED"}, "Tag": {"A", "B"}},
		Entities: map[string]*parser.ParsedEntity{
			"Product": {
				Name:       "Product",
				NamePlural: "Products",
				FieldOrder: []string{"id", "status", "tags"},
				Fields: map[string]*parser.ParsedField{
					"id":     testutil.MustParsedField(t, "id", "uuid [primary]"),
					"status": testutil.MustParsedField(t, "status", "enum(ProductStatus)"),
					"tags":   testutil.MustParsedField(t, "tags", "array(Tag)"),
				},
			},
		},
	}
	schema.Entities["Product"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	product := projectIR.Entities[0]

	// id should be "uuid"
	if id := product.Fields[0]; id.DatabaseType != "uuid" {
		t.Errorf("id.DatabaseType = %q, want %q", id.DatabaseType, "uuid")
	}

	// enum should store raw name
	if status := product.Fields[1]; status.DatabaseType != "ProductStatus" {
		t.Errorf("status.DatabaseType = %q, want %q", status.DatabaseType, "ProductStatus")
	}

	// array(enum) should store raw enum name
	if tags := product.Fields[2]; tags.DatabaseType != "array(Tag)" {
		t.Errorf("tags.DatabaseType = %q, want %q", tags.DatabaseType, "array(Tag)")
	}
}

func TestBuildResolvesPrimitiveTypes(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"User"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				FieldOrder: []string{"id", "name", "count", "price", "active", "born", "created", "data", "items"},
				Fields: map[string]*parser.ParsedField{
					"id":      testutil.MustParsedField(t, "id", "uuid [primary]"),
					"name":    testutil.MustParsedField(t, "name", "string"),
					"count":   testutil.MustParsedField(t, "count", "bigint"),
					"price":   testutil.MustParsedField(t, "price", "decimal"),
					"active":  testutil.MustParsedField(t, "active", "boolean"),
					"born":    testutil.MustParsedField(t, "born", "date"),
					"created": testutil.MustParsedField(t, "created", "datetime"),
					"data":    testutil.MustParsedField(t, "data", "jsonb"),
					"items":   testutil.MustParsedField(t, "items", "array(int)"),
				},
			},
		},
	}
	schema.Entities["User"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	user := projectIR.Entities[0]

	expected := map[string]string{
		"id":      "uuid",
		"name":    "string",
		"count":   "bigint",
		"price":   "decimal",
		"active":  "boolean",
		"born":    "date",
		"created": "datetime",
		"data":    "jsonb",
		"items":   "array(int)",
	}

	for _, field := range user.Fields {
		want, ok := expected[field.Name]
		if !ok {
			continue
		}
		if field.DatabaseType != want {
			t.Errorf("%s.DatabaseType = %q, want %q", field.Name, field.DatabaseType, want)
		}
	}
}

// relationPKCycleSchema builds a model where each entity's primary key is a
// relation to the other entity. Before the cycle guard this made Build recurse
// through resolveDatabaseType until the process died with a stack overflow.
func relationPKCycleSchema(t *testing.T) *parser.ParsedSchema {
	t.Helper()
	return &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Alpha", "Beta"},
		Entities: map[string]*parser.ParsedEntity{
			"Alpha": {
				Name:       "Alpha",
				NamePlural: "Alphas",
				FieldOrder: []string{"id"},
				Fields: map[string]*parser.ParsedField{
					"id": testutil.MustParsedField(t, "id", "relation(Beta) [primary]"),
				},
			},
			"Beta": {
				Name:       "Beta",
				NamePlural: "Betas",
				FieldOrder: []string{"id"},
				Fields: map[string]*parser.ParsedField{
					"id": testutil.MustParsedField(t, "id", "relation(Alpha) [primary]"),
				},
			},
		},
	}
}

func TestBuildDetectsRelationPrimaryKeyCycle(t *testing.T) {
	t.Parallel()

	project, err := Build(relationPKCycleSchema(t))
	if err == nil {
		t.Fatalf("Build() = %+v, want a cycle error", project)
	}
	if !strings.Contains(err.Error(), "cyclic relation primary key") {
		t.Fatalf("Build() error = %q, want a cycle error", err)
	}
}

func TestResolveDatabaseTypeDetectsCycles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		schema  *parser.ParsedSchema
		field   func(*testing.T, *parser.ParsedSchema) *parser.ParsedField
		wantErr string
		want    string
	}{
		{
			name:   "self relation primary key",
			schema: relationPKCycleSchema(t),
			field: func(_ *testing.T, s *parser.ParsedSchema) *parser.ParsedField {
				f := testutil.MustParsedField(t, "id", "relation(Alpha) [primary]")
				s.Entities["Alpha"].Fields["id"] = f
				return f
			},
			wantErr: "cyclic relation primary key",
		},
		{
			name:   "two entity relation primary key cycle",
			schema: relationPKCycleSchema(t),
			field: func(_ *testing.T, s *parser.ParsedSchema) *parser.ParsedField {
				return s.Entities["Alpha"].Fields["id"]
			},
			wantErr: "cyclic relation primary key",
		},
		{
			name: "relation chain ending in a scalar primary key",
			schema: &parser.ParsedSchema{
				Entities: map[string]*parser.ParsedEntity{
					"Order": {
						FieldOrder: []string{"userId"},
						Fields: map[string]*parser.ParsedField{
							"userId": testutil.MustParsedField(t, "userId", "relation(User)"),
						},
					},
					"User": {
						FieldOrder: []string{"id"},
						Fields: map[string]*parser.ParsedField{
							"id": testutil.MustParsedField(t, "id", "uuid [primary]"),
						},
					},
				},
			},
			field: func(_ *testing.T, s *parser.ParsedSchema) *parser.ParsedField {
				return s.Entities["Order"].Fields["userId"]
			},
			want: "uuid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveDatabaseType(tt.field(t, tt.schema), tt.schema, make(map[string]bool))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("resolveDatabaseType() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveDatabaseType() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("resolveDatabaseType() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNavigationNameStripsIdSuffix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		field   *parser.ParsedField
		wantNav string
	}{
		{
			name:    "categoryId",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "categoryId", Type: "relation", TargetEntity: "Category"}},
			wantNav: "Category",
		},
		{
			name:    "categoryID",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "categoryID", Type: "relation", TargetEntity: "Category"}},
			wantNav: "Category",
		},
		{
			name:    "categoryid does not strip id",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "categoryid", Type: "relation", TargetEntity: "Category"}},
			wantNav: "Categoryid",
		},
		{
			name:    "fluid does not strip id",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "fluid", Type: "string"}},
			wantNav: "Fluid",
		},
		{
			name:    "squid does not strip id",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "squid", Type: "string"}},
			wantNav: "Squid",
		},
		{
			name:    "avoid does not strip id",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "avoid", Type: "string"}},
			wantNav: "Avoid",
		},
		{
			name:    "userId",
			field:   &parser.ParsedField{FieldDefinition: &lexer.FieldDefinition{Name: "userId", Type: "relation", TargetEntity: "User"}},
			wantNav: "User",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.field.NavigationName()
			if got != tt.wantNav {
				t.Errorf("NavigationName() = %q, want %q", got, tt.wantNav)
			}
		})
	}
}

func TestBuildCopiesDescription(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test", Description: "A test project"},
		Database:    "postgresql",
		EntityOrder: []string{"User"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				FieldOrder: []string{"id"},
				Fields: map[string]*parser.ParsedField{
					"id": testutil.MustParsedField(t, "id", "uuid [primary]"),
				},
			},
		},
	}
	schema.Entities["User"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if projectIR.Description != "A test project" {
		t.Errorf("Description = %q, want %q", projectIR.Description, "A test project")
	}
}

func TestBuildCopiesFeaturesMap(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"User"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				Features:   map[string]bool{"audit": true, "soft_delete": true},
				FieldOrder: []string{"id"},
				Fields: map[string]*parser.ParsedField{
					"id": testutil.MustParsedField(t, "id", "uuid [primary]"),
				},
			},
		},
	}
	schema.Entities["User"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	user := projectIR.Entities[0]
	if user.Features == nil {
		t.Fatal("Features map is nil")
	}
	if !user.Features["audit"] {
		t.Error("expected Features[audit] = true")
	}
	if !user.Features["soft_delete"] {
		t.Error("expected Features[soft_delete] = true")
	}
	if user.Features["optimistic_lock"] {
		t.Error("expected Features[optimistic_lock] = false")
	}
	if !user.HasFeature("audit") {
		t.Error("HasFeature('audit') should be true")
	}
	if !user.HasFeature("soft_delete") {
		t.Error("HasFeature('soft_delete') should be true")
	}
	if user.HasFeature("nonexistent") {
		t.Error("HasFeature('nonexistent') should be false")
	}
}

func TestBuildCircularDependency(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"A", "B"},
		Entities: map[string]*parser.ParsedEntity{
			"A": {
				Name:       "A",
				NamePlural: "As",
				FieldOrder: []string{"id", "bRef"},
				Fields: map[string]*parser.ParsedField{
					"id":   testutil.MustParsedField(t, "id", "uuid [primary]"),
					"bRef": testutil.MustParsedField(t, "bRef", "relation(B)"),
				},
			},
			"B": {
				Name:       "B",
				NamePlural: "Bs",
				FieldOrder: []string{"id", "aRef"},
				Fields: map[string]*parser.ParsedField{
					"id":   testutil.MustParsedField(t, "id", "uuid [primary]"),
					"aRef": testutil.MustParsedField(t, "aRef", "relation(A)"),
				},
			},
		},
	}
	schema.Entities["A"].Fields["id"].IsPrimary = true
	schema.Entities["B"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if len(projectIR.Entities) != 2 {
		t.Fatalf("got %d entities, want 2", len(projectIR.Entities))
	}
}

func TestBuildCopiesDatabaseColumnName(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"User"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				FieldOrder: []string{"id", "firstName"},
				Fields: map[string]*parser.ParsedField{
					"id":        testutil.MustParsedField(t, "id", "uuid [primary]"),
					"firstName": testutil.MustParsedField(t, "firstName", "string"),
				},
			},
		},
	}
	schema.Entities["User"].Fields["id"].IsPrimary = true
	schema.Entities["User"].Fields["firstName"].DatabaseColumnName = "first_name"

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	user := projectIR.Entities[0]
	for _, f := range user.Fields {
		if f.Name == "firstName" {
			if f.DatabaseColumnName != "first_name" {
				t.Errorf("DatabaseColumnName = %q, want %q", f.DatabaseColumnName, "first_name")
			}
			return
		}
	}
	t.Fatal("firstName field not found in IR")
}

// TestBuildCopiesFieldOldName verifies the field-level `old_name` rename hint is
// carried into the IR, including the derived old snake_case DB column name that
// bridges use to emit a safe RenameColumn.
func TestBuildCopiesFieldOldName(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Product"},
		Entities: map[string]*parser.ParsedEntity{
			"Product": {
				Name:       "Product",
				NamePlural: "Products",
				FieldOrder: []string{"id", "displayName"},
				Fields: map[string]*parser.ParsedField{
					"id":          testutil.MustParsedField(t, "id", "uuid [primary]"),
					"displayName": testutil.MustParsedField(t, "displayName", "string [required, old_name:productTitle]"),
				},
			},
		},
	}

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	for _, f := range projectIR.Entities[0].Fields {
		if f.Name == "displayName" {
			if f.OldName != "productTitle" {
				t.Errorf("OldName = %q, want %q", f.OldName, "productTitle")
			}
			if f.OldDatabaseColumnName != "product_title" {
				t.Errorf("OldDatabaseColumnName = %q, want %q", f.OldDatabaseColumnName, "product_title")
			}
			return
		}
	}
	t.Fatal("displayName field not found in IR")
}

// TestBuildResolvesTargetEntityAfterTopoSort is a regression test: after the
// topological sort reorders the entity slice, every relation's TargetEntity
// pointer must still point at the correct entity (the in-place reorder used to
// overwrite the backing array the pointers referenced, corrupting the targets).
func TestBuildResolvesTargetEntityAfterTopoSort(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"User", "Product", "Category", "Order", "OrderItem", "Tag", "Review", "Document"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				FieldOrder: []string{"id"},
				Fields:     map[string]*parser.ParsedField{"id": testutil.MustParsedField(t, "id", "uuid [primary]")},
			},
			"Product": {
				Name:       "Product",
				NamePlural: "Products",
				FieldOrder: []string{"id", "categoryId", "supplierId", "tags"},
				Fields: map[string]*parser.ParsedField{
					"id":         testutil.MustParsedField(t, "id", "uuid [primary]"),
					"categoryId": testutil.MustParsedField(t, "categoryId", "relation(Category)"),
					"supplierId": testutil.MustParsedField(t, "supplierId", "relation(User)"),
					"tags":       testutil.MustParsedField(t, "tags", "relation(Tag) [many]"),
				},
			},
			"Category": {
				Name:       "Category",
				NamePlural: "Categories",
				FieldOrder: []string{"id"},
				Fields:     map[string]*parser.ParsedField{"id": testutil.MustParsedField(t, "id", "uuid [primary]")},
			},
			"Order": {
				Name:       "Order",
				NamePlural: "Orders",
				FieldOrder: []string{"id", "userId"},
				Fields: map[string]*parser.ParsedField{
					"id":     testutil.MustParsedField(t, "id", "uuid [primary]"),
					"userId": testutil.MustParsedField(t, "userId", "relation(User)"),
				},
			},
			"OrderItem": {
				Name:       "OrderItem",
				NamePlural: "OrderItems",
				FieldOrder: []string{"id", "orderId", "productId"},
				Fields: map[string]*parser.ParsedField{
					"id":        testutil.MustParsedField(t, "id", "uuid [primary]"),
					"orderId":   testutil.MustParsedField(t, "orderId", "relation(Order)"),
					"productId": testutil.MustParsedField(t, "productId", "relation(Product)"),
				},
			},
			"Tag": {
				Name:       "Tag",
				NamePlural: "Tags",
				FieldOrder: []string{"id"},
				Fields:     map[string]*parser.ParsedField{"id": testutil.MustParsedField(t, "id", "uuid [primary]")},
			},
			"Review": {
				Name:       "Review",
				NamePlural: "Reviews",
				FieldOrder: []string{"id", "productId", "userId"},
				Fields: map[string]*parser.ParsedField{
					"id":        testutil.MustParsedField(t, "id", "uuid [primary]"),
					"productId": testutil.MustParsedField(t, "productId", "relation(Product)"),
					"userId":    testutil.MustParsedField(t, "userId", "relation(User)"),
				},
			},
			"Document": {
				Name:       "Document",
				NamePlural: "Documents",
				FieldOrder: []string{"id", "authorId"},
				Fields: map[string]*parser.ParsedField{
					"id":       testutil.MustParsedField(t, "id", "uuid [primary]"),
					"authorId": testutil.MustParsedField(t, "authorId", "relation(User)"),
				},
			},
		},
	}

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	byName := make(map[string]*Entity, len(projectIR.Entities))
	for i := range projectIR.Entities {
		byName[projectIR.Entities[i].Name] = &projectIR.Entities[i]
	}

	product := byName["Product"]
	if product == nil {
		t.Fatal("Product entity not found")
	}

	wantOut := []struct {
		field  string
		target string
		many   bool
	}{
		{"categoryId", "Category", false},
		{"supplierId", "User", false},
		{"tags", "Tag", true},
	}
	if len(product.RelationsOut) != len(wantOut) {
		t.Fatalf("Product.RelationsOut = %d relations, want %d", len(product.RelationsOut), len(wantOut))
	}
	for i, want := range wantOut {
		rel := product.RelationsOut[i]
		if rel.FieldName != want.field {
			t.Errorf("RelationsOut[%d].FieldName = %q, want %q", i, rel.FieldName, want.field)
		}
		if rel.TargetEntity == nil || rel.TargetEntity.Name != want.target {
			t.Errorf("RelationsOut[%d] (%s) target = %v, want %q", i, rel.FieldName, targetName(rel.TargetEntity), want.target)
		}
		if rel.IsMany != want.many {
			t.Errorf("RelationsOut[%d] (%s) IsMany = %v, want %v", i, rel.FieldName, rel.IsMany, want.many)
		}
	}

	// Every pointer must live in the returned project slice (not a stale copy).
	for i := range projectIR.Entities {
		for _, rel := range projectIR.Entities[i].RelationsOut {
			if rel.TargetEntity != nil && rel.TargetEntity != byName[rel.TargetEntity.Name] {
				t.Errorf("%s.RelationsOut[%s] target pointer is stale", projectIR.Entities[i].Name, rel.FieldName)
			}
		}
		for _, rel := range projectIR.Entities[i].RelationsIn {
			if rel.TargetEntity != nil && rel.TargetEntity != byName[rel.TargetEntity.Name] {
				t.Errorf("%s.RelationsIn[%s] target pointer is stale", projectIR.Entities[i].Name, rel.FieldName)
			}
		}
	}
}

func targetName(e *Entity) string {
	if e == nil {
		return "<nil>"
	}
	return e.Name
}

func findEntity(project *Project, name string) *Entity {
	if project == nil {
		return nil
	}
	for i := range project.Entities {
		if project.Entities[i].Name == name {
			return &project.Entities[i]
		}
	}
	return nil
}

// TestBuildDisambiguatesInverseNavigationNames is a regression test: when two
// relations from the SAME entity point to the SAME target (e.g. EscrowContract
// has both a Buyer and a Seller referencing User), the pluralized inverse name
// "EscrowContracts" would collide and produce duplicate C# navigation properties.
func TestBuildDisambiguatesInverseNavigationNames(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"User", "EscrowContract"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				FieldOrder: []string{"id"},
				Fields:     map[string]*parser.ParsedField{"id": testutil.MustParsedField(t, "id", "uuid [primary]")},
			},
			"EscrowContract": {
				Name:       "EscrowContract",
				NamePlural: "EscrowContracts",
				FieldOrder: []string{"id", "buyer", "seller"},
				Fields: map[string]*parser.ParsedField{
					"id":     testutil.MustParsedField(t, "id", "uuid [primary]"),
					"buyer":  testutil.MustParsedField(t, "buyer", "relation(User) [required, on_delete:restrict]"),
					"seller": testutil.MustParsedField(t, "seller", "relation(User) [required, on_delete:restrict]"),
				},
			},
		},
	}
	schema.Entities["User"].Fields["id"].IsPrimary = true
	schema.Entities["EscrowContract"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	user := findEntity(projectIR, "User")
	if user == nil {
		t.Fatal("User entity not found")
	}
	if len(user.RelationsIn) != 2 {
		t.Fatalf("User.RelationsIn = %d relations, want 2", len(user.RelationsIn))
	}
	seen := make(map[string]bool)
	names := make([]string, 0, len(user.RelationsIn))
	for _, in := range user.RelationsIn {
		if seen[in.InverseNavName] {
			t.Errorf("duplicate inverse navigation name %q on User", in.InverseNavName)
		}
		seen[in.InverseNavName] = true
		names = append(names, in.InverseNavName)
	}
	// The first relation keeps the plural name; the colliding one is prefixed
	// with its field name so both collections exist with unique names.
	want := []string{"EscrowContracts", "SellerEscrowContracts"}
	for i, w := range want {
		if i >= len(names) || names[i] != w {
			t.Errorf("User.RelationsIn[%d].InverseNavName = %v, want %v", i, names, want)
			break
		}
	}

	// The owning relations must reference the SAME disambiguated names so the
	// EF mapping (.WithMany) matches the generated collection properties.
	ec := findEntity(projectIR, "EscrowContract")
	if ec == nil {
		t.Fatal("EscrowContract entity not found")
	}
	invByField := make(map[string]string)
	for _, out := range ec.RelationsOut {
		invByField[out.FieldName] = out.InverseNavName
	}
	if invByField["buyer"] != "EscrowContracts" {
		t.Errorf("buyer inverse = %q, want EscrowContracts", invByField["buyer"])
	}
	if invByField["seller"] != "SellerEscrowContracts" {
		t.Errorf("seller inverse = %q, want SellerEscrowContracts", invByField["seller"])
	}
}

// TestBuildReconcilesOneToManyDeclaredOnBothSides is a regression test: a
// `[many]` relation whose target declares a single FK back describes the SAME
// one-to-many relationship, not a many-to-many. Without reconciliation the C#
// bridge would emit a spurious EF join table AND a bogus inverse collection.
func TestBuildReconcilesOneToManyDeclaredOnBothSides(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Wallet", "WalletTransaction"},
		Entities: map[string]*parser.ParsedEntity{
			"Wallet": {
				Name:       "Wallet",
				NamePlural: "Wallets",
				FieldOrder: []string{"id", "transactions"},
				Fields: map[string]*parser.ParsedField{
					"id":           testutil.MustParsedField(t, "id", "uuid [primary]"),
					"transactions": testutil.MustParsedField(t, "transactions", "relation(WalletTransaction) [many]"),
				},
			},
			"WalletTransaction": {
				Name:       "WalletTransaction",
				NamePlural: "WalletTransactions",
				FieldOrder: []string{"id", "wallet"},
				Fields: map[string]*parser.ParsedField{
					"id":     testutil.MustParsedField(t, "id", "uuid [primary]"),
					"wallet": testutil.MustParsedField(t, "wallet", "relation(Wallet) [required, on_delete:cascade]"),
				},
			},
		},
	}
	schema.Entities["Wallet"].Fields["id"].IsPrimary = true
	schema.Entities["WalletTransaction"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	wallet := findEntity(projectIR, "Wallet")
	if wallet == nil {
		t.Fatal("Wallet entity not found")
	}

	// The [many] relation must be classified as the collection side of a
	// one-to-many (paired with the FK declared on WalletTransaction).
	var transactions *Relation
	for i := range wallet.RelationsOut {
		if wallet.RelationsOut[i].FieldName == "transactions" {
			transactions = &wallet.RelationsOut[i]
		}
	}
	if transactions == nil {
		t.Fatal("Wallet.transactions relation not found")
	}
	if transactions.RelationType != "one-to-many" {
		t.Errorf("transactions.RelationType = %q, want one-to-many", transactions.RelationType)
	}
	if transactions.PairFieldName != "wallet" {
		t.Errorf("transactions.PairFieldName = %q, want wallet", transactions.PairFieldName)
	}
	if transactions.PairNavigationName != "Wallet" {
		t.Errorf("transactions.PairNavigationName = %q, want Wallet", transactions.PairNavigationName)
	}
	if transactions.OnDeleteBehavior != "cascade" {
		t.Errorf("transactions.OnDeleteBehavior = %q, want cascade (borrowed from FK)", transactions.OnDeleteBehavior)
	}

	// The FK side's inverse collection resolves to the [many] field's name.
	wt := findEntity(projectIR, "WalletTransaction")
	if wt == nil {
		t.Fatal("WalletTransaction entity not found")
	}
	var walletRel *Relation
	for i := range wt.RelationsOut {
		if wt.RelationsOut[i].FieldName == "wallet" {
			walletRel = &wt.RelationsOut[i]
		}
	}
	if walletRel == nil {
		t.Fatal("WalletTransaction.wallet relation not found")
	}
	if walletRel.InverseNavName != "Transactions" {
		t.Errorf("wallet.InverseNavName = %q, want Transactions", walletRel.InverseNavName)
	}

	// No spurious inverse collection on WalletTransaction (would become the
	// many-to-many join collection) and no duplicate collection on Wallet.
	if len(wt.RelationsIn) != 0 {
		t.Errorf("WalletTransaction.RelationsIn = %d relations, want 0 (no join collection)", len(wt.RelationsIn))
	}
	if len(wallet.RelationsIn) != 0 {
		t.Errorf("Wallet.RelationsIn = %d relations, want 0", len(wallet.RelationsIn))
	}
}

// TestBuildPairNavigationNameStripsIdSuffix is a regression test for the C# bridge:
// when the paired FK field carries an "Id" suffix (e.g. OrderItem.orderId), the
// [many] side's WithOne(...) must reference the NAVIGATION property ("Order"), not
// the pascalcased field name ("OrderId"). Without PairNavigationName the generated
// OrderConfiguration.cs failed to compile with
// "Cannot implicitly convert type 'System.Guid' to 'Order'".
func TestBuildPairNavigationNameStripsIdSuffix(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Order", "OrderItem"},
		Entities: map[string]*parser.ParsedEntity{
			"Order": {
				Name:       "Order",
				NamePlural: "Orders",
				FieldOrder: []string{"id", "items"},
				Fields: map[string]*parser.ParsedField{
					"id":    testutil.MustParsedField(t, "id", "uuid [primary]"),
					"items": testutil.MustParsedField(t, "items", "relation(OrderItem) [many]"),
				},
			},
			"OrderItem": {
				Name:       "OrderItem",
				NamePlural: "OrderItems",
				FieldOrder: []string{"id", "orderId"},
				Fields: map[string]*parser.ParsedField{
					"id":      testutil.MustParsedField(t, "id", "uuid [primary]"),
					"orderId": testutil.MustParsedField(t, "orderId", "relation(Order) [required, on_delete:cascade]"),
				},
			},
		},
	}
	schema.Entities["Order"].Fields["id"].IsPrimary = true
	schema.Entities["OrderItem"].Fields["id"].IsPrimary = true

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	order := findEntity(projectIR, "Order")
	if order == nil {
		t.Fatal("Order entity not found")
	}

	var items *Relation
	for i := range order.RelationsOut {
		if order.RelationsOut[i].FieldName == "items" {
			items = &order.RelationsOut[i]
		}
	}
	if items == nil {
		t.Fatal("Order.items relation not found")
	}
	if items.PairFieldName != "orderId" {
		t.Errorf("items.PairFieldName = %q, want orderId", items.PairFieldName)
	}
	// The WithOne navigation must be the stripped navigation name, not "OrderId".
	if items.PairNavigationName != "Order" {
		t.Errorf("items.PairNavigationName = %q, want Order", items.PairNavigationName)
	}
}

func TestBuildConvertsAuthAndValidations(t *testing.T) {
	t.Parallel()
	disabled := false
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Shop"},
		Database:    "postgresql",
		EntityOrder: []string{"User", "Order"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:       "User",
				NamePlural: "Users",
				FieldOrder: []string{"id", "email", "password"},
				Fields: map[string]*parser.ParsedField{
					"id":       testutil.MustParsedField(t, "id", "uuid [primary]"),
					"email":    testutil.MustParsedField(t, "email", "string [required, email]"),
					"password": testutil.MustParsedField(t, "password", "string [required]"),
				},
			},
			"Order": {
				Name:       "Order",
				NamePlural: "Orders",
				FieldOrder: []string{"id", "total", "sku"},
				Fields: map[string]*parser.ParsedField{
					"id":    testutil.MustParsedField(t, "id", "uuid [primary]"),
					"total": testutil.MustParsedField(t, "total", "decimal [min:0, max:999999]"),
					"sku":   testutil.MustParsedField(t, "sku", "string [max:32]"),
				},
			},
		},
	}
	schema.Auth = &parser.AuthConfig{
		Type:  "jwt",
		Roles: []string{"Admin", "User"},
		Endpoints: parser.AuthEndpoints{
			Register: &disabled,
		},
	}

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	auth := projectIR.Auth
	if auth == nil {
		t.Fatal("auth config missing from IR")
	}
	if auth.Entity != "User" {
		t.Errorf("auth entity = %q, want auto-detected User (email+password)", auth.Entity)
	}
	if len(auth.Roles) != 2 || auth.Roles[0] != "Admin" {
		t.Errorf("roles = %v, want a copy of the declared roles", auth.Roles)
	}
	if !auth.Endpoints.HasLogin || !auth.Endpoints.HasMe || !auth.Endpoints.HasSetup {
		t.Errorf("endpoints default to true, got %+v", auth.Endpoints)
	}
	if auth.Endpoints.HasRegister {
		t.Error("register explicitly disabled but got true")
	}

	var order *Entity
	for i := range projectIR.Entities {
		if projectIR.Entities[i].Name == "Order" {
			order = &projectIR.Entities[i]
		}
	}
	if order == nil {
		t.Fatal("Order missing from IR entities")
	}
	total := order.Fields[1]
	if total.Name != "total" {
		t.Fatalf("expected total at index 1, got %s", total.Name)
	}
	names := map[string]string{}
	for _, v := range total.Validations {
		names[v.Name] = v.Value
	}
	if names["min"] != "0" || names["max"] != "999999" {
		t.Errorf("validations = %v, want min=0 and max=999999 converted into the IR", names)
	}
}

func TestBuildWithoutAuthYieldsNilAuth(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Plain"},
		Database:    "postgresql",
		EntityOrder: []string{"Item"},
		Entities: map[string]*parser.ParsedEntity{
			"Item": {
				Name:       "Item",
				NamePlural: "Items",
				FieldOrder: []string{"id"},
				Fields:     map[string]*parser.ParsedField{"id": testutil.MustParsedField(t, "id", "uuid [primary]")},
			},
		},
	}

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if projectIR.Auth != nil {
		t.Errorf("auth = %+v, want nil when no auth block is declared", projectIR.Auth)
	}
}

func TestBuildRejectsUnresolvableFieldTypes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		definition lexer.FieldDefinition
		wantErr    string
	}{
		{"unknown type", lexer.FieldDefinition{Name: "weird", Type: "mystery"}, "unknown field type"},
		{"enum without target", lexer.FieldDefinition{Name: "status", Type: "enum"}, "enum field has no target type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			definition := tc.definition
			schema := &parser.ParsedSchema{
				Project:     parser.ProjectConfig{Name: "Test"},
				Database:    "postgresql",
				EntityOrder: []string{"Item"},
				Entities: map[string]*parser.ParsedEntity{
					"Item": {
						Name:       "Item",
						NamePlural: "Items",
						FieldOrder: []string{definition.Name},
						Fields: map[string]*parser.ParsedField{
							definition.Name: {FieldDefinition: &definition},
						},
					},
				},
			}
			if _, err := Build(schema); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Build() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestBuildPreservesZeroValuedProjectBlocks(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project: parser.ProjectConfig{
			Name:           "Test",
			Cache:          &parser.CacheConfig{},
			CORS:           &parser.CORSConfig{},
			Deploy:         &parser.DeployConfig{},
			Versioning:     &parser.VersioningConfig{},
			RateLimit:      &parser.RateLimitConfig{},
			Pagination:     &parser.PaginationConfig{},
			Infrastructure: &parser.InfrastructureConfig{},
		},
		Database: "postgresql",
	}
	project, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	// A present-but-zero block stays present: presence flags are resolved by
	// the parser and must not be re-inferred from the value here.
	if project.Cache == nil || project.CORS == nil || project.Deploy == nil ||
		project.Versioning == nil || project.RateLimit == nil || project.Pagination == nil ||
		project.Infrastructure == nil {
		t.Fatalf("Build() dropped a present zero-valued config block: %+v", project)
	}
}

func TestBuildSaaSBlocksReachIR(t *testing.T) {
	t.Parallel()
	schema := &parser.ParsedSchema{
		Project: parser.ProjectConfig{
			Name:  "Test",
			Deploy: &parser.DeployConfig{Target: "fly"},
			Jobs: []parser.JobConfig{
				{Name: "dailyDigest", Schedule: "0 3 * * *"},
			},
			Email: &parser.EmailConfig{Provider: "smtp", From: "no-reply@example.com"},
		},
		Database: "postgresql",
		Auth: &parser.AuthConfig{
			Type:      "jwt",
			Entity:    "User",
			Roles:     []string{"Admin", "User"},
			Providers: []string{"github", "google", "gitlab"},
			Endpoints: parser.AuthEndpoints{Verify: new(true), Reset: new(true)},
		},
		EntityOrder: []string{"User"},
		Entities: map[string]*parser.ParsedEntity{
			"User": {
				Name:        "User",
				NamePlural:  "Users",
				FieldOrder:  []string{"id", "email", "password"},
				Fields: map[string]*parser.ParsedField{
					"id":       testutil.MustParsedField(t, "id", "uuid [primary]"),
					"email":    testutil.MustParsedField(t, "email", "string [required]"),
					"password": testutil.MustParsedField(t, "password", "string [required]"),
				},
			},
		},
	}

	project, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	// Declaration order is preserved; the unknown wire name is dropped by the
	// IR builder (the validator rejects it earlier in the pipeline).
	if len(project.Auth.Providers) != 2 ||
		project.Auth.Providers[0] != (OAuthProvider{Name: "github", Scheme: "GitHub"}) ||
		project.Auth.Providers[1] != (OAuthProvider{Name: "google", Scheme: "Google"}) {
		t.Errorf("Auth.Providers = %+v, want github/GitHub then google/Google", project.Auth.Providers)
	}
	if !project.Auth.HasProvider("google") || project.Auth.HasProvider("gitlab") {
		t.Errorf("HasProvider mismatch: %+v", project.Auth.Providers)
	}
	if !project.HasJobs() || project.Jobs[0].Name != "dailyDigest" || project.Jobs[0].Schedule != "0 3 * * *" {
		t.Errorf("Jobs = %+v, want dailyDigest", project.Jobs)
	}
	if project.Email == nil || project.Email.Provider != "smtp" || project.Email.From != "no-reply@example.com" {
		t.Errorf("Email = %+v, want smtp sender", project.Email)
	}
	if project.Deploy == nil || project.Deploy.Target != "fly" {
		t.Errorf("Deploy = %+v, want fly target", project.Deploy)
	}
	if !project.Auth.Endpoints.HasVerify || !project.Auth.Endpoints.HasReset {
		t.Errorf("Auth.Endpoints = %+v, want verify+reset enabled", project.Auth.Endpoints)
	}
	ops := make(map[string]bool)
	for _, ep := range project.AuthEndpoints() {
		ops[ep.Operation] = true
	}
	for _, want := range []string{"login", "register", "me", "setup", "verify", "forgot", "reset"} {
		if !ops[want] {
			t.Errorf("AuthEndpoints() missing operation %q (got %v)", want, ops)
		}
	}
}


func TestBuildRuntimeConfigExpandsOAuthProviders(t *testing.T) {
	t.Parallel()
	build := func(t *testing.T, runtimeConfig bool, providers []string) *Project {
		t.Helper()
		schema := &parser.ParsedSchema{
			Project:     parser.ProjectConfig{Name: "Test", RuntimeConfig: runtimeConfig},
			Database:    "postgresql",
			Auth:        &parser.AuthConfig{Type: "jwt", Entity: "User", Roles: []string{"Admin", "User"}, Providers: providers},
			EntityOrder: []string{"User"},
			Entities: map[string]*parser.ParsedEntity{
				"User": {
					Name:       "User",
					NamePlural: "Users",
					FieldOrder: []string{"id", "email", "password"},
					Fields: map[string]*parser.ParsedField{
						"id":       testutil.MustParsedField(t, "id", "uuid [primary]"),
						"email":    testutil.MustParsedField(t, "email", "string [required]"),
						"password": testutil.MustParsedField(t, "password", "string [required]"),
					},
				},
			},
		}
		project, err := Build(schema)
		if err != nil {
			t.Fatalf("Build() error = %v", err)
		}
		return project
	}
	mkProviders := func(names ...string) []OAuthProvider {
		schemes := map[string]string{"google": "Google", "github": "GitHub"}
		out := make([]OAuthProvider, 0, len(names))
		for _, name := range names {
			out = append(out, OAuthProvider{Name: name, Scheme: schemes[name]})
		}
		return out
	}
	tests := []struct {
		name          string
		runtimeConfig bool
		providers     []string
		want          []OAuthProvider
	}{
		{"enabled expands declared-first to full dictionary", true, []string{"github"}, mkProviders("github", "google")},
		{"enabled deduplicates declared providers", true, []string{"github", "google", "github"}, mkProviders("github", "google")},
		{"enabled with none declared yields dictionary order", true, nil, mkProviders("google", "github")},
		{"disabled keeps declared providers only", false, []string{"github"}, mkProviders("github")},
		{"disabled with none declared stays empty", false, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := build(t, tt.runtimeConfig, tt.providers)
			if project.RuntimeConfig != tt.runtimeConfig || project.HasRuntimeConfig() != tt.runtimeConfig {
				t.Fatalf("RuntimeConfig = %v (HasRuntimeConfig %v), want %v", project.RuntimeConfig, project.HasRuntimeConfig(), tt.runtimeConfig)
			}
			if len(project.Auth.Providers) != len(tt.want) {
				t.Fatalf("Auth.Providers = %+v, want %+v", project.Auth.Providers, tt.want)
			}
			for i := range tt.want {
				if project.Auth.Providers[i] != tt.want[i] {
					t.Errorf("Auth.Providers[%d] = %+v, want %+v (all: %+v)", i, project.Auth.Providers[i], tt.want[i], project.Auth.Providers)
				}
			}
		})
	}
}

func TestBuildActionsAndScopeReachIR(t *testing.T) {
	t.Parallel()
	mkField := func(name, def string) *parser.ParsedField { return testutil.MustParsedField(t, name, def) }
	schema := &parser.ParsedSchema{
		Project:    parser.ProjectConfig{Name: "Test"},
		Database:   "postgresql",
		Auth:       &parser.AuthConfig{Type: "jwt", Entity: "User", Roles: []string{"Admin", "Member"}},
		EntityOrder: []string{"User", "Workspace", "Membership", "Project"},
		ProjectActions: []parser.ParsedAction{
			{Name: "stripeWebhook", Webhook: true, Path: "webhooks/stripe"},
		},
		Entities: map[string]*parser.ParsedEntity{
			"User": {Name: "User", FieldOrder: []string{"id", "email", "password"}, Fields: map[string]*parser.ParsedField{
				"id": mkField("id", "uuid [primary]"), "email": mkField("email", "string [required]"), "password": mkField("password", "string [required]"),
			}},
			"Workspace": {Name: "Workspace", FieldOrder: []string{"id", "name"}, Fields: map[string]*parser.ParsedField{
				"id": mkField("id", "uuid [primary]"), "name": mkField("name", "string [required]"),
			}},
			"Membership": {Name: "Membership", FieldOrder: []string{"id", "workspaceId", "userId", "status"}, Fields: map[string]*parser.ParsedField{
				"id": mkField("id", "uuid [primary]"),
				"workspaceId": mkField("workspaceId", "relation(Workspace) [required]"),
				"userId": mkField("userId", "relation(User) [required]"),
				"status": mkField("status", "string [required, default:Active]"),
			}},
			"Project": {
				Name: "Project", NamePlural: "Projects", FieldOrder: []string{"id", "name", "workspaceId"},
				Fields: map[string]*parser.ParsedField{
					"id": mkField("id", "uuid [primary]"), "name": mkField("name", "string [required]"),
					"workspaceId": mkField("workspaceId", "relation(Workspace) [required]"),
				},
				Actions: []parser.ParsedAction{{
					Name: "archive", Method: "POST", Roles: []string{"Admin"}, Output: "void",
					Input: []*parser.ParsedField{mkField("reason", "string [optional, max:255]")},
				}},
				Scope: &parser.ParsedScope{Via: "Membership", Tenant: "workspaceId", Key: "workspaceId", User: "userId", ActiveField: "status", ActiveValue: "Active"},
			},
		},
		Enums: map[string][]string{},
	}

	project, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	var proj *Entity
	for i := range project.Entities {
		if project.Entities[i].Name == "Project" {
			proj = &project.Entities[i]
		}
	}
	if proj == nil || len(proj.Actions) != 1 || proj.Actions[0].Entity != "Project" || proj.Actions[0].Output != "void" {
		t.Fatalf("Project.Actions = %+v, want one archive action", proj)
	}
	if len(proj.Actions[0].Input) != 1 || proj.Actions[0].Input[0].Name != "reason" || proj.Actions[0].Input[0].DatabaseType != "string" {
		t.Fatalf("action input = %+v, want reason:string", proj.Actions[0].Input)
	}
	if proj.Scope == nil || proj.Scope.Via != "Membership" || proj.Scope.ActiveValue != "Active" {
		t.Fatalf("Project.Scope = %+v, want Membership scope", proj.Scope)
	}
	found := false
	for _, ep := range proj.Endpoints() {
		if ep.Operation == "action:archive" && ep.Path == "api/projects/{id}/actions/archive" && ep.SuccessStatus == 204 {
			found = true
		}
	}
	if !found {
		t.Fatalf("Endpoints() missing archive action endpoint: %+v", proj.Endpoints())
	}
	if len(project.Actions) != 1 || len(project.ProjectActionEndpoints()) != 1 || project.ProjectActionEndpoints()[0].Path != "api/webhooks/stripe" {
		t.Fatalf("project actions = %+v endpoints=%+v", project.Actions, project.ProjectActionEndpoints())
	}
}

// An explicit join entity (ProductTag with FKs to both sides) must be
// detected so bridges map the many-to-many through it instead of
// inventing a shadow join table that diverges from the join CRUD.
func TestBuildExplicitJoinDetection(t *testing.T) {
	t.Parallel()
	mkField := func(name, def string) *parser.ParsedField { return testutil.MustParsedField(t, name, def) }
	schema := &parser.ParsedSchema{
		Project:    parser.ProjectConfig{Name: "Test"},
		Database:   "postgresql",
		EntityOrder: []string{"Product", "Tag", "ProductTag"},
		Entities: map[string]*parser.ParsedEntity{
			"Product": {Name: "Product", NamePlural: "Products", FieldOrder: []string{"id", "tags"}, Fields: map[string]*parser.ParsedField{
				"id": mkField("id", "uuid [primary]"), "tags": mkField("tags", "relation(Tag) [many]"),
			}},
			"Tag": {Name: "Tag", NamePlural: "Tags", FieldOrder: []string{"id", "name"}, Fields: map[string]*parser.ParsedField{
				"id": mkField("id", "uuid [primary]"), "name": mkField("name", "string [required]"),
			}},
			"ProductTag": {Name: "ProductTag", NamePlural: "ProductTags", FieldOrder: []string{"id", "productId", "tagId"}, Fields: map[string]*parser.ParsedField{
				"id": mkField("id", "uuid [primary]"),
				"productId": mkField("productId", "relation(Product) [required]"),
				"tagId": mkField("tagId", "relation(Tag) [required]"),
			}},
		},
		Enums: map[string][]string{},
	}

	project, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	var product *Entity
	for i := range project.Entities {
		if project.Entities[i].Name == "Product" {
			product = &project.Entities[i]
		}
	}
	if product == nil || len(product.RelationsOut) != 1 {
		t.Fatalf("Product relations = %+v, want one tags relation", product)
	}
	rel := product.RelationsOut[0]
	if rel.JoinEntity != "ProductTag" || rel.JoinLeftField != "productId" || rel.JoinRightField != "tagId" {
		t.Fatalf("tags relation join = entity:%q left:%q right:%q, want ProductTag/productId/tagId",
			rel.JoinEntity, rel.JoinLeftField, rel.JoinRightField)
	}
}

func TestBuildDetachesSeedFromParsedSchema(t *testing.T) {
	t.Parallel()
	seedRow := map[string]any{"id": "11111111-1111-4111-8111-111111111111"}
	schema := &parser.ParsedSchema{
		Project:     parser.ProjectConfig{Name: "Test"},
		Database:    "postgresql",
		EntityOrder: []string{"Item"},
		Entities: map[string]*parser.ParsedEntity{
			"Item": {
				Name:       "Item",
				NamePlural: "Items",
				FieldOrder: []string{"id"},
				Fields: map[string]*parser.ParsedField{
					"id": testutil.MustParsedField(t, "id", "uuid [primary]"),
				},
				Seed: []map[string]any{seedRow},
			},
		},
	}

	projectIR, err := Build(schema)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	seedRow["id"] = "mutated"
	if got := projectIR.Entities[0].Seed[0]["id"]; got != "11111111-1111-4111-8111-111111111111" {
		t.Errorf("IR seed followed a mutation of ParsedSchema: %v", got)
	}
}
