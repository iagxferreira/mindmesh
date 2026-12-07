# Draft local PR: independent auth/security acceptance harness

## Outcome

Adds opt-in real HTTP/PostgreSQL acceptance tests against the frozen first-slice
contract, reproducible local client-review evidence, and an explicit validation
plan distinguishing browser, bridge, native, database, and Docker checks.

## Scope

- Included: `tests/integration/**`, `docs/testing/**` only.
- Deliberately excluded: app/server/shared-module fixes, root workspace/Compose/CI,
  feature-owner tests, Playwright baselines, native GUI implementation, new auth
  features, and production-readiness certification.
- Branch: `test/auth-acceptance`; foundation: `37b9a2e`.

## Dependencies

Shared DTO/client foundation. Live verification additionally requires the
coordinator-integrated backend/desktop, an isolated migrated PostgreSQL deployment,
restricted runtime and fixture-role URLs, and enabled registration. Coordinator
may add `tests/integration` to root `go.work`; standalone commands use `GOWORK=off`.
No remote is configured; this is a local PR description, not a hosted PR.

## Verification

Executed from `tests/integration` on Go 1.27.2:

```sh
GOWORK=off go mod tidy
gofmt -w *_test.go
GOWORK=off go test -v ./...
GOWORK=off go vet ./...
GOWORK=off go test -race ./...
```

Local diagnostics/build/vet/race passed. All live tests skipped by explicit
default opt-in gates. No claim of API auth, RLS, native IPC, Playwright, Docker,
visual acceptance, or production readiness follows from these results.
Docker and `psql` were not found in PATH; no PostgreSQL/API service was supplied.
GTK/WebKit unavailable as reported by coordinator; native check blocked.

## Findings for coordinator-owned shared client

### QA-001 — Medium, verified fixed: invalid logout success response

Status: **fixed in coordinator commit `b393a46`; independently rechecked
2026-12-07** against the root shared module using a temporary modfile.
Original evidence below is retained for traceability.

- Location: `packages/go/client/client.go`, `do` accepts all 2xx and ignores the
  body when output is nil; `Logout` has no endpoint-specific status check.
- Reproduction:
  `GOWORK=off go test -v -run 'TestReviewSharedClientResponseAcceptance/logout' .`
  Local HTTP fixture returns `200` plus an `INTERNAL_ERROR` error envelope.
  `Logout` returns nil, despite the contract requiring an empty `204`.
- Risk: bridge may tell the user that server revocation succeeded when it has
  not been confirmed. Actual desktop behavior is not yet inspected.
- Requested fix: validate exact per-endpoint status and logout's empty body;
  reject unexpected 2xx as protocol errors. Owner adds negative tests.

### QA-002 — Medium, verified fixed: incomplete auth/session/inbox JSON

Status: **fixed in coordinator commit `b393a46`; independently rechecked
2026-12-07** against the root shared module using a temporary modfile.
Original evidence below is retained for traceability.

- Location: `packages/go/client/client.go`, `do` uses `json.Unmarshal` without
  semantic required-field checks; auth/session/inbox return zero-value results
  with nil error for `{}`.
- Reproduction:
  `GOWORK=off go test -v -run 'TestReviewSharedClientResponseAcceptance/(login|session|inbox)' .`
  Local HTTP fixtures return `200 {}`; each API call returns nil error.
- Risk: missing token/identity/expiry or `null` inbox may be treated downstream
  as successful auth/loading. No actual protected-route bypass has been shown;
  impact depends on bridge validation. JSON decoding alone is not validation.
- Requested fix: validate required safe shapes, consistent tenant IDs, role,
  nonempty token, valid expiry and non-null empty inbox; enforce per-endpoint
  status. Bridge should independently fail closed on unusable metadata.

### Independent fix verification

Read-only review covered root `packages/go/client/client.go`, `validate.go`, and
`validation_test.go`. Success paths now require per-endpoint status, JSON media
type, a single JSON value with no unknown fields, and semantic validation.
Logout requires `204` with an empty response body. Auth/session require canonical
non-nil UUIDs, matching tenant identity, admin role, nonblank metadata, a valid
slug, and future expiry; auth additionally requires a printable nonempty token.
Inbox requires a non-null empty array. Typed API methods return zero results on
failure rather than partially decoded secrets/metadata.

Executed from `tests/integration`, without changing committed module files:

```sh
mkdir -p /tmp/opencode/mindmesh-qa-b393a46
cp go.mod /tmp/opencode/mindmesh-qa-b393a46/acceptance.mod
cp go.sum /tmp/opencode/mindmesh-qa-b393a46/acceptance.sum
GOWORK=off go mod edit \
  -modfile=/tmp/opencode/mindmesh-qa-b393a46/acceptance.mod \
  -replace=mindmesh.local/shared=/home/iago/workspace/mindmesh/packages/go
GOWORK=off go test -count=1 -v \
  -modfile=/tmp/opencode/mindmesh-qa-b393a46/acceptance.mod \
  -run '^TestReviewSharedClientResponseAcceptance$' .
GOWORK=off go test -count=1 -race \
  -modfile=/tmp/opencode/mindmesh-qa-b393a46/acceptance.mod \
  mindmesh.local/shared/client
GOWORK=off go vet \
  -modfile=/tmp/opencode/mindmesh-qa-b393a46/acceptance.mod \
  mindmesh.local/shared/client
```

Results: all four independent original reproduction cases logged **“shared
client rejected unexpected response”**, with no `FINDING` logs. Shared-client
tests under the race detector and vet passed. Owner hard-assertion tests now
cover unexpected statuses, incomplete/invalid metadata, null/nonempty inbox,
trailing/unknown JSON, and non-JSON success. No regression was observed in this
focused verification.

The QA probe remains **diagnostic**, not a hard security regression assertion:
its PASS alone is insufficient; the observed rejection logs and reviewed owner
assertions are the evidence here. This QA branch still points at the original
foundation shared module by default until coordinator integration. Re-running
without the temporary replacement does **not** test `b393a46`.
No shared source, committed `go.mod`, or other agents' work was modified.
Live API/PostgreSQL, bridge, browser/native, and Docker checks remain blocked or
pending exactly as listed above.

## Risks / review questions

- Live tests deliberately mutate only isolated uniquely named data. Fixtures
  persist for inspection; there is no automatic cleanup/reset.
- Verify physical SQL names against completed migrations before live execution.
  Contract signatures/GUC are frozen, not permission to redesign storage.
- Temporary rollback-only write grants require a positive runtime write policy
  control. If runtime policies are SELECT-only by design, resolve this test
  applicability explicitly rather than weakening policies to satisfy QA.
- Login enumeration check compares bodies, not statistically reliable timing;
  inspect dummy-hash path separately.
- Rate-limit phases require a separately reset disposable limiter. Missing fault-injection,
  full write matrix, artifact review and remaining database evidence are listed
  in `auth-acceptance.md`.
- Review actual feature PR scopes, their required tests, and screenshots after
  owners announce completion. No other agent's progress has been polled.

## Acceptance checklist

- [x] Scoped independent module builds; local vet/race checks pass.
- [x] Secrets suppressed from harness failure diagnostics.
- [x] Live mutation requires explicit isolated-deployment opt-in.
- [x] Shared-client findings independently reproduced and documented.
- [ ] Real API/PostgreSQL lifecycle and security tests executed.
- [ ] Database fixture names/role grants confirmed; full RLS evidence reviewed.
- [ ] Real Go bridge, Playwright behavior and visual baselines reviewed.
- [ ] Native smoke completed on supported GUI host.
- [ ] Docker/readiness/migration isolation and outage checks executed.
- [x] QA-001 and QA-002 fixed and independently rechecked against `b393a46`.
