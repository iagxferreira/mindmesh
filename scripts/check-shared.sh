#!/usr/bin/env sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root/packages/go"

export GOWORK=off
unformatted=$(gofmt -l api client)
if [ -n "$unformatted" ]; then
  echo "Go formatting required:"
  echo "$unformatted"
  exit 1
fi
go vet ./...
go test -race ./...
