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

// --- 7. BaaS console pages -----------------------------------------------------
// index.html is the Overview; auth/database/storage/jobs are project pages.
// Kitchen-sink facts used below: auth.providers [google, github], User.role
// exists but User.emailConfirmed/avatar do not, no file fields anywhere,
// project.jobs has dailyDigest (cron "0 3 * * *"), EventLog is event_sourced.
for (const page of ["auth.html", "database.html", "storage.html", "jobs.html"]) {
  readPage(page);
  console.log(`✅ admin/${page} exists`);
  checks++;
}
for (const href of ["auth.html", "database.html", "storage.html", "jobs.html"]) {
  ok(index.includes(`href="${href}"`), `index.html links to ${href}`);
}
const authPage = readPage("auth.html");
ok(authPage.includes(">google<"), "auth.html: google provider badge rendered");
ok(authPage.includes(">github<"), "auth.html: github provider badge rendered");
ok(authPage.includes("item.role"), "auth.html: role column bound to item.role");
ok(authPage.includes("'/users'"), "auth.html: users list fetched from the users endpoint");
ok(!authPage.includes("form.password"), "auth.html: no form.password binding");

const databasePage = readPage("database.html");
ok(databasePage.includes(">sku</td>"), "database.html: Product.sku in the schema table");
ok(databasePage.includes('href="products.html"'), "database.html: links to the products row browser");
ok(databasePage.includes("event_sourced"), "database.html: event_sourced feature badge rendered");

const storagePage = readPage("storage.html");
ok(storagePage.includes("/api/files/upload"), "storage.html: upload endpoint explained");
ok(storagePage.includes("No file fields declared"), "storage.html: kitchen-sink has no file fields (empty state)");

const jobsPage = readPage("jobs.html");
ok(jobsPage.includes("dailyDigest"), "jobs.html: dailyDigest job listed");
ok(jobsPage.includes("0 3 * * *"), "jobs.html: cron schedule rendered");
ok(jobsPage.includes("EventLogCreated"), "jobs.html: EventLog emitted events listed");
ok(jobsPage.includes("at least once"), "jobs.html: at-least-once delivery contract explained");

for (const page of ["index.html", "auth.html", "database.html", "storage.html", "jobs.html", "orders.html"]) {
  const html = readPage(page);
  ok(!/transition:\s*all/.test(html), `${page}: no transition: all`);
  ok(!html.includes("—"), `${page}: no em dash in shipped copy`);
}

// --- 8. dc- console chrome contract ---------------------------------------
// Cover headers, toolbar, pager and badge dot come from the page templates;
// topbar/cmdk come from helpers (agent A). Topbar/cmdk checks run last so a
// helpers lag cannot mask failures in the page-template checks above.
const ordersPage = readPage("orders.html");
ok(ordersPage.includes("dc-cover-title"), "orders.html: dc-cover-title present");
ok(ordersPage.includes("dc-toolbar"), "orders.html: dc-toolbar present");
ok(ordersPage.includes("dc-search"), "orders.html: dc-search present");
ok(ordersPage.includes("dc-fchip"), "orders.html: enum filter chips present");
ok(ordersPage.includes("dc-badge-dot"), "orders.html: enum badge carries dc-badge-dot");
ok(ordersPage.includes("dc-skel-row"), "orders.html: dc-skel-row skeletons present");
ok(ordersPage.includes("dc-pager"), "orders.html: dc-pager present");
ok(ordersPage.includes("dc-page-input"), "orders.html: dc-page-input present");
ok(ordersPage.includes('value="20"'), "orders.html: rows-per-page 20 offered");
ok(ordersPage.includes('value="50"'), "orders.html: rows-per-page 50 offered");
ok(ordersPage.includes('value="100"'), "orders.html: rows-per-page 100 offered");
ok(!ordersPage.includes("% scroll"), "orders.html: no scroll-arrow percentage readout");
ok(!ordersPage.includes("scroll-arrow"), "orders.html: no scroll-arrow block");
ok(!ordersPage.includes("z-label"), "orders.html: no kit z-label in row badges");

for (const page of ["auth.html", "database.html", "storage.html", "jobs.html"]) {
  const html = readPage(page);
  ok(html.includes("dc-cover-title"), `${page}: dc-cover-title present`);
}
ok(storagePage.includes("dc-toolbar"), "storage.html: dc-toolbar present");
ok(jobsPage.includes("at least once"), "jobs.html: delivery badge wording kept");

const productsFormPage = readPage("products-form.html");
ok(productsFormPage.includes("dc-cover-title"), "products-form.html: dc-cover-title present");
ok(productsFormPage.includes('href="products.html"'), "products-form.html: back link to products.html");

ok(index.includes("totalCount"), "index.html: totalCount typed counter");
ok(index.includes("typeof data.totalCount === 'number'"), "index.html: numeric totalCount guard");
ok(index.includes("typeof data.total === 'number'"), "index.html: numeric total guard");

for (const plural of entityPages) {
  for (const suffix of ["", "-form"]) {
    const page = `${plural}${suffix}.html`;
    const html = readPage(page);
    ok(!html.includes("—"), `${page}: no em dash in shipped copy`);
  }
}

for (const page of ["index.html", "auth.html", "database.html", "storage.html", "jobs.html", "orders.html"]) {
  const html = readPage(page);
  ok(html.includes("dc-topbar"), `${page}: dc-topbar present`);
  ok(html.includes("dc-cmdk"), `${page}: dc-cmdk present`);
}

// --- 9. Refresh without flicker, full-width table, FK badge links ------------
// Skeleton only before first load; repeat loads keep rows visible (dimmed,
// "Updating…" in the toolbar) and surface failures as a banner over the
// kept rows. The content column carries no max-width, the table no
// min-width:100%, and single FK cells link to the target page with
// ?focus=<id> (badge label from the generated RELATIONS map).
for (const [page, field, target, labelField] of [
  ["products.html", "categoryId", "categories", "name"],
  ["products.html", "supplierId", "users", "email"],
  ["orders.html", "userId", "users", "email"],
  ["reviews.html", "productId", "products", "title"],
  ["reviews.html", "userId", "users", "email"],
  ["categories.html", "parentId", "categories", "name"],
]) {
  const html = readPage(page);
  const re = new RegExp(`'${field}':\\s*\\{\\s*target:\\s*'${target}',\\s*labelField:\\s*'${labelField}'`);
  ok(re.test(html), `${page}: RELATIONS maps ${field} to ${target} (labelField ${labelField})`);
  ok(html.includes(`fkHref('${field}'`), `${page}: ${field} cell links via fkHref('${field}')`);
}
const paymentsPage = readPage("payments.html");
ok(
  /'orderId':\s*\{\s*target:\s*'orders',\s*labelField:\s*null\s*\}/.test(paymentsPage),
  "payments.html: RELATIONS maps orderId to orders with labelField null (no label field on Order)",
);
const usersPage = readPage("users.html");
ok(/RELATIONS:\s*\{/.test(usersPage), "users.html: RELATIONS map emitted (empty, no single FKs)");
for (const page of ["products.html", "orders.html", "reviews.html"]) {
  const html = readPage(page);
  ok(html.includes("hasLoaded"), `${page}: hasLoaded flag present`);
  ok(html.includes("loading && !hasLoaded"), `${page}: skeletons gated on primary load only`);
  ok(html.includes("Updating…"), `${page}: Updating indicator present`);
  ok(html.includes("opacity: 0.55"), `${page}: table dims to opacity 0.55 while updating`);
  ok(html.includes(".html?focus="), `${page}: FK href carries ?focus=`);
  ok(html.includes("get('focus')"), `${page}: focus param read on load`);
  ok(html.includes("focusedId"), `${page}: focused row state present`);
  ok(!/min-width:\s*100%/.test(html), `${page}: table carries no min-width:100%`);
  ok(/\.dc-table\s*\{[^}]*width:\s*100%/.test(html), `${page}: .dc-table width is 100%`);
}
const mainRule = index.match(/\.main-content \{([^}]*margin-left[^}]*)\}/);
ok(!!mainRule, "index.html: .main-content layout rule found");
ok(mainRule && !mainRule[1].includes("max-width"), ".main-content carries no max-width (full-width column)");
ok(mainRule && /flex:\s*1/.test(mainRule[1]), ".main-content flexes to the available width");

// --- 10. URL presets, FK picker, side-panel tabs, file preview, Duplicate ---
// Preset filters arrive as repeated ?filter=field:op:value (and ?search=) from
// Overview chart links. applyUrlPresets reads them at init before load(): an
// eq term on an enum field lands in `filters` (the chip state), every other
// term is kept verbatim in presetFilters and joined into buildFilter() with
// the chip terms, so several filter params combine as one comma-AND request.
const ordersList10 = readPage("orders.html");
ok(ordersList10.includes("params.getAll('filter')"), "orders.html: repeated filter params read via getAll('filter')");
ok(ordersList10.includes("params.get('search')"), "orders.html: search preset read via get('search')");
ok(ordersList10.includes("applyUrlPresets()"), "orders.html: applyUrlPresets runs at init");
ok(ordersList10.includes("this.presetFilters = []"), "orders.html: non-chip preset terms collected in presetFilters");
ok(ordersList10.includes("this.filters[chipField]"), "orders.html: enum eq preset lands in chip filter state");
ok(ordersList10.includes("parts.push(k + ':eq:' + v)"), "orders.html: chip terms joined as field:eq:value");
ok(ordersList10.includes("parts.push(term)"), "orders.html: preset terms appended to the filter request");

// FK picker: combobox in formField, backed by fkQuery/fkOptions/fkOpen state
// and fkSearch/fkPick/fkClear methods on both pages that render formFields
// (entity-form page and the entity-list create/edit modal).
for (const page of ["products.html", "products-form.html", "orders.html", "orders-form.html"]) {
  const html = readPage(page);
  ok(html.includes("fkQuery:"), `${page}: fkQuery state present`);
  ok(html.includes("fkOptions:"), `${page}: fkOptions state present`);
  ok(html.includes("fkOpen:"), `${page}: fkOpen state present`);
  ok(html.includes("async fkSearch(field)"), `${page}: fkSearch(field) method present`);
  ok(html.includes("fkPick(field"), `${page}: fkPick method present`);
  ok(html.includes("fkClear(field)"), `${page}: fkClear method present`);
  ok(html.includes("params.set('pageSize', '20')"), `${page}: fkSearch asks pageSize=20`);
  ok(html.includes("params.set('search', q)"), `${page}: fkSearch sends the search query`);
  ok(html.includes("@input.debounce.300ms=\"fkSearch("), `${page}: fkSearch debounced 300ms on input`);
  ok(html.includes("No results"), `${page}: picker empty state labelled`);
}
ok(productsFormPage.includes("Has a foreign key relation to Category"), "products-form.html: FK hint names the relation target");
ok(productsFormPage.includes(">Set NULL<"), "products-form.html: optional FK offers Set NULL clear");
ok(productsFormPage.includes("fkPick('categoryId'"), "products-form.html: categoryId option picks via fkPick");

// fkLabel fallback chain: labelField first, then name/title/email/slug from
// the cached target row (the whole row is cached, not just the label), then
// the short id.
for (const page of ["products.html", "orders.html"]) {
  const html = readPage(page);
  ok(html.includes("[labelField, 'name', 'title', 'email', 'slug']"), `${page}: rowLabel fallback chain covers name/title/email/slug`);
  ok(html.includes("map[String(rid)] = row;"), `${page}: relCache stores the whole target row`);
  ok(html.includes("rowLabel(cachedRow"), `${page}: fkLabel resolves through rowLabel`);
}

// Side panel: the view modal carries Details / Raw JSON / Relations tabs
// (.dc-tabs underline pattern, dc-side-* panel classes from helpers).
for (const page of ["orders.html", "products.html"]) {
  const html = readPage(page);
  ok(html.includes("dc-tabs dc-side-tabs"), `${page}: side tabs use the dc-tabs pattern`);
  ok(html.includes("dc-side-panel"), `${page}: side panel container class present`);
  ok(html.includes(">Details<"), `${page}: Details tab present`);
  ok(html.includes(">Raw JSON<"), `${page}: Raw JSON tab present`);
  ok(html.includes(">Relations<"), `${page}: Relations tab present`);
  ok(html.includes("JSON.stringify(viewItem, null, 2)"), `${page}: Raw JSON tab pretty-prints the row`);
  ok(html.includes("dc-side-json"), `${page}: Raw JSON pane uses dc-side-json`);
  ok(html.includes("viewTab === 'relations'"), `${page}: Relations tab gated on viewTab`);
}
ok(readPage("users.html").includes("inc.field + ':eq:' + id"), "users.html: incoming relations fetched with filter <fk>:eq:<id>");
ok(readPage("users.html").includes("'&pageSize=5'"), "users.html: incoming relations fetched with pageSize=5");
ok(readPage("orders.html").includes("INCOMING:"), "orders.html: INCOMING relations map emitted");
ok(ordersList10.includes("'orderitems:orderId'"), "orders.html: paired [many] items relation incoming via orderId");
ok(ordersList10.includes("'payments:orderId'"), "orders.html: paired [many] payments relation incoming via orderId");

// File preview in the view modal: download?key with the auth api, blob URL,
// then image/video/audio/file-card by content type (kitchen-sink declares no
// file fields, so this asserts the mechanism, not a rendered field).
for (const page of ["orders.html", "products-form.html", "products.html"]) {
  const html = readPage(page);
  ok(html.includes("FILE_FIELDS:") || html.includes("filePreviews:"), `${page}: file field state present`);
}
ok(ordersList10.includes("/files/download?key="), "orders.html: view file preview downloads via download?key=");
ok(ordersList10.includes("startsWith('image/')"), "orders.html: image preview branch by content type");
ok(ordersList10.includes("startsWith('video/')"), "orders.html: video preview branch by content type");
ok(ordersList10.includes("startsWith('audio/')"), "orders.html: audio preview branch by content type");
ok(ordersList10.includes("<video"), "orders.html: video element for video preview");
ok(ordersList10.includes("<audio"), "orders.html: audio element for audio preview");
ok(ordersList10.includes(":download="), "orders.html: generic file card carries a Download link");
ok(ordersList10.includes("URL.createObjectURL(file)"), "orders.html: modal uploadFile previews the picked image");
ok(productsFormPage.includes("URL.createObjectURL(file)"), "products-form.html: form uploadFile previews the picked image");
ok(ordersList10.includes("async uploadFile(field, event)"), "orders.html: entity-list modal has uploadFile (dropzone handler)");

// Format JSON: button in the json textarea branch, pretty print via
// formatJson, parse error surfaced in jsonErrors[field].
for (const page of ["orders.html", "orders-form.html", "users.html"]) {
  const html = readPage(page);
  ok(html.includes("formatJson(field)"), `${page}: formatJson(field) method present`);
  ok(html.includes(">Format<"), `${page}: Format button present`);
  ok(html.includes("jsonErrors[field] = e.message"), `${page}: JSON parse error stored in jsonErrors[field]`);
  ok(html.includes("JSON.stringify(JSON.parse(raw), null, 2)"), `${page}: formatJson pretty-prints with 2 spaces`);
}
ok(productsFormPage.includes("async uploadFile(field, event)"), "products-form.html: uploadFile(field, event) present");

// Duplicate: GET the row, strip id/createdAt/updatedAt/version, POST the
// payload (no id in the body), then open the new row in the edit modal.
ok(ordersList10.includes("async duplicate(item)"), "orders.html: duplicate(item) present");
ok(ordersList10.includes("duplicate(item)"), "orders.html: row Duplicate action wired");
ok(ordersList10.includes("delete payload.id"), "orders.html: duplicate payload drops id");
ok(ordersList10.includes("delete payload.createdAt"), "orders.html: duplicate payload drops createdAt");
ok(ordersList10.includes("delete payload.updatedAt"), "orders.html: duplicate payload drops updatedAt");
ok(ordersList10.includes("delete payload.version"), "orders.html: duplicate payload drops version");
ok(ordersList10.includes("title=\"Duplicate\""), "orders.html: Duplicate button labelled");

// --- 11. Overview v2: latency probe, activity chart, distributions, feed ---
ok(index.includes("dc-latency-samples"), "index.html: latency samples key dc-latency-samples");
ok(index.includes("localStorage.getItem('dc-latency-samples')"), "index.html: latency samples loaded from localStorage");
ok(index.includes("localStorage.setItem('dc-latency-samples'"), "index.html: latency samples persisted to localStorage");
ok(index.includes("Client-measured round trip to /health from this browser"), "index.html: latency caption names the client-measured source");
ok(index.includes("new window.ApexCharts"), "index.html: ApexCharts instantiated");
ok(index.includes("height: 72"), "index.html: latency sparkline height 72");
ok(index.includes("fmtDuration(check.duration)"), "index.html: health checks render duration");
ok(index.includes(">24h</button>") && index.includes(">30d</button>") && index.includes(">90d</button>"), "index.html: activity period chips 24h/30d/90d");
ok(index.includes("activityPeriod: '30d'"), "index.html: activity default period is 30d");
ok(index.includes("fetchAuditRows(def, 'createdAt', 200)"), "index.html: activity fetches newest 200 rows by createdAt");
ok(index.includes("fetchAuditRows(def, 'updatedAt', 10)"), "index.html: recent feed fetches newest 10 rows by updatedAt");
ok(index.includes("'?sort=-' + sortKey"), "index.html: audit fetches use sort=-<field>");
ok(index.includes("Created rows per bucket, aggregated in the browser from the newest 200 rows of each audit entity"), "index.html: activity caption states browser aggregation source");
ok(index.includes("stacked: true"), "index.html: activity chart is stacked");
ok(index.includes("slice(0, 8)"), "index.html: activity keeps top 8 series");
ok(index.includes("name: 'Other'"), "index.html: activity merges overflow series into Other");
ok(index.includes("' new rows'"), "index.html: activity header shows new rows total");
ok(index.includes("slice(0, 6)"), "index.html: distributions cap values at 6");
ok(index.includes("more values"), "index.html: distributions report extra values");
ok(index.includes("':eq:'"), "index.html: distributions filter with field:eq:wire");
ok(index.includes("'&pageSize=1'"), "index.html: distributions count with pageSize 1");
ok(index.includes("{ plural: 'users', label: 'Users', field: 'role'"), "index.html: distribution for users.role emitted");
ok(index.includes("{ plural: 'documents', label: 'Documents', field: 'status'"), "index.html: distribution for documents.status emitted");
ok(index.includes("{ plural: 'orders', label: 'Orders', field: 'status'"), "index.html: distribution for orders.status emitted");
ok((index.match(/fieldLabel: '/g) || []).length === 3, "index.html: exactly 3 distribution definitions emitted");
ok(index.includes("wire: 'pending'") && index.includes("wire: 'cancelled'"), "index.html: orders.status wire values emitted");
ok(index.includes("wire: 'admin'") && index.includes("wire: 'viewer'"), "index.html: users.role wire values emitted");
ok(!index.includes("{ plural: 'payments', label: 'Payments', field:"), "index.html: payments.method beyond first 3 distributions");
for (const p of ["categories", "roles", "tags", "users", "eventlogs", "folders", "payments", "products", "orderitems", "producttags", "userprofiles"]) {
  ok(index.includes(`{ plural: '${p}', label: '`), `index.html: audit entity ${p} in activity/recent source list`);
}
ok(!index.includes("{ plural: 'orders', label: 'Orders' }"), "index.html: audit_log-only orders excluded from audit sources");
ok(!index.includes("{ plural: 'documents', label: 'Documents' }"), "index.html: audit_log-only documents excluded from audit sources");
ok(!index.includes("{ plural: 'reviews', label: 'Reviews' }"), "index.html: audit_log-only reviews excluded from audit sources");
ok(index.includes("Intl.RelativeTimeFormat"), "index.html: recent feed formats relative time");
ok(index.includes(".html?focus="), "index.html: recent feed links carry ?focus=");
ok(index.includes("slice(0, 12)"), "index.html: recent feed keeps top 12");
ok(index.includes("dc-ov-feed-item-fresh"), "index.html: recent feed fresh highlight class present");
ok(index.includes("30000"), "index.html: 30 second polling present");
ok(index.includes("document.hidden"), "index.html: polling pauses while document hidden");
ok(index.includes("dc-ov-chart") && index.includes("dc-ov-bar-fill") && index.includes("dc-ov-feed-item"), "index.html: dc-ov- local classes present");
ok(!/transition:\s*width/.test(index), "index.html: no width transitions");

// --- 12. Sortable headers, contextual bulk bar, storage explorer, auth panel ---
// Sortable th: only IR SortableFields get a sort button (enums and relations
// stay plain). State is sortField/sortDir, load() sends sort=-field|field,
// and ?sort= presets are validated against SORTABLE_FIELDS in applyUrlPresets.
const orders12 = readPage("orders.html");
const products12 = readPage("products.html");
for (const [pageName, html] of [["orders.html", orders12], ["products.html", products12]]) {
  ok(html.includes("SORTABLE_FIELDS:"), `${pageName}: SORTABLE_FIELDS emitted from the IR`);
  ok(html.includes("sortField:"), `${pageName}: sortField state present`);
  ok(html.includes("sortDir:"), `${pageName}: sortDir state present`);
  ok(html.includes("toggleSort(field)"), `${pageName}: toggleSort(field) method present`);
  ok(html.includes("params.set('sort'"), `${pageName}: load() sends the sort param`);
  ok(html.includes("params.get('sort')"), `${pageName}: ?sort= preset read in applyUrlPresets`);
  ok(html.includes("dc-ent-sort"), `${pageName}: dc-ent-sort header button class present`);
  ok(html.includes(":aria-sort="), `${pageName}: th carries aria-sort`);
}
ok(products12.includes("toggleSort('price')"), "products.html: sortable price header is clickable");
ok(products12.includes("toggleSort('title')"), "products.html: sortable title header is clickable");
ok(!products12.includes("toggleSort('status')"), "products.html: enum status header is not sortable");
ok(!products12.includes("toggleSort('categoryId')"), "products.html: relation categoryId header is not sortable");
ok(orders12.includes("rotate(180deg)"), "orders.html: chevron rotates for ascending sort");
ok(orders12.includes("opacity: 0.4"), "orders.html: inactive chevron at 40% opacity");

// Contextual bulk bar: selection replaces search and chips in the toolbar
// left side with the count, Delete N rows and Clear selection.
ok(orders12.includes("selectedCount()"), "orders.html: selectedCount() helper present");
ok(orders12.includes("selectedCount() > 0"), "orders.html: bulk bar gated on selectedCount() > 0");
ok(orders12.includes("selectedCount() === 0"), "orders.html: search side hidden while rows are selected");
ok(orders12.includes("</span> rows"), "orders.html: Delete N rows label present");
ok(orders12.includes("Clear selection"), "orders.html: Clear selection action present");
ok(orders12.includes("clearSelection()"), "orders.html: clearSelection() method present");
ok(orders12.includes("@click=\"bulkDelete()\""), "orders.html: bulk bar Delete wired to bulkDelete()");

// Storage explorer: expanding a file field lazily lists objects from the
// first 100 rows (download?key blobs), the detail panel previews/downloads/
// deletes, and Open record links back with ?focus=<rowId>. Kitchen-sink has
// no file fields, so this asserts the mechanism in the unconditional script
// and hidden explorer markup.
const storage12 = readPage("storage.html");
ok(storage12.includes("toggleField("), "storage.html: file field rows expand via toggleField()");
ok(storage12.includes("expandedField"), "storage.html: expandedField state present");
ok(storage12.includes("'?pageSize=100'") || storage12.includes("?pageSize=100"), "storage.html: explorer fetches the first 100 rows");
ok(storage12.includes("first 100 rows"), "storage.html: first 100 rows caption present");
ok(storage12.includes("/files/download?key="), "storage.html: previews load via download?key=");
ok(storage12.includes("dc-stor-thumb"), "storage.html: 40px thumbnail class present");
ok(storage12.includes("Open record"), "storage.html: Open record link present");
ok(storage12.includes(".html?focus="), "storage.html: Open record carries ?focus=<rowId>");
ok(storage12.includes("Delete object"), "storage.html: Delete object action present");
ok(storage12.includes("/files?key="), "storage.html: Delete object calls /files?key=");
ok(storage12.includes("method: 'DELETE'"), "storage.html: Delete object uses DELETE");
ok(storage12.includes("Removing the object does not clear the field on the record"), "storage.html: delete caption present");

// Auth detail panel: row click opens the dc-auth drawer with Details /
// Raw JSON / Relations tabs, password reset posts to the auth route
// forgot-password endpoint (only generated when the domain enables reset).
const auth12 = readPage("auth.html");
ok(auth12.includes("dc-auth-drawer"), "auth.html: dc-auth-drawer panel present");
ok(auth12.includes("dc-auth-drawer-backdrop"), "auth.html: drawer backdrop present");
ok(auth12.includes("openDetail(item)"), "auth.html: user row click opens the panel");
ok(auth12.includes("closeDetail()"), "auth.html: panel close action present");
ok(auth12.includes("detailTab === 'details'"), "auth.html: Details tab gated on detailTab");
ok(auth12.includes("detailTab === 'relations'"), "auth.html: Relations tab gated on detailTab");
ok(auth12.includes(">Details<"), "auth.html: Details tab present");
ok(auth12.includes(">Raw JSON<"), "auth.html: Raw JSON tab present");
ok(auth12.includes(">Relations<"), "auth.html: Relations tab present");
ok(auth12.includes("detailDefs()"), "auth.html: detailDefs() field generation present");
ok(auth12.includes("JSON.stringify(detailItem, null, 2)"), "auth.html: Raw JSON pretty-prints the user");
ok(auth12.includes("INCOMING_AUTH:"), "auth.html: incoming relations map for the auth entity emitted");
ok(auth12.includes("'&pageSize=5'"), "auth.html: incoming relations fetched with pageSize=5");
ok(auth12.includes("/user/forgot-password"), "auth.html: password reset posts to /user/forgot-password");
ok(auth12.includes("sendPasswordReset"), "auth.html: sendPasswordReset action present");
ok(auth12.includes("Send password reset"), "auth.html: Send password reset button present");
ok(auth12.includes("Delete user"), "auth.html: Delete user action present in the panel");

// --- 13. API Explorer, Domain checks, Database v2, Getting started ---
// Kitchen-sink facts used below: 10 public permission operations (User/Role/
// Category/Product/Tag/ProductTag/Review/Folder/UserProfile read, EventLog
// create), 7 entities without the audit feature, no searchable fields on
// ProductTag and OrderItem, required string fields without validation on
// User (password), Order, Document, Payment, Workspace, Membership and
// ScopedProject, no file fields anywhere, User has no emailConfirmed field.
const api13 = readPage("api.html");
console.log("✅ admin/api.html exists");
checks++;
ok(api13.includes("dc-api-shell"), "api.html: dc-api-shell layout present");
ok(api13.includes("dc-api-entity-btn"), "api.html: entity selector buttons present");
ok(api13.includes("selectEntity('products')"), "api.html: entity click selects the entity");
ok(api13.includes("selected === 'products'"), "api.html: detail section gated on the selection");
for (const [method, tone] of [["GET", "b-success"], ["POST", "b-primary"], ["PUT", "b-warning"], ["DELETE", "b-danger"]]) {
  ok(api13.includes(`${tone} dc-api-method">${method}<`), `api.html: ${method} badge uses ${tone}`);
}
ok(api13.includes('curl -X GET "/api/products?'), "api.html: list curl example for products");
ok(api13.includes('curl -X POST "/api/products"'), "api.html: create curl example for products");
ok(api13.includes('curl -X PUT "/api/products/&lt;id&gt;"'), "api.html: update curl example carries the id placeholder");
ok(api13.includes('curl -X DELETE "/api/products/&lt;id&gt;"'), "api.html: delete curl example carries the id placeholder");
for (const param of ["search", "filter", "sort", "page", "pageSize", "include"]) {
  ok(api13.includes(`>${param}<`), `api.html: list parameter ${param} documented`);
}
ok(api13.includes('"sku": "string"'), "api.html: string field samples as string");
ok(api13.includes('"stock": 1'), "api.html: int field samples as 1");
ok(api13.includes('"status": "draft"'), "api.html: enum field samples as the first wire value");
ok(api13.includes('"categoryId": "&lt;categoryId&gt;"'), "api.html: relation field samples as a target id placeholder");
ok(api13.includes('"isActive": true'), "api.html: boolean field samples as true");
ok(api13.includes('"tenantId": "550e8400-e29b-41d4-a716-446655440000"'), "api.html: uuid field samples as a uuid");
ok(api13.includes('"dateOfBirth": "2026-01-15"'), "api.html: date field samples as an ISO date");
ok(api13.includes('"lastLoginAt": "2026-01-15T10:30:00Z"'), "api.html: datetime field samples as an ISO timestamp");
ok(api13.includes('"metadata": {}'), "api.html: json field samples as an empty object");
ok(api13.includes('"images": []'), "api.html: array field samples as an empty array");
ok(!api13.includes('"password":'), "api.html: credential field omitted from sample bodies");
ok(api13.includes("Required:"), "api.html: required fields marked in the sample note");
ok(api13.includes("(optional)"), "api.html: optional fields marked in the sample note");
ok(api13.includes("navigator.clipboard.writeText"), "api.html: copy uses navigator.clipboard");
ok(api13.includes("document.execCommand('copy')"), "api.html: copy falls back to a textarea");
ok(api13.includes(">Copy</button>"), "api.html: Copy button present");
ok(api13.includes('href="products.html"'), "api.html: row browser link for products");
ok((api13.match(/Alpine\.store\('auth'\)\.api\(/g) || []).length === 1, "api.html: page makes no live entity requests (only the helpers session load calls auth api)");
ok(!api13.includes("—"), "api.html: no em dash in shipped copy");
ok(!/transition:\s*all/.test(api13), "api.html: no transition: all");

const checks13 = readPage("checks.html");
console.log("✅ admin/checks.html exists");
checks++;
ok(checks13.includes("dc-checks-row"), "checks.html: dc-checks-row present");
ok(checks13.includes("dc-checks-dot warn"), "checks.html: warning severity dot present");
ok(checks13.includes("dc-checks-dot info"), "checks.html: info severity dot present");
ok(checks13.includes("Warnings"), "checks.html: Warnings stat chip label present");
ok(checks13.includes("warningsCount()"), "checks.html: warnings count method present");
ok(checks13.includes("infosCount()"), "checks.html: info count method present");
ok(checks13.includes("Checks run in the browser and from model facts at generation time; no database lints are implied."), "checks.html: caption states the check scope");
ok((checks13.match(/is public/g) || []).length === 10, "checks.html: 10 static public-permission warnings on kitchen-sink");
ok(checks13.includes("User: read is public"), "checks.html: User read public warning");
ok(checks13.includes("EventLog: create is public"), "checks.html: EventLog create public warning");
ok((checks13.match(/no audit timestamps/g) || []).length === 7, "checks.html: 7 no-audit info rows on kitchen-sink");
ok(checks13.includes("Order: no audit timestamps (activity views unavailable)"), "checks.html: Order no-audit info row");
ok(checks13.includes("Counter: no audit timestamps (activity views unavailable)"), "checks.html: Counter no-audit info row");
ok((checks13.match(/no searchable fields/g) || []).length === 2, "checks.html: 2 no-searchable-fields info rows on kitchen-sink");
ok(checks13.includes("ProductTag: no searchable fields"), "checks.html: ProductTag no-searchable info row");
ok(checks13.includes("OrderItem: no searchable fields"), "checks.html: OrderItem no-searchable info row");
ok((checks13.match(/without validation/g) || []).length === 7, "checks.html: 7 required-string-without-validation info rows on kitchen-sink");
ok(checks13.includes("Order: required string fields without validation:"), "checks.html: Order required-string info row");
ok(checks13.includes(">orderNumber</span>"), "checks.html: Order required-string row lists orderNumber");
ok(checks13.includes("staticWarnings: 10"), "checks.html: static warning count emitted as 10");
ok(checks13.includes("staticInfos: 16"), "checks.html: static info count emitted as 16");
ok(checks13.includes("?pageSize=1"), "checks.html: runtime empty checks fetch pageSize=1");
ok(checks13.includes("sort=-updatedAt"), "checks.html: runtime stale checks sort by -updatedAt");
ok(checks13.includes("90 * 86400000"), "checks.html: stale threshold is 90 days in milliseconds");
ok(checks13.includes("': no records'"), "checks.html: runtime empty row text built as no records");
ok(checks13.includes("not updated in over 90 days"), "checks.html: runtime stale row text present");
ok(checks13.includes(">No warnings<"), "checks.html: No warnings empty state present");
ok(checks13.includes("database.html#schema-user"), "checks.html: rows link to the schema anchor");
ok(!checks13.includes("—"), "checks.html: no em dash in shipped copy");

const db13 = readPage("database.html");
ok(db13.includes("localStorage.getItem('dc-db-view')"), "database.html: saved view read from localStorage dc-db-view");
ok(db13.includes("localStorage.setItem('dc-db-view'"), "database.html: view persisted to localStorage dc-db-view");
ok(db13.includes(">Grid<") && db13.includes(">Table<"), "database.html: Grid/Table view segment present");
ok(db13.includes("dc-db-grid"), "database.html: dc-db-grid class present");
ok(db13.includes("dc-db-card"), "database.html: entity grid cards present");
ok(db13.includes(">With records<"), "database.html: With records facet present");
ok(db13.includes(">Empty<"), "database.html: Empty facet present");
ok(db13.includes(">Has relations<"), "database.html: Has relations facet present");
ok(db13.includes(">Has enums<"), "database.html: Has enums facet present");
ok(db13.includes(">Has required fields<"), "database.html: Has required fields facet present");
ok(!db13.includes(">Has file fields<"), "database.html: Has file fields facet omitted (no file fields in kitchen-sink)");
ok(db13.includes("?pageSize=1"), "database.html: records counts fetched with pageSize=1");
ok(db13.includes("typeof data.totalCount === 'number'"), "database.html: numeric totalCount guard for counts");
ok(db13.includes("No records"), "database.html: No records subtitle present");
ok(db13.includes("rows, not bytes"), "database.html: records caption present");
ok(db13.includes(" relations</span>"), "database.html: relations count badge present");
ok(!db13.includes("has file field"), "database.html: file badge omitted (no file fields in kitchen-sink)");
ok(db13.includes(">View definition<"), "database.html: View definition action present");
ok(db13.includes("Copy definition"), "database.html: Copy definition action present");
ok(db13.includes("dc-db-def-panel"), "database.html: definition panel present");
ok(db13.includes("dc-side-json"), "database.html: definition JSON uses dc-side-json");
ok(db13.includes('"name": "Product"'), "database.html: definition JSON names Product");
ok(db13.includes('"table": "products"'), "database.html: definition JSON carries the table name");
ok(db13.includes('"column": "category_id"'), "database.html: definition JSON carries the FK column");
ok(db13.includes('"relation": "Category"'), "database.html: definition JSON carries the relation target");
ok(db13.includes('"enum": "ProductStatus"'), "database.html: definition JSON carries the enum type");
ok(db13.includes('"read": ["*"]'), "database.html: definition JSON carries Product public read permission");
const defBlocks = [...db13.matchAll(/<script type="application\/json" id="dc-def-[^"]+">([\s\S]*?)<\/script>/g)];
ok(defBlocks.length === 18, "database.html: 18 definition JSON blocks emitted");
let defsParse = true;
for (const b of defBlocks) {
  try { JSON.parse(b[1]); } catch(e) { defsParse = false; }
}
ok(defsParse, "database.html: every definition block parses as JSON");

ok(index.includes("dc-gs-card"), "index.html: getting-started widget class present");
ok(index.includes("dc-gs-step"), "index.html: getting-started step class present");
ok(index.includes("Getting started"), "index.html: Getting started widget heading present");
ok(index.includes("API reachable"), "index.html: API reachable step present");
ok(index.includes("Records exist"), "index.html: Records exist step present");
ok(!index.includes("First confirmed user"), "index.html: confirmed-user step omitted (no emailConfirmed in kitchen-sink)");
ok(!index.includes("File uploaded"), "index.html: file-uploaded step omitted (no file fields in kitchen-sink)");
ok(index.includes("gsStepsDef"), "index.html: getting-started step definitions present");
ok(index.includes("gsAllDone()"), "index.html: widget hides when all steps are done");
ok(index.includes("gsCurrentKey()"), "index.html: current step resolution present");
ok(index.includes("this.health != null"), "index.html: API reachable reuses the health probe state");
ok(index.includes("Object.values(this.counts).some"), "index.html: Records exist reuses the stat counts");
ok(index.includes("loadFileStep"), "index.html: file step loader present");
ok(index.includes("?pageSize=20"), "index.html: file step checks the first 20 rows");
ok(index.includes("dc-gs-step-current"), "index.html: current step styling present");
ok(index.includes("dc-gs-step-done"), "index.html: done step styling present");
ok(index.includes("Open Database"), "index.html: Records exist step links to Database");
ok(!/transition:\s*all/.test(index), "index.html: no transition: all (getting-started widget)");


// --- 14. Command palette v3: entity badges, lazy records, Recent items ---
ok(index.includes("dc-cmdk-section"), "index.html: dc-cmdk-section present");
ok(index.includes(">Recent<"), "index.html: palette Recent section header");
ok(index.includes(">Pages<"), "index.html: palette Pages section header");
ok(index.includes(">Entities<"), "index.html: palette Entities section header");
ok(index.indexOf(">Recent<") < index.indexOf(">Pages<") && index.indexOf(">Pages<") < index.indexOf(">Entities<"), "index.html: palette section order Recent, Pages, Entities");
ok(index.includes("dc-cmdk-badge") && index.includes("entityBadge(item)"), "index.html: entity badge rendered via entityBadge");
ok(index.includes("' fields \u2022 '") && index.includes("+ ' records'"), "index.html: badge format '<n> fields / <n> records'");
ok(/plural: 'products', fields: \d+/.test(index), "index.html: products entity carries fields count from IR");
ok(index.includes("'?pageSize=1'"), "index.html: lazy record counts fetch pageSize=1");
ok(index.includes("typeof d.totalCount === 'number'"), "index.html: numeric totalCount guard for record counts");
ok(index.includes("p.slice(0, 50)"), "index.html: plural path truncated to 50 chars");
ok(index.includes("dc-cmdk-path") && index.includes("pluralPath(item)"), "index.html: mono plural path rendered in entity rows");
ok(index.includes("loadRecordCounts()") && index.includes("openPalette()"), "index.html: records loaded lazily on palette open");
const cmdkOrders = readPage("orders.html");
ok(cmdkOrders.includes("localStorage.getItem('dc-recent')"), "orders.html: dc-recent read present");
ok(cmdkOrders.includes("localStorage.setItem('dc-recent'"), "orders.html: dc-recent written on entity pages");
ok(cmdkOrders.includes("window.location.pathname"), "orders.html: recent recorded from location.pathname");
ok(index.includes("list.slice(0, 8)"), "index.html: recent storage capped at 8");
ok(index.includes("list.slice(0, 5)"), "index.html: recent display capped at 5");
ok(index.includes("new Intl.RelativeTimeFormat"), "index.html: palette recent rows use Intl.RelativeTimeFormat");
ok(index.includes("ago(item.ts)") && index.includes("dc-cmdk-time"), "index.html: recent row shows relative time");
ok(index.includes("dc-cmdk-chip"), "index.html: entity/recent chip class present");
ok(index.includes(".dc-cmdk-item:hover"), "index.html: cmdk item hover rule present");
ok(!/transition:\s*all/.test(index), "index.html: no transition:all in palette upgrade");
ok((index.match(/<script[^>]*src="https:\/\/cdn\.jsdelivr\.net\/[^"]*"[^>]*integrity="sha384-[A-Za-z0-9+/=]+"[^>]*crossorigin="anonymous"/g) || []).length >= 6, "index.html: every jsDelivr script carries SRI + crossorigin");
ok(!index.includes('npm/apexcharts"') && index.includes("npm/apexcharts@"), "index.html: apexcharts pinned to an explicit version");
ok(index.includes('integrity="sha384-') && (index.match(/integrity="sha384-/g) || []).length === (index.match(/https:\/\/cdn\.jsdelivr\.net/g) || []).length, "index.html: all jsDelivr resources (css+js) carry integrity");
const ordersFlicker = readPage("orders.html");
ok(ordersFlicker.includes(".dc-fchip { transition: none; }"), "orders.html: filter chips switch without color transition (no flicker)");
ok(ordersFlicker.includes("visibility"), "orders.html: Updating hint reserves layout space via visibility");
const dbPage17 = readPage("database.html");
ok(dbPage17.includes(".dc-db-seg-btn { transition: none; }"), "database.html: segment buttons switch without color transition");

// --- 15. Inline cell edit, view drawer, Settings page, relation graph -------
// Inline edit: EDITABLE is emitted from the IR (scalar kinds only: text,
// number, checkbox, date, datetime-local). Primary, readonly, hidden, feature,
// relation, json, file, array and enum fields stay out, so enum cells keep
// the select in the edit form. Double-click opens the cell input, Enter or
// blur saves with PATCH, Esc cancels; the value is applied optimistically
// and rolled back with the shared alert pattern on failure.
function editableBlock(html) {
  const m = html.match(/EDITABLE:\s*\{([\s\S]*?)\n\s*\},/);
  return m ? m[1] : "";
}
const products15 = readPage("products.html");
const orders15 = readPage("orders.html");
const users15 = readPage("users.html");
const reviews15 = readPage("reviews.html");
const productsEditable = editableBlock(products15);
ok(productsEditable !== "", "products.html: EDITABLE map emitted from the IR");
ok(productsEditable.includes("'title': { kind: 'text' }"), "products.html: title editable as text");
ok(productsEditable.includes("'price': { kind: 'number' }"), "products.html: price editable as number");
ok(productsEditable.includes("'stock': { kind: 'number' }"), "products.html: stock editable as number");
ok(!productsEditable.includes("'status':"), "products.html: enum status stays out of EDITABLE");
ok(!productsEditable.includes("'categoryId':"), "products.html: relation categoryId stays out of EDITABLE");
ok(!productsEditable.includes("'images':"), "products.html: array images stay out of EDITABLE");
ok(!productsEditable.includes("'id':"), "products.html: primary id stays out of EDITABLE");
const usersEditable = editableBlock(users15);
ok(usersEditable.includes("'isActive': { kind: 'checkbox' }"), "users.html: isActive editable as checkbox");
ok(usersEditable.includes("'dateOfBirth': { kind: 'date' }"), "users.html: dateOfBirth editable as date");
ok(usersEditable.includes("'lastLoginAt': { kind: 'datetime-local' }"), "users.html: lastLoginAt editable as datetime-local");
ok(usersEditable.includes("'loginCount': { kind: 'number' }"), "users.html: bigint loginCount editable as number");
ok(!usersEditable.includes("'role':"), "users.html: enum role stays out of EDITABLE");
ok(!usersEditable.includes("'metadata':"), "users.html: jsonb metadata stays out of EDITABLE");
ok(!usersEditable.includes("'tenantId':"), "users.html: uuid tenantId stays out of EDITABLE");
const reviewsEditable = editableBlock(reviews15);
ok(reviewsEditable.includes("'isVerifiedPurchase': { kind: 'checkbox' }"), "reviews.html: isVerifiedPurchase editable as checkbox");
ok(!reviewsEditable.includes("'sentiment':"), "reviews.html: readonly sentiment stays out of EDITABLE");
ok(!editableBlock(orders15).includes("'shippingAddress':"), "orders.html: json shippingAddress stays out of EDITABLE");
ok(products15.includes('@dblclick="startCellEdit(item, \'title\', $event)"'), "products.html: title cell opens inline edit on double-click");
ok(users15.includes('type="checkbox" class="dc-ent2-cell-input dc-ent2-cell-check"'), "users.html: boolean cells edit with a checkbox input");
ok(users15.includes('@change="editingValue = $event.target.checked; saveCellEdit(item, \'isActive\')"'), "users.html: checkbox change saves the cell");
ok(orders15.includes('@keydown.enter.prevent="saveCellEdit(item, \'orderNumber\')"'), "orders.html: Enter saves the cell edit");
ok(orders15.includes('@keydown.escape.prevent="cancelCellEdit()"'), "orders.html: Esc cancels the cell edit");
ok(orders15.includes('@blur="saveCellEdit(item, \'orderNumber\')"'), "orders.html: blur saves the cell edit");
ok(orders15.includes("editingCell: null"), "orders.html: editingCell state present");
ok(orders15.includes("startCellEdit(item, field, ev)"), "orders.html: startCellEdit method present");
ok(orders15.includes("cancelCellEdit()"), "orders.html: cancelCellEdit method present");
ok(orders15.includes("x-model=\"editingValue\""), "orders.html: cell input binds editingValue");
ok(orders15.includes("data-dc-ent2-input"), "orders.html: cell input carries the focus hook");
const saveCellSlice = orders15.slice(orders15.indexOf("async saveCellEdit"), orders15.indexOf("async saveCellEdit") + 3500);
const optIdx = saveCellSlice.indexOf("item[field] = value;");
const patchIdx = saveCellSlice.indexOf("method: 'PATCH'");
const rollbackIdx = saveCellSlice.indexOf("item[field] = originalValue;");
ok(optIdx > -1 && patchIdx > optIdx, "orders.html: optimistic value applies before the PATCH request");
ok(rollbackIdx > patchIdx, "orders.html: failed PATCH rolls the cell value back");
ok(saveCellSlice.includes("JSON.stringify({ [field]: value })"), "orders.html: PATCH body carries only the edited field");
ok(saveCellSlice.includes("type: 'error'"), "orders.html: cell save failure uses the shared alert pattern");
ok(saveCellSlice.includes("const originalValue = item[field];"), "orders.html: original cell value kept for rollback");

// View drawer: the old view modal is a right drawer (dc-ent2-drawer*), the
// edit modal further up the page keeps its z-modal markup untouched.
ok(orders15.includes("dc-ent2-drawer-backdrop"), "orders.html: drawer backdrop present");
ok(orders15.includes('<aside class="dc-ent2-drawer" role="dialog" aria-modal="true" aria-label="Row details" @keydown.escape.window="closeView()">'), "orders.html: drawer aside with Esc close present");
ok(orders15.includes('@click="closeView()"'), "orders.html: backdrop click closes the drawer");
ok(orders15.includes("width: min(640px, 92vw)"), "orders.html: drawer width min(640px, 92vw)");
ok(orders15.includes("transform: translateX(100%)"), "orders.html: drawer slides in from translateX(100%)");
ok(orders15.includes("dc-ent2-drawer-in 200ms var(--dc-ease)"), "orders.html: drawer entry animation is 200ms ease-out var");
ok(orders15.includes(".dc-ent2-drawer { animation: none; }"), "orders.html: reduced motion disables drawer movement");
ok(!orders15.includes('id="viewModal"'), "orders.html: view z-modal markup removed");
ok(!orders15.includes("getElementById('viewModal')"), "orders.html: view modal JS wiring removed");
ok(orders15.includes('id="modal"'), "orders.html: edit modal markup untouched");
const drawerIdx = orders15.indexOf('dc-ent2-drawer"');
ok(drawerIdx > -1 && orders15.indexOf(">Details<", drawerIdx) > drawerIdx, "orders.html: Details tab lives inside the drawer");
ok(orders15.indexOf(">Raw JSON<", drawerIdx) > drawerIdx, "orders.html: Raw JSON tab lives inside the drawer");
ok(orders15.indexOf(">Relations<", drawerIdx) > drawerIdx, "orders.html: Relations tab lives inside the drawer");

// Settings: read-only project configuration compiled from the IR. Kitchen-sink
// facts: pagination 20/200, versioning 1.0 on, one CORS origin, deploy
// localhost:9000 on fly, jwt auth on User with google/github providers and
// reset on (verify/refresh off), outbox on, dailyDigest cron, smtp mail.
// Platform is not declared in the kitchen-sink model, so no platform row.
const settings15 = readPage("settings.html");
console.log("✅ admin/settings.html exists");
checks++;
ok(settings15.includes('aria-label="Project"'), "settings.html: Project section present");
ok(settings15.includes('aria-label="API"'), "settings.html: API section present");
ok(settings15.includes('aria-label="Auth"'), "settings.html: Auth section present");
ok(settings15.includes('aria-label="Jobs and Events"'), "settings.html: Jobs and Events section present");
ok(settings15.includes('aria-label="Email"'), "settings.html: Email section present");
ok(settings15.includes('id="dc-set-project-name">TestPlatform<'), "settings.html: project name rendered from the model");
ok(settings15.includes('id="dc-set-project-database">postgresql<'), "settings.html: database rendered from the model");
ok(settings15.includes('id="dc-set-project-api-style">rest<'), "settings.html: api style rendered from the model");
ok(settings15.includes("Certification suite"), "settings.html: project description rendered from the model");
ok(!settings15.includes("dc-set-project-platform"), "settings.html: platform row omitted (not declared in kitchen-sink)");
ok(settings15.includes('id="dc-set-pagination-default">20<'), "settings.html: pagination default 20 rendered");
ok(settings15.includes('id="dc-set-pagination-max">200<'), "settings.html: pagination max 200 rendered");
ok(settings15.includes('id="dc-set-versioning-default">1.0<'), "settings.html: default API version 1.0 rendered");
ok(settings15.includes('id="dc-set-cors-origin-0">http://localhost:5173<'), "settings.html: CORS origin rendered as mono");
ok(settings15.includes('id="dc-set-deploy-endpoint">localhost:9000<'), "settings.html: deploy domain:port rendered");
ok(settings15.includes('id="dc-set-deploy-target">fly<'), "settings.html: deploy target fly rendered");
ok(settings15.includes('id="dc-set-auth-type">jwt<'), "settings.html: auth type jwt rendered");
ok(settings15.includes('id="dc-set-auth-entity">User<'), "settings.html: auth entity User rendered");
ok(settings15.includes(">Admin</span>"), "settings.html: auth roles rendered as chips");
ok(settings15.includes(">google<") && settings15.includes(">github<"), "settings.html: auth providers rendered");
function endpointRow(html, name) {
  const i = html.indexOf(">" + name + "</td>");
  return i < 0 ? "" : html.slice(i, i + 300);
}
for (const ep of ["login", "register", "me", "setup", "reset"]) {
  ok(endpointRow(settings15, ep).includes(">On<"), `settings.html: ${ep} endpoint on`);
}
for (const ep of ["verify", "refresh"]) {
  ok(endpointRow(settings15, ep).includes(">Off<"), `settings.html: ${ep} endpoint off (opt-in, not declared)`);
}
const outboxIdx = settings15.indexOf('id="dc-set-outbox"');
ok(outboxIdx > -1 && settings15.slice(Math.max(0, outboxIdx - 80), outboxIdx + 200).includes("b-success"), "settings.html: outbox on badge rendered");
ok(settings15.includes(">dailyDigest<"), "settings.html: dailyDigest job listed");
ok(settings15.includes("0 3 * * *"), "settings.html: dailyDigest cron rendered");
ok(settings15.includes('id="dc-set-email-provider">smtp<'), "settings.html: email provider smtp rendered");
ok(settings15.includes('id="dc-set-email-from">no-reply@test.local<'), "settings.html: email from rendered");
ok(settings15.includes("copyFromId("), "settings.html: mono copy buttons wired via copyFromId");
ok(settings15.includes("navigator.clipboard.writeText"), "settings.html: copy uses the clipboard API");
ok(settings15.includes("document.execCommand('copy')"), "settings.html: copy falls back to a textarea");
ok(settings15.includes(">Copy</button>"), "settings.html: Copy button present");
ok((settings15.match(/Alpine\.store\('auth'\)\.api\(/g) || []).length === 1, "settings.html: no live entity requests (only the helpers session load calls auth api)");
ok(!/transition:\s*all/.test(settings15), "settings.html: no transition: all");

// Relation graph: SVG built client-side from GRAPH_ENTITIES / GRAPH_EDGES
// (single FK relations only). Columns come from Kahn over FK dependencies in
// IR order; self FKs draw as loops and cycles fall back to the last column.
// Kitchen-sink carries 20 single FK edges.
const db15 = readPage("database.html");
ok(db15.includes("GRAPH_ENTITIES:"), "database.html: GRAPH_ENTITIES emitted from the IR");
ok(db15.includes("GRAPH_EDGES:"), "database.html: GRAPH_EDGES emitted from the IR");
ok(db15.includes("layoutGraphColumns()"), "database.html: layoutGraphColumns present");
ok(db15.includes("buildGraphSvg()"), "database.html: buildGraphSvg present");
ok(db15.includes("hasGraphEdges()"), "database.html: hasGraphEdges gate present");
ok(db15.includes('<template x-if="hasGraphEdges()">'), "database.html: graph section hidden when there are no FK edges");
const graphEdgesBlock = db15.slice(db15.indexOf("GRAPH_EDGES:"), db15.indexOf("apiBase:"));
ok((graphEdgesBlock.match(/from: '/g) || []).length === 20, "database.html: 20 FK edges emitted");
ok(graphEdgesBlock.includes("{ from: 'products', to: 'categories', field: 'categoryId' }"), "database.html: Product.categoryId FK edge emitted");
ok(graphEdgesBlock.includes("{ from: 'categories', to: 'categories', field: 'parentId' }"), "database.html: Category self FK edge emitted");
ok(graphEdgesBlock.includes("{ from: 'memberships', to: 'workspaces', field: 'workspaceId' }"), "database.html: Membership.workspaceId FK edge emitted");
ok(db15.includes("columns.push(remaining.slice())"), "database.html: Kahn cycle fallback keeps remaining entities in the last column");
ok(db15.includes("(this.GRAPH_ENTITIES || []).map((e) => e.key)"), "database.html: column order follows IR entity order");
ok(db15.includes("Math.max(200"), "database.html: graph height floors at 200px");
ok(db15.includes('<svg class="dc-db2-svg"'), "database.html: SVG graph generated");
ok(db15.includes('marker-end="url(#dc-db2-arrow)"'), "database.html: FK edges carry arrow markers");
ok(db15.includes('id="dc-db2-arrow"'), "database.html: arrow marker defined");
ok(db15.includes("data-dc-db2-key="), "database.html: graph nodes carry the entity key");
ok(db15.includes("fields</text>"), "database.html: graph boxes show the field count");
ok(db15.includes(">Relation graph<"), "database.html: Relation graph heading present");
ok(db15.includes("Foreign keys from the model"), "database.html: graph caption present");
const graphIdx = db15.indexOf(">Relation graph<");
ok(graphIdx > db15.indexOf("dc-db-grid") && graphIdx < db15.indexOf('x-show="view === \'table\'"'), "database.html: graph renders in Grid view after the cards");
ok(db15.includes('@click="graphNodeClick($event)"'), "database.html: graph node click handled");
ok(db15.includes("graphNodeClick(ev)"), "database.html: graphNodeClick method present");
ok(db15.includes("this.openDef(node.getAttribute('data-dc-db2-key'))"), "database.html: graph node click opens the definition panel");
ok(!/transition:\s*all/.test(db15), "database.html: no transition: all (graph)");

// Bridge registration: activity (parallel agent template) and settings are
// both registered for: project with no condition, and both generate.
const bridgeYaml15 = readFileSync(join(here, "..", "bridge.yaml"), "utf8");
ok(bridgeYaml15.includes("source: templates/activity.html.tmpl"), "bridge.yaml: activity.html.tmpl registered");
ok(bridgeYaml15.includes('target: "admin/activity.html"'), "bridge.yaml: activity target registered");
ok(bridgeYaml15.includes("source: templates/settings.html.tmpl"), "bridge.yaml: settings.html.tmpl registered");
ok(bridgeYaml15.includes('target: "admin/settings.html"'), "bridge.yaml: settings target registered");
readPage("activity.html");
console.log("✅ admin/activity.html exists");
checks++;


// --- 16. Command palette v3: server record search, Recent items, hotkeys ---
ok(index.includes("dc-cmdk-section"), "index.html: dc-cmdk-section present");
ok(index.includes(">Recent<"), "index.html: palette Recent section header");
ok(index.includes(">Pages<"), "index.html: palette Pages section header");
ok(index.includes(">Entities<"), "index.html: palette Entities section header");
ok(index.indexOf(">Recent<") < index.indexOf(">Pages<") && index.indexOf(">Pages<") < index.indexOf(">Entities<"), "index.html: palette section order Recent, Pages, Entities");
ok(index.includes("dc-cmdk-badge") && index.includes("entityBadge(item)"), "index.html: entity badge rendered via entityBadge");
ok(index.includes("' fields \u2022 '") && index.includes("+ ' records'"), "index.html: badge format '<n> fields / <n> records'");
ok(/plural: 'products', fields: \d+/.test(index), "index.html: products entity carries fields count from IR");
ok(index.includes("'?pageSize=1'"), "index.html: lazy record counts fetch pageSize=1");
ok(index.includes("typeof d.totalCount === 'number'"), "index.html: numeric totalCount guard for record counts");
ok(index.includes("p.slice(0, 50)"), "index.html: plural path truncated to 50 chars");
ok(index.includes("dc-cmdk-path") && index.includes("pluralPath(item)"), "index.html: mono plural path rendered in entity rows");
ok(index.includes("loadRecordCounts()") && index.includes("openPalette()"), "index.html: records loaded lazily on palette open");
ok(index.includes("scheduleRecordSearch()"), "index.html: server record search scheduled from palette input");
ok(index.includes("'?search=' + encodeURIComponent(query) + '&pageSize=3'"), "index.html: record search hits search= with pageSize=3");
ok(index.includes("250"), "index.html: record search debounce 250ms present");
ok(index.includes(">Records<") && index.includes("recordGroupsForQuery()"), "index.html: Records section rendered from record groups");
const cmdkOrders16 = readPage("orders.html");
ok(cmdkOrders16.includes("localStorage.getItem('dc-recent')"), "orders.html: dc-recent read present");
ok(cmdkOrders16.includes("localStorage.setItem('dc-recent'"), "orders.html: dc-recent written on entity pages");
ok(cmdkOrders16.includes("window.location.pathname"), "orders.html: recent recorded from location.pathname");
ok(index.includes("list.slice(0, 8)"), "index.html: recent storage capped at 8");
ok(index.includes("list.slice(0, 5)"), "index.html: recent display capped at 5");
ok(index.includes("new Intl.RelativeTimeFormat"), "index.html: palette recent rows use Intl.RelativeTimeFormat");
ok(index.includes("ago(item.ts)") && index.includes("dc-cmdk-time"), "index.html: recent row shows relative time");
ok(index.includes("dc-cmdk-chip"), "index.html: entity/recent chip class present");
ok(index.includes(".dc-cmdk-item:hover"), "index.html: cmdk item hover rule present");
ok(index.includes("focusSearch()"), "index.html: slash shortcut focuses list search");
ok(index.includes("shortcutsOpen"), "index.html: ? shortcuts modal present");
ok(!/transition:\s*all/.test(index), "index.html: no transition:all in palette upgrade");

// --- 17. Runtime-managed config (project.runtime_config) ---------------------
// Kitchen-sink has no runtime_config flag: the generated pages keep the
// static provider chips and carry none of the runtime sections, drawer or
// API calls. The flag-on branches are asserted against the templates
// directly (verify only reads files; generation happens in tck.sh).
const auth17 = readPage("auth.html");
const storage17 = readPage("storage.html");
const settings17 = readPage("settings.html");
const authTmpl = readFileSync(join(here, "..", "templates", "auth.html.tmpl"), "utf8");
const storageTmpl = readFileSync(join(here, "..", "templates", "storage.html.tmpl"), "utf8");
const settingsTmpl = readFileSync(join(here, "..", "templates", "settings.html.tmpl"), "utf8");
ok(auth17.includes('class="dc-fchip">google<'), "auth.html: flag off keeps static google provider chip");
ok(auth17.includes('class="dc-fchip">github<'), "auth.html: flag off keeps static github provider chip");
ok(!auth17.includes("dc-rt-providers"), "auth.html: flag off has no runtime providers section");
ok(!auth17.includes("/integrations/providers"), "auth.html: flag off makes no integrations providers calls");
ok(!auth17.includes("rtProviders"), "auth.html: flag off has no provider runtime state");
ok(!auth17.includes("Leave blank to keep current"), "auth.html: flag off has no provider secret inputs");
ok(!storage17.includes("dc-rt-connection"), "storage.html: flag off has no runtime connection card");
ok(!storage17.includes("/integrations/storage"), "storage.html: flag off makes no integrations storage calls");
ok(!storage17.includes("test-connection"), "storage.html: flag off has no test-connection call");
ok(!storage17.includes("Test connection"), "storage.html: flag off has no Test connection action");
ok(settings17.includes('id="dc-set-runtime-config"'), "settings.html: runtime-managed config row present");
const runtimeCfgIdx = settings17.indexOf('id="dc-set-runtime-config"');
ok(runtimeCfgIdx > -1 && settings17.slice(runtimeCfgIdx, runtimeCfgIdx + 200).includes(">Off<"), "settings.html: runtime-managed config Off without the flag");
ok(!settings17.includes('href="auth.html#dc-rt-providers"'), "settings.html: flag off has no providers section link");
ok(!settings17.includes('href="storage.html#dc-rt-connection"'), "settings.html: flag off has no connection section link");
ok(!settings17.includes("/integrations/"), "settings.html: no runtime API calls from Settings");
ok(authTmpl.includes(".Project.HasRuntimeConfig"), "auth.html.tmpl: providers section gated on HasRuntimeConfig");
ok(authTmpl.includes('id="dc-rt-providers"'), "auth.html.tmpl: providers section anchor present");
ok(authTmpl.includes("/integrations/providers"), "auth.html.tmpl: providers API endpoint present");
ok(authTmpl.includes("method: 'PUT'"), "auth.html.tmpl: provider save uses PUT");
ok(authTmpl.includes("method: 'DELETE'"), "auth.html.tmpl: provider config delete uses DELETE");
ok(authTmpl.includes("Leave blank to keep current"), "auth.html.tmpl: secret input keeps current when blank");
ok(authTmpl.includes("clearSecret"), "auth.html.tmpl: clear secret flow present");
ok(authTmpl.includes("dc-rt-confirm"), "auth.html.tmpl: confirm modal present");
ok(authTmpl.includes("immediately cuts sign-in through this provider"), "auth.html.tmpl: disable-provider warning present");
ok(authTmpl.includes("Not configured"), "auth.html.tmpl: not-configured status present");
ok(authTmpl.includes("RT_PROVIDER_MENU"), "auth.html.tmpl: provider menu emitted from the IR");
ok(storageTmpl.includes(".Project.HasRuntimeConfig"), "storage.html.tmpl: connection card gated on HasRuntimeConfig");
ok(storageTmpl.includes('id="dc-rt-connection"'), "storage.html.tmpl: connection card anchor present");
ok(storageTmpl.includes("/integrations/storage/test-connection"), "storage.html.tmpl: test-connection endpoint present");
ok(storageTmpl.includes("Test connection"), "storage.html.tmpl: Test connection action present");
ok(storageTmpl.includes("Local disk"), "storage.html.tmpl: local disk backend badge present");
ok(storageTmpl.includes("forcePathStyle"), "storage.html.tmpl: forcePathStyle field present");
ok(storageTmpl.includes("do not migrate"), "storage.html.tmpl: no-migration warning present");
ok(storageTmpl.includes("Removing the object does not clear the field on the record"), "storage.html.tmpl: object-delete caption preserved");
ok(settingsTmpl.includes("Runtime-managed config"), "settings.html.tmpl: runtime-managed config row present");
ok(settingsTmpl.includes('href="auth.html#dc-rt-providers"'), "settings.html.tmpl: providers section link present");
ok(settingsTmpl.includes('href="storage.html#dc-rt-connection"'), "settings.html.tmpl: connection section link present");
ok(!settingsTmpl.includes("/integrations/"), "settings.html.tmpl: no runtime API writes from Settings");

// --- 18. Cookie refresh contract (auth.endpoints.refresh) ------------------
// Kitchen-sink declares no refresh endpoint (see section 15), so the
// generated pages carry the store refresh logic inert: no refresh URLs are
// emitted and no fetch is credentialed. The flag-on branches are asserted
// against the templates directly, as in section 17. Server contract:
// spec/auth.md (refresh token only in the dc_refresh httpOnly cookie; the
// access token lives in memory and never in web storage).
const login18 = readPage("login.html");
ok(!login18.includes("localStorage.setItem('jwt_token'"), "login.html: access token not stored in localStorage");
ok(!index.includes("localStorage.setItem('jwt_token'"), "index.html: access token not stored in localStorage");
ok(!index.includes("localStorage.getItem('jwt_token'"), "index.html: access token not read from localStorage");
ok(index.includes("localStorage.removeItem('jwt_token')"), "index.html: legacy jwt_token scrubbed on init");
ok(index.includes("async refreshAccess()"), "index.html: silent refresh method present in the auth store");
ok(index.includes("_refreshPromise"), "index.html: single-flight refresh promise present");
ok(!index.includes("window.__DC_REFRESH_URL__ ="), "index.html: no refresh endpoint emitted without refresh in the model");
const loginFetchSlice = login18.slice(login18.indexOf("/user/login"), login18.indexOf("/user/login") + 400);
ok(loginFetchSlice.length > 0 && !loginFetchSlice.includes("credentials: 'include'"), "login.html: login fetch not credentialed without refresh in the model");
ok(login18.includes("$store.auth.ensureToken()"), "login.html: boot ensures a token via silent refresh");
const helpersTmpl = readFileSync(join(here, "..", "templates", "helpers.html.tmpl"), "utf8");
const loginTmpl = readFileSync(join(here, "..", "templates", "login.html.tmpl"), "utf8");
ok(!helpersTmpl.includes("localStorage.setItem('jwt_token'"), "helpers.html.tmpl: no localStorage write for the access token");
ok(!helpersTmpl.includes("localStorage.getItem('jwt_token'"), "helpers.html.tmpl: no localStorage read for the access token");
ok(helpersTmpl.includes(".Project.Auth.Endpoints.HasRefresh"), "helpers.html.tmpl: refresh endpoints gated on HasRefresh");
ok(helpersTmpl.includes("'/{{ .Project.Auth.Entity | lowercase }}/refresh'"), "helpers.html.tmpl: refresh path built from the auth entity");
ok(helpersTmpl.includes("'/{{ .Project.Auth.Entity | lowercase }}/logout'"), "helpers.html.tmpl: logout path built from the auth entity");
ok(helpersTmpl.includes("async ensureToken()"), "helpers.html.tmpl: ensureToken boot method present");
ok(helpersTmpl.includes("window.__DC_REFRESH_URL__"), "helpers.html.tmpl: auth store reads the refresh URL");
const logoutSlice = helpersTmpl.slice(helpersTmpl.indexOf("async logout()"), helpersTmpl.indexOf("async logout()") + 700);
ok(logoutSlice.includes("method: 'POST'"), "helpers.html.tmpl: logout posts to the server");
ok(logoutSlice.includes("credentials: 'include'"), "helpers.html.tmpl: logout fetch is credentialed (cookie revoke)");
ok(logoutSlice.indexOf("window.location.href = 'login.html'") > logoutSlice.indexOf("fetch(this.logoutUrl"), "helpers.html.tmpl: logout redirects only after the server call");
const apiSlice18 = helpersTmpl.slice(helpersTmpl.indexOf("async api("), helpersTmpl.indexOf("async api(") + 1600);
ok(apiSlice18.includes("response.status === 401"), "helpers.html.tmpl: api reacts to a 401");
ok(apiSlice18.includes("await this.refreshAccess()"), "helpers.html.tmpl: api attempts one silent refresh and replays the request");
ok(loginTmpl.includes(".Project.Auth.Endpoints.HasRefresh"), "login.html.tmpl: credentialed login gated on HasRefresh");
ok(loginTmpl.includes("credentials: 'include'"), "login.html.tmpl: login fetch credentialed when refresh is on");
ok(loginTmpl.includes("$store.auth.ensureToken()"), "login.html.tmpl: login page boots from the refresh cookie");

console.log(`\n${"=".repeat(60)}`);
console.log(`Checks: ${checks}  Failed: 0`);
console.log("✓ CERTIFIED — admin-alpine bridge honors the static contract");
