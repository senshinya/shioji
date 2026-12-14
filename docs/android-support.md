# Shioji Android（Mobile + Pad）一步到位架构与实现规格

本规格定义 Shioji Android 客户端的完整单次交付方案，一次性覆盖 **Android 手机（Compact）**、**折叠屏与竖屏平板（Medium）**、**横屏平板与桌面自由窗口（Expanded）** 三种形态，复用现有 `cmd/shioji-mobile`、`internal/mobileclient`、`internal/conversationui` 与 `third_party/mygo` Android 后端，不设分期过渡方案。

## 已锁定约束与产品边界

- **系统版本与分发**：`minSdk = 30`（Android 11+）、`targetSdk = 36`、`compileSdk = 36`，直接分发 `arm64-v8a` APK（GitHub Release / 侧载），本轮不内置应用内自更新器。
- **控制端定位**：与 iOS / iPadOS 完全一致，控制远端 macOS 和 Linux 执行设备，Linux 首装按目标架构下载并验签，客户端不运行 Worker，不申请 `VpnService`，不接管系统 VPN 或官方 Tailscale 客户端；单实例运行（`launchMode="singleTask"`），支持系统分屏、自由窗口、折叠屏及应用内并行分屏会话。
- **视觉语言**：严格沿用 Shioji 冻结中性语义色与 `#111113` 深色画布，禁用 Material You 动态取色（`DynamicColors`）；Compact 手机端采用贴近 Shioji iOS 的底部紧凑 Tab 栏 + 右侧独立圆形撰写按钮（方框铅笔）。
- **后台与通知**：对齐 iOS，不加常驻前台服务，仅复用 MyGo `KeepRunningService`（Android 14+ `shortService`，约 3 分钟）短时保活；回前台自动重连并只查询已提交操作回执。
- **Mermaid 与文件预览**：Mermaid 采用嵌入式 **QuickJS-NG**（零 WebView、同步文字测量、SVG 直出）；图片、文本、代码、Diff、PDF 全内置原生预览（PDF 基于 Android 原生 `PdfRenderer`），其余格式经 `FileProvider` + `Intent.ACTION_VIEW` 打开并在无匹配应用时降级为 SAF 导出。

---

## 1. 技术路线与代码复用基线

对全仓及 `third_party/mygo` 的代码审计表明，Shioji 移动端已天然具备跨端架构基础，当前仅由文件后缀与薄 Swift 宿主绑定在 iOS：

| 层次 / 模块 | 当前规模 | Android 复用率 | 一步到位处理策略 |
| --- | --- | --- | --- |
| `internal/mobileclient` | 31 个生产 Go 文件 | 100% | 纯 Go 平台无关，直接复用。 |
| `internal/conversationui` | 22 个生产 Go 文件 | 100% | 纯 Go + MyGo UI，直接复用。 |
| `cmd/shioji-mobile` Go UI | 135 个生产文件（6.6 万行） | 约 95% | 去 `_ios.go` 后缀并改为 `//go:build ios \|\| android`；仅拆出零 CGO 的 `platform_android.go`。 |
| `pad_layout` 多栏详情 | 内联首页 / 并行会话 / 4 Tab Inspector / 设备双栏 / 双栏设置 | 100% | 全部为纯 MyGo Go 代码，直接接入 Android Expanded 宿主。 |
| 原生宿主插件 | iOS 侧 6 个 Swift 文件（2,747 行） | 对齐协议 | 在 `cmd/shioji-mobile/android/` 以约 1,800–2,200 行 Kotlin 实现对等插件，通过 `mygo-plugin.json` 注入。 |
| `third_party/mygo` Android 后端 | GLES 3.0 / EGL / 120Hz / 16KB 页对齐 / Keystore | 底座完备 | 一次性补齐 9 项与 `SHIOJI_PATCHES.md` 对齐的 Android 缺口。 |

---

## 2. Mobile + Pad + 折叠屏自适应布局架构

彻底抛弃启动期静态 `isTablet()` 硬件判定，改为 **单一持久 Activity（`configChanges` 不重建）+ Jetpack WindowManager 实时 `WindowMetrics` 与 `FoldingFeature` 驱动** 的连续响应式布局。

### 2.1 三档断点与布局矩阵

| 窗口档位 | 宽度条件（dp） | 典型设备与场景 | 导航壳与主栏 | 详情 / 审阅 / 弹窗行为 |
| --- | --- | --- | --- | --- |
| **Compact** | `< 600dp` | 手机竖屏、折叠屏外屏、平板窄分屏 | 单栏页面栈 + 贴近 Shioji iOS 视觉的底部紧凑 Tab 栏（会话 / 设备 / 设置）+ 右侧独立圆形撰写按钮（方框铅笔）；推入详情隐藏底栏 | 新建会话整页推入；改动审阅与会话活动全屏推入或底部 Sheet；完整支持 Android 预测性返回 |
| **Medium** | `600dp – 839dp` | 8–11 寸平板竖屏、大折叠屏展开、半屏分屏 | 左侧 **72dp `NavigationRail`**（顶部方框铅笔撰写按钮 + 会话/设备/设置）+ 主内容区；支持滑出侧栏抽屉；存在竖向折痕时对齐 `FoldingFeature.bounds` | 定时任务在 `>= 760dp` 启用双栏；新建与设置使用最大宽度 `560dp` 的居中模态弹窗 |
| **Expanded** | `>= 840dp` | 平板横屏、12–14 寸大平板、桌面模式 | 隐藏底部栏，启用持久左主栏（`280–304dp`，含底部悬浮导航与独立方框铅笔撰写按钮，支持手势与按钮折叠）+ 右侧 `padDetailView` | 内联新建首页；主会话 + 并行分屏会话；右侧 4 Tab 可拖拽 Inspector（`360–620dp`，键盘 `←/→` 微调）；`780×560dp` 双栏设置弹窗；设备页内部左 `272dp` 主从双栏 |

Android 与 iOS 的会话、设备、设置三个标签仅在选中时显示文字。其余两项保留图标、完整点击区和无障碍名称。平板侧栏中选中项的文字位于图标右侧，设置弹窗关闭后恢复原选中项。新建会话独立于三个标签，使用共用的 `composeSymbol`。

平板横屏双栏中，切换会话、设备、设置时，仅左栏内容按标签顺序左右滑动，底部导航留在原位，右侧主内容直接切换。返回会话时保留列表滚动位置。会话行沿用移动端的 Agent 图标，状态点只作角标，不得用圆点替代图标。

Android 宽屏侧栏收放时，左栏以固定宽度水平滑动，正文跟随可见边缘调整。完整行程 260 ms，中途反向从当前进度接续。系统或应用关闭动画时立即切换。侧栏底部不加横线，Android 侧栏与正文用底色区分。

### 2.2 三栏预算与宿主切换保护

- **三栏自动收放阈值（沿用 `internal/mobileclient/layout.go`）**：窗口宽 `840dp – 1319dp` 且打开右侧 Inspector 或并行分屏会话时，自动收起左主栏并在关闭右侧面板后恢复；窗口宽 `>= 1320dp` 时三栏同时展示。
- **尺寸拖拽与折叠开合防抖**：自由窗口连续拖拽或折叠屏开合动画期间保留当前宿主，在窗口尺寸稳定 **120 ms** 后执行 Compact / Medium / Expanded 路由转移，严格保留当前会话 ID、列表滚动位置、阅读锚点、选中审阅文件及未发送草稿。
- **折痕避让**：通过 `WindowInfoTracker.windowLayoutInfo(activity)` 订阅 `FoldingFeature`；检测到竖向分隔铰链（`orientation == VERTICAL && isSeparating`）时，Medium / Expanded 分割线优先对齐铰链中心并在折痕两侧避让铰链半宽。

---

## 3. 状态栏安全区、底部安全区与全设备沉浸规范

以 `minSdk = 30` 原生 `WindowInsetsCompat` 为唯一真相源，绝不按设备品牌或型号硬编码。

### 3.1 窗口级全局沉浸底座（Activity 与所有 Dialog 统一启用）

对 `MyGoActivity` 以及所有 `BottomSheetDialog` / 居中 Modal Dialog 的独立 `Window` 统一执行：

1. `WindowCompat.setDecorFitsSystemWindows(window, false)`；
2. `window.attributes.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS`（解决 Android 11–14 横屏打孔/刘海侧边黑柱）；
3. `statusBarColor = Color.TRANSPARENT`、`navigationBarColor = Color.TRANSPARENT`、`window.isStatusBarContrastEnforced = false`；
4. `window.isNavigationBarContrastEnforced = false`（彻底根治 Pixel / HyperOS / One UI / ColorOS 在手势小白条下强加半透明灰黑底带的通病）；
5. 禁用 `DynamicColors.wrapContextIfAvailable`，确保系统栏与原生控件严格遵循 Shioji 浅色画布与 `#111113` 深色画布。

### 3.2 安全区计算与窗口相对裁剪

在 `HostImpl.kt` 根视图 `OnApplyWindowInsetsListener` 中采集标准 Insets，经 `HostWindow.covered()` 按窗口在 `root` 中的相对坐标裁剪后按当前活动上下文 `density` 换算为 dp 发送给 Go `c.SafeArea()`：

| 方向 / 通道 | Android Insets 来源 | 计算规则 | 生效说明 |
| --- | --- | --- | --- |
| **顶部安全区** `SafeArea.Top` | `statusBars() \| displayCutout() \| captionBar()` | `max(0, bars.top - windowTopInRoot)` | 自动兼容状态栏、顶部挖孔、自由窗口 `captionBar`；分屏下半屏与原生 `Toolbar` 下方画布自动为 `0`。 |
| **底部系统栏** `navBottom` | `navigationBars() \| displayCutout()` | `max(0, bars.bottom - spaceBelowWindow)` | 自动兼容手势条（16–24dp）、竖屏三键（48dp）、平板任务栏；有底栏时上方画布自动为 `0`；分屏上半屏为 `0`。 |
| **左右安全区** `SafeArea.Left / Right` | `systemBars() \| displayCutout()` | 按窗口左右偏移裁剪 | 自动覆盖横屏挖孔、瀑布曲面屏 `waterfallInsets`、横屏侧置三键；分栏中间分割线两侧恒为 `0`。 |
| **软键盘通道** `imeBottom` | `WindowInsetsAnimationCompat` 逐帧 `ime()` | `SafeArea.Bottom = max(navBottom, imeAnimatedBottom)` | **严禁将 `navBottom` 与 `imeBottom` 相加**，杜绝键盘升起时出现 24–48dp 悬空黑缝。 |

### 3.3 状态栏沉浸与图标明暗同步

- **带原生 `MaterialToolbar` 的页面**（会话列表、设备、设置、Compact 二级页）：Toolbar 物理顶边延伸至 `y = 0` 并用同画布色贯通状态栏，`paddingTop = bars.top`（内容净高 56dp）；下方 `SurfaceWindow` 自动获得 `SafeArea.Top == 0`。
- **全屏自绘页**（会话页紧凑标题区、Expanded 左主栏、终端、全屏图片/PDF 预览）：`SurfaceWindow` 直抵 `y = 0`，背景与顶部渐隐/玻璃底板从 `y = 0` 开始绘制；标题、返回键、设备摘要与首行内容从 `y = SafeArea.Top` 起排布。
- **状态栏与导航栏图标明暗**：修复 `HostImpl.kt` 仅读系统 `configuration.uiMode` 的缺陷，改为由 Go 按顶层页面实际画布明暗（浅色画布、`#111113` 深色画布或暗底全屏看图）显式同步 `isAppearanceLightStatusBars` 与 `isAppearanceLightNavigationBars`。

### 3.4 底部手势条、三键导航与平板任务栏沉浸策略

通过 `insets.getInsets(WindowInsetsCompat.Type.tappableElement())` 与 `navigationBars()` 组合实时判别，支持使用中动态切换系统导航模式：

| 底部系统形态 | 精确判别条件 | `isNavigationBarContrastEnforced` | 沉浸与安全区渲染规则 |
| --- | --- | --- | --- |
| **全面屏手势导航**（手机 / 折叠屏） | `tappable.bottom == 0 && nav.bottom > 0`（16–24dp） | `false` | **真沉浸**：画布、底部紧凑 Tab 栏/圆形撰写底座、列表与 Composer 底座延伸至物理底边；列表滚动内容从手势小白条后方穿透，末行 `contentPadding.bottom` 与底部交互区避让 `nav.bottom`，小白条明暗随画布自动反转。 |
| **传统三键导航（竖屏）** | `tappable.bottom > 0`（约 48dp） | `false` | **语义化同色托底，杜绝叠字**：根页由底部导航容器向下延展包覆 `nav.bottom` 形成完整一体不透明底托；无底栏的详情页与会话页在底部 `nav.bottom` 高度绘制与画布/Composer 一致的不透明安全底托，正文与按钮绝不滑入三键下方。 |
| **传统三键导航（横屏侧置）** | `tappable.left > 0 \|\| tappable.right > 0` | `false` | 背景贯通全屏，左右侧三键区域通过 `SafeArea.Left / Right` 自动避让并铺设同画布色安全底托。 |
| **平板底部任务栏**（Android 12L–16） | 常驻：`tappable.bottom > 0`（56–72dp）；瞬态：`tappable.bottom == 0 && nav.bottom > 0` | `false` | 常驻任务栏自动走同色托底分支，内容精确止于任务栏上方；瞬态手势任务栏自动走手势条真沉浸分支。 |
| **无底部栏场景**（分屏上半屏 / 自由窗口） | `nav.bottom == 0` | 不适用 | 底部零多余留白。 |

### 3.5 左右安全区、IME 逐帧动画与弹窗沉浸

- **横屏挖孔与曲面屏**：`NavigationRail`、Expanded 左主栏、`MaterialToolbar` 与 Go 容器统一消费 `SafeArea.Left / Right`（取 `max(baseHorizontalPadding, safeSideInset)` 或外层容器精确内缩）。
- **IME 逐帧联动**：在 `SurfaceWindow.kt` 注册 `ViewCompat.setWindowInsetsAnimationCallback`（`DISPATCH_MODE_CONTINUE_ON_SUBTREE`），每帧上报 `max(navBottom, imeAnimatedBottom)` 驱动 Composer 与消息流尾部 60/120Hz 同步滑动；完全收起时发出 `Event.textInputEnded`。
- **BottomSheet 与弹窗**：`SheetDialog` 与居中 Dialog 同步应用 3.1 节 Edge-to-Edge 配置，圆角底板延伸至屏幕物理底边，内部表单与按钮经 `sheetCovered()` 消费 `max(bars.bottom, ime.bottom)`。

---

## 4. `third_party/mygo` Android 底座 9 项必补能力

全部同步记入 `third_party/mygo/SHIOJI_PATCHES.md`：

1. **窗口分屏/折叠尺寸修复**：`HostImpl.kt:333-340` `screen()` 与 `density` 改为基于当前 `Activity` 的 `WindowMetricsCalculator.computeCurrentWindowMetrics()` 与活动上下文 `density`。
2. **`ui.Font.InkBounds` 补齐**：在 `internal/text/paint_android.go` 实现 `glyphBounds`，通过 wire 调用 `Text.kt` 已有 `Paint.getTextBounds` 并缓存，满足 Shioji 1 DIP 中英文/图标光学对齐要求。
3. **OpenType `tnum`、`Style.Lang` 与字形拷贝优化**：`internal/text/clusters.go` 与 `Text.kt` 透传 `Style.Features`（含 `tnum`）和 `paint.textLocale`；`Text.kt` 仅拷贝实际字形裁剪区而非整张缓存 Bitmap。
4. **软键盘 `ReturnNewLine` 修复**：修复 `SurfaceWindow.kt:863,874-877` `KEYCODE_ENTER` 与 `performEditorAction` 绕过 `ui.ReturnNewLine` 的缺陷，软键盘回车插入换行，硬件键盘走 Shioji 发送规则并保留中文 IME 组合。
5. **逐帧 IME 动画与焦点事件**：接入 `WindowInsetsAnimationCompat.Callback`、键盘收起发出 `Event.textInputEnded`、补充 `updateCursorAnchorInfo` 定位中文候选框。
6. **点击富文本附件不失焦**：将 `ui/input.go:954-964` 的 `KeepsFocusAtPoint` 条件放宽至 `runtime.GOOS == "ios" || runtime.GOOS == "android"`。
7. **边缘滑返手势仲裁**：接入 Go 已定义的 `TouchBackPolicyAt` 并调用 `View.setSystemGestureExclusionRects`，防止系统边缘返回抢占 Diff 横滑与文本选区手柄。
8. **富原生锚定菜单**：开放 `ui/menu.go:372` 与 `internal/mobile/backend.go:360` 的富 JSON 菜单通道至 Android，用自定义锚定 Material 3 `PopupWindow` 支持子菜单、副标题、图标、危险项标红与 Sheet 内坐标转换。
9. **外接键盘与 TalkBack 完善**：补齐 `SurfaceWindow.kt` F1–F12 键码；修复 `accessibilityChanged(focus)` 忽略焦点的问题，开放 `embeddedID`（`surface.go:646`）与 TalkBack 自定义无障碍操作。

---

## 5. 核心 Go、Tailnet（`tsnet`）与 Mermaid（QuickJS-NG）规格

### 5.1 共享 `internal/*` 编译与路径清理

- `internal/supervisor/stub_ios.go` → `stub_other.go`（`//go:build !(darwin && !ios)`）。
- `internal/transport/local_unsupported_ios.go` → `local_unsupported_other.go`（`//go:build !(darwin && !ios)`）。
- `internal/transport/remote_background_darwin.go` → `remote_background.go`（纯远端 SSH 命令）。
- `internal/tailnet/`：将 `ErrUserAction` 移出 `identity_darwin.go`；将 `owner_darwin.go` 拆为 `owner_unix.go`（`lockIdentity`）与 `owner_linux.go`（`unix.GetsockoptUcred` / `SO_PEERCRED`）；将 `service.go:74` 与 `node.go:1225` 的 `/tmp` 替换为 `os.TempDir()`。
- `internal/portforward/`：在 `cmd/shioji-mobile/mygo.json` 开启 `"cleartextLocalhost": true`，保障 `127.0.0.1` 端口转发与 OAuth loopback 正常访问。

### 5.2 `tailscale.com v1.104.4` Android 11+ (`CGO_ENABLED=1`) 运行时闭环

Android 11+ 禁止 App UID 调用 `NETLINK_ROUTE`，且 `tailscale.com/feature/androidbin` 在 `GOOS=android && cgo` 下主动禁用，同时 `netmon` 默认每 10 分钟才轮询一次。必须一次性建立以下闭环：

1. `ShiojiTailnetNetwork.kt` 注册 `ConnectivityManager.registerDefaultNetworkCallback`，实时采集活跃网络接口列表、默认路由接口名与默认网关 IP。
2. `platform_android.go` 在启动 `tsnet` 前注册 `netmon.RegisterInterfaceGetter`（优先返回 Kotlin 实时快照，空快照时以出站 UDP 探测兜底），并在切网时立即调用 `netmon.UpdateLastKnownDefaultRouteInterface`、`netmon.UpdateLastKnownDefaultGateway`、`nm.InjectEvent()` 与 `node.WakeNetwork()`。
3. 保持 `CGO_ENABLED=1` 且严禁添加 `-tags netgo`，使 DNS 走 bionic `getaddrinfo` / `netd`；不申请 `VpnService`。
4. 后台策略对齐 iOS：不加常驻前台服务，短时保活依赖 MyGo `KeepRunningService`（~3 分钟），回前台触发 `OnResume` → `ResetNetwork()` / `WakeNetwork()`，仅查询回执不重发未知输入。

### 5.3 Mermaid 渲染引擎（嵌入式 QuickJS-NG）

- 将固定版本 QuickJS-NG 精简 C 源码（MIT，~150 KB）纳入 `third_party/quickjs-ng/`，由 `internal/diagram/javascript_android.go`（`//go:build android`）经 CGO 静态编入 `libmygoapp.so`，与 NDK r27+ 统一按 16 KB 页对齐链接。
- 在独立 `JSRuntime` 中执行内嵌 `assets/pele.js`，同步回调 `mygo/ui.Shape` 测字（字体常量 `Roboto, Noto Sans CJK SC` 与 `monospace`）；强制施加 32 MiB 堆上限、512 KiB 栈上限与基于 `context.Context` 的 `JS_SetInterruptHandler`。
- `internal/diagram/render_embedded.go` 放宽至 `//go:build darwin || android`，直出 SVG 交给 `mygo/ui.ParseSVG`；桌面 `usvg` 逻辑限定在 `//go:build darwin && !ios`。

---

## 6. `cmd/shioji-mobile` 跨端重组与薄 Kotlin 原生插件

### 6.1 Go 代码去 `_ios` 化

- 将 `cmd/shioji-mobile/` 下约 130 个平台无关的 `*_ios.go` 去掉 `_ios` 后缀并加注 `//go:build ios || android`；纯逻辑单元测试不限移动 OS。
- 新增零 CGO 的 `platform_android.go`（缩略图解码用纯 Go `image` + `golang.org/x/image/draw` + EXIF 矫正，或 Kotlin `ImageDecoder`）；默认设备标识区分 `shioji-android` / `shioji-android-pad`；默认代码等宽字体指向随包分发的 `MapleMono-NF` / 系统 `monospace`；硬件快捷键在 Android 显示并绑定 `Ctrl`（兼容 `Meta`）。
- 替换 10 处 `SetBarItems` 与上下文菜单中的 SF Symbol 名称为跨端统一内嵌矢量/PNG 图标映射表。

### 6.2 Kotlin 插件清单（`cmd/shioji-mobile/android/*.kt`）

在 `cmd/shioji-mobile/mygo-plugin.json` 中与 `"ios"` 并列声明 `"android"`，依赖 `androidx.window:window`、`androidx.browser:browser`、`androidx.recyclerview:recyclerview`：

| Kotlin 源文件 | 对标 iOS Swift 文件 | 核心职责 |
| --- | --- | --- |
| `ShiojiShell.kt` | `Navigation.swift` | Compact 底部紧凑 Tab 栏 + 右侧独立圆形撰写按钮（方框铅笔） / Medium `NavigationRail` / Expanded 双栏 Split；`WindowInfoTracker` 折叠屏监听；Edge-to-Edge 与 `tappableElement()` 导航判别；预测性返回；标题栏与终端溢出菜单；Material 3 确认弹窗；通知权限与系统通知设置；**Chrome Custom Tabs** 承载授权与 localhost 转发页；全局硬件快捷键分发。 |
| `ShiojiContextMenus.kt` | `RowContextMenus.swift` | 长按行锚定浮层菜单、排队消息与归档会话预览弹窗、TalkBack 自定义无障碍操作。 |
| `ShiojiAttachments.kt` | `ComposerAttachmentMenu.swift` + `ComposerPhotoPicker.swift` | 锚定附件菜单（引用 / 相册 / 文件 / 剪贴板图片文本直贴）与系统 **Photo Picker**（`PickMultipleVisualMedia`，免存储权限，有序上限 8 张、≤16MP 缩放、≤8MiB 编码至私有缓存）。 |
| `ShiojiFileBridge.kt` | `LinkExporter.swift` + QuickLook | 延迟 350 ms 防闪进度框 + SAF `ACTION_CREATE_DOCUMENT` 导出；图片/文本/代码/Diff 走内置原生页，PDF 通过 Android 原生 **`PdfRenderer`** 内置分页缩放预览，其余格式经 `FileProvider` + `Intent.ACTION_VIEW` 打开并在无匹配应用时降级为 SAF 导出。 |
| `ShiojiReorderDialog.kt` | `NavigationOrdering.swift` | `RecyclerView` + `ItemTouchHelper` 拖拽排序工作区与置顶会话，支持 `Alt+Up/Down`。 |
| `ShiojiTailnetNetwork.kt` | *(Android 专属)* | `ConnectivityManager.NetworkCallback` 采集接口、路由与网关，向 Go `netmon` 实时推送状态。 |

---

## 7. 构建、合规门禁与自动化验收矩阵

### 7.1 构建与签名配置

`cmd/shioji-mobile/mygo.json` 增补 `"android"` 段：

```json
{
  "android": {
    "identifier": "ai.shioji.mobile",
    "minSdk": 30,
    "abis": ["arm64-v8a"],
    "cleartextLocalhost": true,
    "splash": "#FFFFFF",
    "splashDark": "#111113",
    "adaptiveIcon": {
      "foreground": "../../packaging/assets/Shioji-Android-Foreground.png",
      "background": "#111113"
    }
  }
}
```

- 改造 `scripts/generate-third-party-notices.py` 支持 `--goos android`，由 `packaging/build-mobile.sh android` 自动传入。
- 16 KB 页大小硬校验：打包后执行 `readelf -l` 验证 `libmygoapp.so`（含 QuickJS-NG）全部 `LOAD` 段对齐 `0x4000`，且 APK 内未压缩 `.so` 偏移 16 KB 对齐。

### 7.2 一步到位验收门禁

在 Apple Silicon Mac 上建立 3 个原生 ARM64 Android Emulator AVD（**Phone 412×915dp**、**Tablet 1280×800dp**、**Foldable 展开/合盖**），复开现有 `preview_*` 确定性离线夹具并结合 Android 11+ 真机验证以下全部门禁：

- [ ] **编译与 16 KB 合规**：`packaging/build-mobile.sh android` 产出签名 `arm64-v8a` APK，`readelf -l` 16 KB 对齐零警告，双端 `go test ./...` 全绿。
- [ ] **全设备安全区与沉浸矩阵**：手势全面屏（零 OEM 灰黑底带）、竖屏三键导航（同色底托零叠字）、横屏挖孔 + 侧置三键、平板常驻任务栏、上下分屏、`BottomSheetDialog` 与居中弹窗，亮暗模式状态栏/手势条明暗全部准确。
- [ ] **三档响应式与状态保持**：Phone（Compact）、Foldable / 竖屏平板（Medium + 折痕避让）、Tablet 横屏（Expanded 2 栏 & 3 栏自动收放 + 拖拽 Inspector），旋转/折叠/分屏拖拽不丢会话、滚动锚点与草稿。
- [ ] **排版、Mermaid、PDF 与输入保真**：`Font.InkBounds` 1 DIP 对齐、`tnum` 数字稳定、QuickJS-NG 离线渲染复杂 Mermaid、系统 `PdfRenderer` 内置 PDF 预览、Gboard 中文 IME 组合输入、软键盘回车换行、点击引用胶囊不失焦、`WindowInsetsAnimationCompat` 逐帧跟随、外接键盘 `Ctrl` 快捷键、边缘滑返不抢占 Diff 横滑。
- [ ] **消息区动态录像**：Phone 与 Tablet 亮暗主题原生 `screenrecord`，覆盖工具组展开/折叠、快速反向、实时流式追加、离屏返回与切换会话。
- [ ] **真机网络与安全边界**：Android 11+ 真机直连 SSH 与内置 `tsnet` 建连、Wi-Fi ↔ 蜂窝切网无感恢复、Doze 唤醒只查回执不重发、`AndroidKeyStore` 持久化、`127.0.0.1` 端口转发与 Chrome Custom Tabs 授权回跳。

构建命令、离线夹具与当前实测范围见 [Android 构建与验收](android-verification.md)。
