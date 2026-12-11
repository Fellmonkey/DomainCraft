# SaaS base: OAuth providers, declarative jobs/email, deploy presets

Status: implemented on `feat/saas-base` (companion plan: `wasp-parity-plan.md`
in the workspace docs, P1 items 7–8).

Goal: a generated project can *start* as a SaaS product — social sign-in,
scheduled work, outbound mail and a deployable preset — without hand-wiring
each one per project.

## Spec (`domain.yaml`)

```yaml
auth:
  type: jwt
  providers: [google, github]          # external OAuth alongside password login
project:
  jobs:                                # recurring jobs, five-field cron
    - name: dailyDigest
      schedule: "0 3 * * *"
  email:
    provider: smtp                     # log | smtp
    from: "no-reply@example.com"
  deploy:
    target: fly                        # docker (default) | fly | railway | render
```

Credentials never live in `domain.yaml`: OAuth client id/secret and SMTP
password come from bridge configuration (`Authentication:Google:*`,
`Email:Smtp:*`) set via environment variables or user-secrets.

## Core changes

- `specmeta`: vocabularies `AuthProviders` (google/github with scheme names),
  `EmailProviders` (log/smtp), `DeployTargets` (docker/fly/railway/render),
  and one cron grammar (`IsCronExpression`: numbers, `*`, ranges, steps,
  lists; named fields like `@daily` rejected so every bridge scheduler
  accepts the same schedules).
- `parser`: strict keys for `project.jobs[]` / `project.email` (unknown keys
  are errors, like everywhere else), `auth.providers`, `deploy.target`
  (parser default `docker`, consistent with `deploy.domain`/`port`).
- `ir`: `AuthConfig.Providers []OAuthProvider{Name, Scheme}` in declaration
  order, `Project.Jobs`, `Project.Email`, `DeployConfig.Target`.
- `validator`: unknown/duplicate OAuth providers, providers without
  `type: jwt`, non-identifier or duplicate job names, malformed cron,
  unknown email provider / deploy target — all errors, checked before IR.
- `renderer`: three new `when:` conditions — `hasJobs`,
  `hasEmailProvider:<name>`, `hasDeployTarget:<name>`.
- JSON Schema regenerated (`make regenerate-spec` core part); vocabulary
  also exported through `specmeta.JSON()` for the Studio.

## Bridges

C# (`csharp-rest` chain):

- OAuth: `.AddGoogle()` / `.AddGitHub()` (`user:email` scope) + cookie,
  `GET /api/user/oauth/<provider>` challenge and `-callback` actions issuing
  the same JWT as password login. New accounts are find-or-created through
  `RegisterAsync` (default role, unusable random password), so the
  `OnBeforeRegister` hook still applies. Empty credentials fall back to a
  `not-configured` placeholder: scheme materialization must not fail every
  request (TCK-caught, see regressions.tsv); the provider rejects the
  placeholder at sign-in.
- Jobs: declared jobs register with Hangfire (`RecurringJob.AddOrUpdate`
  with the cron string) and enable the Hangfire server without the dapr
  addon. Handlers are scaffolded once (`src/Application/Jobs/Jobs.cs`,
  `overwrite: false`). The dashboard is Admin-gated (first declared role)
  instead of local-only, which is unreachable from containers.
  Schema init checks the public schema and runs the create script when it
  is empty — Hangfire objects installed during pipeline setup otherwise
  make `EnsureCreated` skip domain tables (TCK-caught).
- Email: `provider: smtp` selects a generated `SmtpEmailService`
  (`System.Net.Mail`, settings from `Email:Smtp:*`); `log` keeps the
  existing logging implementation.
- Deploy presets: `fly.toml` / `railway.toml` / `render.yaml` emitted for
  the declared target; `docker` stays compose + Dockerfile.

TypeScript (`ts-core`): `AuthProviders` const + `AuthProvider` type from the
same provider list, so clients know which sign-in routes exist.

## CLI: `domaincraft deploy`

Runs the preset a project was generated with: `docker compose up -d --build`,
`flyctl deploy`, or `railway up` in `--output`; the target is auto-detected
from the generated preset files (`--target` overrides). Render has no CLI
deploy (Blueprint sync), so the command prints the dashboard instructions.
The exact command line is printed before execution (same policy as bridge
migration commands); `--dry-run` prints without running.

## Tests

- Unit: specmeta vocabulary + cron grammar, parser strict keys, validator
  invalid/valid SaaS blocks, IR reachability, WASM golden for the
  `deploy.target` default.
- A/B generation gate (`TestGenerateSaaSBlocksAB`): baseline model emits no
  SaaS surface anywhere; full model emits the wired surface for C# and TS;
  output is byte-identical across runs.
- Regression guards in `compliance-suite/regressions.tsv` for the two
  TCK-caught template bugs (OAuth placeholder, schema init vs Hangfire).
- TCK: `kitchen-sink.yaml` declares all blocks; `suite.js` group
  `15-saas-base` asserts provider redirects, callback 401, Admin-gated
  recurring-jobs dashboard listing the declared job. Runs early (before the
  rate-limit budget is spent). Full suite verified locally (docker + k6,
  143/143 checks) and `dotnet build` of the generated full-blocks project.

## Follow-up gaps closed (`feat/saas-gaps`)

- **Custom actions scaffold**: every `csharp-rest` project now ships a
  developer-owned `CustomController.cs` (webhook sample with signature +
  idempotency guidance, raw-body first) — the supported home for endpoints
  the model does not describe.
- **OAuth → SPA redirect**: with `Auth:FrontendUrl` configured (generated
  from the first CORS origin, overridable via `Auth__FrontendUrl`), the
  callback redirects to `<frontend>/auth/callback#token=…` instead of
  returning JSON. The react bridge gained `oauthStartUrl`/`beginOAuth`.
- **Auth lifecycle**: opt-in `auth.endpoints.verify/reset` (default off, so
  existing models generate byte-identical code). Stateless HMAC tokens
  bound to the password hash (reset is effectively single-use), `verify` /
  `resend-verification` / `forgot-password` (202, anti-enumeration) /
  `reset-password`, login refuses unconfirmed accounts when verify is on
  and the auth entity declares a boolean `emailConfirmed` field (validator
  enforces it). Verified live against docker (register → 401 → token from
  log mail → verify/reset → login; token reuse rejected).
- **React runtime TCK**: new hermetic target `react-rest-runtime`
  (`bridges/typescript/react/tck/`) certifies generated hook behavior
  (token lifecycle, optimistic rollback) against a stubbed fetch.
- **Endpoint path casing**: IR auth paths are lowercased
  (`api/user/login`), matching every bridge's registered route — found by
  the new runtime TCK.

Delivered since: refresh tokens and the `file` field type with upload
surface (PR #11 phase). Still deferred, deliberately: tenant two-hop
`@Owner` list scoping (reference apps design v1 domains around direct
FKs). The SaaS reference application lives in a separate
repository (`domaincraft-saas-starter`), generated from one canonical
`domain.yaml` per stack axis — see that repo's README for the combo model.

## Extensibility follow-up (`feat/extensibility`, stacked on PR #10)

Contract specs and the extension mechanisms real applications need:

- `spec/wire.md` + `spec/auth.md`: scalar wire formats, versioning and
  exposed headers, JWT claims, OAuth flows and the verify/reset token
  format — previously implicit in C# templates only.
- Validation dual-write: the C# bridge adds the canonical `fieldErrors`
  array (spec/errors.md) next to `ValidationProblemDetails`; the TS
  client prefers it and synthesizes it from the legacy shape otherwise.
  `X-Api-Version` is now read (bogus versions are 400), CORS exposes
  `Retry-After`/`X-Token-Expired`.
- Declarative custom actions (`entities[].actions`, top-level webhook
  `actions`): routing/DTOs/client code generated, implementation in one
  developer hook per action. Membership read-scope (`entities[].scope`)
  enforces tenant visibility in SQL on list/get/update/patch/delete;
  `Project.OwnerFields()` is the core-owned owner-column contract.
- Scaffold granularity: jobs render one `overwrite: false` file per job
  (`for: job` renderer scope) instead of one monolith — **breaking for
  projects generated by PR #9**: delete the orphaned `Jobs.cs` (snapshot
  `--prune` offers it) so the per-job files do not duplicate classes.
- React runtime TCK target (`react-rest-runtime`) certifies generated
  hook behavior, incl. OAuth fragment consumption.

Delivered in the same PR: Unit of Work, typed events + transactional
outbox, jobs-on-events, refresh tokens, `file` fields with ownership,
the `vue-rest` bridge, and (PR #12) the `go-rest` backend bridge —
four Go layers (`go-core → go-domain → go-persistence → go-rest`)
certified by the same k6 oracle. Screens beyond admin-alpine stay
hand-built by design (agent skills carry the recipes).

## Known limitations / follow-ups

- OAuth callback returns the JWT as JSON unless `Auth:FrontendUrl` is
  configured, in which case it redirects into the SPA (see follow-up above).
- Real-provider sign-in needs real client credentials; TCK certifies the
  redirect + failure paths with the placeholder, not a live Google flow.
- Email `log` provider ignores `from` (logging implementation has no
  sender); SMTP delivery itself is compile-certified, not sent in TCK
  (no SMTP stub in the suite compose).
- Job handlers exist only for bridges with a scheduler (C#/Hangfire and
  Go/cron today); other bridges accept the spec and emit nothing for jobs.
- Go bridge: schema evolution is additive-sync based (new tables/columns/
  indexes and constraint refreshes apply automatically; column type
  changes and drops stay manual goose migrations). Mock data follows the
  C# shape — generated constructors, not auto-seeding. The `dapr` addon
  has no Go templates yet.
- Studio types (`domaincraft-studio`) and site docs (`domaincraft-site`)
  are separate repositories: schema/spec updates and a WASM rebuild
  (`make build-wasm-gui`) are follow-ups, not part of this change.
