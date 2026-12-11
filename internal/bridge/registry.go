// Package bridge resolves, caches and updates bridge directories.
package bridge

import "slices"

// RegistryEntry describes a known bridge in the registry.
type RegistryEntry struct {
	ID          string // unique identifier, e.g. "csharp-restful"
	Name        string // display name, e.g. "C# REST API"
	Description string // one-line description
	Language    string // target language, e.g. "C#", "Java", "TypeScript"
	GitHub      string // GitHub "owner/repo", e.g. "DomainCraft/domaincraft-bridge-csharp"
	// Path is the monorepo-relative location of the bridge inside the core
	// repository (<root>/bridges/<Path>), e.g. "csharp/persistence/efcore".
	// Empty means the bridge has no fixed position in the monorepo (community
	// or local bridges). The ID→Path mapping lives here, in the registry — it
	// is never derived from directory names at resolution time.
	Path string
	// Deprecated marks legacy bridges kept resolvable for existing `extends:`
	// chains but hidden from interactive selection and flagged in `bridges`.
	Deprecated bool
}

// DefaultRegistry is the hardcoded list of known bridges.
// Extend this slice to add new bridges without changing any other code.
var DefaultRegistry = []RegistryEntry{
	{
		ID:          "csharp-core",
		Name:        "C# Core",
		Description: "C# language core — enum wire, entity types, query schema, permission matrix (thin, certified once per language)",
		Language:    "C#",
		GitHub:      "DomainCraft/domaincraft-bridge-csharp-core",
		Path:        "csharp/core",
	},
	{
		ID:          "csharp-domain",
		Name:        "C# Domain",
		Description: "Domain + Application layer for C# (services, Generation Gap, ports) — extends csharp-core",
		Language:    "C#",
		GitHub:      "DomainCraft/domaincraft-bridge-csharp-domain",
		Path:        "csharp/domain",
	},
	{
		ID:          "csharp-efcore",
		Name:        "C# EF Core",
		Description: "EF Core persistence layer for DomainCraft C# (extends csharp-domain)",
		Language:    "C#",
		GitHub:      "DomainCraft/domaincraft-bridge-csharp-efcore",
		Path:        "csharp/persistence/efcore",
	},
	{
		ID:          "csharp-rest",
		Name:        "C# REST",
		Description: "ASP.NET Core REST transport for DomainCraft C# (extends csharp-efcore)",
		Language:    "C#",
		GitHub:      "DomainCraft/domaincraft-bridge-csharp-rest",
		Path:        "csharp/transport/rest",
	},
	{
		ID:          "csharp-restful",
		Name:        "C# REST API",
		Description: "ASP.NET Core + EF Core + PostgreSQL + JWT + Clean Architecture (deprecated monolith)",
		Language:    "C#",
		GitHub:      "DomainCraft/domaincraft-bridge-csharp",
		Path:        "csharp/legacy/restful",
		Deprecated:  true,
	},
	{
		ID:          "admin-alpine",
		Name:        "Admin Panel (Alpine.js)",
		Description: "Admin panel with Alpine.js + 0build UIkit",
		Language:    "HTML",
		GitHub:      "DomainCraft/domaincraft-bridge-admin",
		Path:        "admin",
	},
	{
		ID:          "appwrite",
		Name:        "Appwrite (TablesDB)",
		Description: "Appwrite schema: TablesDB + role teams + settings in one appwrite.config.json, deployed via the Appwrite CLI",
		Language:    "JSON",
		GitHub:      "DomainCraft/domaincraft-bridge-appwrite",
		Path:        "appwrite",
	},
	{
		ID:          "ts-core",
		Name:        "TypeScript core",
		Description: "TypeScript language core — enum wire, entity types, query schema, permission matrix (thin, certified once per language)",
		Language:    "TypeScript",
		GitHub:      "DomainCraft/domaincraft-bridge-ts-core",
		Path:        "typescript/core",
	},
	{
		ID:          "ts-client",
		Name:        "TypeScript client",
		Description: "TypeScript client — Zod validation, JWT client and CRUD API. Extends ts-core",
		Language:    "TypeScript",
		GitHub:      "DomainCraft/domaincraft-bridge-ts-client",
		Path:        "typescript/client",
	},
	{
		ID:          "react-rest",
		Name:        "React + TypeScript client",
		Description: "React data layer (TanStack Query hooks, JWT auth) — extends ts-client (which extends ts-core)",
		Language:    "TypeScript",
		GitHub:      "DomainCraft/domaincraft-bridge-react",
		Path:        "typescript/react",
	},
	{
		ID:          "vue-rest",
		Name:        "Vue + TypeScript client",
		Description: "Vue data layer (Vue Query composables, JWT auth) - extends ts-client (which extends ts-core); mirrors react-rest on the same contract",
		Language:    "TypeScript",
		GitHub:      "DomainCraft/domaincraft-bridge-vue",
		Path:        "typescript/vue",
	},
	{
		ID:          "go-core",
		Name:        "Go Core",
		Description: "Go language core — domain types, enums, Decimal, query schema runtime (thin, certified through go-rest)",
		Language:    "Go",
		GitHub:      "DomainCraft/domaincraft-bridge-go",
		Path:        "go/core",
	},
	{
		ID:          "go-domain",
		Name:        "Go Domain",
		Description: "Go domain layer — ports, auth service, validation, hook scaffolds (extends go-core)",
		Language:    "Go",
		GitHub:      "DomainCraft/domaincraft-bridge-go",
		Path:        "go/domain",
	},
	{
		ID:          "go-persistence",
		Name:        "Go Persistence (pgx)",
		Description: "Go pgx persistence — repositories, goose migrations, seed/mock data, outbox (extends go-domain)",
		Language:    "Go",
		GitHub:      "DomainCraft/domaincraft-bridge-go",
		Path:        "go/persistence",
	},
	{
		ID:          "go-rest",
		Name:        "Go REST",
		Description: "Go backend — net/http + pgx + goose migrations, JWT auth, same wire/query contract as csharp-rest (extends go-persistence)",
		Language:    "Go",
		GitHub:      "DomainCraft/domaincraft-bridge-go",
		Path:        "go/rest",
	},
}

// Registry provides lookup methods over a set of bridge entries.
type Registry struct {
	entries []RegistryEntry
}

// NewRegistry creates a registry from the given entries.
func NewRegistry(entries []RegistryEntry) *Registry {
	return &Registry{entries: slices.Clone(entries)}
}

// Default returns a registry backed by the built-in bridge list.
func Default() *Registry {
	return NewRegistry(DefaultRegistry)
}

// All returns every registered bridge.
func (r *Registry) All() []RegistryEntry {
	return slices.Clone(r.entries)
}

// ByID finds a bridge by its unique ID. Returns nil if not found.
func (r *Registry) ByID(id string) *RegistryEntry {
	for i := range r.entries {
		if r.entries[i].ID == id {
			cp := r.entries[i]
			return &cp
		}
	}
	return nil
}
