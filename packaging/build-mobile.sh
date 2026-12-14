#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

platform=${1:-ios/simulator}
if [[ $# -gt 0 ]]; then
  shift
fi

# Omit unused Tailscale features from the embedded outbound iOS tsnet node.
# Keep netstack, health, ipnbus, udptransport, nattraversal, portmapper, gro,
# cachenetmap, dns, dnsresolvecache, bakedroots, useproxy, tailnetlock, posture,
# and serve/acme (required by tailscale.com/tsnet).
ts_omit_tags=(
  ts_omit_ace
  ts_omit_advertiseexitnode
  ts_omit_advertiseroutes
  ts_omit_appconnectors
  ts_omit_aws
  ts_omit_bird
  ts_omit_c2n
  ts_omit_captiveportal
  ts_omit_capture
  ts_omit_cliconndiag
  ts_omit_clientmetrics
  ts_omit_clientupdate
  ts_omit_cloud
  ts_omit_colorable
  ts_omit_completion
  ts_omit_completion_scripts
  ts_omit_conn25
  ts_omit_connreject
  ts_omit_dbus
  ts_omit_debug
  ts_omit_debugeventbus
  ts_omit_debugportmapper
  ts_omit_desktop_sessions
  ts_omit_doctor
  ts_omit_drive
  ts_omit_favorites
  ts_omit_flashappliance
  ts_omit_hujsonconf
  ts_omit_identityfederation
  ts_omit_iptables
  ts_omit_kube
  ts_omit_logtail
  ts_omit_netlog
  ts_omit_oauthkey
  ts_omit_osrouter
  ts_omit_outboundproxy
  ts_omit_peerapiclient
  ts_omit_peerapiserver
  ts_omit_portlist
  ts_omit_qrcodes
  ts_omit_relayserver
  ts_omit_remoteconfig
  ts_omit_routecheck
  ts_omit_runtimemetrics
  ts_omit_sdnotify
  ts_omit_serviceclientprefs
  ts_omit_ssh
  ts_omit_synology
  ts_omit_syslog
  ts_omit_syspolicy
  ts_omit_systray
  ts_omit_taildrop
  ts_omit_tap
  ts_omit_tpm
  ts_omit_unixsocketidentity
  ts_omit_useexitnode
  ts_omit_usermetrics
  ts_omit_useroutes
  ts_omit_wakeonlan
  ts_omit_webbrowser
  ts_omit_webclient
)
mobile_go_tags=$(IFS=,; echo "${ts_omit_tags[*]}")
mobile_goflags=()
merged_tags=$mobile_go_tags
for flag in ${GOFLAGS:-}; do
  case "$flag" in
    -tags=*|--tags=*)
      extra_tags=${flag#*=}
      if [[ -n "$extra_tags" ]]; then
        merged_tags="$extra_tags,$merged_tags"
      fi
      ;;
    *)
      mobile_goflags+=("$flag")
      ;;
  esac
done
mobile_goflags+=("-tags=$merged_tags")

if [[ -n "${SHIOJI_UPDATE_PUBLIC_KEY:-}" ]]; then
  [[ "$SHIOJI_UPDATE_PUBLIC_KEY" =~ ^[A-Za-z0-9+/]{43}=$ ]] || { echo "Invalid update verification key." >&2; exit 1; }
  linux_version=$(tr -d '\r\n' < VERSION)
  [[ "$linux_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 1
  export MYGO_LDFLAGS="${MYGO_LDFLAGS:-} -X shioji/internal/linuxworker.PublicKey=$SHIOJI_UPDATE_PUBLIC_KEY -X shioji/internal/mobileclient.LinuxWorkerVersion=$linux_version"
fi
resource_dir=cmd/shioji-mobile/resources
mkdir -p "$resource_dir"
rm -f "$resource_dir/worker-macos-arm64.data" "$resource_dir/worker-runtime-macos-arm64.data"
notice_asset=$(mktemp "$resource_dir/.licenses.XXXXXX")
trap 'rm -f "$notice_asset"' EXIT

GOFLAGS="${mobile_goflags[*]}" python3 scripts/generate-third-party-notices.py --goos "${platform%%/*}" --mobile-output "$notice_asset"
chmod 644 "$notice_asset"
mv -f "$notice_asset" "$resource_dir/THIRD_PARTY_NOTICES.json"

mygo="$PWD/build/mobile/mygo"
mkdir -p "$(dirname "$mygo")"
(cd third_party/mygo && go build -o "$mygo" ./cmd/mygo)
GOFLAGS="${mobile_goflags[*]}" "$mygo" build -platform "$platform" "$@" cmd/shioji-mobile

if [[ "$platform" == android ]]; then
  version=$(python3 -c 'import json; print(json.load(open("cmd/shioji-mobile/mygo.json"))["version"])')
  python3 scripts/verify-android-apk.py "build/mobile/android/shioji-$version.apk"
fi
