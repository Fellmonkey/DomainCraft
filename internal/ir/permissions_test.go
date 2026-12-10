package ir

import "testing"

// OwnerFields is the single source of truth for @Owner SQL-pushdown
// columns: uuid FKs to the auth entity, the auth entity's own uuid PK,
// and the audit-log createdBy column — nothing else qualifies.
func TestOwnerFields(t *testing.T) {
	t.Parallel()
	project := &Project{
		Auth: &AuthConfig{Type: "jwt", Entity: "User"},
	}
	projectEntity := &Entity{
		Name: "Project",
		Fields: []Field{
			{Name: "id", DatabaseType: "uuid", IsPrimary: true},
			{Name: "ownerId", DatabaseType: "uuid", IsRelation: true, RelationTarget: "User"},
			{Name: "reviewerId", DatabaseType: "uuid", IsRelation: true, RelationTarget: "User"},
			{Name: "categoryId", DatabaseType: "uuid", IsRelation: true, RelationTarget: "Category"},
			{Name: "assignees", DatabaseType: "uuid", IsRelation: true, IsMany: true, RelationTarget: "User"},
			{Name: "createdBy", DatabaseType: "uuid"},
			{Name: "title", DatabaseType: "string"},
		},
	}
	got := project.OwnerFields(projectEntity)
	names := make([]string, 0, len(got))
	for _, f := range got {
		names = append(names, f.Name)
	}
	want := []string{"ownerId", "reviewerId", "createdBy"}
	if len(names) != len(want) {
		t.Fatalf("OwnerFields(Project) = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("OwnerFields(Project) = %v, want %v", names, want)
		}
	}

	authEntity := &Entity{
		Name: "User",
		Fields: []Field{
			{Name: "id", DatabaseType: "uuid", IsPrimary: true},
			{Name: "email", DatabaseType: "string"},
		},
	}
	got = project.OwnerFields(authEntity)
	if len(got) != 1 || got[0].Name != "id" {
		t.Fatalf("OwnerFields(User) = %v, want [id]", got)
	}

	noAuth := &Project{Auth: &AuthConfig{Type: "none", Entity: "User"}}
	if got := noAuth.OwnerFields(projectEntity); got != nil {
		t.Fatalf("OwnerFields with auth disabled = %v, want nil", got)
	}
}

// EventsList is the typed-event registry: CRUD events for event_sourced
// entities plus action emits, deduplicated by name, payload = PK + FKs.
func TestEventsList(t *testing.T) {
	t.Parallel()
	project := &Project{
		Entities: []Entity{
			{
				Name:     "Subscription",
				Features: map[string]bool{"event_sourced": true},
				Fields: []Field{
					{Name: "id", DatabaseType: "uuid", IsPrimary: true},
					{Name: "workspaceId", DatabaseType: "uuid", IsRelation: true, RelationTarget: "Workspace"},
					{Name: "plan", DatabaseType: "string"},
				},
				Actions: []Action{
					{Name: "cancel", Emits: []string{"SubscriptionCanceled"}},
					{Name: "renew", Emits: []string{"SubscriptionCanceled", "SubscriptionRenewed"}},
				},
			},
			{
				Name: "Project",
				Fields: []Field{
					{Name: "id", DatabaseType: "uuid", IsPrimary: true},
				},
			},
		},
	}
	events := project.EventsList()
	var names []string
	for _, e := range events {
		names = append(names, e.Name)
	}
	want := []string{"SubscriptionCreated", "SubscriptionUpdated", "SubscriptionDeleted", "SubscriptionCanceled", "SubscriptionRenewed"}
	if len(names) != len(want) {
		t.Fatalf("EventsList() = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("EventsList() = %v, want %v", names, want)
		}
	}
	if len(events[0].Fields) != 2 || events[0].Fields[0].Name != "id" || events[0].Fields[1].Name != "workspaceId" {
		t.Fatalf("SubscriptionCreated fields = %+v, want [id workspaceId]", events[0].Fields)
	}
	if !project.HasEvents() {
		t.Fatal("HasEvents() = false, want true")
	}
}
