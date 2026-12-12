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
- A callback without a valid provider ticket is `401`; a provider account
  without an email is `400`.
- Providers may be declared before credentials exist: bridges register a
  non-functional placeholder client so scheme materialization never fails
  unrelated requests; the provider itself rejects the placeholder at
  sign-in.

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

Origins come from runtime configuration first (`Cors:AllowedOrigins`),
then the declared `project.cors.origins` (compile time), then allow-all
for development. `Retry-After` and `X-Token-Expired` are exposed headers
(see `wire.md`).
