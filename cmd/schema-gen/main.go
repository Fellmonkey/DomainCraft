// Package main implements schema-gen, which generates spec/domain.schema.json
// from specmeta.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/DomainCraft/DomainCraft/internal/fsutil"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"
)

func main() {
	outputPath := flag.String("o", filepath.Join("spec", "domain.schema.json"), "output path for the generated schema")
	flag.Parse()

	if err := fsutil.WriteJSONWithNewline(*outputPath, buildSchema(), true); err != nil {
		fmt.Fprintln(os.Stderr, "write schema:", err)
		os.Exit(1)
	}
}

// objectDef is the shape shared by every $defs entry: a closed object with
// named properties, an optional description and an optional required list.
func objectDef(title string, props map[string]any, required []string, description string) map[string]any {
	def := map[string]any{
		"title":                title,
		"type":                 "object",
		"additionalProperties": false,
		"properties":           props,
	}
	if description != "" {
		def["description"] = description
	}
	if len(required) > 0 {
		def["required"] = required
	}
	return def
}

func buildSchema() map[string]any {
	return map[string]any{
		"$schema":              "http://json-schema.org/draft-07/schema#",
		"$id":                  "domain.schema.json",
		"title":                "DomainCraft domain.yaml schema",
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"project":   map[string]any{"$ref": "#/$defs/Project"},
			"database":  map[string]any{"type": "string", "enum": specmeta.Databases},
			"auth":      map[string]any{"$ref": "#/$defs/AuthConfig"},
			"api_style": map[string]any{"type": "string", "enum": specmeta.APIStyles},
			"enums": map[string]any{
				"type": "object",
				"additionalProperties": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
				},
			},
			"entities": map[string]any{
				"type":                 "object",
				"additionalProperties": map[string]any{"$ref": "#/$defs/EntityDefinition"},
			},
			"actions": map[string]any{
				"type":                 "object",
				"description":          "Project-level actions (v1: webhook receivers, anonymous POST under api/<path> with the raw body as input).",
				"additionalProperties": map[string]any{"$ref": "#/$defs/ProjectActionDefinition"},
			},
		},
		"required": []string{"project", "entities"},
		"$defs":    schemaDefs(),
	}
}

func schemaDefs() map[string]any {
	return map[string]any{
		"Project": objectDef("Project", map[string]any{
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"version":     map[string]any{"type": "string"},
			"platform":    map[string]any{"type": "string", "description": "Target platform version (e.g. net10.0). Defaults to net10.0 for the csharp bridge."},
			"multi_tenancy": map[string]any{
				"$ref": "#/$defs/MultiTenancy",
			},
			"cache": map[string]any{
				"$ref": "#/$defs/CacheConfig",
			},
			"cors": map[string]any{
				"$ref": "#/$defs/CORSConfig",
			},
			"deploy": map[string]any{
				"$ref": "#/$defs/DeployConfig",
			},
			"versioning": map[string]any{
				"$ref": "#/$defs/VersioningConfig",
			},
			"rate_limit": map[string]any{
				"$ref": "#/$defs/RateLimitConfig",
			},
			"pagination": map[string]any{
				"$ref": "#/$defs/PaginationConfig",
			},
			"infrastructure": map[string]any{
				"$ref": "#/$defs/InfrastructureConfig",
			},
			"jobs": map[string]any{
				"type":        "array",
				"description": "Recurring background jobs: each declares a handler name and a five-field cron schedule.",
				"items":       map[string]any{"$ref": "#/$defs/JobDefinition"},
			},
			"email": map[string]any{
				"$ref": "#/$defs/EmailConfig",
			},
			"events": map[string]any{
				"$ref": "#/$defs/EventsConfig",
			},
			specmeta.ProjectRuntimeConfig: map[string]any{"type": "boolean", "description": "Values and secrets are managed at runtime (environment today, admin UI next), never declared in domain.yaml; expands the OAuth provider menu to every known provider (default: false)"},
		}, []string{"name"}, ""),
		"CacheConfig": objectDef("CacheConfig", map[string]any{
			"enabled":           map[string]any{"type": "boolean"},
			"provider":          map[string]any{"type": "string", "enum": specmeta.CacheProviders, "description": "Cache provider"},
			"connection_string": map[string]any{"type": "string"},
			"ttl_seconds":       map[string]any{"type": "integer", "minimum": 0},
		}, []string{"enabled"}, ""),
		"CORSConfig": objectDef("CORSConfig", map[string]any{
			"enabled": map[string]any{"type": "boolean"},
			"origins": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
		}, []string{"enabled"}, ""),
		"MultiTenancy": objectDef("MultiTenancy", map[string]any{
			"enabled": map[string]any{"type": "boolean"},
			"mode":    map[string]any{"type": "string", "enum": specmeta.MultiTenancyModes},
		}, []string{"enabled"}, ""),
		"DeployConfig": objectDef("DeployConfig", map[string]any{
			"domain": map[string]any{"type": "string", "description": "API domain (e.g. localhost, api.example.com)"},
			"port":   map[string]any{"type": "integer", "minimum": 0, "maximum": 65535, "description": "Exposed application port (default: 8080)"},
			"target": map[string]any{"type": "string", "enum": specmeta.DeployTargets, "description": "Deploy preset a bridge emits (default: docker = docker-compose + Dockerfile)"},
		}, nil, ""),
		"JobDefinition": objectDef("JobDefinition", map[string]any{
			"name":     map[string]any{"type": "string", "description": "Handler name (identifier); bridges derive the handler type name from it"},
			"schedule": map[string]any{"type": "string", "description": "Five-field cron expression: minute hour day-of-month month day-of-week. Exactly one of schedule/on_event is required."},
			"on_event": map[string]any{"type": "string", "description": "Domain event name this job handles (alternative to schedule)"},
		}, []string{"name"}, ""),
		"EventsConfig": objectDef("EventsConfig", map[string]any{
			"outbox": map[string]any{"type": "boolean", "description": "Persist domain events in the same transaction (transactional outbox with a generated relay); off = publish post-commit only"},
		}, nil, ""),
		"EmailConfig": objectDef("EmailConfig", map[string]any{
			"provider": map[string]any{"type": "string", "enum": specmeta.EmailProviders, "description": "Outbound mail provider: log (default, in-memory) or smtp"},
			"from":     map[string]any{"type": "string", "description": "Default sender address"},
		}, nil, ""),
		"VersioningConfig": objectDef("VersioningConfig", map[string]any{
			"enabled":         map[string]any{"type": "boolean", "description": "Enable API versioning (default: true)"},
			"default_version": map[string]any{"type": "string", "description": "Default API version (default: 1.0)"},
		}, nil, ""),
		"RateLimitConfig": objectDef("RateLimitConfig", map[string]any{
			"enabled":        map[string]any{"type": "boolean", "description": "Enable request rate limiting (default: true)"},
			"policy":         map[string]any{"type": "string", "enum": specmeta.RateLimitPolicies, "description": "Limiter algorithm (default: fixed)"},
			"permit_limit":   map[string]any{"type": "integer", "minimum": 0, "description": "Max requests (default: 100)"},
			"window_seconds": map[string]any{"type": "integer", "minimum": 0, "description": "Window duration in seconds (default: 60)"},
		}, nil, ""),
		"PaginationConfig": objectDef("PaginationConfig", map[string]any{
			"default_page_size": map[string]any{"type": "integer", "minimum": 0, "description": "Default page size (default: 20)"},
			"max_page_size":     map[string]any{"type": "integer", "minimum": 0, "description": "Hard cap on page size (default: 200)"},
		}, nil, ""),
		"InfrastructureConfig": objectDef("InfrastructureConfig", map[string]any{
			"queue":   map[string]any{"type": "string", "enum": specmeta.InfraQueues, "description": "Message broker"},
			"cache":   map[string]any{"type": "string", "enum": specmeta.InfraCacheStores, "description": "Distributed cache store"},
			"secrets": map[string]any{"type": "string", "enum": specmeta.InfraSecretStores, "description": "Secrets store"},
			"storage": map[string]any{"type": "string", "enum": specmeta.InfraStores, "description": "Object/file storage"},
		}, nil, ""),
		"EntityDefinition": objectDef("EntityDefinition", map[string]any{
			"old_name": map[string]any{"type": "string", "description": "Previous entity name — a hint for the migration engine to detect renames"},
			"features": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string", "enum": specmeta.Features},
			},
			"fields": map[string]any{
				"type":                 "object",
				"description":          "Field definitions. Each value is a definition string: `type [modifiers]` (e.g. `string [required, max:255]`). Relations are fields, not a separate key: `relation(Target) [many]` for many-to-many, `relation(Target) [required, on_delete:cascade]`, `relation(Target) [optional, on_delete:set_null]`. `on_delete` accepts cascade|restrict|set_null|no_action. Flag modifiers: `required`, `optional`, `unique`, `hidden`, `readonly`, `primary`, `many`, `email`, `url`, `ipv4`. Key:value modifiers: `min:N`, `max:N`, `gte:N`, `lte:N`, `gt:N`, `lt:N`, `regex:\"...\"`, `default:...`, `old_name:<previousName>`. `old_name` is a rename hint for the migration engine: the field was previously named `<previousName>`, so bridges can generate a safe `RenameColumn` instead of a destructive drop + add. `hidden` excludes a field from API responses; `readonly` keeps it in responses but excludes it from create/update/patch requests (server-owned). Do not put a space after `:` inside the definition string (`default:5`, not `default: 5`); quoted string defaults are allowed (`default:\"pending\"`).",
				"additionalProperties": map[string]any{"type": "string"},
			},
			"indexes": map[string]any{
				"type":  "array",
				"items": map[string]any{"$ref": "#/$defs/IndexDefinition"},
			},
			"permissions": map[string]any{
				"$ref": "#/$defs/EntityPermissions",
			},
			"seed": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "object", "additionalProperties": true},
			},
			"actions": map[string]any{
				"type":                 "object",
				"description":          "Custom actions on one entity instance (POST /api/<entities>/{id}/actions/<name> by default). Each value: method, roles, input (field definitions like entity fields), output (void or omitted = the entity).",
				"additionalProperties": map[string]any{"$ref": "#/$defs/ActionDefinition"},
			},
			"scope": map[string]any{
				"$ref": "#/$defs/ScopeDefinition",
			},
		}, []string{"fields"}, "An entity. Valid keys: old_name, features, fields, indexes, permissions, seed, actions, scope. There is no `relations:` key — relations are declared as fields of type `relation(Target)` (see the fields description)."),
		"ActionDefinition": objectDef("ActionDefinition", map[string]any{
			"method": map[string]any{"type": "string", "enum": []string{"POST", "PUT", "PATCH", "DELETE"}, "description": "HTTP method (default: POST)"},
			"roles":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Roles that may invoke the action (default: the entity update plan)"},
			"input": map[string]any{
				"type":                 "object",
				"description":          "Input DTO fields, same definition strings as entity fields. Relation inputs are not supported — declare a scalar FK id field instead.",
				"additionalProperties": map[string]any{"type": "string"},
			},
			"output": map[string]any{"type": "string", "description": "Response body: omitted = the entity, \"void\" = no body"},
			"emits":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Domain event names recorded/published when the action succeeds"},
		}, nil, ""),
		"ProjectActionDefinition": objectDef("ProjectActionDefinition", map[string]any{
			"webhook": map[string]any{"type": "boolean", "description": "Anonymous raw-body receiver (required in v1)"},
			"path":    map[string]any{"type": "string", "description": "Route under api/ (e.g. webhooks/stripe)"},
		}, nil, ""),
		"ScopeDefinition": objectDef("ScopeDefinition", map[string]any{
			"via":          map[string]any{"type": "string", "description": "Linking entity between user and tenant (e.g. Membership)"},
			"tenant":       map[string]any{"type": "string", "description": "FK field on this entity pointing at the tenant entity (e.g. workspaceId)"},
			"key":          map[string]any{"type": "string", "description": "FK field on the via entity pointing at the tenant entity"},
			"user":         map[string]any{"type": "string", "description": "FK field on the via entity pointing at the auth entity"},
			"active_field": map[string]any{"type": "string", "description": "Optional status-like field on the via entity that must match active_value"},
			"active_value": map[string]any{"type": "string", "description": "Required value of active_field (declare together with active_field)"},
		}, nil, ""),
		"IndexDefinition": objectDef("IndexDefinition", map[string]any{
			"fields": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
			"type":   map[string]any{"type": "string", "enum": specmeta.IndexTypes},
			"sort":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"unique": map[string]any{"type": "boolean"},
		}, []string{"fields"}, ""),
		"EntityPermissions": objectDef("EntityPermissions", map[string]any{
			"read":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"create": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"update": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"delete": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}, nil, ""),
		"AuthConfig": objectDef("AuthConfig", map[string]any{
			"type":      map[string]any{"type": "string", "enum": specmeta.AuthTypes},
			"entity":    map[string]any{"type": "string", "description": "Entity with email+password fields (auto-detected if omitted)"},
			"roles":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"endpoints": map[string]any{"$ref": "#/$defs/AuthEndpoints"},
			"providers": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": specmeta.AuthProviders}, "description": "External OAuth providers offered alongside jwt login (requires type: jwt)"},
		}, []string{"type"}, ""),
		"AuthEndpoints": objectDef("AuthEndpoints", map[string]any{
			"login":    map[string]any{"type": "boolean", "description": "Generate login endpoint (default: true)"},
			"register": map[string]any{"type": "boolean", "description": "Generate register endpoint (default: true)"},
			"me":       map[string]any{"type": "boolean", "description": "Generate /me endpoint (default: true)"},
			"setup":    map[string]any{"type": "boolean", "description": "Generate /setup endpoint that bootstraps the first Admin (default: true)"},
			"verify":   map[string]any{"type": "boolean", "description": "Generate email verification endpoints (opt-in, default: false; requires a boolean emailConfirmed field on the auth entity)"},
			"reset":    map[string]any{"type": "boolean", "description": "Generate forgot/reset password endpoints (opt-in, default: false)"},
			"refresh":  map[string]any{"type": "boolean", "description": "Generate refresh-token sessions: login also returns a refresh token, POST /refresh rotates it, POST /logout revokes it (opt-in, default: false)"},
		}, nil, ""),
	}
}
