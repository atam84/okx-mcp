#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="$(go env GOROOT)/bin:$PATH"
unformatted=$(git ls-files -z '*.go' | xargs -0 gofmt -l)
if [[ -n "$unformatted" ]]; then
  echo "Run gofmt on these files:"
  echo "$unformatted"
  exit 1
fi
export LINT_CONFIG="$PWD/.golangci.yml"
scripts/ci/modules.sh bash -ec '
  go mod verify
  go vet ./...
  golangci-lint run --config "$LINT_CONFIG" ./...
  go test -race -count=1 ./...
'
git diff --exit-code -- '*.mod' '*.sum'
