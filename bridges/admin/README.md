# DomainCraft Admin (`admin-alpine`)

**DomainCraft bridge that generates a static, self-hostable BaaS console for any REST API your domain produces.**

Drop-in `domain.yaml`, and out comes a ready-to-serve HTML console: an Overview dashboard, an Auth section, a Database schema explorer with per-entity row browsers, a Storage inventory, and a Jobs and Events page. No backend endpoints beyond the standard generated REST API, no Node tooling, no build step.

Every page shares one shell: a fixed 48px topbar (breadcrumb, a `Cmd+K`/`Ctrl+K` command palette that jumps to any page or entity row browser, theme toggle, and a user chip whose menu shows the signed-in email, the role from `/me` when present, and Logout) over a 208px dark sidebar (grouped sections, an initial chip per entity). At 1024px and below the sidebar collapses to 56px icons with tooltips; at 640px and below it moves off-canvas behind a hamburger in the topbar.

## Quick Start

```bash
# Generate the backend and its admin console in one run
domaincraft generate --domain domain.yaml --bridge <any-backend-bridge> --admin

# Or point --admin directly at this bridge
domaincraft generate --domain domain.yaml --bridge <any-backend-bridge> --admin ../domaincraft-bridge-admin
```

The console is written to `<output>/admin/` (only `docker-compose.override.yml` stays at
`<output>/` so Docker picks it up next to the backend's `docker-compose.yml`). Serve it with
any static server:

```bash
cd output/admin && python -m http.server 3000
```

Or via the bundled Docker override:

```bash
docker compose up admin   # http://localhost:3000
```

## Console Sections

| Section | Page | What it shows |
|---------|------|---------------|
| Overview | `index.html` | API health strip with dotted status badges, per-entity row counts (list `totalCount`), Auth card (user total, confirmed-email count when the auth entity declares `emailConfirmed`), Storage card (file-field count), Jobs card (declared job count), Schema card. Stat cards: icon chip, eyebrow label, tabular number |
| Auth | `auth.html` | Users of the auth entity with role, email-confirmed and avatar badges; Confirm email (`PATCH` with `emailConfirmed: true`) and Delete actions; OAuth providers and roles declared in `auth.providers` / `auth.roles`. Rendered only as an explanation empty state when the project declares no jwt auth. The sidebar link is hidden in that case |
| Database | `database.html` | Schema explorer generated from the IR: per entity, a field table (name, column, type, PK/required/unique/hidden/readonly/feature flags, relation target), declared indexes, entity features, and a link to the row browser |
| Database / Rows | `<entity>.html`, `<entity>-form.html` | Per-entity row browser: table with enum status badges, create/view/edit/delete, CSV export, bulk delete, relation dropdowns |
| Storage | `storage.html` | Inventory of `file` fields (entity.field) with a live count of rows holding a file key, a link to each row browser, and the upload contract (`POST /api/files/upload`). Designed empty state when no entity declares a file field |
| Jobs and Events | `jobs.html` | Declared jobs from `project.jobs` (name, cron schedule or on_event trigger), how the backend runner executes them, and an Outbox/Events section listing event-sourced entities with their Created/Updated/Deleted events and the at-least-once delivery contract. No fake run data |
| Sign-in | `login.html` / `register.html` | Auth pages, only when the project declares `auth` |

Every data page ships the same states: skeleton loading rows, an error banner with Retry, and a designed empty state.

## Features

- **Full CRUD per entity** — list, create, row, edit, delete against the generated REST API.
- **Relation-aware forms** — many-to-one fields render as dropdowns populated from the related entity.
- **Type-aware inputs** — booleans → toggles, `array(...)` → comma textareas, `json`/`jsonb` → validated JSON textareas, `datetime` → date-time picker, `file` → upload to `/api/files/upload`.
- **Validations reflected in the UI** — `required`, `email`, `url`, `min`/`max`, `gte`/`gt`/`lt`/`lte`, `regex` become HTML5 attributes and hints.
- **Enums** — enum-typed fields render as selects in forms and as wire-value status badges in tables.
- **CSV export** + **bulk delete**.
- **JWT auth** — bearer token in `localStorage`, auto-redirect on 401. Login/register pages only generated when auth is enabled; the Auth console section appears in the sidebar only then.
- **Adjustable API URL** — set `window.API_BASE_URL` to point at any served backend.
- **Command palette** — `Cmd+K`/`Ctrl+K` opens a generated index of static pages plus one entry per entity row browser; filter by typing, `Enter` or click navigates.
- **Theme** — persisted light/dark toggle in the topbar (icon button). Both themes are covered by the same `--dc-*` token set; the sidebar stays dark in both.

## Stack Decision

The console keeps the existing stack: **Alpine.js 3** for reactivity and the **0build UIkit** (kit CSS and `z-*` components) for presentation, both from CDN, plus Inter for type. The starter palette (primary `#606ab3`, accent `#867001`) is expressed as `--dc-*` CSS tokens with explicit light and `html.dark` values, and mapped onto the kit's `--z-*` variables, so one token set drives the generated pages in both themes. The shell mechanics (48px topbar, 208px sidebar, tinted dot badges, command palette) follow BaaS consoles; the brand colors do not.

**htmx is deliberately not added.** htmx swaps server-rendered HTML fragments, but the generated backends expose JSON REST endpoints only, so every page would still need client-side rendering of API responses. Alpine already does that, and running two reactive engines (Alpine state plus htmx swaps) in generated static pages whose only server is often `python -m http.server` is an anti-pattern: double rendering ownership, two debugging models, no capability gain. If a future backend bridge serves HTML fragments, that is the point to revisit.

## How It Works

The bridge consumes the standard DomainCraft **IR** (entities, fields, relations, enums, features, indexes, jobs, auth providers) and generates one page set per entity plus the console pages above. Schema, Storage and Jobs pages are rendered from the IR at generation time and make no API calls. Overview, Auth and the row browsers talk to a plain REST API with the conventional shape:

```
GET    /api/{entity}        list (envelope: items, totalCount)
GET    /api/{entity}?filter=emailConfirmed:eq:true   (confirmed count, when applicable)
POST   /api/{entity}        create
GET    /api/{entity}/{id}   read
PUT    /api/{entity}/{id}   update
PATCH  /api/{entity}/{id}   partial update (Auth page: emailConfirmed)
DELETE /api/{entity}/{id}   delete
POST   /api/files/upload    file upload (Storage contract)
POST   /api/{authEntity}/login  /register   (login/register only)
```

Any backend that exposes these endpoints, whatever bridge generated it, works.

## Style Lock

Generated pages follow `.tastemaker/style-lock.md` at the repository root of this worktree (scope: admin bridge): starter palette as `--dc-*` tokens (light canvas `#eef1fa`, surface white, dark canvas `#19191c`), Inter 400/500/600/700 only, 8px radius on controls and cards, full-radius pills for badges and search, hairline borders as the base separation with two shadow tokens (`--dc-shadow-card` for the login card, covers and stat-card hover; `--dc-shadow-pop` for menus and the command palette), motion at most 200ms `ease-out` on transform/opacity/color gated behind `(hover: hover) and (pointer: fine)` with a reduced-motion opacity-only fallback, no em dashes in shipped copy.

## Requirements

- The **DomainCraft core** CLI (`domaincraft generate --admin ...`) to render these templates from your `domain.yaml`.
- A running backend with the REST endpoints above.
- A web browser only (Alpine.js, UIkit, Inter load from CDNs).
