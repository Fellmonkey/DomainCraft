# Wire Format Contract

How scalar values and envelopes travel on the wire, independent of bridge
language/framework. Companion to `query.md` (filter grammar),
`errors.md` (error envelopes) and `auth.md` (tokens and sign-in flows).
Field names in JSON are `camelCase` everywhere; enum values are the
core-owned snake_case wire values (`IREnumValue.WireValue`), never member
names.

## Scalars

| Domain type | JSON form | Notes |
|---|---|---|
| `string`, `text` | string | |
| `int` | number (integer) | |
| `bigint` | number (integer) | **Precision caveat:** JSON numbers beyond 2^53 lose integer precision in JS clients; bridges emit plain numbers today — consumers needing exact 64-bit values must treat them as strings at their own boundary |
| `float`, `decimal` | number | Decimal travels as a JSON number (not a string); consumers needing exact decimal arithmetic must parse defensively |
| `boolean` | bool | |
| `uuid` | string | Canonical GUID text form |
| `date` | string `YYYY-MM-DD` | Date-only fields carry no time component |
| `datetime` | string | RFC 3339 date-time (`2026-01-01T12:00:00Z` style) |
| `json` / `jsonb` | any JSON value | Column-type-specific operator semantics live in `query.md` |
| `array(T)` | JSON array of `T` | Element encoding as above |
| `enum(Name)` | string | Snake_case wire value of the member |

`null` handling: a null field value and an absent field are the same
signal to clients (bridges may omit nulls on write). Required fields are
never null or absent in a successful response.

## Envelopes

- List responses use the pagination envelope in `errors.md` §3
  (`items/totalCount/page/pageSize/totalPages/hasNextPage/hasPreviousPage/
  nextCursor`). `totalPages`/`hasNextPage` may be absent in cursor mode;
  `nextCursor` is the last row's integer PK or `null`.
- Operation errors use the `{code, message}` envelope; validation errors
  dual-write the canonical `fieldErrors` array (see `errors.md` §2).

## Versioning

- The API version is read from the `X-Api-Version` header (the
  `api-version` query parameter is also accepted by bridges that support
  it); unspecified requests use the project's default version.
- A request carrying a version the API does not declare is rejected with
  `400` — version headers are never silently ignored.
- Responses **should** advertise supported versions
  (`api-supported-versions`); bridges that emit it must list every
  declared version.

## Cross-origin exposure

Cross-origin browser clients must be able to read rate-limit and token
metadata: `Retry-After` and `X-Token-Expired` are exposed CORS headers on
every response (`Access-Control-Expose-Headers`).
