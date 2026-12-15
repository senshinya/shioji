#!/bin/bash
# Run native arm64 tests using an explicitly selected emulator. No app install.
set -euo pipefail
cd "$(dirname "$0")/.."
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Library/Android/sdk}}
ndk=${ANDROID_NDK_HOME:-"$sdk/ndk/28.2.13676358"}
adb="$sdk/platform-tools/adb"
if [[ ! ${ANDROID_SERIAL:-} =~ ^emulator-[0-9]+$ ]]; then
  echo "Select an ARM64 AVD using ANDROID_SERIAL=emulator-<port>" >&2
  exit 1
fi
if ! "$adb" shell getprop ro.product.cpu.abilist | grep -q arm64-v8a; then
  echo "The selected AVD must support arm64-v8a" >&2
  exit 1
fi
export GOOS=android GOARCH=arm64 CGO_ENABLED=1
export CC="$ndk/toolchains/llvm/prebuilt/darwin-x86_64/bin/aarch64-linux-android30-clang"
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -Wl,-z,max-page-size=16384"
tmp=$(mktemp -d)
remote=/data/local/tmp/shioji-tests.${tmp##*.}
trap 'rm -rf "$tmp"; "$adb" shell rm -rf "$remote"' EXIT
"$adb" shell mkdir "$remote"
result=0
for pkg in internal/androidupdate internal/mobileclient internal/diagram internal/conversationui cmd/shioji-mobile; do
  echo "Testing $pkg"
  go test -p 2 -c -o "$tmp/client.test" "./$pkg"
  "$adb" push "$tmp/client.test" "$remote/client.test"
  "$adb" shell "cd $remote && chmod 700 client.test && TMPDIR=$remote ./client.test -test.v" || result=1
done
exit "$result"
