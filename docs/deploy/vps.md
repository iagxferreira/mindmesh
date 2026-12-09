# Deploying to one VPS

For a small trusted pilot. Not hardened for public sign-up.

## Prerequisites

- A Linux VPS with Docker, the Compose plugin, git and make.
- A DNS record for your domain pointing at the VPS (and no other proxy in front).
- Ports 80 and 443 open; nothing else besides SSH.

## First start

```sh
git clone <repository> mindmesh && cd mindmesh
make prod-env DOMAIN=mindmesh.example.com
MINDMESH_REGISTRATION_ENABLED=true make prod-up
```

Create your workspace from the desktop app using `https://<domain>`, then close
registration straight away:

```sh
make prod-up
```

Add people with invite codes; those work while registration is closed.

## Upgrade

```sh
make prod-backup && git pull --ff-only && make prod-up
```

`prod-up` runs migrations before the new API starts. Do not roll the API back
after a migration; restore a backup instead.

## Backup and restore

`make prod-backup` writes `backups/<time>/`. Schedule it (cron) and copy it off
the server, together with `.env.production`. Restore only onto an empty database:

```sh
sh deploy/restore.sh backups/<time>
make prod-up
```

## Limits

- No member removal, password reset or per-account login throttle.
- Expired sessions are not purged.
- Revoking access today means a database operation by the operator.
- If your Docker networks already use `172.30.57.0/24`, set
  `MINDMESH_WEB_SUBNET`, `MINDMESH_WEB_RANGE` and `MINDMESH_PROXY_IP` (outside the
  range) in `.env.production`.
