#!/bin/sh
# The repo's checks, run the same way by the pre-commit hook and agents.
#   scripts/check.sh        gofmt, build, vet, tests, golangci-lint (when installed)
#   scripts/check.sh fast   gofmt and vet only (the pre-commit hook)
#   scripts/check.sh fmt    gofmt only
# Worktrees live in the repo under the ignored .claude/worktrees/. gofmt reads tracked and new files but skips
# ignored ones, so a nested worktree never fails this run and a new file is checked before its first commit.
# The ./... patterns below skip dot folders on their own.

set -e
cd "$(git rev-parse --show-toplevel)"

mode="${1:-full}"

unformatted=$(git ls-files --cached --others --exclude-standard -- '*.go' | xargs gofmt -l)
if [ -n "$unformatted" ]; then
  echo "gofmt would change:"
  echo "$unformatted"
  exit 1
fi
[ "$mode" = fmt ] && exit 0

go vet ./...
[ "$mode" = fast ] && exit 0

go build ./...
go test -count=1 ./...
scripts/deadcode.sh
if command -v golangci-lint >/dev/null 2>&1; then
  golangci-lint run ./...
else
  echo "golangci-lint not installed; skipped"
fi
