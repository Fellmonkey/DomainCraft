# go-rest bridge

Go backend for DomainCraft, certified by the same k6 oracle (`compliance-suite/suite.js`) as `csharp-rest`: one `domain.yaml` compiles to the whole Go service implementing the wire/auth/query contract in `spec/`.

```bash
domaincraft generate --domain domain.yaml --bridge go-rest --output myapp
cd myapp && docker compose up -d --build   # API on project.deploy.port
```

## Stack choices (and rejected alternatives)

| Concern | Choice | Why / rejected |
|---|---|---|
| Router | stdlib `net/http.ServeMux` (method+pattern strings, Go 1.22+) | Zero router deps; middleware is `func(http.Handler) http.Handler`. Chi/Gin/Echo/Fiber rejected: barely used surface, extra dependency in every generated project. |
| Database | `pgx/v5` + `pgxpool`, generated per-entity SQL | The query grammar (relation paths, JSON leaves, cursor pages, owner/scope pushdown) needs exact SQL control, like C#'s LINQ. GORM/ent/sqlc rejected: ORM magic obscures predicates; sqlc would add a codegen step the core cannot run. |
| Migrations | `goose` v3, embedded baseline SQL from IR | One reviewed baseline + versioned files afterwards. `golang-migrate` rejected: similar capability, slower release cadence. |
| JWT | `golang-jwt/jwt/v5`, custom claims (`sub`+`nameid`, `email`, `role` member name) | Spec claim names preserved bit-for-bit. |
| Passwords | `x/crypto/bcrypt` | Storage-internal choice; wire unchanged. |
| OAuth | `x/oauth2` (`google.Endpoint`, `endpoints.GitHub`) + userinfo endpoints | State cookie + placeholder client id when unconfigured, mirroring the C# guard. |
| Jobs | `robfig/cron/v3` for schedules; event jobs via dispatcher | Cron parsing is a solved problem; scheduler itself is ~80 lines. |
| Config/logging | env vars + `log/slog` (stdlib) | No config framework in generated projects. |

## Generated layout

```
cmd/server/main.go            scaffold-once entrypoint (thin)
internal/config               env config with compile-time defaults
internal/app                  wiring: pool, migrations, seed, relay, server
internal/authn                JWT, bcrypt, HMAC verify/reset tokens, refresh digests
internal/store                pgx repositories (per entity) + query builder
internal/httpapi              handlers, middleware (CORS/versioning/rate-limit/auth), auth + OAuth
internal/hooks                developer-owned: entity hooks, auth hooks, project actions (scaffold-once)
internal/jobs                 registry + scaffold-once job handlers
internal/events               typed events + dispatcher (outbox relay publishes here)
internal/email                mailer port (+ SMTP when provider is smtp)
internal/storage              file storage port + local-disk impl (when file fields exist)
internal/migrations           embedded goose SQL (0001 baseline, 0002 renames when the plan has any)
```

Generation Gap in Go shape: generated code in `internal/store`/`internal/httpapi` calls hook interfaces (`<Entity>Hooks`, `AuthHooks`, `ProjectActionHooks`, job handlers) whose default implementations are scaffolded once under `internal/hooks` and `internal/jobs/<job>.go` with `overwrite: false` — regeneration never touches them, exactly like C# partials.

## Contract notes & known gaps

- Routes have no version segment (`/api/products`); versioning is `X-Api-Version`/`?api-version` → header, as in `spec/wire.md`. The `/hangfire/recurring` surface is a compatibility shim listing cron jobs (the k6 oracle asserts it because the C# bridge exposes Hangfire there).
- File ownership mirrors C#: uploads are `u{ownerId}_{guid}{ext}` keys; download/delete check the owner (Admin bypass); unprefixed legacy keys are downloadable by any authenticated user and deletable only by Admin.
- Hooks run outside the write transaction (before-hooks validate, after-hooks observe); writes themselves (incl. outbox rows for emits and event-sourced CRUD) are transactional.
- Not yet: deterministic mock seed data (explicit `seed:` only), the `dapr` addon, generated Go integration tests (k6 is the certification oracle), optimistic-lock checks on actions bump `version` like PUT/PATCH.
