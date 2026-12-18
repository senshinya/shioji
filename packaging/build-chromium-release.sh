#!/bin/bash
# Also usable for a Chromium-only refresh of an existing, signed Shioji release.
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:?expected output directory}
: "${CODE_SIGN_IDENTITY:?missing signing identity}"
: "${APPLE_TEAM_ID:?missing team}"
: "${SHIOJI_UPDATE_PUBLIC_KEY:?missing public key}"
: "${NOTARY_PROFILE:?missing notary profile}"
version=$(tr -d '\r\n' < VERSION)
[[ "$CODE_SIGN_IDENTITY" != - ]] || exit 1
mkdir -p "$out"
tmp=$(mktemp -d "$out/chromium.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
python3 scripts/bundle-chromium.py "$tmp/Shioji Engine.app" "$CODE_SIGN_IDENTITY"
codesign --verify --deep --strict -R="identifier \"dev.shioji.chromium\" and anchor apple generic and certificate leaf[subject.OU] = \"$APPLE_TEAM_ID\"" "$tmp/Shioji Engine.app"
python3 scripts/verify-chromium-renderer.py "$tmp/Shioji Engine.app"
ditto -c -k --keepParent "$tmp/Shioji Engine.app" "$tmp/notary.zip"
options=(--keychain-profile "$NOTARY_PROFILE")
if [[ -n "${NOTARY_KEYCHAIN:-}" ]]; then options+=(--keychain "$NOTARY_KEYCHAIN"); fi
xcrun notarytool submit "$tmp/notary.zip" "${options[@]}" --wait --timeout 30m --output-format json > "$out/chromium-notary.json"
python3 packaging/verify-notary.py "$out/chromium-notary.json"
xcrun stapler staple "$tmp/Shioji Engine.app"
xcrun stapler validate "$tmp/Shioji Engine.app"
env -u GOROOT go run ./cmd/shioji-update package --app "$tmp/Shioji Engine.app" --version "$version" --out "$out" \
  --base-url "https://github.com/senshinya/shioji/releases/download/v$version" \
  --public-key "$SHIOJI_UPDATE_PUBLIC_KEY"
