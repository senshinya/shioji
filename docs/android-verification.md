# Android 构建与验收

[正式规格](android-support.md)定义交付条件。本页记录复现方法和已验证范围。自动化测试只使用本地 AVD。真机测试使用独立的离线示例和普通安装包，不读取已有设备凭据。

## 构建

在 Apple Silicon Mac 上使用 JDK 17、Android SDK 36、Build Tools 36.0.0 和 NDK 28.2.13676358。本次同时安装了 Build Tools 35.0.0。MyGo 使用仓库内固定版本。构建 iOS 和 Android 时串行运行，两个目标都会生成各自的依赖声明资源。

```sh
export JAVA_HOME="$(/usr/libexec/java_home -v 17)"
export ANDROID_HOME="$HOME/Library/Android/sdk"
export PATH="$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator:$PATH"
packaging/build-mobile.sh android
python3 scripts/verify-design-freeze.py --repository
```

APK 位于 `build/mobile/android/`。脚本自动调用 `scripts/verify-android-apk.py` 检查签名、包标识、minSdk、targetSdk、ABI、未压缩原生库的 ZIP 偏移，以及 ELF LOAD 段的对齐。这里的中间包使用调试证书。调试包与正式包签名不同，不能互相覆盖安装。请在独立的测试环境验收，避免卸载已有安装造成数据丢失。

## 应用内更新

手机和平板进入「设置 → 关于 → 检查更新」，也可以在设置中搜索「更新」。检查由用户发起，只读 GitHub 最新正式版。应用按发布脚本的版本号规则比较已安装版本，仅下载同一标签下的 `Shioji-<版本>-android-arm64-v8a.apk`。下载在应用私有缓存完成，核对 GitHub 资产大小和 SHA-256，再由 Android 核对包名、版本、最低系统版本和当前安装的签名证书。

- 在独立模拟器安装旧版本，检查新版版本号和下载大小。取消下载后确认临时文件移除。重新下载时切换设置页或旋转平板，进度不应重置。
- 点击「安装更新」时才请求系统的安装来源权限。拒绝后可重试。允许后需要在系统安装器确认覆盖安装。取消安装可以复用已校验的下载，安装成功后下次启动会清理旧安装包。
- 使用同一测试证书签名的两个版本验收覆盖升级。更新后核对系统版本号、原应用数据及「已是最新版本」。用不同签名的 APK 验证拒绝覆盖，不能通过卸载旧应用处理冲突。
- `go test ./internal/androidupdate` 离线覆盖正式版筛选、重定向限制、下载中断和摘要校验。正式版分发还需按下节核对发布证书。

## 发布签名

[首次签名配置](releases.md#4-配置-android-apk-签名)完成后，在上面的构建环境中执行以下命令。先用 `packaging/build-mobile.sh android` 构建，省略 `-debug`。本地复验使用同一份项目密钥，证书指纹取自 GitHub 的 `release` 环境。

```sh
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/build-tools/36.0.0:$PATH"
export RELEASE_TAG="v$(cat VERSION)"
export SHIOJI_ANDROID_CERT_SHA256="$(gh variable get SHIOJI_ANDROID_CERT_SHA256 --repo senshinya/shioji --env release)"
python3 scripts/android_signing.py --local
```

发布后将同一标签的 APK 和校验文件下载到空目录，设置 `dir` 为该目录。在仓库根目录运行下列检查。本地验收时可将 `dir` 设为 `build/release`。

```sh
apk="Shioji-${RELEASE_TAG#v}-android-arm64-v8a.apk"
(cd "$dir" && shasum -a 256 -c "$apk.sha256")
python3 scripts/verify-android-apk.py --release "${RELEASE_TAG#v}" "$dir/$apk"
```

## 模拟器测试

使用 Android 16 API 36 默认 ARM64 镜像。先运行 `adb devices`，将下面的设备号换成实际选择的模拟器。脚本将 Go 测试程序推送到临时目录并清理，不要求安装客户端。

```sh
export ANDROID_SERIAL=emulator-5584
scripts/test-android.sh
```

独立 Go 进程没有 Java Activity。此时 MyGo 按字符类别估算字距，允许测试换行、布局状态和图表标签。真实 App 仍通过 Android Paint 测量和绘制，1 DIP 字形对齐、输入法与系统栏需在运行中的 App 中核对。

## 离线页面

仅在隔离的 AVD 中安装预览构建。普通构建禁止从启动参数设置环境变量。预览中的工作区名称来自共用数据，包含 Shioji iOS 等示例名称。

```sh
packaging/build-mobile.sh android -debug
adb install -r build/mobile/android/shioji-0.21.2.apk
adb shell am start -S -W -n ai.shioji.mobile/dev.mygo.MyGoActivity --es mygo.env SHIOJI_PREVIEW=--preview-session
```

将最后一个参数的预览值换成 `--preview-board-pad-diff` 可在宽窗测试改动审阅，换成 `--preview-board-transcript-mermaid` 可检查中文图表，换成 `--preview-board-transcript-tool-arrival` 可观察流式工具消息。设置窗口尺寸时以像素为单位，按实际 density 换算 dp。改变尺寸和主题时不重启 Activity，核对进程号、当前会话、阅读位置和未发送草稿。完成后执行 `adb shell wm size reset`、`adb shell wm density reset` 和 `adb shell cmd device_state state reset`。

## 本次本地验证范围

- 设备包括 Pixel 7（`ShiojiPhone`）、Pixel Tablet（`ShiojiTablet`）和 7.6 英寸 Fold-in（`ShiojiBook`）AVD。Pixel Fold 设备配置与默认镜像不兼容，因此采用同镜像支持的通用折叠屏配置。
- 在 Pixel Tablet 同一进程内切换 1280、740、412 dp，检查双栏、导航栏、会话详情、底部导航与系统返回。输入未发送文本后切回大窗，核对同一会话和草稿。录屏中的手机尺寸由平板 AVD 调整窗口得到。
- 在折叠屏 AVD 上用 `adb emu fold`、`adb emu unfold` 切换系统姿态。设备姿态与实际可用窗口宽度分开验证。同一会话的 `connection.go` 在 960 → 412 → 960 dp 保留文件序号与差异正文，1360 dp 同时显示主栏、会话和审阅。中等窗口与宽屏的设置弹窗分别检查。
- 真正安装的非调试包为 `ai.shioji.mobile` 0.21.2（2102），即使传入预览参数也打开未添加设备的真实首页。启动图标复用项目现有图标素材。Android APK 专用第三方声明包含 QuickJS-NG v0.11.0。
- 在 ARM64 模拟器上单独执行的四个测试包共通过 158 项顶层测试，其中移动客户端 98 项、图表 3 项（含 14 类图表子测试）、共享会话 UI 53 项、Android 入口与布局 4 项。独立测试只覆盖选中的包，桌面端和真实网络验收另计。
- 系统提供了三键、手势和任务栏场景。截图及录屏保存在本机 `build/mobile/android-verification/`，不进入 Git。高负载下模拟器曾报告 System UI 无响应，录屏不能用作刷新率或性能验收依据。
- 真机 Android 11、其他厂商挖孔与任务栏策略、真实 Gboard 中文组合、无障碍、PDF 与文件选择器、真实 SSH 与 Tailnet、Doze、切网、授权回跳和密钥持久化仍需设备环境验收。未使用用户节点进行注册或连接，未发布 APK。

## OPPO Pad Mini 真机记录（2026-12-13）

OPD2515，Android 17（API 37），ColorOS 17，1680 × 2520 px，420 dpi。普通版 0.21.2（2102）在横屏和竖屏都能冷启动。安装文件的 SHA-256 与本地 APK 一致。横屏 960 dp 显示主从双栏，竖屏 640 dp 显示左侧导航栏。测试结束后恢复原有横屏锁定，卸载独立示例包，保留普通版。

- 真机会话测试使用独立包名 `ai.shioji.mobile.oppopreview`，在临时构建中固定离线示例 `--preview-board-pad-diff`。横屏打开 `connection.go`，转到竖屏检查文件页和设置弹窗，再返回横屏。同一进程内保留审阅文件、文件序号和未发送中文草稿。
- 全屏手势模式的状态栏为 105 px，底部任务栏为 18 px，底部可点击系统区域为 0。应用收到的横屏窗口挖孔值为零，系统显示层报告左侧有挖孔。截图无法验证实体镜头边缘，仍需在实物上目视检查。
- 横屏分体键盘高 764 px。修复前，四条待发消息令输入框超出可见范围。修复后，高度不足时队列缩短，输入区随内容增长保持底部操作行可见。验证拼音输入、选择「你好」、回车换行、六行草稿及收起键盘。没有发送消息。回归测试为 `TestAndroidLandscapeComposerClearsSplitKeyboard`。
- 截图在本机 `build/mobile/android-verification/oppo/`。可对比 `before-ime.png` 与 `fixed-ime.png`。普通版首页见 `release-wide.png` 与 `release-portrait.png`。本次未登录、注册节点或连接执行设备。

## 导航回归

在 280 dp 侧栏上，`TestAndroidPadSidebarTabTargets` 覆盖界面缩放 75%、100%、150% 及会话 → 设备 → 设置 → 设备。检查三项与独立新建会话按钮各自至少 48 dp，选中项获得附加文字空间，点击区不重叠。原生截图另行检查图标、文字和选中态。Android 的 Compact 与 Medium 使用原生标签，Expanded 与 iPad 共用 Go 侧栏。

2026-12-13 在 OPPO Pad Mini 上安装并核对 APK，实测侧栏展开、收起、切换设备和会话、打开及关闭设置。用 Android 模拟器核对手机底栏和中等宽度导航栏。在 iOS 27.2 的 iPhone 16 Pro、iPad Pro 13 英寸模拟器运行 `TabSelectionUITests`，检查三个入口的无障碍名称与切换截图。平板设置弹窗会遮住部分侧栏。真机录屏和各端截图在本机 `build/mobile/navigation-verification/`。

### OPPO Pad Mini 横屏回归（2026-12-14）

在 OPD2515 横屏 960 × 640 dp 上，用独立包 `ai.shioji.mobile.oppopreview` 和 `--preview-session` 离线示例对比 0.24.0（`bb718b64`）与本地修改版。真机使用深色模式，另在 Android 平板模拟器核对浅色模式。

- 依次切换会话、设备、设置、会话。逐帧检查左栏按标签方向移动，右侧标题直接就位。进行中和已完成会话均有 Agent 图标。自动回归覆盖 `TestLandscapePadTabMotion`、`TestLandscapePadSidebarReversalAndReducedMotion` 和 `TestLandscapePadIdleSessionShowsHarnessIcon`。
- 从设备左栏连续打开 Tailnet、定时任务、端口转发，再用返回箭头回到设备详情。核对每页的原生标题和返回箭头。需查看实际截图，旧版标题即使在无障碍树里存在，也可能被上一页全高 SurfaceView 遗留的透明区域遮住。
