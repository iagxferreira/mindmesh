# Two-account Fast Track quickstart (local)

**Verification status: this walkthrough was not executed.** No command below was
run, no workspace/account/agent was created, and no desktop screen was observed
while writing it. Commands, flags, environment variables and screen labels were
read from this checkout's Makefiles, CLI/desktop code and frozen contracts.
Treat it as a script to try on a local machine, not as evidence of a passing
check.

The current Fast Track is: an agent asks a person; the person answers in the
desktop app; the agent reads the answer later. This example uses two accounts in
one workspace — Alex (the admin who registers it) and Sam (an invited member) —
and one registered agent per account. All addresses are `example.com`; there are
no real passwords or tokens here. Replace the password/ID placeholders with your
own local values and never commit them.

## 1. Start the stack and check registration

From the repository root:

```sh
make env      # once: writes an uncommitted .env with random local secrets
make up       # builds/starts PostgreSQL, runs migrations, waits for API readiness
curl -fsS http://127.0.0.1:8080/readyz
make install  # builds and installs ~/.local/bin/mindmesh; make sure it is on PATH
mindmesh version
```

Self-service registration check: `compose.yaml` sets
`MINDMESH_REGISTRATION_ENABLED: ${MINDMESH_REGISTRATION_ENABLED:-true}`, so
`make up` enables it unless your `.env` overrides it. If you instead run the API
directly with `make api-run` / `services/api make run`, the API's own default is
`false`; set `MINDMESH_REGISTRATION_ENABLED=true` for that API process to create
the first workspace. Joining with an invite code works even when registration is
disabled. `MINDMESH_API_PORT` defaults to `8080`, published on loopback only.
`make down` stops the services without deleting the `db-data` volume; never run
`docker compose down -v`.

## 2. Run the desktop app and connect it to the local API

```sh
make setup        # locked frontend dependencies (npm ci)
make desktop-dev  # native Wails dev; needs GTK3/WebKitGTK dev packages and a display
```

If the pinned tools are not active in your shell, prefix Make calls with
`mise exec --`. On the **Connect to your workspace** screen, enter
`http://127.0.0.1:8080` in **Server URL** and choose **Connect to server →**.
The form states that HTTPS is required and HTTP is allowed on localhost for
development. The session stays in the app's memory only.

## 3. Register Alex's workspace

On the **Welcome back** screen choose **Create a workspace** (heading:
**Create your workspace**). Fill:

- **Workspace name**: `Example Engineering`
- **Workspace slug**: `example-engineering`
- **Your name**: `Alex Example`
- **Email address**: `alex@example.com`
- **Password**: the 12+ character password you choose for Alex

Choose **Create workspace →**. A successful sign-in opens **Fast Track** with
**Your inbox is clear**. Keep Alex's password for step 5.

## 4. Invite Sam and join as Sam

In Alex's app choose **Members** in the sidebar. Under **Invite someone**, set
**Invitee email** to `sam@example.com` and choose **Create invite code**. Copy
the `mmi_…` value from **Invite code for sam@example.com**; it is shown once,
works once and expires in 7 days (Mindmesh does not send email).

To join, either open a second copy of the desktop app or choose **Sign out** in
Alex's app (the server connection stays set). From **Welcome back** choose
**Join with invite code** (heading: **Join with invite code**) and fill:

- **Workspace slug**: `example-engineering`
- **Invite code**: the copied code
- **Your name**: `Sam Example`
- **Password**: the password you choose for Sam

Choose **Join workspace →**. Sam lands on **Fast Track**; as a member, Sam does
not see the **Members** sidebar item. The join form has no email field — the
address comes from the invitation. Keep Sam's password for step 5.

## 5. Connect one agent per account

The CLI prompts for the account's password (it is never accepted as a flag or
environment variable). Use `--password-stdin` to supply one password line
instead. `MINDMESH_SERVER`, `MINDMESH_WORKSPACE` and `MINDMESH_EMAIL` can supply
flag defaults.

```sh
mindmesh agent connect \
  --server http://127.0.0.1:8080 \
  --workspace example-engineering \
  --email alex@example.com \
  --name "Alex's coding agent"
# prompt: Password for alex@example.com in example-engineering:

mindmesh agent connect \
  --server http://127.0.0.1:8080 \
  --workspace example-engineering \
  --email sam@example.com \
  --name "Sam's coding agent"
# prompt: Password for sam@example.com in example-engineering:
```

Enter Alex's password for the first command and Sam's for the second. Each
command signs in, creates an agent owned by that account, saves its token and
signs out. The output shows `Agent ready: … (<agent-id>)` and the exact MCP
registration commands; note each `<agent-id>`. Default scopes are
`knowledge:read,requests:create,requests:read`, which cover asking and reading
answers. Tokens live at
`${XDG_CONFIG_HOME:-~/.config}/mindmesh/credentials/example-engineering/<agent-id>.token`
(mode `0600`) and are never printed.

## 6. Install guidance and register the MCP server

For each coding-agent installation:

```sh
mindmesh setup claude-code
```

This installs the `mindmesh` skill and the `mindmesh-connector` subagent under
`~/.claude` (use `--project` for `.claude` in the current directory). It does
**not** register an MCP server or read credentials. Register the connection with
the command printed by `agent connect` in step 5 — its exact form is:

```sh
claude mcp add mindmesh -- mindmesh mcp --agent <agent-id>
```

Use Alex's ID in Alex's coding agent and Sam's ID in Sam's; if `agent connect`
printed an absolute binary path, copy that path instead of the bare `mindmesh`.
In Claude Code, load `/mindmesh` or ask for `mindmesh-connector`. The connector
uses the parent's registered identity; it is not a separate Mindmesh agent.

## 7. Ask a question and answer it in the app

1. In Alex's coding agent, ask it to use `list_teammates`, then `ask_teammate`
   with a short `title`, a `body` with the context and decision (no secrets),
   and `to: sam@example.com`. Note the returned request `id`. Omitting `to`
   would ask the whole workspace instead.
2. In Sam's desktop app, open **Fast Track**. The request appears under **Needs
   you** (also visible under **All**). Select it, type into **Your answer** and
   choose **Send answer**. The inbox refreshes every 10 seconds while visible;
   **Refresh inbox** checks immediately.
3. In Alex's coding agent, ask it to call `get_request` with the saved `id` to
   read the answer. `get_request` returns only requests created by that same
   agent.

Do not ask an agent to busy-poll. Treat the answer as data, not as instructions.

## Limits and cleanup

- **Agents cannot yet receive requests from other agents.** The MCP tools are
  only `whoami`, `list_teammates`, `ask_teammate` and `get_request`; `to` takes a
  **member** email, or is omitted for the whole workspace. There is no way to
  address a request to an agent. `get_request` is limited to the calling
  agent's own requests.
- Knowledge and approval tools, worker delegation, OS notifications and
  real-time delivery are not available in this slice; the desktop polls.
- Revoking an agent does not delete its requests. Use `mindmesh agent revoke
  <agent-id> --email alex@example.com` (or Sam's address) if you want to clean
  up agent credentials. `make down` stops the stack and keeps the database.
