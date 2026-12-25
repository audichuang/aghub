#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
    printf 'gofmt needed:\n%s\n' "$unformatted" >&2
    exit 1
fi
for os in linux darwin windows; do
    echo "go vet ($os)"
    GOOS=$os go vet ./...
    GOOS=$os go vet -tags strict ./internal/parity
done
go mod tidy -diff
# Installed for the host first: `go run` under another GOOS would build the tool
# itself for that OS. GOTOOLCHAIN=auto: it may need a newer Go than ours.
bin=$(mktemp -d)
GOBIN=$bin GOTOOLCHAIN=auto go install "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION"
for os in linux darwin windows; do
    echo "govulncheck ($os)"
    GOOS=$os "$bin/govulncheck" ./...
done
