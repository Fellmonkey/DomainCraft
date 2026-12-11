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

console.log(`\n${"=".repeat(60)}`);
console.log(`Checks: ${checks}  Failed: 0`);
console.log("✓ CERTIFIED — admin-alpine bridge honors the static contract");
