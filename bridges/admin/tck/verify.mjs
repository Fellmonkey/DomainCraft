#!/usr/bin/env node
// DomainCraft admin-alpine bridge — hermetic TCK (offline oracle).
//
// Hand-written against the contract, not generated from the templates.
// Reads ./generated (tck.sh generates bridges/admin from
// compliance-suite/kitchen-sink.yaml into tck/generated before running
// `npm run certify`) and fails fast on the first mismatch.
//
// Robust to extra entities in kitchen-sink: per-entity pages are checked as
// a required subset; extra generated pages are allowed.
// Stdlib only — no network, no secrets, no dependencies.
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const adminDir = join(here, "generated", "admin");

let checks = 0;
function fail(msg) {
  console.error(`\n✗ admin TCK FAILED (${checks} checks passed before): ${msg}`);
  process.exit(1);
}
function ok(cond, msg) {
  checks++;
  if (!cond) fail(msg);
  console.log(`✅ ${msg}`);
}
function readPage(name) {
  const p = join(adminDir, name);
  if (!existsSync(p)) {
    fail(`missing generated page admin/${name} — generate bridges/admin from kitchen-sink into ${join(here, "generated")} first (tck.sh node does this)`);
  }
  return readFileSync(p, "utf8");
}
// Opening tag of the form control bound to `form.<field>` (input/select/textarea).
function controlTag(html, page, field) {
  const m = html.match(new RegExp(`<(?:input|select|textarea)\\b[^>]*x-model="form\\.${field}"[^>]*>`));
  if (!m) fail(`${page}: no form control bound to form.${field}`);
  return m[0];
}
function optionValues(html, page, field) {
  const m = html.match(new RegExp(`<select\\b[^>]*x-model="form\\.${field}"[^>]*>([\\s\\S]*?)</select>`));
  if (!m) fail(`${page}: no <select> bound to form.${field}`);
  return [...m[1].matchAll(/<option[^>]*\bvalue="([^"]*)"/g)]
    .map((x) => x[1])
    .filter((v) => v !== "");
}
// Admin emits enum member names (CreditCard, PENDING); the wire values are
// their snake_case forms (credit_card, pending). Compare normalised sets so
// the check stays about completeness/order of members, not casing.
function toWire(v) {
  return v
    .replace(/([a-z0-9])([A-Z])/g, "$1_$2")
    .replace(/([A-Z]+)([A-Z][a-z])/g, "$1_$2")
    .toLowerCase();
}
function sameSet(a, b) {
  return a.length === b.length && [...a].sort().join(",") === [...b].sort().join(",");
}

// --- 1. Project pages (login/register only render when hasAuth) -------------
for (const page of ["index.html", "login.html", "register.html"]) {
  readPage(page);
  console.log(`✅ admin/${page} exists`);
  checks++;
}

// --- 2. Per-entity pages for the kitchen-sink entities (subset) -------------
// File names are `lower .Entity.NamePlural` (+ "-form" suffix), per bridge.yaml.
const entityPages = [
  "users", "roles", "categories", "products", "tags", "producttags",
  "orders", "orderitems", "reviews", "folders", "documents", "payments",
  "userprofiles", "eventlogs", "counters",
];
for (const plural of entityPages) {
  readPage(`${plural}.html`);
  readPage(`${plural}-form.html`);
  checks += 2;
  console.log(`✅ admin/${plural}.html + ${plural}-form.html exist`);
}
const index = readPage("index.html");
ok(index.includes('href="orders.html"'), "index.html links to orders.html");

// --- 3. Hidden / password fields must not leak into entity pages ------------
// User.password is [hidden]; Product/Document.internalNotes are [hidden].
// login.html/register.html legitimately contain a password input — excluded.
for (const page of ["users.html", "users-form.html"]) {
  const html = readPage(page);
  ok(!/password/i.test(html), `${page}: password field absent`);
  ok(!html.includes("form.password"), `${page}: no form.password binding`);
}
for (const plural of entityPages) {
  for (const suffix of ["", "-form"]) {
    const page = `${plural}${suffix}.html`;
    const html = readPage(page);
    ok(!html.includes("internalNotes"), `${page}: hidden internalNotes absent`);
  }
}

// --- 4. Enum selects carry every member (normalised to wire values) ---------
const paymentsForm = readPage("payments-form.html");
const methodValues = optionValues(paymentsForm, "payments-form.html", "method").map(toWire);
ok(
  sameSet(methodValues, ["credit_card", "debit_card", "pay_pal", "bank_transfer", "crypto"]),
  `payments-form.html: method enum values complete (got ${methodValues.join(",")})`,
);
const ordersForm = readPage("orders-form.html");
const orderStatus = optionValues(ordersForm, "orders-form.html", "status").map(toWire);
ok(
  sameSet(orderStatus, ["pending", "processing", "shipped", "delivered", "cancelled"]),
  `orders-form.html: status enum values complete (got ${orderStatus.join(",")})`,
);
const productsForm = readPage("products-form.html");
const productStatus = optionValues(productsForm, "products-form.html", "status").map(toWire);
ok(
  sameSet(productStatus, ["draft", "published", "archived"]),
  `products-form.html: status enum values complete (got ${productStatus.join(",")})`,
);

// --- 5. Relation fields render as <select> -----------------------------------
for (const [page, field] of [
  ["products-form.html", "categoryId"],
  ["products-form.html", "supplierId"],
  ["reviews-form.html", "productId"],
  ["reviews-form.html", "userId"],
  ["orders-form.html", "userId"],
  ["payments-form.html", "orderId"],
]) {
  const tag = controlTag(readPage(page), page, field);
  ok(tag.startsWith("<select"), `${page}: relation ${field} is a <select> (got ${tag.slice(0, 80)}...)`);
}

// --- 6. Validation attributes follow the model --------------------------------
function attrCheck(page, field, attrs) {
  const tag = controlTag(readPage(page), page, field);
  for (const attr of attrs) {
    ok(tag.includes(attr), `${page}: ${field} carries ${attr} (tag: ${tag})`);
  }
}
// Product.sku [required, regex], Product.title [required, min:5, max:200], Product.price [required, gte:0.01]
attrCheck("products-form.html", "sku", ["required", 'pattern="^[A-Z0-9-]{8,20}$"']);
attrCheck("products-form.html", "title", ["required", 'minlength="5"', 'maxlength="200"']);
attrCheck("products-form.html", "price", ["required", 'min="0.01"']);
// Role.slug [required, regex]
attrCheck("roles-form.html", "slug", ["required", 'pattern="^[a-z0-9-]+$"']);
// User.email [required, email], User.firstName [required, min:2, max:50]
attrCheck("users-form.html", "email", ['type="email"', "required"]);
attrCheck("users-form.html", "firstName", ["required", 'minlength="2"', 'maxlength="50"']);
// Review.rating [required, gte:1, lte:5]; Order.notes [optional, max:1000]
attrCheck("reviews-form.html", "rating", ["required", 'min="1"', 'max="5"']);
attrCheck("orders-form.html", "notes", ['maxlength="1000"']);

console.log(`\n${"=".repeat(60)}`);
console.log(`Checks: ${checks}  Failed: 0`);
console.log("✓ CERTIFIED — admin-alpine bridge honors the static contract");
