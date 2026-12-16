package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/linuxworker"
	"strings"
)

// Linux artifacts are data on the controller. Never execute the remote
// architecture locally or use the Darwin worker as a Linux fallback.
type LinuxArtifact func(context.Context, string) (*os.File, error)

func bundledLinux(binary string) LinuxArtifact {
	return func(_ context.Context, arch string) (*os.File, error) {
		if !linuxworker.Supported(arch) || !filepath.IsAbs(binary) {
			return nil, ErrWorkerMissing
		}
		return os.Open(filepath.Join(filepath.Dir(binary), "../Resources/linux", linuxworker.Name(arch)))
	}
}

func (s SSH) WithWorker(info WorkerInfo) SSH {
	s.Worker, s.StateDirectory = StableWorkerPath(info.Worker, info.Directory), info.Directory
	s.LinuxArch = ""
	if info.Build != nil && info.Build.OS == "linux" {
		s.LinuxArch = info.Build.Arch
	}
	return s
}

func (s SSH) InspectCandidate(ctx context.Context, binary string) (domain.WorkerBuild, error) {
	if s.LinuxArch == "" {
		return InspectWorker(ctx, binary)
	}
	f, e := bundledLinux(binary)(ctx, s.LinuxArch)
	if e != nil {
		return domain.WorkerBuild{}, e
	}
	defer f.Close()
	return linuxworker.Verify(f, s.LinuxArch)
}

const linuxCheck = `set -eu
umask 077
case "$(uname -sm)" in
  'Linux x86_64'|'Linux amd64') arch=amd64 ;;
  'Linux aarch64'|'Linux arm64') arch=arm64 ;;
  *) echo '不支持此 Linux 架构' >&2; exit 1 ;;
esac
owner=$(id -u)
[ "$owner" != 0 ] || { echo '请使用普通用户连接 Linux 设备' >&2; exit 1; }
root="$HOME/.local/state/shioji/worker"
worker="$root/shioji-worker"
[ "$(printf %s "$root/supervisor.sock" | wc -c)" -lt 108 ] || { echo '用户目录过长，无法创建本地执行服务套接字' >&2; exit 1; }
private_dir() {
  [ -d "$1" ] && [ ! -L "$1" ] && [ "$(stat -c %u:%a "$1")" = "$owner:700" ]
}
check_root() {
  case "$(stat -f -c %T "$root")" in
    nfs|nfs4|smb2|cifs|fuse.sshfs) echo '执行服务需要本地存储目录' >&2; return 1 ;;
  esac
  [ ! -L "$HOME/.local/state/shioji" ] && private_dir "$root" && [ ! -L "$root/state.sqlite" ]
}
ensure_linux() {
  check_root || exit 1
  [ ! -L "$worker" ] && [ -f "$worker" ] && [ "$(stat -c %u:%a "$worker")" = "$owner:700" ] || exit 1
  exec "$worker" --ensure --state-dir "$root"
}
`

func linuxProbe(directory string) string {
	expected := ""
	if directory != "" {
		expected = `[ "$root" = ` + shellQuote(directory) + ` ] || exit 1
[ -f "$root/state.sqlite" ] && [ ! -L "$root/state.sqlite" ] || { echo '设备数据缺失，请核对原设备' >&2; exit 1; }
[ -f "$worker" ] || { echo '已绑定的 Linux 执行服务缺失，请核对原设备' >&2; exit 1; }
`
	}
	return `if [ "$(uname -s)" = Linux ]; then
` + linuxCheck + expected + `
if [ -e "$root" ] || [ -L "$root" ]; then
  check_root || { echo 'Linux 执行目录权限无效' >&2; exit 1; }
  if [ -e "$worker" ] || [ -L "$worker" ]; then ensure_linux; fi
  [ ! -e "$root/state.sqlite" ] && [ ! -e "$root/worker.sock" ] || { echo '已有执行数据缺少入口，已保留原数据' >&2; exit 1; }
fi
printf 'shioji-linux-missing-v1 %s\n' "$arch"
exit 45
fi
`
}

func installLinux(ctx context.Context, arch string, run WorkerBootstrapCommand, open LinuxArtifact) (WorkerInfo, error) {
	var none WorkerInfo
	if !linuxworker.Supported(arch) {
		return none, errors.New("Linux 执行架构无效")
	}
	if open == nil {
		return none, ErrWorkerMissing
	}
	file, e := open(ctx, arch)
	if e != nil {
		return none, e
	}
	defer file.Close()
	info, e := linuxworker.Verify(file, arch)
	if e != nil {
		return none, e
	}
	script := linuxCheck + `
[ "$arch" = ` + shellQuote(arch) + ` ] || exit 1
[ ! -L "$HOME/.local/state/shioji" ] && [ ! -L "$root" ] || exit 1
mkdir -p "$root"
check_root || exit 1
[ ! -L "$root/.install.lock" ] || exit 1
exec 9>"$root/.install.lock"
flock -w 90 9
tmp=$(mktemp "$root/.install.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
actual=$(sha256sum "$tmp")
[ "${actual%% *}" = ` + shellQuote(info.BuildID) + ` ] || { echo 'Linux worker 传输不完整' >&2; exit 1; }
if [ ! -e "$worker" ] && [ ! -L "$worker" ]; then
  [ ! -e "$root/state.sqlite" ] && [ ! -e "$root/worker.sock" ] || exit 1
  chmod 700 "$tmp"
  "$tmp" --describe >/dev/null
  ln "$tmp" "$worker"
fi
rm -f "$tmp"
trap - EXIT
exec 9>&-
ensure_linux
`
	var output, diag bytes.Buffer
	_, e = run(ctx, "/bin/sh -c "+shellQuote(script), file, &boundedWriter{w: &output, remaining: 16384}, &boundedWriter{w: &diag, remaining: 2048})
	if e != nil {
		return none, fmt.Errorf("Linux 执行服务安装失败：%s (%w)", strings.TrimSpace(diag.String()), e)
	}
	result, e := decodeBootstrapInfo(output.Bytes())
	if e != nil {
		return none, e
	}
	if result.Build == nil || result.Build.OS != "linux" || result.Build.Arch != arch {
		return none, errors.New("Linux 服务平台与目标不符")
	}
	result.Worker, e = linuxWorkerEntry(ctx, result.Directory, result.Worker, run)
	if e != nil {
		return none, e
	}
	return result, nil
}

// Linux /proc/self/exe resolves a symlinked home, but --state-dir and the
// service registration use $HOME. Only accept the physical path of that
// fixed entry, checked on the execution device, and keep the logical route.
func linuxWorkerEntry(ctx context.Context, directory, worker string, run WorkerBootstrapCommand) (string, error) {
	invalid := errors.New("无效的 Linux 执行服务路径")
	if !filepath.IsAbs(directory) || !filepath.IsAbs(worker) || strings.ContainsAny(directory+worker, "\x00\r\n") {
		return "", invalid
	}
	entry := filepath.Join(directory, "shioji-worker")
	if worker == entry {
		return entry, nil
	}
	const resolve = `set -eu
root="$HOME/.local/state/shioji/worker"
[ ! -L "$HOME/.local/state/shioji" ] && [ ! -L "$root" ] || exit 1
cd -P "$root"
[ -f shioji-worker ] && [ ! -L shioji-worker ] || exit 1
printf '%s\n%s/shioji-worker\n' "$root" "$(pwd -P)"
`
	var paths bytes.Buffer
	_, err := run(ctx, "/bin/sh -c "+shellQuote(resolve), nil, &boundedWriter{w: &paths, remaining: 16384}, io.Discard)
	if err != nil {
		return "", fmt.Errorf("无法核对 Linux 执行服务路径：%w", err)
	}
	if paths.String() != directory+"\n"+worker+"\n" {
		return "", invalid
	}
	return entry, nil
}
