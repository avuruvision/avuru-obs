#!/usr/bin/env bash
# Fails when the README status line names another version than the latest
# release in CHANGELOG.md. Wired into `make check`.
set -euo pipefail
cd "$(dirname "$0")/.."
latest="$(grep -m1 -oE '^## \[[0-9]+\.[0-9]+\.[0-9]+\]' CHANGELOG.md | tr -d '#[] ')"
readme="$(grep -m1 -oE '^> \*\*v[0-9]+\.[0-9]+\.[0-9]+\*\*' README.md | tr -d '>*v ' || true)"
if [ "$latest" != "$readme" ]; then
  echo "README status line says 'v${readme:-none}', CHANGELOG's latest release is v$latest" >&2
  exit 1
fi
echo "README status line matches v$latest"
