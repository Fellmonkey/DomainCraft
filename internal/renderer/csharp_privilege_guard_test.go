package renderer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DomainCraft/DomainCraft/internal/ir"
	"github.com/DomainCraft/DomainCraft/internal/parser"
)

// TestCsharpRestAuthEntityPrivilegeGuard is the regression check for the
// csharp-rest mass-assignment hole on the auth entity: a public create
// (User.create: ["*"]) copied role/emailConfirmed straight from the DTO, so
// an anonymous POST {role:"Admin", emailConfirmed:true} minted an Admin
// account bypassing /setup, and any owner could PUT/PATCH themselves into
// the Admin role. The controller must reset role to the model default and
// emailConfirmed to false on create for non-Admin callers, and snapshot +
// restore role/emailConfirmed (and isActive when the model declares it)
// around update/patch mapping. Non-auth entities stay byte-identical: no
// guard is emitted for them.
func TestCsharpRestAuthEntityPrivilegeGuard(t *testing.T) {
	renderCsharp := func(t *testing.T, schemaYAML string) map[string]string {
		t.Helper()
		schema, err := parser.ParseYAML([]byte(schemaYAML))
		if err != nil {
			t.Fatal(err)
		}
		project, err := ir.Build(schema)
		if err != nil {
			t.Fatal(err)
		}
		fsys := os.DirFS(filepath.Join("..", "..", "bridges"))
		r, err := NewFromFS(fsys, []string{"csharp/core", "csharp/domain", "csharp/persistence/efcore", "csharp/transport/rest"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		files, err := r.RenderMemory(project, nil)
		if err != nil {
			t.Fatal(err)
		}
		byPath := make(map[string]string, len(files))
		for _, f := range files {
			byPath[f.Path] = f.Content
		}
		return byPath
	}

	byPath := renderCsharp(t, `project:
  name: Shop
database: postgresql
enums:
  UserRole:
    - Admin
    - Member
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:255]
      role: enum(UserRole) [required, default:Member]
      emailConfirmed: boolean [required, default:false]
      isActive: boolean [required, default:true]
    permissions:
      read: ["@Owner", Admin]
      create: ["*"]
      update: ["@Owner", Admin]
      delete: [Admin]
  Product:
    fields:
      id: uuid [primary]
      name: string [required, max:255]
      role: enum(UserRole) [required, default:Member]
      emailConfirmed: boolean [required, default:false]
auth:
  type: jwt
  roles: [Admin, Member]
  entity: User
`)

	users, ok := byPath["src/WebApi/Controllers/UsersController.g.cs"]
	if !ok {
		t.Fatal("generated UsersController.g.cs is missing")
	}
	createAt := strings.Index(users, "public async Task<ActionResult<UserDto>> Create(")
	updateAt := strings.Index(users, "public async Task<ActionResult<UserDto>> Update(")
	patchAt := strings.Index(users, "public async Task<ActionResult<UserDto>> Patch(")
	deleteAt := strings.Index(users, "public async Task<IActionResult> Delete(")
	if createAt < 0 || updateAt < createAt || patchAt < updateAt || deleteAt < patchAt {
		t.Fatalf("UsersController handlers not found or out of order (create=%d update=%d patch=%d delete=%d)", createAt, updateAt, patchAt, deleteAt)
	}
	createSrc := users[createAt:updateAt]
	updateSrc := users[updateAt:patchAt]
	patchSrc := users[patchAt:deleteAt]

	adminCheck := `_permissionService.HasAnyRole(new[] { "Admin" })`
	for name, section := range map[string]string{"create": createSrc, "update": updateSrc, "patch": patchSrc} {
		if !strings.Contains(section, adminCheck) {
			t.Errorf("%s path is missing the Admin privilege check %q:\n%s", name, adminCheck, section)
		}
	}

	// Create: after mapping, non-Admin callers get the model default role
	// and an unconfirmed email (anonymous create is non-Admin by definition).
	if !strings.Contains(createSrc, "entity.Role = UserRole.Member;") {
		t.Errorf("create path does not reset role to the model default:\n%s", createSrc)
	}
	if !strings.Contains(createSrc, "entity.EmailConfirmed = false;") {
		t.Errorf("create path does not reset emailConfirmed to false:\n%s", createSrc)
	}
	if m, g := strings.Index(createSrc, "MapCreateRequestToEntity(request, entity)"), strings.Index(createSrc, adminCheck); m < 0 || g < m {
		t.Errorf("create guard must run after MapCreateRequestToEntity (map=%d guard=%d):\n%s", m, g, createSrc)
	}

	// Update: privileged fields are snapshotted before mapping and restored
	// after it for non-Admin callers.
	for _, want := range []string{
		"var savedRole = existingEntity.Role;",
		"var savedEmailConfirmed = existingEntity.EmailConfirmed;",
		"var savedIsActive = existingEntity.IsActive;",
		"existingEntity.Role = savedRole;",
		"existingEntity.EmailConfirmed = savedEmailConfirmed;",
		"existingEntity.IsActive = savedIsActive;",
	} {
		if !strings.Contains(updateSrc, want) {
			t.Errorf("update path is missing %q:\n%s", want, updateSrc)
		}
	}
	if s, m, r := strings.Index(updateSrc, "var savedRole = existingEntity.Role;"), strings.Index(updateSrc, "MapUpdateRequestToEntity(request, existingEntity)"), strings.Index(updateSrc, "existingEntity.Role = savedRole;"); !(0 <= s && s < m && m < r) {
		t.Errorf("update guard order must be snapshot(%d) < mapping(%d) < restore(%d):\n%s", s, m, r, updateSrc)
	}

	// Patch: same snapshot/restore around ApplyPatch (emailConfirmed is
	// patchable, so the restore is what closes that path).
	for _, want := range []string{
		"var savedRole = existingEntity.Role;",
		"var savedEmailConfirmed = existingEntity.EmailConfirmed;",
		"existingEntity.Role = savedRole;",
		"existingEntity.EmailConfirmed = savedEmailConfirmed;",
	} {
		if !strings.Contains(patchSrc, want) {
			t.Errorf("patch path is missing %q:\n%s", want, patchSrc)
		}
	}
	if s, a, r := strings.Index(patchSrc, "var savedEmailConfirmed = existingEntity.EmailConfirmed;"), strings.Index(patchSrc, "ApplyPatch(patch, existingEntity)"), strings.Index(patchSrc, "existingEntity.EmailConfirmed = savedEmailConfirmed;"); !(0 <= s && s < a && a < r) {
		t.Errorf("patch guard order must be snapshot(%d) < ApplyPatch(%d) < restore(%d):\n%s", s, a, r, patchSrc)
	}

	// Non-auth entities are untouched even when they declare same-named
	// fields: the guard is scoped to the auth entity only.
	products, ok := byPath["src/WebApi/Controllers/ProductsController.g.cs"]
	if !ok {
		t.Fatal("generated ProductsController.g.cs is missing")
	}
	for _, banned := range []string{"Privilege guard", "savedRole", "savedEmailConfirmed"} {
		if strings.Contains(products, banned) {
			t.Errorf("non-auth ProductsController must not contain the privilege guard (%q):\n%s", banned, products)
		}
	}

	// A model with no Admin role in auth.roles: no caller can be privileged
	// through CRUD, so the guard applies unconditionally (no Admin check is
	// emitted) and still resets the role to the model default on create.
	noAdmin := renderCsharp(t, `project:
  name: Shop
database: postgresql
enums:
  UserRole:
    - Member
    - Editor
entities:
  User:
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:255]
      role: enum(UserRole) [required, default:Member]
      emailConfirmed: boolean [required, default:false]
    permissions:
      read: ["@Owner"]
      create: ["*"]
      update: ["@Owner"]
      delete: ["@Owner"]
auth:
  type: jwt
  roles: [Member, Editor]
  entity: User
`)
	noAdminUsers, ok := noAdmin["src/WebApi/Controllers/UsersController.g.cs"]
	if !ok {
		t.Fatal("generated UsersController.g.cs (no-Admin model) is missing")
	}
	if strings.Contains(noAdminUsers, adminCheck) {
		t.Errorf("no-Admin model must not emit an Admin check (guard is unconditional):\n%s", noAdminUsers)
	}
	noAdminCreate := noAdminUsers[strings.Index(noAdminUsers, "public async Task<ActionResult<UserDto>> Create("):]
	if !strings.Contains(noAdminCreate, "entity.Role = UserRole.Member;") || !strings.Contains(noAdminCreate, "entity.EmailConfirmed = false;") {
		t.Errorf("no-Admin create path must still reset role/emailConfirmed:\n%s", noAdminCreate[:strings.Index(noAdminCreate, "public async Task<ActionResult<UserDto>> Update(")])
	}
	if !strings.Contains(noAdminUsers, "existingEntity.Role = savedRole;") {
		t.Errorf("no-Admin update path must still restore the saved role:\n%s", noAdminUsers)
	}
}
