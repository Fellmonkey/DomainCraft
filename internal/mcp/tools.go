package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/embeddedbridge"
	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/renderer"
	"github.com/DomainCraft/DomainCraft/internal/seed"
	"github.com/DomainCraft/DomainCraft/internal/snapshot"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"
	"github.com/DomainCraft/DomainCraft/internal/validator"
)

// domainArgs is the shared input of every model-reading tool: an inline yaml
// document wins over the file path, which wins over the server default.
// Pointer fields make presence observable: an explicit empty yaml is a
// (broken) inline document, not a silent fallthrough to the default file.
type domainArgs struct {
	YAML       *string `json:"yaml,omitempty"`
	DomainPath *string `json:"domainPath,omitempty"`
}

// maxDomainBytes caps a domain file read. The server is a local stdio
// process the user launched, so supplied paths are trusted inputs — but a
// capped regular-file read still stops a prompt-injected huge file or a
// FIFO/device path from hanging or OOMing the session.
const maxDomainBytes = 10 << 20

func readCappedFile(path string, limit int64) (string, error) {
	f, err := os.Open(path) //nolint:gosec // the user configures this server; paths are their own input
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read-only model file
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > limit {
		return "", fmt.Errorf("%s is %d bytes, over the %d byte limit", path, info.Size(), limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit {
		return "", fmt.Errorf("%s exceeds the %d byte limit", path, limit)
	}
	return string(data), nil
}

func (s *serverState) modelText(args domainArgs) (string, error) {
	if args.YAML != nil {
		return *args.YAML, nil
	}
	path := s.opts.DomainFile
	if args.DomainPath != nil {
		path = *args.DomainPath
	}
	text, err := readCappedFile(path, maxDomainBytes)
	if err != nil {
		return "", fmt.Errorf("read domain file %s: %w", path, err)
	}
	return text, nil
}

// parsedModel carries one parse+validate pass in the CLI's split: hard
// errors refuse generation, warnings ride along as diagnostics.
type parsedModel struct {
	schema   *parser.ParsedSchema
	hard     []validator.ValidationError
	warnings []validator.ValidationError
	parseErr error
}

func parseModel(text string) parsedModel {
	schema, err := parser.ParseYAMLString(text)
	if err != nil {
		return parsedModel{parseErr: err}
	}
	out := parsedModel{schema: schema}
	for _, e := range validator.New(schema).Validate() {
		if e.Warning {
			out.warnings = append(out.warnings, e)
		} else {
			out.hard = append(out.hard, e)
		}
	}
	return out
}

// requireProject mirrors the CLI pipeline (`loadAndValidateDomain`): parse,
// refuse hard validation errors, build IR. Anything else would let the MCP
// surface approve models the CLI rejects (or the reverse).
func (p parsedModel) requireProject() (*ir.Project, error) {
	if p.parseErr != nil {
		return nil, p.parseErr
	}
	if len(p.hard) > 0 {
		joined := make([]error, 0, len(p.hard))
		for _, e := range p.hard {
			joined = append(joined, e)
		}
		return nil, fmt.Errorf("validation failed with %d error(s): %w", len(p.hard), errors.Join(joined...))
	}
	return ir.Build(p.schema)
}

func (s *serverState) loadProject(args domainArgs) (*ir.Project, error) {
	text, err := s.modelText(args)
	if err != nil {
		return nil, err
	}
	return parseModel(text).requireProject()
}

type diagnostic struct {
	Entity  string `json:"entity,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
	Warning bool   `json:"warning"`
}

func toDiagnostics(errs []validator.ValidationError) []diagnostic {
	out := make([]diagnostic, 0, len(errs))
	for _, e := range errs {
		out = append(out, diagnostic{Entity: e.Entity, Field: e.Field, Message: e.Error(), Warning: e.Warning})
	}
	return out
}

type validateResult struct {
	Valid       bool         `json:"valid"`
	ParseError  string       `json:"parseError,omitempty"`
	Errors      []diagnostic `json:"errors"`
	Warnings    []diagnostic `json:"warnings"`
	Project     string       `json:"project,omitempty"`
	EntityCount int          `json:"entityCount"`
	EnumCount   int          `json:"enumCount"`
}

func (s *serverState) toolValidate(args json.RawMessage) (any, error) {
	var in domainArgs
	if err := unmarshalArgs(args, &in); err != nil {
		return nil, err
	}
	text, err := s.modelText(in)
	if err != nil {
		return nil, err
	}
	parsed := parseModel(text)
	result := validateResult{
		Errors:   toDiagnostics(parsed.hard),
		Warnings: toDiagnostics(parsed.warnings),
	}
	if parsed.parseErr != nil {
		result.ParseError = parsed.parseErr.Error()
		return result, nil
	}
	result.Valid = len(parsed.hard) == 0
	result.Project = parsed.schema.Project.Name
	result.EntityCount = len(parsed.schema.Entities)
	result.EnumCount = len(parsed.schema.Enums)
	return result, nil
}

type fieldInfo struct {
	Name        string           `json:"name"`
	Column      string           `json:"column"`
	Type        string           `json:"type"`
	Primary     bool             `json:"primary,omitempty"`
	Nullable    bool             `json:"nullable,omitempty"`
	Unique      bool             `json:"unique,omitempty"`
	Hidden      bool             `json:"hidden,omitempty"`
	Readonly    bool             `json:"readonly,omitempty"`
	Relation    bool             `json:"relation,omitempty"`
	Target      string           `json:"target,omitempty"`
	Default     string           `json:"default,omitempty"`
	Validations []validationInfo `json:"validations,omitempty"`
}

type validationInfo struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

type relationInfo struct {
	Field    string `json:"field"`
	Target   string `json:"target,omitempty"`
	Type     string `json:"type,omitempty"`
	IsMany   bool   `json:"isMany,omitempty"`
	OnDelete string `json:"onDelete,omitempty"`
	Nullable bool   `json:"nullable,omitempty"`
}

type indexInfo struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
	Unique bool     `json:"unique,omitempty"`
	Type   string   `json:"type,omitempty"`
}

type endpointInfo struct {
	Method        string `json:"method"`
	Path          string `json:"path"`
	Operation     string `json:"operation"`
	SuccessStatus int    `json:"successStatus"`
	ErrorStatuses []int  `json:"errorStatuses"`
	AuthPolicy    string `json:"authPolicy,omitempty"`
	Paginated     bool   `json:"paginated,omitempty"`
	Concurrency   bool   `json:"concurrency,omitempty"`
}

type explainResult struct {
	Name         string          `json:"name"`
	Plural       string          `json:"plural"`
	Table        string          `json:"table"`
	OldName      string          `json:"oldName,omitempty"`
	Features     []string        `json:"features"`
	Fields       []fieldInfo     `json:"fields"`
	RelationsOut []relationInfo  `json:"relationsOut"`
	RelationsIn  []relationInfo  `json:"relationsIn"`
	Indexes      []indexInfo     `json:"indexes"`
	Permissions  *ir.Permissions `json:"permissions,omitempty"`
	Endpoints    []endpointInfo  `json:"endpoints"`
	Query        queryInfo       `json:"query"`
}

type queryInfo struct {
	Searchable []string `json:"searchable"`
	Sortable   []string `json:"sortable"`
	Filterable []string `json:"filterable"`
}

func relationTarget(r ir.Relation) string {
	if r.TargetEntity != nil {
		return r.TargetEntity.Name
	}
	return ""
}

func fieldNames(fields []ir.Field) []string {
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		out = append(out, f.Name)
	}
	return out
}

func (s *serverState) toolExplain(args json.RawMessage) (any, error) {
	var in struct {
		domainArgs
		Entity string `json:"entity"`
	}
	if err := unmarshalArgs(args, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Entity) == "" {
		return nil, errors.New("entity is required")
	}
	project, err := s.loadProject(in.domainArgs)
	if err != nil {
		return nil, err
	}
	var entity *ir.Entity
	for i := range project.Entities {
		if project.Entities[i].Name == in.Entity {
			entity = &project.Entities[i]
			break
		}
	}
	if entity == nil {
		names := make([]string, 0, len(project.Entities))
		for _, e := range project.Entities {
			names = append(names, e.Name)
		}
		return nil, fmt.Errorf("unknown entity %q; entities: %s", in.Entity, strings.Join(names, ", "))
	}

	result := explainResult{
		Name:     entity.Name,
		Plural:   entity.NamePlural,
		Table:    entity.TableName(),
		OldName:  entity.OldName,
		Features: slices.Sorted(maps.Keys(entity.Features)),
		Fields:   make([]fieldInfo, 0, len(entity.Fields)),
		Indexes:  make([]indexInfo, 0, len(entity.Indexes)),
	}
	if result.Features == nil {
		result.Features = []string{}
	}
	for _, f := range entity.Fields {
		info := fieldInfo{
			Name: f.Name, Column: f.ColumnName(), Type: f.DatabaseType,
			Primary: f.IsPrimary, Nullable: f.IsNullable, Unique: f.IsUnique,
			Hidden: f.IsHidden, Readonly: f.IsReadonly, Relation: f.IsRelation,
			Target: f.RelationTarget, Default: f.DefaultValue,
		}
		for _, v := range f.Validations {
			info.Validations = append(info.Validations, validationInfo{Name: v.Name, Value: v.Value})
		}
		result.Fields = append(result.Fields, info)
	}
	for _, r := range entity.RelationsOut {
		result.RelationsOut = append(result.RelationsOut, relationInfo{
			Field: r.FieldName, Target: relationTarget(r), Type: r.RelationType,
			IsMany: r.IsMany, OnDelete: r.OnDeleteBehavior, Nullable: r.IsNullable,
		})
	}
	for _, r := range entity.RelationsIn {
		result.RelationsIn = append(result.RelationsIn, relationInfo{
			Field: r.FieldName, Target: relationTarget(r), Type: r.RelationType,
			IsMany: r.IsMany, OnDelete: r.OnDeleteBehavior, Nullable: r.IsNullable,
		})
	}
	for _, idx := range entity.Indexes {
		result.Indexes = append(result.Indexes, indexInfo{Name: idx.DatabaseName(), Fields: idx.Fields, Unique: idx.Unique, Type: idx.Type})
	}
	result.Permissions = entity.Permissions
	for _, ep := range entity.Endpoints() {
		result.Endpoints = append(result.Endpoints, endpointInfo{
			Method: ep.Method, Path: ep.Path, Operation: ep.Operation,
			SuccessStatus: ep.SuccessStatus, ErrorStatuses: ep.ErrorStatuses,
			AuthPolicy: ep.AuthPolicy(), Paginated: ep.Paginated, Concurrency: ep.Concurrency,
		})
	}
	qs := entity.QuerySchema()
	result.Query = queryInfo{
		Searchable: fieldNames(qs.Searchable),
		Sortable:   fieldNames(qs.Sortable),
	}
	for _, fp := range qs.Filterable {
		result.Query.Filterable = append(result.Query.Filterable, fp.Path)
	}
	if result.RelationsOut == nil {
		result.RelationsOut = []relationInfo{}
	}
	if result.RelationsIn == nil {
		result.RelationsIn = []relationInfo{}
	}
	return result, nil
}

type previewFile struct {
	Path    string `json:"path"`
	Size    int    `json:"size"`
	SHA256  string `json:"sha256"`
	Content string `json:"content,omitempty"`
}

type previewResult struct {
	Bridge    string        `json:"bridge"`
	Chain     []string      `json:"chain"`
	FileCount int           `json:"fileCount"`
	Files     []previewFile `json:"files"`
	Warnings  []string      `json:"warnings,omitempty"`
}

// toolGeneratePreview renders a bundled bridge in memory. It never writes
// files, clones a bridge or touches the network: for the agent's preview
// loop the disk CLI remains the only writer.
func (s *serverState) toolGeneratePreview(args json.RawMessage) (any, error) {
	var in struct {
		domainArgs
		Bridge         string            `json:"bridge"`
		Packages       map[string]string `json:"packages,omitempty"`
		Addons         []string          `json:"addons,omitempty"`
		IncludeContent bool              `json:"includeContent,omitempty"`
		SnapshotPath   string            `json:"snapshotPath,omitempty"`
	}
	if err := unmarshalArgs(args, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Bridge) == "" {
		return nil, errors.New("bridge is required (registry ID of a bundled bridge, e.g. csharp-rest)")
	}
	if s.opts.BridgesFS == nil {
		return nil, errors.New("generate_preview is not available: no embedded bridge tree configured")
	}
	project, err := s.loadProject(in.domainArgs)
	if err != nil {
		return nil, err
	}
	// Addons toggle templates during rendering, so they are applied before
	// the renderer runs — the same order as CLI --addons and goGenerate. A
	// per-call list wins; the server's --addons launch default fills in.
	addons := in.Addons
	if len(addons) == 0 {
		addons = s.opts.DefaultAddons
	}
	addonWarnings := make([]string, 0, len(addons))
	for _, unknown := range project.EnableAddons(addons) {
		addonWarnings = append(addonWarnings, fmt.Sprintf("unknown addon %q ignored; valid addons: %s", unknown, strings.Join(specmeta.Addons, ", ")))
	}
	chain, err := embeddedbridge.Chain(s.opts.BridgesFS, in.Bridge)
	if err != nil {
		return nil, err
	}
	r, err := renderer.NewFromFS(s.opts.BridgesFS, chain, nil)
	if err != nil {
		return nil, err
	}
	// The migration plan is part of what the CLI renders (hasMigration
	// templates such as EF Core's SchemaRenames), so the preview loads the
	// same snapshot the CLI would diff against.
	snapPath := in.SnapshotPath
	if snapPath == "" {
		snapPath = snapshot.Path(s.opts.OutputDir)
	}
	oldSnapshot, err := loadSnapshot(snapPath)
	if err != nil {
		return nil, err
	}
	r.SetMigration(snapshot.ComputeMigrationPlan(oldSnapshot, project))
	// Caller packages win over the pinned fallback set (the embedded tree
	// has no registry access); empty values never blank a filled version.
	// Hashes can still drift from a live CLI run when the registry resolves
	// newer versions than the pinned fallback set.
	packages := r.FallbackPackages(project)
	merged := make(map[string]string, len(packages)+len(in.Packages))
	maps.Copy(merged, packages)
	for name, version := range in.Packages {
		if version != "" {
			merged[name] = version
		}
	}
	r.SetSeedData(seed.Normalize(project))
	r.SetMockData(seed.Generate(project, seed.Options{}))
	files, err := r.RenderMemory(project, merged)
	if err != nil {
		return nil, err
	}

	result := previewResult{Bridge: in.Bridge, Chain: chain, FileCount: len(files), Warnings: addonWarnings}
	for _, f := range files {
		sum := sha256.Sum256([]byte(f.Content))
		pf := previewFile{Path: f.Path, Size: len(f.Content), SHA256: hex.EncodeToString(sum[:])}
		if in.IncludeContent {
			pf.Content = f.Content
		}
		result.Files = append(result.Files, pf)
	}
	return result, nil
}

type migrationOpInfo struct {
	Kind      string         `json:"kind"`
	Entity    string         `json:"entity"`
	OldName   string         `json:"oldName,omitempty"`
	Table     string         `json:"table,omitempty"`
	OldTable  string         `json:"oldTable,omitempty"`
	Column    string         `json:"column,omitempty"`
	OldColumn string         `json:"oldColumn,omitempty"`
	DBType    string         `json:"dbType,omitempty"`
	OldDBType string         `json:"oldDbType,omitempty"`
	Columns   []migrationCol `json:"columns,omitempty"`
}

type migrationCol struct {
	Name     string `json:"name"`
	Column   string `json:"column"`
	DBType   string `json:"dbType"`
	Nullable bool   `json:"nullable,omitempty"`
	Primary  bool   `json:"primary,omitempty"`
	Relation bool   `json:"relation,omitempty"`
	Target   string `json:"target,omitempty"`
}

type planResult struct {
	SnapshotPath   string            `json:"snapshotPath"`
	HasSnapshot    bool              `json:"hasSnapshot"`
	OperationCount int               `json:"operationCount"`
	Operations     []migrationOpInfo `json:"operations"`
}

func (s *serverState) toolPlanMigration(args json.RawMessage) (any, error) {
	var in struct {
		domainArgs
		SnapshotPath string `json:"snapshotPath,omitempty"`
	}
	if err := unmarshalArgs(args, &in); err != nil {
		return nil, err
	}
	project, err := s.loadProject(in.domainArgs)
	if err != nil {
		return nil, err
	}
	path := in.SnapshotPath
	if path == "" {
		path = snapshot.Path(s.opts.OutputDir)
	}
	old, err := loadSnapshot(path)
	if err != nil {
		return nil, err
	}
	plan := snapshot.ComputeMigrationPlan(old, project)
	result := planResult{
		SnapshotPath: path,
		HasSnapshot:  old != nil,
		Operations:   []migrationOpInfo{},
	}
	if plan != nil {
		for _, op := range plan.Operations {
			info := migrationOpInfo{
				Kind: string(op.Kind), Entity: op.Entity, OldName: op.OldName,
				Table: op.Table, OldTable: op.OldTable, Column: op.Column,
				OldColumn: op.OldColumn, DBType: op.DBType, OldDBType: op.OldDBType,
			}
			for _, c := range op.Columns {
				info.Columns = append(info.Columns, migrationCol{
					Name: c.Name, Column: c.Column, DBType: c.DBType,
					Nullable: c.Nullable, Primary: c.IsPrimary,
					Relation: c.IsRelation, Target: c.RelationTarget,
				})
			}
			result.Operations = append(result.Operations, info)
		}
	}
	result.OperationCount = len(result.Operations)
	return result, nil
}

func unmarshalArgs(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	// Unknown fields are rejected: with an agent authoring the arguments, a
	// typo'd field name must surface as an error it can correct, not as a
	// silent fallthrough to the server's default file.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid tool arguments: %w", err)
	}
	return nil
}

// maxSnapshotBytes caps the snapshot read in loadSnapshot (the snapshot
// carries the full generated-file manifest, so it outgrows a domain file).
const maxSnapshotBytes = 64 << 20

func loadSnapshot(path string) (*snapshot.Snapshot, error) {
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("snapshot %s is not a regular file", path)
		}
		if info.Size() > maxSnapshotBytes {
			return nil, fmt.Errorf("snapshot %s is %d bytes, over the %d byte limit", path, info.Size(), maxSnapshotBytes)
		}
	}
	return snapshot.Load(path)
}

const domainInputSchema = `{"type":"object","properties":{%s}%s}`

const domainProps = `"yaml":{"type":"string","description":"Inline domain.yaml document. Wins over domainPath when set."},` +
	`"domainPath":{"type":"string","description":"Path to domain.yaml (default: the --domain flag value)."}`

// schemaWith builds an object schema from the shared domain properties plus
// tool-specific ones; required lists handler-mandatory fields so clients can
// catch omissions before the call, not after.
func schemaWith(extra string, required ...string) string {
	req := ""
	if len(required) > 0 {
		quoted := make([]string, 0, len(required))
		for _, r := range required {
			quoted = append(quoted, fmt.Sprintf("%q", r))
		}
		req = `,"required":[` + strings.Join(quoted, ",") + `]`
	}
	return fmt.Sprintf(domainInputSchema, domainProps+extra, req)
}

func (s *serverState) toolCatalog() ([]toolDef, map[string]toolHandler) {
	defs := []toolDef{
		{
			Name:        "validate_domain",
			Description: "Validate a DomainCraft model (domain.yaml) with the same parser and validator the CLI uses. Returns hard errors and warnings separately. Call this before generate_preview or any code change to the model.",
			InputSchema: json.RawMessage(schemaWith("")),
			Annotations: readOnlyAnnotations,
		},
		{
			Name:        "explain_entity",
			Description: "Explain one entity's compiled contract from the IR: fields with columns and validations, relations, indexes, permissions, the REST endpoints a bridge will emit, and the searchable/sortable/filterable query surface. Use before writing code against an entity instead of guessing its shape.",
			InputSchema: json.RawMessage(schemaWith(`,"entity":{"type":"string","description":"Entity name, e.g. Product"}`, "entity")),
			Annotations: readOnlyAnnotations,
		},
		{
			Name:        "generate_preview",
			Description: "Render a bundled bridge (csharp-rest, react-rest, admin-alpine, ...) in memory and list the files it would produce, with sizes and SHA-256 hashes. includeContent=true embeds file contents. Never writes to disk, clones bridges, or touches the network.",
			InputSchema: json.RawMessage(schemaWith(`,"bridge":{"type":"string","description":"Bundled bridge registry ID, e.g. csharp-rest"}`+
				`,"packages":{"type":"object","additionalProperties":{"type":"string"},"description":"Optional package name to version overrides"}`+
				`,"addons":{"type":"array","items":{"type":"string"},"description":"Infrastructure addons to enable, e.g. [\"dapr\"]"}`+
				`,"includeContent":{"type":"boolean","description":"Embed rendered file contents (default false: path, size and sha256 only)"}`+
				`,"snapshotPath":{"type":"string","description":"Snapshot to diff a migration plan against (default: <output>/.domaincraft/snapshot.json)"}`, "bridge")),
			Annotations: readOnlyAnnotations,
		},
		{
			Name:        "plan_migration",
			Description: "Diff the current model against the last generated snapshot (.domaincraft/snapshot.json) and return the abstract schema migration plan (create/drop/rename table and column operations) before applying anything.",
			InputSchema: json.RawMessage(schemaWith(`,"snapshotPath":{"type":"string","description":"Snapshot path override (default: <output>/.domaincraft/snapshot.json)"}`)),
			Annotations: readOnlyAnnotations,
		},
	}
	handlers := map[string]toolHandler{
		"validate_domain":  s.toolValidate,
		"explain_entity":   s.toolExplain,
		"generate_preview": s.toolGeneratePreview,
		"plan_migration":   s.toolPlanMigration,
	}
	return defs, handlers
}
