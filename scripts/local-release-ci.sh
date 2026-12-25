#!/bin/bash
# Run at the root of a clean release checkout. Only the verified commit goes to stdout.
set -euo pipefail
sha=$(git rev-parse HEAD)
{
  test "$(uname -s)/$(uname -m)" = Darwin/arm64
  test -z "$(git status --porcelain)"
  python3 scripts/bundle-diagram.py
  go test -timeout 20m ./...
  swift test --package-path native/permission-flow --scratch-path build/native/permission-flow --force-resolved-versions
  (cd third_party/mygo && go test . ./ui ./plugins/updater)
  python3 scripts/verify-design-freeze.py --repository
  python3 scripts/generate-third-party-notices.py --check
  python3 -m unittest discover -s scripts -p 'test_*.py'
  bash scripts/scan-secrets.sh
  bash packaging/build-dev.sh
  test -z "$(git status --porcelain)"
  test "$(git rev-parse HEAD)" = "$sha"
} >&2
printf '%s\n' "$sha"
