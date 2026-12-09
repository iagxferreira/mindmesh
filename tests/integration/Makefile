.DEFAULT_GOAL := help

GO ?= go
export GOTOOLCHAIN := local
HTTP_TESTS := ^TestLive(AuthLifecycle|UnauthenticatedAndStrictJSON|RegistrationRace|PasswordBytesAndWhitespace)$$
PG_TESTS := ^TestLive(PostgresIsolationAndExpiry|BootstrapPrivileges|UnrelatedRoleDenied)$$

.PHONY: help test vet race acceptance live-agents live-fast-track live-agent-requests live-cli live-http live-pg live-rate-login live-rate-register check-go check-http-env check-pg-env check-cli-env check-rate-env

help:
	@printf '%s\n' \
		'test               Compile harness; run local client diagnostics only (NOT live acceptance).' \
		'vet                Vet this module independently with GOWORK=off.' \
		'race               Compile harness; race-check local diagnostics only.' \
		'acceptance         Require HTTP/PG prerequisites; run auth, PG, agents/MCP, members, Fast Track and agent approvals.' \
		'live-agents        Same isolated API/PG prerequisites; includes per-agent limiter probes.' \
		'live-fast-track    Same isolated API/PG prerequisites; covers members and the Fast Track HTTP/MCP loop.' \
		'live-agent-requests Same isolated API/PG prerequisites; covers the v2 agent-to-agent approval flow.' \
		'live-cli           Additionally require MINDMESH_CLI_BINARY (absolute executable).' \
		'live-http          Require isolated opt-in and API URL; run normal live HTTP checks.' \
		'live-pg            Additionally require fixture opt-in and all three DB role URLs.' \
		'live-rate-login    Separate disruptive login limiter probe; explicit attempt budget.' \
		'live-rate-register Separate disruptive registration limiter probe; fresh limiter required.' \
		'See ../../docs/testing/auth-acceptance.md for environment and evidence boundaries.'

check-go:
	@command -v "$(GO)" >/dev/null 2>&1 || { printf '%s\n' 'ERROR: Go 1.27.2 is required in PATH (no automatic installation).' >&2; exit 1; }

test: check-go
	@printf '%s\n' 'LOCAL DIAGNOSTICS ONLY: live HTTP/PostgreSQL acceptance is NOT executed.'
	GOWORK=off $(GO) test -mod=readonly -count=1 -v -run '^TestReviewSharedClientResponseAcceptance$$' .

vet: check-go
	GOWORK=off $(GO) vet -mod=readonly ./...

race: check-go
	@printf '%s\n' 'LOCAL DIAGNOSTICS ONLY: live acceptance is NOT executed.'
	GOWORK=off $(GO) test -mod=readonly -count=1 -race -v -run '^TestReviewSharedClientResponseAcceptance$$' .

check-http-env: check-go
	@test "$${MINDMESH_ACCEPTANCE:-}" = isolated || { printf '%s\n' 'ERROR: MINDMESH_ACCEPTANCE=isolated is required; use only a disposable deployment.' >&2; exit 1; }
	@test -n "$${MINDMESH_API_URL:-}" || { printf '%s\n' 'ERROR: MINDMESH_API_URL is required; API and migrated PostgreSQL must already be running.' >&2; exit 1; }

check-pg-env: check-http-env
	@test "$${MINDMESH_DB_FIXTURES:-}" = allow || { printf '%s\n' 'ERROR: MINDMESH_DB_FIXTURES=allow is required for isolated database fixture mutations.' >&2; exit 1; }
	@test -n "$${MINDMESH_RUNTIME_DATABASE_URL:-}" || { printf '%s\n' 'ERROR: MINDMESH_RUNTIME_DATABASE_URL is required (actual restricted API role).' >&2; exit 1; }
	@test -n "$${MINDMESH_ADMIN_DATABASE_URL:-}" || { printf '%s\n' 'ERROR: MINDMESH_ADMIN_DATABASE_URL is required (test fixtures only, never API runtime).' >&2; exit 1; }
	@test -n "$${MINDMESH_UNRELATED_DATABASE_URL:-}" || { printf '%s\n' 'ERROR: MINDMESH_UNRELATED_DATABASE_URL is required; negative grant checks must not skip.' >&2; exit 1; }

live-http: check-http-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -v -run '$(HTTP_TESTS)' .

live-pg: check-pg-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -v -run '$(PG_TESTS)' .

live-agents: check-pg-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -race -v -run '^TestLiveAgents$$' .

live-fast-track: check-pg-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -race -v -run '^TestLive(Members|FastTrackRequests)$$' .

live-agent-requests: check-pg-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -race -v -run '^TestLiveAgentRequests$$' .

check-cli-env: check-pg-env
	@test -n "$${MINDMESH_CLI_BINARY:-}" || { printf '%s\n' 'ERROR: MINDMESH_CLI_BINARY is required; build the CLI explicitly.' >&2; exit 1; }
	@case "$$MINDMESH_CLI_BINARY" in /*) ;; *) printf '%s\n' 'ERROR: MINDMESH_CLI_BINARY must be an absolute path.' >&2; exit 1;; esac
	@test -f "$$MINDMESH_CLI_BINARY" && test -x "$$MINDMESH_CLI_BINARY" || { printf '%s\n' 'ERROR: MINDMESH_CLI_BINARY must name an existing executable file.' >&2; exit 1; }

live-cli: check-cli-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -race -v -run '^TestLiveCLI$$' .

# Recursive calls deliberately serialize phases even with make -j. Validate all
# configuration before the HTTP phase creates fixtures; do not start services.
acceptance: check-pg-env
	+$(MAKE) live-http
	+$(MAKE) live-pg
	+$(MAKE) live-agents
	+$(MAKE) live-fast-track
	+$(MAKE) live-agent-requests

check-rate-env: check-http-env
	@case "$${MINDMESH_RATE_LIMIT_ATTEMPTS:-}" in ''|*[!0-9]*) printf '%s\n' 'ERROR: MINDMESH_RATE_LIMIT_ATTEMPTS must be an explicit integer 1..1000.' >&2; exit 1;; esac; \
		test "$$MINDMESH_RATE_LIMIT_ATTEMPTS" -ge 1 && test "$$MINDMESH_RATE_LIMIT_ATTEMPTS" -le 1000 || { printf '%s\n' 'ERROR: rate-limit attempt budget must be 1..1000.' >&2; exit 1; }

live-rate-login: check-rate-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -v -run '^TestLiveRateLimit$$' .

live-rate-register: check-rate-env
	GOWORK=off $(GO) test -mod=readonly -count=1 -v -run '^TestLiveRegistrationRateLimit$$' .
