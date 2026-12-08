# Authentication and empty Fast Track API v1

Status: **Frozen by coordinator on 2026-12-07 for the first implementation slice.**
Changes require coordinator review and a focused contract commit.
This contract covers only tenant registration, login, session validation, logout,
and an authenticated empty inbox. “Workspace” is the UI term for a tenant.

## Transport and conventions

- Paths below are relative to the configured server origin. HTTPS is required
  except for loopback development. No cookies, JWTs, refresh tokens, or browser
  CORS integration are needed.
- JSON requests and responses use `application/json` and UTF-8. A `204` response
  has no body. Reject malformed JSON, unknown request fields, multiple JSON
  values, and non-object request bodies. JSON request bodies are limited to
  16 KiB; unsupported media types receive `415`, oversized bodies `413`, both
  using `VALIDATION_ERROR`. Empty-body endpoints accept no JSON payload.
- Fields are case-sensitive, camelCase, and required unless explicitly optional.
  Responses contain only the documented fields. Arrays use an object envelope,
  never a bare array; empty arrays are `[]`, not `null`.
- Tenant/user IDs are UUID strings, serialized in canonical lowercase hyphenated
  form. Times are RFC3339 UTC strings with `Z`, for example
  `2026-12-08T12:00:00Z`. Clients must accept fractional seconds.
- Protected endpoints require exactly one `Authorization: Bearer <token>` header.
  The token is opaque and case-sensitive; clients must not parse it. Missing,
  malformed, unknown, expired, and revoked tokens all receive `401
  UNAUTHENTICATED`. Never accept tokens through URLs, cookies, or JSON bodies.
- Derive tenant and user exclusively from the validated server session. There
  are no tenant override headers, query parameters, or protected request fields.
  Reject query parameters on these endpoints with `400 VALIDATION_ERROR`;
  unrecognized headers cannot change identity.
- Auth/session and protected responses, including errors, use
  `Cache-Control: no-store`. Never include secrets in URLs, error messages,
  response headers, tracing attributes, or logs.

## Canonical response types

`Tenant`:

```json
{
  "id": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
  "name": "Example workspace",
  "slug": "example-workspace"
}
```

`User`:

```json
{
  "id": "7359953b-97d8-41fd-a0c6-9b02f9b47229",
  "tenantId": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
  "name": "Alex Example",
  "email": "alex@example.com",
  "role": "admin"
}
```

`Session` is exactly `{user, tenant, expiresAt}`. `Auth` is exactly
`{user, tenant, expiresAt, token}`. `user.tenantId` must equal `tenant.id`.
`admin` is the only role in this slice; clients cannot select a role.

These are safe application metadata, not public directory information. Passwords,
password hashes, token hashes, session database IDs, connection details, and
internal audit fields must not appear. The raw token appears **only** in successful
register/login HTTP response bodies consumed privately by the Go client/bridge.
It must never be part of a safe session or any frontend binding.

## Validation and normalization

Validation runs before credential lookup or database writes. On login, validly
shaped but incorrect credentials always produce the generic credential error.

| Field | Rule |
| --- | --- |
| `tenantName` | Trim surrounding Unicode whitespace; 1–100 Unicode code points afterward |
| `name` | Trim surrounding Unicode whitespace; 1–100 Unicode code points afterward |
| `tenantSlug` | 3–63 ASCII characters, exact regex `^[a-z0-9]+(?:-[a-z0-9]+)*$`; lowercase input required, no trimming or implicit conversion |
| `email` | Trim surrounding whitespace, lowercase, then at most 254 UTF-8 bytes; valid bare mailbox address only, no display name, comments, or surrounding angle brackets |
| `password` | 12–128 UTF-8 bytes, inclusive; never trim, lowercase, normalize, or silently truncate |

All fields must be JSON strings containing valid UTF-8; names must not contain
control characters. Missing, `null`, wrong-type, and empty required fields are
invalid. Email validation must reject internal whitespace, require a nonempty
local part and domain separated by a single `@`, and reject non-ASCII addresses
in this first slice. No deliverability or email-verification claim is made.

The stored email and returned metadata use the normalized email. Email uniqueness
is per tenant, not global. The same email may have entirely independent passwords
in different tenants. Slug uniqueness is global and enforced by PostgreSQL.

## Endpoints

| Method | Path | Authentication | Success |
| --- | --- | --- | --- |
| GET | `/healthz` | None | `200 {"status":"ok"}` |
| GET | `/readyz` | None | `200 {"status":"ok"}` |
| POST | `/v1/auth/register` | None | `201 Auth` |
| POST | `/v1/auth/login` | None | `200 Auth` |
| GET | `/v1/auth/session` | Bearer | `200 Session` |
| POST | `/v1/auth/logout` | Bearer | `204`, empty body |
| GET | `/v1/fast-track/requests` | Bearer | `200 {"items":[]}` |

### Register

Request:

```json
{
  "tenantName": "Example workspace",
  "tenantSlug": "example-workspace",
  "name": "Alex Example",
  "email": "alex@example.com",
  "password": "example-only-password"
}
```

Successful `201` response:

```json
{
  "user": {
    "id": "7359953b-97d8-41fd-a0c6-9b02f9b47229",
    "tenantId": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
    "name": "Alex Example",
    "email": "alex@example.com",
    "role": "admin"
  },
  "tenant": {
    "id": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
    "name": "Example workspace",
    "slug": "example-workspace"
  },
  "expiresAt": "2026-12-08T12:00:00Z",
  "token": "opaque-example-not-a-real-token"
}
```

Exactly one tenant, its admin, and one session are committed atomically before
returning success. Any failure rolls all three back. A duplicate slug, including
the loser of a concurrent race, returns `409 TENANT_SLUG_TAKEN` without partial
state. Registration disabled by server policy returns `403
REGISTRATION_DISABLED`; no account is created. Registration is not idempotent:
after an ambiguous network failure, never report success or silently retry;
offer login or an explicit user-initiated retry.

### Login

Request:

```json
{
  "tenantSlug": "example-workspace",
  "email": "alex@example.com",
  "password": "example-only-password"
}
```

Successful `200` response has the same `Auth` shape as registration, with a newly
issued token. Unknown tenant, unknown email in that tenant, and incorrect password
all return the same `401 INVALID_CREDENTIALS` body and no field-level hint.
Use a dummy password verification path for nonexistent credentials to reduce
enumeration timing differences. Successful login does not revoke other sessions.

### Session, expiry, and logout

`GET /v1/auth/session` takes no body and returns:

```json
{
  "user": {
    "id": "7359953b-97d8-41fd-a0c6-9b02f9b47229",
    "tenantId": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
    "name": "Alex Example",
    "email": "alex@example.com",
    "role": "admin"
  },
  "tenant": {
    "id": "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
    "name": "Example workspace",
    "slug": "example-workspace"
  },
  "expiresAt": "2026-12-08T12:00:00Z"
}
```

Sessions have a fixed 24-hour lifetime from issue time, with no sliding refresh.
A session is invalid when server time is greater than or equal to `expiresAt`.
Store only a cryptographic digest of a high-entropy random token in PostgreSQL.
Server restart must not revoke otherwise valid persisted sessions.

`POST /v1/auth/logout` takes no body. A successful `204` means revocation of
the current server session has committed; it does not revoke other sessions.
Reusing that token, including another logout call, returns `401 UNAUTHENTICATED`.
An outage or database failure is not a successful logout.

### Empty Fast Track

`GET /v1/fast-track/requests` takes no body and always returns `{"items":[]}`
for a valid session in this slice. Authenticate and establish the session's
tenant context before returning it; an empty constant is not an auth bypass.
Do not fabricate request records, pagination, or item schemas. This endpoint
alone cannot prove isolation of future inbox rows.

### Health and readiness

`/healthz` is process liveness, independent of database availability.
`/readyz` verifies required database access and migration state. When not ready
it returns `503` with `NOT_READY`, never database errors or configuration.
Neither endpoint returns versions, credentials, schema names, or dependency URLs.

## Error envelope and statuses

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "Check the submitted fields.",
    "fields": {
      "tenantSlug": "Use 3–63 lowercase letters, digits, or single hyphens."
    }
  }
}
```

`error` contains `code`, `message`, and optional `fields` only. `fields` maps
request field names to safe human-readable strings and is omitted when absent;
it must never echo submitted values or secrets. A password field may describe
the length requirement but must never include its value. Messages are display
text, not machine contracts; clients branch on `code` and HTTP status.

| HTTP | Code | Meaning / safe default message |
| --- | --- | --- |
| 400 | `VALIDATION_ERROR` | Invalid JSON, fields, or unsupported query parameters; “Check the submitted fields.” |
| 413 | `VALIDATION_ERROR` | Request body too large; “Request body is too large.” |
| 415 | `VALIDATION_ERROR` | Wrong request media type; “Use application/json.” |
| 401 | `INVALID_CREDENTIALS` | Login only; “Workspace, email, or password is incorrect.” |
| 401 | `UNAUTHENTICATED` | Protected endpoints; “Sign in to continue.” |
| 403 | `REGISTRATION_DISABLED` | Register only; “Registration is disabled on this server.” |
| 409 | `TENANT_SLUG_TAKEN` | Register only; “Workspace slug is already in use.” |
| 429 | `RATE_LIMITED` | Bounded register/login rate limit; “Too many attempts. Try again later.” |
| 500 | `INTERNAL_ERROR` | Unexpected or unavailable dependency during API operations; “Something went wrong. Try again.” |
| 503 | `NOT_READY` | Readiness only; “Service is not ready.” |

Only validation errors and duplicate slug errors may have `fields` (duplicate
slug uses `tenantSlug`). Rate-limited responses include `Retry-After` as a
positive integer number of seconds. Never expose SQL, constraint names, stack
traces, credential existence, hashes, or raw request bodies. Network failures
are client transport errors, not invented server success/error responses.

## Desktop / same-origin Wails seam

- React calls the Wails-provided same-origin bridge, not the remote API directly.
  The shared Go HTTP client is the single implementation of this wire protocol.
  Server URL selection is bridge configuration, not an API JSON field.
- Bind only safe DTOs and explicit actions: register/login/session/logout/inbox.
  Register/login bindings return `Session`, never `Auth`; do not bind an HTTP
  client or exported struct containing a token. The Go bridge captures the token
  privately in memory and attaches it to outbound requests.
- Never write tokens/passwords to browser storage, frontend state, generated
  binding models, URLs, logs, or persistent desktop preferences. Password form
  input may exist transiently only for submission and must be cleared afterward.
  Restarting the desktop requires login.
- Enter Fast Track only after successful server authentication and an authenticated
  inbox request. Show the returned tenant/user, not submitted guesses. A failed
  request, missing bridge, or offline server never grants authenticated access.
- On `401 UNAUTHENTICATED`, clear local auth and return to login. On logout,
  clear Go-memory authentication even if the request fails, but report that
  server revocation was not confirmed; never present failed revocation as success.
  Other outages produce recoverable errors and do not establish a new session.
- Changing server origin clears authentication before any request; never forward
  a token to another origin or follow redirects carrying authentication.
- The browser Playwright adapter is a separately injected test-only seam, absent
  from production bundles. No production browser fallback or permissive remote
  API CORS is authorized. Browser tests do not prove native Wails IPC.

## PostgreSQL RLS / approved bootstrap boundary

This is the approved security boundary, not permission to grant general runtime
bypass. The backend implements the signatures below; changes require review.

1. Migrations own schema changes using a separate credential. The API runtime
   role is non-superuser, non-owner, `NOBYPASSRLS`, with no role switching,
   schema creation, DDL, or migration credentials. Enable and force RLS on
   tenants, users, sessions; policies cover `USING` and `WITH CHECK`.
2. Normal repositories begin a transaction, derive identity from a valid session,
   and use parameterized `set_config('app.tenant_id', $1, true)` in that
   transaction. All tenant statements remain in it. Absent/empty/invalid context
   must expose no rows and permit no writes (invalid UUID may safely error).
   Never use connection-wide tenant settings.
3. Use dedicated narrowly scoped `SECURITY DEFINER` functions for:
   atomic tenant/admin/session registration; exact slug+normalized-email
   credential lookup; session issuance tied to an existing matching tenant/user;
   and exact token-digest resolution/revocation. Expiry/revocation and identity
   consistency must be checked by session resolution, not just its caller.
   Return only the data needed for that workflow. Credential lookup may return
   a password hash only to the server's internal verifier, never to HTTP/bridge.
   Password verification remains in Go using Argon2id.
4. Function owners are dedicated `NOLOGIN`, non-superuser, `NOBYPASSRLS`
   non-table-owner roles. Grant only the particular table operations needed by
   each workflow, with explicit RLS policies for those owners. Any deliberately
   cross-tenant policy is confined to the bootstrap owner and exercised only
   through reviewed static function bodies; never grant it to the runtime role.
   Pin a trusted `search_path` with `pg_temp` last, schema-qualify objects, use
   no caller-controlled SQL, revoke `EXECUTE` from `PUBLIC`, and grant execution
   only on the approved signatures to the runtime role. Runtime cannot assume
   the owner roles or replace functions.
5. Prefer resolving an opaque token digest to minimal identity, then entering
   normal tenant-scoped queries, rather than an unrestricted “get tenant/user”
   function. Do not expose arbitrary SQL, table names, tenant-setting helpers,
   general user enumeration, or unrestricted hash lookup. Login session issuance
   must validate the user/tenant pair; no caller-selected mismatched identity.
6. Enforce unique slug, unique `(tenant_id, email)`, and composite identity
   references in the database. Register commits all three records or none.
   Runtime credentials plus arbitrary SQL are still a trusted application
   boundary: a tenant GUC and privileged credential lookup are not an
   unforgeable user identity or protection against application compromise.

Independent real-PostgreSQL acceptance must test runtime privileges, missing and
invalid context, both-tenant reads/writes/update/delete, composite references,
pooled reuse after commit/rollback, concurrent duplicate registration, and every
bootstrap function's positive and negative execution grants. Test `PUBLIC` and
unrelated roles cannot execute them. Do not infer RLS correctness from an empty
inbox or superuser tests.

### Approved function signatures

Use a dedicated `auth` schema, with all `PUBLIC` execution revoked and no runtime
schema-creation permissions. SQL parameter/column names may be prefixed to avoid
ambiguity; preserve the argument types and security behavior:

```text
auth.register_tenant(text tenant_name, text tenant_slug, text user_name,
                     text normalized_email, text password_hash,
                     bytea token_hash, timestamptz expires_at)
  -> table(tenant_id uuid, user_id uuid)

auth.lookup_credentials(text tenant_slug, text normalized_email)
  -> table(tenant_id uuid, user_id uuid, password_hash text)

auth.issue_session(uuid tenant_id, uuid user_id,
                   bytea token_hash, timestamptz expires_at)
  -> void

auth.resolve_session(bytea token_hash)
  -> table(tenant_id uuid, user_id uuid, expires_at timestamptz)

auth.revoke_session(bytea token_hash)
  -> boolean
```

Registration obtains generated IDs and performs the inserts atomically, with
normal tenant-scoped metadata reads in the same caller transaction before commit.
Lookup returns at most one exact match. Issuance verifies a matching user/tenant.
Resolution and revocation apply database-time expiry checks; no expired token
resolves or reports a successful revocation. Delete-on-revocation is sufficient.
Use a random token of at least 32 bytes and SHA-256 token digests; never persist
the raw token. Session TTL is fixed to 24 hours by trusted Go service code;
SQL functions reject invalid token digest lengths and already-expired issuance.

Use a dedicated non-login registration owner for tenant/user/session inserts,
a credential lookup owner for the minimal credential reads, and a session
owner for issuance/resolution/revocation. Policies grant only the cross-tenant
operations needed by those static functions. These roles do not own tables or
bypass RLS and must not be assumable by the runtime role. Prefer minimal
runtime table privileges for authenticated metadata reads; no direct password
hash reads, unrestricted user writes, or table creation. Column-level grants
may be used. RLS write checks must be exercised through actual allowed
operations, not mistaken for plain table permission errors.

This model trusts the Go service to verify a password before session issuance.
It is not a database-level password-verification protocol; compromised runtime
SQL execution is outside that trust boundary.

### Amendment (2026-12-08): verified session issuance

```text
auth.issue_verified_session(uuid tenant_id, uuid user_id, text verified_hash,
                            bytea token_hash, timestamptz expires_at)
  -> boolean
```

Login issues sessions only through this function. It returns false, which login
reports as `INVALID_CREDENTIALS`, when the verified password hash is no longer
current, and it serializes with password change. It is owned by the password
role, which gains only session insertion. `auth.issue_session` is no longer
called by the API and is to be revoked by a later migration.

### Freeze notes

The parsing/body limits, normalization, 24-hour expiry, and logout-failure
behavior above are approved. Shared Go transport/client lives in `packages/go/`.
The desktop agent owns safe binding result wrappers and the test-only adapter,
but must preserve the session/secret boundary and wire protocol.

No production-readiness claim accompanies this contract. Docker/native GUI
validation requires the missing environment prerequisites; browser/Go checks
cannot substitute for those acceptance checks.
