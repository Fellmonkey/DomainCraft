#!/usr/bin/env node
// DomainCraft Appwrite bridge — OFFLINE static certification oracle.
//
// Static half of the mapping contract, ported from the live round-trip
// oracle in tck/verify.js (~60% of its checks): the same expectations, but
// asserted against the generated appwrite.config.json instead of a live
// Appwrite project. No network, no secrets, no CLI — fs + JSON only.
//
// Reads ./generated/appwrite.config.json (tck.sh generates bridges/appwrite
// from compliance-suite/kitchen-sink.yaml into tck/generated first).
// The Live checks that cannot be expressed offline (push idempotency,
// server-side seed rows, project settings push, rename round-trip data
// preservation) stay in verify.js — see that file.
//
// Table set below is the exact set generated from the kitchen-sink model
// as of this writing (17 tables; the auth entity User is not a table).
// If kitchen-sink gains/loses an entity, update TABLES/OWNER_TABLES here.
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const genDir = join(here, "generated");
const configPath = join(genDir, "appwrite.config.json");

let checks = 0;
let failures = 0;
function check(name, okCond, detail = "") {
  checks++;
  console.log(`${okCond ? "✅" : "❌"} ${name}${okCond ? "" : " — " + detail}`);
  if (!okCond) failures++;
}
function section(name) {
  console.log(`\n── ${name} ──`);
}

if (!existsSync(configPath)) {
  console.error(`✗ ${configPath} not found — generate bridges/appwrite from kitchen-sink into tck/generated first (tck.sh node does this)`);
  process.exit(1);
}
const cfg = JSON.parse(readFileSync(configPath, "utf8"));
const tables = cfg.tables || [];
const byName = Object.fromEntries(tables.map((t) => [t.name, t]));
const colOf = (table, key) => (byName[table]?.columns || []).find((c) => c.key === key);

// Expectations — kitchen-sink as generated today (subset checks where the
// model may grow, exact set for the table list itself).
const TABLES = [
  "Categories", "Counters", "Roles", "Tags", "EventLogs", "Folders", "Documents",
  "Orders", "Payments", "Products", "OrderItems", "ProductTags", "Reviews", "UserProfiles",
  "Workspaces", "Memberships", "ScopedProjects",
];
const TABLE_IDS = {
  Categories: "categories", Counters: "counters", Roles: "roles", Tags: "tags",
  EventLogs: "event-logs", Folders: "folders", Documents: "documents", Orders: "orders",
  Payments: "payments", Products: "products", OrderItems: "order-items",
  ProductTags: "product-tags", Reviews: "reviews", UserProfiles: "user-profiles",
  Workspaces: "workspaces", Memberships: "memberships", ScopedProjects: "scoped-projects",
};
// @Owner entities → rowSecurity + create-only $permissions (plan §5).
const OWNER_TABLES = ["Orders", "OrderItems", "Reviews", "Documents", "Folders", "UserProfiles", "ScopedProjects"];
// Non-auth relations → relationship columns pinned to the target $id (plan §6).
const RELATIONSHIPS = {
  Products: { categoryId: "categories", tags: "tags" },
  OrderItems: { orderId: "orders", productId: "products" },
  ProductTags: { productId: "products", tagId: "tags" },
  Reviews: { productId: "products" },
  Documents: { folderId: "folders" },
  Payments: { orderId: "orders" },
  Memberships: { workspaceId: "workspaces" },
  ScopedProjects: { workspaceId: "workspaces" },
};
// Auth-entity links (User) and self-references → varchar(36) ids, no relatedTable.
const AUTH_LINKS = {
  Categories: ["parentId"], Products: ["supplierId"], Orders: ["userId"],
  Reviews: ["userId"], Documents: ["authorId"], Folders: ["parentId", "ownerId"],
  UserProfiles: ["userId"], EventLogs: ["userId"], Memberships: ["userId"],
};
const ROLE_TEAMS = ["role-admin", "role-manager", "role-editor", "role-user", "role-viewer"];

// Parse 'create("team:role-admin")' → { create: ["team:role-admin"], ... } (from verify.js)
function parsePerms(perms) {
  const ops = {};
  for (const p of perms || []) {
    const m = String(p).match(/^(create|read|update|delete)\("?(.*?)"?\)$/);
    if (m) (ops[m[1]] = ops[m[1]] || []).push(m[2]);
  }
  return ops;
}

section("1. Tables & ids");
const names = tables.map((t) => t.name).sort();
check(`table count is ${TABLES.length} (got ${tables.length})`, tables.length === TABLES.length, names.join(", "));
const missing = TABLES.filter((n) => !names.includes(n));
check("all kitchen tables present", missing.length === 0, "missing: " + missing.join(", "));
const extra = names.filter((n) => !TABLES.includes(n));
check("no unexpected tables", extra.length === 0, "extra: " + extra.join(", "));
check("auth entity User is not a table", !byName.Users, "found a Users table");
check("tablesDB has main", (cfg.tablesDB || []).some((d) => d.$id === "main"), JSON.stringify(cfg.tablesDB));
for (const [name, id] of Object.entries(TABLE_IDS)) {
  const t = byName[name];
  check(`${name}: $id is ${id}`, !!t && t.$id === id, `got ${t?.$id}`);
  check(`${name}: databaseId is main`, !!t && t.databaseId === "main", `got ${t?.databaseId}`);
}

section("2. rowSecurity & $permissions");
for (const t of tables) {
  const isOwner = OWNER_TABLES.includes(t.name);
  check(`rowSecurity ${t.name} (${isOwner})`, t.rowSecurity === isOwner, `got ${t.rowSecurity}, want ${isOwner}`);
}
for (const t of tables) {
  const perms = t.$permissions || [];
  const ops = parsePerms(perms);
  const all = Object.values(ops).flat();
  const badForm = all.filter((g) => g !== "any" && g !== "users" && !g.startsWith("team:role-"));
  check(`$permissions ${t.name}: forms valid`, badForm.length === 0, JSON.stringify(perms));
  if (OWNER_TABLES.includes(t.name)) {
    check(`$permissions ${t.name}: create-only (owner)`,
      !!ops.create?.length && !ops.read && !ops.update && !ops.delete, JSON.stringify(perms));
  } else {
    check(`$permissions ${t.name}: all 4 ops mapped`,
      !!ops.create && !!ops.read && !!ops.update && !!ops.delete, JSON.stringify(perms));
  }
}

section("3. Columns");
const featureCols = ["createdAt", "updatedAt", "deletedAt", "version", "createdBy", "updatedBy"];
for (const t of tables) {
  const cols = (t.columns || []).filter((c) => !c.key.startsWith("$"));
  if (t.name === "Counters") {
    // Non-uuid PK → real integer column (plan §4), covered by a unique index.
    const id = cols.find((c) => c.key === "id");
    check("Counters: integer PK column id required", !!id && id.type === "integer" && id.required === true,
      JSON.stringify(id || {}));
    check("Counters: unique index on id",
      (t.indexes || []).some((i) => i.type === "unique" && (i.columns || []).includes("id")),
      JSON.stringify(t.indexes || []));
  } else {
    check(`${t.name}: no uuid-PK column`, !cols.some((c) => c.key === "id"), cols.map((c) => c.key).join(","));
  }
  for (const [key, related] of Object.entries(RELATIONSHIPS[t.name] || {})) {
    const c = colOf(t.name, key);
    check(`${t.name}.${key} is relationship -> ${related}`,
      !!c && c.type === "relationship" && c.relatedTable === related, JSON.stringify(c || {}).slice(0, 160));
  }
  for (const key of AUTH_LINKS[t.name] || []) {
    const c = colOf(t.name, key);
    check(`${t.name}.${key} is varchar(36)`,
      !!c && c.type === "varchar" && c.size === 36 && !c.relatedTable, JSON.stringify(c || {}).slice(0, 160));
  }
  for (const c of cols.filter((x) => featureCols.includes(x.key))) {
    check(`${t.name}.${c.key} nullable (feature column)`, c.required === false, JSON.stringify(c).slice(0, 120));
  }
}

section("4. Typed columns (string formats & numeric bounds)");
// url validation → string column with format "url". (email/ipv4 formats do
// not occur in kitchen-sink tables: email lives on the auth entity User,
// which is not a table, and no field declares an ip type — so there is no
// email/ip column to assert in the config.)
const avatarUrl = colOf("UserProfiles", "avatarUrl");
check("UserProfiles.avatarUrl is string/url", !!avatarUrl && avatarUrl.type === "string" && avatarUrl.format === "url",
  JSON.stringify(avatarUrl || {}));
const rating = colOf("Reviews", "rating");
check("Reviews.rating integer min=1 max=5 required",
  !!rating && rating.type === "integer" && rating.min === 1 && rating.max === 5 && rating.required === true,
  JSON.stringify(rating || {}));
const stock = colOf("Products", "stock");
check("Products.stock integer min=0", !!stock && stock.type === "integer" && stock.min === 0, JSON.stringify(stock || {}));
const price = colOf("Products", "price");
check("Products.price double min=0.01 (gte)", !!price && price.type === "double" && price.min === 0.01, JSON.stringify(price || {}));
const total = colOf("Orders", "totalAmount");
check("Orders.totalAmount double min=0 required", !!total && total.type === "double" && total.min === 0 && total.required === true,
  JSON.stringify(total || {}));
check("Products.title varchar size 200 (max:200)", colOf("Products", "title")?.size === 200,
  JSON.stringify(colOf("Products", "title") || {}));
check("Products.sku varchar size 255 required", (() => { const c = colOf("Products", "sku"); return !!c && c.size === 255 && c.required === true; })(),
  JSON.stringify(colOf("Products", "sku") || {}));
const method = colOf("Payments", "method");
check("Payments.method enum elements complete",
  !!method && method.format === "enum" &&
  JSON.stringify(method.elements) === JSON.stringify(["CreditCard", "DebitCard", "PayPal", "BankTransfer", "Crypto"]),
  JSON.stringify(method || {}));
const orderStatus = colOf("Orders", "status");
check("Orders.status enum elements complete",
  !!orderStatus && orderStatus.format === "enum" &&
  JSON.stringify(orderStatus.elements) === JSON.stringify(["PENDING", "PROCESSING", "SHIPPED", "DELIVERED", "CANCELLED"]),
  JSON.stringify(orderStatus || {}));

section("5. Indexes");
for (const t of tables) {
  const forbidden = [...(t.name === "Counters" ? [] : ["id"]), ...Object.keys(RELATIONSHIPS[t.name] || {})];
  for (const i of t.indexes || []) {
    const bad = (i.columns || []).filter((c) => forbidden.includes(c));
    check(`${t.name} idx ${i.key}: no relation/uuid-PK columns`, bad.length === 0,
      `cols=${JSON.stringify(i.columns)} forbidden=${JSON.stringify(forbidden)}`);
  }
}
check("Products: unique index on sku",
  (byName.Products?.indexes || []).some((i) => i.type === "unique" && (i.columns || []).includes("sku")),
  JSON.stringify(byName.Products?.indexes || []));

section("6. Teams & settings");
const teamIds = (cfg.teams || []).map((t) => t.$id).sort();
check("role team ids", JSON.stringify(teamIds) === JSON.stringify([...ROLE_TEAMS].sort()),
  `${teamIds.join(",")} vs ${ROLE_TEAMS.join(",")}`);
check("email-password auth enabled in settings", cfg.settings?.auth?.methods?.["email-password"] === true,
  JSON.stringify(cfg.settings || {}));

section("7. Seed (static: deterministic row id present in seed.js)");
const seedPath = join(genDir, "scripts", "seed.js");
check("scripts/seed.js generated", existsSync(seedPath), `${seedPath} missing`);
if (existsSync(seedPath)) {
  const seed = readFileSync(seedPath, "utf8");
  check("seed targets products table", seed.includes('"products"'), seed.slice(0, 200));
  check("seed row id is the deterministic uuid PK",
    seed.includes("550e8400-e29b-41d4-a716-446655440000"), "seed rowId not found in seed.js");
  check("seed row carries sku PRD-ABC123", seed.includes("PRD-ABC123"), "seed sku not found in seed.js");
}
check("helpers/permissions.js generated (hasOwnerTokens)", existsSync(join(genDir, "helpers", "permissions.js")),
  "helpers/permissions.js missing");

console.log(`\n${"=".repeat(60)}`);
console.log(`Checks: ${checks}  Passed: ${checks - failures}  Failed: ${failures}`);
if (failures > 0) {
  console.log("✗ NOT CERTIFIED (static)");
  process.exit(1);
}
console.log("✓ CERTIFIED (static) — Appwrite bridge config honors the mapping contract");
