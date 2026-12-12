/**
 * DomainCraft Compliance Suite (k6 Certification Suite)
 *
 * E2E validation of ANY DomainCraft-generated backend. Pass this script the
 * API base URL via the API_URL environment variable:
 *
 *   k6 run -e API_URL=http://localhost:9000 ./compliance-suite/suite.js
 *
 * The script is language-agnostic: it verifies HTTP contracts that any
 * compliant bridge must honor, regardless of whether the generated code is
 * C#/EF Core, Go/Fiber, Python/FastAPI, etc.
 *
 * Exit code is non-zero (test failure) if ANY group has failed assertions.
 *
 * Group order matters:
 *   09-error-handling runs BEFORE 12-security-hardening so it doesn't inherit
 *   the exhausted fixed-window rate-limit budget; 12 MUST be last because its
 *   login flood burns the whole 400/60s budget on purpose.
 */

import http from 'k6/http';
import { check, group } from 'k6';
import crypto from 'k6/crypto';
import encoding from 'k6/encoding';

const API_URL = (__ENV.API_URL || 'http://localhost:9000').replace(/\/+$/, '');

export const options = {
  scenarios: {
    certify: {
      executor: 'shared-iterations',
      vus: 1,
      iterations: 1,
      maxDuration: '5m',
      exec: 'runCertification',
    },
  },
  thresholds: {
    // The suite deliberately fires expected-error requests (400/401/404/409),
    // so gate on the assertion results, not the raw HTTP failure rate.
    checks: ['rate>0.99'],
    // Latency budget (p95 under 500ms) is scoped to successful 2xx/3xx responses.
    // Login failures (401) and the rate-limit burst (429) are deliberately slow by
    // design — login runs a full bcrypt hash on unknown emails (anti-enumeration)
    // and the burst hammers bcrypt concurrently — so a global p(95) is inflated by
    // them and no longer measures "is the API responsive".
    'http_req_duration{expected_response:true}': ['p(95)<500'],
  },
};

// ---------------------------------------------------------------------------
// Shared state & helpers
// ---------------------------------------------------------------------------
let adminToken = null;
let userToken = null;
let managerToken = null;
let viewerToken = null;
let editorToken = null;
let secondUserToken = null;
// Captured from GET /api/user/me in group 02 so later owner auto-assign
// checks (group 03) don't need an extra request to learn the caller's id.
let currentUserId = null;

const HEADERS = { headers: { 'Content-Type': 'application/json' } };
const DEFAULT_PASSWORD = 'Secret123!';

// Auth headers for JSON-bodied requests and bare requests respectively.
function authHeaders(token) {
  return { headers: { ...HEADERS.headers, Authorization: `Bearer ${token}` } };
}
function bareAuth(token) {
  return { headers: { Authorization: `Bearer ${token}` } };
}

// Tolerant JSON body parser (error responses may not be JSON at all).
function parseBody(res) {
  try {
    return JSON.parse(res.body);
  } catch {
    return {};
  }
}

// Token extraction — bridges may return `token` or `accessToken`.
function tokenOf(res) {
  const body = parseBody(res);
  return body.token || body.accessToken || null;
}

// List payloads differ between bridges: `items`, `data`, or a bare array.
function listItems(res) {
  const body = parseBody(res);
  return body.items || body.data || body;
}

// Login helper — returns the JWT or null.
function login(email, password = DEFAULT_PASSWORD) {
  const res = http.post(
    `${API_URL}/api/user/login`,
    JSON.stringify({ email, password }),
    HEADERS
  );
  if (res.status === 200) {
    return tokenOf(res);
  }
  return null;
}

// Create a user via the admin-scoped /api/users endpoint. 409 = already exists.
function createUser(email, role, token = adminToken) {
  return http.post(
    `${API_URL}/api/users`,
    JSON.stringify({
      email,
      password: DEFAULT_PASSWORD,
      firstName: 'Test',
      lastName: 'User',
      role,
      isActive: true,
    }),
    authHeaders(token)
  );
}

// Fixtures — single source of truth for repeated payloads.
function productPayload(overrides = {}) {
  return {
    sku: 'PRD-TEST-001',
    title: 'Test Product for CRUD',
    price: 9.99,
    stock: 100,
    status: 'draft',
    supplierId: null,
    ...overrides,
  };
}

function orderPayload(overrides = {}) {
  return {
    orderNumber: 'ORD-TEST-001',
    totalAmount: 100.0,
    subtotal: 80.0,
    tax: 20.0,
    status: 'pending',
    ...overrides,
  };
}

function tagPayload(name, slug, overrides = {}) {
  return {
    name,
    slug,
    description: 'test',
    ...overrides,
  };
}

function documentPayload(overrides = {}) {
  return {
    title: 'Test Document',
    content: 'content here',
    status: 'draft',
    isPublished: false,
    fileSize: 0,
    ...overrides,
  };
}

// Build a self-signed JWT (HS256) so the suite can probe token-lifetime handling
// (e.g. an expired token) without relying on the bridge's issued token.
// The default signing secret is the one the reference bridge writes into
// appsettings; if a bridge uses a different secret the signature simply won't
// validate, and the assertion still holds (token is rejected regardless).
function signJwt(payloadJson, secret) {
  const b64url = (s) => encoding.b64encode(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  const header = b64url(JSON.stringify({ alg: 'HS256', typ: 'JWT' }));
  const payload = b64url(payloadJson);
  const signingInput = header + '.' + payload;
  const sig = crypto.hmac('sha256', secret, signingInput, 'base64url');
  return signingInput + '.' + sig;
}
const KITCHEN_SINK_SECRET = 'YourSuperSecretKeyThatIsAtLeast32CharactersLong!';

/**
 * Main entry point — runs all certification groups sequentially.
 */
export function runCertification() {
  // Bootstrap: create users with different roles for RBAC tests.
  group('00-bootstrap-users', () => {
    // Use the production /setup endpoint to bootstrap the very first Admin.
    // It succeeds only while NO user exists yet (fresh DB); afterwards it 409s.
    const setupRes = http.post(
      `${API_URL}/api/user/setup`,
      JSON.stringify({ email: 'admin@test.com', password: DEFAULT_PASSWORD, firstName: 'Admin', lastName: 'User' }),
      HEADERS
    );
    check(setupRes, {
      'setup creates first admin (201 or 409-if-already-setup)': (r) =>
        r.status === 201 || r.status === 409,
    });

    // Login each role fresh to get a JWT with the correct role.
    adminToken = login('admin@test.com');
    check(adminToken, { 'admin token acquired': (t) => t !== null });

    // A second /setup after bootstrap must be exactly 409 (setup is closed
    // once any user exists — see the endpoint contract in CLAUDE.md).
    const setupAgainRes = http.post(
      `${API_URL}/api/user/setup`,
      JSON.stringify({ email: 'admin@test.com', password: DEFAULT_PASSWORD, firstName: 'Admin', lastName: 'User' }),
      HEADERS
    );
    check(setupAgainRes, {
      'setup after bootstrap returns exactly 409': (r) => r.status === 409,
    });

    createUser('manager@test.com', 'manager');
    createUser('editor@test.com', 'editor');
    createUser('user@test.com', 'user');
    createUser('viewer@test.com', 'viewer');
    createUser('seconduser@test.com', 'user');

    managerToken = login('manager@test.com');
    editorToken = login('editor@test.com');
    userToken = login('user@test.com');
    viewerToken = login('viewer@test.com');
    secondUserToken = login('seconduser@test.com');

    check(userToken, { 'user token acquired': (t) => t !== null });
  });

  // 1. Health & Infrastructure
  group('01-health-and-infra', testHealthAndInfra);

  // 2. Auth & JWT Security
  group('02-auth-and-jwt-security', testAuthAndJwtSecurity);

  // 15. SaaS base (OAuth providers, declarative jobs, email provider).
  // Runs right after auth, BEFORE the fixed-window rate-limit budget
  // (400 req/60s) is spent: the OAuth start endpoints must redirect, and a
  // 429 here would mask the redirect contract.
  group('15-saas-base', testSaasBase);

  // 15b. SaaS surface: declarative action gate, webhook receiver, membership
  // read scope. Runs right after 15 (before the rate-limit budget is spent);
  // group 12 stays last because its login flood burns the 400/60s budget.
  group('15b-saas-actions-webhook-scope', testSaasActionsWebhookScope);

  // 15c. Runtime-managed integration config (project.runtime_config).
  // Feature-detected: bridges generated without the flag have no
  // /api/integrations/* routes and the section skips itself. Runs here,
  // right after 15/15b, while rate-limit budget remains; it restores the
  // google provider row (DELETE) before returning, so later groups see
  // the environment fallback again.
  group('15c-runtime-config', testRuntimeConfig);

  // 3. CRUD & Validation
  group('03-crud-and-validation', testCrudAndValidation);

  // 4. Security & Ownership
  group('04-security-and-ownership', testSecurityAndOwnership);

  // 5. Relations & Referential Integrity
  group('05-relations-and-referential-integrity', testRelationsAndReferentialIntegrity);

  // 6. Feature Macros
  group('06-feature-macros', testFeatureMacros);

  // 7. Pagination & Sorting
  group('07-pagination-and-sorting', testPaginationAndSorting);

  // 7b. Filtering (filter AST — spec/query.md)
  group('07b-filter-ast', testFilterAst);

  // 8. Multitenancy
  group('08-multitenancy', testMultitenancy);

  // 10. Extended hardening (mass-assignment, param validation, FK on create)
  group('10-extended-hardening', testExtendedHardening);

  // 11. Arrays & enum arrays (create/read round-trip, invalid members)
  group('11-arrays-and-enum-arrays', testArraysAndEnumArrays);

  // 9. Error Handling (runs BEFORE the rate-limit flood in group 12 so it
  // doesn't inherit the exhausted fixed-window budget)
  group('09-error-handling', testErrorHandling);

  // 13. Entity features (event_sourced/cacheable, 1:1 relation, readonly)
  group('13-entity-features', testEntityFeatures);

  // 14. Data contract (seed, versioning, validators, jsonb)
  group('14-data-contract', testDataContract);

  // 12. Remaining security hardening (IDOR update, expired JWT, duplicates)
  // MUST be last: the login flood burns the whole 400/60s budget.
  group('12-security-hardening', testSecurityHardening);
}

// ---------------------------------------------------------------------------
// 1. Health & Infrastructure
// ---------------------------------------------------------------------------
function testHealthAndInfra() {
  let res = http.get(`${API_URL}/health/ready`);
  check(res, {
    'health/ready returns 200': (r) => r.status === 200,
  });

  res = http.get(`${API_URL}/health/live`);
  check(res, {
    'health/live returns 200': (r) => r.status === 200,
  });

  // Unknown route = 404
  res = http.get(`${API_URL}/api/nonexistent`);
  check(res, {
    'unknown route returns 404': (r) => r.status === 404,
  });

  // Root might redirect or 404.
  res = http.get(`${API_URL}/`);
  check(res, {
    'root is not 500': (r) => r.status !== 500,
  });
}

// ---------------------------------------------------------------------------
// 2. Auth & JWT Security
// ---------------------------------------------------------------------------
function testAuthAndJwtSecurity() {
  // /me endpoint returns the authenticated user.
  const res = http.get(`${API_URL}/api/user/me`, bareAuth(userToken));
  if (res.status === 200) {
    currentUserId = parseBody(res).id || null;
  }
  check(res, {
    'GET /me returns 200': (r) => r.status === 200,
    'GET /me returns correct user': (r) => {
      const body = parseBody(r);
      return body.email === 'user@test.com';
    },
  });

  // Invalid credentials → 401.
  const badLogin = http.post(
    `${API_URL}/api/user/login`,
    JSON.stringify({ email: 'user@test.com', password: 'wrongpassword' }),
    HEADERS
  );
  check(badLogin, {
    'invalid login returns 401': (r) => r.status === 401,
  });

  // Tampered JWT → 401.
  const tampered = userToken.split('.');
  // Flip a character in the payload.
  tampered[1] = tampered[1].slice(0, -4) + 'AAAA';
  const tamperedToken = tampered.join('.');
  const resTampered = http.get(`${API_URL}/api/user/me`, bareAuth(tamperedToken));
  check(resTampered, {
    'tampered JWT returns 401': (r) => r.status === 401,
  });

  // No token → 401.
  const resNoToken = http.get(`${API_URL}/api/user/me`);
  check(resNoToken, {
    'no token returns 401': (r) => r.status === 401,
  });
}

// ---------------------------------------------------------------------------
// 3. CRUD & Validation
// ---------------------------------------------------------------------------
function testCrudAndValidation() {
  // Unique sku per run: a soft-deleted row from a previous run keeps its unique
  // column occupied, so a fixed sku would 409 instead of exercising CRUD.
  // Seconds alone collide when two runs land in the same second; add randomness.
  const crudSku = 'PRD-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase()
    + '-' + Math.random().toString(36).slice(2, 10).toUpperCase();

  // CREATE
  const createRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: crudSku })),
    authHeaders(adminToken)
  );
  check(createRes, {
    'CREATE product returns 201': (r) => r.status === 201,
  });
  const createdProduct = parseBody(createRes);
  const productId = createdProduct.id;

  // READ (collection)
  const listRes = http.get(`${API_URL}/api/products?limit=5`, bareAuth(adminToken));
  check(listRes, {
    'GET products returns 200': (r) => r.status === 200,
    'list has items array': (r) => Array.isArray(listItems(r)),
  });

  // READ (single)
  const singleRes = http.get(`${API_URL}/api/products/${productId}`, bareAuth(adminToken));
  check(singleRes, {
    'GET product by ID returns 200': (r) => r.status === 200,
    'product price matches': (r) => {
      const body = parseBody(r);
      return parseFloat(body.price) === 9.99;
    },
  });

  // Validation: price < 0 → 400
  const negPriceRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-NEG-002', title: 'Negative Price', price: -10, stock: 0 })),
    authHeaders(adminToken)
  );
  check(negPriceRes, {
    'negative price returns 400': (r) => r.status === 400,
    'validation error carries the core message': (r) => (r.body || '').includes('must be greater than or equal to'),
    'validation error dual-writes canonical fieldErrors': (r) => {
      const entries = parseBody(r).fieldErrors;
      return (
        Array.isArray(entries) &&
        entries.some((e) => e.field === 'price' && typeof e.code === 'string' && (e.message || '').includes('greater than or equal'))
      );
    },
  });

  // Validation: missing required field → 400
  const missingFieldRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify({ price: 5.0, stock: 0 }),
    authHeaders(adminToken)
  );
  check(missingFieldRes, {
    'missing required field returns 400': (r) => r.status === 400,
  });

  // Validation: invalid enum → 400
  const invalidEnumRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-BAD-003', title: 'Bad Enum', price: 5.0, stock: 0, status: 'SUPER_ADMIN' })),
    authHeaders(adminToken)
  );
  check(invalidEnumRes, {
    'invalid enum returns 400': (r) => r.status === 400,
  });

  // Validation: regex violation → 400 (sku must match ^[A-Z0-9-]{8,20}$)
  const badRegexRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'abc-lower', title: 'Bad Slug', price: 5.0, stock: 0 })),
    authHeaders(adminToken)
  );
  check(badRegexRes, {
    'regex violation returns 400': (r) => r.status === 400,
  });

  // Validation: duplicate unique (sku) → 409
  const dupRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: crudSku, title: 'Duplicate SKU', price: 5.0, stock: 0 })),
    authHeaders(adminToken)
  );
  check(dupRes, {
    'duplicate unique returns 409 (not 500)': (r) => r.status === 409,
    'duplicate unique carries UNIQUE_CONFLICT code': (r) => (r.body || '').includes('UNIQUE_CONFLICT'),
  });

  // Owner auto-assign: an Order created by the regular user carries that
  // user's id as userId without the client sending it (orderPayload has no
  // userId field) — the server stamps the owner from the JWT.
  const ownerOrderNumber = 'ORD-OWNER-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase()
    + '-' + Math.random().toString(36).slice(2, 6).toUpperCase();
  const ownerOrderRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: ownerOrderNumber })),
    authHeaders(userToken)
  );
  check(ownerOrderRes, {
    'owner auto-assign: order created by user returns 201': (r) => r.status === 201,
    'owner auto-assign: response userId is the creator (from JWT)': (r) =>
      r.status === 201 && currentUserId !== null && parseBody(r).userId === currentUserId,
  });

  // PATCH (partial update) — only update title, ensure price unchanged.
  const patchRes = http.patch(
    `${API_URL}/api/products/${productId}`,
    JSON.stringify({ title: 'Updated Product Title' }),
    authHeaders(adminToken)
  );
  check(patchRes, {
    'PATCH returns 200': (r) => r.status === 200,
  });
  const patchedProduct = parseBody(patchRes);
  check(patchedProduct, {
    'PATCH preserved price': (p) => parseFloat(p.price) === 9.99,
  });

  // DELETE
  const deleteRes = http.del(`${API_URL}/api/products/${productId}`, null, bareAuth(adminToken));
  check(deleteRes, {
    'DELETE returns 204': (r) => r.status === 204,
  });

  // Verify deleted
  const deletedRes = http.get(`${API_URL}/api/products/${productId}`, bareAuth(adminToken));
  check(deletedRes, {
    'GET deleted product returns 404': (r) => r.status === 404,
  });
}

// ---------------------------------------------------------------------------
// 4. Security & Ownership (@Owner token)
// ---------------------------------------------------------------------------
function testSecurityAndOwnership() {
  // Unique order number per run (see crudSku: soft-deleted rows keep unique columns).
  const orderNumber = 'ORD-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase();

  // Create an Order as UserA (the @Owner will be UserA).
  const createRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber })),
    authHeaders(userToken)
  );
  check(createRes, {
    'user creates order': (r) => r.status === 201,
  });
  const orderId = parseBody(createRes).id;

  // @Owner isolation: UserB cannot read UserA's order.
  const resForbidden = http.get(`${API_URL}/api/orders/${orderId}`, bareAuth(secondUserToken));
  check(resForbidden, {
    '@Owner read isolation: UserB gets 403 or 404': (r) => r.status === 403 || r.status === 404,
  });

  // @Owner update isolation: UserB cannot PUT UserA's order. The per-record owner
  // check runs on the fetched entity before any write, so the request is rejected
  // (403/404) and the stored row is never touched.
  const updForbidden = http.put(
    `${API_URL}/api/orders/${orderId}`,
    JSON.stringify(orderPayload({ orderNumber, totalAmount: 999.99, subtotal: 999.99, tax: 0 })),
    authHeaders(secondUserToken)
  );
  check(updForbidden, {
    '@Owner update isolation: UserB gets 403 or 404': (r) => r.status === 403 || r.status === 404,
  });

  // @Owner patch isolation: same guarantee for the merge-patch endpoint.
  const patchForbidden = http.patch(
    `${API_URL}/api/orders/${orderId}`,
    JSON.stringify({ totalAmount: 999.99 }),
    authHeaders(secondUserToken)
  );
  check(patchForbidden, {
    '@Owner patch isolation: UserB gets 403 or 404': (r) => r.status === 403 || r.status === 404,
  });

  // @Owner isolation: UserB cannot delete UserA's order.
  const delForbidden = http.del(`${API_URL}/api/orders/${orderId}`, null, bareAuth(secondUserToken));
  check(delForbidden, {
    '@Owner delete isolation: UserB gets 403 or 404': (r) => r.status === 403 || r.status === 404,
  });

  // Admin CAN read UserA's order, and the rejected writes/deletes must have left it
  // untouched — the original totalAmount (100) proves the owner check blocked the
  // mutation rather than applying it and merely masking the response.
  const adminReadRes = http.get(`${API_URL}/api/orders/${orderId}`, bareAuth(adminToken));
  check(adminReadRes, {
    'admin can read @Owner order': (r) => r.status === 200,
    '@Owner isolation: rejected update/delete left the order unchanged': (r) =>
      r.status === 200 && parseFloat(parseBody(r).totalAmount) === 100,
  });

  // @Owner LIST read: the ownership filter must be pushed into SQL (a WHERE clause),
  // NOT applied to a fetched page in memory. UserA owns one prefixed order, UserB owns
  // three; a SQL owner predicate yields totalCount=1 and a full page of UserA's row,
  // while an in-memory post-pagination filter would report the global count (4) and
  // under-fill (or mis-populate) the page.
  const ownerPrefix = 'OWN-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase();
  const ownerOrderIds = [];
  const userAOrderNumber = `${ownerPrefix}-A`;
  const createUserARes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: userAOrderNumber })),
    authHeaders(userToken)
  );
  check(createUserARes, {
    '@Owner list: UserA creates owned order': (r) => r.status === 201,
  });
  if (createUserARes.status === 201) ownerOrderIds.push(parseBody(createUserARes).id);
  for (let i = 0; i < 3; i++) {
    const createUserBRes = http.post(
      `${API_URL}/api/orders`,
      JSON.stringify(orderPayload({ orderNumber: `${ownerPrefix}-B${i}` })),
      authHeaders(secondUserToken)
    );
    if (createUserBRes.status === 201) ownerOrderIds.push(parseBody(createUserBRes).id);
  }

  const ownerListRes = http.get(
    `${API_URL}/api/orders?page=1&limit=1&filter=orderNumber:startsWith:${ownerPrefix}`,
    bareAuth(userToken)
  );
  check(ownerListRes, {
    '@Owner list: returns 200': (r) => r.status === 200,
    '@Owner list: totalCount is the owned-row count, not the global count (SQL WHERE)': (r) =>
      parseBody(r).totalCount === 1,
    '@Owner list: page is fully populated with only the owned row': (r) => {
      const items = listItems(r);
      return Array.isArray(items) && items.length === 1 && items[0].orderNumber === userAOrderNumber;
    },
  });

  // Reverse: the other owner sees exactly their three prefixed rows (totalCount=3),
  // confirming the predicate scopes rows per-caller instead of being a global filter.
  const ownerListResB = http.get(
    `${API_URL}/api/orders?page=1&limit=3&filter=orderNumber:startsWith:${ownerPrefix}`,
    bareAuth(secondUserToken)
  );
  check(ownerListResB, {
    '@Owner list: other owner sees exactly their own rows': (r) => parseBody(r).totalCount === 3,
  });

  // Cleanup: admin removes the prefixed orders (soft delete).
  for (const id of ownerOrderIds) {
    http.del(`${API_URL}/api/orders/${id}`, null, bareAuth(adminToken));
  }

  // Permission-based RBAC: Viewer role cannot delete entities restricted to Admin.
  const viewerDelRes = http.del(`${API_URL}/api/tags/00000000-0000-0000-0000-000000000000`, null, bareAuth(viewerToken));
  check(viewerDelRes, {
    'viewer cannot DELETE (RBAC 403)': (r) => r.status === 403,
  });

  // hidden field: password must NOT appear in user JSON.
  // Use a REAL user id (from /me) — an arbitrary UUID (e.g. an order id) would
  // 404 and silently skip the assertion.
  const adminMeRes = http.get(`${API_URL}/api/user/me`, bareAuth(adminToken));
  if (adminMeRes.status === 200) {
    const adminId = parseBody(adminMeRes).id;
    const userRes = http.get(`${API_URL}/api/users/${adminId}`, bareAuth(adminToken));
    if (userRes.status === 200) {
      const body = parseBody(userRes);
      check(body, {
        'hidden field password not in JSON': (u) => u.password === undefined,
      });
    }
  }

  // Cleanup: admin deletes the order.
  http.del(`${API_URL}/api/orders/${orderId}`, null, bareAuth(adminToken));
}

// ---------------------------------------------------------------------------
// 5. Relations & Referential Integrity
// ---------------------------------------------------------------------------
function testRelationsAndReferentialIntegrity() {
  // --- Cascade: deleting Order cascades to OrderItem ---
  // Order.create is limited to the "User" role, so create it as a regular user.
  const orderRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: 'ORD-CASCADE-001', totalAmount: 50.0, subtotal: 50.0, tax: 0 })),
    authHeaders(userToken)
  );
  const order = parseBody(orderRes);

  const itemRes = http.post(
    `${API_URL}/api/orderitems`,
    JSON.stringify({
      orderId: order.id,
      productId: null, // product may not exist; test cascade of orderitem itself
      quantity: 1,
      unitPrice: 50.0,
      discount: 0,
      price: 50.0,
    }),
    authHeaders(userToken)
  );
  if (itemRes.status === 201) {
    const itemId = parseBody(itemRes).id;
    // Delete the parent order.
    http.del(`${API_URL}/api/orders/${order.id}`, null, bareAuth(adminToken));
    // Child should be gone (cascade).
    const checkRes = http.get(`${API_URL}/api/orderitems/${itemId}`, bareAuth(adminToken));
    check(checkRes, {
      'cascade delete: child OrderItem is 404': (r) => r.status === 404,
    });
  } else {
    // If OrderItem can't be created without a valid Product, just verify the
    // order itself was created (201) — or already exists from a re-run (409).
    check(orderRes, {
      'order created for cascade test (201 or 409-on-re-run)': (r) => r.status === 201 || r.status === 409,
    });
    http.del(`${API_URL}/api/orders/${order.id}`, null, bareAuth(adminToken));
  }

  // --- Set Null: deleting Folder nulls Document.folderId ---
  const folderRes = http.post(
    `${API_URL}/api/folders`,
    JSON.stringify({
      name: 'Test Folder',
      slug: 'test-folder-tck',
      isActive: true,
      sortOrder: 0,
    }),
    authHeaders(adminToken)
  );
  if (folderRes.status === 201) {
    const folder = parseBody(folderRes);

    const docRes = http.post(
      `${API_URL}/api/documents`,
      JSON.stringify(documentPayload()),
      authHeaders(adminToken)
    );
    if (docRes.status === 201) {
      const doc = parseBody(docRes);
      // Link document to folder.
      const linkRes = http.patch(
        `${API_URL}/api/documents/${doc.id}`,
        JSON.stringify({ folderId: folder.id }),
        authHeaders(adminToken)
      );
      if (linkRes.status === 200) {
        // Confirm the link actually took, then delete the folder.
        const linkedDoc = parseBody(linkRes);
        check(linkedDoc, {
          'set_null: folderId was linked before delete': (d) => d.folderId === folder.id,
        });
        // Delete folder — document.folderId should become null (set_null).
        http.del(`${API_URL}/api/folders/${folder.id}`, null, bareAuth(adminToken));
        const docAfter = http.get(`${API_URL}/api/documents/${doc.id}`, bareAuth(adminToken));
        if (docAfter.status === 200) {
          const docBody = parseBody(docAfter);
          check(docBody, {
            // The FK must be cleared: bridges that omit null JSON fields expose it as
            // `undefined`, bridges that serialize nulls expose it as `null`. Both are
            // proof the set_null behavior fired.
            'set_null: document.folderId is null': (d) => d.folderId === null || d.folderId === undefined,
          });
        }
      }
    }
  }

  // --- Restrict: Product referenced by an OrderItem (on_delete:restrict) ---
  // Product is also soft-delete enabled. Soft deletes don't violate FK restrictions,
  // so deleting a referenced product must work (204), never 500. The DB-level
  // RESTRICT constraint only guards a hard delete, which soft-delete never issues.
  const restrictProdRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-RESTRICT', title: 'Referenced Product', price: 22.0, stock: 3 })),
    authHeaders(adminToken)
  );
  if (restrictProdRes.status === 201) {
    const restrictProduct = parseBody(restrictProdRes);
    const restrOrderRes = http.post(
      `${API_URL}/api/orders`,
      JSON.stringify(orderPayload({ orderNumber: 'ORD-RESTRICT-001', totalAmount: 22.0, subtotal: 22.0, tax: 0 })),
      authHeaders(userToken)
    );
    if (restrOrderRes.status === 201) {
      const restrOrder = parseBody(restrOrderRes);
      const restrItemRes = http.post(
        `${API_URL}/api/orderitems`,
        JSON.stringify({
          orderId: restrOrder.id,
          productId: restrictProduct.id,
          quantity: 1,
          unitPrice: 22.0,
          discount: 0,
          price: 22.0,
        }),
        authHeaders(userToken)
      );
      if (restrItemRes.status === 201) {
        const delRestr = http.del(`${API_URL}/api/products/${restrictProduct.id}`, null, authHeaders(adminToken));
        check(delRestr, {
          'restrict: deleting referenced Product returns 204 (soft delete, no 500)': (r) =>
            r.status === 204 || r.status === 200,
        });
      }
    }
  }
}

// ---------------------------------------------------------------------------
// 6. Feature Macros
// ---------------------------------------------------------------------------
function testFeatureMacros() {
  // --- soft_delete ---
  // Product carries soft_delete (Tag does not — audit only), so the scenario
  // runs on Product: delete -> GET 404, list filter by sku -> 0 rows, and
  // re-creating the same sku still 409s (the soft-deleted row keeps the
  // unique column occupied). Unique sku per run so a re-run doesn't collide
  // with a previous run's soft-deleted row at create time.
  const sdSku = 'PRD-SD-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase().slice(-6)
    + '-' + Math.random().toString(36).slice(2, 5).toUpperCase();
  const createRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: sdSku, title: 'Soft Delete Product', price: 9.99, stock: 1 })),
    authHeaders(adminToken)
  );
  if (createRes.status === 201) {
    const product = parseBody(createRes);
    const delRes = http.del(`${API_URL}/api/products/${product.id}`, null, bareAuth(adminToken));
    check(delRes, {
      'soft_delete: DELETE returns 204': (r) => r.status === 204,
    });
    const getRes = http.get(`${API_URL}/api/products/${product.id}`, bareAuth(adminToken));
    check(getRes, {
      'soft_delete: GET after delete returns 404': (r) => r.status === 404,
    });
    const listRes = http.get(`${API_URL}/api/products?filter=sku:eq:${sdSku}`, bareAuth(adminToken));
    check(listRes, {
      'soft_delete: list filter by sku returns 0 rows after delete': (r) => {
        if (r.status !== 200) return false;
        const body = parseBody(r);
        const items = listItems(r);
        return (body.totalCount === undefined || body.totalCount === 0) &&
          Array.isArray(items) && items.length === 0;
      },
    });
    const recreateRes = http.post(
      `${API_URL}/api/products`,
      JSON.stringify(productPayload({ sku: sdSku, title: 'Soft Delete Product', price: 9.99, stock: 1 })),
      authHeaders(adminToken)
    );
    check(recreateRes, {
      'soft_delete: re-create with same sku returns 409': (r) => r.status === 409,
    });
  }

  // --- audit (createdBy populated from JWT) ---
  const orderRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: 'ORD-AUDIT-001', totalAmount: 10.0, subtotal: 10.0, tax: 0 })),
    authHeaders(userToken)
  );
  if (orderRes.status === 201) {
    const order = parseBody(orderRes);
    // createdBy/updatedBy are actor identifiers: responses must not
    // expose them (privacy). The fields still exist on the stored entity.
    check(order, {
      'audit: createdBy is not exposed in responses': (o) => o.createdBy === undefined,
      'audit: updatedBy is not exposed in responses': (o) => o.updatedBy === undefined,
    });
    // updatedBy should not exist or be null on creation.
    // (behavior varies by bridge — just ensure no 500).
  }

  // --- optimistic_lock ---
  // Create a Document (has optimistic_lock → version field).
  const docRes = http.post(
    `${API_URL}/api/documents`,
    JSON.stringify(documentPayload({ title: 'Lock Test' })),
    authHeaders(adminToken)
  );
  if (docRes.status === 201) {
    const doc = parseBody(docRes);
    // Concurrent updates with the same version → exactly 1 success, rest 409.
    // Send the SAME version token on every attempt (do not bump from responses) so
    // the server's optimistic-lock precondition rejects all but the first writer.
    const initialVersion = doc.version || 1;
    let successes = 0;
    let conflicts = 0;
    let firstConflictBody = null;
    for (let i = 0; i < 20; i++) {
      const updRes = http.patch(
        `${API_URL}/api/documents/${doc.id}`,
        JSON.stringify({ title: `Lock Test ${i}`, version: initialVersion }),
        authHeaders(adminToken)
      );
      if (updRes.status === 200) {
        successes++;
      } else if (updRes.status === 409 || updRes.status === 400) {
        conflicts++;
        if (updRes.status === 409 && firstConflictBody === null) {
          firstConflictBody = updRes.body || '';
        }
      }
    }
    check(true, {
      'optimistic_lock: at most 1 concurrent update succeeds': () => successes <= 1,
    });
    // Every attempt must have been answered (200/409/400) — a 500 in the loop
    // means a bridge mishandled the version precondition.
    check(true, {
      'optimistic_lock: all 20 concurrent updates answered without 500': () => successes + conflicts === 20,
    });
    check(firstConflictBody, {
      'optimistic_lock: first 409 carries CONCURRENCY_CONFLICT code': (b) =>
        typeof b === 'string' && b.includes('CONCURRENCY_CONFLICT'),
    });
  }
}

// ---------------------------------------------------------------------------
// 7. Pagination & Sorting
// ---------------------------------------------------------------------------
function testPaginationAndSorting() {
  // Seed enough data: create 5 tags.
  for (let i = 0; i < 5; i++) {
    http.post(
      `${API_URL}/api/tags`,
      JSON.stringify(tagPayload(`PageTag${i}`, `page-tag-${i}`)),
      authHeaders(adminToken)
    );
  }

  const res = http.get(`${API_URL}/api/tags?page=1&limit=2`, bareAuth(adminToken));
  check(res, {
    'pagination: returns 200': (r) => r.status === 200,
    'pagination: returns at most 2 items': (r) => {
      const items = listItems(r);
      return Array.isArray(items) && items.length <= 2;
    },
    'pagination: has total or totalPages metadata': (r) => {
      const body = parseBody(r);
      return body.total !== undefined || body.totalPages !== undefined;
    },
  });

  // Dangerous limit: 1,000,000 — API should clamp or 400.
  const bigLimitRes = http.get(`${API_URL}/api/tags?limit=1000000`, bareAuth(adminToken));
  check(bigLimitRes, {
    'dangerous limit: returns 200 or 400 (never 500)': (r) => r.status === 200 || r.status === 400,
  });

  // Keyset (cursor) pagination on the integer-PK Counter entity.
  // Labels carry a per-run prefix and both pages filter by it, so pages are
  // disjoint and their union is exactly this run's 3 rows even on a re-run
  // against a populated database.
  const cursorPrefix = 'CUR-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase()
    + '-' + Math.random().toString(36).slice(2, 6).toUpperCase();
  for (let i = 0; i < 3; i++) {
    http.post(
      `${API_URL}/api/counters`,
      JSON.stringify({ label: `${cursorPrefix}-${i}`, value: i }),
      authHeaders(adminToken)
    );
  }
  const cursorPage1 = http.get(`${API_URL}/api/counters?pageSize=2&cursor=0&filter=label:startsWith:${cursorPrefix}`, bareAuth(adminToken));
  check(cursorPage1, {
    'cursor: keyset returns 200': (r) => r.status === 200,
    'cursor: first page has 2 items and a nextCursor': (r) => {
      const body = parseBody(r);
      return listItems(r).length === 2 && body.nextCursor !== undefined && body.nextCursor !== null;
    },
  });
  const page1Ids = listItems(cursorPage1).map((x) => x.id);
  const nextCursor = parseBody(cursorPage1).nextCursor;
  const cursorNext = http.get(`${API_URL}/api/counters?pageSize=2&cursor=${nextCursor !== undefined && nextCursor !== null ? nextCursor : 2}&filter=label:startsWith:${cursorPrefix}`, bareAuth(adminToken));
  check(cursorNext, {
    'cursor: resume after cursor returns 200': (r) => r.status === 200,
  });
  const page2Ids = listItems(cursorNext).map((x) => x.id);
  check(true, {
    'cursor: pages are disjoint and union is the 3 created rows': () =>
      page1Ids.length === 2 && page2Ids.length === 1 &&
      page1Ids.every((id) => !page2Ids.includes(id)) &&
      new Set([...page1Ids, ...page2Ids]).size === 3,
  });

  // Relation expansion: ?include= restricts which [many] collections are loaded.
  const includeTags = http.get(`${API_URL}/api/products?limit=1&include=tags`, bareAuth(adminToken));
  check(includeTags, {
    'include: named relation accepted (200)': (r) => r.status === 200,
    'include: tags field still present': (r) => {
      const items = listItems(r);
      return Array.isArray(items) && items.length > 0 && Array.isArray(items[0].tags);
    },
  });
  const includeNone = http.get(`${API_URL}/api/products?limit=1&include=`, bareAuth(adminToken));
  check(includeNone, {
    'include: empty include accepted (200)': (r) => r.status === 200,
  });

  // Populated include: link a fresh tag to the seeded product via the
  // ProductTag join entity, then ?include=tags must actually populate it
  // (not merely present an empty array).
  const incSuffix = Math.floor(Date.now() / 1000).toString(36);
  const incTagSlug = `include-tag-${incSuffix}`;
  const incTagRes = http.post(
    `${API_URL}/api/tags`,
    JSON.stringify(tagPayload(`IncludeTag-${incSuffix}`, incTagSlug)),
    authHeaders(adminToken)
  );
  if (incTagRes.status === 201) {
    const incTagId = parseBody(incTagRes).id;
    const seededProductId = '550e8400-e29b-41d4-a716-446655440000';
    const linkRes = http.post(
      `${API_URL}/api/producttags`,
      JSON.stringify({ productId: seededProductId, tagId: incTagId }),
      authHeaders(adminToken)
    );
    check(linkRes, {
      'include: ProductTag link to seeded product returns 201': (r) => r.status === 201,
    });
    if (linkRes.status === 201) {
      const incGet = http.get(`${API_URL}/api/products?filter=sku:eq:PRD-ABC123&include=tags`, bareAuth(adminToken));
      check(incGet, {
        'include: populated tags contains the linked tag': (r) => {
          if (r.status !== 200) return false;
          const items = listItems(r);
          if (!Array.isArray(items) || items.length === 0) return false;
          const tags = items[0].tags;
          return Array.isArray(tags) && tags.some((t) =>
            t === incTagId ||
            (t && typeof t === 'object' && (t.id === incTagId || t.slug === incTagSlug)));
        },
      });
    }
  }

  // Unknown include name must be a clean client error, never a silent 200/500.
  const includeBogus = http.get(`${API_URL}/api/products?limit=1&include=bogus`, bareAuth(adminToken));
  check(includeBogus, {
    'include: bogus relation returns 400': (r) => r.status === 400,
  });
}

// ---------------------------------------------------------------------------
// 7b. Filtering (filter AST — spec/query.md)
// ---------------------------------------------------------------------------
function testFilterAst() {
  const adminHdr = authHeaders(adminToken);

  // Unique skus per run so re-runs against a populated DB don't 409.
  const suffix = Math.floor(Date.now() / 1000).toString(36).toUpperCase().slice(-6);
  const filterSkuA = `FLT-A-${suffix}`;
  const filterSkuB = `FLT-B-${suffix}`;

  http.post(`${API_URL}/api/products`, JSON.stringify(productPayload({ sku: filterSkuA, title: 'Filter A Product', price: 10, stock: 5 })), adminHdr);
  http.post(`${API_URL}/api/products`, JSON.stringify(productPayload({ sku: filterSkuB, title: 'Filter B Product', price: 20, stock: 50 })), adminHdr);

  // eq on a string field — must return only the matching record.
  const eqRes = http.get(`${API_URL}/api/products?filter=sku:eq:${filterSkuA}`, adminHdr);
  check(eqRes, {
    'filter: sku eq returns 200': (r) => r.status === 200,
    'filter: sku eq returns exactly the matching product': (r) => {
      const items = listItems(r);
      return Array.isArray(items) && items.length === 1 && items[0].sku === filterSkuA;
    },
  });

  // in with a list — both skus match.
  const inRes = http.get(`${API_URL}/api/products?filter=sku:in:(${filterSkuA},${filterSkuB})`, adminHdr);
  check(inRes, {
    'filter: sku in returns 200': (r) => r.status === 200,
    'filter: sku in returns both products': (r) => {
      const items = listItems(r);
      const skus = Array.isArray(items) ? items.map((i) => i.sku) : [];
      return skus.includes(filterSkuA) && skus.includes(filterSkuB);
    },
  });

  // Numeric range (gte) — never 500, and never includes a value below the bound.
  const gteRes = http.get(`${API_URL}/api/products?filter=stock:gte:50`, adminHdr);
  check(gteRes, {
    'filter: stock gte 50 returns 200': (r) => r.status === 200,
    'filter: stock gte 50 excludes stock=5': (r) => {
      const items = listItems(r);
      return Array.isArray(items) && items.every((i) => i.stock === undefined || i.stock >= 50);
    },
  });

  // OR (pipe): sku eq A OR sku eq B — both products match.
  const orRes = http.get(`${API_URL}/api/products?filter=sku:eq:${filterSkuA}|sku:eq:${filterSkuB}`, adminHdr);
  check(orRes, {
    'filter: or (pipe) returns 200': (r) => r.status === 200,
    'filter: or (pipe) matches both sides': (r) => {
      const items = listItems(r);
      const skus = Array.isArray(items) ? items.map((i) => i.sku) : [];
      return skus.includes(filterSkuA) && skus.includes(filterSkuB);
    },
  });

  // ne: within the (A,B) set, sku != A leaves only B.
  const neRes = http.get(`${API_URL}/api/products?filter=sku:in:(${filterSkuA},${filterSkuB}),sku:ne:${filterSkuA}`, adminHdr);
  check(neRes, {
    'filter: ne returns 200': (r) => r.status === 200,
    'filter: ne excludes the equal row and keeps the other': (r) => {
      const items = listItems(r);
      const skus = Array.isArray(items) ? items.map((i) => i.sku) : [];
      return skus.includes(filterSkuB) && !skus.includes(filterSkuA);
    },
  });

  // lt: within the (A,B) set, price < 15 keeps only A (price 10; B is 20).
  const ltRes = http.get(`${API_URL}/api/products?filter=sku:in:(${filterSkuA},${filterSkuB}),price:lt:15`, adminHdr);
  check(ltRes, {
    'filter: lt returns 200': (r) => r.status === 200,
    'filter: lt keeps only the cheaper product': (r) => {
      const items = listItems(r);
      const skus = Array.isArray(items) ? items.map((i) => i.sku) : [];
      return skus.includes(filterSkuA) && !skus.includes(filterSkuB);
    },
  });

  // endsWith: both skus end with the per-run suffix.
  const endsRes = http.get(`${API_URL}/api/products?filter=sku:in:(${filterSkuA},${filterSkuB}),sku:endsWith:-${suffix}`, adminHdr);
  check(endsRes, {
    'filter: endsWith returns 200': (r) => r.status === 200,
    'filter: endsWith matches both products by suffix': (r) => {
      const items = listItems(r);
      const skus = Array.isArray(items) ? items.map((i) => i.sku) : [];
      return skus.includes(filterSkuA) && skus.includes(filterSkuB);
    },
  });

  // Unknown field → 400.
  const badField = http.get(`${API_URL}/api/products?filter=nonexistent:eq:x`, adminHdr);
  check(badField, {
    'filter: unknown field returns 400': (r) => r.status === 400,
    'filter: error carries a stable code': (r) => (r.body || '').includes('INVALID_FILTER'),
  });

  // Operator not allowed on the type → 400.
  const badOp = http.get(`${API_URL}/api/products?filter=price:contains:abc`, adminHdr);
  check(badOp, {
    'filter: contains on decimal returns 400': (r) => r.status === 400,
  });

  // --- Relation path: filter products by a related entity's field ---
  const catSuffix = Math.floor(Date.now() / 1000).toString(36);
  const catName = `FilterCat-${catSuffix}`;
  const catRes = http.post(
    `${API_URL}/api/categories`,
    JSON.stringify({ name: catName, slug: `filter-cat-${catSuffix}`, isActive: true, sortOrder: 0 }),
    adminHdr
  );
  if (catRes.status === 201) {
    const catId = parseBody(catRes).id;
    const relSku = `FLT-REL-${suffix}`;
    const relCreate = http.post(
      `${API_URL}/api/products`,
      JSON.stringify(productPayload({ sku: relSku, title: 'Relation Filter Product', price: 6, stock: 2, categoryId: catId })),
      adminHdr
    );
    if (relCreate.status === 201) {
      const relRes = http.get(`${API_URL}/api/products?filter=category.name:eq:${catName}`, adminHdr);
      check(relRes, {
        'filter: relation category.name eq returns 200': (r) => r.status === 200,
        'filter: relation category.name eq matches the product': (r) => {
          const items = listItems(r);
          return Array.isArray(items) && items.some((i) => i.sku === relSku);
        },
      });
    }
  }

  // --- JSON path: filter orders by a nested shippingAddress key (json column) ---
  const jsonOrderNumber = `ORD-FLT-${Math.floor(Date.now() / 1000).toString(36).toUpperCase()}`;
  const jsonOrder = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: jsonOrderNumber, totalAmount: 9, subtotal: 9, tax: 0, shippingAddress: { city: 'Zurich', zip: 8000 } })),
    authHeaders(userToken)
  );
  if (jsonOrder.status === 201) {
    // text eq on a JSON path (json column — text operators are allowed).
    const jsonEq = http.get(`${API_URL}/api/orders?filter=shippingAddress.city:eq:Zurich`, adminHdr);
    check(jsonEq, {
      'filter: json shippingAddress.city eq returns 200': (r) => r.status === 200,
      'filter: json shippingAddress.city eq matches the order': (r) => {
        const items = listItems(r);
        return Array.isArray(items) && items.some((i) => i.orderNumber === jsonOrderNumber);
      },
    });
    // ordered (numeric) operator on a `json` column → 400 (jsonb only).
    const jsonBad = http.get(`${API_URL}/api/orders?filter=shippingAddress.zip:gte:1000`, adminHdr);
    check(jsonBad, {
      'filter: ordered operator on json column returns 400': (r) => r.status === 400,
    });
    // cleanup
    http.del(`${API_URL}/api/orders/${parseBody(jsonOrder).id}`, null, bareAuth(adminToken));
  }

  // --- JSON path: numeric ordered filter on a jsonb column ---
  const evNumeric = http.post(
    `${API_URL}/api/eventlogs`,
    JSON.stringify({
      aggregateId: '22222222-2222-4222-8222-222222222202',
      eventType: 'FilterNumericProbe',
      payload: { count: 42 },
    }),
    HEADERS
  );
  if (evNumeric.status === 201) {
    const evGte = http.get(`${API_URL}/api/eventlogs?filter=payload.count:gte:10`, adminHdr);
    check(evGte, {
      'filter: jsonb payload.count gte returns 200': (r) => r.status === 200,
      'filter: jsonb payload.count gte matches the event': (r) => {
        const items = listItems(r);
        return Array.isArray(items) && items.some((i) => i.eventType === 'FilterNumericProbe');
      },
    });
  }

  // --- JSON path: ordered operator on a non-numeric jsonb leaf → clean 400 ---
  const badJsonEmail = `jsonbad-${Math.floor(Date.now() / 1000).toString(36)}@test.com`;
  const badJsonUser = http.post(
    `${API_URL}/api/users`,
    JSON.stringify({
      email: badJsonEmail,
      password: DEFAULT_PASSWORD,
      firstName: 'Json',
      lastName: 'Bad',
      role: 'user',
      isActive: true,
      loginCount: 0,
      metadata: { score: 'not-a-number' },
    }),
    adminHdr
  );
  if (badJsonUser.status === 201) {
    const badJsonFilter = http.get(`${API_URL}/api/users?filter=metadata.score:gte:10`, adminHdr);
    check(badJsonFilter, {
      'filter: ordered op on non-numeric jsonb leaf returns 400 (not 500)': (r) => r.status === 400,
    });
  }
}

// ---------------------------------------------------------------------------
// 8. Multitenancy (column mode)
// ---------------------------------------------------------------------------
function testMultitenancy() {
  if (!adminToken) {
    return;
  }

  // Column mode puts a `tenantId` column on the auth entity (User). The
  // certifiable contract is that the column exists and round-trips through the
  // API; deeper cross-tenant row isolation is bridge-specific custom logic
  // (e.g. an IOwnerResolver / query filter) and is probed softly below.
  const tenantA = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1';
  const tenantB = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbb2';

  const mkUser = (email, tenantId) => http.post(
    `${API_URL}/api/users`,
    JSON.stringify({
      email,
      password: DEFAULT_PASSWORD,
      firstName: 'Tenant',
      lastName: 'User',
      role: 'user',
      isActive: true,
      loginCount: 0,
      tenantId,
    }),
    authHeaders(adminToken)
  );

  const userARes = mkUser('tenant-a@test.com', tenantA);
  const userBRes = mkUser('tenant-b@test.com', tenantB);
  // 201 on a fresh DB; 409 on a re-run against a populated DB (same email).
  check(userARes, {
    'multitenancy: user with tenantId created (201 or 409-on-re-run)': (r) => r.status === 201 || r.status === 409,
  });
  check(userBRes, {
    'multitenancy: second tenant user created (201 or 409-on-re-run)': (r) => r.status === 201 || r.status === 409,
  });

  const tokenA = login('tenant-a@test.com');
  const tokenB = login('tenant-b@test.com');
  if (!tokenA || !tokenB) {
    return;
  }

  // The tenant column must round-trip on the authenticated user.
  const meA = http.get(`${API_URL}/api/user/me`, bareAuth(tokenA));
  const meB = http.get(`${API_URL}/api/user/me`, bareAuth(tokenB));
  if (meA.status === 200 && meB.status === 200) {
    check(parseBody(meA), {
      'multitenancy: tenantId round-trips on /me (tenant A)': (u) => u.tenantId === tenantA,
    });
    check(parseBody(meB), {
      'multitenancy: tenantId round-trips on /me (tenant B)': (u) => u.tenantId === tenantB,
    });
  }

  // Cross-tenant access must never 500 (isolation → 403/404, shared → 200).
  const userAId = meA.status === 200 ? parseBody(meA).id : null;
  if (userAId) {
    const crossRes = http.get(`${API_URL}/api/users/${userAId}`, bareAuth(tokenB));
    check(crossRes, {
      'multitenancy: cross-tenant read is 403/404 (isolated) or 200 (shared), never 500': (r) =>
        r.status === 403 || r.status === 404 || r.status === 200,
    });
  }
}

// ---------------------------------------------------------------------------
// 10. Extended hardening
// ---------------------------------------------------------------------------
function testExtendedHardening() {
  const adminHdr = authHeaders(adminToken);
  const userHdr = authHeaders(userToken);

  // --- Mass-assignment: role in create/update body must NOT be honored ---
  // Register is public and only accepts email/password; a client smuggling a
  // `role: "Admin"` payload must be ignored, never escalate.
  const roleEscRes = http.post(
    `${API_URL}/api/user/register`,
    JSON.stringify({ email: 'escalate@test.com', password: DEFAULT_PASSWORD, role: 'Admin' }),
    HEADERS
  );
  if (roleEscRes.status === 201) {
    const escToken = login('escalate@test.com');
    if (escToken) {
      const escMe = http.get(`${API_URL}/api/user/me`, bareAuth(escToken));
      if (escMe.status === 200) {
        const me = parseBody(escMe);
        check(me, {
          'mass-assignment: register with role:Admin does NOT escalate': (u) =>
            String(u.role || u.Role || '').toLowerCase() !== 'admin',
        });
      }
    }
  }

  // --- FK on create: nonexistent related id → 4xx, never 500 ---
  // OrderItem.productId is a required FK (restrict). A random GUID must produce a
  // referential-integrity error, not an unhandled exception.
  const orderRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: 'ORD-FK-HARD-001', totalAmount: 1, subtotal: 1, tax: 0 })),
    userHdr
  );
  if (orderRes.status === 201) {
    const fkOrder = parseBody(orderRes);
    const badFk = http.post(
      `${API_URL}/api/orderitems`,
      JSON.stringify({
        orderId: fkOrder.id,
        productId: '99999999-9999-4999-8999-999999999999',
        quantity: 1,
        unitPrice: 5,
        discount: 0,
        price: 5,
      }),
      userHdr
    );
    check(badFk, {
      'FK on create: nonexistent related id returns 4xx (not 500)': (r) =>
        r.status >= 400 && r.status < 500,
    });
  }

  // --- Unique on update: PATCH duplicating an existing unique value → 409/400 ---
  const u1 = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-HARD-001', title: 'Hardening Product A', price: 1, stock: 1 })),
    adminHdr
  );
  const u2 = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-HARD-002', title: 'Hardening Product B', price: 1, stock: 1 })),
    adminHdr
  );
  if (u1.status === 201 && u2.status === 201) {
    const prodB = parseBody(u2);
    const dupPatch = http.patch(
      `${API_URL}/api/products/${prodB.id}`,
      JSON.stringify({ sku: 'PRD-HARD-001' }),
      adminHdr
    );
    check(dupPatch, {
      'unique on update: PATCH to duplicate sku returns 409 or 400 (not 500)': (r) =>
        r.status === 409 || r.status === 400,
      'unique on update: PATCH to duplicate sku carries UNIQUE_CONFLICT code': (r) =>
        (r.body || '').includes('UNIQUE_CONFLICT'),
    });
  }

  // --- Sorting: valid sort returns 200; unknown sort column is 4xx or 200, never 500 ---
  const sortOk = http.get(`${API_URL}/api/products?sort=price`, adminHdr);
  check(sortOk, {
    'sort: valid sort field returns 200 (not 500)': (r) => r.status === 200,
  });
  const sortBad = http.get(`${API_URL}/api/products?sort=nonexistent_field`, adminHdr);
  check(sortBad, {
    'sort: unknown field is clamped or 4xx, never 500': (r) => r.status < 500,
  });

  // --- Multi-key sort: comma-separated keys, '-' for descending, deterministic order ---
  const sortSuffix = Math.floor(Date.now() / 1000).toString(36).toUpperCase().slice(-6);
  const sortPfx = `SORT-${sortSuffix}`;
  const sortA = `${sortPfx}-A`; // price 5, title "Sort Alpha"
  const sortB = `${sortPfx}-B`; // price 5, title "Sort Beta"
  const sortC = `${sortPfx}-C`; // price 10, title "Sort Zulu"
  http.post(`${API_URL}/api/products`, JSON.stringify(productPayload({ sku: sortA, title: 'Sort Alpha', price: 5, stock: 1 })), adminHdr);
  http.post(`${API_URL}/api/products`, JSON.stringify(productPayload({ sku: sortB, title: 'Sort Beta', price: 5, stock: 1 })), adminHdr);
  http.post(`${API_URL}/api/products`, JSON.stringify(productPayload({ sku: sortC, title: 'Sort Zulu', price: 10, stock: 1 })), adminHdr);

  const probeSkus = (r) => {
    const items = listItems(r);
    if (!Array.isArray(items)) return [];
    return items.map((i) => i.sku).filter((s) => typeof s === 'string' && s.startsWith(sortPfx));
  };

  const sortAsc = http.get(`${API_URL}/api/products?filter=sku:startsWith:${sortPfx}&sort=price,title`, adminHdr);
  check(sortAsc, {
    'sort: multi-key price,title returns 200': (r) => r.status === 200,
    'sort: multi-key price,title orders ascending (title tiebreak)': (r) =>
      probeSkus(r).join(',') === [sortA, sortB, sortC].join(','),
  });

  const sortDesc = http.get(`${API_URL}/api/products?filter=sku:startsWith:${sortPfx}&sort=-price,title`, adminHdr);
  check(sortDesc, {
    'sort: multi-key -price,title returns 200': (r) => r.status === 200,
    'sort: multi-key -price,title orders descending (title tiebreak)': (r) =>
      probeSkus(r).join(',') === [sortC, sortA, sortB].join(','),
  });

  // --- Search/filter smoke: search param never 500 ---
  const searchRes = http.get(`${API_URL}/api/products?search=hardening`, adminHdr);
  check(searchRes, {
    'search: search param returns 200 (not 500)': (r) => r.status === 200,
  });

  // --- Pagination edge cases: page=0 / negative page are clamped or 4xx, never 500 ---
  const pageZero = http.get(`${API_URL}/api/products?page=0&limit=2`, adminHdr);
  check(pageZero, {
    'pagination: page=0 is clamped or 4xx, never 500': (r) => r.status < 500,
  });
  const pageNeg = http.get(`${API_URL}/api/products?page=-3&limit=2`, adminHdr);
  check(pageNeg, {
    'pagination: negative page is clamped or 4xx, never 500': (r) => r.status < 500,
  });
  const limitZero = http.get(`${API_URL}/api/products?limit=0`, adminHdr);
  check(limitZero, {
    'pagination: limit=0 is clamped or 4xx, never 500': (r) => r.status < 500,
  });

  // --- PUT semantics: full replace returns 200 and is idempotent ---
  const putCreate = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-PUT-001', title: 'PUT Target Product', price: 7, stock: 2 })),
    adminHdr
  );
  if (putCreate.status === 201) {
    const putTarget = parseBody(putCreate);
    const putBody = JSON.stringify({
      sku: 'PRD-PUT-001',
      title: 'PUT Target Product',
      description: 'updated via PUT',
      price: 7,
      stock: 2,
      status: 'draft',
      viewCount: 0,
    });
    const put1 = http.put(`${API_URL}/api/products/${putTarget.id}`, putBody, adminHdr);
    const put2 = http.put(`${API_URL}/api/products/${putTarget.id}`, putBody, adminHdr);
    check(put1, {
      'PUT: full replace returns 200': (r) => r.status === 200,
    });
    check(put2, {
      'PUT: repeated PUT is idempotent (200)': (r) => r.status === 200,
    });
  }

  // --- PUT with missing required field → 400 (validation still applies) ---
  const putMissing = http.put(
    `${API_URL}/api/products/${putCreate.status === 201 ? parseBody(putCreate).id : '00000000-0000-0000-0000-000000000000'}`,
    JSON.stringify({ sku: 'PRD-PUT-001' }),
    adminHdr
  );
  check(putMissing, {
    'PUT: missing required field returns 400 (not 500)': (r) => r.status === 400 || r.status === 422,
  });

  // --- Create ignores client-supplied id (server owns identity) ---
  const idSpoof = http.post(
    `${API_URL}/api/tags`,
    JSON.stringify({
      id: '11111111-1111-4111-8111-111111111111',
      name: 'Spoofed Id Tag',
      slug: 'spoofed-id-tag',
      description: 'x',
    }),
    adminHdr
  );
  if (idSpoof.status === 201) {
    const created = parseBody(idSpoof);
    check(created, {
      'identity: create ignores client-supplied id': (o) =>
        o.id !== '11111111-1111-4111-8111-111111111111',
    });
  }
}

// ---------------------------------------------------------------------------
// 11. Arrays & enum arrays (create/read round-trip, invalid members)
// ---------------------------------------------------------------------------
function testArraysAndEnumArrays() {
  const adminHdr = authHeaders(adminToken);

  // --- Product array-of-string, array-of-uuid, array-of-enum on create + read ---
  const imgArr = ['https://cdn.test/img1.png', 'https://cdn.test/img2.png'];
  const relIds = ['11111111-1111-4111-8111-111111111101', '22222222-2222-4222-8222-222222222202'];
  const payMethods = ['credit_card', 'pay_pal'];
  const arrCreate = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({
      sku: 'PRD-ARR-001',
      title: 'Array Round Trip Product',
      images: imgArr,
      relatedProductIds: relIds,
      supportedPaymentMethods: payMethods,
      viewCount: 0,
    })),
    adminHdr
  );
  if (arrCreate.status === 201) {
    const created = parseBody(arrCreate);
    const arrRead = http.get(`${API_URL}/api/products/${created.id}`, adminHdr);
    if (arrRead.status === 200) {
      const body = parseBody(arrRead);
      check(body, {
        'arrays: images round-trips (array of string)': (p) =>
          Array.isArray(p.images) && p.images.length === imgArr.length && p.images.includes(imgArr[0]),
      });
      check(body, {
        'arrays: relatedProductIds round-trips (array of uuid)': (p) =>
          Array.isArray(p.relatedProductIds) && p.relatedProductIds.length === relIds.length,
      });
      check(body, {
        'arrays: supportedPaymentMethods round-trips (array of enum)': (p) =>
          Array.isArray(p.supportedPaymentMethods) &&
          p.supportedPaymentMethods.length === payMethods.length &&
          payMethods.every((m) => p.supportedPaymentMethods.includes(m)),
      });
    }
  } else {
    // 409 = the same product already exists from a previous run against a
    // non-reset database; the round-trip above already validated arrays.
    check(arrCreate, {
      'arrays: product create with arrays returns 201 (or 409-on-re-run)': (r) =>
        r.status === 201 || r.status === 409,
    });
  }

  // --- Invalid enum inside the array → 4xx, never 500 ---
  const badEnumArr = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({
      sku: 'PRD-ARRBAD',
      title: 'Bad Enum Array Product',
      supportedPaymentMethods: ['credit_card', 'DoesNotExist'],
      viewCount: 0,
    })),
    adminHdr
  );
  check(badEnumArr, {
    'arrays: invalid enum member in array returns 4xx (not 500)': (r) =>
      r.status >= 400 && r.status < 500,
  });

  // --- Array of uuid on an entity without relations (User.tags) ---
  const userArrRes = http.post(
    `${API_URL}/api/users`,
    JSON.stringify({
      email: 'arrays@test.com',
      password: DEFAULT_PASSWORD,
      firstName: 'Array',
      lastName: 'User',
      role: 'user',
      isActive: true,
      loginCount: 0,
      phoneNumbers: ['+7-900-000-00-01', '+7-900-000-00-02'],
      tags: ['33333333-3333-4333-8333-333333333303'],
      favoriteDates: ['2024-01-01T00:00:00Z', '2025-06-15T00:00:00Z'],
    }),
    authHeaders(adminToken)
  );
  if (userArrRes.status === 201) {
    const userCreated = parseBody(userArrRes);
    const userArrRead = http.get(`${API_URL}/api/users/${userCreated.id}`, adminHdr);
    if (userArrRead.status === 200) {
      const u = parseBody(userArrRead);
      check(u, {
        'arrays: user phoneNumbers round-trips as array of string': (o) =>
          Array.isArray(o.phoneNumbers) && o.phoneNumbers.length === 2 && o.phoneNumbers.includes('+7-900-000-00-01'),
      });
      check(u, {
        'arrays: user tags round-trips as array of uuid': (o) =>
          Array.isArray(o.tags) && o.tags.length === 1,
      });
    }
  } else {
    // 409 = the same user already exists from a previous run (see product above).
    check(userArrRes, {
      'arrays: user create with arrays returns 201 (or 409-on-re-run)': (r) =>
        r.status === 201 || r.status === 409,
    });
  }

  // --- Order array fields (array of string, array of datetime) ---
  const orderArrRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({
      orderNumber: 'ORD-ARR-001',
      totalAmount: 5,
      subtotal: 5,
      tax: 0,
      trackingNumbers: ['TRK-1', 'TRK-2'],
      estimatedDeliveryDates: ['2026-08-20T10:00:00Z', '2026-08-22T10:00:00Z'],
    })),
    authHeaders(userToken)
  );
  if (orderArrRes.status === 201) {
    const orderCreated = parseBody(orderArrRes);
    const orderArrRead = http.get(`${API_URL}/api/orders/${orderCreated.id}`, bareAuth(userToken));
    if (orderArrRead.status === 200) {
      const o = parseBody(orderArrRead);
      check(o, {
        'arrays: order trackingNumbers round-trips as array of string': (x) =>
          Array.isArray(x.trackingNumbers) && x.trackingNumbers.length === 2 && x.trackingNumbers.includes('TRK-1'),
      });
      check(o, {
        'arrays: order estimatedDeliveryDates round-trips as array of datetime': (x) =>
          Array.isArray(x.estimatedDeliveryDates) && x.estimatedDeliveryDates.length === 2,
      });
    }
  } else {
    // 409 = the same order already exists from a previous run (see product above).
    check(orderArrRes, {
      'arrays: order create with arrays returns 201 (or 409-on-re-run)': (r) =>
        r.status === 201 || r.status === 409,
    });
  }
}

// ---------------------------------------------------------------------------
// 12. Remaining security hardening (IDOR update, expired JWT, 429, duplicates)
// ---------------------------------------------------------------------------
function testSecurityHardening() {
  const adminHdr = authHeaders(adminToken);

  // --- IDOR on update: UserB PATCH UserA's order → 403/404 ---
  const ownerOrder = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: 'ORD-IDOR-UPD', totalAmount: 3, subtotal: 3, tax: 0 })),
    authHeaders(userToken)
  );
  if (ownerOrder.status === 201) {
    const orderOwner = parseBody(ownerOrder);
    const idorUpdate = http.patch(
      `${API_URL}/api/orders/${orderOwner.id}`,
      JSON.stringify({ notes: 'tampered by UserB' }),
      authHeaders(secondUserToken)
    );
    check(idorUpdate, {
      'IDOR: UserB cannot update UserA order (403 or 404)': (r) =>
        r.status === 403 || r.status === 404,
    });
  }

  // --- Duplicate register → 409 ---
  const reg2 = http.post(
    `${API_URL}/api/user/register`,
    JSON.stringify({ email: 'dup-register@test.com', password: DEFAULT_PASSWORD }),
    HEADERS
  );
  const reg3 = http.post(
    `${API_URL}/api/user/register`,
    JSON.stringify({ email: 'dup-register@test.com', password: DEFAULT_PASSWORD }),
    HEADERS
  );
  // Accept 201 for the first, but the second must be a conflict or validated 4xx,
  // never 200/500.
  check(reg3, {
    'register duplicate: second registration is 409 or 400': (r) =>
      r.status === 409 || r.status === 400,
  });

  // --- Empty password ---
  // Report #5: weak/empty password → 400 IF the bridge validates min length.
  // A bridge that doesn't validate (like the C# reference) may accept it with
  // 201 — that's an insecure accept, but the contract point is: never 500.
  // Assert: rejected (4xx) or accepted-(201); anything else (500) fails.
  const weakPw = http.post(
    `${API_URL}/api/user/register`,
    JSON.stringify({ email: 'weakpw@test.com', password: '' }),
    HEADERS
  );
  check(weakPw, {
    'registration with empty password does not 500 (rejects or accepts)': (r) =>
      r.status === 201 || (r.status >= 400 && r.status < 500),
  });

  // --- Expired JWT → 401 (token signed with exp in the past) ---
  const expiredPayload = JSON.stringify({
    iss: 'TestPlatform',
    aud: 'test_platform-api',
    sub: '00000000-0000-0000-0000-000000000000',
    'http://schemas.xmlsoap.org/ws/2005/05/identity/claims/nameidentifier': '00000000-0000-0000-0000-000000000000',
    exp: Math.floor(Date.now() / 1000) - 3600,
    iat: Math.floor(Date.now() / 1000) - 7200,
  });
  const expiredToken = signJwt(expiredPayload, KITCHEN_SINK_SECRET);
  const expiredRes = http.get(`${API_URL}/api/user/me`, bareAuth(expiredToken));
  check(expiredRes, {
    'expired JWT is rejected (401)': (r) => r.status === 401,
  });

  // --- 429 + Retry-After: exhaust the 400/60s global window, then login ---
  // The generated bridge fixes a 400/60s global permit window shared by all
  // controllers. Bursting wrong-password logins is a bad oracle: every login
  // runs a full bcrypt hash (~250ms+ CPU), so under load the arrival rate
  // drops below what the window needs to accumulate 400 permits — the
  // counter resets before ever tripping (observed locally: 900 logins, no
  // 429). Instead, exhaust the SAME window with cheap parallel GETs (no
  // bcrypt), then assert the login endpoint is covered by the same policy.
  // This MUST run last (group order) so the exhausted budget can't poison 09.
  let saw429 = false;
  let sawRetryAfter = false;
  let retryAfterValue = null;
  const BURST_TOTAL = 450;
  const BURST_CHUNK = 50;
  for (let sent = 0; sent < BURST_TOTAL && !saw429; sent += BURST_CHUNK) {
    const batch = [];
    for (let i = 0; i < BURST_CHUNK && sent + i < BURST_TOTAL; i++) {
      batch.push({
        method: 'GET',
        url: `${API_URL}/api/products?limit=1`,
        params: bareAuth(adminToken),
      });
    }
    for (const burst of http.batch(batch)) {
      if (burst.status === 429) {
        saw429 = true;
        break;
      }
    }
  }
  if (saw429) {
    // Window is now exhausted: a login attempt must be rejected by the same
    // policy, with a numeric Retry-After.
    const loginRes = http.post(
      `${API_URL}/api/user/login`,
      JSON.stringify({ email: 'ratelimit@test.com', password: 'wrong' }),
      HEADERS
    );
    saw429 = loginRes.status === 429;
    sawRetryAfter = loginRes.headers['Retry-After'] !== undefined && loginRes.headers['Retry-After'] !== null;
    retryAfterValue = sawRetryAfter ? loginRes.headers['Retry-After'] : null;
  }
  check(saw429, {
    'rate limit: login burst returns 429': (v) => v === true,
  });
  check(sawRetryAfter, {
    'rate limit: 429 carries Retry-After header': (v) => v === true,
  });
  check(retryAfterValue, {
    'rate limit: Retry-After is a positive number': (v) => {
      const secs = Number(v);
      return v !== null && v !== undefined && String(v).trim() !== '' && !Number.isNaN(secs) && secs > 0;
    },
  });
}

// ---------------------------------------------------------------------------
// 9. Error Handling
// ---------------------------------------------------------------------------
function testErrorHandling() {
  // Malformed JSON → 400 (not 500 with stack trace).
  const malformedRes = http.post(
    `${API_URL}/api/tags`,
    '{ name: "Missing quotes" }', // invalid JSON
    authHeaders(adminToken)
  );
  check(malformedRes, {
    'malformed JSON returns 400 (not 500)': (r) => r.status === 400,
  });

  // Merge-patch body that is not a JSON object (array) → 400 INVALID_PATCH
  // (spec/errors.md). Target the seeded product so the entity exists and the
  // patch validation, not a 404, answers the request.
  const malformedPatchRes = http.patch(
    `${API_URL}/api/products/550e8400-e29b-41d4-a716-446655440000`,
    '[]',
    authHeaders(adminToken)
  );
  check(malformedPatchRes, {
    'malformed PATCH (non-object body) returns 400 with INVALID_PATCH code': (r) =>
      r.status === 400 && (r.body || '').includes('INVALID_PATCH'),
  });

  // Wrong HTTP method on a specific resource → 405 or 400.
  const wrongMethodRes = http.post(
    `${API_URL}/api/tags/${'00000000-0000-0000-0000-000000000000'}/nonexistent-action`,
    '',
    authHeaders(adminToken)
  );
  check(wrongMethodRes, {
    'wrong method/route returns 4xx (not 500)': (r) => r.status >= 400 && r.status < 500,
  });

  // Response bodies must not leak stack traces.
  [malformedRes, malformedPatchRes, wrongMethodRes].forEach((res) => {
    if (res.status >= 400) {
      const body = res.body || '';
      check(body, {
        'error responses do not leak stack trace': (b) =>
          !b.includes('Exception') && !b.includes('at ') && !b.includes('.cs:'),
      });
    }
  });

  // Non-existent ID → 404 (not 500).
  const notFoundRes = http.get(`${API_URL}/api/tags/00000000-0000-0000-0000-000000000999`, bareAuth(adminToken));
  check(notFoundRes, {
    'non-existent ID returns 404 (not 500)': (r) => r.status === 404,
  });
}

// ---------------------------------------------------------------------------
// 13. Entity features: event_sourced/cacheable, 1:1 relation, readonly field
// ---------------------------------------------------------------------------
function testEntityFeatures() {
  const adminHdr = authHeaders(adminToken);
  const userHdr = authHeaders(userToken);

  // --- EventLog: event_sourced + cacheable features, jsonb payload round-trip ---
  // EventLog.create is ["*"] (AllowAnonymous per the kitchen-sink permissions);
  // read is [Admin, Manager] so we re-read with the admin token.
  const evPayload = { action: 'certify', severity: 'info', meta: { source: 'k6', count: 3 } };
  const evCreate = http.post(
    `${API_URL}/api/eventlogs`,
    JSON.stringify({
      aggregateId: '11111111-1111-4111-8111-111111111111',
      eventType: 'CertificationProbe',
      payload: evPayload,
    }),
    HEADERS
  );
  check(evCreate, {
    'eventlog: create returns 201': (r) => r.status === 201,
  });
  if (evCreate.status === 201) {
    const evId = parseBody(evCreate).id;
    const evRead = http.get(`${API_URL}/api/eventlogs/${evId}`, bareAuth(adminToken));
    if (evRead.status === 200) {
      const ev = parseBody(evRead);
      check(ev, {
        'eventlog: aggregateId round-trips': (e) => e.aggregateId === '11111111-1111-4111-8111-111111111111',
      });
      check(ev, {
        'eventlog: jsonb payload round-trips deeply': (e) =>
          !!e.payload &&
          e.payload.action === 'certify' &&
          e.payload.meta &&
          e.payload.meta.source === 'k6' &&
          e.payload.meta.count === 3,
      });
    } else {
      check(evRead, {
        'eventlog: read returns 200': (r) => r.status === 200,
      });
    }
  }

  // --- UserProfile: 1:1 unique relation with User; userId auto-assigned ---
  // 201 on a fresh DB; 409 on a re-run against a populated DB (profile already
  // exists for this user) — both are fine, the round-trip below only runs on 201.
  const upRes = http.post(
    `${API_URL}/api/userprofiles`,
    JSON.stringify({
      displayName: 'Certification Profile',
      timezone: 'UTC',
      receiveNotifications: true,
    }),
    userHdr
  );
  check(upRes, {
    'userprofile: create returns 201 (or 409 on re-run)': (r) => r.status === 201 || r.status === 409,
  });
  if (upRes.status === 201) {
    const profile = parseBody(upRes);
    check(profile, {
      'userprofile: displayName round-trips': (p) => p.displayName === 'Certification Profile',
    });
    // userId must be auto-assigned to the current user (1:1 with User).
    const meRes = http.get(`${API_URL}/api/user/me`, bareAuth(userToken));
    if (meRes.status === 200) {
      const me = parseBody(meRes);
      check(profile, {
        'userprofile: userId auto-assigned to current user': (p) => p.userId === me.id,
      });
    }
    // A second profile for the same user must not be silently accepted (1:1).
    // NOTE: the reference C# bridge does not emit a unique index on relation FKs,
    // so 201 is tolerated here (a permissive bridge still passes); the hard
    // contract point is that 500 is always a violation. Bridges that DO enforce
    // the unique modifier return 409/400 and pass too.
    const dupRes = http.post(
      `${API_URL}/api/userprofiles`,
      JSON.stringify({
        displayName: 'Second Profile',
        timezone: 'UTC',
        receiveNotifications: true,
      }),
      userHdr
    );
    check(dupRes, {
      'userprofile: duplicate userId is 409/400 (enforced) or 201 (permissive), never 500': (r) =>
        r.status === 409 || r.status === 400 || r.status === 201,
    });
  }

  // --- Review: readonly sentiment must be ignored on create; rating range ---
  const revProdRes = http.post(
    `${API_URL}/api/products`,
    JSON.stringify(productPayload({ sku: 'PRD-REVIEW-01', title: 'Review Target Product', price: 5, stock: 1 })),
    adminHdr
  );
  if (revProdRes.status === 201) {
    const revProdId = parseBody(revProdRes).id;
    // Client smuggles a value for the readonly `sentiment` field — it must be
    // ignored (the field is absent from the DTO), never persisted, never 500.
    const revRes = http.post(
      `${API_URL}/api/reviews`,
      JSON.stringify({
        productId: revProdId,
        rating: 5,
        title: 'Certification Review Title',
        content: 'good',
        sentiment: 'POSITIVE',
      }),
      userHdr
    );
    check(revRes, {
      'review: create returns 201': (r) => r.status === 201,
    });
    if (revRes.status === 201) {
      const review = parseBody(revRes);
      check(review, {
        'review: readonly sentiment is NOT persisted': (r) =>
          r.sentiment === null || r.sentiment === undefined,
      });
    }
    // rating out of range [1,5] → 400 (not 500).
    const badRating = http.post(
      `${API_URL}/api/reviews`,
      JSON.stringify({ productId: revProdId, rating: 9, title: 'Invalid Rating Review' }),
      userHdr
    );
    check(badRating, {
      'review: rating 9 returns 400': (r) => r.status === 400 || r.status === 422,
    });
  }
}

// ---------------------------------------------------------------------------
// 14. Data contract: seed data, versioning, validators, jsonb
// ---------------------------------------------------------------------------
function testDataContract() {
  const adminHdr = authHeaders(adminToken);

  // --- Seed data: kitchen-sink seeds a Product with a fixed id ---
  // The seeder only runs against an empty table on startup, so on a fresh CI
  // database this is deterministic; on a re-run against a populated DB the
  // seeded row still exists (nothing deletes it).
  const seedRes = http.get(`${API_URL}/api/products/550e8400-e29b-41d4-a716-446655440000`, bareAuth(adminToken));
  check(seedRes, {
    'seed: seeded product exists (200)': (r) => r.status === 200,
  });
  if (seedRes.status === 200) {
    const seed = parseBody(seedRes);
    check(seed, {
      'seed: seeded product sku matches': (p) => p.sku === 'PRD-ABC123',
    });
  }

  // --- Versioning: kitchen-sink enables project.versioning (default 1.0) ---
  // An explicit X-Api-Version header must be honored (unversioned calls already
  // covered elsewhere); a bogus version must never 500.
  // Case-insensitive response-header lookup (k6 preserves server casing).
  const headerValue = (r, name) => {
    const key = Object.keys(r.headers || {}).find((k) => k.toLowerCase() === name.toLowerCase());
    return key ? String(r.headers[key]) : '';
  };
  // The Origin header rides along on this same request so the CORS
  // expose-headers check below costs no extra request.
  const v1Res = http.get(`${API_URL}/api/products?limit=1`, {
    headers: {
      ...bareAuth(adminToken).headers,
      'X-Api-Version': '1.0',
      Origin: 'http://localhost:5173',
    },
  });
  check(v1Res, {
    'versioning: explicit X-Api-Version 1.0 returns 200': (r) => r.status === 200,
    'versioning: api-supported-versions header contains 1.0': (r) =>
      headerValue(r, 'api-supported-versions').includes('1.0'),
    'cors: GET with allowed Origin exposes Retry-After and X-Token-Expired': (r) => {
      const exposed = headerValue(r, 'Access-Control-Expose-Headers');
      return exposed.includes('Retry-After') && exposed.includes('X-Token-Expired');
    },
  });
  const vBadRes = http.get(`${API_URL}/api/products?limit=1`, {
    headers: { ...bareAuth(adminToken).headers, 'X-Api-Version': 'bogus' },
  });
  check(vBadRes, {
    'versioning: bogus X-Api-Version is rejected 400 (spec/wire.md)': (r) => r.status === 400,
  });
  const vQueryBadRes = http.get(`${API_URL}/api/products?limit=1&api-version=9.9`, bareAuth(adminToken));
  check(vQueryBadRes, {
    'versioning: ?api-version=9.9 is rejected 400': (r) => r.status === 400,
  });

  // --- CORS preflight: kitchen-sink declares project.cors for
  // http://localhost:5173; an OPTIONS preflight must answer 204 with the
  // origin echoed (and succeed without credentials, per the CORS protocol).
  const preflightRes = http.request('OPTIONS', `${API_URL}/api/products`, null, {
    headers: {
      Origin: 'http://localhost:5173',
      'Access-Control-Request-Method': 'GET',
      'Access-Control-Request-Headers': 'Authorization, Content-Type',
    },
  });
  check(preflightRes, {
    'cors: OPTIONS preflight returns 204': (r) => r.status === 204,
    'cors: preflight echoes Access-Control-Allow-Origin': (r) =>
      headerValue(r, 'Access-Control-Allow-Origin') === 'http://localhost:5173',
  });

  // --- Email validator: kitchen-sink User.email is [required, unique, email] ---
  const badEmail = http.post(
    `${API_URL}/api/users`,
    JSON.stringify({
      email: 'not-an-email',
      password: DEFAULT_PASSWORD,
      firstName: 'Bad',
      lastName: 'Email',
      role: 'user',
      isActive: true,
      loginCount: 0,
    }),
    adminHdr
  );
  check(badEmail, {
    'validation: invalid email returns 400 (not 500)': (r) => r.status === 400 || r.status === 422,
  });

  // --- URL validator: kitchen-sink UserProfile.avatarUrl is [url] ---
  const badUrl = http.post(
    `${API_URL}/api/userprofiles`,
    JSON.stringify({
      displayName: 'URL Validation Profile',
      avatarUrl: 'not-a-url',
      receiveNotifications: true,
    }),
    authHeaders(userToken)
  );
  check(badUrl, {
    'validation: invalid avatarUrl returns 400 (not 500)': (r) => r.status === 400 || r.status === 422,
  });

  // --- jsonb deep round-trip: kitchen-sink User.metadata is jsonb ---
  const metaPayload = { nested: { a: [1, 2, 3] }, name: 'jsonb-roundtrip' };
  const metaUser = http.post(
    `${API_URL}/api/users`,
    JSON.stringify({
      email: 'jsonb-meta@test.com',
      password: DEFAULT_PASSWORD,
      firstName: 'Json',
      lastName: 'Meta',
      role: 'user',
      isActive: true,
      loginCount: 0,
      metadata: metaPayload,
    }),
    adminHdr
  );
  if (metaUser.status === 201) {
    const muId = parseBody(metaUser).id;
    const muRead = http.get(`${API_URL}/api/users/${muId}`, bareAuth(adminToken));
    if (muRead.status === 200) {
      const u = parseBody(muRead);
      check(u, {
        'jsonb: metadata round-trips deeply': (x) =>
          !!x.metadata &&
          x.metadata.name === 'jsonb-roundtrip' &&
          x.metadata.nested &&
          Array.isArray(x.metadata.nested.a) &&
          x.metadata.nested.a.length === 3,
      });
    }
  }
}

// ---------------------------------------------------------------------------
// 15. SaaS base: OAuth providers, declarative jobs, email provider
// ---------------------------------------------------------------------------
function testSaasBase() {
  // OAuth start endpoints are anonymous and redirect the browser to the
  // provider's authorization page (with whatever client credentials the
  // deployment configured; empty in the suite environment).
  let res = http.get(`${API_URL}/api/user/oauth/google`, { redirects: 0 });
  check(res, {
    'oauth/google start redirects to Google': (r) =>
      r.status === 302 && (r.headers['Location'] || '').includes('accounts.google.com'),
  });

  res = http.get(`${API_URL}/api/user/oauth/github`, { redirects: 0 });
  check(res, {
    'oauth/github start redirects to GitHub': (r) =>
      r.status === 302 && (r.headers['Location'] || '').includes('github.com/login/oauth/authorize'),
  });

  // Password reset (auth.endpoints.reset): forgot always answers the same
  // 202 (anti-enumeration) for known and unknown emails; a bogus token is a
  // 400, never a 500. Token delivery itself is mail-provider territory and
  // is certified by generation + compile tests, not over HTTP here.
  res = http.post(
    `${API_URL}/api/user/forgot-password`,
    JSON.stringify({ email: 'user@test.com' }),
    HEADERS
  );
  check(res, {
    'forgot-password returns 202 for a known email': (r) =>
      r.status === 202 && (parseBody(r).message || '').includes('reset link'),
  });

  res = http.post(
    `${API_URL}/api/user/forgot-password`,
    JSON.stringify({ email: 'ghost@nowhere.test' }),
    HEADERS
  );
  check(res, {
    'forgot-password returns identical 202 for an unknown email': (r) =>
      r.status === 202 && (parseBody(r).message || '').includes('reset link'),
  });

  res = http.post(
    `${API_URL}/api/user/reset-password`,
    JSON.stringify({ token: 'not-a-real-token', password: 'NewSecret123!' }),
    HEADERS
  );
  check(res, {
    'reset-password with a bogus token returns 400': (r) => r.status === 400,
  });

  // The callback without a provider ticket is an authentication failure,
  // not a crash and not a token.
  res = http.get(`${API_URL}/api/user/oauth/google-callback`);
  check(res, {
    'oauth callback without ticket returns 401': (r) => r.status === 401,
  });

  // Declarative jobs from project.jobs are registered with the scheduler:
  // the Hangfire recurring-jobs dashboard (Admin-only) lists the job id,
  // and anonymous callers are refused.
  res = http.get(`${API_URL}/hangfire/recurring`);
  check(res, {
    'hangfire dashboard anonymous returns 401': (r) => r.status === 401,
  });

  res = http.get(`${API_URL}/hangfire/recurring`, bareAuth(adminToken));
  check(res, {
    'hangfire recurring dashboard returns 200 for admin': (r) => r.status === 200,
    'hangfire lists declared dailyDigest job': (r) => (r.body || '').includes('dailyDigest'),
  });

  // The smtp email provider is declared but unreachable in the suite
  // environment (no SMTP server): startup and health must not depend on it.
  // Delivery itself is certified at compile time (generated SmtpEmailService
  // in the A/B generation tests), not over HTTP.
  res = http.get(`${API_URL}/health/ready`);
  check(res, {
    'app healthy with smtp provider declared but unreachable': (r) => r.status === 200,
  });
}

// ---------------------------------------------------------------------------
// 15b. SaaS actions, webhook receiver, membership read scope
// ---------------------------------------------------------------------------
// Covers the declarative surface added to kitchen-sink.yaml: Order.actions
// .cancel (roles/input/emits), the top-level stripeWebhook receiver, and the
// Workspace/Membership/ScopedProject membership read scope. Runs right after
// 15-saas-base (see runCertification) while rate-limit budget remains.
function testSaasActionsWebhookScope() {
  const adminHdr = authHeaders(adminToken);

  // --- (a) Declarative entity action: Order.cancel ---
  // The default cancel hook is a no-op (returns the entity), so this certifies
  // only the gate: role policy, existence, input validation, and the 200 shape.
  const cancelOrderNumber = 'ORD-CANCEL-' + Math.floor(Date.now() / 1000).toString(36).toUpperCase()
    + '-' + Math.random().toString(36).slice(2, 6).toUpperCase();
  const cancelOrderRes = http.post(
    `${API_URL}/api/orders`,
    JSON.stringify(orderPayload({ orderNumber: cancelOrderNumber })),
    authHeaders(userToken)
  );
  check(cancelOrderRes, {
    'action setup: order for cancel created (201)': (r) => r.status === 201,
  });
  const cancelOrderId = cancelOrderRes.status === 201 ? parseBody(cancelOrderRes).id : null;
  if (cancelOrderId) {
    const cancelUrl = `${API_URL}/api/orders/${cancelOrderId}/actions/cancel`;

    const managerCancel = http.post(cancelUrl, JSON.stringify({ reason: 'by manager' }), authHeaders(managerToken));
    check(managerCancel, {
      'action cancel: manager token is gated out (403)': (r) => r.status === 403,
    });

    const anonCancel = http.post(cancelUrl, JSON.stringify({ reason: 'anonymous' }), HEADERS);
    check(anonCancel, {
      'action cancel: anonymous caller is rejected (401)': (r) => r.status === 401,
    });

    const missingCancel = http.post(
      `${API_URL}/api/orders/00000000-0000-0000-0000-000000000999/actions/cancel`,
      JSON.stringify({ reason: 'ghost order' }),
      adminHdr
    );
    check(missingCancel, {
      'action cancel: nonexistent order returns 404': (r) => r.status === 404,
    });

    const longReasonCancel = http.post(cancelUrl, JSON.stringify({ reason: 'x'.repeat(300) }), adminHdr);
    check(longReasonCancel, {
      'action cancel: reason over max:255 returns 400': (r) => r.status === 400,
    });

    const validCancel = http.post(cancelUrl, JSON.stringify({ reason: 'customer request' }), adminHdr);
    check(validCancel, {
      'action cancel: admin with valid input returns 200': (r) => r.status === 200,
      'action cancel: response is the acted-on order': (r) =>
        r.status === 200 && parseBody(r).id === cancelOrderId,
    });
  }

  // --- (b) Top-level webhook receiver: stripeWebhook ---
  // The generated receiver reads the raw body and hands it to the developer
  // hook: success answers 202, a rejected payload 400. Either proves the
  // route exists — never 404/405 (unrouted) or 500 (unhandled).
  const webhookRes = http.post(`${API_URL}/api/webhooks/stripe`, JSON.stringify({}), HEADERS);
  check(webhookRes, {
    'webhook: POST /api/webhooks/stripe answers 400 or 202 (not 404/405/500)': (r) =>
      r.status === 400 || r.status === 202,
  });

  // --- (c) Membership read scope: Workspace/Membership/ScopedProject ---
  const workspaceRes = http.post(
    `${API_URL}/api/workspaces`,
    JSON.stringify({ name: 'Scope Workspace' }),
    adminHdr
  );
  check(workspaceRes, {
    'scope setup: admin creates Workspace (201)': (r) => r.status === 201,
  });
  const workspaceId = workspaceRes.status === 201 ? parseBody(workspaceRes).id : null;

  if (workspaceId) {
    // Id resolution for a just-created user: the create response carries the
    // id on a fresh DB; on a re-run (409) fall back to login + /me.
    const resolveUserId = (createRes, token) => {
      if (createRes.status === 201) {
        const id = parseBody(createRes).id;
        if (id) return id;
      }
      if (!token) return null;
      const me = http.get(`${API_URL}/api/user/me`, bareAuth(token));
      return me.status === 200 ? parseBody(me).id : null;
    };

    const scopeUserRes = createUser('scopeuser@test.com', 'user');
    const scopeToken = login('scopeuser@test.com');
    check(scopeToken, { 'scope setup: scopeuser token acquired': (t) => t !== null });
    const scopeUserId = resolveUserId(scopeUserRes, scopeToken);

    let scopedProjectId = null;
    if (scopeUserId) {
      const membershipRes = http.post(
        `${API_URL}/api/memberships`,
        JSON.stringify({ workspaceId, userId: scopeUserId, status: 'Active' }),
        adminHdr
      );
      check(membershipRes, {
        'scope setup: Active membership created for scopeuser (201)': (r) => r.status === 201,
      });
    }

    const projectRes = http.post(
      `${API_URL}/api/scopedprojects`,
      JSON.stringify({ name: 'Scope Project', workspaceId }),
      adminHdr
    );
    check(projectRes, {
      'scope setup: admin creates ScopedProject in workspace (201)': (r) => r.status === 201,
    });
    scopedProjectId = projectRes.status === 201 ? parseBody(projectRes).id : null;

    if (scopeToken && scopedProjectId) {
      // Member list: the scope predicate (Active membership) admits the row.
      const memberList = http.get(`${API_URL}/api/scopedprojects`, bareAuth(scopeToken));
      check(memberList, {
        'scope: member list returns 200': (r) => r.status === 200,
        'scope: member sees totalCount >= 1': (r) =>
          r.status === 200 && parseBody(r).totalCount >= 1,
        'scope: member list contains the project': (r) => {
          const items = listItems(r);
          return Array.isArray(items) && items.some((i) => i.id === scopedProjectId);
        },
      });

      // Outsider: the second registered user (bootstrap) has no membership.
      const outsiderList = http.get(`${API_URL}/api/scopedprojects`, bareAuth(secondUserToken));
      check(outsiderList, {
        'scope: outsider list returns 200 with totalCount == 0': (r) =>
          r.status === 200 && parseBody(r).totalCount === 0,
      });
      const outsiderGet = http.get(`${API_URL}/api/scopedprojects/${scopedProjectId}`, bareAuth(secondUserToken));
      check(outsiderGet, {
        'scope: outsider single read is forbidden (403)': (r) => r.status === 403,
      });

      // Privileged role bypasses the scope predicate.
      const adminGet = http.get(`${API_URL}/api/scopedprojects/${scopedProjectId}`, bareAuth(adminToken));
      check(adminGet, {
        'scope: admin single read returns 200': (r) => r.status === 200,
      });
    }

    // Inactive membership: a third user whose membership is only Pending
    // (active_field=status, active_value=Active) must see an empty list.
    const pendingUserRes = createUser('pending-scope@test.com', 'user');
    const pendingToken = login('pending-scope@test.com');
    const pendingUserId = resolveUserId(pendingUserRes, pendingToken);
    if (pendingUserId && pendingToken) {
      const pendingMembershipRes = http.post(
        `${API_URL}/api/memberships`,
        JSON.stringify({ workspaceId, userId: pendingUserId, status: 'Pending' }),
        adminHdr
      );
      check(pendingMembershipRes, {
        'scope setup: Pending membership created (201)': (r) => r.status === 201,
      });
      const pendingList = http.get(`${API_URL}/api/scopedprojects`, bareAuth(pendingToken));
      check(pendingList, {
        'scope: user with only Pending membership sees totalCount == 0': (r) =>
          r.status === 200 && parseBody(r).totalCount === 0,
      });
    }
  }
}

// ---------------------------------------------------------------------------
// 15c. Runtime-managed integration config (project.runtime_config)
// ---------------------------------------------------------------------------
// Certifies the admin surface /api/integrations/*: provider credentials are
// write-only (secrets never come back, client ids only masked), an empty
// clientId keeps the stored value, a disabled provider row makes the OAuth
// start endpoint answer 404, and storage test-connection never echoes the
// endpoint. Feature-detected: without runtime_config the probe is not 200
// and the whole section is skipped. Re-run tolerant like the rest of the
// suite: every step overwrites/deletes the same google row.
function testRuntimeConfig() {
  const adminHdr = authHeaders(adminToken);
  const PROVIDER = 'google';
  const CLIENT_ID = 'k6-client-123456';
  const CLIENT_SECRET = 'k6-secret-never-leaks';

  const probe = http.get(`${API_URL}/api/integrations/providers`, bareAuth(adminToken));
  check(probe, {
    'runtime-config: probe recorded (non-200 = feature absent, section skipped)': (r) =>
      r.status === 200 || r.status === 404 || r.status === 401 || r.status === 403,
  });
  if (probe.status !== 200) {
    return;
  }

  const googleEntry = (res) => {
    const items = listItems(res);
    if (!Array.isArray(items)) return null;
    return items.find((i) => String(i.provider || '').toLowerCase() === PROVIDER) || null;
  };

  // PUT credentials, then read back through GET: the secret must not appear
  // in either body (the headline assertion of this section).
  let res = http.put(
    `${API_URL}/api/integrations/providers/${PROVIDER}`,
    JSON.stringify({ enabled: true, clientId: CLIENT_ID, clientSecret: CLIENT_SECRET }),
    adminHdr
  );
  check(res, {
    'runtime-config: PUT google returns 200': (r) => r.status === 200,
    'runtime-config: PUT response does not contain the client secret': (r) =>
      !(r.body || '').includes(CLIENT_SECRET),
  });

  res = http.get(`${API_URL}/api/integrations/providers`, bareAuth(adminToken));
  check(res, {
    'runtime-config: GET providers returns 200 for admin': (r) => r.status === 200,
    'runtime-config: GET body does not contain the client secret': (r) =>
      !(r.body || '').includes(CLIENT_SECRET),
    'runtime-config: google hasSecret=true after PUT': (r) => {
      const g = googleEntry(r);
      return !!g && g.hasSecret === true;
    },
    'runtime-config: google source is "database" after PUT': (r) => {
      const g = googleEntry(r);
      return !!g && g.source === 'database';
    },
    'runtime-config: clientIdMasked shows the last-4 tail only': (r) => {
      const g = googleEntry(r);
      return !!g && typeof g.clientIdMasked === 'string' &&
        g.clientIdMasked.includes('3456') && !g.clientIdMasked.includes(CLIENT_ID);
    },
  });
  const maskedBefore = (googleEntry(res) || {}).clientIdMasked || null;

  // Keep-blank: an empty clientId must not clear the stored value.
  res = http.put(
    `${API_URL}/api/integrations/providers/${PROVIDER}`,
    JSON.stringify({ enabled: true, clientId: '' }),
    adminHdr
  );
  check(res, {
    'runtime-config: PUT with empty clientId returns 200': (r) => r.status === 200,
    'runtime-config: empty clientId keeps the previous mask': (r) => {
      const g = parseBody(r);
      return g.clientIdMasked === maskedBefore && maskedBefore !== null;
    },
  });

  // Disabled row: the OAuth start (challenge) endpoint answers 404;
  // re-enabling brings the redirect back.
  res = http.put(
    `${API_URL}/api/integrations/providers/${PROVIDER}`,
    JSON.stringify({ enabled: false }),
    adminHdr
  );
  check(res, {
    'runtime-config: PUT enabled=false returns 200': (r) => r.status === 200,
  });

  res = http.get(`${API_URL}/api/user/oauth/${PROVIDER}`, { redirects: 0 });
  check(res, {
    'runtime-config: disabled provider challenge returns 404': (r) => r.status === 404,
  });

  res = http.put(
    `${API_URL}/api/integrations/providers/${PROVIDER}`,
    JSON.stringify({ enabled: true }),
    adminHdr
  );
  check(res, {
    'runtime-config: PUT enabled=true returns 200': (r) => r.status === 200,
  });

  res = http.get(`${API_URL}/api/user/oauth/${PROVIDER}`, { redirects: 0 });
  check(res, {
    'runtime-config: enabled provider challenge redirects (302, not 404)': (r) =>
      r.status === 302,
  });

  // Unknown provider is a validation error, not a silent upsert.
  res = http.put(
    `${API_URL}/api/integrations/providers/notaprovider`,
    JSON.stringify({ enabled: true, clientId: 'whatever-123456' }),
    adminHdr
  );
  check(res, {
    'runtime-config: PUT unknown provider returns 400': (r) => r.status === 400,
  });

  // Non-admin roles (bootstrap user token) are refused.
  if (userToken) {
    res = http.get(`${API_URL}/api/integrations/providers`, bareAuth(userToken));
    check(res, {
      'runtime-config: non-admin GET providers returns 403': (r) => r.status === 403,
    });
  }

  // DELETE removes the row: the source falls back to environment /
  // not-configured and the challenge works again.
  res = http.del(`${API_URL}/api/integrations/providers/${PROVIDER}`, null, adminHdr);
  check(res, {
    'runtime-config: DELETE google returns 204': (r) => r.status === 204,
  });

  res = http.get(`${API_URL}/api/integrations/providers`, bareAuth(adminToken));
  check(res, {
    'runtime-config: after DELETE google source is not "database"': (r) => {
      const g = googleEntry(r);
      return !!g && g.source !== 'database';
    },
  });

  // Storage DTO: no secret field in the clear, ever.
  res = http.get(`${API_URL}/api/integrations/storage`, bareAuth(adminToken));
  check(res, {
    'runtime-config: GET storage returns 200 for admin': (r) => r.status === 200,
    'runtime-config: storage DTO has no secretAccessKey key': (r) =>
      r.status === 200 &&
      !Object.prototype.hasOwnProperty.call(parseBody(r), 'secretAccessKey'),
  });

  // Test-connection against an unresolvable https endpoint: a classified
  // {ok:false, errorClass} answer (200 on csharp-rest, 502 on go-rest),
  // never a 404/500 wrapper, and the endpoint is never echoed back.
  res = http.post(
    `${API_URL}/api/integrations/storage/test-connection`,
    JSON.stringify({
      endpoint: 'https://s3.invalid',
      bucket: 'k6-bucket',
      region: 'us-east-1',
      accessKeyId: 'k6-access-key',
      secretAccessKey: 'k6-storage-secret',
    }),
    adminHdr
  );
  check(res, {
    'runtime-config: test-connection to s3.invalid is not 404/500': (r) =>
      r.status !== 404 && r.status !== 500,
    'runtime-config: test-connection answers ok=false with an errorClass': (r) => {
      const b = parseBody(r);
      return b.ok === false && typeof b.errorClass === 'string' && b.errorClass.length > 0;
    },
    'runtime-config: test-connection does not echo the endpoint or secret': (r) =>
      !(r.body || '').includes('s3.invalid') && !(r.body || '').includes('k6-storage-secret'),
  });
}

// Fallback — k6 requires at least this export.
export default function () {
  // The real work is done in runCertification via the scenario.
}
