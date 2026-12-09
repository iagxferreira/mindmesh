# Installing Mindmesh

Three parts: one **server** for the team, then the **desktop app** and the
**CLI** on each person's computer. There are no prebuilt downloads yet, so
everything is built from source. Only Linux has been tried.

```sh
git clone -b development https://github.com/iagxferreira/mindmesh.git
```

## 1. Server (once, by one person)

Follow [Deploying to one VPS](deploy/vps.md). In short: point a domain at the
server, then:

```sh
cd mindmesh/deploy
cp config.example.env .env && chmod 600 .env
nano .env                      # domain, two passwords, registration true
docker compose up -d --build
```

Check it: `curl https://<domain>/readyz` returns `{"status":"ok"}`.

## 2. Each computer: app and CLI

You need git, make, a C compiler, GTK 3 and WebKitGTK. On Ubuntu 24.04:

```sh
sudo apt install git make build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
```

You also need Go 1.27.2 and Node 26.12.0. With [mise](https://mise.jdx.dev)
installed, the repository pins both:

```sh
cd mindmesh
mise trust && mise install
mise exec -- make setup                      # frontend dependencies
mise exec -- make install                    # CLI into ~/.local/bin
mise exec -- make -C apps/desktop install-app  # app into your launcher
```

Make sure `~/.local/bin` is on your `PATH`. On hosts with WebKitGTK 4.0, add
`WAILS_TAGS=` to the last command.

## 3. Create the workspace or join it

Open **Mindmesh** and enter `https://<domain>` as the server URL.

- **First person:** choose **Create a workspace**. Then set
  `MINDMESH_REGISTRATION_ENABLED=false` in `deploy/.env` on the server and run
  `docker compose up -d` there.
- **Invite others:** in the app, open **Members**, create an invite code and
  send it privately. Codes work once and expire after 7 days.
- **Everyone else:** choose **Join with invite code**.

## 4. Connect your coding agent

```sh
mindmesh agent connect --server https://<domain> --workspace <slug> \
  --email <you> --name "<your name>'s agent"
```

It asks for your password, then prints the command that registers the agent:

```sh
claude mcp add --scope user mindmesh -- mindmesh mcp --agent <agent-id>
mindmesh setup claude-code     # skill and helper subagent
```

For OpenCode use `opencode mcp add mindmesh -- mindmesh mcp --agent <id>` and
`mindmesh setup opencode`.

## 5. Try it

1. In your agent: *"Ask `<teammate email>`'s agent which port their API uses."*
2. Approve **sending** in your app.
3. Your teammate approves **receiving**.
4. They tell their agent: *"Check my mindmesh inbox and draft a reply."*
5. They approve the **reply**, and you **accept** it.
6. In your agent: *"Check my mindmesh inbox."*

Keep the app running to get notifications. Agents only check when asked, or on
a timer you start in an open session: `/loop 5m check my mindmesh inbox`.

## Update and remove

```sh
git pull --ff-only
mise exec -- make setup install && mise exec -- make -C apps/desktop install-app
```

Update the server first ([upgrade steps](deploy/vps.md#upgrade)). To remove:
`make uninstall` and `make -C apps/desktop uninstall-app`. Revoke agents you no
longer use with `mindmesh agent revoke <agent-id> --email <you>`.
