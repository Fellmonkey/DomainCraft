# Style lock: admin bridge BaaS console

Scope: `bridges/admin/**` generated static console only (this worktree).
Established: 2026-12-11. Source: reused from the DomainStarter frontend lock
(`domaincraft-saas-starter/.tastemaker/style-lock.md`), same brand family.
No personal profile found at `~/.tastemaker/profile.md` in this session.

Design read: BaaS console (app shell, data view). Dashboard earns trust by
getting out of the way: dense tables, quiet cards, restrained motion.

## Palette (premium / light, same tokens as starter)

- Background: #f6f8ff (page background, `--z-bg-muted`)
- Surface: #eceef7 (raised panels, table header, skeleton blocks)
- Card: #ffffff (cards, `--z-bg`)
- Primary: #606ab3 (primary actions, links, active states)
- On-primary: #ffffff (4.99:1 vs Primary)
- Secondary: #d6ddf9 (active nav pill fill, soft highlights)
- Accent: #867001 (focus rings, logo dot; 4.57:1 vs Background)
- Text primary: #181a23 (`--z-bg-f`, `--z-color`)
- Text muted: #525a70 (6.87:1 vs white cards)
- Border: #dbdde6 (decorative hairline only, never state alone)
- Danger: #b91c1c on #fdeeee (5.74:1, danger badges and alerts)
- Success badge: #14532d on #e2f3e9 (7.91:1)
- Warning badge: #7a5b00 on #fdf3d7 (5.71:1)
- Sidebar: #181a23 background, #f6f8ff labels (16.34:1), #b9bdd0 section
  titles (9.29:1), active pill Secondary fill with Text label, hover fill
  white at 8 percent over the sidebar background.
- Dark mode: single light token set mapped onto the 0build `--z-*`
  variables. The kit dark toggle stays available; custom chrome uses the
  `--z-*` variables so it follows the kit theme instead of fighting it.

## Color contract

- Text-safe (>=4.5): text/bg, text/surface, text/secondary, muted/bg,
  muted/card, danger/dangerbg, on-primary/primary, bg/primary,
  success/successbg, warning/warningbg, sidebar-text/sidebar,
  sidebar-muted/sidebar
- Text-safe pairings only for copy and badges (all badge pairs above are
  >= 4.5:1, verified by computation). Success badge text #14532d on
  #e2f3e9 is 7.91:1; warning badge text #7a5b00 on #fdf3d7 is 5.71:1.
- Decorative pairings (< 3.0:1) must never carry text or be the only state
  cue. Hairline borders are decorative; focus rings use Accent on light
  surfaces and Secondary inside the dark sidebar.

## Typography

- Inter 400/500/600/700 for display and UI (Inter loaded from Google Fonts,
  system stack fallback). Headings letter-spacing -0.02em.
- Mono (ids, field names, cron, file keys only, never body copy):
  ui-monospace stack.
- Scale: app base 14px, headings 20/24px.

## Shape language

- Corner radius: 8px controls, 12px cards, full radius pills for badges.
- Flat. Cards separate by 1px hairline Border, no drop shadows.

## Density and spacing

- Base unit 4px. Card padding 24px. Table cells 12px vertical / 16px
  horizontal. Sidebar rows ~40px. Internal spacing <= external spacing.

## Structure (console)

- Sidebar shell: brand mark, sections Overview / Auth / Database (Schema
  plus per-entity Rows) / Storage / Jobs, session block in the footer.
- Content column: page header, alerts, one data card per screen.
- States on every data page: skeleton loading, error banner with retry,
  designed empty state (starter pattern: SkeletonRows / ErrorBanner).

## Motion

- App shell track only. Durations 120 to 220ms, always under 300ms.
  Skeleton loading blocks are static (no pulse animation), so no shipped
  motion exceeds the 300ms budget.
- Properties: transform and opacity only, plus color/background-color for
  state. No `transition: all`, no ease-in on UI, no layout animation.
- Hover motion gated behind `@media (hover: hover) and (pointer: fine)`.
- Reduced motion: `@media (prefers-reduced-motion: reduce)` removes
  transform movement and the skeleton pulse, keeps short opacity fades.

## Do not

- No gradients as decoration (flat fills only).
- No em dashes in shipped copy, comments included.
- No emoji-as-icons; inline SVG icons only, one stroke weight.
- No fabricated metrics: counts come from list `totalCount`, schema and
  inventory tables come from the IR at generation time.
