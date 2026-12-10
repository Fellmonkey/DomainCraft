package importer

import (
	"os"
	"strings"
	"testing"
)

func importShop(t *testing.T) *Result {
	t.Helper()
	data, err := os.ReadFile("testdata/shop.prisma")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ImportPrisma(string(data), "Shop")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestImportPrismaShop(t *testing.T) {
	res := importShop(t)
	y := res.YAML

	if res.EntityCount != 9 {
		t.Fatalf("EntityCount = %d, want 9", res.EntityCount)
	}
	if res.EnumCount != 2 {
		t.Fatalf("EnumCount = %d, want 2", res.EnumCount)
	}

	mustContain := []string{
		"database: postgresql",
		// Doc comments preserved as YAML comments.
		"# A product category",
		// uuid promotion via @db.Uuid + @default(uuid())
		"id: uuid [primary, default:uuid()]",
		// @db.VarChar -> max:
		"email: string [required, unique, max:255]",
		"sku: string [required, unique, max:64]",
		// enum default
		"role: enum(Role) [required, default:USER]",
		"status: enum(ProductStatus) [required, default:DRAFT]",
		// FK collapse: relation named after scalar, on_delete mapped
		"categoryId: relation(Category) [optional, on_delete:set_null]",
		"supplierId: relation(User) [required, on_delete:restrict]",
		// 1-1 via unique FK
		"userId: relation(User) [required, unique, on_delete:cascade]",
		// @db.Text
		"bio: text [required]",
		// implicit m-n: first-declared side only
		"tags: relation(Tag) [many]",
		// composite PK: synthetic id + unique index
		"fields: [orderId, productId]",
		"unique: true",
		// audit pair -> feature, fields dropped
		"features: [audit]",
		// @@index carried over
		"fields: [status, categoryId]",
		// Bytes -> text (warned)
		"payload: text [required]",
		// int literal default
		"stock: int [required, default:0]",
	}
	for _, want := range mustContain {
		if !strings.Contains(y, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, y)
		}
	}

	mustNotContain := []string{
		"posts: relation(Post)",   // User.posts is the inverse of Post author-less FK? (no FK side: Post has no author field) — see below
		"createdAt:",
		"updatedAt:",
		"children:",
		"parent: relation",
	}
	for _, notWant := range mustNotContain {
		if strings.Contains(y, notWant) {
			t.Errorf("output unexpectedly contains %q\n--- output ---\n%s", notWant, y)
		}
	}

	joined := strings.Join(res.Warnings, "\n")
	for _, wantWarn := range []string{
		"composite primary key",
		"legacy_entries",
		"Bytes",
		"precision",
	} {
		if !strings.Contains(joined, wantWarn) {
			t.Errorf("warnings missing %q; got:\n%s", wantWarn, joined)
		}
	}
}

func TestImportPrismaVirtualInverseDropped(t *testing.T) {
	res := importShop(t)
	// Category.products and Tag.posts are inverse sides derived by the IR.
	if strings.Contains(res.YAML, "products: relation") {
		t.Errorf("inverse virtual field products should be dropped:\n%s", res.YAML)
	}
	if strings.Contains(res.YAML, "posts: relation") {
		t.Errorf("second m-n side posts should be dropped:\n%s", res.YAML)
	}
}

func TestImportPrismaScalarTable(t *testing.T) {
	cases := []struct {
		prismaField string
		wantDef     string
	}{
		{`name String`, "string [required]"},
		{`nick String?`, "string [optional]"},
		{`score Int @default(5)`, "int [required, default:5]"},
		{`big BigInt`, "bigint [required]"},
		{`ratio Float`, "float [required]"},
		{`amount Decimal`, "decimal [required]"},
		{`active Boolean @default(true)`, "boolean [required, default:true]"},
		{`when DateTime @default(now())`, "datetime [required, default:now()]"},
		{`meta Json`, "jsonb [required]"},
		{`tags String[]`, "array(string) [required]"},
	}
	for _, c := range cases {
		text := "model T {\n  id Int @id\n  " + c.prismaField + "\n}\n"
		res, err := ImportPrisma(text, "T")
		if err != nil {
			t.Fatalf("%s: %v", c.prismaField, err)
		}
		fieldName := strings.Fields(c.prismaField)[0]
		want := fieldName + ": " + c.wantDef
		if !strings.Contains(res.YAML, want) {
			t.Errorf("%s: output missing %q\n%s", c.prismaField, want, res.YAML)
		}
	}
}

func TestImportPrismaSetNullOnRequiredCoerces(t *testing.T) {
	text := `
model A {
  id Int @id
}
model B {
  id Int @id
  aId Int
  a A @relation(fields: [aId], references: [id], onDelete: SetNull)
}
`
	res, err := ImportPrisma(text, "X")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.YAML, "aId: relation(A) [required, on_delete:restrict]") {
		t.Fatalf("expected coerced restrict, got:\n%s", res.YAML)
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "SetNull") {
		t.Fatalf("expected SetNull coercion warning, got:\n%s", joined)
	}
}

func TestImportPrismaErrors(t *testing.T) {
	for name, text := range map[string]string{
		"empty":        "",
		"no models":    "datasource db { provider = \"postgresql\" }\n",
		"unterminated": "model T {\n  id Int @id\n",
		"garbage":      "this is not prisma at all",
	} {
		if _, err := ImportPrisma(text, "X"); err == nil {
			t.Errorf("%s: expected error, got success", name)
		}
	}
}

func TestImportPrismaNoDatasourceDefaults(t *testing.T) {
	res, err := ImportPrisma("model T {\n  id Int @id\n}\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.YAML, "name: Imported") {
		t.Fatalf("expected default project name Imported:\n%s", res.YAML)
	}
	if strings.Contains(res.YAML, "database:") {
		t.Fatalf("no datasource should omit database line:\n%s", res.YAML)
	}
}
