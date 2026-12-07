# Local PR: install connection guidance for main agents and subagents

## Outcome

Adds `mindmesh setup claude-code|opencode [--project] [--remove]`. Bundled skill
and connector subagent verify the current agent, owner, workspace and scopes.

## Scope

- Included: embedded guidance, client-specific subagent definitions, safe
  installation/update/removal, CLI command and tests.
- Excluded: MCP config edits, automatic credential access, new server tools,
  project membership, question/knowledge workflows and provider model pins.

## Dependencies

Stacked on `feat/cli-agents`. Uses the existing `mindmesh` MCP connection.

## Verification

- `mise exec -- make check`: formatting, vet and race tests pass.
- Tests cover both clients, global/project locations, manifest/update/removal,
  preserving edited/unowned files, preflight conflict detection, no-op removal,
  rejecting symlinked paths and forged manifest traversal.
- Bundles are checked for client-specific tool restrictions, frontmatter,
  managed/version markers and absence of tokens.
- Headless Claude/OpenCode invocation has not been run. Tool inheritance and
  permission behavior still need a real-client smoke check; tests do not prove it.

## Risks

Checksums protect against accidental edits, not a malicious process running as
the same OS user. Writes are atomic per file, not for the whole installation.
Users with deliberately symlinked client config directories must choose a real
project directory; setup refuses symlinked paths.
