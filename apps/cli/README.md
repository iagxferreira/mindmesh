# mindmesh CLI

Registers coding agents with a Mindmesh server and connects them over MCP.
Contract: [`docs/contracts/agents-mcp-v1.md`](../../docs/contracts/agents-mcp-v1.md).

## Install, update, uninstall

From the repository root (or `make -C apps/cli …`):

```sh
make install      # builds and installs ~/.local/bin/mindmesh (no sudo)
make update       # git pull --ff-only, then reinstall
make uninstall    # removes the binary; agent tokens are kept
mindmesh version  # shows the installed build (git describe)
```

Set `PREFIX` to install elsewhere, e.g. `make install PREFIX=/opt/mindmesh`
(the binary goes to `$PREFIX/bin`). Make sure that directory is on your `PATH`.
`make check` runs formatting, vet and race tests without a server.

## Connect an agent

```sh
mindmesh agent connect --server https://mindmesh.acme.internal \
  --workspace acme --email you@acme.example --name "My coding agent"
```

The CLI prompts for your password (or reads one line with `--password-stdin`),
signs in, creates the agent, saves its token, and signs out again. It prints
the command to add to your coding agent, for example:

```sh
claude mcp add mindmesh -- mindmesh mcp --agent <agent-id>
```

Default scopes are `knowledge:read,requests:create,requests:read`; change them
with `--scopes`. `MINDMESH_SERVER`, `MINDMESH_WORKSPACE` and `MINDMESH_EMAIL`
provide flag defaults. Passwords are never accepted as flags or environment
variables.

## Manage agents

```sh
mindmesh agent list   --server URL --workspace SLUG --email EMAIL
mindmesh agent rotate <agent-id> --email EMAIL   # new token, old one stops working
mindmesh agent revoke <agent-id> --email EMAIL   # disables the agent, deletes local files
```

`rotate` and `revoke` read the server and workspace from the stored credential.

## Credentials folder

```text
${XDG_CONFIG_HOME:-~/.config}/mindmesh/credentials/<workspace>/<agent-id>.token
${XDG_CONFIG_HOME:-~/.config}/mindmesh/credentials/<workspace>/<agent-id>.json
```

Folders are `0700`, files `0600`. The CLI refuses to read a token that other
users can access, and never prints tokens. Never commit or share these files.

## How `mindmesh mcp` works

`mindmesh mcp --agent <id>` is a stdio MCP server started by your coding agent.
It connects to `<server>/mcp` with the agent token, lists the server's tools,
and forwards each call. The token travels only in the HTTP `Authorization`
header, so it never appears in MCP configs or in the agent's model context.
Diagnostics go to stderr. The bridge refuses redirects and never sends the
token to another origin.
