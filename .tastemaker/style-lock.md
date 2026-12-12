# Style lock: admin bridge BaaS console

Scope: `bridges/admin/**` generated static console only (this worktree).
Established: 2026-12-11. Revised: 2026-12-12 (second pass, PR #14).
Source: reused from the DomainStarter frontend lock
(`domaincraft-saas-starter/.tastemaker/style-lock.md`), same brand family.
Shell mechanics (48px topbar, 208px sidebar, tinted badges, command palette,
cover headers) follow BaaS consoles studied in `dc-research` (Supabase Studio,
Appwrite Console). Brand palette stays ours: primary `#606ab3`, accent
`#867001`. No pink, no green rebrand.
No personal profile found at `~/.tastemaker/profile.md` in this session.

Design read: BaaS console (app shell, data view). Dashboard earns trust by
getting out of the way: dense tables, quiet cards, restrained motion.

## Palette

- canvas: #eef1fa
- surface: #ffffff
- surface2: #eceef7
- surface3: #e2e6f3
- text: #181a23
- text2: #3d4356
- text3: #62677d
- primary: #606ab3
- primaryhover: #525da6
- accent: #867001
- success: #0a714f
- warning: #7a4a00
- danger: #b31212
- onprimary: #ffffff

Token notes (`--dc-*`, light `:root`):

- Canvas: `#eef1fa` (page background behind cards, `--dc-canvas`)
- Surface: `#ffffff` (cards, topbar, inputs, menus, `--dc-surface`)
- Surface-2: `#eceef7` (table header, chips, skeleton rows, `--dc-surface-2`)
- Surface-3: `#e2e6f3` (deepest raised fill, `--dc-surface-3`)
- Text: `#181a23` (`--dc-text`)
- Text-2: `#3d4356` (secondary copy, meta, `--dc-text-2`)
- Text-3: `#62677d` (labels, meta, `--dc-text-3`). Deviation from the briefed
  `#8a90a5`: that value measured 3.18 on surface, 2.81 on canvas, 2.74 on
  surface-2 (below the 4.5 text floor), so lightness moved inside the same
  hue family to `#62677d` (5.59 / 4.95 / 4.83, all text-safe).
- Border: `#dfe3ee` (hairlines, decorative only, `--dc-border`)
- Border-strong: `#c9cede` (input borders, topbar bottom, `--dc-border-strong`)
- Primary: `#606ab3` (fills, `--dc-primary`); hover `#525da6`; active `#48539b`
- Primary-soft: `#525da6` light (extra token: primary-family text on dark or
  tinted fills; in dark it becomes `#aab3e8`)
- Accent: `#867001` (logo dot, decorative; `--dc-accent`), 4.85 on surface
- Success: `#0a714f` on `rgba(16,185,129,.14)` tint
- Warning: `#7a4a00` on `rgba(254,124,67,.16)` tint
- Danger: `#b31212` on `rgba(255,69,58,.12)` tint
- On-primary: `#ffffff` on primary is 4.99, on hover 6.04, on active 7.03
- Sidebar (dark in both themes): `#181a23` background, `#f6f8ff` labels
  (16.34), `#b9bdd0` section titles (9.29), border `rgba(255,255,255,.08)`.
  Active nav item: surface-2 fill with text-colored label plus a 3px primary
  left indicator (primary on sidebar is 3.48, UI-safe; the fill and weight
  change carry the state, not the bar alone).

## Dark palette tokens (`html.dark` overrides, all `--dc-*` covered)

Derived from Appwrite dark neutrals (canvas `#19191C`, surface `#1D1D21`,
surface-2 `#2D2D31`). Status text colors lightened inside their hue families
until their badge pairings pass (see contract below); hues unchanged.

- Canvas `#19191c`, surface `#1d1d21`, surface-2 `#2d2d31`, surface-3 `#3a3a40`
- Text `#f2f3f8`, text-2 `#c3c7d4`, text-3 `#a8aebf`
- Border `#2d2d31`, border-strong `#45454d`
- Primary fill stays `#606ab3` (white label 4.99); primary-soft `#aab3e8` is
  the dark primary text color. `--dc-primary` as small text on dark surfaces
  is UI-safe only (3.37 on surface), never body text: links and icons in dark
  use primary-soft.
- Accent `#c8ab1a`, success `#3ecf9a`, warning `#ffb26b`, danger `#ff857e`
- Badge tints keep the light alphas over dark surfaces.
- Sidebar tokens unchanged (the sidebar is dark in both themes).
- Kit `--z-*` variables are remapped in both themes so kit components follow.

## Color contract (verified with `check_contrast.py --matrix`, 2026-12-12)

Light matrix roles: canvas, surface, surface2, text, text2, text3, primary,
primaryHover, accent, success, warning, danger, onPrimary.

- Text-safe (light, >=4.5): surface/text, canvas/text, surface2/text, surface/text2, canvas/text2, surface2/text2, surface/text3, canvas/text3, surface2/text3, surface/primary, surface/primaryhover, canvas/primaryhover, surface2/primaryhover, surface/accent, surface/success, canvas/success, surface2/success, surface/warning, canvas/warning, surface2/warning, surface/danger, canvas/danger, surface2/danger, primary/onprimary
- UI-safe (light, >=3.0): canvas/primary, surface2/primary, canvas/accent, surface2/accent
- Decorative (light, below 3.0): canvas/surface, surface/surface2, canvas/surface2

- Text-safe (>=4.5) on surface (#ffffff): text 17.34, text-2 9.83, text-3
  5.59, primary 4.99, primary-hover 6.04, accent 4.85, success 6.02,
  warning 7.48, danger 6.97, on-primary on primary 4.99.
- Text-safe on canvas (#eef1fa): text 15.36, text-2 8.71, text-3 4.95,
  primary-hover 5.35, success 5.33, warning 6.63, danger 6.17.
  Primary on canvas is 4.42 (UI-safe only): no small primary text on canvas.
- Text-safe on surface-2 (#eceef7): text 14.98, text-2 8.49, text-3 4.83,
  primary-hover 5.22, success 5.20, warning 6.46, danger 6.02.
  Primary on surface-2 is 4.31 (UI-safe only): table header labels use
  text-3, stat icons use primary-soft.
- Badge pairings, light (text on tint composited over surface / canvas /
  surface-2, worst last): success 5.27 / 4.73 / 4.64, warning 6.45 / 5.78 /
  5.67, danger 6.00 / 5.33 / 5.23, primary (primary-hover text on
  `rgba(96,106,179,.12)`) 5.18 / 4.64 / 4.52, neutral (text-2 on surface-2)
  8.49. All text-safe on every host surface.
- Badge pairings, dark (text on tint over surface / surface-2, worst last):
  success `#3ecf9a` 6.79 / 5.53, warning `#ffb26b` 7.34 / 5.98, danger
  `#ff857e` 6.26 / 5.15, primary (primary-soft `#aab3e8`) 7.35 / 6.04,
  neutral (text-2 on surface-2) 8.12. All text-safe.
- Dark matrix: text, text-2, text-3, primary-soft, accent, success, warning
  and danger are text-safe (>=4.5) on canvas, surface, surface-2 and
  surface-3. Examples on surface: text 15.16, text-2 9.95, text-3 7.58,
  primary-soft 8.26, success 8.48, warning 9.47, danger 7.13, accent 7.44.
  On surface-2: text-3 6.19, danger 5.82 (the tightest dark text pairing).
- UI-safe only (3.0 to 4.5): light primary on canvas (4.42) and surface-2
  (4.31), light accent on canvas (4.29) and surface-2 (4.19), primary on the
  dark sidebar (3.48), dark primary on canvas (3.52) and surface (3.37).
  Icons, indicators and borders may use these; small text may not.
- Decorative (<3.0) pairings must never carry text or be the only state cue:
  hairline borders (border on canvas/surface/surface-2), surface steps
  between canvas/surface/surface-2/surface-3, status colors against each
  other, accent dots on primary fill.

Badge recipe (locked): pill radius full, 11.5px/500, 6px dot in currentColor.
Tones: success = success tint + success text; warning = warning tint +
warning text; danger = danger tint + danger text; neutral = surface-2 +
text-2 + border; primary = `rgba(primary,.12)` + primary-soft text +
`rgba(primary,.35)` border.

## Typography

- Inter 400/500/600/700 only (whole weights; no 450/650). Google Fonts,
  system stack fallback.
- Scale: page title 20px/600/-0.01em, section label 11px uppercase
  .08em/600, card title 16px/600, stat number 28px/600 tabular-nums,
  body 14px, meta 12-13px text-2, mono (ids, keys, counts) 12.5px text-2
  tabular.
- Mono (ids, field names, cron, file keys only, never body copy):
  ui-monospace stack.

## Shape language (revised 2026-12-12)

- Corner radius: 8px on controls, cards, panels, menus and the command
  palette. Full radius on badges, avatars, icon buttons in chips and the
  search pill. The previous "12px cards" is superseded by 8px everywhere.
- Depth revised: the previous lock said flat with no shadows. Surfaces now
  separate by hairline border at rest, plus two shadow tokens:
  `--dc-shadow-card` (login card, cover headers, stat-card hover) and
  `--dc-shadow-pop` (user menu, command palette, off-canvas sidebar).
  Shadows never replace the border.

## Density and spacing

- Base unit 4px. Card padding 20-24px. Table cells 16px horizontal, rows
  36px. Nav rows 32px. Internal spacing <= external spacing.
- Shell: topbar 48px, sidebar 208px (56px icons-only at <=1024px,
  off-canvas at <=640px), main column starts below the topbar.

## Structure (console)

- Fixed topbar: hamburger (<=640px only), breadcrumb (parent in text-3,
  `/` separator, current page in text 500), search pill opening the command
  palette, theme icon toggle, user chip (32px primary avatar with initials,
  email, chevron) with a menu holding email, role from `/me` when present,
  and Logout. The topbar is `position: fixed` offset by the sidebar width
  because it is injected by the shared `sidebar` template outside the main
  column; visually and functionally it is the sticky top bar. Moving it to
  `position: sticky` inside a column wrapper is a page-structure change for
  the entity-page pass, not a class change.
- Sidebar shell (dark, both themes): brand mark (one geometric SVG mark:
  primary rounded square, white diamond with node dots, accent center dot;
  same mark in sidebar, login, register and the favicon), sections
  Overview/Auth, Database (Schema plus per-entity rows with a mono initial
  chip), Storage, Automation (Jobs and Events), separated by hairlines.
  No Authenticated pill and no Logout link in the footer: identity moved to
  the user chip. The footer keeps an avatar + logout icon button visible
  only at <=640px.
- Command palette: Alpine modal, `Cmd+K`/`Ctrl+K` toggles, generated index
  (static pages plus one entry per entity row browser), filter on input,
  arrow keys + Enter or click navigates, Esc closes.
- Content column: page header (`.dc-h1` title + text-2 subtitle), alerts,
  one data card or cover per screen.
- States on every data page: static skeleton rows (36px, no pulse), error
  banner with retry, designed empty state.
- Class contract for page templates (all defined in `helpers.html.tmpl`):
  tokens above, `.dc-topbar`, `.dc-crumb`, `.dc-cmdk-pill`, `.dc-user-chip`,
  `.dc-user-menu`, `.dc-avatar`, `.dc-sidebar`, `.dc-nav-label`,
  `.dc-nav-item.active`, `.dc-nav-sep`, `.dc-entity-initial`,
  `.dc-nav-count`, `.dc-cover`, `.dc-cover-title`, `.dc-cover-id`,
  `.dc-tabs`, `.dc-toolbar`, `.dc-search`, `.dc-fchip` (`.active`),
  `.dc-table`, `.dc-pager`, `.dc-page-input`, `.dc-badge` (`.b-success`,
  `.b-warning`, `.b-danger`, `.b-neutral`, `.b-primary`, inner
  `span.dc-badge-dot`), `.dc-skel-row`, `.dc-empty`, `.dc-empty-icon`,
  `.dc-input`, `.dc-label`, `.dc-dropzone`, `.dc-icon-btn`, `.dc-stat-card`,
  `.dc-stat-icon`, `.dc-stat-num`, `.dc-cmdk`, `.dc-cmdk-item`, `.dc-h1`,
  `.dc-section-label`, `.dc-card-title`, `.dc-mono`, `.dc-danger-text`.
  Legacy aliases (`.sidebar-link`, `.page-title`, `.stat-card`,
  `.dc-badge-success` and siblings) stay defined so unmigrated pages keep
  rendering; new markup uses only the contract names.

## Motion

- App shell track only. Durations 120 to 200ms, ease-out
  `cubic-bezier(0.23, 1, 0.32, 1)`. Properties: transform, opacity, color,
  background-color, border-color only. No `transition: all`, no ease-in on
  UI, no layout animation, box-shadow is not transitioned (it snaps; the
  border and 1px lift carry the hover).
- Every `:hover` rule lives inside
  `@media (hover: hover) and (pointer: fine)`.
- Skeleton rows are static (no pulse animation).
- Reduced motion: `@media (prefers-reduced-motion: reduce)` replaces all
  transitions with an opacity fade at 120ms and removes hover movement.

## Focus

- `:focus-visible` outline 2px solid primary, offset 2px (offset 1px inside
  the sidebar).
- Inputs keep a 1px border in every state: focus is border-primary plus
  `box-shadow: 0 0 0 3px rgba(primary,.16)`, no border width change.

## Do not

- No gradients as decoration (flat fills only).
- No em dashes in shipped copy, comments included.
- No emoji-as-icons; inline SVG icons only, one stroke weight. The
  command-palette keyboard glyphs are text hints, not icons.
- No fabricated metrics: counts come from list `totalCount`, schema and
  inventory tables come from the IR at generation time. Sidebar nav counts
  (`.dc-nav-count`) are defined but not populated: fetching every entity
  count on every page is N requests, so the chip stays empty until a cheap
  aggregate endpoint exists.
