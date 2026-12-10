// Package parser decodes domain.yaml into the parsed schema used by the validator and IR builder.
package parser

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/lexer"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"
	"github.com/DomainCraft/DomainCraft/pkg/textutil"
)

// sortedFeatureFieldNames is the deterministic injection order for feature
// fields. It depends only on the static spec, so compute it once instead of
// sorting the spec map for every entity.
var sortedFeatureFieldNames = slices.Sorted(maps.Keys(specmeta.FeatureFieldDefs))

// Parser is the main parser for converting RawSchema to ParsedSchema
type Parser struct {
	raw *RawSchema
}

// ParsedSchema is the structure after full parsing
type ParsedSchema struct {
	Project     ProjectConfig
	Database    string
	Auth        *AuthConfig
	APIStyle    string
	Entities    map[string]*ParsedEntity
	Enums       map[string][]string
	EntityOrder []string // entity order for deterministic generation
	// ProjectActions are the top-level webhook actions in sorted-name order.
	ProjectActions []ParsedAction
}

// ParsedEntity represents a fully parsed entity
type ParsedEntity struct {
	Name        string
	OldName     string // previous entity name (rename hint for the migration engine)
	NamePlural  string // auto-generated plural form
	Features    map[string]bool
	Fields      map[string]*ParsedField
	FieldOrder  []string // field order for generation
	Indexes     []*ParsedIndex
	Permissions *ParsedPermissions
	Seed        []map[string]any
	Actions     []ParsedAction // custom entity actions in sorted-name order
	Scope       *ParsedScope   // membership-mediated read visibility, if declared
}

// ParsedAction is one parsed custom action. For entity actions Input holds
// the declared DTO fields in declaration order; for project webhook actions
// Input is empty and the raw request body is the input.
type ParsedAction struct {
	Name    string
	Method  string // normalized upper-case HTTP method (entity actions, default POST)
	Roles   []string
	Input   []*ParsedField
	Output  string // "" = the owning entity, "void" = no body (entity actions)
	Emits   []string
	Webhook bool   // project actions only
	Path    string // project actions only: route under api/
}

// ParsedScope is the parsed entity read-scope declaration. Resolution of
// the referenced entities/fields happens in the validator.
type ParsedScope struct {
	Via         string
	Tenant      string
	Key         string
	User        string
	ActiveField string
	ActiveValue string
}

// ParsedField represents a fully parsed field
type ParsedField struct {
	*lexer.FieldDefinition
	// Additional info after full analysis
	DatabaseColumnName string // generated from Name
	RelationType       string // inferred by parser: many-to-one, one-to-one, many-to-many
}

// IsRelation reports whether the field is a relation field.
func (f *ParsedField) IsRelation() bool { return f.Type == "relation" }

// NavigationName returns the resolved navigation property name for the field.
// For "categoryId" -> "Category", for a many relation "tags" -> "Tag".
// Falls back to the relation target entity name when the field name has no
// meaningful stem after stripping the Id suffix.
func (f *ParsedField) NavigationName() string {
	if f == nil || f.FieldDefinition == nil {
		return ""
	}
	name := f.Name
	if f.IsMany {
		name = textutil.Singularize(name)
	}
	// Strip an FK id suffix (Id / ID) via the shared specmeta helper.
	// Lowercase "id" is not an FK format: fluid and squid keep their names.
	if specmeta.HasIDSuffix(name) {
		name = name[:len(name)-2]
	}
	if name == "" {
		name = f.TargetEntity
	}
	return textutil.PascalCase(name)
}

// ParsedIndex represents a parsed index
type ParsedIndex struct {
	Fields []string
	Type   string
	Sort   []string
	Unique bool
	Name   string // auto-generated name
}

// ParsedPermissions represents parsed permissions
type ParsedPermissions struct {
	Read   []string
	Create []string
	Update []string
	Delete []string
}

// New creates a new Parser.
func New(raw *RawSchema) *Parser {
	return &Parser{raw: raw}
}

// Parse performs full parsing with validation
func (p *Parser) Parse() (*ParsedSchema, error) {
	if p == nil || p.raw == nil {
		return nil, fmt.Errorf("parser: raw schema is nil")
	}
	auth := p.raw.Auth
	schema := &ParsedSchema{
		Project:     p.raw.Project,
		Database:    p.raw.Database,
		Auth:        &auth,
		APIStyle:    p.raw.APIStyle,
		Entities:    make(map[string]*ParsedEntity),
		Enums:       p.raw.Enums,
		EntityOrder: make([]string, 0),
	}

	// Parse all entities
	for _, entityName := range slices.Sorted(maps.Keys(p.raw.Entities)) {
		rawEntity := p.raw.Entities[entityName]
		entity, err := p.parseEntity(entityName, rawEntity)
		if err != nil {
			return nil, fmt.Errorf("error parsing entity '%s': %w", entityName, err)
		}
		schema.Entities[entityName] = entity
		schema.EntityOrder = append(schema.EntityOrder, entityName)
	}

	// Project-level webhook actions, in sorted-name order for determinism.
	for _, actionName := range slices.Sorted(maps.Keys(p.raw.Actions)) {
		raw := p.raw.Actions[actionName]
		if raw == nil {
			continue
		}
		schema.ProjectActions = append(schema.ProjectActions, ParsedAction{
			Name:    actionName,
			Webhook: raw.Webhook,
			Path:    raw.Path,
		})
	}

	return schema, nil
}

// parseEntity parses a single entity
func (p *Parser) parseEntity(name string, raw RawEntity) (*ParsedEntity, error) {
	entity := &ParsedEntity{
		Name:       name,
		OldName:    raw.OldName,
		NamePlural: textutil.Pluralize(name),
		Fields:     make(map[string]*ParsedField),
		FieldOrder: make([]string, 0),
		Indexes:    make([]*ParsedIndex, 0),
	}

	// Parse features (behavior macros). Duplicates are rejected here: the
	// Features map cannot carry them, so a later check could never fire.
	// Most entities declare no features, so allocate the map on first use.
	for _, feature := range raw.Features {
		feature = strings.TrimSpace(feature)
		if !specmeta.IsFeature(feature) {
			return nil, fmt.Errorf("unknown feature: %s", feature)
		}
		if entity.Features[feature] {
			return nil, fmt.Errorf("duplicate feature: %s", feature)
		}
		if entity.Features == nil {
			entity.Features = make(map[string]bool, len(raw.Features))
		}
		entity.Features[feature] = true
	}

	// Add automatic fields based on features
	p.addFeatureFields(entity)

	// Parse fields in YAML order (preserved by RawEntity.UnmarshalYAML).
	for _, fieldName := range raw.FieldOrder {
		fieldDef := raw.Fields[fieldName]
		field, err := ParseField(fieldName, fieldDef)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", fieldName, err)
		}
		entity.Fields[fieldName] = field
		// Skip if already added by addFeatureFields (user overriding a feature field).
		if _, alreadyPresent := specmeta.FeatureFieldDefs[fieldName]; !alreadyPresent {
			entity.FieldOrder = append(entity.FieldOrder, fieldName)
		}
	}

	// Parse indexes
	for i, rawIdx := range raw.Indexes {
		idx := &ParsedIndex{
			Fields: rawIdx.Fields,
			Type:   rawIdx.Type,
			Sort:   rawIdx.Sort,
			Unique: rawIdx.Unique,
			Name:   generateIndexName(name, rawIdx.Fields, i),
		}
		entity.Indexes = append(entity.Indexes, idx)
	}

	// Parse permissions
	if raw.Permissions != nil {
		perms := &ParsedPermissions{
			Read:   raw.Permissions.Read,
			Create: raw.Permissions.Create,
			Update: raw.Permissions.Update,
			Delete: raw.Permissions.Delete,
		}
		entity.Permissions = perms
	}

	// Seed data
	entity.Seed = raw.Seed

	// Custom actions, in sorted-name order (maps carry no declaration order;
	// input fields keep theirs via RawAction.InputOrder).
	for _, actionName := range slices.Sorted(maps.Keys(raw.Actions)) {
		rawAction := raw.Actions[actionName]
		if rawAction == nil {
			continue
		}
		action := ParsedAction{
			Name:   actionName,
			Method: normalizeActionMethod(rawAction.Method),
			Roles:  append([]string(nil), rawAction.Roles...),
			Output: rawAction.Output,
			Emits:  append([]string(nil), rawAction.Emits...),
		}
		for _, inputName := range rawAction.InputOrder {
			inputField, err := ParseField(inputName, rawAction.Input[inputName])
			if err != nil {
				return nil, fmt.Errorf("action %q input field %q: %w", actionName, inputName, err)
			}
			action.Input = append(action.Input, inputField)
		}
		entity.Actions = append(entity.Actions, action)
	}
	if raw.Scope != nil {
		entity.Scope = &ParsedScope{
			Via:         raw.Scope.Via,
			Tenant:      raw.Scope.Tenant,
			Key:         raw.Scope.Key,
			User:        raw.Scope.User,
			ActiveField: raw.Scope.ActiveField,
			ActiveValue: raw.Scope.ActiveValue,
		}
	}

	return entity, nil
}

// normalizeActionMethod upper-cases the declared HTTP method and applies
// the POST default for entity actions.
func normalizeActionMethod(method string) string {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		return "POST"
	}
	return method
}

// ParseField parses a single field definition and applies the parser's semantic
// normalization (primary implies required, optional clears required, required is
// mirrored into the validations map, and relation fields get their relation
// type). Both Parser and testutil go through this one function.
func ParseField(name string, fieldDef string) (*ParsedField, error) {
	fd, err := lexer.ParseFieldString(fieldDef)
	if err != nil {
		return nil, err
	}
	fd.Name = name

	// Semantic normalization: primary implies required, optional implies not required.
	if fd.IsPrimary {
		fd.IsRequired = true
	}
	if fd.IsOptional {
		fd.IsRequired = false
	}

	// Sync required flag to validations map so templates can use HasValidation "required"
	if fd.IsRequired {
		if fd.Validations == nil {
			fd.Validations = make(map[string]string, 1)
		}
		fd.Validations["required"] = "true"
	}

	// Infer relation type for relation fields.
	var relType string
	if fd.Type == specmeta.FieldTypeRelation {
		switch {
		case fd.IsMany:
			relType = specmeta.RelationTypeManyToMany
		case fd.IsUnique:
			relType = specmeta.RelationTypeOneToOne
		default:
			relType = specmeta.RelationTypeManyToOne
		}
	}

	pf := &ParsedField{
		FieldDefinition:    fd,
		DatabaseColumnName: textutil.ToDatabaseColumnName(name),
		RelationType:       relType,
	}

	return pf, nil
}

// addFeatureFields adds automatic fields based on entity features.
// Uses specmeta.FeatureFieldDefs as the single source of truth.
func (p *Parser) addFeatureFields(entity *ParsedEntity) {
	// sortedFeatureFieldNames is already in deterministic order.
	for _, fieldName := range sortedFeatureFieldNames {
		def := specmeta.FeatureFieldDefs[fieldName]
		if !entity.Features[def.Feature] {
			continue
		}
		entity.Fields[fieldName] = newFeatureField(fieldName, def)
		entity.FieldOrder = append(entity.FieldOrder, fieldName)
	}
}

// newFeatureField creates a ParsedField for an auto-generated feature field.
func newFeatureField(name string, def specmeta.FeatureFieldDef) *ParsedField {
	fd := &lexer.FieldDefinition{
		Name:          name,
		Type:          def.Type,
		IsRequired:    !def.IsOptional,
		IsOptional:    def.IsOptional,
		Validations:   make(map[string]string),
		DefaultValue:  def.DefaultValue,
		DefaultIsFunc: def.IsFuncDefault,
	}
	return &ParsedField{
		FieldDefinition:    fd,
		DatabaseColumnName: def.DBColumn,
	}
}

// generateIndexName generates an index name from entity name and fields
func generateIndexName(entityName string, fields []string, idx int) string {
	parts := make([]string, 0, len(fields)+1)
	parts = append(parts, textutil.ToDatabaseColumnName(entityName))
	for _, f := range fields {
		parts = append(parts, textutil.ToDatabaseColumnName(f))
	}
	return fmt.Sprintf("idx_%s_%d", strings.Join(parts, "_"), idx)
}

// ParseYAML is a convenience function for full parsing from YAML bytes
func ParseYAML(data []byte) (*ParsedSchema, error) {
	return parseYAML(ParseRawSchema(data))
}

// ParseYAMLString is the string counterpart of ParseYAML: it avoids copying
// the whole document into a []byte when the caller already holds a string.
func ParseYAMLString(data string) (*ParsedSchema, error) {
	return parseYAML(ParseRawSchemaString(data))
}

func parseYAML(raw *RawSchema, err error) (*ParsedSchema, error) {
	if err != nil {
		return nil, fmt.Errorf("error parsing YAML: %w", err)
	}

	parser := New(raw)
	return parser.Parse()
}
