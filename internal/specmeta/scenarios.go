package specmeta

// Scenario is one starter domain model. Templates live here (not in the
// CLI) so the same list ships to the GUI via goSpecmeta JSON and the
// Studio starter picker renders exactly what `domaincraft init` writes.
// The {{PROJECT_NAME}} placeholder is substituted by the caller.
type Scenario struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Template    string `json:"template"`
}

// Scenarios is the ordered starter list (shop, saas, crm, blog).
var Scenarios = []Scenario{
	{ID: "shop", Label: "shop", Description: "products, categories, orders and order items", Template: shopScenario},
	{ID: "saas", Label: "saas", Description: "users, workspaces, memberships, projects and subscriptions", Template: saaSScenario},
	{ID: "crm", Label: "crm", Description: "companies, contacts, deals and activities", Template: crmScenario},
	{ID: "blog", Label: "blog", Description: "posts, comments, tags and many-to-many relations", Template: blogScenario},
}

// FindScenario returns the starter template for id.
func FindScenario(id string) (Scenario, bool) {
	for _, s := range Scenarios {
		if s.ID == id {
			return s, true
		}
	}
	return Scenario{}, false
}

// The templates below are verbatim starter domain.yaml files.

const shopScenario = `project:
  name: '{{PROJECT_NAME}}'
  description: Starter e-commerce domain model
  version: 1.0.0

database: postgresql
api_style: rest

auth:
  type: jwt
  entity: User
  roles: [Admin, Customer]
  endpoints:
    login: true
    register: true
    me: true
    setup: true

enums:
  Role: [Admin, Customer]
  OrderStatus: [PENDING, PAID, SHIPPED, DELIVERED, CANCELLED]
  ProductStatus: [DRAFT, PUBLISHED, ARCHIVED]

entities:
  User:
    features: [audit]
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:100]
      role: enum(Role) [required, default:Customer]
    permissions:
      read: [Admin, "@Owner"]
      create: ["*"]
      update: ["@Owner", Admin]
      delete: [Admin]

  Category:
    fields:
      id: uuid [primary]
      name: string [required, unique]
      slug: string [required, unique]
    permissions:
      read: ["*"]
      create: [Admin]
      update: [Admin]
      delete: [Admin]

  Product:
    features: [audit, optimistic_lock]
    fields:
      id: uuid [primary]
      title: string [required, min:2, max:200]
      description: text [optional]
      price: decimal [required, gte:0]
      stock: int [required, default:0]
      status: enum(ProductStatus) [default:DRAFT]
      categoryId: relation(Category) [optional, on_delete:set_null]
    permissions:
      read: ["*"]
      create: [Admin]
      update: [Admin]
      delete: [Admin]

  Order:
    features: [audit]
    fields:
      id: uuid [primary]
      number: string [required, unique]
      total: decimal [required, gte:0]
      status: enum(OrderStatus) [default:PENDING]
      customerId: relation(User) [required, on_delete:restrict]
    permissions:
      read: [Admin, "@Owner"]
      create: [Customer, Admin]
      update: [Admin]
      delete: [Admin]

  OrderItem:
    fields:
      id: uuid [primary]
      quantity: int [required, gt:0]
      unitPrice: decimal [required, gte:0]
      orderId: relation(Order) [required, on_delete:cascade]
      productId: relation(Product) [required, on_delete:restrict]
    permissions:
      read: [Admin, "@Owner"]
      create: [Customer, Admin]
      update: [Admin]
      delete: [Admin]
`

const saaSScenario = `project:
  name: '{{PROJECT_NAME}}'
  description: Starter multi-tenant SaaS domain model
  version: 1.0.0

database: postgresql
api_style: rest

auth:
  type: jwt
  entity: User
  roles: [Admin, Owner, Member]
  endpoints:
    login: true
    register: true
    me: true
    setup: true

enums:
  Role: [Admin, Owner, Member]
  WorkspaceRole: [Owner, Admin, Member]
  ProjectStatus: [ACTIVE, ARCHIVED]
  Plan: [FREE, PRO, TEAM]

entities:
  User:
    features: [audit]
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:100]
      role: enum(Role) [required, default:Member]
    permissions:
      read: [Member, Admin]
      create: ["*"]
      update: ["@Owner", Admin]
      delete: [Admin]

  Workspace:
    features: [audit]
    fields:
      id: uuid [primary]
      name: string [required, min:2, max:100]
      slug: string [required, unique]
      ownerId: relation(User) [required, on_delete:restrict]
    permissions:
      read: [Member, Admin]
      create: ["*"]
      update: ["@Owner", Admin]
      delete: [Admin]

  Membership:
    fields:
      id: uuid [primary]
      role: enum(WorkspaceRole) [default:Member]
      workspaceId: relation(Workspace) [required, on_delete:cascade]
      userId: relation(User) [required, on_delete:cascade]
    permissions:
      read: [Member, Admin]
      create: [Owner, Admin]
      update: [Owner, Admin]
      delete: [Owner, Admin]

  Project:
    features: [audit, soft_delete]
    fields:
      id: uuid [primary]
      name: string [required, min:2, max:100]
      status: enum(ProjectStatus) [default:ACTIVE]
      workspaceId: relation(Workspace) [required, on_delete:cascade]
    permissions:
      read: [Member, Admin]
      create: [Member, Admin]
      update: [Member, Admin]
      delete: [Owner, Admin]

  Subscription:
    features: [audit]
    fields:
      id: uuid [primary]
      plan: enum(Plan) [default:FREE]
      seats: int [required, default:1, gte:1]
      workspaceId: relation(Workspace) [required, on_delete:cascade]
    permissions:
      read: [Owner, Admin]
      create: [Admin]
      update: [Admin]
      delete: [Admin]
`

const crmScenario = `project:
  name: '{{PROJECT_NAME}}'
  description: Starter CRM domain model
  version: 1.0.0

database: postgresql
api_style: rest

auth:
  type: jwt
  entity: User
  roles: [Admin, Manager, Viewer]
  endpoints:
    login: true
    register: true
    me: true
    setup: true

enums:
  Role: [Admin, Manager, Viewer]
  Industry: [SOFTWARE, FINANCE, RETAIL, HEALTHCARE, OTHER]
  DealStage: [NEW, QUALIFIED, PROPOSAL, WON, LOST]
  ActivityType: [CALL, EMAIL, MEETING, NOTE]

entities:
  User:
    features: [audit]
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:100]
      role: enum(Role) [required, default:Viewer]
    permissions:
      read: [Manager, Admin]
      create: ["*"]
      update: ["@Owner", Admin]
      delete: [Admin]

  Company:
    features: [audit]
    fields:
      id: uuid [primary]
      name: string [required, unique, min:2, max:200]
      industry: enum(Industry) [default:OTHER]
      website: string [optional, url]
      ownerId: relation(User) [required, on_delete:restrict]
    permissions:
      read: [Viewer, Manager, Admin]
      create: [Manager, Admin]
      update: [Manager, Admin]
      delete: [Admin]

  Contact:
    features: [audit, soft_delete]
    fields:
      id: uuid [primary]
      firstName: string [required, min:2, max:50]
      lastName: string [required, min:2, max:50]
      email: string [required, email]
      phone: string [optional]
      companyId: relation(Company) [optional, on_delete:set_null]
    permissions:
      read: [Viewer, Manager, Admin]
      create: [Manager, Admin]
      update: [Manager, Admin]
      delete: [Admin]

  Deal:
    features: [audit, optimistic_lock]
    fields:
      id: uuid [primary]
      title: string [required, min:2, max:200]
      value: decimal [required, gte:0]
      stage: enum(DealStage) [default:NEW]
      companyId: relation(Company) [required, on_delete:cascade]
      ownerId: relation(User) [required, on_delete:restrict]
    permissions:
      read: [Viewer, Manager, Admin]
      create: [Manager, Admin]
      update: ["@Owner", Manager, Admin]
      delete: [Admin]

  Activity:
    fields:
      id: uuid [primary]
      type: enum(ActivityType) [required]
      notes: text [optional]
      occurredAt: datetime [required]
      contactId: relation(Contact) [required, on_delete:cascade]
    permissions:
      read: [Viewer, Manager, Admin]
      create: [Manager, Admin]
      update: [Manager, Admin]
      delete: [Admin]
`

const blogScenario = `project:
  name: '{{PROJECT_NAME}}'
  description: Starter publishing domain model
  version: 1.0.0

database: postgresql
api_style: rest

auth:
  type: jwt
  entity: User
  roles: [Admin, Author, Reader]
  endpoints:
    login: true
    register: true
    me: true
    setup: true

enums:
  Role: [Admin, Author, Reader]
  PostStatus: [DRAFT, REVIEW, PUBLISHED, ARCHIVED]

entities:
  User:
    features: [audit]
    fields:
      id: uuid [primary]
      email: string [required, unique, email]
      password: string [required, hidden]
      name: string [required, max:100]
      role: enum(Role) [required, default:Reader]
    permissions:
      read: ["*"]
      create: ["*"]
      update: ["@Owner", Admin]
      delete: [Admin]

  Post:
    features: [audit, soft_delete]
    fields:
      id: uuid [primary]
      title: string [required, min:2, max:200]
      slug: string [required, unique]
      body: text [required]
      status: enum(PostStatus) [default:DRAFT]
      publishedAt: datetime [optional]
      authorId: relation(User) [required, on_delete:restrict]
      tags: relation(Tag) [many]
    permissions:
      read: ["*"]
      create: [Author, Admin]
      update: ["@Owner", Admin]
      delete: ["@Owner", Admin]

  Comment:
    features: [audit]
    fields:
      id: uuid [primary]
      body: text [required, min:2]
      authorId: relation(User) [required, on_delete:cascade]
      postId: relation(Post) [required, on_delete:cascade]
    permissions:
      read: ["*"]
      create: [Reader, Author, Admin]
      update: ["@Owner", Admin]
      delete: ["@Owner", Admin]

  Tag:
    fields:
      id: uuid [primary]
      name: string [required, unique, min:2, max:50]
      slug: string [required, unique]
    permissions:
      read: ["*"]
      create: [Admin]
      update: [Admin]
      delete: [Admin]
`
