#!/usr/bin/env bash
# Verifies the mc-spec repository the way CI does: formatting, vet, the race
# test suite and a static CGO_ENABLED=0 build.
#
# Usage: scripts/verify.sh
set -euo pipefail

cd "$(dirname "$0")/.."

echo "== gofmt =="
unformatted="$(gofmt -l .)"
if [[ -n "$unformatted" ]]; then
  echo "Files not formatted with gofmt:" >&2
  echo "$unformatted" >&2
  exit 1
fi

echo "== go vet =="
go vet ./...

echo "== go test -race =="
go test -race ./...

echo "== go build (CGO_ENABLED=0) =="
CGO_ENABLED=0 go build ./...

echo "verify: all checks passed"
