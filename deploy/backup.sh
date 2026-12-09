#!/bin/sh
# Writes roles and the database to backups/<UTC time>/. The files contain
# password hashes and all workspace content: keep them private and off-host.
set -eu
umask 077
compose="docker compose -f compose.prod.yaml --env-file .env.production"
dir="backups/$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$dir"
$compose exec -T db pg_dumpall -U postgres --globals-only >"$dir/globals.sql"
$compose exec -T db pg_dump -U postgres -Fc mindmesh >"$dir/mindmesh.dump"
echo "$dir"
