# Auth Contract

How authentication behaves on the wire for `auth.type: jwt` projects,
independent of bridge. Endpoint paths and enablement come from the core
endpoint contract (`Project.AuthEndpoints()`): routes are
`api/<lowercase-entity>/<operation>` — `login`, `register`, `me`,
`setup`, and the opt-in `verify-email`, `resend-verification`,
`forgot-password`, `reset-password`.

## Access tokens (JWT)

- Algorithm: HS256, signed with the configured `Jwt:Secret`
  (minimum 32 characters — bridges must fail fast below that).
- Issuer/audience: `Jwt:Issuer` / `Jwt:Audience` configuration, defaulting
  to the project name (`<Project>` / `<Project>-api`).
- Lifetime: `Jwt:ExpirationMinutes`, default 60.
- Claims every issuer must emit:
  - `sub` **and** `nameid` — both the auth entity's primary key as string
    (consumers accept either; `nameid` is the .NET claim-type spelling);
  - `email` — the account email;
  - `role` — the role member name (e.g. `Admin`), present when the auth
    entity declares a role field.
- An expired token is rejected `401` and marked with the response header
  `X-Token-Expired: true` so clients can distinguish "log in again" from
  "forbidden".

## Password login and registration

- `POST /login {email, password}` → `200 {token}`; bad credentials →
  `401 {message}` with constant-time anti-enumeration behaviour (unknown
  emails cost a full password-hash verification).
- `POST /register` creates the account with the **default role** (never
  Admin) → `201`; duplicate email → `409`.
- `POST /setup` bootstraps the first Admin and permanently refuses
  (`409`) once any account exists.
- `GET /me` (authenticated) returns the current account with the password
  hash scrubbed.

## Refresh sessions (opt-in: `auth.endpoints.refresh`)

Enabled by `auth.endpoints.refresh: true`; adds `POST /refresh` and
`POST /logout` to the endpoint contract. The refresh token is a
DB-backed, hashed-at-rest, single-use rotating credential (7-day TTL in
both bridges). Its transport is a cookie, never a body:

- **Cookie:** name `dc_refresh`; `HttpOnly`; `SameSite=Lax`; `Secure`
  whenever the request is HTTPS (direct or via `X-Forwarded-Proto:
  https`); `Path=/api/<lowercase-entity>` — the auth prefix covering both
  `refresh` and its sibling `logout` (a refresh-only path would starve
  logout of the cookie, so the server could never revoke on logout);
  `Max-Age` equal to the refresh TTL (7 days).
- **Issuance:** `POST /login` and the OAuth callback set the cookie
  (201-empty `register`/`setup` issue no tokens, hence no cookie — the
  client logs in afterwards). Responses carry `{token}` only: a
  `refreshToken` field in any body is a contract violation.
- **Refresh:** `POST /refresh` reads the token from the cookie only —
  body and `Authorization` are not accepted as refresh credentials. The
  presented token is revoked on redeem and the replacement arrives as a
  fresh cookie with the new `{token}` (rotation). Missing, unknown,
  expired or revoked cookies answer `401` and clear the cookie.
  Non-browser clients participate by sending the `Cookie` header
  themselves (curl `-b`, a cookie jar in an HTTP client) — the cookie is
  the contract, not the browser.
- **Logout:** `POST /logout` revokes the cookie's token when present and
  always expires the cookie; the answer is `204` regardless (idempotent,
  fire-and-forget).
- **Password reset** revokes every outstanding refresh session and
  clears the cookie on the reset response.
- **CSRF:** `SameSite=Lax` already keeps the cookie off cross-site POSTs;
  `refresh` and `logout` additionally require the request `Origin`
  (falling back to `Referer`) to be on the CORS allowlist when one is
  configured — a mismatch answers `403` before the cookie is read. A
  request with neither header (non-browser client) is allowed: there is
  no ambient credential to forge. An empty allowlist is the dev
  allow-all and accepts any origin, mirroring CORS — note a credentialed
  cookie flow therefore needs explicit origins (`project.cors.origins`
  or `Cors:AllowedOrigins` / `CORS_ALLOWED_ORIGINS`); browsers refuse
  credentialed reads against `*` anyway.
- **Browser clients** (the generated TypeScript client): the access
  token lives only in a module variable — never `localStorage` or
  `sessionStorage` — and the refresh token is unreachable by JS
  (httpOnly). Auth calls use `credentials: "include"`; a `401` triggers
  one single-flight cookie refresh and replays the request. A page
  reload drops the access token and the first `401` re-authenticates
  from the cookie. There is deliberately no `setRefreshToken` /
  `getRefreshToken` API.

## OAuth providers (`auth.providers`)

- Challenge: `GET /api/<entity>/oauth/<provider>` (anonymous) redirects
  (302) to the provider's authorization URL with the client's configured
  credentials. Client id/secret come from bridge configuration
  (`Authentication:<Scheme>:ClientId/ClientSecret`), never from
  `domain.yaml`.
- Callback: the provider returns to
  `/api/<entity>/oauth/<provider>-callback`; the bridge authenticates,
  extracts the email, and finds-or-creates the local account (default
  role, unusable random password; the account is email-confirmed by
  provider assertion).
- Issuance has two modes:
  - With `Auth:FrontendUrl` configured (bridges default it from the first
    CORS origin): `302` to `<FrontendUrl>/auth/callback#token=<JWT>` —
    the token travels in the URL **fragment** (never sent to a server,
    so it stays out of logs and `Referer`). Frontends must implement the
    `/auth/callback` route, read `token` from `location.hash`, store it,
    and strip the fragment from the address bar.
  - Without it: `200 {token}` JSON (API clients and tests).
- With refresh enabled, the callback also sets the `dc_refresh` cookie
  (see "Refresh sessions") in both modes; the fragment/`{token}` access
  token is unchanged.
- A callback without a valid provider ticket is `401`; a provider account
  without an email is `400`.
- Providers may be declared before credentials exist: bridges register a
  non-functional placeholder client so scheme materialization never fails
  unrelated requests; the provider itself rejects the placeholder at
  sign-in.

## Runtime-managed providers

`project.runtime_config: true` marks values and secrets as runtime-managed
instead of declared in `domain.yaml`. The structure (which providers and
adapters a bridge emits) still comes from `domain.yaml`; the values do not.

- Secrets never enter `domain.yaml` — in this entry they come from the
  environment (bridge configuration); a database-backed admin store follows
  in a later entry.
- With the flag enabled the OAuth menu is the full provider dictionary
  (`google`, `github`): providers declared in `auth.providers` come first,
  the rest follow in dictionary order, without duplicates. Enabling a
  provider in the admin UI therefore needs no regeneration.
- The flag requires `auth.type: jwt` when an auth block is present, and the
  validator warns when `auth.roles` declares no `Admin` role to manage the
  runtime configuration. It does not require storage (`project.infrastructure`
  / file fields): it can be enabled for OAuth alone.

## Email verification and password reset (opt-in)

Enabled by `auth.endpoints.verify` / `auth.endpoints.reset` (default
off). Tokens are stateless HMAC-signed strings:

```
base64url(payload) "." base64url(HMAC-SHA256(Jwt:Secret, base64url(payload)))
payload = "<purpose>:<pk>:<expUnixSeconds>:<fingerprint>"
fingerprint = first 16 hex chars of SHA256(passwordHash)
purpose = "verify-email" (24h) | "reset-password" (1h)
```

Binding the fingerprint to the current password hash makes a reset token
effectively single-use (it dies with the password it was issued for) and
keeps purposes cryptographically separated.

- `POST /verify-email {token}` → `200`, or `400` on invalid/expired.
- `POST /resend-verification {email}` → `202`, always, same body
  (anti-enumeration).
- `POST /forgot-password {email}` → `202`, always, same body; when the
  account exists a reset email is sent. Mail failures never change the
  response.
- `POST /reset-password {token, password}` → `200`, or `400`. A
  successful reset also marks the email confirmed (mailbox possession is
  proven by the token).
- **Login gate:** when verification is enabled and the auth entity
  declares `emailConfirmed`, password login refuses unconfirmed accounts
  with the same generic `401` as bad credentials.
- Email bodies link to `<FrontendUrl>/auth/verify-email?token=…` /
  `/auth/reset-password?token=…` when a frontend URL is configured,
  otherwise they carry the raw token plus the API instructions (dev/log
  mail providers rely on this).

## Rate limiting

Two policies apply when `project.rate_limit.enabled` (parser default:
fixed window, 100/60s):

- `api` — the shared policy from `project.rate_limit` (`permit_limit` /
  `window_seconds`); it covers every route, auth routes included, and the
  compliance suite pins that its exhaustion rejects login too.
- `auth` — a dedicated policy on top of `api` for the credential and mail
  endpoints (`login`, `register`, `setup`, `forgot-password`,
  `reset-password`, `verify-email`, `resend-verification`): **10 requests
  per 60 seconds** per composite key of client IP + normalized (trimmed,
  lowercased) email from the request body when present, client IP alone
  otherwise. The bound is fixed by the contract, independent of
  `project.rate_limit`, because credential stuffing per account and
  forgot-password mail-bombing must stay tight even when the general API
  limit is raised. Over-limit requests get `429` with `Retry-After`
  (plus the bridge's standard error body) and are rejected before the
  handler runs, so an over-limit `forgot-password` / `resend-verification`
  sends no email.

## CORS

Origins come from runtime configuration first (`Cors:AllowedOrigins` /
`CORS_ALLOWED_ORIGINS`), then the declared `project.cors.origins`
(compile time). With no origins configured anywhere, the fallback is
environment-gated (deny-by-default): in development (`IsDevelopment()` /
`APP_ENV=development`) the policy keeps the previous allow-all — still
without credentials — and logs a startup warning; in any other
environment it denies every origin (preflight and actual requests get no
`Access-Control-Allow-Origin`) and logs a startup warning. An explicit
`"*"` in the declared origins is literal: a wildcard policy without
credentials, in every environment. `Retry-After` and `X-Token-Expired`
are exposed headers (see `wire.md`).
