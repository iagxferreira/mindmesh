# Members and Fast Track v1: security review

**Update 2026-12-08:** both findings below were reproduced and fixed afterwards by
migrations `0005` and `0006`. The text that follows records the state at review time.

Reviewed 2026-12-08 against `a56171d` (`origin/development`). Contracts:
`auth-v1.md`, `agents-mcp-v1.md`, `fast-track-v1.md`. No production fixes.
Passing acceptance does **not** clear the password-rotation finding.

## Findings

### High — Password rotation does not invalidate every login using the old password

**Verified by source and transaction review; not reproduced live.** Login reads
and verifies a password hash, then calls session issuance with only the account
IDs, digest and expiry (`services/api/internal/usecase/login.go:61–80`;
`services/api/internal/postgres/session.go:15–38`). Issuance checks expiry
and inserts against the existing user/tenant foreign key; it neither checks the
verified credential revision nor serializes with replacement
(`services/api/migrations/0001_tenant_auth.sql:142–154`). Password change swaps
the verifier, clears the flag and deletes other sessions already visible to its
transaction (`services/api/migrations/0003_members.sql:120–134`).

An in-flight login using the old verifier can still issue a session after
rotation commits. Session resolution checks the token digest and expiry, and
loads the account's **current** flag (`0001_tenant_auth.sql:157–165`,
`services/api/internal/postgres/session.go:48–63`,
`services/api/internal/postgres/register.go:40–50`). This means a login verified
with a temporary password can survive the mandatory change as an unrestricted
session. Existing live tests confirm rejection of already-issued sessions and
new attempts after the change, not this ordering.

**Recommendation:** bind issuance to the verified credential revision and
serialize that check and insertion with password replacement on the same
account. A snapshot-only comparison is not sufficient. If issuance commits
first, the change must revoke that token; if replacement commits first, stale
verification must yield `INVALID_CREDENTIALS`. Amend the frozen bootstrap
contract and remove the old unguarded signature as part of the fix. Add a
deterministic regression covering both orders and the forced-change account.
Block release on this fix.

### Low — Invitation creation and acceptance do not share the email lock

**Verified by source and transaction review; not reproduced live.** Invite
creation checks for an existing user and replaces the invitation under a
tenant/email advisory lock (`services/api/internal/postgres/members.go:35–38,
104–129`). The join function atomically consumes the invitation and inserts
the user and session without that lock
(`services/api/migrations/0003_members.sql:69–97`). A concurrent replacement
can therefore return a new pending invitation for an email that has just joined.
It cannot make the consumed code usable again or create a second account:
the existing `(tenant_id, email)` uniqueness constraint still applies
(`services/api/migrations/0001_tenant_auth.sql:42`).

**Recommendation:** serialize acceptance, invitation creation and admin account
creation on the same tenant/email key; revalidate the invitation and membership
under that lock. Cover the overlapping replacement/join in a regression.

## Acceptance evidence

| Boundary | Result |
| --- | --- |
| Live auth/members | `make -C tests/integration vet acceptance` passed (10 top-level live tests). `TestLiveMembers` verified exactly one success across six concurrent uses of one code, sequential replay rejection, expiry, replacement, revocation, wrong tenant, admin-only routes, and the sequential forced-change/revocation lifecycle. |
| Live Fast Track | Same target ran `TestLiveFastTrackRequests` with `-race`; separately passed five repetitions with `go test -mod=readonly -race -count=5 -run '^TestLiveFastTrackRequests$' .` in `tests/integration` (`GOWORK=off`). Real HTTP/MCP verified foreign tenants and unrelated same-tenant admins get `404`, the requesting owner can view an addressed request but gets `403` on actions, the addressee can act, and workspace members can defer/respond. Deferrals are private to the viewer and absent in MCP. Concurrent answer vs. decline produced one success and one conflict, with the same winning outcome in HTTP and MCP. The cap rejected the 21st open request, was independent for two agents of one owner, and released a slot after closure. |
| Agent credentials and scopes | `TestLiveAgents` passed token-domain separation, owner and tenant scoping, expiry, rotation, revocation and per-agent throttling checks. `TestLiveFastTrackRequests` exercised both request scopes, tenant-limited teammate data and addressed creation, and `get_request` denial for another agent of the same owner or a different tenant. Reviewed the server-derived identity and SQL predicates (`httpapi/mcp.go:39–63`, `usecase/requests.go:206–249`, `postgres/requests.go:165–239`, all under `services/api/internal/`). |
| Direct PostgreSQL | `live-pg` passed restricted-role isolation, missing/invalid context, pooled reuse and auth bootstrap checks. Included all three members/password definer functions: catalog assertions for separate non-login/non-bypass owners, pinned path, runtime `EXECUTE` and no `PUBLIC` execution, plus real `42501` denials for the unrelated CONNECT-only role. `make -C services/api test-integration` also passed against a separate disposable cluster, including the feature-owner restricted-role tests for invitation writes and request/deferral RLS and composite references. Reviewed the role/grant definitions in `0003_members.sql:3–67,138–153`, forced RLS and composite keys in `0004_requests.sql:23–55`, and transaction-local `app.tenant_id` in `internal/postgres/store.go:84–90`. RLS is tenant-level; addressee/owner restrictions are enforced by application SQL, not RLS (`internal/postgres/requests.go:14–28,95–154,232–239`). |
| Go desktop bridge | `GOWORK=off GOTOOLCHAIN=local make -C apps/desktop test` passed with `MINDMESH_DESKTOP_TEST_URL` pointing to the real isolated API for the registration/login/inbox/logout smoke. Members and request Go bridge tests use HTTP fixtures separately. Source review found the bearer remains private in Go, origin changes clear it, redirects are refused, and bindings return safe session metadata (`apps/desktop/app.go:15–51,73–97`, `packages/go/client/client.go:60–68`). The intended exception is the one-time invitation code returned to the administrator (`apps/desktop/members.go:18–25,97–108`); display is transient and clipboard copy is explicit (`apps/desktop/frontend/src/Members.tsx:11–20,35–40,98–115`). No claim is made about OS clipboard retention. |
| Browser and build | In a scratch copy of the frontend, `npm ci --no-audit --no-fund`, `npm run build`, and `npm run test:e2e` passed: 48 browser-adapter tests including visual diffs. Build checks found no production test adapter and no token/`AuthResponse` in generated bindings. Independently opened the join, password-change, invitation, normal inbox and 900×700 lost-race baselines: labels/actions are visible where expected, markup-like text is literal, and the narrow pane shows the conflict and retains the unsent draft in the scrollable area. No baselines updated. Not native IPC evidence. |
| Container/log sample | Built the reviewed API Dockerfile runtime target and ran the compiled API and one-shot migrations against PostgreSQL 18.7 (`sg docker`), with unique names, tmpfs PostgreSQL and ephemeral loopback host ports. `/healthz` and `/readyz` passed; API image ran as `65532:65532`, read-only, and no migration URL was configured in the API. Acceptance API used registration enabled and 1000/min login/register limits, unrelated DB role with CONNECT only. A bounded scan found no fixture password strings, token or Argon2id hash patterns in the sampled API or PostgreSQL logs. This is not an audit of every error path or deployment configuration. |

## Run and remaining checks

Use the isolated environment described in [auth acceptance](auth-acceptance.md).
`make -C tests/integration live-fast-track` runs only members/Fast Track;
`make -C tests/integration acceptance` includes it after agents/MCP.
The targets neither deploy nor clean up services; missing opt-in fails before
tests run. The root `test-integration` target already delegates to acceptance.

- Passed: request authorization, first response wins, per-agent scope/cap,
  single-use invitations, database isolation/grants, bridge and browser checks
  as scoped above.
- Release blocker: stale-password issuance race. Invitation replacement
  concurrency also needs a fix/regression.
- Not run: native Wails window/IPC and OS clipboard smoke (no isolated GUI
  session exercised); CLI stdio acceptance; Compose startup, outage/restart
  drills and default login/register rate-limit probes. The Docker run used
  the reviewed image and one-shot migration directly, not Compose.
