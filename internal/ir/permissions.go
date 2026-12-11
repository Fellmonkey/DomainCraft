package ir

import (
	"slices"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/specmeta"
)

// PermissionPlan is the core-computed authorization plan for one operation
// (read/create/update/delete). The bridge no longer parses `*` wildcards or
// `@Owner` tokens in its templates — it receives the already-decomposed plan:
//   - IsPublic  — `*` is present: the endpoint is anonymous (no [Authorize]).
//   - HasOwner  — an `@Owner` token is present: the operation is owner-scoped.
//   - Roles     — the explicit (non-token) roles that may bypass the owner check
//     or are otherwise authorized via a policy.
//
// A role is either the public wildcard, an ownership token, or a declared role
// (validated against auth.roles elsewhere).
type PermissionPlan struct {
	Operation string   // read | create | update | delete
	IsPublic  bool     // wildcard "*" → anonymous access
	HasOwner  bool     // ownership token ("@...") → owner-scoped check
	Roles     []string // explicit roles (non-wildcard, non-token)
}

// HasOwnerToken reports whether ANY operation declares an ownership token
// ("@..."). Bridges use this to decide whether an entity needs owner-scoped
// row permissions (e.g. Appwrite row-level security) without parsing the
// role lists themselves.
func (p *Permissions) HasOwnerToken() bool {
	if p == nil {
		return false
	}
	for _, roles := range [][]string{p.Read, p.Create, p.Update, p.Delete} {
		if slices.ContainsFunc(roles, specmeta.IsOwnershipToken) {
			return true
		}
	}
	return false
}

// IsPublic reports whether the named operation is declared public (its role
// list contains the "*" wildcard). It returns false when no permissions block
// exists or the operation has no wildcard.
func (p *Permissions) IsPublic(operation string) bool {
	plan := p.Plan(operation)
	return plan != nil && plan.IsPublic
}

// Plan computes the authorization plan for the named operation. It returns nil
// when the entity declares no permissions for that operation (meaning the
// bridge falls back to its "no permissions defined" default).
func (p *Permissions) Plan(operation string) *PermissionPlan {
	if p == nil {
		return nil
	}
	var roles []string
	switch operation {
	case "read":
		roles = p.Read
	case "create":
		roles = p.Create
	case "update":
		roles = p.Update
	case "delete":
		roles = p.Delete
	default:
		return nil
	}

	plan := &PermissionPlan{Operation: operation}
	for _, r := range roles {
		switch {
		case specmeta.IsPublicPermission(r):
			plan.IsPublic = true
		case specmeta.IsOwnershipToken(r):
			plan.HasOwner = true
		default:
			plan.Roles = append(plan.Roles, r)
		}
	}
	return plan
}

// PermissionPlan returns the authorization plan for the named operation on the
// current entity. It returns nil when the entity has no permissions block.
func (e Entity) PermissionPlan(operation string) *PermissionPlan {
	if e.Permissions == nil {
		return nil
	}
	return e.Permissions.Plan(operation)
}

// OwnerFields returns the entity's owner columns for @Owner SQL-pushdown
// filtering: the single source of truth every bridge renders the same
// predicate from. A field qualifies when it is uuid-typed and is one of:
//   - the auth entity's own primary key,
//   - a single (non-collection) foreign key to the auth entity,
//   - the audit-log createdBy column.
//
// Uuid-only because the pushdown compares against the caller's uuid claim;
// broader in-memory ownership checks (OwnerResolver) may accept more, but
// list filtering must stay in SQL for correct totals.
func (p *Project) OwnerFields(e *Entity) []Field {
	if p == nil || e == nil || !p.HasAuth() {
		return nil
	}
	authEntity := p.Auth.Entity
	var out []Field
	for _, f := range e.Fields {
		if f.DatabaseType != specmeta.FieldTypeUUID {
			continue
		}
		switch {
		case e.Name == authEntity && f.IsPrimary:
			out = append(out, f)
		case f.IsRelation && !f.IsMany && f.RelationTarget == authEntity:
			out = append(out, f)
		case !f.IsRelation && strings.EqualFold(f.Name, "createdBy"):
			out = append(out, f)
		}
	}
	return out
}
