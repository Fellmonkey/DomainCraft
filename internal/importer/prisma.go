// Package importer converts existing schema formats into domain.yaml.
//
// The Prisma importer is deliberately a defined v1 subset: models, enums,
// scalar/relation mapping with warnings for everything lossy (Bytes,
// @@map overrides, composite keys, SetDefault, onUpdate). Output is YAML
// text the user edits in Studio or by hand; it is validated through the
// ordinary parser+validator pipeline before being returned, so an
// unsupported combination fails loudly instead of emitting invalid YAML.
package importer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"
	"github.com/DomainCraft/DomainCraft/internal/validator"
	"github.com/DomainCraft/DomainCraft/pkg/textutil"
	"go.yaml.in/yaml/v3"
)

// Result is the imported domain.yaml plus lossy-conversion warnings in
// deterministic (declaration) order.
type Result struct {
	YAML        string
	Warnings    []string
	EntityCount int
	EnumCount   int
}

type prismaAttr struct {
	Name string
	Arg  string
}

type prismaField struct {
	Name     string
	TypeName string
	IsList   bool
	Optional bool
	Attrs    []prismaAttr
	Doc      []string
}

func (f *prismaField) attr(name string) (string, bool) {
	for _, a := range f.Attrs {
		if a.Name == name {
			return a.Arg, true
		}
	}
	return "", false
}

func (f *prismaField) hasAttr(name string) bool {
	_, ok := f.attr(name)
	return ok
}

type prismaModel struct {
	Name       string
	Fields     []prismaField
	BlockAttrs []prismaAttr
	Doc        []string
}

type prismaEnum struct {
	Name   string
	Values []string
	Doc    []string
}

type prismaSchema struct {
	Provider string
	Models   []*prismaModel
	Enums    []*prismaEnum
	modelIdx map[string]*prismaModel
	enumIdx  map[string]*prismaEnum
}

// ImportPrisma converts a Prisma schema (v1 subset) into domain.yaml text.
func ImportPrisma(text, projectName string) (*Result, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("empty Prisma schema")
	}
	schema, warn, err := parsePrisma(text)
	if err != nil {
		return nil, err
	}
	if len(schema.Models) == 0 {
		return nil, fmt.Errorf("no models found in Prisma schema")
	}
	if projectName == "" {
		projectName = "Imported"
	}
	out := &emitter{schema: schema, warnings: warn, emittedMany: map[string]bool{}}
	yamlText := out.emit(projectName)

	parsed, perr := parser.ParseYAMLString(yamlText)
	if perr != nil {
		return nil, fmt.Errorf("imported model failed to parse: %w", perr)
	}
	verrs := validator.New(parsed).Validate()
	var hard []string
	for _, e := range verrs {
		if e.Warning {
			msg := e.Error()
			if !containsString(out.warnings, msg) {
				out.warnings = append(out.warnings, msg)
			}
			continue
		}
		hard = append(hard, e.Error())
	}
	if len(hard) > 0 {
		return nil, fmt.Errorf("imported model failed validation: %s", strings.Join(hard, "; "))
	}

	return &Result{
		YAML:        yamlText,
		Warnings:        out.warnings,
		EntityCount: len(schema.Models),
		EnumCount:   len(schema.Enums),
	}, nil
}

// --- parsing ---

func parsePrisma(text string) (*prismaSchema, []string, error) {
	schema := &prismaSchema{modelIdx: map[string]*prismaModel{}, enumIdx: map[string]*prismaEnum{}}
	var warnings []string

	type blockKind int
	const (
		blockNone blockKind = iota
		blockModel
		blockEnum
		blockDatasource
		blockSkip
	)
	kind := blockNone
	var curModel *prismaModel
	var curEnum *prismaEnum
	depth := 0
	var pendingDoc []string

	lines := strings.Split(text, "\n")
	for _, raw := range lines {
		line, doc := splitComment(raw)
		trimmed := strings.TrimSpace(line)
		if doc != "" && strings.HasPrefix(doc, "/") {
			// /// doc comment: text after the third slash.
			pendingDoc = append(pendingDoc, strings.TrimSpace(strings.TrimPrefix(doc, "/")))
			continue
		}
		if trimmed == "" {
			continue
		}
		if kind == blockNone {
			parts := strings.Fields(trimmed)
			if len(parts) >= 2 {
				switch parts[0] {
				case "model":
					m := &prismaModel{Name: parts[1], Doc: pendingDoc}
					pendingDoc = nil
					if _, dup := schema.modelIdx[m.Name]; dup {
						return nil, nil, fmt.Errorf("duplicate model %q in Prisma schema", m.Name)
					}
					schema.Models = append(schema.Models, m)
					schema.modelIdx[m.Name] = m
					curModel = m
					kind = blockModel
					depth = braceDelta(line)
					continue
				case "enum":
					e := &prismaEnum{Name: parts[1], Doc: pendingDoc}
					pendingDoc = nil
					if _, dup := schema.enumIdx[e.Name]; dup {
						return nil, nil, fmt.Errorf("duplicate enum %q in Prisma schema", e.Name)
					}
					schema.Enums = append(schema.Enums, e)
					schema.enumIdx[e.Name] = e
					curEnum = e
					kind = blockEnum
					depth = braceDelta(line)
					continue
				case "datasource":
					kind = blockDatasource
					depth = braceDelta(line)
					continue
				case "generator":
					kind = blockSkip
					depth = braceDelta(line)
					continue
				case "type", "view":
					warnings = append(warnings, fmt.Sprintf("%s %s: skipped (not supported by the importer)", parts[0], parts[1]))
					kind = blockSkip
					depth = braceDelta(line)
					continue
				}
			}
			continue
		}

		// Inside a block.
		depth += braceDelta(line)
		if depth <= 0 {
			kind = blockNone
			curModel = nil
			curEnum = nil
			pendingDoc = nil
			continue
		}
		switch kind {
		case blockDatasource:
			if m := providerRe.FindStringSubmatch(line); m != nil {
				schema.Provider = m[1]
			}
		case blockEnum:
			if strings.HasPrefix(trimmed, "@@") {
				continue
			}
			value := strings.Fields(trimmed)[0]
			curEnum.Values = append(curEnum.Values, value)
			if strings.Contains(trimmed, "@map") {
				warnings = append(warnings, fmt.Sprintf("enum %s.%s: @map is not supported (wire values are derived from names); value kept as-is", curEnum.Name, value))
			}
		case blockModel:
			if strings.HasPrefix(trimmed, "@@") {
				name, arg := parseBlockAttr(trimmed)
				curModel.BlockAttrs = append(curModel.BlockAttrs, prismaAttr{Name: name, Arg: arg})
				pendingDoc = nil
				continue
			}
			field, ferr := parsePrismaField(trimmed)
			if ferr != nil {
				warnings = append(warnings, fmt.Sprintf("model %s: %v (line skipped)", curModel.Name, ferr))
				pendingDoc = nil
				continue
			}
			field.Doc = pendingDoc
			pendingDoc = nil
			curModel.Fields = append(curModel.Fields, field)
		}
	}
	if kind != blockNone {
		return nil, nil, fmt.Errorf("unterminated block in Prisma schema")
	}
	return schema, warnings, nil
}

// splitComment returns the line without its // comment and the comment text
// after "//" (empty when none). Strings are respected.
func splitComment(line string) (code, comment string) {
	inStr := false
	for i := 0; i+1 < len(line); i++ {
		c := line[i]
		if inStr {
			if c == '\\' {
				i++
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			continue
		}
		if c == '/' && line[i+1] == '/' {
			return line[:i], line[i+2:]
		}
	}
	return line, ""
}

func braceDelta(line string) int {
	delta := 0
	inStr := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inStr {
			if c == '\\' {
				i++
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			delta++
		case '}':
			delta--
		}
	}
	return delta
}

func parseBlockAttr(line string) (string, string) {
	rest := strings.TrimPrefix(line, "@@")
	name, arg, _ := scanAttr(rest)
	return name, arg
}

// scanAttr parses `name` or `name(arg)` at the start of s. Returns the name,
// the raw argument (without surrounding parens), and bytes consumed.
func scanAttr(s string) (string, string, int) {
	i := 0
	for i < len(s) && (isIdentChar(s[i]) || s[i] == '.') {
		i++
	}
	name := s[:i]
	if i >= len(s) || s[i] != '(' {
		return name, "", i
	}
	depth := 0
	inStr := false
	for j := i; j < len(s); j++ {
		c := s[j]
		if inStr {
			if c == '\\' {
				j++
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return name, s[i+1 : j], j + 1
			}
		}
	}
	return name, s[i+1:], len(s)
}

func isIdentChar(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func parsePrismaField(line string) (prismaField, error) {
	parts := strings.Fields(line)
	if len(parts) < 2 {
		return prismaField{}, fmt.Errorf("malformed field line %q", line)
	}
	f := prismaField{Name: parts[0]}
	typeTok := parts[1]
	if strings.HasSuffix(typeTok, "[]") {
		f.IsList = true
		typeTok = strings.TrimSuffix(typeTok, "[]")
	}
	if strings.HasSuffix(typeTok, "?") {
		f.Optional = true
		typeTok = strings.TrimSuffix(typeTok, "?")
	}
	f.TypeName = typeTok

	rest := strings.TrimSpace(strings.TrimPrefix(line, parts[0]))
	rest = strings.TrimSpace(strings.TrimPrefix(rest, parts[1]))
	for {
		rest = strings.TrimSpace(rest)
		if rest == "" || rest[0] != '@' {
			break
		}
		name, arg, consumed := scanAttr(rest[1:])
		f.Attrs = append(f.Attrs, prismaAttr{Name: name, Arg: arg})
		rest = rest[1+consumed:]
	}
	return f, nil
}

// --- emission ---

type emitter struct {
	schema   *prismaSchema
	warnings []string
	// emittedMany tracks implicit many-to-many pairs already emitted from
	// the first-declared side (schema-wide, across models).
	emittedMany map[string]bool
}

type emittedField struct {
	Name   string
	Def    string
	Doc    []string
	Custom bool // synthetic PK, emitted first
}

type emittedIndex struct {
	Fields []string
	Unique bool
	Type   string
}

type emittedEntity struct {
	Name     string
	Doc      []string
	Features []string
	Fields   []emittedField
	Indexes  []emittedIndex
}

func (e *emitter) warn(format string, args ...any) {
	e.warnings = append(e.warnings, fmt.Sprintf(format, args...))
}

func (e *emitter) emit(projectName string) string {
	var b strings.Builder
	b.WriteString("project:\n")
	b.WriteString("  name: " + yamlScalar(projectName) + "\n")

	if db := e.databaseName(); db != "" {
		b.WriteString("database: " + db + "\n")
	}

	if len(e.schema.Enums) > 0 {
		b.WriteString("enums:\n")
		for _, en := range e.schema.Enums {
			writeComments(&b, "  ", en.Doc)
			b.WriteString("  " + en.Name + ":\n")
			for _, v := range en.Values {
				b.WriteString("    - " + yamlScalar(v) + "\n")
			}
		}
	}

	entities := make([]emittedEntity, 0, len(e.schema.Models))
	for _, m := range e.schema.Models {
		entities = append(entities, e.convertModel(m))
	}

	if len(entities) > 0 {
		b.WriteString("entities:\n")
		for _, ent := range entities {
			writeComments(&b, "  ", ent.Doc)
			b.WriteString("  " + ent.Name + ":\n")
			if len(ent.Features) > 0 {
				b.WriteString("    features: [" + strings.Join(ent.Features, ", ") + "]\n")
			}
			b.WriteString("    fields:\n")
			for _, f := range ent.Fields {
				writeComments(&b, "      ", f.Doc)
				b.WriteString("      " + f.Name + ": " + yamlScalar(f.Def) + "\n")
			}
			if len(ent.Indexes) > 0 {
				b.WriteString("    indexes:\n")
				for _, idx := range ent.Indexes {
					b.WriteString("      - fields: [" + strings.Join(idx.Fields, ", ") + "]\n")
					if idx.Type != "" {
						b.WriteString("        type: " + idx.Type + "\n")
					}
					if idx.Unique {
						b.WriteString("        unique: true\n")
					}
				}
			}
		}
	}
	return b.String()
}

func writeComments(b *strings.Builder, indent string, doc []string) {
	for _, d := range doc {
		b.WriteString(indent + "# " + d + "\n")
	}
}

func yamlScalar(s string) string {
	data, err := yaml.Marshal(s)
	if err != nil {
		return strconv.Quote(s)
	}
	return strings.TrimSpace(string(data))
}

func (e *emitter) databaseName() string {
	switch e.schema.Provider {
	case "":
		return ""
	case "postgresql":
		return "postgresql"
	case "cockroachdb":
		e.warn("datasource provider cockroachdb: mapped to postgresql (no dedicated database value)")
		return "postgresql"
	case "mysql":
		return "mysql"
	case "sqlite":
		return "sqlite"
	case "sqlserver":
		return "mssql"
	case "mongodb":
		return "mongodb"
	default:
		e.warn("datasource provider %q is not a known domain database; emitted YAML falls back to the parser default (postgresql)", e.schema.Provider)
		return ""
	}
}

type relationInfo struct {
	Target     string
	OnDelete   string // raw Prisma action, "" when absent
	RelField   string
	FKField    string
	Unique     bool
	References []string
}

func (m *prismaModel) fieldPK() string {
	for _, f := range m.Fields {
		if f.hasAttr("id") {
			return f.Name
		}
	}
	for _, a := range m.BlockAttrs {
		if a.Name == "id" {
			fields := parseNameList(a.Arg)
			if len(fields) == 1 {
				return fields[0]
			}
		}
	}
	return ""
}

func parseNameList(arg string) []string {
	arg = strings.TrimSpace(arg)
	arg = strings.TrimPrefix(arg, "[")
	arg = strings.TrimSuffix(arg, "]")
	if strings.TrimSpace(arg) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(arg, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

type relationArgs struct {
	Fields     []string
	References []string
	OnDelete   string
	OnUpdate   string
	HasOnUpdate bool
}

func parseRelationArgs(arg string) relationArgs {
	var r relationArgs
	s := strings.TrimSpace(arg)
	// Optional leading relation name: "Name", fields: [...]
	if strings.HasPrefix(s, "\"") {
		if end := strings.Index(s[1:], "\""); end >= 0 {
			s = strings.TrimSpace(s[1+end+1:])
			s = strings.TrimPrefix(s, ",")
			s = strings.TrimSpace(s)
		}
	}
	r.Fields = argListField(s, "fields")
	r.References = argListField(s, "references")
	if m := onDeleteRe.FindStringSubmatch(s); m != nil {
		r.OnDelete = m[1]
	}
	if m := onUpdateRe.FindStringSubmatch(s); m != nil {
		r.OnUpdate = m[1]
		r.HasOnUpdate = true
	}
	return r
}

func argListField(s, key string) []string {
	idx := strings.Index(s, key+":")
	if idx < 0 {
		return nil
	}
	rest := s[idx+len(key)+1:]
	open := strings.Index(rest, "[")
	closeIdx := strings.Index(rest, "]")
	if open < 0 || closeIdx < 0 || closeIdx < open {
		return nil
	}
	return parseNameList(rest[open : closeIdx+1])
}

func (e *emitter) convertModel(m *prismaModel) emittedEntity {
	ent := emittedEntity{Name: m.Name, Doc: m.Doc}

	// @map lossiness check (derived table name comparison).
	for _, a := range m.BlockAttrs {
		if a.Name == "map" {
			mapped := unquoteArg(a.Arg)
			derived := textutil.ToDatabaseColumnName(textutil.Pluralize(m.Name))
			if mapped != derived {
				e.warn("model %s: @@map(%q) differs from the derived table name %q; the derived name will be used", m.Name, mapped, derived)
			}
		}
	}

	// Relation FK map: scalar field name -> relation info.
	fkByScalar := map[string]relationInfo{}
	virtualByName := map[string]*prismaField{}
	for i := range m.Fields {
		f := &m.Fields[i]
		arg, isRel := f.attr("relation")
		if _, isModel := e.schema.modelIdx[f.TypeName]; !isModel {
			continue
		}
		if !isRel {
			virtualByName[f.Name] = f
			continue
		}
		ra := parseRelationArgs(arg)
		if len(ra.Fields) == 0 {
			virtualByName[f.Name] = f
			continue
		}
		if len(ra.Fields) > 1 {
			e.warn("model %s field %s: composite relation fields %v are not supported; relation emitted on %s only", m.Name, f.Name, ra.Fields, ra.Fields[0])
		}
		if ra.HasOnUpdate {
			e.warn("model %s field %s: onUpdate %s is not supported by domain.yaml and was dropped", m.Name, f.Name, ra.OnUpdate)
		}
		if target := e.schema.modelIdx[f.TypeName]; target != nil && len(ra.References) > 0 {
			if pk := target.fieldPK(); pk != "" && !sameStrings(ra.References, []string{pk}) {
				e.warn("model %s field %s: references %v instead of the target primary key %s; relations in domain.yaml always target the primary key", m.Name, f.Name, ra.References, pk)
			}
		}
		_, fkUnique := f.attr("unique")
		fkByScalar[ra.Fields[0]] = relationInfo{
			Target:     f.TypeName,
			OnDelete:   ra.OnDelete,
			RelField:   f.Name,
			FKField:    ra.Fields[0],
			Unique:     fkUnique,
			References: ra.References,
		}
		virtualByName[f.Name] = f
	}

	// Audit pair detection: createdAt @default(now()) + updatedAt @updatedAt.
	auditPair := false
	var createdAtF, updatedAtF *prismaField
	for i := range m.Fields {
		f := &m.Fields[i]
		if f.Name == "createdAt" && f.TypeName == "DateTime" {
			if d, ok := f.attr("default"); ok && strings.TrimSpace(d) == "now()" {
				createdAtF = f
			}
		}
		if f.Name == "updatedAt" && f.TypeName == "DateTime" && f.hasAttr("updatedAt") {
			updatedAtF = f
		}
	}
	if createdAtF != nil && updatedAtF != nil {
		auditPair = true
		ent.Features = append(ent.Features, "audit")
	}

	// Primary key resolution.
	pkName := m.fieldPK()
	var blockPK []string
	for _, a := range m.BlockAttrs {
		if a.Name == "id" {
			blockPK = parseNameList(a.Arg)
		}
	}
	syntheticPK := false
	if pkName == "" && len(blockPK) > 1 {
		e.warn("model %s: composite primary key %v is not supported; synthesized a surrogate uuid id and kept %v as a unique index", m.Name, blockPK, blockPK)
		syntheticPK = true
		ent.Indexes = append(ent.Indexes, emittedIndex{Fields: append([]string(nil), blockPK...), Unique: true})
	} else if pkName == "" {
		e.warn("model %s: no primary key found; synthesized a surrogate uuid id", m.Name)
		syntheticPK = true
	}
	if syntheticPK {
		ent.Fields = append(ent.Fields, emittedField{Name: "id", Def: "uuid [primary, default:uuid()]", Custom: true})
	}

	for i := range m.Fields {
		f := &m.Fields[i]

		if auditPair && (f == createdAtF || f == updatedAtF) {
			continue
		}
		if f.hasAttr("ignore") {
			e.warn("model %s field %s: @ignore fields are skipped", m.Name, f.Name)
			continue
		}

		// FK scalar consumed by a relation field: emit the relation here.
		if rel, isFK := fkByScalar[f.Name]; isFK {
			ent.Fields = append(ent.Fields, e.emittedRelationField(m, f, rel))
			continue
		}
		// Relation field with fields: consumed at the scalar position.
		if arg, isRel := f.attr("relation"); isRel {
			ra := parseRelationArgs(arg)
			if len(ra.Fields) > 0 {
				continue
			}
		}
		if _, isModel := e.schema.modelIdx[f.TypeName]; isModel {
			// Virtual relation field.
			if e.targetHasFKTo(f.TypeName, m.Name) {
				continue // inverse derived by IR from the FK side
			}
			if f.IsList {
				pair := manyPairKey(m.Name, f.TypeName)
				if e.emittedMany[pair] {
					continue
				}
				e.emittedMany[pair] = true
				ent.Fields = append(ent.Fields, emittedField{
					Name: f.Name,
					Def:  "relation(" + f.TypeName + ") [many]",
					Doc:  f.Doc,
				})
				continue
			}
			e.warn("model %s field %s: relation to %s has no FK side; emitted as optional relation", m.Name, f.Name, f.TypeName)
			ent.Fields = append(ent.Fields, emittedField{
				Name: f.Name,
				Def:  "relation(" + f.TypeName + ") [optional]",
				Doc:  f.Doc,
			})
			continue
		}

		ent.Fields = append(ent.Fields, e.emittedScalarField(m, f, pkName, auditPair))
	}

	// Block indexes.
	for _, a := range m.BlockAttrs {
		switch a.Name {
		case "unique":
			fields := e.resolveIndexFields(m, parseNameList(listArgInside(a.Arg)), virtualByName)
			if len(fields) > 0 {
				ent.Indexes = append(ent.Indexes, emittedIndex{Fields: fields, Unique: true})
			}
		case "index":
			fields := e.resolveIndexFields(m, parseNameList(listArgInside(a.Arg)), virtualByName)
			if len(fields) == 0 {
				continue
			}
			idx := emittedIndex{Fields: fields}
			if tm := indexTypeRe.FindStringSubmatch(a.Arg); tm != nil {
				t := strings.ToLower(tm[1])
				if specmeta.IsIndexType(t) {
					idx.Type = t
				} else {
					e.warn("model %s: index type %q is not supported; emitted without a type", m.Name, tm[1])
				}
			}
			ent.Indexes = append(ent.Indexes, idx)
		}
	}

	return ent
}

func listArgInside(arg string) string {
	open := strings.Index(arg, "[")
	closeIdx := strings.Index(arg, "]")
	if open < 0 || closeIdx < 0 || closeIdx < open {
		return arg
	}
	return arg[open : closeIdx+1]
}

func (e *emitter) resolveIndexFields(m *prismaModel, names []string, virtual map[string]*prismaField) []string {
	out := make([]string, 0, len(names))
	fieldNames := map[string]bool{}
	for _, f := range m.Fields {
		fieldNames[f.Name] = true
	}
	for _, n := range names {
		if fieldNames[n] {
			// Virtual relation names resolve to their FK scalar when known.
			resolved := n
			for i := range m.Fields {
				f := &m.Fields[i]
				if arg, ok := f.attr("relation"); ok {
					ra := parseRelationArgs(arg)
					if f.Name == n && len(ra.Fields) > 0 {
						resolved = ra.Fields[0]
					}
				}
			}
			out = append(out, resolved)
			continue
		}
		e.warn("model %s: index field %q does not exist; index entry dropped", m.Name, n)
	}
	return out
}

func (e *emitter) targetHasFKTo(target, self string) bool {
	tm := e.schema.modelIdx[target]
	if tm == nil {
		return false
	}
	for i := range tm.Fields {
		f := &tm.Fields[i]
		if f.TypeName != self {
			continue
		}
		if arg, ok := f.attr("relation"); ok && len(parseRelationArgs(arg).Fields) > 0 {
			return true
		}
	}
	return false
}

func manyPairKey(a, b string) string {
	if a < b {
		return a + "|" + b
	}
	return b + "|" + a
}

func (e *emitter) emittedRelationField(m *prismaModel, fk *prismaField, rel relationInfo) emittedField {
	mods := []string{}
	if fk.Name == m.fieldPK() {
		e.warn("model %s field %s: shared-PK relations are not supported (relation cannot be primary); emitted without [primary]", m.Name, fk.Name)
	}
	if fk.Optional {
		mods = append(mods, "optional")
	} else {
		mods = append(mods, "required")
	}
	if rel.Unique || fk.hasAttr("unique") {
		mods = append(mods, "unique")
	}
	onDelete := e.mapOnDelete(m, fk, rel)
	if onDelete != "" {
		mods = append(mods, "on_delete:"+onDelete)
	}
	if _, hasDefault := fk.attr("default"); hasDefault {
		e.warn("model %s field %s: @default on a relation FK was dropped", m.Name, fk.Name)
	}
	// @map on the scalar: derived column name is fkName(field) lowercased
	// by the core; warn only when the mapped name differs.
	if mapped, ok := fk.attr("map"); ok {
		want := textutil.ToDatabaseColumnName(fk.Name + "_id")
		if unquoteArg(mapped) != want {
			e.warn("model %s field %s: @map(%s) differs from the derived column %q; the derived name will be used", m.Name, fk.Name, mapped, want)
		}
	}
	return emittedField{
		Name: fk.Name,
		Def:  "relation(" + rel.Target + ") [" + strings.Join(mods, ", ") + "]",
		Doc:  fk.Doc,
	}
}

func (e *emitter) mapOnDelete(m *prismaModel, fk *prismaField, rel relationInfo) string {
	switch rel.OnDelete {
	case "":
		return ""
	case "Cascade":
		return "cascade"
	case "Restrict":
		return "restrict"
	case "NoAction":
		return "no_action"
	case "SetNull":
		if fk.Optional {
			return "set_null"
		}
		e.warn("model %s field %s: onDelete SetNull requires an optional field; coerced to restrict", m.Name, fk.Name)
		return "restrict"
	case "SetDefault":
		e.warn("model %s field %s: onDelete SetDefault has no equivalent; mapped to restrict", m.Name, fk.Name)
		return "restrict"
	default:
		e.warn("model %s field %s: unknown onDelete %q; modifier omitted", m.Name, fk.Name, rel.OnDelete)
		return ""
	}
}

func (e *emitter) emittedScalarField(m *prismaModel, f *prismaField, pkName string, auditPair bool) emittedField {
	dcType, mods := e.scalarTypeMods(m, f)

	if f.IsList {
		inner := dcType
		if strings.HasPrefix(dcType, "enum(") {
			// array(enum(X)) is not the grammar; enum lists are array(X).
			inner = strings.TrimSuffix(strings.TrimPrefix(dcType, "enum("), ")")
		}
		// Prisma lists are non-null collections: always required.
		listMods := append([]string{"required"}, mods...)
		def := "array(" + inner + ") [" + strings.Join(listMods, ", ") + "]"
		return emittedField{Name: f.Name, Def: def, Doc: f.Doc}
	}

	isPK := f.Name == pkName && pkName != ""
	if isPK {
		mods = append([]string{"primary"}, mods...)
	} else if f.Optional {
		mods = append([]string{"optional"}, mods...)
	} else {
		mods = append([]string{"required"}, mods...)
	}
	if defMod := e.defaultMod(m, f, &dcType); defMod != "" {
		mods = append(mods, defMod)
	}
	// @updatedAt without the audit pair: now() default + warning.
	if f.hasAttr("updatedAt") && !auditPair {
		e.warn("model %s field %s: @updatedAt without a createdAt @default(now()) pair is not converted to the audit feature; emitted with default:now()", m.Name, f.Name)
		if !containsString(mods, "default:now()") {
			mods = append(mods, "default:now()")
		}
	}

	def := dcType
	if len(mods) > 0 {
		def += " [" + strings.Join(mods, ", ") + "]"
	}
	return emittedField{Name: f.Name, Def: def, Doc: f.Doc}
}

// scalarTypeMods maps a scalar/enum Prisma type to the domain type and the
// type-derived modifiers (unique/max). Defaults are added by the caller.
func (e *emitter) scalarTypeMods(m *prismaModel, f *prismaField) (string, []string) {
	var mods []string
	if f.hasAttr("unique") {
		mods = append(mods, "unique")
	}
	dcType := ""
	switch f.TypeName {
	case "String":
		dcType = "string"
		for _, a := range f.Attrs {
			switch {
			case a.Name == "db.VarChar" || a.Name == "db.Char":
				if n, err := strconv.Atoi(strings.TrimSpace(a.Arg)); err == nil {
					mods = append(mods, "max:"+strconv.Itoa(n))
				}
			case a.Name == "db.Text":
				dcType = "text"
			case a.Name == "db.Uuid":
				dcType = "uuid"
			case strings.HasPrefix(a.Name, "db."):
				e.warn("model %s field %s: @%s(%s) is not supported and was ignored", m.Name, f.Name, a.Name, a.Arg)
			}
		}
	case "Int":
		dcType = "int"
	case "BigInt":
		dcType = "bigint"
	case "Float":
		dcType = "float"
	case "Decimal":
		dcType = "decimal"
		for _, a := range f.Attrs {
			if a.Name == "db.Decimal" {
				e.warn("model %s field %s: @db.Decimal(%s) precision is not represented in domain.yaml; decimal kept without precision", m.Name, f.Name, a.Arg)
			}
		}
	case "Boolean":
		dcType = "boolean"
	case "DateTime":
		dcType = "datetime"
	case "Json":
		// No datasource means the domain parser default (postgresql) applies.
		if e.schema.Provider == "" || e.schema.Provider == "postgresql" || e.schema.Provider == "cockroachdb" {
			dcType = "jsonb"
		} else {
			dcType = "json"
		}
	case "Bytes":
		e.warn("model %s field %s: Bytes has no domain.yaml type; emitted as text", m.Name, f.Name)
		dcType = "text"
	case "Unsupported":
		e.warn("model %s field %s: Unsupported type has no domain.yaml mapping; emitted as text", m.Name, f.Name)
		dcType = "text"
	default:
		if _, isEnum := e.schema.enumIdx[f.TypeName]; isEnum {
			dcType = "enum(" + f.TypeName + ")"
		} else if _, isModel := e.schema.modelIdx[f.TypeName]; isModel {
			dcType = "text" // relation handled by caller; defensive
		} else {
			e.warn("model %s field %s: unknown type %q; emitted as text", m.Name, f.Name, f.TypeName)
			dcType = "text"
		}
	}

	// Unknown non-db attributes warn (db.* handled above per-type).
	for _, a := range f.Attrs {
		switch a.Name {
		case "id", "unique", "default", "relation", "updatedAt", "map", "ignore":
		default:
			if !strings.HasPrefix(a.Name, "db.") {
				e.warn("model %s field %s: attribute @%s is not supported and was ignored", m.Name, f.Name, a.Name)
			}
		}
	}

	if mapped, ok := f.attr("map"); ok {
		want := textutil.ToDatabaseColumnName(f.Name)
		if unquoteArg(mapped) != want {
			e.warn("model %s field %s: @map(%s) differs from the derived column %q; the derived name will be used", m.Name, f.Name, mapped, want)
		}
	}
	return dcType, mods
}

// defaultMod returns the `default:...` modifier for a field, promoting
// String->uuid when @default(uuid()) is present (the validator requires
// the uuid type for the func default).
func (e *emitter) defaultMod(m *prismaModel, f *prismaField, dcType *string) string {
	arg, ok := f.attr("default")
	if !ok {
		return ""
	}
	expr := strings.TrimSpace(arg)
	switch expr {
	case "uuid()":
		if *dcType == "string" {
			*dcType = "uuid"
		}
		return "default:uuid()"
	case "now()":
		return "default:now()"
	case "autoincrement()":
		return "" // DB identity; silently dropped by design
	case "cuid()", "cuid2()", "nanoid()", "ulid()":
		e.warn("model %s field %s: @default(%s) was dropped; the application must supply IDs", m.Name, f.Name, expr)
		return ""
	}
	if strings.HasPrefix(expr, "dbgenerated(") {
		e.warn("model %s field %s: @default(%s) was dropped (not representable in domain.yaml)", m.Name, f.Name, expr)
		return ""
	}
	if strings.HasPrefix(expr, "\"") {
		if unquoted, err := strconv.Unquote(expr); err == nil {
			return "default:" + quoteDefault(unquoted)
		}
		return "default:" + expr
	}
	// Bare literal: number, boolean, or enum identifier.
	return "default:" + expr
}

func quoteDefault(s string) string {
	if s != "" && !strings.ContainsAny(s, " ,[]#'\"") {
		return s
	}
	return strconv.Quote(s)
}

func unquoteArg(arg string) string {
	arg = strings.TrimSpace(arg)
	if unquoted, err := strconv.Unquote(arg); err == nil {
		return unquoted
	}
	return strings.Trim(arg, "\"")
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

var (
	providerRe  = regexp.MustCompile(`provider\s*=\s*"([^"]+)"`)
	onDeleteRe  = regexp.MustCompile(`onDelete\s*:\s*(\w+)`)
	onUpdateRe  = regexp.MustCompile(`onUpdate\s*:\s*(\w+)`)
	indexTypeRe = regexp.MustCompile(`type\s*:\s*(\w+)`)
)
