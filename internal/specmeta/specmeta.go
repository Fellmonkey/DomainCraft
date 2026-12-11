// Package specmeta is the single source of truth for specification constants.
package specmeta

import (
	"slices"
	"strings"
	"unicode"
)

// Field type constants. The lexer, validator and IR use these names instead of
// retyping the literals from the spec.
const (
	FieldTypeRelation = "relation"

	// Relation types are part of the IR contract. Bridges compare these strings,
	// so only their names may be centralized — their values must not change.
	RelationTypeOneToOne   = "one-to-one"
	RelationTypeManyToOne  = "many-to-one"
	RelationTypeOneToMany  = "one-to-many"
	RelationTypeManyToMany = "many-to-many"
	FieldTypeArray         = "array"
	FieldTypeEnum          = "enum"

	FieldTypeString   = "string"
	FieldTypeText     = "text"
	FieldTypeInt      = "int"
	FieldTypeBigint   = "bigint"
	FieldTypeFloat    = "float"
	FieldTypeDecimal  = "decimal"
	FieldTypeBoolean  = "boolean"
	FieldTypeDate     = "date"
	FieldTypeDatetime = "datetime"
	FieldTypeUUID     = "uuid"
	FieldTypeJSON     = "json"
	FieldTypeJSONB    = "jsonb"
	FieldTypeFile     = "file"

	AuthTypeJWT      = "jwt"
	AuthTypeNone     = "none"
	OnDeleteCascade  = "cascade"
	OnDeleteSetNull  = "set_null"
	OnDeleteRestrict = "restrict"
	OnDeleteNoAction = "no_action"
)

// FeatureFieldDef describes a field auto-injected by a feature macro.
type FeatureFieldDef struct {
	Feature       string `json:"feature"`
	Type          string `json:"type"`
	DBColumn      string `json:"dbColumn"`
	IsOptional    bool   `json:"isOptional"`
	IsFuncDefault bool   `json:"isFuncDefault"`
	DefaultValue  string `json:"defaultValue"`
}

// Databases lists the supported database backends.
var Databases = []string{"postgresql", "mysql", "sqlite", "mssql", "mongodb", "appwrite"}

// DefaultDatabase is the parser default. It is a name, not an index into
// Databases, so reordering the list cannot silently change the default.
const DefaultDatabase = "postgresql"

// APIStyles lists the supported API styles.
var APIStyles = []string{"rest", "graphql", "grpc"}

// DefaultAPIStyle is the parser default, independent of APIStyles ordering.
const DefaultAPIStyle = "rest"

// AuthTypes lists the supported authentication types.
var AuthTypes = []string{AuthTypeJWT, AuthTypeNone}

// OAuth provider wire names accepted in auth.providers. The scheme names are
// the bridge-facing identifiers (ASP.NET authentication scheme per provider);
// bridges map them to their own registration calls, never the reverse.
const (
	AuthProviderGoogle = "google"
	AuthProviderGitHub = "github"
)

// AuthProviders lists the supported external OAuth providers for jwt auth.
var AuthProviders = []string{AuthProviderGoogle, AuthProviderGitHub}

// ProjectRuntimeConfig is the wire name of the project.runtime_config flag:
// values and secrets are managed at runtime (admin UI / environment), never
// declared in domain.yaml. The JSON schema generator emits it under this name.
const ProjectRuntimeConfig = "runtime_config"

// AuthProviderSchemes maps a provider wire name to its authentication scheme
// name (the key bridges register and challenge with).
var AuthProviderSchemes = map[string]string{
	AuthProviderGoogle: "Google",
	AuthProviderGitHub: "GitHub",
}

// EmailProviderLog drops outbound email into application logs; EmailProviderSMTP
// delivers through a configured SMTP server.
const (
	EmailProviderLog = "log"
	EmailProviderSMTP = "smtp"
)

// EmailProviders lists the supported project.email providers.
var EmailProviders = []string{EmailProviderLog, EmailProviderSMTP}

// DefaultDeployTarget is the default project.deploy.target preset: "docker"
// (docker-compose + Dockerfile, no cloud preset file).
const DefaultDeployTarget = "docker"

// DeployTargets lists the supported project.deploy.target presets.
var DeployTargets = []string{DefaultDeployTarget, "fly", "railway", "render"}

// JobKeys lists the accepted keys of a project.jobs entry. The parser uses it
// for strict decoding and for the error message, so both stay in sync.
var JobKeys = []string{"name", "schedule", "on_event"}

// ActionKeys lists the accepted keys of an entity custom action
// (entities.<E>.actions.<name>). Project-level webhook actions use
// ProjectActionKeys instead.
var ActionKeys = []string{"method", "roles", "input", "output", "emits"}

// ProjectActionKeys lists the accepted keys of a top-level project action
// (webhook receivers). v1 supports webhook actions only.
var ProjectActionKeys = []string{"webhook", "path"}

// ScopeKeys lists the accepted keys of an entity read-scope declaration
// (entities.<E>.scope): membership-mediated tenant visibility for reads.
var ScopeKeys = []string{"via", "tenant", "key", "user", "active_field", "active_value"}

// Features lists the entity features the core injects fields for.
var Features = []string{"audit", "audit_log", "soft_delete", "optimistic_lock", "event_sourced", "cacheable"}

// Addons are optional infrastructure accelerators that a bridge can opt into
// via the CLI (e.g. `--addons dapr`). They are NOT declared in domain.yaml —
// bridges read them at render time to toggle templates. Kept here as the single
// source of truth so the CLI/interactive layer can validate and list them.
// Dapr is the canonical addon: it speaks to virtually any broker, state store,
// secrets provider and output binding, so bridges only need this one.
// Observability toggles structured logging (Serilog/Seq) + distributed tracing
// (OpenTelemetry/Jaeger) for bridges that opt in.
var Addons = []string{"dapr", "observability"}

// InfraQueues lists supported queue providers declared in project.infrastructure.
var InfraQueues = []string{"pubsub", "rabbitmq", "kafka", "redis", "nats", "in-memory"}

// InfraCacheStores lists supported cache providers.
var InfraCacheStores = []string{"redis", "memcached", "in-memory"}

// InfraSecretStores lists supported secret stores.
var InfraSecretStores = []string{"local", "kubernetes", "azure-keyvault", "aws-secrets"}

// InfraStores lists supported object stores.
var InfraStores = []string{"local", "s3", "azure-blob", "gcs"}

// MetaFieldTypes lists the non-primitive field types.
var MetaFieldTypes = []string{FieldTypeRelation, FieldTypeArray, FieldTypeEnum}

// FieldTypes lists every valid field type.
var FieldTypes = append(append([]string{}, PrimitiveFieldTypes...), MetaFieldTypes...)

// FeatureFieldDefs maps injected field names to their feature definition.
var FeatureFieldDefs = map[string]FeatureFieldDef{
	"createdAt": {Feature: "audit", Type: FieldTypeDatetime, DBColumn: "created_at", IsFuncDefault: true, DefaultValue: "now"},
	"updatedAt": {Feature: "audit", Type: FieldTypeDatetime, DBColumn: "updated_at", IsFuncDefault: true, DefaultValue: "now"},
	"createdBy": {Feature: "audit_log", Type: FieldTypeUUID, DBColumn: "created_by"},
	"updatedBy": {Feature: "audit_log", Type: FieldTypeUUID, DBColumn: "updated_by"},
	"deletedAt": {Feature: "soft_delete", Type: FieldTypeDatetime, DBColumn: "deleted_at", IsOptional: true},
	"version":   {Feature: "optimistic_lock", Type: FieldTypeInt, DBColumn: "version", DefaultValue: "0"},
}

// OnDeleteValues lists the valid on_delete modifier values.
var OnDeleteValues = []string{OnDeleteCascade, OnDeleteSetNull, OnDeleteRestrict, OnDeleteNoAction}

// PrimitiveFieldTypes lists the scalar field types.
var PrimitiveFieldTypes = []string{
	FieldTypeString, FieldTypeText, FieldTypeInt, FieldTypeBigint, FieldTypeFloat, FieldTypeDecimal,
	FieldTypeBoolean, FieldTypeDate, FieldTypeDatetime, FieldTypeUUID, FieldTypeJSON, FieldTypeJSONB, FieldTypeFile,
}

// IntegralFieldTypes lists the integral scalar types.
var IntegralFieldTypes = []string{FieldTypeInt, FieldTypeBigint}

// FloatFieldTypes lists the floating-point scalar types.
var FloatFieldTypes = []string{FieldTypeFloat, FieldTypeDecimal}

// NumericFieldTypes lists the numeric scalar types.
var NumericFieldTypes = append(append([]string{}, IntegralFieldTypes...), FloatFieldTypes...)

// StringFieldTypes lists the string scalar types. File keys are strings
// (storage keys), so file classifies as string-kind for query/validation.
var StringFieldTypes = []string{FieldTypeString, FieldTypeText, FieldTypeFile}

// NumericValidationModifiers lists numeric validation modifier names.
var NumericValidationModifiers = []string{"gte", "gt", "lte", "lt"}

// stringValidationModifiers lists string validation modifier names. It is
// private so another package cannot mutate the spec at runtime; the lexer's
// internal parse seam accepts explicit extras for extended specs.
// min/max are also valid on numeric fields (length vs value bounds).
var stringValidationModifiers = []string{"min", "max", "email", "url", "ipv4", "regex"}

// StringOnlyValidationModifiers lists validators that never apply to numeric fields.
var StringOnlyValidationModifiers = []string{"email", "url", "ipv4", "regex"}

// StringFlagValidationModifiers lists string validations usable as bare flags.
var StringFlagValidationModifiers = []string{"email", "url", "ipv4"}

// IndexTypes lists the supported database index types.
var IndexTypes = []string{"btree", "hash", "gist", "gin", "brin"}

// CacheProviders lists the supported cache providers. It is the same vocabulary
// as InfraCacheStores: project.cache.provider and
// project.infrastructure.cache.store accept exactly the same values, so the two
// names share one backing slice and cannot drift apart.
var CacheProviders = InfraCacheStores

// MultiTenancyModes lists the supported multi-tenancy modes.
var MultiTenancyModes = []string{"column", "schema", "database"}

// RateLimitPolicies lists the supported rate-limit policies.
var RateLimitPolicies = []string{"fixed", "sliding"}

// PermissionKeys lists the four permission operations.
var PermissionKeys = []string{"read", "create", "update", "delete"}

// IndexKeys lists the accepted keys of an index block. The parser uses it for
// strict decoding and for the error message, so both stay in sync.
var IndexKeys = []string{"fields", "type", "sort", "unique"}

// SortDirections lists the valid sort directions.
var SortDirections = []string{"asc", "desc"}

// BooleanFieldTypes lists the boolean scalar types.
var BooleanFieldTypes = []string{FieldTypeBoolean}

// FuncDefaults maps default functions to their compatible field types.
var FuncDefaults = map[string][]string{
	"now":  {FieldTypeDate, FieldTypeDatetime},
	"uuid": {FieldTypeUUID},
}

// DefaultFieldType is the fallback type for unresolvable fields.
const DefaultFieldType = FieldTypeString

// ContractVersion is the bridge-contract version this core implements. Bridges
// declare their own version via `contract_version` in bridge.yaml; a declared
// version above this constant is not supported.
// v2 drops the uppercase IR helper aliases (IsUUID/IsJSON/IsJSONB): templates
// use IsUuid/IsJson/IsJsonB, now the only spelling.
const ContractVersion = 2

// EffectiveContractVersion returns the contract version to use for a declared
// value. An absent or zero declaration (the legacy default) resolves to
// ContractVersion; any positive declaration is taken as-is, so callers can still
// reject a bridge that declares a newer contract than this core implements.
func EffectiveContractVersion(declared int) int {
	if declared > 0 {
		return declared
	}
	return ContractVersion
}

var (
	primitiveSet               map[string]bool
	numericSet                 map[string]bool
	integralSet                map[string]bool
	floatSet                   map[string]bool
	stringSet                  map[string]bool
	booleanSet                 map[string]bool
	fieldTypeSet               map[string]bool
	onDeleteSet                map[string]bool
	featureSet                 map[string]bool
	indexTypeSet               map[string]bool
	cacheProviderSet           map[string]bool
	multiTenancyModeSet        map[string]bool
	rateLimitPolicySet         map[string]bool
	permissionKeySet           map[string]bool
	numericValidationModSet    map[string]bool
	stringValidationModSet     map[string]bool
	stringOnlyValidationModSet map[string]bool
	stringFlagValidationModSet map[string]bool
	sortDirectionSet           map[string]bool
	databaseSet                map[string]bool
	apiStyleSet                map[string]bool
	authTypeSet                map[string]bool
	authProviderSet            map[string]bool
	emailProviderSet           map[string]bool
	deployTargetSet            map[string]bool
	addonSet                   map[string]bool
	infraQueueSet              map[string]bool
	infraCacheStoreSet         map[string]bool
	infraSecretStoreSet        map[string]bool
	infraStoreSet              map[string]bool
)

func init() {
	primitiveSet = SliceToSet(PrimitiveFieldTypes)
	numericSet = SliceToSet(NumericFieldTypes)
	integralSet = SliceToSet(IntegralFieldTypes)
	floatSet = SliceToSet(FloatFieldTypes)
	stringSet = SliceToSet(StringFieldTypes)
	booleanSet = SliceToSet(BooleanFieldTypes)
	fieldTypeSet = SliceToSet(FieldTypes)
	onDeleteSet = SliceToSet(OnDeleteValues)
	featureSet = SliceToSet(Features)
	indexTypeSet = SliceToSet(IndexTypes)
	cacheProviderSet = SliceToSet(CacheProviders)
	multiTenancyModeSet = SliceToSet(MultiTenancyModes)
	rateLimitPolicySet = SliceToSet(RateLimitPolicies)
	permissionKeySet = SliceToSet(PermissionKeys)
	numericValidationModSet = SliceToSet(NumericValidationModifiers)
	stringValidationModSet = SliceToSet(stringValidationModifiers)
	stringOnlyValidationModSet = SliceToSet(StringOnlyValidationModifiers)
	stringFlagValidationModSet = SliceToSet(StringFlagValidationModifiers)
	sortDirectionSet = SliceToSet(SortDirections)
	databaseSet = SliceToSet(Databases)
	apiStyleSet = SliceToSet(APIStyles)
	authTypeSet = SliceToSet(AuthTypes)
	authProviderSet = SliceToSet(AuthProviders)
	emailProviderSet = SliceToSet(EmailProviders)
	deployTargetSet = SliceToSet(DeployTargets)
	addonSet = SliceToSet(Addons)
	infraQueueSet = SliceToSet(InfraQueues)
	infraCacheStoreSet = SliceToSet(InfraCacheStores)
	infraSecretStoreSet = SliceToSet(InfraSecretStores)
	infraStoreSet = SliceToSet(InfraStores)
}

// IsPrimitive reports whether typeName is a built-in field type.
func IsPrimitive(typeName string) bool { return primitiveSet[typeName] }

// IsNumeric reports whether typeName is a numeric field type.
func IsNumeric(typeName string) bool { return numericSet[typeName] }

// IsIntegralType reports whether typeName is an integral field type (int or bigint).
func IsIntegralType(typeName string) bool { return integralSet[typeName] }

// IsFloatType reports whether typeName is a floating-point field type (float or decimal).
func IsFloatType(typeName string) bool { return floatSet[typeName] }

// IsStringType reports whether typeName is a string, text or file field type.
func IsStringType(typeName string) bool { return stringSet[typeName] }

// IsBooleanType reports whether typeName is a boolean field type.
func IsBooleanType(typeName string) bool { return booleanSet[typeName] }

// IsSortDirection reports whether value is a supported sort direction.
func IsSortDirection(value string) bool { return sortDirectionSet[value] }

// IsFieldType reports whether typeName is any allowed field type.
func IsFieldType(typeName string) bool { return fieldTypeSet[typeName] }

// IsOnDeleteValue reports whether value is an allowed on_delete behavior.
func IsOnDeleteValue(value string) bool { return onDeleteSet[value] }

// IsFeature reports whether name is an allowed entity feature.
func IsFeature(name string) bool { return featureSet[name] }

// IsIndexType reports whether value is an allowed index type.
func IsIndexType(value string) bool { return indexTypeSet[value] }

// IsCacheProvider reports whether value is an allowed cache provider.
func IsCacheProvider(value string) bool { return cacheProviderSet[value] }

// IsMultiTenancyMode reports whether value is an allowed multi-tenancy mode.
func IsMultiTenancyMode(value string) bool { return multiTenancyModeSet[value] }

// IsRateLimitPolicy reports whether value is an allowed rate-limit policy.
func IsRateLimitPolicy(value string) bool { return rateLimitPolicySet[value] }

// IsPermissionKey reports whether value is an allowed permission operation.
func IsPermissionKey(value string) bool { return permissionKeySet[value] }

// IsDatabase reports whether value is a supported database.
func IsDatabase(value string) bool { return databaseSet[value] }

// IsAPIStyle reports whether value is a supported API style.
func IsAPIStyle(value string) bool { return apiStyleSet[value] }

// IsAuthType reports whether value is a supported auth type.
func IsAuthType(value string) bool { return authTypeSet[value] }

// IsAuthProvider reports whether value is a supported OAuth provider wire name.
func IsAuthProvider(value string) bool { return authProviderSet[value] }

// AuthProviderScheme returns the authentication scheme name for a provider
// wire name, or "" when the provider is unknown.
func AuthProviderScheme(value string) string { return AuthProviderSchemes[value] }

// IsEmailProvider reports whether value is a supported project.email provider.
func IsEmailProvider(value string) bool { return emailProviderSet[value] }

// IsDeployTarget reports whether value is a supported project.deploy.target.
func IsDeployTarget(value string) bool { return deployTargetSet[value] }

// IsAuthEnabled reports whether an auth type enables the auth flow. An unset
// type is disabled, matching the parser default ("none"), so hand-built
// schemas behave like parsed ones.
func IsAuthEnabled(value string) bool { return value != "" && value != AuthTypeNone }

// IsAddon reports whether value is a known infrastructure addon.
func IsAddon(value string) bool { return addonSet[value] }

// IsInfraQueue reports whether value is a supported queue backend.
func IsInfraQueue(value string) bool { return infraQueueSet[value] }

// IsInfraCacheStore reports whether value is a supported cache store.
func IsInfraCacheStore(value string) bool { return infraCacheStoreSet[value] }

// IsInfraSecretStore reports whether value is a supported secret store.
func IsInfraSecretStore(value string) bool { return infraSecretStoreSet[value] }

// IsInfraStore reports whether value is a supported object store.
func IsInfraStore(value string) bool { return infraStoreSet[value] }

// IsStringValidationModifier reports whether mod applies to string fields.
func IsStringValidationModifier(mod string) bool { return stringValidationModSet[mod] }

// IsValidationModifier reports whether mod may appear as a `mod:value`
// modifier, including bridge-provided extras. Validation rules and the lexer
// share this predicate so the accepted vocabulary cannot drift.
func IsValidationModifier(mod string, extra []string) bool {
	return IsStringValidationModifier(mod) || IsNumericValidationModifier(mod) || slices.Contains(extra, mod)
}

// IsStringOnlyValidationModifier reports whether mod is invalid on numeric fields.
func IsStringOnlyValidationModifier(mod string) bool { return stringOnlyValidationModSet[mod] }

// IsStringFlagValidationModifier reports whether mod is a bare string flag.
func IsStringFlagValidationModifier(mod string) bool { return stringFlagValidationModSet[mod] }

// IsNumericValidationModifier reports whether mod applies to numeric fields.
func IsNumericValidationModifier(mod string) bool { return numericValidationModSet[mod] }

// SliceToSet converts a slice to a set for constant-time membership checks.
func SliceToSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}

// IsArrayType reports whether dbType is a closed array declaration. An
// unclosed `array(int` is not an array — it fails closed everywhere.
func IsArrayType(dbType string) bool {
	return strings.HasPrefix(dbType, FieldTypeArray+"(") && strings.HasSuffix(strings.TrimSpace(dbType), ")")
}

// ParseArrayInner returns the element type of a closed array declaration, or
// dbType unchanged. An unclosed declaration is never silently repaired.
func ParseArrayInner(dbType string) string {
	if !IsArrayType(dbType) {
		return dbType
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(dbType), FieldTypeArray+"("), ")")
}

// SplitRespectingQuotes splits on commas that are outside quotes and outside
// square brackets. It is the single splitter for modifier clauses and array
// defaults, so a comma inside a quoted value cannot be read as a separator by
// one consumer and as data by another.
func SplitRespectingQuotes(s string) []string {
	// Most modifier clauses have neither quotes nor nested defaults. A single
	// Split allocates only the result slice and reuses the input backing array.
	if !strings.ContainsAny(s, "'\"[]") {
		return strings.Split(s, ",")
	}
	var out []string
	var cur strings.Builder
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			cur.WriteByte(c)
		case '[':
			depth++
			cur.WriteByte(c)
		case ']':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(c)
		case ',':
			if depth == 0 {
				out = append(out, cur.String())
				cur.Reset()
				continue
			}
			cur.WriteByte(c)
		default:
			cur.WriteByte(c)
		}
	}
	return append(out, cur.String())
}

// SplitArrayDefault splits an array literal into its elements. A scalar is
// returned as a single element; an unclosed literal fails closed as one element
// so the type checker can reject it. Shared by validation and seed generation
// so both paths parse a bracketed default the same way.
func SplitArrayDefault(defaultVal string) []string {
	if !strings.HasPrefix(defaultVal, "[") || !strings.HasSuffix(defaultVal, "]") {
		return []string{defaultVal}
	}
	inner := strings.TrimSpace(defaultVal[1 : len(defaultVal)-1])
	if inner == "" {
		return nil
	}
	parts := SplitRespectingQuotes(inner)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// IsSingleBackRelationField reports whether a single relation points from a
// target entity back to a source entity. The validator and the IR builder share
// this rule when pairing a `[many]` relation with the FK on its target.
func IsSingleBackRelationField(isRelation, isMany bool, targetName, sourceName string) bool {
	return isRelation && !isMany && targetName != "" && targetName == sourceName
}

// HasIDSuffix reports whether name ends with a supported FK suffix (Id or ID)
// and is long enough to strip it without losing the whole name. Lowercase "id"
// is not an FK format in this project: words such as fluid or squid keep it.
func HasIDSuffix(name string) bool {
	return len(name) > 2 && (strings.HasSuffix(name, "Id") || strings.HasSuffix(name, "ID"))
}

// FieldKindJSON is the value kind returned for json and jsonb columns. It is
// shared by the validator and seed generator so a rename cannot silently
// disconnect either consumer from FieldKind.
const FieldKindJSON = "json"

// FieldKindEnum is the value kind returned for non-primitive (user-declared)
// types.
const FieldKindEnum = "enum"

// FieldKind returns the language-agnostic value kind of a primitive type.
func FieldKind(dbType string) string {
	switch {
	case IsStringType(dbType):
		return "text"
	case dbType == FieldTypeInt:
		return "int"
	case dbType == FieldTypeBigint:
		return "bigint"
	case dbType == FieldTypeFloat:
		return "float"
	case dbType == FieldTypeDecimal:
		return "decimal"
	case IsBooleanType(dbType):
		return "bool"
	case dbType == FieldTypeDate:
		return "date"
	case dbType == FieldTypeDatetime:
		return "datetime"
	case dbType == FieldTypeUUID:
		return "uuid"
	case dbType == FieldTypeJSON || dbType == FieldTypeJSONB:
		return FieldKindJSON
	case !IsPrimitive(dbType):
		return FieldKindEnum
	default:
		// Defensive fallback for a future primitive added to specmeta without
		// a matching case above. TestFieldKindCoversEveryPrimitive makes that
		// omission visible instead of letting it pass silently as "text".
		return "text"
	}
}

// FindAuthEntity returns the first entity with email and password fields.
func FindAuthEntity(entityOrder []string, entityFields map[string][]string) string {
	for _, name := range entityOrder {
		if HasEmailAndPassword(entityFields[name]) {
			return name
		}
	}
	return ""
}

// HasEmailAndPassword reports whether the field list contains both auth fields.
func HasEmailAndPassword(fieldNames []string) bool {
	hasEmail, hasPassword := AuthFieldState(fieldNames)
	return hasEmail && hasPassword
}

// AuthFieldState reports whether the field list contains "email" and "password"
// (case-insensitive). Used to build helpful messages and to auto-detect auth entities.
func AuthFieldState(fieldNames []string) (hasEmail, hasPassword bool) {
	for _, f := range fieldNames {
		switch strings.ToLower(f) {
		case "email":
			hasEmail = true
		case "password":
			hasPassword = true
		}
	}
	return hasEmail, hasPassword
}

// BuildEntityFields maps each entity name to its field names in declaration order.
func BuildEntityFields(entityOrder []string, getFields func(name string) []string) map[string][]string {
	result := make(map[string][]string, len(entityOrder))
	for _, name := range entityOrder {
		result[name] = getFields(name)
	}
	return result
}

// IsPublicPermission reports whether the role is the "*" wildcard (public access).
func IsPublicPermission(role string) bool { return role == "*" }

// IsOwnershipToken reports whether the role is an "@..." ownership token (e.g. "@Owner").
func IsOwnershipToken(role string) bool { return strings.HasPrefix(role, "@") }

// IsReservedPermissionToken reports whether the role is a special token
// ("*" public wildcard or "@..." ownership token) that is not a declared role.
func IsReservedPermissionToken(role string) bool {
	return IsPublicPermission(role) || IsOwnershipToken(role)
}

// IsValidIdentifier reports whether s is a valid domain.yaml identifier. The
// rule is the one shared by entity, field, enum and role names: a non-empty
// ASCII string starting with a letter or underscore, followed by letters,
// digits or underscores. It is the single source of truth for this rule — the
// parser, lexer and validator must not re-derive it.
func IsValidIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if i == 0 {
			if !letter && c != '_' {
				return false
			}
			continue
		}
		if !letter && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// IsIdentifierRune reports whether r can appear inside an identifier in source
// text. It is intentionally wider than IsValidIdentifier: rename rewriting must
// recognise Unicode identifiers that domain.yaml itself does not allow.
func IsIdentifierRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}
