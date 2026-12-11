package ir

import (
	"slices"
	"strings"

	"github.com/DomainCraft/DomainCraft/pkg/textutil"
)

// Endpoint describes one HTTP endpoint in the standard REST contract that the
// core derives from the entity. The bridge renders the body of each endpoint
// from this map — the HTTP method, route, success status, possible error
// statuses and the authorization plan all come pre-computed, so a bridge only
// translates them into its own framework syntax.
type Endpoint struct {
	Method    string // GET | POST | PUT | PATCH | DELETE
	Path      string // route template relative to the API root (e.g. "api/orders/{id}")
	Operation string // list | get | create | update | patch | delete
	// HasBody is true for endpoints that accept a request body.
	HasBody bool
	// SuccessStatus is the primary success status (200/201/204).
	SuccessStatus int
	// ErrorStatuses are the possible non-success statuses, ascending.
	ErrorStatuses []int
	// Auth is the authorization plan, or nil when the entity declares no
	// permissions (the bridge then applies its "no permissions" default).
	Auth *PermissionPlan
	// Paginated is true for the collection (list) endpoint.
	Paginated bool
	// Concurrency is true when a 409 conflict is possible (optimistic locking).
	Concurrency bool
	// Anonymous is true for project-level endpoints that need no credentials
	// (auth login/register/setup). Entity endpoints always carry an Auth plan.
	Anonymous bool
	// CustomAuth is true when the endpoint's Auth plan comes from the
	// action's own declared roles rather than an entity CRUD plan; policy
	// names for such endpoints are per-action (see AuthPolicy).
	CustomAuth bool
}

// AuthPolicy returns the authorization policy name for the endpoint's operation
// (Read/Create/Update/Delete), matching the policy names a bridge registers for
// `[Authorize(Policy = ...)]`-style checks.
func (e Endpoint) AuthPolicy() string {
	if strings.HasPrefix(e.Operation, "action:") && e.CustomAuth {
		return "Action" + textutil.PascalCase(strings.TrimPrefix(e.Operation, "action:"))
	}
	if strings.HasPrefix(e.Operation, "action:") {
		return "Update"
	}
	switch e.Operation {
	case "list", "get":
		return "Read"
	case "create":
		return "Create"
	case "update", "patch":
		return "Update"
	case "delete":
		return "Delete"
	}
	return ""
}

// Endpoints returns the standard REST endpoint contract for the entity, in a
// stable order (list, get, create, update, patch, delete).
func (e Entity) Endpoints() []Endpoint {
	plural := e.NamePlural
	if plural == "" {
		plural = e.Name
	}
	base := "api/" + strings.ToLower(plural)

	common := []int{400, 401, 403, 429}
	getErrors := []int{401, 403, 404, 429}
	updateErrors := []int{400, 401, 403, 404, 429}
	if e.HasOptimisticLock() {
		updateErrors = append(updateErrors, 409)
		slices.Sort(updateErrors)
	}

	// The order of decls is the endpoint contract order; each row is one
	// standard REST operation. ErrorStatuses are cloned per endpoint so a
	// bridge mutating one route cannot corrupt its sibling.
	decls := []struct {
		method, operation, suffix, authOperation string
		hasBody, paginated, concurrent           bool
		success                                  int
		errors                                   []int
	}{
		{method: "GET", operation: "list", authOperation: "read", paginated: true, success: 200, errors: common},
		{method: "GET", operation: "get", suffix: "/{id}", authOperation: "read", success: 200, errors: getErrors},
		{method: "POST", operation: "create", authOperation: "create", hasBody: true, success: 201, errors: common},
		{method: "PUT", operation: "update", suffix: "/{id}", authOperation: "update", hasBody: true, concurrent: true, success: 200, errors: updateErrors},
		{method: "PATCH", operation: "patch", suffix: "/{id}", authOperation: "update", hasBody: true, concurrent: true, success: 200, errors: updateErrors},
		{method: "DELETE", operation: "delete", suffix: "/{id}", authOperation: "delete", success: 204, errors: getErrors},
	}

	eps := make([]Endpoint, 0, len(decls))
	for _, d := range decls {
		eps = append(eps, Endpoint{
			Method:        d.method,
			Path:          base + d.suffix,
			Operation:     d.operation,
			HasBody:       d.hasBody,
			SuccessStatus: d.success,
			ErrorStatuses: slices.Clone(d.errors),
			Auth:          e.PermissionPlan(d.authOperation),
			Paginated:     d.paginated,
			Concurrency:   d.concurrent && e.HasOptimisticLock(),
		})
	}

	// Custom actions ride the same contract: POST /{id}/actions/<name> by
	// default; the authorization plan comes from the action's declared
	// roles, falling back to the entity's update plan.
	for _, action := range e.Actions {
		plan := e.PermissionPlan("update")
		customAuth := false
		if len(action.Roles) > 0 {
			plan = &PermissionPlan{Operation: "update", Roles: slices.Clone(action.Roles)}
			customAuth = true
		}
		success := 200
		if action.Output == "void" {
			success = 204
		}
		eps = append(eps, Endpoint{
			Method:        action.Method,
			Path:          base + "/{id}/actions/" + action.Name,
			Operation:     "action:" + action.Name,
			HasBody:       len(action.Input) > 0,
			SuccessStatus: success,
			ErrorStatuses: []int{400, 401, 403, 404, 429},
			Auth:          plan,
			CustomAuth:    customAuth,
		})
	}
	return eps
}

// ProjectActionEndpoints returns the endpoint contract for top-level
// project actions (webhook receivers): anonymous POSTs under api/<path>.
func (p *Project) ProjectActionEndpoints() []Endpoint {
	var endpoints []Endpoint
	for _, action := range p.Actions {
		endpoints = append(endpoints, Endpoint{
			Method:        "POST",
			Path:          "api/" + action.Path,
			Operation:     "action:" + action.Name,
			HasBody:       true,
			SuccessStatus: 202,
			ErrorStatuses: []int{400, 401, 429},
			Anonymous:     true,
		})
	}
	return endpoints
}

// AuthEndpoints returns the project-level auth endpoint contract (login /
// register / me / setup, plus opt-in verify/forgot/reset) when authentication
// is enabled. It shares the same
// Endpoint shape as entity routes; auth endpoints carry no permission plan and
// mark their anonymous routes with Anonymous.
func (p *Project) AuthEndpoints() []Endpoint {
	if !p.HasAuth() {
		return nil
	}
	entity := p.Auth.Entity
	if entity == "" {
		return nil
	}
	// Lowercased like the route every shipped bridge registers
	// (api/<entity>): endpoint paths are the cross-bridge contract, and
	// routers are not uniformly case-insensitive.
	base := "api/" + strings.ToLower(entity)

	// Same shape as entity routes, but no permission plan: anonymous routes are
	// marked with Anonymous and /me stays authenticated.
	decls := []struct {
		enabled                  bool
		method, operation, route string
		hasBody, anonymous       bool
		success                  int
		errors                   []int
	}{
		{p.Auth.Endpoints.HasLogin, "POST", "login", "/login", true, true, 200, []int{400, 401, 429}},
		{p.Auth.Endpoints.HasRegister, "POST", "register", "/register", true, true, 201, []int{400, 409, 429}},
		{p.Auth.Endpoints.HasMe, "GET", "me", "/me", false, false, 200, []int{401, 404, 429}},
		{p.Auth.Endpoints.HasSetup, "POST", "setup", "/setup", true, true, 201, []int{400, 409, 429}},
		// Verify/reset are opt-in (see parser.AuthEndpoints): when enabled they
		// join the same contract, anonymous like register/setup. forgot always
		// answers 202 with the same body (anti-enumeration), the two token
		// endpoints answer 400 on invalid/expired tokens.
		{p.Auth.Endpoints.HasVerify, "POST", "verify", "/verify-email", true, true, 200, []int{400, 429}},
		{p.Auth.Endpoints.HasVerify, "POST", "resend", "/resend-verification", true, true, 202, []int{400, 429}},
		{p.Auth.Endpoints.HasReset, "POST", "forgot", "/forgot-password", true, true, 202, []int{400, 429}},
		{p.Auth.Endpoints.HasReset, "POST", "reset", "/reset-password", true, true, 200, []int{400, 429}},
		// Refresh/logout are opt-in (see parser.AuthEndpoints): refresh
		// rotates the token (the presented one is revoked on redeem) and
		// answers 401 on invalid/expired/revoked tokens; logout always
		// answers 204 (idempotent revoke).
		{p.Auth.Endpoints.HasRefresh, "POST", "refresh", "/refresh", true, true, 200, []int{400, 401, 429}},
		{p.Auth.Endpoints.HasRefresh, "POST", "logout", "/logout", true, true, 204, []int{400, 429}},
	}

	var endpoints []Endpoint
	for _, d := range decls {
		if !d.enabled {
			continue
		}
		endpoints = append(endpoints, Endpoint{
			Method:        d.method,
			Path:          base + d.route,
			Operation:     d.operation,
			HasBody:       d.hasBody,
			SuccessStatus: d.success,
			ErrorStatuses: slices.Clone(d.errors),
			Anonymous:     d.anonymous,
		})
	}
	return endpoints
}
