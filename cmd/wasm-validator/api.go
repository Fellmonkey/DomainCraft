// Pure WASM API: no syscall/js here, so the exact export logic can be tested
// and benchmarked natively. main.go is only the JS glue.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	domaincraft "github.com/DomainCraft/DomainCraft"
	"github.com/DomainCraft/DomainCraft/internal/importer"
	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/lexer"
	"github.com/DomainCraft/DomainCraft/internal/parser"
	"github.com/DomainCraft/DomainCraft/internal/renderer"
	"github.com/DomainCraft/DomainCraft/internal/seed"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"
	"github.com/DomainCraft/DomainCraft/internal/validator"
	"go.yaml.in/yaml/v3"
)

type validationError struct {
	Entity  string `json:"entity,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
	Warning bool   `json:"warning"`
}

type validationResult struct {
	Errors []validationError `json:"errors"`
	Parse  bool              `json:"parse"`
}

// resultCache memoizes the last (input, JSON) pair. Studio re-runs validation
// on an unchanged model, so the second call is free. Only strings are retained:
// an earlier cache of *parser.RawSchema kept a large object graph alive and
// raised GC pressure for every other WASM export.
type resultCache struct {
	mu    sync.Mutex
	valid bool
	key   string
	value string
}

func (c *resultCache) get(key string, compute func() string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.valid && c.key == key {
		return c.value
	}
	value := compute()
	c.valid, c.key, c.value = true, key, value
	return value
}

var (
	validateCache resultCache
	domainCache   resultCache
)

// ValidationErrorResult is the JS-input-contract result for goValidate.
func ValidationErrorResult(message string) string {
	return marshal(validationResult{
		Errors: []validationError{{Message: message}},
		Parse:  true,
	})
}

// FieldErrorResult is the JS-input-contract result for goParseField and
// goParseDomain.
func FieldErrorResult(message string) string {
	return marshal(map[string]string{"error": message})
}

// parseAndValidateYAML is shared by goValidate and goGenerate: the CLI never
// renders a schema that the validator rejected, and the browser must not either.
func parseAndValidateYAML(yaml string) (*parser.ParsedSchema, []validator.ValidationError, error) {
	schema, err := parser.ParseYAMLString(yaml)
	if err != nil {
		return nil, nil, err
	}
	return schema, validator.New(schema).Validate(), nil
}

// ValidateYAML is the production path: main.go converts the js.Value once and
// calls this function directly, without a temporary []string.
func ValidateYAML(yaml string) string {
	return validateCache.get(yaml, func() string {
		_, errs, err := parseAndValidateYAML(yaml)
		if err != nil {
			return marshal(validationResult{
				Errors: []validationError{{Message: err.Error()}},
				Parse:  true,
			})
		}
		result := make([]validationError, 0, len(errs))
		for _, e := range errs {
			result = append(result, validationError{
				Entity:  e.Entity,
				Field:   e.Field,
				Message: e.Error(),
				Warning: e.Warning,
			})
		}
		return marshal(validationResult{Errors: result})
	})
}

// ParseFieldDefinition is the production path for goParseField.
func ParseFieldDefinition(def, name string) string {
	fd, err := lexer.ParseFieldString(def)
	if err != nil {
		return marshal(map[string]string{"error": err.Error()})
	}
	fd.Name = name
	// The Studio bridge expects Validations to be an object, never null.
	if fd.Validations == nil {
		fd.Validations = make(map[string]string)
	}
	return marshalFieldDefinition(fd)
}

// ParseDomainYAML is the production path for goParseDomain.
func ParseDomainYAML(yaml string) string {
	return domainCache.get(yaml, func() string {
		raw, err := parser.ParseRawSchemaString(yaml)
		if err != nil {
			return marshal(map[string]string{"error": err.Error()})
		}
		return marshal(raw)
	})
}

// specmetaJSON is computed once: the constants are static, but marshaling the
// whole table on every call cost ~41 us and 160 allocations in the benchmark.
var specmetaJSON = sync.OnceValue(func() string {
	return marshal(specmeta.JSON())
})

// Specmeta mirrors window.goSpecmeta(): the full spec constant table as JSON.
func Specmeta() string {
	return specmetaJSON()
}

// Version mirrors window.goVersion(): the version stamped by -ldflags.
func Version(v string) string {
	return v
}

// generateResult is the JSON returned by window.goGenerate. Files are ordered
// by path so the same model always produces the same bytes.
type generateResult struct {
	Files    []renderer.MemoryFile `json:"files"`
	Error    string                `json:"error,omitempty"`
	Warnings []string              `json:"warnings,omitempty"`
}

// generateOptions is the optional 4th goGenerate argument (optionsJSON).
// Packages in Options win over the legacy packagesJSON argument, which wins
// over the embedded fallback versions. Admin is an embedded bridge ref
// rendered as a second pass into the same file set (the CLI's --admin).
type generateOptions struct {
	Packages map[string]string `json:"packages,omitempty"`
	Addons   []string          `json:"addons,omitempty"`
	Admin    string            `json:"admin,omitempty"`
}

// generationPlan holds the static half of a generation: the resolved chain and
// a renderer with compiled templates. Both depend only on the embedded bridges
// tree, never on the user's model.
//
// The cache is a bounded map (clear-on-overflow, like parsedSourceCache):
// Studio alternates between the main bridge and the admin bridge on every
// generation, and a single-entry cache would recompile the whole chain on
// each switch.
type generationPlan struct {
	renderer *renderer.Renderer
}

const maxGenerationPlans = 8

var generationPlanCache = struct {
	sync.Mutex
	plans map[string]*generationPlan
}{plans: make(map[string]*generationPlan)}

func generationPlanFor(ref string) (*generationPlan, error) {
	generationPlanCache.Lock()
	defer generationPlanCache.Unlock()
	if plan, ok := generationPlanCache.plans[ref]; ok {
		return plan, nil
	}
	chain, err := embeddedBridgeChain(ref)
	if err != nil {
		return nil, err
	}
	r, err := renderer.NewFromFS(domaincraft.Bridges, chain, nil)
	if err != nil {
		return nil, err
	}
	plan := &generationPlan{renderer: r}
	if len(generationPlanCache.plans) >= maxGenerationPlans {
		generationPlanCache.plans = make(map[string]*generationPlan, maxGenerationPlans)
	}
	generationPlanCache.plans[ref] = plan
	return plan, nil
}

// GenerateYAML compiles domain.yaml into files in memory. bridgeRef is a
// registry ID of a bundled bridge (or a path inside the embedded bridges tree).
// packagesJSON is an optional map of package versions; the browser cannot
// resolve NuGet versions without a network round trip, so the caller supplies
// them when it has them. Versions not supplied fall back to the pinned set
// embedded in the renderer (packages_fallback.json). optionsJSON optionally
// carries addons and a combined admin bridge (the CLI's --addons / --admin).
// There is deliberately no snapshot/migration state in memory mode: the
// result is a pure file list.
func GenerateYAML(yamlText, bridgeRef, packagesJSON, optionsJSON string) string {
	result := generateResult{Files: []renderer.MemoryFile{}}
	plan, err := generationPlanFor(bridgeRef)
	if err != nil {
		result.Error = err.Error()
		return marshal(result)
	}

	var options generateOptions
	if strings.TrimSpace(optionsJSON) != "" {
		if err := json.Unmarshal([]byte(optionsJSON), &options); err != nil {
			result.Error = "invalid options JSON: " + err.Error()
			return marshal(result)
		}
	}

	// Preflight the admin plan before rendering anything: an unknown admin
	// ref must fail atomically with no files, not after a main render.
	var adminPlan *generationPlan
	if options.Admin != "" {
		adminPlan, err = generationPlanFor(options.Admin)
		if err != nil {
			result.Error = err.Error()
			return marshal(result)
		}
	}

	schema, errs, err := parseAndValidateYAML(yamlText)
	if err != nil {
		result.Error = err.Error()
		return marshal(result)
	}
	hard := make([]error, 0, len(errs))
	for _, e := range errs {
		if !e.Warning {
			hard = append(hard, e)
		}
	}
	if len(hard) > 0 {
		result.Error = fmt.Sprintf("validation failed with %d error(s): %v", len(hard), errors.Join(hard...))
		return marshal(result)
	}
	project, err := ir.Build(schema)
	if err != nil {
		result.Error = err.Error()
		return marshal(result)
	}

	for _, unknown := range project.EnableAddons(options.Addons) {
		result.Warnings = append(result.Warnings, fmt.Sprintf("unknown addon %q ignored; valid addons: %s", unknown, strings.Join(specmeta.Addons, ", ")))
	}

	var callerPackages map[string]string
	if strings.TrimSpace(packagesJSON) != "" {
		if err := json.Unmarshal([]byte(packagesJSON), &callerPackages); err != nil {
			result.Error = "invalid packages JSON: " + err.Error()
			return marshal(result)
		}
	}

	seedData := seed.Normalize(project)
	mockData := seed.Generate(project, seed.Options{})

	r := plan.renderer
	r.SetSeedData(seedData)
	r.SetMockData(mockData)
	packages := mergeGeneratePackages(r.FallbackPackages(project), callerPackages, options.Packages)
	files, err := r.RenderMemory(project, packages)
	if err != nil {
		result.Error = err.Error()
		return marshal(result)
	}
	result.Files = files

	if adminPlan != nil && adminPlan != plan {
		ar := adminPlan.renderer
		ar.SetSeedData(seedData)
		ar.SetMockData(mockData)
		adminPackages := mergeGeneratePackages(ar.FallbackPackages(project), callerPackages, options.Packages)
		adminFiles, err := ar.RenderMemory(project, adminPackages)
		if err != nil {
			result.Error = err.Error()
			result.Files = []renderer.MemoryFile{}
			return marshal(result)
		}
		result.Files, result.Warnings = mergeAdminFiles(result.Files, adminFiles, result.Warnings)
	}
	return marshal(result)
}

// mergeGeneratePackages overlays caller maps on the fallback base; empty
// values never win (an explicit "" cannot blank a filled version).
func mergeGeneratePackages(base map[string]string, overlays ...map[string]string) map[string]string {
	out := make(map[string]string, len(base))
	maps.Copy(out, base)
	for _, overlay := range overlays {
		for k, v := range overlay {
			if v != "" {
				out[k] = v
			}
		}
	}
	return out
}

// mergeAdminFiles folds the admin pass into the main file list the way the
// CLI's second render pass commits over the first: admin wins on conflict,
// with a warning when the overwritten content differs.
func mergeAdminFiles(main, admin []renderer.MemoryFile, warnings []string) ([]renderer.MemoryFile, []string) {
	byPath := make(map[string]string, len(main)+len(admin))
	for _, f := range main {
		byPath[f.Path] = f.Content
	}
	for _, f := range admin {
		if prev, exists := byPath[f.Path]; exists && prev != f.Content {
			warnings = append(warnings, fmt.Sprintf("admin output overwrites main output: %s", f.Path))
		}
		byPath[f.Path] = f.Content
	}
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	out := make([]renderer.MemoryFile, 0, len(paths))
	for _, p := range paths {
		out = append(out, renderer.MemoryFile{Path: p, Content: byPath[p]})
	}
	return out, warnings
}

// embeddedBridgeChain resolves an extends chain entirely inside the embedded
// bridge tree. No clone, cache or network access exists in the browser.
func embeddedBridgeChain(ref string) ([]string, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, fmt.Errorf("no bridge provided")
	}
	seen := make(map[string]bool)
	chain := make([]string, 0, 4)
	for ref != "" {
		dir, err := findEmbeddedBridge(ref)
		if err != nil {
			return nil, err
		}
		if seen[dir] {
			return nil, fmt.Errorf("cyclic bridge chain at %q", ref)
		}
		seen[dir] = true
		manifest, err := fs.ReadFile(domaincraft.Bridges, path.Join(dir, "bridge.yaml"))
		if err != nil {
			return nil, fmt.Errorf("read bridge %s: %w", dir, err)
		}
		var meta struct {
			Extends string `yaml:"extends"`
		}
		if err := yaml.Unmarshal(manifest, &meta); err != nil {
			return nil, fmt.Errorf("parse bridge %s: %w", dir, err)
		}
		chain = append(chain, dir)
		ref = meta.Extends
	}
	slices.Reverse(chain)
	return chain, nil
}

// findEmbeddedBridge resolves a registry ID (the bridge.yaml name) or a path
// inside the embedded tree. Matching by name avoids importing the registry
// package, which pulls the network-backed clone/update code into the WASM
// binary.
func findEmbeddedBridge(ref string) (string, error) {
	clean := path.Clean(filepath.ToSlash(ref))
	candidates := []string{path.Join("bridges", clean)}
	if strings.HasPrefix(clean, "bridges/") {
		candidates = append(candidates, clean)
	}
	for _, dir := range candidates {
		if path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../") {
			continue
		}
		if _, err := fs.Stat(domaincraft.Bridges, path.Join(dir, "bridge.yaml")); err == nil {
			return dir, nil
		}
	}
	var found string
	err := fs.WalkDir(domaincraft.Bridges, "bridges", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "bridge.yaml" {
			return nil
		}
		data, err := fs.ReadFile(domaincraft.Bridges, p)
		if err != nil {
			return nil
		}
		var meta struct {
			Name string `yaml:"name"`
		}
		if err := yaml.Unmarshal(data, &meta); err == nil && meta.Name == ref {
			found = path.Dir(p)
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("unknown bridge %q", ref)
	}
	return found, nil
}

// importResult is the JSON returned by window.goImportPrisma. Warnings is
// always present as an array (possibly empty) so callers never null-check.
type importResult struct {
	YAML     string   `json:"yaml,omitempty"`
	Warnings []string `json:"warnings"`
	Error    string   `json:"error,omitempty"`
}

// ImportErrorResult mirrors window.goImportPrisma argument-contract errors.
func ImportErrorResult(message string) string {
	return marshal(importResult{Warnings: []string{}, Error: message})
}

// ImportPrisma converts a Prisma schema into domain.yaml text for the
// Studio paste-import flow. See internal/importer for the supported subset.
func ImportPrisma(prismaText, projectName string) string {
	result := importResult{Warnings: []string{}}
	res, err := importer.ImportPrisma(prismaText, projectName)
	if err != nil {
		result.Error = err.Error()
		return marshal(result)
	}
	result.YAML = res.YAML
	if res.Warnings != nil {
		result.Warnings = res.Warnings
	}
	return marshal(result)
}

func marshal(v any) string {
	var b strings.Builder
	if err := json.NewEncoder(&b).Encode(v); err != nil {
		data, _ := json.Marshal(map[string]string{"error": "marshal failed: " + err.Error()})
		return string(data)
	}
	return strings.TrimSuffix(b.String(), "\n")
}
