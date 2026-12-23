# 在本机发布 Shioji

Shioji 正式发布优先在 Apple Silicon Mac 上完成构建、签名、公证和验收，再将同一批产物上传到 GitHub Release。构建不依赖 Actions runner，仍需联网访问 Apple 公证服务、GitHub 和构建依赖。本机缺少必要的工具或签名条件时，再使用 [GitHub Actions 自动打包](releases.md#自动发布)。

**发布前优先跑本机 CI。** 本机检查通过且提交与两个远端的 main 一致时，无需等待 GitHub 运行器。测试失败应先排查修复，再验证最终提交。改用 [GitHub Actions 自动打包](releases.md#自动发布)时，仍须验证同一提交的远端 main CI 成功。

[准备发布机](#1-准备发布机) → [固定源码](#2-固定源码和更新说明) → [Android](#3-核对公开配置并构建-android) → [Mac 签名与公证](#4-签名并公证-mac-应用chromium-和-dmg) → [验收附件](#5-验收并挑出-10-个附件) → [发布](#6-推送标签并发布) → [清理](#7-清理和故障恢复)

## 1. 准备发布机

使用已登录桌面的 macOS 账户。安装完整 Xcode、[go.mod](../go.mod) 指定的 Go、Python 3、OpenSSL 3 或以上、GitHub CLI、Codex CLI 和 [Android 构建工具](android-verification.md#构建)。确保 `gh` 有仓库和 Release 所需权限，Git 可以访问两个远端。

| 用途 | 在哪里找 | 如何确认 |
| --- | --- | --- |
| macOS 应用、运行时、Chromium 和 DMG 签名 | 钥匙串里的 Developer ID Application 身份，或已加密的 `~/Documents/Shioji-Developer-ID.p12` | 必须包含配套私钥。对照上一正式版的证书，做一次真实签名 |
| Mac 和 Linux 更新签名 | 本次发布机使用 `~/Documents/Release Signing/{update.key,update.pub}`，首次配置默认目录为 `~/Library/Application Support/Shioji/Release Signing/` | 公钥匹配已发布版本，私钥通过 `check-key` |
| Apple 公证 | 可用的 `notarytool` profile，或有公证权限的 App Store Connect API 密钥、Key ID 和 Issuer ID | 能用同一 profile 查询公证历史 |
| Android 覆盖安装 | `~/Library/Application Support/Shioji/Release Signing/Android/` 下的 `shioji.p12` 和 `password` | 别名为 `shioji`，证书 SHA-256 与已发布版本一致 |
| iPhone、iPad 内测 | [TestFlight 专用签名库和 App Store 描述文件](releases.md#testflight-内部分发) | 独立构建 IPA，在 Apple 侧核对内部组和可测试状态 |

私钥、导出密码、API 密钥和钥匙串留在仓库外。关闭命令追踪，不把密码写进命令行、日志或聊天。iCloud 文件显示 `dataless` 时，先在 Finder 下载并确认可读。找不到原更新密钥或 Android 证书时，恢复原备份，避免已有用户失去升级能力。

## 2. 固定源码和更新说明

先按[发布准备](releases.md#确定发布提交)完成版本号、构建号、变更日志和双远端推送。以下命令在仓库根目录打开的同一个 Bash 会话中顺序执行。独立工作树避免把主目录里旧的预览工程、测试资源和历史安装包带入本次构建。

```bash
set -euo pipefail
set +x
umask 022
export GH_REPO=senshinya/shioji
repo=$(git rev-parse --show-toplevel)
git fetch origin main --tags
git fetch upstream main --tags
sha=$(git rev-parse refs/heads/main)
for remote in origin upstream; do
  test "$(git ls-remote "$remote" refs/heads/main | cut -f1)" = "$sha"
done
base=$(mktemp -d /tmp/shioji-release.XXXXXXXX)
git worktree add --detach "$base/src" "$sha"
cd "$base/src"
version=$(cat VERSION)
export RELEASE_TAG="v$version"
export SHIOJI_RELEASE_NOTES_FILE="$base/notes.md"
python3 - <<'PY'
import json, os
from pathlib import Path
v = Path("VERSION").read_text().strip()
assert json.loads(Path("cmd/shioji-mobile/mygo.json").read_text())["version"] == v
entry = Path("CHANGELOG.md").read_text().split(f"## [{v}] - ", 1)[1]
notes = entry.split("\n## [", 1)[0].split("\n", 1)[1].strip()
assert notes
Path(os.environ["SHIOJI_RELEASE_NOTES_FILE"]).write_text(notes + "\n")
PY
printf '%s  %s  %s\n' "$RELEASE_TAG" "$sha" "$base"
```

检查 `notes.md` 的版本比较链接、安装指引、协议和升级条件。GitHub 正文与 Mac 更新清单共用此文件。发布日期用 UTC。以下测试失败时保留日志，修复后对最终提交重跑。

```bash
verified_sha=$(bash scripts/local-release-ci.sh)
test "$verified_sha" = "$sha"
```

[本机 CI 脚本](../scripts/local-release-ci.sh)先准备 Mermaid 测试依赖，再跑全量 Go 测试、Swift 权限桥、MyGo 更新器、设计冻结、许可、发布脚本、凭据扫描和开发包构建。检查输出写到标准错误，全部通过后才向标准输出写入本次提交 SHA。测试使用普通文件权限，密钥目录另行限制为仅本人可读。开发包仅验证构建链，后续只从 `build/release/` 取正式附件。

## 3. 核对公开配置并构建 Android

以下三项是公开的发行身份配置。可以使用已核对的本机副本，也可以从 GitHub 的 `release` 环境读取。读取变量不会启动工作流。**先设置更新公钥，再构建移动端**，以便把 Linux 执行服务的验证公钥和目标版本写入客户端。

```bash
for name in APPLE_TEAM_ID SHIOJI_UPDATE_PUBLIC_KEY SHIOJI_ANDROID_CERT_SHA256; do
  value=$(gh variable get "$name" --repo "$GH_REPO" --env release)
  test -n "$value"
  export "$name=$value"
done
keys="$HOME/Documents/Release Signing"
test "$(cat "$keys/update.pub")" = "$SHIOJI_UPDATE_PUBLIC_KEY"
case "$(stat -f %Lp "$keys/update.key")" in
  400|600) ;;
  *) echo '请核对更新私钥的访问权限' >&2; exit 1 ;;
esac
SHIOJI_UPDATE_PRIVATE_KEY="$(cat "$keys/update.key")" \
  go run ./cmd/shioji-update check-key --public-key "$SHIOJI_UPDATE_PUBLIC_KEY"

export JAVA_HOME="$(/usr/libexec/java_home -v 17)"
export ANDROID_HOME="$HOME/Library/Android/sdk"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/28.2.13676358"
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/build-tools/36.0.0:$PATH"
store="$HOME/Library/Application Support/Shioji/Release Signing/Android"
cert=$(keytool -exportcert -keystore "$store/shioji.p12" -alias shioji \
  -storetype PKCS12 -storepass:file "$store/password" | shasum -a 256 | cut -d' ' -f1)
test "$cert" = "$SHIOJI_ANDROID_CERT_SHA256"
bash packaging/build-mobile.sh android
python3 scripts/android_signing.py --local
```

`build/mobile/android/` 下的中间包使用调试签名。正式包由 [android_signing.py](../scripts/android_signing.py) 写入 `build/release/`。如需同时发 TestFlight，串行执行 [iOS 构建和分发](releases.md#testflight-内部分发)，两个移动目标会改写同一份许可资源。IPA 不上传到 GitHub。

## 4. 签名并公证 Mac 应用、Chromium 和 DMG

**本机已有 Shioji 专用持久钥匙串时**，优先使用下方入口。它从登录钥匙串读取专用库的解锁凭据，核对签名和公证权限，调用仓库的 `packaging/build-release.sh`，结束时锁回专用库并恢复搜索列表。无需再次导入证书。完成后直接进入第 5 节。

```bash
mac="$HOME/Library/Application Support/Shioji/Release Signing/macOS"
python3 "$mac/build-release.py" --check
python3 "$mac/build-release.py"
```

**签名身份已就绪时**，用 `security find-identity -v -p codesigning` 找到与团队匹配的 Developer ID Application，设置 `CODE_SIGN_IDENTITY` 为其完整证书指纹。设置 `NOTARY_PROFILE` 为已验证的公证配置名。配置在独立钥匙串时还要设置 `NOTARY_KEYCHAIN` 为该库路径。

**构建机缺少签名身份时**，在原签名 Mac 的「钥匙串访问 → 我的证书」展开证书，确认下方有私钥，再将证书和私钥一起[导出为加密的 PKCS#12 文件](https://support.apple.com/zh-cn/guide/keychain-access/kyca35961/mac)。已有加密备份时直接复用。单独的 `.cer` 只能用于核对证书。将加密文件安全传到构建机。在本机终端执行以下可选步骤，创建和解锁时使用临时库密码，导入时输入导出文件的密码。

```bash
security list-keychains -d user > "$base/keychains.before"
kc="$base/shioji-signing.keychain-db"
security create-keychain -P "$kc"
security unlock-keychain "$kc"
security import "$HOME/Documents/Shioji-Developer-ID.p12" \
  -k "$kc" -f pkcs12 -x -T /usr/bin/codesign -T /usr/bin/security
security find-identity -v -p codesigning "$kc"
read -r -p '输入上面核对过的 Developer ID 证书指纹：' CODE_SIGN_IDENTITY
```

确认临时库在当前用户的搜索列表中，并保留原来的所有条目。若签名提示访问私钥，在本机核实请求来自 `codesign`。专用自动化可参考 [CI 签名脚本](../packaging/ci-signing.sh) 的分区设置，范围仅限本次新建的临时库。不要对登录钥匙串批量改权限。临时库的清理步骤见文末，失败时也要执行。

**需要新建临时公证配置时**，先在本机设置 `API_KEY_PATH`、`KEY_ID`、`ISSUER_ID`，并使用上面创建的临时库。已有可用 profile 时跳过此段。

```bash
export NOTARY_KEYCHAIN="$kc"
export NOTARY_PROFILE=shioji-local
xcrun notarytool store-credentials "$NOTARY_PROFILE" --keychain "$kc" \
  --key "$API_KEY_PATH" --key-id "$KEY_ID" --issuer "$ISSUER_ID"
```

两条路径都先验证签名和公证权限。核对测试程序的签名证书与上一正式版相符。只给需要签名的进程传递更新私钥。

```bash
export CODE_SIGN_IDENTITY="${CODE_SIGN_IDENTITY:?请设置已核对的证书指纹}"
export NOTARY_PROFILE="${NOTARY_PROFILE:?请设置公证配置名}"
notary=(--keychain-profile "$NOTARY_PROFILE")
if [[ -n "${NOTARY_KEYCHAIN:-}" ]]; then
  export NOTARY_KEYCHAIN
  notary+=(--keychain "$NOTARY_KEYCHAIN")
fi
xcrun notarytool history "${notary[@]}" --output-format json >/dev/null
printf 'int main(void){return 0;}\n' | xcrun clang -x c - -o "$base/probe"
codesign --force --options runtime --timestamp=none --sign "$CODE_SIGN_IDENTITY" "$base/probe"
codesign --verify --strict "$base/probe"
codesign -dv --verbose=4 "$base/probe"
SHIOJI_UPDATE_PRIVATE_KEY="$(cat "$keys/update.key")" bash packaging/build-release.sh
```

[正式打包脚本](../packaging/build-release.sh)负责签名主应用和运行时、生成两种 Linux worker、单独打包 [Chromium](../packaging/build-chromium-release.sh)，并分别提交主应用、Chromium 和 DMG 公证。三个结果都必须为 `Accepted`，且票据附加和验证成功。公证超时时先查询提交状态，避免重复提交。使用本次 Mac 打包输出的 Linux 文件，另一次构建可能有不同的时间戳和 BuildID。

## 5. 验收并挑出 10 个附件

从新工作树的 `build/release/` 逐个挑出以下文件。保留单独的 `$base/assets` 目录，只上传这里的内容。不要上传公证回执、提交 Apple 的 ZIP、应用目录、密钥或构建日志。

| 数量 | 文件 | 验收重点 |
| --- | --- | --- |
| 2 | `Shioji-<版本>-macos-arm64.dmg` 和 `.dmg.sha256` | SHA-256、签名、公证票据 |
| 2 | `Shioji-<版本>-android-arm64-v8a.apk` 和 `.apk.sha256` | [正式证书、包名、版本、ABI 和对齐](android-verification.md#发布签名) |
| 2 | `shioji-worker-linux-amd64`、`shioji-worker-linux-arm64` | [VerifyVersion](../internal/linuxworker/signature.go) 验证架构、签名、摘要和版本。逐字节比对应用内副本 |
| 2 | 主应用与 Chromium 的 `*-darwin-arm64-<SHA256>.tar.gz` | 文件名摘要、长度、解包后的身份、架构和票据。Chromium 使用组件自己的版本 |
| 2 | `update-darwin-arm64.json`、`update-chromium-darwin-arm64.json` | URL 必须指向本标签和对应归档。主应用验证 `signature` 和 `signature2`，组件验证 `api=1` 和 `signature2` |

```bash
out="$PWD/build/release"
assets="$base/assets"
mkdir "$assets"
dmg="Shioji-$version-macos-arm64.dmg"
apk="Shioji-$version-android-arm64-v8a.apk"
cp "$out/$dmg" "$out/$dmg.sha256" "$out/$apk" "$out/$apk.sha256" "$assets/"
cp "$out"/shioji-worker-linux-{amd64,arm64} "$assets/"
cp "$out"/Shioji-"$version"-darwin-arm64-*.tar.gz "$out"/Shioji-Chromium-*-darwin-arm64-*.tar.gz "$assets/"
cp "$out"/update-{,chromium-}darwin-arm64.json "$assets/"
(cd "$assets" && shasum -a 256 -c "$dmg.sha256" "$apk.sha256")
python3 scripts/verify-android-apk.py --release "$version" "$assets/$apk"
for part in app chromium dmg; do
  python3 packaging/verify-notary.py "$out/$part-notary.json"
done
codesign --verify --strict "$assets/$dmg"
xcrun stapler validate "$assets/$dmg"
spctl --assess --type execute --verbose=2 "$out/Shioji.app"
for arch in amd64 arm64; do
  cmp "$assets/shioji-worker-linux-$arch" "$out/Shioji.app/Contents/Resources/linux/shioji-worker-linux-$arch"
done
```

使用已核对的公钥验签。下面的签名消息格式对应 [shioji-update](../cmd/shioji-update/main.go)。主应用第一份签名覆盖原始摘要字节，第二份绑定应用、目标平台、版本和摘要。

```bash
python3 - "$assets" <<'PY'
import base64, hashlib, json, os, subprocess, sys, tempfile
from pathlib import Path
d = Path(sys.argv[1])
tag = os.environ["RELEASE_TAG"]
assert len(list(d.iterdir())) == 10
with tempfile.TemporaryDirectory() as tmp:
    t = Path(tmp)
    pub = base64.b64decode(os.environ["SHIOJI_UPDATE_PUBLIC_KEY"], validate=True)
    (t/"key").write_bytes(bytes.fromhex("302a300506032b6570032100") + pub)
    def verify(sig, message):
        (t/"sig").write_bytes(base64.b64decode(sig, validate=True))
        (t/"msg").write_bytes(message)
        subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-keyform", "DER",
                        "-inkey", t/"key", "-sigfile", t/"sig", "-rawin", "-in", t/"msg"], check=True)
    for suffix, kind in [("", "archive"), ("chromium-", "component-chromium-v1")]:
        m = json.loads((d/f"update-{suffix}darwin-arm64.json").read_text())
        v = m["version"]
        prefix = "Shioji-Chromium" if suffix else "Shioji"
        archive, = d.glob(f"{prefix}-{v}-darwin-arm64-*.tar.gz")
        with archive.open("rb") as f:
            h = hashlib.file_digest(f, "sha256").hexdigest()
        assert archive.name == f"{prefix}-{v}-darwin-arm64-{h}.tar.gz"
        assert archive.stat().st_size == m["size"]
        assert m["url"] == f"https://github.com/senshinya/shioji/releases/download/{tag}/{archive.name}"
        if suffix:
            assert m["api"] == 1
        else:
            assert tag == "v" + v
            assert m["notes"].strip() == Path(os.environ["SHIOJI_RELEASE_NOTES_FILE"]).read_text().strip()
            verify(m["signature"], bytes.fromhex(h))
        verify(m["signature2"], f"mygo-update-file-2\napp dev.shioji.app\nkind {kind}\ntarget darwin-arm64\nversion {v}\nfrom \nsha256 {h}\n".encode())
PY
```

验签后把两份归档解压到空目录。分别对 `Shioji.app` 和 `Shioji Engine.app` 执行 `codesign --verify --deep --strict`、`codesign -dv --verbose=4` 和 `xcrun stapler validate`，核对团队、Hardened Runtime、版本、arm64 和包名 `dev.shioji.app`、`dev.shioji.chromium`。再用 `python3 scripts/verify-chromium-renderer.py "<解包目录>/Shioji Engine.app"` 验证实际渲染。

## 6. 推送标签并发布

**仅在获准发布且验收通过后执行。** 核对第 2 节本机 CI 返回的提交号。核对两端 `main` 仍是本次 SHA，且标签、同名草稿和正式版均不存在。已有部分结果时从实际状态接续，不强推、不移动标签、不覆盖已发布的附件。

```bash
test "$verified_sha" = "$sha"
test "$(git rev-parse HEAD)" = "$sha"
test -z "$(git status --porcelain)"
for remote in origin upstream; do
  test "$(git ls-remote "$remote" refs/heads/main | cut -f1)" = "$sha"
  existing=$(git ls-remote "$remote" "refs/tags/$RELEASE_TAG")
  test -z "$existing"
done
git tag -a "$RELEASE_TAG" -m "Shioji $RELEASE_TAG" "$sha"
for remote in origin upstream; do
  git push "$remote" "refs/tags/$RELEASE_TAG"
  test "$(git ls-remote "$remote" "refs/tags/$RELEASE_TAG^{}" | cut -f1)" = "$sha"
done
gh release create "$RELEASE_TAG" --repo "$GH_REPO" --verify-tag --draft \
  --title "Shioji $RELEASE_TAG" --notes-file "$SHIOJI_RELEASE_NOTES_FILE"
gh release upload "$RELEASE_TAG" --repo "$GH_REPO" "$assets"/*.{apk,dmg,sha256,tar.gz} "$assets"/shioji-worker-linux-*
gh release upload "$RELEASE_TAG" --repo "$GH_REPO" "$assets"/update-*.json
gh release view "$RELEASE_TAG" --repo "$GH_REPO" --json isDraft,isPrerelease,tagName,body,assets > "$base/draft.json"
python3 - "$assets" "$base/draft.json" <<'PY'
import hashlib, json, os, sys
from pathlib import Path
d = Path(sys.argv[1])
draft = json.loads(Path(sys.argv[2]).read_text())
assert draft["isDraft"] and not draft["isPrerelease"]
assert draft["tagName"] == os.environ["RELEASE_TAG"]
assert draft["body"].strip() == Path(os.environ["SHIOJI_RELEASE_NOTES_FILE"]).read_text().strip()
assert len(draft["assets"]) == 10
assert {a["name"] for a in draft["assets"]} == {p.name for p in d.iterdir()}
for a in draft["assets"]:
    p = d/a["name"]
    assert a["state"] == "uploaded" and p.stat().st_size == a["size"] > 0
    with p.open("rb") as f:
        assert a["digest"] == "sha256:" + hashlib.file_digest(f, "sha256").hexdigest()
PY
```

先对照本地文件检查草稿正文及 10 项附件的 `name`、`size`、`state=uploaded` 和 `digest=sha256:<摘要>`。上传中断时只补缺失项。确认无误后再公开。

```bash
gh release edit "$RELEASE_TAG" --repo "$GH_REPO" --draft=false --latest
gh run list --repo "$GH_REPO" --workflow release.yml --event release --commit "$sha"
```

**公开草稿会触发 [release.yml](../.github/workflows/release.yml)。** 已选择本机发布时，立即核对自动任务的事件、标签和提交，仅用 `gh run cancel <运行编号> --repo "$GH_REPO"` 取消本次重复打包任务，并确认它未替换附件。不要停用仓库工作流。常规自动发布仍走[原流程](releases.md#自动发布)。

从公开 Release 下载到新目录，比对文件清单和每个字节，并从公开更新地址回读两份清单。

```bash
gh release view --repo "$GH_REPO" --json tagName,isDraft,isPrerelease,url
gh release download "$RELEASE_TAG" --repo "$GH_REPO" --dir "$base/downloaded"
diff -qr "$assets" "$base/downloaded"
for feed in update-darwin-arm64.json update-chromium-darwin-arm64.json; do
  curl -fsSL --retry 3 "https://github.com/$GH_REPO/releases/latest/download/$feed" | cmp - "$assets/$feed"
done
```

确认最新正式版指向目标标签，旧版 Android 客户端可发现更新、当前版本不重复提示。TestFlight 单独核对构建有效且未过期、`Shioji Internal` 分组成员关系及 `IN_BETA_TESTING` 状态。保留发布链接、提交、验收结果和公证回执。

## 7. 清理和故障恢复

- **成功、失败或中断后都清理。** 若第 4 节创建了临时库，只锁定并删除这一个库。使用 `security lock-keychain "$kc"`、`security delete-keychain "$kc"`，再用 `security list-keychains -d user | diff - "$base/keychains.before"` 核对搜索列表。保留原有钥匙串、签名备份和 profile。
- **签名失败。** SSH 会话即使能列出证书，也可能因登录钥匙串被锁而返回 `errSecInternalComponent`。回到签名机桌面解锁，或使用加密导出文件和临时库。不要发送登录密码、关闭访问控制或重新生成更新密钥。
- **验收结束。** 将 `assets` 和需要的回执保存到本机受限目录。确认临时工作树没有其他改动，再执行 `cd "$repo"` 和 `git worktree remove "$base/src"`。不要清理主工作区的用户文件或其他工作树。

## 首次验证记录

[2026-12-22 的 v0.34.0](https://github.com/senshinya/shioji/releases/tag/v0.34.0) 使用提交 `a7e1e68c`。GitHub 连续三次未分配到 Apple Silicon runner，用户仅对该版本授权用本机验证替代远端 CI。主应用、Chromium 和 DMG 均通过公证，10 个附件全部回下载核对，TestFlight 内部构建为 122。

当次机器的 `build/release-v0.34.0/` 保存了版本专用的辅助脚本和回执，属于 Git 忽略目录。新版本使用本文中的仓库脚本和当前版本信息，不依赖该目录或复用旧的验收标记。
