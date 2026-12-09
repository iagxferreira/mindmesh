#!/bin/sh
# Restores a backup into an EMPTY database volume. It refuses to overwrite data.
# Use the same .env.production as the backup, or run `migrate` afterwards.
set -eu
dir=${1:?usage: deploy/restore.sh backups/<time>}
test -f "$dir/globals.sql" && test -f "$dir/mindmesh.dump"
compose="docker compose -f compose.prod.yaml --env-file .env.production"
$compose up -d --wait db
tables=$($compose exec -T db psql -U postgres -d mindmesh -Atc "select count(*) from pg_tables where schemaname in ('app','auth','public')")
[ "$tables" = 0 ] || { echo "The database is not empty; nothing was changed." >&2; exit 1; }
# "role postgres already exists" is expected from the globals file.
$compose exec -T db psql -U postgres -d postgres -q <"$dir/globals.sql"
$compose exec -T db pg_restore -U postgres -d mindmesh --exit-on-error <"$dir/mindmesh.dump"
echo "Restored $dir. Start the stack with: make prod-up"
