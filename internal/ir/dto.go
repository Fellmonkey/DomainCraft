package ir

import (
	"slices"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/specmeta"
)

// cloneField detaches a field's validation slice so mutating a DTO field cannot
// silently change the entity field it was projected from.
func cloneField(f Field) Field {
	f.Validations = slices.Clone(f.Validations)
	return f
}

// IsSensitive reports whether the field holds credentials that must never be
// serialized into a response DTO (currently: a field literally named "password").
// Sensitive fields are also excluded from the generic create/update projections
// — the auth flow handles them explicitly (hashing on write, never returning).
func (f Field) IsSensitive() bool {
	return strings.EqualFold(f.Name, "password")
}

// IsFeatureField reports whether the field was auto-injected by an entity feature
// (audit, audit_log, soft_delete, optimistic_lock, ...). Feature fields are
// server-managed: they are returned in read projections but never accepted from
// a client in a create request.
func (f Field) IsFeatureField() bool {
	_, ok := specmeta.FeatureFieldDefs[f.Name]
	return ok
}

// IsAuditActor reports whether the field is one of the audit_log actor fields
// (createdBy/updatedBy, per specmeta.FeatureFieldDefs): a pseudonymous user
// UUID stamped server-side on every mutation. It stays in the stored entity
// and internal logic, but — like a credential — it must never be serialized
// into a response representation: the same UUID lighting up in every
// list/get response correlates one person's actions across all entities.
func (f Field) IsAuditActor() bool {
	def, ok := specmeta.FeatureFieldDefs[f.Name]
	return ok && def.Feature == "audit_log"
}

// IsConcurrencyToken reports whether the field is the optimistic-lock version
// token. It is readable and accepted on update (so the client can send the
// version it last read) but is never copied from the request body into the
// entity — the server owns the increment.
func (f Field) IsConcurrencyToken() bool {
	return f.IsFeatureField() && f.Name == "version"
}

// projectFields applies one field predicate to all four DTO projections. When
// featureLast is set, server-managed fields move behind developer fields so a
// response reads identity/data first and timestamps/version last. cloneField
// keeps each projection detached from the entity's validation slice.
func (e Entity) projectFields(pred func(Field) bool, featureLast bool) []Field {
	out := make([]Field, 0, len(e.Fields))
	var feature []Field
	for _, f := range e.Fields {
		if !pred(f) {
			continue
		}
		if featureLast && f.IsFeatureField() {
			feature = append(feature, cloneField(f))
			continue
		}
		out = append(out, cloneField(f))
	}
	return append(out, feature...)
}

// ReadFields returns the fields exposed in a read (response) DTO: every field
// except hidden, sensitive and audit-actor (createdBy/updatedBy) ones.
// Primary, readonly and feature fields are otherwise readable — createdAt
// included. Feature (server-managed) fields are ordered last, after the
// developer-declared fields, so a response DTO reads naturally (identity and
// data first, timestamps and the version token at the end).
func (e Entity) ReadFields() []Field {
	return e.projectFields(func(f Field) bool {
		return !f.IsHidden && !f.IsSensitive() && !f.IsAuditActor()
	}, true)
}

// CreateFields returns the fields accepted in a create (request) DTO: primary,
// readonly, feature and sensitive fields are excluded. Hidden fields are kept —
// they are client-settable, just never returned in responses.
func (e Entity) CreateFields() []Field {
	return e.projectFields(func(f Field) bool {
		return !f.IsPrimary && !f.IsReadonly && !f.IsFeatureField() && !f.IsSensitive()
	}, false)
}

// UpdateFields returns the fields accepted in a full update (request) DTO. It
// matches CreateFields but additionally exposes the optimistic-lock concurrency
// token (version), which the client echoes on update for safe concurrency.
func (e Entity) UpdateFields() []Field {
	return e.projectFields(func(f Field) bool {
		if f.IsPrimary || f.IsReadonly || f.IsSensitive() {
			return false
		}
		return !f.IsFeatureField() || f.IsConcurrencyToken()
	}, false)
}

// PatchFields returns the fields accepted in a merge-patch (PATCH) request body:
// the core's patchable surface (scalar non-server-managed fields plus single
// foreign keys — see IsPatchable) plus the optimistic-lock concurrency token,
// which the client echoes on patch for safe concurrency. Arrays, enums, JSON
// blobs and collections are intentionally absent, mirroring the server's
// ApplyPatch eligibility.
func (e Entity) PatchFields() []Field {
	return e.projectFields(func(f Field) bool {
		return f.IsPatchable() || f.IsConcurrencyToken()
	}, false)
}
