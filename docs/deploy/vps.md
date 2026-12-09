# Deploying to one VPS

For a small trusted pilot. Not hardened for public sign-up.

## Prerequisites

- A Linux VPS with Docker, the Compose plugin, and git.
- A DNS record for your domain pointing at the VPS (and no other proxy in front).
- Ports 80 and 443 open; nothing else besides SSH.

## First start

```sh
git clone <repository> mindmesh && cd mindmesh/deploy
cp config.example.env .env && chmod 600 .env
nano .env        # domain, two passwords, MINDMESH_REGISTRATION_ENABLED=true
docker compose up -d --build
```

Create your workspace from the desktop app using `https://<domain>`. Then set
`MINDMESH_REGISTRATION_ENABLED=false` in `.env` and apply it:

```sh
docker compose up -d
```

Add people with invite codes; those work while registration is closed.

With `make` installed, `make prod-env DOMAIN=<domain>` from the repository root
writes `deploy/.env` with random passwords for you.

## Upgrade

```sh
sh deploy/backup.sh && git pull --ff-only && docker compose -f deploy/compose.yaml up -d --build
```

This runs migrations before the new API starts. Do not roll the API back
after a migration; restore a backup instead.

## Backup and restore

From the repository root, `sh deploy/backup.sh` writes `backups/<time>/`. Schedule it (cron) and copy it off
the server, together with `deploy/.env`. Restore only onto an empty database:

```sh
sh deploy/restore.sh backups/<time>
docker compose -f deploy/compose.yaml up -d --build
```

## Limits

- No member removal, password reset or per-account login throttle.
- Expired sessions are not purged.
- Revoking access today means a database operation by the operator.
- If your Docker networks already use `172.30.57.0/24`, set
  `MINDMESH_WEB_SUBNET`, `MINDMESH_WEB_RANGE` and `MINDMESH_PROXY_IP` (outside the
  range) in `deploy/.env`.
