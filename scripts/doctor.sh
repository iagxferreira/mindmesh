#!/usr/bin/env sh
set -u

missing=0

check() {
  label=$1
  shift
  if output=$("$@" 2>&1); then
    printf 'OK       %-18s %s\n' "$label" "$(printf '%s\n' "$output" | head -n 1)"
  else
    printf 'MISSING  %s\n' "$label"
    missing=1
  fi
}

printf 'Mindmesh development prerequisites\n\n'
check Git git --version
check Go go version
check Node node --version
check npm npm --version
check Docker docker --version
check Compose docker compose version

if command -v docker >/dev/null 2>&1; then
  check 'Docker daemon' docker info --format '{{.ServerVersion}}'
fi

printf '\nNative Linux desktop prerequisites (browser tests do not verify these)\n'
if [ "$(uname -s)" = Linux ]; then
  check GTK3 pkg-config --modversion gtk+-3.0
  if pkg-config --exists webkit2gtk-4.1 2>/dev/null; then
    check WebKitGTK pkg-config --modversion webkit2gtk-4.1
  else
    check WebKitGTK pkg-config --modversion webkit2gtk-4.0
  fi
else
  printf 'INFO     Native prerequisites depend on the host operating system.\n'
fi

printf '\nNo packages were installed and no services or volumes were changed.\n'
if [ "$missing" -ne 0 ]; then
  printf 'Some workflows are blocked by the missing prerequisites above.\n'
  exit 1
fi
