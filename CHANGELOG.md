# Changelog

记录 Shioji 面向用户的重要变更，按版本从新到旧排列。
格式遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，参考 [Universal Development Standards 的变更日志标准](https://github.com/AsiaOstrich/universal-dev-standards/blob/main/locales/zh-CN/core/changelog-standards.md)。版本采用 [Semantic Versioning](https://semver.org/lang/zh-CN/)。发布日期以 GitHub Release 的 UTC 日期为准。

## [Unreleased]

## [0.38.2] - 2026-12-30

[源码](https://github.com/senshinya/shioji/tree/v0.38.2) · [与上一正式版 v0.38.1 比较](https://github.com/senshinya/shioji/compare/v0.38.1...v0.38.2)

### Changed

- iPhone 和 Android 手机底部导航常显「会话」「设备」「设置」三个标题，切换页面时图标和文字保持原位。
- 移动端额度页改用下拉刷新，移除刷新按钮。刷新期间保留上次的额度数据，失败后可再次下拉重试。

### Fixed

- 修复 iPhone 和 iPad 长按会话时预览卡片短暂跳到屏幕上方，以及历史加载后多排工具调用标题挤掉对话的问题。
- 修复从会话打开 HTML 文件时弹窗闪烁的问题。
- 修复收到新回复时权限菜单意外关闭、旁聊旧消息重复播放动画，以及输入或切换查找结果时无关内容反复刷新的问题。

### 安装与更新

本次改动集中在移动端，无需更新执行服务。沿用协议 2.86 与数据库 schema 19。iPhone 和 iPad 通过 TestFlight 内部构建 132 分发。Android 11 及以上设备可安装 arm64-v8a APK。Mac 可在应用内检查更新，或下载 Apple Silicon DMG。另提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务。

## [0.38.1] - 2026-12-30

[源码](https://github.com/senshinya/shioji/tree/v0.38.1) · [与上一正式版 v0.38.0 比较](https://github.com/senshinya/shioji/compare/v0.38.0...v0.38.1)

### Fixed

- 修复跨工作区迁移会话时，较大的附件因传输分块超出限制而导致迁移失败的问题。
- 在 iPhone 和 iPad 上长按会话时，预览卡片随历史加载向上展开，菜单保持原位，工具调用保持折叠。
- 修复 iPhone、iPad 和 Android 会话输入框底部的阴影断层，并让输入框在键盘升降和编辑待发消息时平滑调整位置。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。要修复大附件迁移问题，请更新会话所属设备的执行服务。沿用协议 2.86 与数据库 schema 19，兼容上一版。另提供可选 Chromium 组件、Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 通过 TestFlight 内部构建 131 分发。

## [0.38.0] - 2026-12-28

[源码](https://github.com/senshinya/shioji/tree/v0.38.0) · [与上一正式版 v0.37.1 比较](https://github.com/senshinya/shioji/compare/v0.37.1...v0.38.0)

### Added

- iPhone 和 iPad 支持设备端听写。输入框为空时，轻点麦克风开始听写，或按住说话、松手完成、上滑取消。识别结果填入草稿，编辑确认后再发送。听写需要麦克风和语音识别权限，且当前语言须支持设备端识别。
- iPhone、iPad 和 Android 将会话建议直接显示在空输入框内。按空格键或轻点「空格」即可填入，使用输入法组字时会暂时隐藏建议。

### Changed

- 加快 Git 分支搜索和切换确认。Mac 输入框刷新引用或分支候选时保留已有结果，减少闪烁和跳动。
- 缩小 Mac 和 iPhone 会话列表首组上方的留白。

### Fixed

- 修复移动端会话分组标题吸顶时文字缺失的问题。
- 修复专注模式折叠进度时指示器下方露出正文，以及确认异步回答后问题卡片短暂重新展开的问题。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。执行服务沿用协议 2.86 与数据库 schema 19，兼容上一版。要获得远程分支查询的性能改进，请更新对应设备的执行服务。另提供可选 Chromium 组件、Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 通过 TestFlight 内部构建 130 分发。

## [0.37.1] - 2026-12-25

[源码](https://github.com/senshinya/shioji/tree/v0.37.1) · [与上一正式版 v0.37.0 比较](https://github.com/senshinya/shioji/compare/v0.37.0...v0.37.1)

### Changed

- 全面补齐 Mac、iPhone、iPad 和 Android 的 10 项界面连续动效：
  - 移动端打开或关闭会话内查找时不再重建会话界面，正文与草稿保持原位，底部输入区平滑避让与恢复。
  - Mac 检查器文件浏览器切换到只读文件预览时启用平滑侧滑与状态过渡；侧栏日期分组折叠与展开改为平滑高度与箭头旋转，窄屏设备页列表与详情以及定时任务、额度面板切换改为连续过渡。
  - 移动端审查页的变更／文件分段、多文件 Diff 上下步进，以及归档、引用、文件打开方式与 Agent 登录分段改为按方向平滑滑动；iPad 分栏检查器标签栏的选中胶囊、展开文字与内容主体同步过渡。
  - Mac 与移动端补齐端口转发、图片标注、插件会话抽屉、文件传输确认和权限撤销等弹窗的进退场与高度过渡，并优化分支筛选、比较范围筛选与远程终端查找栏的展开动画。
  - Android 补齐页面进退时的底栏滑动、搜索胶囊展开与表单入场动画；iOS 18+ 与 Android 图片全屏预览支持从原缩略图位置连续缩放打开，移动端 Mermaid 图表缩放改为平滑过渡。
- 优化桌面端与移动端文字排版：为 Markdown 各级标题采用分级行高、微收字距与阶梯上下间距，文档预览正文限制 640px 栏宽并保持宽表格通栏；回复代码字号、段落间距及运行状态间距随回复字号按比例缩放；补齐侧栏与设备延迟、版本号、预览字号栏的等宽数字对齐，并修复设置「对话」页分组间距。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。本版仅包含客户端界面与动效改进，无需更新执行服务，沿用协议 2.86 与数据库 schema 19。本版同时提供可选 Chromium 组件、Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 通过 TestFlight 内部构建 129 分发。

## [0.37.0] - 2026-12-25

[源码](https://github.com/senshinya/shioji/tree/v0.37.0) · [与上一正式版 v0.36.2 比较](https://github.com/senshinya/shioji/compare/v0.36.2...v0.37.0)

### Added

- iPhone、iPad 和 Android 接入会话远程 HTML 资源按需转发，可通过系统浏览器打开带静态资源的页面，在 Shioji 内预览时保留源码行号定位。
- iPhone、iPad 和 Android 补齐多项原生会话与设备操作：文件打开方式选择与会话目录外单文件确认授权、按会话开启空闲时自动压缩、已完成同设备子会话工作树的合并与丢弃、自定义 Profile 编辑与所属设备可执行文件选择、设备与项目范围的团队剧本管理，以及多设备多 Profile 额度选择与刷新面板。

### Fixed

- 修复断线重连、备用路径切换、事件订阅、归档删除及远程 SSH 终端拨号超时失效导致的长时间卡死；远程终端超时后不再回退开启额外 SSH 连接。
- 修复网络路径切换时重复读取事件导致切换失败、断线或休眠恢复后旧路径拨号未取消，以及备用路径接管后误发过期完成通知的问题。
- 修复协议取消回调晚到导致同一连接下一次读取立即超时的偶发故障。
- 修复 Mac 上运行 Artideck Chromium 引擎或辅助子进程时，Tailnet 误判网络服务被占用而阻止自动恢复的问题。
- 修复关闭带 Artideck 画板的窗口时偶发崩溃，以及远程 SSH 终端关闭重开后残留上次查找内容的问题。
- 修复 Mac 会话加载在连接转历史读取期间动画中断及曲线呼吸缩放问题，并在折叠过程和专注模式下保留会话内切换 Agent 的分隔线。
- 修复专注与折叠过程模式下，未标注回复阶段的 Agent 在轮次运行中输出中间说明时先露出再折回或提前折叠的问题；轮次结束后再展现最终回复，显式最终回复保持实时流式输出。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。在移动端新建和删除项目级团队剧本，请同时更新客户端和所属设备的执行服务。协议升至 2.86，数据库 schema 仍为 19。本版同时提供可选 Chromium 组件、Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 通过 TestFlight 内部构建 128 分发。

## [0.36.2] - 2026-12-24

[源码](https://github.com/senshinya/shioji/tree/v0.36.2) · [与上一正式版 v0.36.1 比较](https://github.com/senshinya/shioji/compare/v0.36.1...v0.36.2)

### Fixed

- 修复移动端发送消息后，首条活动接替进度指示器时会话突然下跳的问题。上一轮的完成状态也不再重复淡入。
- 修复移动端回到前台时短暂显示过期的离线提示、回复进度闪烁的问题。
- 修复专注模式展开和收起过程时标题闪烁、宽度突变的问题。
- 修复界面刷新时设备事件进度可能回退的问题。检测到缺失事件时，客户端会重新同步设备快照。
- 恢复 Codex 会话时，如果原线程仍被即将退出的进程占用，执行服务会短暂等待并重试。恢复失败时显示脱敏后的拒绝原因。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。建议同时更新客户端和所属设备的执行服务，以获得 Codex 会话恢复修复。协议仍为 2.85，数据库 schema 仍为 19。本版同时提供可选 Chromium 组件、Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 通过 TestFlight 内部构建 127 分发。

## [0.36.1] - 2026-12-24

[源码](https://github.com/senshinya/shioji/tree/v0.36.1) · [与上一正式版 v0.36.0 比较](https://github.com/senshinya/shioji/compare/v0.36.0...v0.36.1)

### Changed

- 缩短执行服务升级后设备重新就绪的等待，减少升级期间反复显示断连的情况。优先检查当前使用的 Profile，其他 Profile 在后台继续准备。
- 打开长会话时优先显示最近的消息，再分批补齐较早的历史，尽量保持当前阅读位置。
- 优化 Mac 专注模式进度、工具组和面板展开与收起时的流畅度，保留原有动画效果。

### Fixed

- 修复 Mac 和 Android 打开会话时加载页闪现、正文上下跳动的问题。Mac 左侧会话跳转条随历史加载平滑伸展。
- 修复 Mac 补载历史时重播动画、部分动画结束后仍持续刷新的问题。
- 修正会话中柱状图标签的对齐，保留数值精度。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。建议同时更新客户端和所属设备的执行服务，以获得完整的就绪和历史加载优化。协议仍为 2.85，数据库 schema 仍为 19。本版同时提供可选 Chromium 组件、Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 继续使用 v0.35.0 的 TestFlight 内部构建 123。

## [0.36.0] - 2026-12-24

[源码](https://github.com/senshinya/shioji/tree/v0.36.0) · [与上一正式版 v0.35.1 比较](https://github.com/senshinya/shioji/compare/v0.35.1...v0.36.0)

### Added

- Mac 上新增自定义 Profile 时，可以手动输入路径或在所属设备上选择可执行文件。留空时自动检测。
- 右键自定义 Profile 或从「常规」进入「编辑 Profile」，可修改名称、可执行文件、适用场景和编排系统提示词，保留已绑定的账号和服务。

### Fixed

- 修复其他 Agent 尚未登录时，保存当前 Profile 的可执行路径失败、重新打开后路径丢失的问题。保存失败时保留输入并显示错误。
- 连接旧版执行服务时，右键 Antigravity 等系统 Profile 可看到删除所需的更新入口。更新后可直接从右键菜单确认删除。
- 修复 Mac 上 Artideck 侧栏在 Retina 屏幕部分窗口尺寸下显示模糊的问题。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。使用自定义 Profile 的路径选择和编辑功能，请同时更新 Mac 客户端和所属设备的执行服务。协议升至 2.85，数据库 schema 仍为 19。本版同时提供 Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 继续使用 v0.35.0 的 TestFlight 内部构建 123。

## [0.35.1] - 2026-12-24

[源码](https://github.com/senshinya/shioji/tree/v0.35.1) · [与上一正式版 v0.35.0 比较](https://github.com/senshinya/shioji/compare/v0.35.0...v0.35.1)

### Fixed

- 修复 Mac 上打开或重新进入含交互卡片的会话时，回复末行先被输入框遮住、随后又自动滚动的问题。
- 修复 Mac 专注模式下收起工具组时底部回弹、展开较长的执行过程时卡顿的问题。
- 修复 Mac 上在工具组展开或收起期间切换会话，未结束的动画影响新会话滚动的问题。

### 安装与更新

Mac 可在应用内检查更新，或下载 Apple Silicon DMG。从 v0.35.0 升级只需更新 Mac 客户端。协议 2.84 和数据库 schema 19 保持不变。本版同时提供 Android 11 及以上版本的 arm64-v8a APK 和 Linux x86_64、ARM64 执行服务。iPhone 和 iPad 继续使用 v0.35.0 的 TestFlight 内部构建 123。

## [0.35.0] - 2026-12-23

[源码](https://github.com/senshinya/shioji/tree/v0.35.0) · [与上一正式版 v0.34.0 比较](https://github.com/senshinya/shioji/compare/v0.34.0...v0.35.0)

### Added

- 新增输入预测。Codex、Claude Code 和 Antigravity 在支持的环境中可于回复结束后提供下一条消息建议。Mac 上按 Tab 采纳、按 Esc 忽略，iPhone、iPad 和 Android 上轻点建议即可填入。采纳后仍可编辑，消息由你确认发送。
- 输入预测默认开启，可在设置的「消息输入」中关闭。Codex 生成建议时会额外调用模型，可能消耗用量。

### Fixed

- 修复专注模式下手动展开最新进度后，历史刷新、缓存回填或较早的记录迟到导致过程立即折回的问题。
- 修复展开动画结束时恰好收到工具输出，底部绿点、状态和计时一起消失的问题。
- 修复 Mac 上首次选择或切换异步问题答案时，问题卡片高度跳动的问题。

### 安装与更新

Mac 和 Android 可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 使用 TestFlight 内部构建 123。本版提供 Linux x86_64 和 ARM64 执行服务。使用输入预测请同时更新客户端和工作区所属设备的执行服务。沿用协议 2.84 和数据库 schema 19。

## [0.34.0] - 2026-12-22

[源码](https://github.com/senshinya/shioji/tree/v0.34.0) · [与上一正式版 v0.33.0 比较](https://github.com/senshinya/shioji/compare/v0.33.0...v0.34.0)

### Added

- Mac、iPhone、iPad 和 Android 的会话回复支持原生 Intelligent UI。图表、表格和控件可随回复逐步显示。你可以在回复中筛选数据、调整参数、查看计算结果，也可以把选中的内容带入追问。
- Codex、Claude Code 和 Antigravity 可按运行时能力接收交互界面编写指引，通过 MCP 查阅语法和示例。界面渲染失败时，支持反馈的客户端可将错误类别交给 Agent，供下一轮修正。
- 支持查询提供用量信息的插件账号额度。在插件详情和侧栏可查看套餐、用量和重置时间。

### Changed

- Magpie 模型菜单根据插件声明展示可用的推理档位。专注模式将 Codex 无需响应的异步提醒归入过程记录，移动端回复显示更连贯。

### Fixed

- 修复多 Agent 任务结束后状态更新不及时、停止子任务和处理隔离工作树时的校验问题。
- 修复侧栏标题重新生成后仍显示加载状态，以及移动端恢复会话时底部间距变化的问题。

### 安装与更新

Mac 和 Android 可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 使用 TestFlight 内部构建 122。本版提供 Linux x86_64 和 ARM64 执行服务。请同时更新客户端和工作区所属设备的执行服务，以使用交互界面指引、同轮数据读取和渲染反馈。协议升级至 2.84，数据库沿用 schema 19。

## [0.33.0] - 2026-12-22

[源码](https://github.com/senshinya/shioji/tree/v0.33.0) · [与上一正式版 v0.32.0 比较](https://github.com/senshinya/shioji/compare/v0.32.0...v0.33.0)

### Added

- Mac、iPhone、iPad 和 Android 上的自定义 Responses API 和 Anthropic Profile 支持多个模型。只需配置一次服务地址和凭据，就能在会话的运行配置中切换模型。
- 「获取模型」后可指定默认模型，并勾选要在模型菜单中显示的项目。初始默认全选，每个客户端按设备和 Profile 分别保存选择，不影响其他客户端或已有会话。

### Changed

- 接入时可留空默认模型，Shioji 会按目录顺序选择第一个勾选的模型。未预先获取目录时，由执行设备自动查询。网关不提供目录时仍可手动填写模型 ID。接入只验证默认模型，其他模型的调用权限以服务商为准。

### Fixed

- 修复 Codex 同步共享 MCP 设置时可能误删自定义 Profile 服务商配置的问题。
- 修复旧版执行服务留下的启动记录可能阻止 Claude Code 加载模型目录的问题。

### 安装与更新

Mac 和 Android 可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 121。本版提供 Linux x86_64 和 ARM64 执行服务。要使用多模型功能和上述修复，请同时更新客户端和工作区所属设备的执行服务。沿用协议 2.82 和数据库 schema 19。

## [0.32.0] - 2026-12-22

[源码](https://github.com/senshinya/shioji/tree/v0.32.0) · [与上一正式版 v0.31.0 比较](https://github.com/senshinya/shioji/compare/v0.31.0...v0.32.0)

### Added

- Mac、iPhone、iPad 和 Android 可在「设备 → 插件」安装和管理执行设备上的插件，按工作区、Profile 和事件授权，并查看运行记录。在会话中运行插件命令后，可将结果插入草稿，确认后再发送。
- 插件可向支持的 Agent 提供工具，或订阅任务完成和失败事件。可用[变更摘要示例](https://github.com/senshinya/shioji/tree/v0.32.0/examples/plugins/change-summary)查看当前目录的 Git 变更。
- 自定义 Responses API Profile 可选用[兼容的供应商插件](https://github.com/senshinya/shioji/blob/v0.32.0/docs/plugins.md)登录和获取模型。支持用量查询的插件可在详情页重新检测额度。插件操作或请求失败时会显示可用的原因和处理建议。

### Changed

- Codex 和 Claude Code 在 API 模式下自动生成会话标题时，优先选用同系列的轻量文本模型，保留主会话的模型和推理设置。手动指定的 Codex 标题模型仍优先使用。

### Fixed

- 修复 Mac 上使用 Chromium 画板时，自绘工具指针和系统光标同时显示的问题。

### 安装与更新

Mac 和 Android 可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 120。本版提供 Linux x86_64 和 ARM64 执行服务。

使用插件和新版自动命名请更新工作区所属设备的执行服务。协议升级到 2.82，数据库沿用 schema 19。插件需要设备上的 Node.js，建议使用 22 或更高版本。插件以设备当前用户的身份运行，没有系统级沙箱，请仅安装已审阅且可信的代码。

画板光标修复需要新版 Mac 客户端和本次发布的 Chromium 组件。已安装 158.0.8127.108 的用户不会收到同版本更新，可在「设备 → Artideck」卸载该组件，退出并重新打开 Shioji 后再安装。

## [0.31.0] - 2026-12-21

[源码](https://github.com/senshinya/shioji/tree/v0.31.0) · [与上一正式版 v0.30.0 比较](https://github.com/senshinya/shioji/compare/v0.30.0...v0.31.0)

### Added

- Mac 会话支持打开允许目录之外的单个文件。弹窗会显示警告、所属设备和完整路径。选择打开方式即确认本次访问，不会把所在目录加入工作区，也不会扩大 Agent 的权限。

### Changed

- 在 Mac 会话中点击文件链接、图片或工具生成的文件时，先选择打开方式。可以用系统默认应用打开，支持内置预览的文件还可以选「在 Shioji 中预览」。按 Esc 或点「取消」即可返回会话。
- 打开远程文件前会提示文件将下载到这台 Mac。

### Fixed

- 修复专注模式下收起最新进度后，消息列表已回到底部却不再跟随新内容的问题。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 119。本版提供 Linux x86_64 和 ARM64 执行服务。要打开允许目录之外的文件，请同时更新 Mac 客户端和文件所属设备的执行服务。协议升级到 2.81，数据库沿用 schema 19。

## [0.30.0] - 2026-12-21

[源码](https://github.com/senshinya/shioji/tree/v0.30.0) · [与上一正式版 v0.29.3 比较](https://github.com/senshinya/shioji/compare/v0.29.3...v0.30.0)

### Added

- 回复期间可以为下一条消息选择其他 Agent。每条待发消息保留自己的 Agent、模型和权限。当前任务结束且可以交接时，下一位 Agent 会接着已有上下文工作。队列中有不同的 Agent 时，每条消息都会显示接收方。
- Mac 图片预览支持播放动态 GIF。

### Changed

- 受管子会话完成时，如果主会话仍在原轮次运行且支持追加消息，会优先把汇报送进这一轮，减少为了接收结果而单独开启的新一轮回复。

### Fixed

- 修复只读 Codex 子会话可能因缺少工具审批权限而读不到续派消息的问题。
- 修复主会话读过结果后仍被重复唤醒、执行服务重启时未送达的汇报丢失，以及撤销一个子任务影响其他汇报的问题。归档会话或工作区时，尚未交接的汇报也会撤回。
- 修复 Mac 输入框中引用卡片闪烁、移除时突然消失，以及展开和收起进度时标题上下移动的问题。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 118。本版提供 Linux x86_64 和 ARM64 执行服务。使用跨 Agent 待发队列和新版子会话汇报需要更新所属设备的执行服务。协议升级到 2.80，数据库沿用 schema 19。

## [0.29.3] - 2026-12-21

[源码](https://github.com/senshinya/shioji/tree/v0.29.3) · [与上一正式版 v0.29.2 比较](https://github.com/senshinya/shioji/compare/v0.29.2...v0.29.3)

### Changed

- 「专注」和「折叠过程」模式将受管子会话的通知、汇报、审批回执和上下文压缩记录收进过程。仍需操作的请求保持可见，迟到的汇报不再打断新一轮回复。
- 跟随最新时，即使任务已结束，展开最新进度也会继续跟随。手动上滚或展开更早的过程时，保留当前阅读位置。

### Fixed

- 修复展开过程时已有正文重新逐字出现的问题。展开后只有新收到的内容播放流式动画。
- 修复正文开始输出时指示器和列表位置突然跳动的问题，尤其是以标题、代码块或多行文字开头的回复。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 117。本版提供 Linux x86_64 和 ARM64 执行服务。已有设备无需更新执行服务，沿用协议 2.79 和数据库 schema 19。

## [0.29.2] - 2026-12-21

[源码](https://github.com/senshinya/shioji/tree/v0.29.2) · [与上一正式版 v0.29.1 比较](https://github.com/senshinya/shioji/compare/v0.29.1...v0.29.2)

### Fixed

- 修复「专注」模式下展开最新进度再收起时，动画末段卡顿、列表位置跳变和「回到最新」按钮短暂闪现的问题。
- 修复「专注」和「折叠过程」模式下展开、收起时状态指示器交接不连贯的问题。绿点、状态文字和计时沿用原有过渡，快速反向操作时也能从当前位置继续。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 116。本版提供 Linux x86_64 和 ARM64 执行服务。已有设备无需更新执行服务，沿用协议 2.79 和数据库 schema 19。

## [0.29.1] - 2026-12-20

[源码](https://github.com/senshinya/shioji/tree/v0.29.1) · [与上一正式版 v0.29.0 比较](https://github.com/senshinya/shioji/compare/v0.29.0...v0.29.1)

### Changed

- Mac、iPhone、iPad 和 Android 的「专注」和「折叠过程」在过程收起时只显示各类操作次数。展开后仍可查看具体命令和失败详情。
- 跟随最新时，点击正在运行的最新进度展开过程，列表会继续跟随新内容。手动回看或展开历史过程时保留阅读位置。

### Fixed

- 修复过程摘要、分隔线和展开箭头突然出现或消失的问题。操作次数变化时，数字沿用工具组的滚动动画。
- 修复 Mac 上过程收起后正文末行过于靠近输入区的问题。跟随最新时，末行留白与完整模式的状态行一致。
- 修复各端长回复完成时正文位置跳变的问题。信息行会从已有留白平滑展开。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 115。本版提供 Linux x86_64 和 ARM64 执行服务。已有设备无需更新执行服务，沿用协议 2.79 和数据库 schema 19。

## [0.29.0] - 2026-12-20

[源码](https://github.com/senshinya/shioji/tree/v0.29.0) · [与上一正式版 v0.28.0 比较](https://github.com/senshinya/shioji/compare/v0.28.0...v0.29.0)

### Added

- Mac、iPhone、iPad 和 Android 新增「会话显示方式」。默认「完整」保留全部过程。「折叠过程」在最终回复出现前收起过程。「专注」用一行显示当前进度和操作摘要，点击即可展开回看。
- 折叠和专注模式下，待审批的操作和待回答的问题保持可见。处理后，审批决定、表单回执和已回答的问题归入过程，你发送的答案保留在会话中。

### Changed

- Codex 和 Claude Code 的模型列表支持定时刷新，也会在打开模型菜单时按需更新。可以在设备的 Agent 设置中手动刷新。检查可用模型无需发送测试消息。
- 会话隐藏常规 MCP 启动通知，仍会显示启动失败。问题解决后，原来的警告会消失。

### Fixed

- 修复受管子会话长回复按不同方式读取时，中文内容截断位置不一致的问题。主 Agent 可以分段读完长回复。待发队列已满时，确认一批汇报腾出的空间会及时留给下一批。
- Mac 发送消息后立即显示会话活动状态，发送失败时恢复原状态。修复关闭图片预览后会话图片短暂闪烁的问题。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 114。本版提供 Linux x86_64 和 ARM64 执行服务。会话显示方式可在客户端直接切换。要使用模型刷新和子会话汇报修复，请同步更新对应设备的执行服务。沿用协议 2.79 和数据库 schema 19。

## [0.28.0] - 2026-12-18

[源码](https://github.com/senshinya/shioji/tree/v0.28.0) · [与上一正式版 v0.27.6 比较](https://github.com/senshinya/shioji/compare/v0.27.6...v0.28.0)

### Added

- 权限审批新增「本会话允许」和「拒绝并停止」。前者会自动通过当前会话中支持单次允许的所有权限请求，可在权限菜单中「恢复逐次询问」。后者会停止发起审批的回复或可独立停止的子任务。普通「拒绝」只拒绝本次操作。
- Antigravity 支持原生 `/goal`、在原 Shioji 会话中编辑历史消息，以及查看原生子 Agent 的进度和消息。支持独立续发的子任务可在空闲后继续对话、运行时停止。可用操作取决于设备上的 AGY 版本和会话能力。
- Mac 可按会话开启「空闲时自动压缩」。上下文用量达到 85% 且空闲 30 秒后，执行设备会在条件允许时调用原生压缩，可能消耗模型额度。默认关闭。

### Changed

- Codex 的轮次用量和子任务详情显示运行时实际报告的模型、推理强度和服务档位。MCP 服务启动失败或需要登录时，会话中会显示提示。
- 更新受管运行环境至 Codex 0.177.3、Claude Code 2.1.321 和 Antigravity 1.6.0。Claude Code 恢复会话前会检查原生历史，无法确认历史时避免直接续发。
- 调整移动端计划审批按钮布局。窄屏下「批准执行」独占一行，其余两个操作并排显示。移除 iPhone 和 iPad 会话卡片按钮区上方的分割线。

### Fixed

- 修复受管子会话完成后，委派卡片与检查器状态不一致、卡片展开时回复位置跳动，以及已查看的结果在重连或重启后重复唤醒主会话的问题。
- 修复 Mac 切换会话时，侧栏画板内容可能串到其他会话的问题。
- 改善 AGY 追加输入后的结束状态判断，区分工具结束和子 Agent 实际完成。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，或下载 Apple Silicon DMG 和 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 113。本版提供 Linux x86_64 和 ARM64 执行服务。使用新版权限审批、AGY 能力和后台压缩时，请同步更新控制端和对应设备的执行服务。协议升级至 2.79，数据库沿用 schema 19。

## [0.27.6] - 2026-12-18

[源码](https://github.com/senshinya/shioji/tree/v0.27.6) · [与上一正式版 v0.27.5 比较](https://github.com/senshinya/shioji/compare/v0.27.5...v0.27.6)

### Added

- Mac 上的 Artideck 在 Chromium 意外退出后可重试，也可以只为当前画板切换到系统 WebView。开启引擎常驻后，Shioji 会提前启动渲染进程，缩短首次打开画板的等待时间。

### Changed

- 调整 Mac 侧栏、工具栏和输入区的图标大小，让并排按钮和折叠箭头的视觉中心对齐。缩小后台任务、子 Agent 和 Todo 的完成标记，配置错误图标对齐首行文字。
- 统一 Mac、iPhone、iPad 和 Android 上 Markdown 表格与上下正文的间距。

### Removed

- 移除 Markdown 表格上方的「复制表格」和「导出 CSV」按钮。

### Fixed

- 修复流式回复中部分链接短暂露出完整网址、撑宽表格的问题。带标题的链接在地址输入期间只显示标题，裸网址从出现 `https://` 起就显示下划线，地址完整后才可点击。
- 修复 Mac 上 Chromium 画板启动时可能弹出钥匙串授权提示、渲染进程启动失败的问题。
- 修复 Mac 会话运行中追加消息时，消息气泡、输入框和运行状态行移动不同步引起的跳动。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。已安装可选 Chromium 引擎的 Mac 用户，请在「设备 → Artideck」将引擎更新到 158.0.8127.108 并重启 Shioji，以启用本版画板修复。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 112。本版提供 Linux x86_64、ARM64 执行服务。无需更新执行服务，沿用协议 2.76 和 schema 19。

## [0.27.5] - 2026-12-17

[源码](https://github.com/senshinya/shioji/tree/v0.27.5) · [与上一正式版 v0.27.4 比较](https://github.com/senshinya/shioji/compare/v0.27.4...v0.27.5)

### Fixed

- 修复 iPhone、iPad 和 Android 会话中运行指示器与上方正文、下方消息栏之间留白过大的问题。指示器转为工具调用或完成信息时沿用原有间距，保留交接动画和操作按钮的触控范围。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 111。本版提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务。无需更新执行服务，沿用协议 2.76 和 schema 19。

## [0.27.4] - 2026-12-17

[源码](https://github.com/senshinya/shioji/tree/v0.27.4) · [与上一正式版 v0.27.3 比较](https://github.com/senshinya/shioji/compare/v0.27.3...v0.27.4)

### Changed

- 统一 Mac、iPhone、iPad 和 Android 会话中工具调用、子会话回报和请求等状态行的字号、行高与图标间距。
- 回复完成时，运行指示器在原处淡出，用时和操作按钮同步淡入。开启「减少动态效果」后直接显示完成信息。

### Fixed

- 修复手机和平板上长回复结束时，状态文字改变大小、最后一行正文向上跳动的问题。大字号下操作按钮单独成行，保留原有触控范围。
- 修复 Mac 子会话中带链接或文件引用的消息与普通消息字号、行距不一致的问题。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 110。本版提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务。无需更新执行服务，沿用协议 2.76 和 schema 19。

## [0.27.3] - 2026-12-17

[源码](https://github.com/senshinya/shioji/tree/v0.27.3) · [与上一正式版 v0.27.2 比较](https://github.com/senshinya/shioji/compare/v0.27.2...v0.27.3)

### Changed

- Mac、iPhone、iPad 和 Android 的主会话与子代理会话统一跟随最新消息的规则。同一次手势向上滚动累计 8 DIP 才暂停跟随。正文超过一屏时，暂停跟随就显示「回到最新」，点击后立即隐藏。远端加载失败时可再次点击。
- 展开较长的工具详情时保留标题位置，方便阅读。期间没有手动滚动，收起详情后会恢复原来的跟随状态。
- 优化 Mac 上长回复和大量工具输出的显示，减少侧栏切换与执行状态刷新时的卡顿。

### Fixed

- 修复重连、刷新历史或子代理连续输出时意外停止跟随的问题。正在翻阅历史时，后台刷新和队列自动发送会保留阅读位置。
- 修复表格输出完成时复制和下载按钮挤动正文，以及 Mac 上回复与进度提示同时出现时的间距跳动。
- 修复 Mac 上拖动窗口、焦点移走或选区滚出视野后，文字操作浮层仍然停留的问题。引用只包含选中的文字。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 109。本版提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务。无需更新执行服务，沿用协议 2.76 和 schema 19。

## [0.27.2] - 2026-12-16

[源码](https://github.com/senshinya/shioji/tree/v0.27.2) · [与上一正式版 v0.27.1 比较](https://github.com/senshinya/shioji/compare/v0.27.1...v0.27.2)

### Changed

- Mac、iPhone、iPad 和 Android 上的归档保留期移到对应设备的「常规」中。Mac 上的「允许通过这台 Mac 中转」也移到这里。已有保留期和中转权限保持不变。
- 重新整理设备详情中的执行服务、设备身份和存储用量，区分设备上的数据与本机显示缓存。
- iPhone 和 iPad 的会话、设备、设置及新建会话改用纯图标导航，保留辅助功能名称。在支持的系统上使用原生 Liquid Glass。iPhone 的三个标签图标与新建会话对齐。
- Mac 上已选用的 Chromium 画板引擎默认随 Shioji 启动并保持常驻，可在设备的 Artideck 设置中关闭。画板首次加载时显示过渡动画。

### Fixed

- 修复 iPhone 从设备或设置页新建会话时先滑回会话列表的问题。未发送时返回原来的页面，创建成功后，点返回会回到会话列表。
- 修复 iPhone 和 iPad 新建会话时，首条消息随发送状态变化突然上跳的问题。
- 修复 Mac 切换会话后，稍后加载的历史消息中的文件链接无法打开的问题。
- 修复移动端历史图片加载时会话位置跳动，以及工具转入后台后折叠组丢失「进行中」提示的问题。
- 恢复移动端待发消息的编辑动画和长按预览。iPhone 和 iPad 可长按消息进行编辑或删除。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 108。本版提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务。无需更新执行服务，沿用协议 2.76 和 schema 19。

## [0.27.1] - 2026-12-16

[源码](https://github.com/senshinya/shioji/tree/v0.27.1) · [与上一正式版 v0.27.0 比较](https://github.com/senshinya/shioji/compare/v0.27.0...v0.27.1)

### Fixed

- 修复 Mac 升级执行服务后，其他 Mac、iPhone、iPad 和 Android 仍调用旧版程序，导致设备在线却无法中转或重连的问题。已有连接自动迁移，无需删除设备或重新授权 SSH。
- 中转程序版本过旧或中转服务未启动时，连接页面会给出对应的处理建议。
- 修复移动端快速输出时「进行中」提示被输入框遮挡或与回复正文重叠的问题。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 105。本版同时提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务，沿用协议 2.76 和 schema 19。

已在中转 Mac 上启用访问的用户，更新发起连接的客户端后可直接重试。首次使用中转时，请确认中转 Mac 上的 Shioji 和执行服务均已更新，并在目标设备设置中开启「允许其他设备通过本机访问」。

## [0.27.0] - 2026-12-16

[源码](https://github.com/senshinya/shioji/tree/v0.27.0) · [与上一正式版 v0.26.0 比较](https://github.com/senshinya/shioji/compare/v0.26.0...v0.27.0)

### Added

- Mac、iPhone、iPad 和 Android 可以通过已连接的 Mac 访问内网设备。中转 Mac 使用自己的 SSH 配置和登录凭据，目标设备上的工作区和会话保持不变。
- 设备详情显示中转路径和端到端延迟。关闭中转访问会断开该路径，目标设备上的任务继续运行。

### Fixed

- 修复远程设备的 Artideck 设置中误显示本机画板渲染引擎控件的问题。

### 安装与更新

Mac 和 Android 用户可在应用内检查更新，也可下载 Apple Silicon DMG 或 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 104。本版同时提供可选 Chromium 组件和 Linux x86_64、ARM64 执行服务，沿用协议 2.76 和 schema 19。

使用中转前，请更新控制端、中转 Mac 上的 Shioji 和配套执行服务。在中转 Mac 的目标设备设置中开启「允许其他设备通过本机访问」，再从控制端选择「通过已有设备」添加。中转 Mac 需要保持唤醒并运行 Shioji。

开关默认关闭。开启后，能以同一系统用户通过 SSH 登录中转 Mac 的客户端均可访问该目标。请确认访问范围符合你的预期和组织规定。

## [0.26.0] - 2026-12-16

[源码](https://github.com/senshinya/shioji/tree/v0.26.0) · [与上一正式版 v0.25.0 比较](https://github.com/senshinya/shioji/compare/v0.25.0...v0.26.0)

### Added

- macOS 可在「设备 → Artideck」单独安装和更新 Chromium。重启 Shioji 后，画板仍在侧栏打开。未安装或引擎不可用时，继续使用系统 WebView。

### Changed

- iPhone、iPad 和 Android 编辑设备时，点「确认」才会一起保存显示名称和图标。点「取消」或返回会放弃本次修改，按回车不会直接保存。
- 打开设备页时从列表第一项开始，手机上的设备列表不再高亮上次选中的设备。

### Fixed

- 修复 Android 收起软键盘后，空白消息框仍保持焦点和展开状态的问题。编辑设备名称时，确认保存会保留输入法仍标有下划线的末尾文字。
- 修复设备状态在后台刷新时打断表单输入的问题。
- 修复回复末尾的运行指示器在流式输出或插入消息时跳动、工具进度脱离工具组，以及列表自动跟随时可能崩溃的问题。
- 修复 Artideck Hub 只监听指定网卡时无法打开画板，以及 Linux 用户主目录为符号链接时无法验证执行服务路径的问题。

### 安装与更新

Mac 用户可在「设置 → 关于」检查更新，或下载已签名并公证的 Apple Silicon DMG。Chromium 为可选组件，更新引擎无需替换 Shioji。Android 0.25.0 用户可在应用内检查更新，也可手动安装 Android 11 及以上版本的 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 103。

如需使用指定网卡上的 Artideck Hub，请将所属设备的执行服务更新到本版。协议仍为 2.76，schema 仍为 19。本次提供 Linux x86_64 和 ARM64 执行服务。

## [0.25.0] - 2026-12-15

[源码](https://github.com/senshinya/shioji/tree/v0.25.0) · [与上一正式版 v0.24.2 比较](https://github.com/senshinya/shioji/compare/v0.24.2...v0.25.0)

### Added

- Android 手机和平板可在「设置 → 关于 → 检查更新」查看新版本、下载 APK 和取消下载。校验文件摘要与应用签名后，由用户在系统安装界面确认更新。
- macOS 可用默认浏览器预览远程工作区的 HTML 文件。预览支持加载关联资源和拖动视频进度条，访问范围受工作区权限限制。

### Changed

- iPad 和 Android 平板竖屏时，切换标签立即显示对应页面。在会话详情页再次点击「会话」可返回列表，「新建会话」和「设置」都在主页面打开。旋转屏幕时保留当前页面和草稿。
- iPhone、iPad 和 Android 按可见范围渲染长会话列表，减少滚动和切换时的卡顿。

### Fixed

- 修复 Android 打开会话时自动弹出键盘，以及平板竖屏时点到隐藏会话的问题。
- 修复移动端工具内容收起和运行状态切换时的跳动、Android 底部标签切换时的动画衔接，以及 macOS 配置标签快速反向切换时的位移问题。

### 安装与更新

Mac 用户可在「设置 → 关于」检查更新，或下载已签名并公证的 Apple Silicon DMG。Android 11 及以上用户需先手动安装本版 arm64-v8a APK，后续即可在应用内更新。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 102。

使用远程 HTML 预览前，请将工作区所属设备的执行服务更新到本版（协议 2.76，schema 19）。本次提供 Linux x86_64 和 ARM64 执行服务。

## [0.24.2] - 2026-12-15

[源码](https://github.com/senshinya/shioji/tree/v0.24.2) · [与上一正式版 v0.24.1 比较](https://github.com/senshinya/shioji/compare/v0.24.1...v0.24.2)

### Fixed

- 统一 macOS、iPhone、iPad 和 Android 上运行指示器的计时文字和绿点颜色，切换浅色和深色模式时保持一致。
- 修复 macOS 编辑历史消息时，换行会让原本可见的文字短暂消失的问题。
- 修复 iPhone 和 iPad 键盘弹出前空输入框提前展开、收起键盘后输入框再次展开的问题。使用外接键盘时，快捷栏出现也能平滑展开输入框。
- 打开会话时，已回答的异步问题直接显示结果。提交单选或多选答案时，卡片收起和答案消息出现保持同步，避免对话上下跳动。macOS 上切换长短选项时，底部提示保持单行，悬停可查看全文。

### 安装与更新

Mac 用户可在「设置 → 关于」检查更新，或下载已签名并公证的 Apple Silicon DMG。Android 11 及以上用户可下载 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 101。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.24.1] - 2026-12-14

[源码](https://github.com/senshinya/shioji/tree/v0.24.1) · [与上一正式版 v0.24.0 比较](https://github.com/senshinya/shioji/compare/v0.24.0...v0.24.1)

### Fixed

- iPad 和 Android 平板横屏切换会话、设备、设置时，只有左栏左右滑动，右侧内容直接切换。会话列表恢复 Agent 图标，状态点显示在图标右下角。
- 修复 Android 平板打开 Tailnet、定时任务或端口转发时标题栏变黑、返回按钮不可见，以及切换详情页时内容遮住左栏的问题。
- 修复 macOS 发送待发队列中的消息时输入框上下跳动的问题。

### 安装与更新

Mac 用户可在「设置 → 关于」检查更新，或下载已签名并公证的 Apple Silicon DMG。Android 11 及以上用户可下载 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 100。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.24.0] - 2026-12-14

[源码](https://github.com/senshinya/shioji/tree/v0.24.0) · [与上一正式版 v0.23.1 比较](https://github.com/senshinya/shioji/compare/v0.23.1...v0.24.0)

### Added

- Mac、iPhone、iPad 和 Android 可以通过 SSH 添加 Linux 执行设备。提供 x86_64 和 ARM64 两种执行服务。Mac 内置这两个版本，移动端按需下载。已在 Debian 12 x86_64 上验证 SSH 部署、重连和升级，ARM64 实机及其他发行版仍待验证。详见 [Linux 使用说明](https://github.com/senshinya/shioji/blob/v0.24.0/docs/linux-execution-devices.md)。
- 配置 Codex 和 Claude Code 时，可以直接在目标设备上安装运行环境，再登录账号或连接 API。
- 移动端可以从新会话的工作区菜单添加设备、创建工作区，保留正在编辑的草稿。
- macOS 对话中用 Markdown 图片语法嵌入的视频文件会显示为可点击播放的卡片。

### Fixed

- 修复 macOS 关闭 Artideck 预览后，再打开较窄的侧栏时先展开过宽又回缩的问题。
- 修复 macOS 加载历史图片时阅读位置跳动，以及回复结束后侧栏仍显示运行中的问题。
- 修复部分 Artideck 链接因产物 ID 与项目目录名不同而无法打开的问题。

### 安装与更新

Mac 用户可在「设置 → 关于」检查更新，或下载已签名并公证的 Apple Silicon DMG。Android 11 及以上用户可下载 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部分发，构建号为 99。使用新的运行环境安装功能和 Artideck 链接修复时，请一并更新目标设备的执行服务。本版沿用协议 2.75 和 schema 19。

## [0.23.1] - 2026-12-14

[源码](https://github.com/senshinya/shioji/tree/v0.23.1) · [与上一正式版 v0.23.0 比较](https://github.com/senshinya/shioji/compare/v0.23.0...v0.23.1)

### Fixed

- 修复 macOS 从首页发送首条消息后，切换权限、模型、推理强度、Plan 或 Fast 仍保留旧选择的问题。新会话建立后，下一条消息会使用新选择的配置。
- 修复同一场景下拖入文件、粘贴大段文本后附件未加入会话草稿，以及引用卡片、远程上传确认、斜杠菜单、Tab 输入建议和重试提示不显示的问题。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。Android 用户可直接下载 arm64-v8a APK。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 98。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.23.0] - 2026-12-14

[源码](https://github.com/senshinya/shioji/tree/v0.23.0) · [与上一正式版 v0.22.4 比较](https://github.com/senshinya/shioji/compare/v0.22.4...v0.23.0)

### Added

- GitHub Release 新增正式签名的 Android APK 和 SHA-256 校验文件。Android 手机和平板共用一个安装包，支持 Android 11 及以上的 arm64-v8a 设备。

### Changed

- iPad 和 Android 平板横屏时，左侧切换会话、设备或设置，右侧同步显示对话、设备详情或设置内容。设置直接在右栏打开，切换分类时侧栏保持可见。
- 调整横屏平板的顶部留白、侧栏宽度和底部控件间距，小屏平板也能留出更多对话空间。底部切换栏仅为选中项显示文字。

### Fixed

- 修复 macOS 已下载更新等待重启时，无法继续检查较新版本的问题。
- 改善 macOS 折叠工具组、归档长会话时的流畅度，减少打开缓存会话时的滚动回弹。修复工具执行期间思考状态和耗时显示位置跳动的问题。
- 修复移动端恢复会话时重连提示闪烁，以及远程 Artideck 卡片未及时刷新或显示空白预览的问题。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。Android 用户可直接下载 APK。此前使用调试签名安装的版本无法直接覆盖升级，卸载会清除本地数据，请先备份。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 97。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.22.4] - 2026-12-14

[源码](https://github.com/senshinya/shioji/tree/v0.22.4) · [与上一正式版 v0.22.3 比较](https://github.com/senshinya/shioji/compare/v0.22.3...v0.22.4)

### Fixed

- 修复 macOS、iPhone、iPad 和 Android 在回复正文首次出现时滚动位置突然跳动的问题。正文和段落间距会逐步展开，工具组收起时运行指示器也会平滑移到正文下方。
- 修复移动端发送消息时气泡在途中短暂停顿的问题。收到发送回执后，气泡沿原来的速度继续移动。
- 修复移动端打开会话时加载页面反复闪烁的问题。读取历史和连接状态变化时，加载提示文字平滑切换。
- 修复移动端待发队列中最后一条消息自动发出后，空队列仍占用输入框上方空间的问题。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 96。Android 本次仅提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.22.3] - 2026-12-14

[源码](https://github.com/senshinya/shioji/tree/v0.22.3) · [与上一正式版 v0.22.2 比较](https://github.com/senshinya/shioji/compare/v0.22.2...v0.22.3)

### Fixed

- 修复 iPhone、iPad 和 Android 收到发送回执时消息气泡可能再次飞入的问题。「正在发送」或「正在准备会话」切换到「进行中」时，文字和计时平滑衔接。
- 修复移动端工具组在「进行中」「正在思考」「正在执行命令」「正在执行工具」和「正在压缩上下文」之间切换时文字突变、计时跳动的问题。展开和折叠状态都支持双向过渡。
- 修复 macOS 和移动端同时收到正文与下一项活动时，运行指示器可能短暂消失、重复显示或越过目标位置再折返的问题。
- 修复移动端向上翻阅长会话时偶尔无法继续加载历史消息，以及旧消息加载后滚动位置回跳的问题。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 95。Android 本次仅提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.22.2] - 2026-12-13

[源码](https://github.com/senshinya/shioji/tree/v0.22.2) · [与上一正式版 v0.22.1 比较](https://github.com/senshinya/shioji/compare/v0.22.1...v0.22.2)

### Changed

- macOS、iPhone、iPad 和 Android 上，会话在分组之间移动、待发消息入队和队列展开收起时，列表会从当前显示的位置平滑过渡。
- 移动端浮动导航栏只为选中的标签预留文字空间，其他标签仅显示图标。

### Fixed

- 修复移动端在会话进行中弹出或收起键盘时掉帧，以及在已完成会话中弹出键盘时输入框来回跳动的问题。
- 修复流式回复在插入消息、切换工具状态或重连后重复播放动画、运行指示器短暂中断的问题。减少 macOS 显示长回复时侧栏移动的卡顿。
- 修复 iPhone 打开会话或加载历史时标题栏跳动，以及移动端首次显示工具调用次数时标题被截断的问题。
- 修复 iPhone 和 iPad 上 Artideck 卡片预览无法正常打开的问题。每张卡片现在使用独立的临时 WebKit 会话。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 94。Android 本次仅提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.22.1] - 2026-12-13

[源码](https://github.com/senshinya/shioji/tree/v0.22.1) · [与上一正式版 v0.22.0 比较](https://github.com/senshinya/shioji/compare/v0.22.0...v0.22.1)

### Changed

- iPhone、iPad 和 Android 统一使用浮动导航栏，切换标签时选中标记平滑移动。单栏会话列表只在按下时高亮，分栏侧栏保留当前会话的选中状态。
- 工具调用次数和运行时长变化时，只有发生变化的数字滚动。对话链接沿用正文颜色并保留下划线。

### Fixed

- 修复通过 Shioji 打开 Artideck 1.151.1 验收页时，脚本和样式被拒绝加载、页面只显示空白背景的问题。
- 修复 macOS 收到工具内容时已显示的回复重新播放、离开会话后引用和复制工具栏仍停留在屏幕上的问题。
- 修复移动端首次发送动画重复播放、运行状态动画中断，以及图片缩略图加载完成后未及时显示的问题。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 93。Android 本次仅提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.22.0] - 2026-12-13

[源码](https://github.com/senshinya/shioji/tree/v0.22.0) · [与上一正式版 v0.21.2 比较](https://github.com/senshinya/shioji/compare/v0.21.2...v0.22.0)

### Added

- 新增 Android 手机和平板控制端源码，支持从手机单栏切换到平板分栏、收起会话侧栏、使用系统选择器添加附件和查看 Mermaid 图表。当前可在 Android 11 及以上的 ARM64 设备上自行构建体验。

### Changed

- iPhone、iPad 和 Android 的主导航只显示当前标签的文字，其他标签保留图标，为会话、设备和设置留出更多空间。
- 改善长会话中的滚动、发送和追加消息动画，以及 macOS 侧栏和运行状态指示器的过渡。

### Fixed

- 修复 macOS 停止回复后，最后收到的文字未能与用量信息同时显示的问题。
- 修复移动端新建会话时草稿界面卡住和工作区选择器异常的问题。
- 修复流式回复结束时内容跳动、macOS 选区引用位置偏移和浮层点击穿透的问题。
- 修复 macOS 对话中的媒体链接，支持在浏览器打开本地 HTML 文件和复制链接地址。

GitHub Release 提供已签名并公证的 Apple Silicon macOS 安装包。已安装用户可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone 和 iPad 通过 TestFlight 内部测试分发，构建号为 92。Android 本次仅提供源码，不分发调试签名包。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.21.2] - 2026-12-13

[源码](https://github.com/senshinya/shioji/tree/v0.21.2) · [与上一正式版 v0.21.1 比较](https://github.com/senshinya/shioji/compare/v0.21.1...v0.21.2)

### Fixed

- 修复 iPhone 和 iPad 会话详情页在显示上下文用量条时底部消息与之重叠、以及键盘弹出时跟随底部的对话内容未同步顶起的问题；同时修复安全区归零后的残留间距与顶部安全区局部更新错位。
- 修复 iPhone 和 iPad 输入框聚焦后不显示闪烁光标的问题（`Element.OnFocus` 改为链式叠加），并修复 IME 选区清理及 iPadOS 18+ 浮动标签栏切换和取消侧滑后的状态同步。
- 修复 iPhone 和 iPad 待发队列、远程附件上传、发送失败详情和待核对原文 4 处滚动视图被禁滚，以及待发队列初始不展示和清空后残留细边的问题。
- 修复三端在 MyGo 1.0 保留模式下多处输入失焦与重复重建：涵盖 macOS 与移动端的会话内查找、旁聊抽屉、原位历史编辑按钮与错误状态、移动端审批／提问表单、子 Agent 补充输入、环境变量编辑、iPad 检查器拖拽与改动页下拉刷新，以及 macOS 并排副栏弹窗、工作区文件浏览器点击行号跳顶和手动授权码输入。
- 修复 macOS 主输入框引用片段与输入建议不随状态更新、设置窗口「跟随系统」深浅色切换失效、检查器上下分栏拖拽中断、侧栏折叠／待处理请求及设备与 Tailnet 实时延迟不刷新的问题。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 91。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.21.1] - 2026-12-13

[源码](https://github.com/senshinya/shioji/tree/v0.21.1) · [与上一正式版 v0.21.0 比较](https://github.com/senshinya/shioji/compare/v0.21.0...v0.21.1)

### Fixed

- 修复 iPhone 会话详情页底部偶尔出现三 Tab 标签栏的问题，保留导航推入时的系统标签栏隐藏设置。
- 修复 iPhone 和 iPad 会话详情页中待发队列与输入框之间出现大块空白断层的问题，收起状态的辅助面板不再占用布局间距。
- 修复 iPhone 和 iPad 消息输入框在打字和切换焦点时重建导致丢失焦点、字符顺序错乱的问题，并恢复键盘安全区高度的响应式跟随。
- 修复 iPhone 和 iPad 各页面下拉刷新动画的辐条变形问题，以及带导航栏页面（如「设备」页）刷新指示器错位到顶部状态栏／灵动岛区域的问题。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 90。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

## [0.21.0] - 2026-12-12

[源码](https://github.com/senshinya/shioji/tree/v0.21.0) · [与上一正式版 v0.20.5 比较](https://github.com/senshinya/shioji/compare/v0.20.5...v0.21.0)

### Added

- macOS、iPhone 和 iPad 为异步提问回答新增过渡动效：提交后问题卡片平滑收拢为状态回执，所选选项或自定义回答直接飞入右对齐的用户消息气泡，并在执行服务确认后无缝交接；提交被拒绝时自动恢复原表单并保留已选内容。

### Changed

- macOS、iPhone 和 iPad 将底层原生界面运行时升级至 MyGo v1.0.0-beta.12 保留模式响应式信号架构，降低长会话、流式输出和跨页切换时的重绘与状态同步开销。
- macOS 自动更新清单新增域隔离的 `signature2` 签名字段，同时向后保留既有 `signature` 字段以兼容旧版客户端。

### Fixed

- 修复 macOS 状态同步与持久化编码导致的界面卡顿、右边栏悬浮轨收起／显示动画缺失、展开右边栏时顶栏标题持续闪烁，以及设备诊断卡和顶栏弹窗展开时的闪现问题。
- 修复多设备连接下 iPhone／iPad 相互触发无关会话刷新、历史淘汰后流式缓存未释放内存、macOS 回复用量更正未更新到界面，以及移动端流式回复补全 Artideck 链接时卡片延迟出现的问题。
- 修复 macOS、iPhone 和 iPad 的 Antigravity 自定义回答提交，以及移动端设备运行环境页未展示 Profile 入口的问题。
- 修复执行服务在 Codex 配额 token 过期时原地刷新令牌，并优先选用当前目录对应的会话。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 89。Codex 过期配额 token 刷新修复需要更新所属设备的执行服务。本版沿用协议 2.75 和 schema 19。

## [0.20.5] - 2026-12-11

[源码](https://github.com/senshinya/shioji/tree/v0.20.5) · [与上一正式版 v0.20.4 比较](https://github.com/senshinya/shioji/compare/v0.20.4...v0.20.5)

### Added

- macOS、iPhone 和 iPad 的 Artideck 视觉卡片在预览图加载前呈现类 Telegram 的微雪 Spoiler 效果，预览图到达后以圆形羽化揭晓（Unspoiler）过渡；支持流式输出和打开会话时提前预取卡片元数据，快路径免占位闪烁，慢速远端底部内容渐隐渐现。
- 设备设置支持删除和手动添加「系统配置」Agent Profile（Codex、Claude Code、Antigravity），不再在后台静默自动导入已移除的系统 Profile，并保留本机原有登录目录与配置。

### Changed

- macOS 从产物库或对话卡片打开 Artideck 产物时默认使用宽画布最小宽度，点击放大可全幅覆盖会话区，返回产物库或切换检查器标签后恢复原宽度，并对齐画布顶栏图标的光学尺寸。

### Fixed

- 修复 Artideck 沙箱画板经环回代理加载子资源被 403 拒绝的问题。
- 修复设备端更新 Artideck 后重启本地 Hub 缺少已注册项目目录的问题。
- 修复流式回复中途追加新卡片时，已显示卡片偶发闪暗重播入场动画的问题。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 88。使用系统 Profile 生命周期管理和设备端 Artideck 改进，请更新所属设备的执行服务。本版使用协议 2.75，沿用 schema 19。

## [0.20.4] - 2026-12-11

[源码](https://github.com/senshinya/shioji/tree/v0.20.4) · [与上一正式版 v0.20.3 比较](https://github.com/senshinya/shioji/compare/v0.20.3...v0.20.4)

### Fixed

- 加快 macOS、iPhone 和 iPad 的 Artideck 安装状态检测。检测失败时保留已知状态并提供重试入口，避免误报为未安装。
- macOS 的 Artideck 检查器在已有产物或 Hub 正在运行时直接显示产物，省去额外的安装检测。
- 为远程 Artideck 检测和配置保存留出所需时间，并让远程连接准确报告超时。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 87。要使用更快的状态检测，请更新所属设备的执行服务。本版沿用协议 2.74 和 schema 19。

## [0.20.3] - 2026-12-11

[源码](https://github.com/senshinya/shioji/tree/v0.20.3) · [与上一正式版 v0.20.2 比较](https://github.com/senshinya/shioji/compare/v0.20.2...v0.20.3)

### Changed

- macOS、iPhone 和 iPad 将受管子会话的批量回报收在可展开的一行里，显示失败、阻塞和主会话自动继续等状态。后台自动继续的条目从待发队列界面移除。
- Artideck 卡片加载预览时保持布局稳定。macOS 可从卡片菜单在系统浏览器打开产物或复制链接。更新所属设备的执行服务后，卡片可一次读取产物信息和预览。

### Fixed

- 修复 macOS 在子会话回报及自动继续时的滚动回跳。新会话沿用最近使用的模型和权限时排除受管子会话。
- 修复执行服务找不到登录 Shell 或 nvm 安装的 Node.js 时无法启动 Artideck 的问题。
- 减少 macOS 对话右上角的提示，整理检查器标签和文件刷新入口。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 86。本版使用协议 2.74，沿用 schema 19。

## [0.20.2] - 2026-12-11

[源码](https://github.com/senshinya/shioji/tree/v0.20.2) · [与上一正式版 v0.20.0 比较](https://github.com/senshinya/shioji/compare/v0.20.0...v0.20.2)

### Fixed

- 改善 macOS、iPhone 和 iPad 的对话运行状态衔接。macOS 历史重开时保留运行指示器的呼吸节奏；首段回复到达、展开的工具组收拢或向正在运行的会话插入消息时，绿点连续移动到回复底栏。
- 修复 iPhone 和 iPad 从会话打开 Artideck 产物时的路由问题。设备设置可按检测到的 Agent 生成安装命令，并显示回调配置的核验状态。
- 打开 Artideck 产物或重启 Hub 时保留现有局域网监听设置。Hub 启动失败时显示 CLI 返回的具体原因。

### Security

- Artideck 产物读取、预览和评论回调按所属工作区及会话目录核验，远程预览代理按设备连接隔离。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发，构建号为 85。Artideck 的设备端修复需要更新所属设备的执行服务。本版沿用协议 2.73 和 schema 19。

## [0.20.1] - 2026-12-11

[源码](https://github.com/senshinya/shioji/tree/v0.20.1) · [与上一正式版 v0.20.0 比较](https://github.com/senshinya/shioji/compare/v0.20.0...v0.20.1)

### Fixed

- 改善 macOS、iPhone 和 iPad 的对话运行状态。工具组展开或收起时，运行指示器和计时平滑过渡。思考摘要、上下文压缩和回复完成之间的状态衔接也更连贯。
- 修复 iPhone 和 iPad 从会话打开 Artideck 产物时的路由问题。设备设置可按实际检测到的 Agent 生成安装命令，并显示回调配置的核验状态。
- 打开 Artideck 产物或重启 Hub 时保留现有局域网监听设置。Hub 启动失败时显示 CLI 返回的具体原因。

### Security

- Artideck 产物读取、预览和评论回调按所属工作区及会话目录核验，远程预览代理按设备连接隔离。

本版仅通过 TestFlight 内部测试组分发，构建号为 84。Artideck 的设备端修复需要更新所属设备的执行服务。本版沿用协议 2.73 和 schema 19。

## [0.20.0] - 2026-12-10

[源码](https://github.com/senshinya/shioji/tree/v0.20.0) · [与上一正式版 v0.19.3 比较](https://github.com/senshinya/shioji/compare/v0.19.3...v0.20.0)

### Added

- macOS、iPhone 和 iPad 可在设备设置安装和管理 Artideck，并从会话预览本机或远程执行设备上的产物。Mac 检查器新增工作区产物库，并可打开转发端口的实时预览。
- Artideck 产物收到评论时，可唤醒关联的 Claude Code 或 Antigravity 会话继续处理。
- 设备设置提供独立的 Team Skills 入口，可直接创建和管理团队 Skill，也支持删除自定义 Agent Profile。

### Fixed

- 修复已有标题的会话无法重新生成标题的问题，并在 macOS、iPhone 和 iPad 显示生成进度和结果。
- 改善 macOS 长工具组的展开与折叠流畅度，收起或展开侧栏时保持返回、前进按钮的位置。

GitHub Release 分发 Apple Silicon macOS 安装包，可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。Artideck 与新的设备管理功能需要更新客户端和所属设备的执行服务。协议升级至 2.73，数据库沿用 schema 19。

## [0.19.3] - 2026-12-10

[源码](https://github.com/senshinya/shioji/tree/v0.19.3) · [与上一正式版 v0.19.2 比较](https://github.com/senshinya/shioji/compare/v0.19.2...v0.19.3)

### Fixed

- macOS 对话在底栏、工具组、思考与上下文压缩之间切换运行状态时，绿点连续过渡，计时保持可见。展开或折叠工具组时，状态随相应行平滑移动。
- 会话启动时即可使用 Shioji 团队委派工具。内置团队 Skill 在委派不可用时会报告原因。Claude Code 自定义 API Profile 的子代理使用该配置指定的模型，避免请求网关未提供的默认模型。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。团队委派和 Claude Code 模型映射修复随所属设备的执行服务更新。本版沿用协议 2.71 和 schema 19。

## [0.19.2] - 2026-12-09

[源码](https://github.com/senshinya/shioji/tree/v0.19.2) · [与上一正式版 v0.19.1 比较](https://github.com/senshinya/shioji/compare/v0.19.1...v0.19.2)

### Changed

- macOS 可从首页工作区菜单新建工作区或添加设备，也可直接从会话侧栏打开归档。已完成但尚未打开的会话留在「待我处理」分组。
- macOS 会话内嵌终端使用终端字号设置，并缩短首次打开的等待时间。
- 三端的会话搜索集中匹配用户消息和回复正文，定位较早的结果时保持工具组原有的展开状态。思考摘要和相邻工具调用采用一致的分组规则，回复过程中展开或收起也更平滑。

### Fixed

- 修复 macOS 归档「待我处理」中最后一个会话时侧栏跳动、拖动检查器标签时闪烁，以及 Markdown 表格右上角操作按钮被裁切的问题。
- Claude Code 的只读审查可读取其他仓库并运行沙箱内命令。内置团队 Skill 会通过 Shioji 派出受管子会话，保留委派追踪和回报。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。历史搜索、Claude Code 只读审查和内置团队 Skill 的改进随所属设备的执行服务更新。本版沿用协议 2.71 和 schema 19。

## [0.19.1] - 2026-12-09

[源码](https://github.com/senshinya/shioji/tree/v0.19.1) · [与上一正式版 v0.19.0 比较](https://github.com/senshinya/shioji/compare/v0.19.0...v0.19.1)

### Fixed

- 修复 macOS 从全局搜索跳到较早消息时卡在加载页、会话内查找在长回复中定位不准，以及离开会话后仍保留查找状态的问题。会话内查找跳过折叠的工具组。
- 改善 macOS、iPhone 和 iPad 的目标、任务及定时任务计时显示。macOS 的重试和额度倒计时也会持续更新。已完成但未读的会话保留彩色 Agent 图标，直至查看。
- 修复 macOS 侧栏顶栏对齐、窗口拖动区域和检查器悬浮轨遮挡，并让 iPhone／iPad 的新会话工作区与分支卡片样式一致。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。历史搜索匹配和 Claude Code 重试时间修复随所属设备的执行服务更新。本版沿用协议 2.71 和 schema 19。

## [0.19.0] - 2026-12-09

[源码](https://github.com/senshinya/shioji/tree/v0.19.0) · [与上一正式版 v0.18.4 比较](https://github.com/senshinya/shioji/compare/v0.18.4...v0.19.0)

### Added

- macOS 会话可以在检查器里打开所属设备的交互式终端，支持多个标签页和独立字号调整。检查器可收为悬浮轨，方便切换终端、更改和任务等视图。
- macOS 会话侧栏支持拖动调整宽度、收起以及前进和后退。macOS、iPhone 和 iPad 可在会话菜单中静音单个会话的通知。

### Changed

- 更新 macOS、iPhone 和 iPad 的会话列表布局，让 Agent 图标、执行状态与时间更易辨认。macOS 侧栏可按设备或工作区筛选会话，检查器视图集中在同一排标签中。
- 改善 Markdown 代码块和表格的操作按钮，宽表格可横向滚动。macOS 可将表格导出为 CSV。

### Fixed

- 同一分支上的 rebase 或 detached HEAD 上的正常提交不再误触发 Git 上下文确认。共享检出切回会话原分支后，过期的确认提示会自动清除。
- macOS 工具栏显示切换分支和等待确认的进度，窄窗中的检查器悬浮轨会收起，为会话控件留出空间。
- iPhone 和 iPad 从后台恢复连接时继续显示重连状态，避免短暂闪现离线提示。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。Git 上下文修复需要更新所属设备的执行服务。本版沿用协议 2.71 和 schema 19。

## [0.18.4] - 2026-12-08

[源码](https://github.com/senshinya/shioji/tree/v0.18.4) · [与上一正式版 v0.18.3 比较](https://github.com/senshinya/shioji/compare/v0.18.3...v0.18.4)

### Fixed

- 改善从分页历史分叉时的阅读位置衔接。macOS 在分叉期间不再闪现恢复提示，「回到最新」按钮随原对话内容一起退场。
- 修复 Claude Code 后台任务自动续跑的轮次无法分叉的问题。根据轮次状态和 Agent 能力禁用不适用的分叉及历史编辑操作，包括已经被该 Agent 的上下文压缩截断的历史。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。Claude Code 分叉修复需要更新所属设备的执行服务。本版沿用协议 2.71 和 schema 19。

## [0.18.3] - 2026-12-08

[源码](https://github.com/senshinya/shioji/tree/v0.18.3) · [与上一正式版 v0.18.2 比较](https://github.com/senshinya/shioji/compare/v0.18.2...v0.18.3)

### Changed

- 在 macOS 对话中点击委派子会话，可在右侧检查器中定位并短暂高亮对应卡片。
- 在 macOS、iPhone 和 iPad 清理已完成的子会话时，列表行会平滑收起。开启系统「减少动态效果」时立即移除。

### Fixed

- 子会话仍有后台任务运行时保持运行状态，普通进展汇报不会提前唤醒主会话。主会话待发队列会合并重复的自动续跑消息，保留用户消息的顺序。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。编排修复需要更新所属设备的执行服务。本版沿用协议 2.71 和 schema 19。

## [0.18.2] - 2026-12-08

[源码](https://github.com/senshinya/shioji/tree/v0.18.2) · [与上一正式版 v0.18.1 比较](https://github.com/senshinya/shioji/compare/v0.18.1...v0.18.2)

### Fixed

- 受管子会话完成或需要处理时，主会话会自动继续并收到结果摘要。修复向子会话追加任务、查看结果和停止执行时的状态处理。
- 受管子会话集中显示在主会话中，并从普通会话列表和完成通知中移除。改进已完成子会话的清理、Agent 名称显示和 Worktree 操作反馈。
- 修复 iPhone 打开会话时底部标签栏突然消失的问题，使其随会话列表一起滑出。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。编排修复需要更新客户端和所属设备的执行服务。本版沿用协议 2.71 和 schema 19。

## [0.18.1] - 2026-12-08

[源码](https://github.com/senshinya/shioji/tree/v0.18.1) · [与上一正式版 v0.18.0 比较](https://github.com/senshinya/shioji/compare/v0.18.0...v0.18.1)

### Fixed

- 修复 iPhone 从会话详情侧滑返回时底部标签栏提前出现的问题。标签栏随会话列表从左侧露出，取消手势时随列表退回。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版沿用协议 2.71 和 schema 19。

## [0.18.0] - 2026-12-07

[源码](https://github.com/senshinya/shioji/tree/v0.18.0) · [与上一正式版 v0.17.2 比较](https://github.com/senshinya/shioji/compare/v0.17.2...v0.18.0)

### Added

- 多 Agent 编排支持将任务委派给独立子会话，并汇总进度和结果。macOS、iPhone 和 iPad 都可以在主会话中查看编排状态，并打开可访问的子会话。
- 新增团队 Skill，可从 `/` 菜单选用内置模板，也可在 Skill 管理中创建、编辑或停用团队 Skill。
- Agent Profile 支持设置系统提示词和用途说明，运行配置菜单可直接选择 Profile。

### Fixed

- 统一 macOS 和 iOS 的子 Agent 详情与会话详情样式，改善 iPhone 和 iPad 的 SSH 重连及会话历史加载。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。使用编排功能需要更新客户端和所属设备的执行服务。本版使用协议 2.71，数据库迁移到 schema 19。

## [0.17.2] - 2026-12-07

[源码](https://github.com/senshinya/shioji/tree/v0.17.2) · [与上一正式版 v0.17.1 比较](https://github.com/senshinya/shioji/compare/v0.17.1...v0.17.2)

### Fixed

- 调整 macOS 消息输入框的分支栏高度，对齐输入建议的 Tab 提示和历史消息编辑操作。
- 统一 iPhone 和 iPad 消息输入框的左右留白，改善文字垂直对齐和历史消息编辑框的间距。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版沿用协议 2.70 和 schema 18。

## [0.17.1] - 2026-12-06

[源码](https://github.com/senshinya/shioji/tree/v0.17.1) · [与上一正式版 v0.17.0 比较](https://github.com/senshinya/shioji/compare/v0.17.0...v0.17.1)

### Fixed

- 改善 macOS、iPhone 和 iPad 多处按钮的对齐与文字对比度。iPhone 和 iPad 的表单和菜单更好地适配系统大字体。
- 修复 iPhone 和 iPad 从后台返回并重连时对话内容上下跳动，以及出现归档撤销提示时会话行长按菜单位置更新不及时的问题。
- 改善会话历史重新同步期间的重试操作和用量限制提示，避免使用过期历史重试。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版沿用协议 2.70 和 schema 18。

## [0.17.0] - 2026-12-06

[源码](https://github.com/senshinya/shioji/tree/v0.17.0) · [与上一正式版 v0.16.0 比较](https://github.com/senshinya/shioji/compare/v0.16.0...v0.17.0)

### Added

- macOS、iPhone 和 iPad 的设备设置可自动探测第三方模型网关声明的上下文窗口，也可在 Codex 或 Claude Code 的 Profile 内为单个模型手动设置。使用此功能需要更新客户端和所属设备的执行服务。
- iPhone 和 iPad 的远程终端支持多标签页和输出查找。工作区文件浏览支持搜索，并可将针对文件行范围的评论带入会话草稿。

### Changed

- 跨设备会话交接在对话中以分隔线标出来源和目标设备及工作区。
- iPhone 和 iPad 可以拖动调整工作区、会话及待发消息的顺序。远程文件夹选择支持直接输入路径、返回上一目录和显示隐藏文件夹。

### Fixed

- 修复 macOS、iPhone 和 iPad 在回复流式输出、展开工具记录或切换面板时的闪烁和布局跳动，改善弱网重连后会话内容的显示衔接。
- iPhone 和 iPad 回到前台时会立即检查已有的 SSH 连接，加快发现已经断开的连接。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版使用协议 2.70，数据库沿用 schema 18。

## [0.16.0] - 2026-12-06

[源码](https://github.com/senshinya/shioji/tree/v0.16.0) · [与上一正式版 v0.15.0 比较](https://github.com/senshinya/shioji/compare/v0.15.0...v0.16.0)

### Added

- 新版执行服务支持主动推送会话事件、带续传的二进制附件传输，以及协商启用 Zstd 压缩。更新客户端和所属设备的执行服务后即可使用这些传输能力，旧版执行服务仍可连接。

### Changed

- 改善弱网下的连接恢复，并减少大附件传输对其他设备操作的影响。优化工作区文件搜索、Git 状态读取和远程终端输出。
- 改善长会话、图片与 Mermaid 图表的渲染和缓存。iPhone 和 iPad 的图片缩略图与归档预览可逐步显示。

### Fixed

- 修复 iPhone 和 iPad 重连时阅读位置跳动的问题，统一连接恢复提示，并对齐定时任务筛选栏。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版使用协议 2.69，数据库沿用 schema 18。

## [0.15.0] - 2026-12-05

[源码](https://github.com/senshinya/shioji/tree/v0.15.0) · [与上一正式版 v0.14.2 比较](https://github.com/senshinya/shioji/compare/v0.14.2...v0.15.0)

### Added

- iPad 横屏支持分栏，可在侧栏切换会话，在对话旁查看文件与更改。

### Changed

- iPhone 和 iPad 使用更小的安装包。首次设置设备或遇到执行服务版本过旧时，请在目标 Mac 上安装或更新 Shioji，再回到移动端重新检查。
- 调整 macOS 和移动端的界面动效，并改善移动端的发送选项和自定义回答输入框与键盘的衔接。

### Fixed

- 修复 macOS 快速切换会话时出现过期的历史重新加载提示。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版沿用协议 2.68 与 schema 18。

## [0.14.2] - 2026-12-05

[源码](https://github.com/senshinya/shioji/tree/v0.14.2) · [与上一正式版 v0.14.1 比较](https://github.com/senshinya/shioji/compare/v0.14.1...v0.14.2)

### Changed

- iPhone 和 iPad 的发送与停止图标对齐了可见尺寸，切换时在同一位置连续变形。
- 移动端会话补齐重连后的内容时，已显示的文字保持稳定，新增文字和消息平滑出现。

### Fixed

- 修复 macOS 富文本输入框无法输入空格的问题。
- 恢复 iPhone 和 iPad 回复期间的原生发送选项菜单，修正「立即介入」文案。
- 修复移动端回到前台后回复流式显示中断、工具状态重复，以及停止回复、介入和重开历史消息时的显示衔接。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。本版沿用协议 2.68 与 schema 18。

## [0.14.1] - 2026-12-05

[源码](https://github.com/senshinya/shioji/tree/v0.14.1) · [与上一正式版 v0.14.0 比较](https://github.com/senshinya/shioji/compare/v0.14.0...v0.14.1)

### Changed

- iPhone 和 iPad 统一回复回执的执行状态、用时和操作。可以从回执查看本轮详情，以及管理已引用的回复。
- 移动端从回复或会话操作发起分叉时会先确认。确认后，分叉点之后的内容淡出，新会话接续所选回复的阅读位置。
- 移动端打开远端视频时立即显示文件名和下载进度，可以取消或重试。传输完成后自动打开系统预览。

### Fixed

- 修复移动端短暂重连时底栏重复提示、回执闪动和阅读位置跳动，以及发送、介入、停止和重开历史消息时的状态衔接。
- 修复移动端离开会话后键盘残留、图片标注的触点偏移，以及新会话 Git 状态行切换时的跳动。
- 修复执行服务升级前后保持唤醒断言丢失的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。本版沿用协议 2.68 与 schema 18。

## [0.14.0] - 2026-12-04

[源码](https://github.com/senshinya/shioji/tree/v0.14.0) · [与上一正式版 v0.13.0 比较](https://github.com/senshinya/shioji/compare/v0.13.0...v0.14.0)

### Added

- 可以引用选中的回复片段并跳回原文，用 `@` 引用同设备的其他会话，也可以在发送前标注图片，保留原图。
- 在支持的会话中用 `/btw` 开启只读临时旁聊，在主会话之外追问当前上下文，并将旁聊结果带回草稿。
- 可以浏览工作区文件并只读预览内容，在文件与差异视图中选中代码添加评论。
- 空闲会话可迁移到同设备的其他工作区，也可将历史副本交接到其他设备。会话菜单支持重新生成标题。
- 工作区支持配置 worktree 初始化脚本、预热和闲置清理。macOS 可以通过「打开方式」在外部应用中打开工作区项目。

### Changed

- iPhone 和 iPad 将连接、历史同步与会话内搜索提示放在顶部浮层，减少这些提示对对话阅读位置的影响。
- 切换 Agent 时会沿用该提供方最近使用的模型、运行参数和权限选择。

### Fixed

- Claude Code 的后台命令运行时会持续显示输出。
- 修复任务列表里的超长连续文字导致的横向溢出。
- iPhone 和 iPad 新建会话时，分支／worktree 行在 Git 信息返回后平滑展开，尊重「减少动态效果」设置。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。工作区文件浏览、会话引用、旁聊、会话迁移和 worktree 自动化需要更新所属设备的执行服务。本版使用协议 2.68 与 schema 18。

## [0.13.0] - 2026-12-04

[源码](https://github.com/senshinya/shioji/tree/v0.13.0) · [与上一正式版 v0.12.2 比较](https://github.com/senshinya/shioji/compare/v0.12.2...v0.13.0)

### Added

- macOS、iPhone 和 iPad 可在空闲会话的输入框中切换可用的 Codex、Claude Code 或 Antigravity Agent。发送下一条消息时，新 Agent 会接收先前的对话上下文，继续使用原会话和工作目录。

### Changed

- 对话中的 Agent 切换、模型改路和上下文压缩继续使用居中分隔线。MCP 登录、配置提醒等通知改为靠左显示，减少打断阅读。

### Fixed

- 减少 macOS、iPhone 和 iPad 在短暂重连和状态同步期间闪现的离线、状态未知和待核对提示。
- 修复 iPhone 和 iPad 原位编辑历史消息并重新发送时，编辑框、进行中提示和底栏闪动的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。会话内切换 Agent 需要更新会话所属设备的执行服务，本版使用协议 2.67 与 schema 18。

## [0.12.2] - 2026-12-03

[源码](https://github.com/senshinya/shioji/tree/v0.12.2) · [与上一正式版 v0.12.1 比较](https://github.com/senshinya/shioji/compare/v0.12.1...v0.12.2)

### Fixed

- macOS、iPhone 和 iPad 的会话列表按分叉时间归类新分叉。旧分叉有已保存的轮次时间时也可归类。
- 设备页跟随执行服务的最新更新回执。更新成功后，设备页会显示成功结果。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。分叉时间修复需要同时更新客户端和会话所属设备的执行服务。本版沿用协议 2.66 与 schema 17。

## [0.12.1] - 2026-12-03

[源码](https://github.com/senshinya/shioji/tree/v0.12.1) · [与上一正式版 v0.12.0 比较](https://github.com/senshinya/shioji/compare/v0.12.0...v0.12.1)

### Changed

- Codex 的进度消息在 macOS、iPhone 和 iPad 上与回复使用同样的正文样式，工具块折叠时仍可阅读。对话只在 Hook 实际停止当前轮次时显示对应原因。
- macOS 会话末尾的本轮用量浮层在鼠标停留片刻后显示，减少滚动时误触发。

### Fixed

- 修复 DeepSeek 及其他使用 Codex app-server 的隔离 Profile 可能因共享 SQLite 状态文件而无法启动的问题。
- 修复 macOS 会话在最后一段进度文字显示完成后，侧栏仍显示正在运行的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。Profile 状态隔离和 Hook 停止原因需要更新所属设备的执行服务。本版沿用协议 2.66 与 schema 17。

## [0.12.0] - 2026-12-03

[源码](https://github.com/senshinya/shioji/tree/v0.12.0) · [与上一正式版 v0.11.7 比较](https://github.com/senshinya/shioji/compare/v0.11.7...v0.12.0)

### Added

- 支持使用执行设备上已登录的 Claude Code 订阅账号，也可通过设备 Profile 授权独立订阅账号。可查看订阅额度、按需安装运行环境，以及导入该账号的 Claude Code 会话历史。
- macOS 可拖动更改侧栏的标签调整顺序；会话页可展开查看本轮用量明细。

### Changed

- macOS、iPhone 和 iPad 在对话中显示更多 Codex、Claude Code 和 Antigravity 的运行信息，包括上下文压缩、重试、审批和失败详情。
- 隔离的 Codex、Claude Code 和 Antigravity Profile 可复用执行设备上的用户级配置，同时保留各自的凭据和会话。
- iPhone 和 iPad 的会话列表可按设备筛选，并改善远程会话的打开速度和连接复用。

### Fixed

- 修复 macOS 在首条消息发送后切出会话再返回时丢失进行中提示、用量补报时出现布局跳动，以及已连接的 Tailnet 显示错误状态颜色的问题。
- 修复 iPhone／iPad 深色模式切换底部标签时背景短暂变亮，以及展开实时工具组时底部跟随跳动、短暂显示「跳到最新」的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。Claude Code 订阅、共享配置和新的对话运行信息需要更新所属设备的执行服务。本版沿用协议 2.66 与 schema 17。

## [0.11.7] - 2026-12-03

[源码](https://github.com/senshinya/shioji/tree/v0.11.7) · [与上一正式版 v0.11.6 比较](https://github.com/senshinya/shioji/compare/v0.11.6...v0.11.7)

### Changed

- macOS 会话侧栏的分组视图按最近发消息或完成回复的时间排序，切换分组方式时保留会话行的过渡动画。iPhone／iPad 的会话列表也将回复完成时间计入最近活动。
- macOS 更改侧栏的任务面板改名为 Todo。

### Fixed

- 设备可通过 SSH 到达但执行服务不可用时，macOS 和 iPhone／iPad 会显示具体状态，并保留远程终端及端口转发入口。
- 修复 Claude Code 在停止或结束当前轮次时处理追加输入的竞态。未送达的消息保留失败提示，并从会话大纲中排除。
- 修复 iPhone／iPad 切回前台时内置 Tailnet 节点未能恢复连接的问题。改善会话列表更新时的闪烁，恢复长按待发消息预览全文的操作。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。更新所属设备的执行服务以获得 Claude Code 追加输入修复。本版沿用协议 2.66 与 schema 17。

## [0.11.6] - 2026-12-03

[源码](https://github.com/senshinya/shioji/tree/v0.11.6) · [与上一正式版 v0.11.5 比较](https://github.com/senshinya/shioji/compare/v0.11.5...v0.11.6)

### Fixed

- 修复 macOS 升级后旧后台执行登记继续使用已移除的入口，导致本机 worker 无法启动的问题。新版在安全交接时迁移执行登记，并接续已经开始的 worker 升级。

本次发布面向 Apple Silicon macOS，沿用协议 2.66 与 schema 17。现有 iPhone／iPad 客户端可继续连接升级后的设备。

## [0.11.5] - 2026-12-02

[源码](https://github.com/senshinya/shioji/tree/v0.11.5) · [与上一正式版 v0.11.4 比较](https://github.com/senshinya/shioji/compare/v0.11.4...v0.11.5)

### Added

- macOS 会话侧栏可按工作区、状态或时间分组，方便查看进行中、待处理或近期的会话。

### Fixed

- macOS App 和后台服务更新后，沿用稳定的应用身份，减少局域网访问权限失效和 Tailnet 重连中断。
- iPhone／iPad 在弱网或服务响应较慢时保留刚发送的消息和进度提示，减少闪烁。断线恢复后可重新核对 Git 分支。
- 修复 iPhone／iPad 的思考摘要裁切、边缘返回手势冲突和输入选区手柄问题。
- 缩小 iPad 横屏分栏中会话侧栏顶部的多余留白。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版沿用协议 2.66 与 schema 17。

## [0.11.4] - 2026-12-02

[源码](https://github.com/senshinya/shioji/tree/v0.11.4) · [与上一正式版 v0.11.3 比较](https://github.com/senshinya/shioji/compare/v0.11.3...v0.11.4)

### Fixed

- iPhone／iPad 启动和从后台恢复时，按各设备的实际连接阶段更新会话列表。Tailnet 仍在启动时减少离线提示闪现，缓存的会话目录也不会被当作设备已在线的依据。
- 修复重连或历史刷新后会话详情卡在加载中的问题。连接恢复后会立即读取已选会话，继续无法读取时会在详情显示错误和重试入口。
- Tailnet 在系统唤醒时立即重试启动。单次短暂的状态查询超时不会把在线设备误报为离线并断开现有连接。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。本版沿用协议 2.66 与 schema 17。

## [0.11.3] - 2026-12-02

[源码](https://github.com/senshinya/shioji/tree/v0.11.3) · [与上一正式版 v0.11.2 比较](https://github.com/senshinya/shioji/compare/v0.11.2...v0.11.3)

### Added

- 在 macOS 与 iPhone／iPad 上可从工作区直接打开终端，并进入工作区的主目录。macOS 本机工作区使用系统默认终端，远程工作区使用 Shioji 的远程终端。

### Changed

- iPhone／iPad 在内置 Tailnet 启动时分阶段显示设备连接状态；Tailnet 就绪后自动发起连接，暂停时可直接前往 Tailnet 设置恢复连接。
- 优化 macOS 超长工具组展开后的滚动性能，并改善 iPhone／iPad 会话跟底、待发送队列和工具组展开收起的动画。

### Fixed

- 协调 macOS App 更新与后台执行服务切换；符合条件的远程执行服务可在无 GUI 的情况下自动修复运行环境注册。
- 修复 Git 分支核对失败后提示与重试、首次工具调用的进度过渡，以及 iPhone／iPad 会话正文拖动选区。
- 修复 iPhone／iPad 长时间在后台后恢复时的会话状态重放和重复通知；短暂重连时减少连接提示造成的界面跳动。
- iPhone／iPad 内置与同版本 macOS 正式版一致的已签名执行服务，供远程设备升级使用。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。iPhone／iPad 通过 TestFlight 分发。更新所属设备的执行服务以获得运行环境自动修复。本版沿用协议 2.66 与 schema 17。

## [0.11.2] - 2026-12-02

[源码](https://github.com/senshinya/shioji/tree/v0.11.2) · [与上一正式版 v0.11.1 比较](https://github.com/senshinya/shioji/compare/v0.11.1...v0.11.2)

### Added

- 桌面端（macOS）「设置」新增「终端」分组，支持自定义终端字体（默认跟随代码字体，可选系统已安装的等宽与 Nerd Font 字体）与终端字号（10–24 pt，默认 13 pt），提供含 Nerd Font 图标与中英文混排的实时预览，修改后立即应用到已打开的远程终端标签页与 SSH 设置终端。

### Changed

- 统一移动端（iOS）远程终端页面的顶栏与底栏视觉及交互：顶栏改用原生 Liquid Glass 风格，统一底部快捷栏与「按键」模式 Dock 样式，并内置 `Maple Mono NF`（Regular／Bold）等宽字体以支持 Nerd Font 与 Powerline 图标显示。

### Fixed

- 修复桌面端（macOS）独立远程终端窗口顶栏按钮在鼠标悬停时叠加显示双重 Tooltip 浮层的问题。
- 修复移动端（iOS）远程终端底栏「文字／按键」分段切换按钮选中态高度错位及 `>_` 激活按钮视觉比例问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。本版仅包含桌面端与移动端终端界面、字体与交互改进，无需更新远程执行服务；沿用协议 2.66 与 schema 17。

## [0.11.1] - 2026-12-02

[源码](https://github.com/senshinya/shioji/tree/v0.11.1) · [与上一正式版 v0.11.0 比较](https://github.com/senshinya/shioji/compare/v0.11.0...v0.11.1)

### Changed

- 对齐桌面端（macOS）独立远程终端窗口的顶栏布局与视觉：修正红绿灯纵向对齐与全屏避让间距，统一顶栏与终端画布表面及细分割线，将激活标签升级为柔和浮起胶囊并将设备与路由状态收敛至右侧胶囊，释放标签标题宽度。
- 对标 macOS 端优化移动端（iOS）命令输出与工具结果展示：移除命令输出下方独立操作按钮行并改为长按菜单复制，统一代码块底色、圆角与等宽字体排版，对齐工具结果正文、分节标签、Markdown 结果与独立命令块的字号、行高、柔和灰阶与间距。

### Fixed

- 修复 macOS 升级后 Tailnet 网络后台服务因旧进程签名差异未能自动接回的问题。
- 修复移动端（iOS）远程终端页面的多项问题：消除顶部与底部重复安全区及背景色带断层，改用等宽单元格网格精确绘制终端内容以解决空格丢失、右侧提示符塌缩与光标错位，新增主屏触摸回滚、AltScreen 方向键滚动与回滚指示条，修复系统键盘与中文 IME 自动拉起及底部文字／按键 Dock 交互。
- 修复移动端（iOS）会话页动效与闪烁问题：消除发送与插入消息动画二次重放、双主控滚动竞争与多行输入收敛脱节并全面对标 macOS 会话页动效；修复思考项合并入工具组及打开过期缓存会话时的标题截断、高度跳动与旧缓存闪现。
- 修复移动端（iOS）会话列表在归档会话或工作区后的整树重建与闪烁问题，将状态提示改为非文档流浮层、增加归档短请求宽限延迟，并在 RPC 返回后立即按 Revision 单调更新本地快照。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。本版主要包含桌面端与移动端界面、动效及 Tailnet 后台服务升级衔接修复，无需更新远程执行服务；沿用协议 2.66 与 schema 17。

## [0.11.0] - 2026-12-01

[源码](https://github.com/senshinya/shioji/tree/v0.11.0) · [与上一正式版 v0.10.9 比较](https://github.com/senshinya/shioji/compare/v0.10.9...v0.11.0)

### Added

- 支持向已连接的远程设备开启交互式终端（覆盖直连 SSH 与 Tailnet 活跃路径并严格校验主机指纹）：
  - 桌面端（macOS）：基于内置 `libghostty-vt` 提供独立多 Tab 远程终端窗口，接入设备详情页、工具栏当前设备 Popover（自动进入当前远程工作目录）及左下角设备快捷面板三处入口；支持快捷键、内联查找、断线保留滚屏与一键重连、`OpenLink` 自动端口转发及进程安全回收。
  - 协议与执行服务（Protocol `2.66`）：新增 `terminal.pty.open` 认证流升级协议与 Worker 代理 PTY 双向二进制流（支持动态窗口尺寸同步、并发上限保护与断连自动回收）；连接新版执行服务优先走 Worker 代理 PTY，连接旧版执行服务时自动无缝回退到直连 SSH。
  - 移动端（iOS）：在设备详情页「运行环境」新增「远程终端」入口，内置纯 Go VT100／xterm-256color／TrueColor 终端模拟器；提供全屏顶栏沉浸画布与悬浮玻璃控件、原生系统输入法（支持中文拼音等组合输入）、可折叠快捷栏（黏滞 `Ctrl`/`Alt`、`Esc`/`Tab`/方向键）及可一键切换的 6 行完整 `Keys` 终端键盘。
- 桌面端与移动端流式 Markdown 富容器块（代码块、表格、数学／HTML／引用／分割线）新增柔和入场淡入，并在行内语法闭合阶段加入单调透明度保护，消除表格成形掉亮、末行裁切与尾部回闪。

### Changed

- 统一 macOS 后台执行服务至 `Shioji.app` 内置注册（`shioji --background-service`），合并桌面端与后台执行服务的「完全磁盘访问权限」授权为单一入口，并自动迁移旧版 `Shioji Runtime.app` 注册（无头远程 Mac 仍保留独立 Runtime 回退，Tailnet 网络服务保持原位以延续 Keychain 授权）。
- 优化 iOS 端会话滚动帧率与会话列表长按预览加载：启用普通列表行级布局复用、静态 Markdown 与闭合代码块分词 LRU 缓存、移动端工具时间线缓存，新增独立只读历史连接池与 24 条预览缓存，并共享进程级 Metal 管线以消除预览窗首次编译卡顿。

### Fixed

- 修复 Claude Code 顶层前台任务转后台（`task_updated`）及 `absorbed_mid_turn` 任务通知场景下终态结果帧丢失导致轮次卡在运行中、上下文用量未更新的问题。
- 修复桌面端与移动端流式输出、跨首屏高度交接以及工具／思考运行期间插话（含连续快速插话）的动画闪烁、双点闪现、落点漂移与单帧回弹问题。
- 修复工作区目录探测受 macOS TCC 弹窗或卡死挂载阻塞时长期占用分发锁、导致 `worker.prepare-drain` 卡死或升级等待循环 24 小时不退出的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版 Worker 代理远程 PTY 流、Claude Code 前台任务转后台及 `absorbed_mid_turn` 结算修复、目录探测超时防护及 macOS 后台服务统一注册需要更新所属设备的执行服务（旧版执行服务下远程终端会自动回退到直连 SSH）。本版升级协议至 2.66，数据库沿用 schema 17。

## [0.10.9] - 2026-12-01

[源码](https://github.com/senshinya/shioji/tree/v0.10.9) · [与上一正式版 v0.10.8 比较](https://github.com/senshinya/shioji/compare/v0.10.8...v0.10.9)

### Added

- Claude Code 接入 `TodoWrite` 与 `TaskCreate`／`TaskUpdate`／`TaskList`／`TaskGet` 任务清单投影，主会话与子 Agent 的任务进度统一展示在任务面板中（进行中优先显示 `activeForm`，支持重启恢复时的磁盘任务目录回填），并自动隐藏对话流中的重复任务工具行。
- iOS 端重构为多设备连接池架构并移除「当前设备」概念：多台设备可同时保持实时连接，超出上限按最近使用顺序休眠并保留后台会话目录轮询，打开会话、设备详情、待处理提醒、归档或定时任务时自动按需连接；本机偏好改为全局持久化，并在「设置 → 连接」新增可配置的「同时连接设备上限」（默认 5 台，支持 1–20 范围及设置搜索）。
- 桌面端与移动端的思考摘要（含独立思考摘要、工具组时间线内思考摘要、子 Agent 详情及移动端导入预览）统一改为原生 Markdown 渲染，同时保留流式逐字揭露、减弱动态效果、搜索高亮、尾部空行抑制与原地合并过渡。

### Changed

- iOS 端会话归档／恢复改为系统原生 Alert 弹窗确认，并对齐 macOS 工具组间距、标题文案（移除已结束工具组头的「已完成／调用结束」文案）与首行基线图标对齐。
- 优化桌面端与移动端流式正文（含桌面端流式思考摘要）跟底滚动：列表可滚动时移除高度裁剪、改由临界阻尼弹簧单一主导垂直跟底，未溢出首屏时使用速度连续阻尼弹簧并在跨过首屏底部时平滑交接，消除行间刹停感、底行裁切与跳变。
- 加固 Antigravity 额度查询：自动轮询间隔由 3 分钟调整为 10 分钟、查询时禁用 `agy` 自动更新，并在识别到账号停用／服务条款限制或认证失效后暂停自动轮询（保留手动重试）。

### Fixed

- 修复 Claude Code 后台任务与子代理完成后无合成回放帧时主会话未自动拉起续跑轮次的问题，并同步确保续跑轮次中的插入消息、停止与上下文用量统计正常工作。
- 修复远程工作区新建会话卡在「正在核对当前分支」的问题：为 `git.status` 分配独立只读通道与独立超时预算、改用 `--untracked-files=normal` 避免大未追踪目录扫描阻塞，且未显式切换分支或 worktree 时不阻塞新建会话发送。
- 修复桌面端工具运行期间插入消息与停止回复的底栏交接动效与状态同步问题：平滑衔接工具运行状态与回复信息行（折叠态点击停止先原地确认再展开），消除交接回弹与中途终态重建，并修复多设备切换后侧边栏停止状态退化与远端插入动画时长不一致问题。
- 修复桌面端展开与折叠侧栏时正文重排闪烁、用户消息气泡右缘裁切、离屏重排高度滞后以及回到最新胶囊重影问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版 Claude Code `TodoWrite`／`Task*` 任务清单投影与后台子代理自动续跑修复、Antigravity 额度查询加固及远程 `git.status` 扫描优化需要更新所属设备的执行服务。本版沿用协议 2.65，数据库沿用 schema 17。

## [0.10.8] - 2026-11-30

[源码](https://github.com/senshinya/shioji/tree/v0.10.8) · [与上一正式版 v0.10.7 比较](https://github.com/senshinya/shioji/compare/v0.10.7...v0.10.8)

### Added

- 全面优化桌面端与移动端全量工具调用标题呈现（覆盖 Claude Code、Codex 与 Antigravity）：引入双层灰阶层级（弱灰动词 + 提亮目标与代码/路径/命令等宽字体）、同组同名文件目录消歧，以及 Claude Code `Bash` 描述优先展示并在展开区、Tooltip 与「复制命令」保留真实原命令；统一静默单行默认「已完成」状态（保留工具组收尾回执与进行中／非零退出码／失败等状态），并在 iOS 窄屏自动省略次要元信息。
- Codex `commandExecution` 接入 `commandActions` 结构化动作识别，将纯读文件、代码搜索与列目录命令呈现为「读取」「搜索」「列出文件」及对应语义图标，同时保留原始 shell 命令供悬停查看与右键／长按复制。
- 补齐 Claude Code `ToolSearch`、`Monitor`、`EnterPlanMode`、`ExitPlanMode` 的展示图标分类。

### Fixed

- Claude Code 支持发现本机 `~/.claude/skills` 用户级 Skill，安全支持目录内软链（含 `~/.agents/skills`）并校验路径边界，同时修复多行 YAML frontmatter 描述与动态命令检测误报（如 `Sheet1!` 与普通代码块中的 `!`）。
- 修复桌面端设备存储页清理按钮宽度过宽、文字居中与右侧分割线对齐问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版 Codex `commandActions` 结构化识别、Claude Code 扩展图标分类及本机 Skill 发现与校验修复需要更新所属设备的执行服务。本版沿用协议 2.65，数据库沿用 schema 17。

## [0.10.7] - 2026-11-30

[源码](https://github.com/senshinya/shioji/tree/v0.10.7) · [与上一正式版 v0.10.6 比较](https://github.com/senshinya/shioji/compare/v0.10.6...v0.10.7)

### Added

- Claude Code 支持后台任务与子 Agent 完成后的独立自动续跑轮次：在无活跃轮次时自动建立轻量续跑轮次并隐藏原始任务通知 XML 气泡，完整支持上下文统计、中途停止与引导、历史按轮分页与分叉边界，桌面端与移动端呈现保持一致。
- 新增等距立方体工具组标题图标，并基于真实曲线几何边界重新校准桌面端与移动端全部工具调用图标的光学比例与线宽。

### Changed

- 全面优化桌面端欢迎流程、添加设备、设置面板与设备页交互：设置面板左侧重构为外观、对话、通知、快捷键、关于五类并支持中英文同义词搜索、通知总开关联动禁用、快捷键冲突自动互换与系统权限前置；统一表单字段级校验与结构化错误横幅，支持 Tailnet 一键添加 macOS 节点、连接路径显式操作、新建工作区留页确认横幅以及仅在本机显示缓存清理入口。
- 全面优化移动端（iOS / iPadOS）交互体验与窄屏适配：审批表单校验提示与操作栏固定在滚动区外底部避免长表单裁切；优化待发队列滚动、断线与连接错误中文转译及敏感信息脱敏、未就绪输入栏直达配置；设置首页新增独立「本机缓存」入口、通知联动与硬件键盘快捷键冲突自动互换；补充 API Agent 凭据轮换、MCP／Skills 搜索与窄屏环境变量堆叠卡片、Hooks 一键「信任全部」及定时任务时间预设选择器。
- 调整桌面端左侧快捷栏与额度面板布局，统一设备详情各标签页顶部间距，并将左侧栏 Tailnet 图标更换为 Tailscale 标志。

### Fixed

- 过滤 Codex 内置浏览器控制指令 `::browser-complete{title="..."}`（覆盖实时流式输出、子 Agent 工作流、会话导入及已落盘历史记录），避免原始指令泄漏到会话正文、命中历史搜索或割裂相邻工具调用组。
- 修复 Antigravity 可执行文件换版后沿用旧登录态的问题，在版本变更后自动重新核验登录状态。
- 修正远程设备离线时的状态与连接反馈展示，并修复移动端工具记录行的边距调用问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版 Claude Code 后台任务自动续跑、Codex 浏览器控制指令过滤及 Antigravity 换版登录态核验需要更新所属设备的执行服务。本版沿用协议 2.65，数据库沿用 schema 17。

## [0.10.6] - 2026-11-30

[源码](https://github.com/senshinya/shioji/tree/v0.10.6) · [与上一正式版 v0.10.5 比较](https://github.com/senshinya/shioji/compare/v0.10.5...v0.10.6)

### Added

- 扩展会话工具调用图标分类（文件读写、搜索、网页、MCP、图片、等待、子 Agent、审查、Skill、任务、上下文压缩、Goal、权限与 Git 等），并统一桌面端与移动端会话图标的光学尺寸与描边粗细；思考摘要统一使用大脑图标，通用工具默认使用扳手图标。
- 自动上下文压缩（前置、中间或尾随）自动归入相邻工具调用组且不计入调用次数（独立或手动 `/compact` 保持独立），并在工具组内保持单一进度与计时归属。

### Changed

- 桌面端展开底部或偏下工具调用组改为「运行中贴底 + 其余限幅露出」：运行中工具组在贴底态展开保持底部跟随并从尾部露出最新调用与状态；已完成或已上滚的工具组在 160ms 内同步滑移露出（长组自动限幅停在顶栏安全区，下方空间充足时标题静止，手动滚动立即打断），收起时严格保持标题原位。
- 优化桌面端与移动端长／超长工具调用组的展开折叠性能：列表引擎按行缓存已测量高度并按可见预算虚拟化展开，移动端工具组扁平化为虚拟列表行，消除数百条调用展开时的掉帧与末尾死帧。

### Fixed

- 统一 Claude Code、Antigravity 与 Codex 的单轮 Token 用量统计口径：总输入包含未缓存输入、缓存读取与缓存写入，缓存读取作为输入子集展示，缺失字段保持未知而不伪造零值。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版单轮 Token 用量口径统一、扩展工具图标分类及历史窗口中的自动压缩工具分组需要更新所属设备的执行服务。本版沿用协议 2.65，数据库沿用 schema 17。

## [0.10.5] - 2026-11-26

[源码](https://github.com/senshinya/shioji/tree/v0.10.5) · [与上一正式版 v0.10.4 比较](https://github.com/senshinya/shioji/compare/v0.10.4...v0.10.5)

### Added

- 左边栏底部快捷栏新增「额度」上拉面板，可选择任意已连接设备上的 Codex 订阅账号、Antigravity 系统默认 Profile 与 DeepSeek 余额进行展示（选择配置仅保存在本机，不同步到其他设备）。支持顶部横向标签切换、按接口实际返回字段动态展示、实时推送/定时刷新以及失败指数退避与缓存保留。

### Changed

- 桌面端与移动端在工具调用开始时，自动将同轮紧邻的上方思考摘要并入工具组，并以平滑原地变形过渡显示。
- Claude Code 的多问题提问改为左右切换分页面板，支持多选复选与自定义回答，全部作答后统一提交。

### Fixed

- 修复桌面端提问卡片单选与复选指示器和首行文字的垂直对齐，以及空实时思考摘要基线偏下裁切的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版额度查询、实时推送与 Claude Code 多问题更新需要更新所属设备的执行服务。本版使用协议 2.65，数据库沿用 schema 17。

## [0.10.4] - 2026-11-26

[源码](https://github.com/senshinya/shioji/tree/v0.10.4) · [与上一正式版 v0.10.3 比较](https://github.com/senshinya/shioji/compare/v0.10.3...v0.10.4)

### Added

- Claude 和 Codex 的独立 Profile 可以在「模型」页按模型手工设置推理档位或恢复自动。自动优先读取网关声明，缺少声明时使用 Claude SDK 或 Codex app-server 报告的档位。

### Fixed

- 修复 Claude Code 消息块解码和轮次结算，并让中断后的操作继续使用原会话。
- 修复 Codex 空闲会话恢复能力未报告的问题。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版 Profile 设置和会话恢复修复需要更新所属设备的执行服务。本版使用协议 2.64，数据库沿用 schema 17。

## [0.10.3] - 2026-11-26

[源码](https://github.com/senshinya/shioji/tree/v0.10.3) · [与上一正式版 v0.10.2 比较](https://github.com/senshinya/shioji/compare/v0.10.2...v0.10.3)

### Added

- 自定义 Anthropic API Profile 根据 Claude Code 运行环境提供只读、默认权限、自动批准和 YOLO 等可用选项，并为支持的模型提供思考力度与 Fast Mode。

### Fixed

- 修复 Claude Code 流式正文、思考摘要和工具调用的显示，避免同条回复中的内容块相互覆盖。
- 修复长会话分页时相邻工具组串组的问题，并兼容旧版 Claude Code 和 Antigravity 历史中的思考摘要。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。Claude Code 运行和会话历史修复需要更新所属设备的执行服务。本版沿用协议 2.63 和数据库 schema 17。

## [0.10.2] - 2026-11-26

[源码](https://github.com/senshinya/shioji/tree/v0.10.2) · [与上一正式版 v0.10.1 比较](https://github.com/senshinya/shioji/compare/v0.10.1...v0.10.2)

### Changed

- 自定义 API Profile 提供 Codex、DeepSeek、Antigravity 和 Anthropic 图标，默认使用 Codex。已有 Profile 的图标继续显示。
- 自定义 Responses API 和 Anthropic API 支持任意主机上的 HTTP 和 HTTPS 地址，包括公网 IPv4、IPv6、局域网和本机地址。获取模型和连接 API 使用同一地址规则。

GitHub Release 分发适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用本版自定义 API 配置需要同步更新所属设备的执行服务。本版沿用协议 2.63 和数据库 schema 17。

## [0.10.1] - 2026-11-26

[源码](https://github.com/senshinya/shioji/tree/v0.10.1) · [与上一正式版 v0.10.0 比较](https://github.com/senshinya/shioji/compare/v0.10.0...v0.10.1)

### Added

- 可以在工作区预览、只读导入 Antigravity（AGY）历史会话。导入保留消息、思考摘要和工具记录，原会话可以继续在 AGY 中使用。
- Codex 在生成回复时实时显示思考摘要。内嵌 WAV 和 MP3 工具结果可通过系统预览打开。

### Changed

- 自定义 Anthropic API Profile 在所属执行设备上通过官方 Claude Agent SDK 运行 Claude Code。会话可展示子 Agent 结果、文件差异、MCP 结构化结果和上下文压缩状态。
- AGY 命令复用普通工具行的布局和折叠交互，并更新现有任务清单与后台任务面板。单文件差异的文件名直接显示在工具标题中，MCP 原始数据可按需展开。

### Fixed

- DeepSeek 支持为兼容模型选择思考模式。macOS 设备工具栏的状态保持单行显示。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。AGY 历史导入及运行时改进需要更新所属设备的执行服务。本版沿用协议 2.63 和数据库 schema 17。

## [0.10.0] - 2026-11-25

[源码](https://github.com/senshinya/shioji/tree/v0.10.0) · [与上一正式版 v0.9.1 比较](https://github.com/senshinya/shioji/compare/v0.9.1...v0.10.0)

### Added

- 设备 Profile 支持自定义 Responses API 和 Anthropic API。执行设备可查询模型列表，也可以使用手填的模型 ID。缺少兼容运行环境时，选择「安装并连接」即可安装对应的 Codex 或 Claude Code。
- 自定义 Profile 可以从内置单色图标中选择，包括 Claude 图标，也可以使用 PNG、JPEG 或 WebP 图片。iPhone 和 iPad 客户端也可管理这些 Profile。

### Changed

- 新增 Profile 通过下拉菜单选择 Agent，并将接入配置放在同一张表单中。

### Fixed

- 修复长命令的悬浮提示超出 macOS 窗口的问题。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用自定义 Profile 需要更新所属设备的执行服务。本版执行服务使用协议 2.63，数据库沿用 schema 17。

## [0.9.1] - 2026-11-25

[源码](https://github.com/senshinya/shioji/tree/v0.9.1) · [与上一正式版 v0.9.0 比较](https://github.com/senshinya/shioji/compare/v0.9.0...v0.9.1)

### Changed

- macOS 设备页将「重新检测」「新增 Profile」和「新建工作区」统一放在标签栏右侧。Profile 空态说明首次配置的用途，并分别显示离线、加载和读取失败状态。

### Fixed

- 所属设备的执行服务升级后会将旧 Agent 登录配置自动导入为「系统」Profile。每个原 Agent ID 只导入一次，已有登录和历史会话沿用原 ID。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。系统 Profile 的自动导入需要更新所属设备的执行服务。本版执行服务沿用协议 2.62 和 schema 17。

## [0.9.0] - 2026-11-25

[源码](https://github.com/senshinya/shioji/tree/v0.9.0) · [与上一正式版 v0.8.4 比较](https://github.com/senshinya/shioji/compare/v0.8.4...v0.9.0)

### Added

- 新增独立的 deepseek Agent。创建 Profile 只需填写 DeepSeek API Key，模型列表来自 DeepSeek，回复使用 Responses API。执行设备需要可用的 Codex app-server。
- 同一设备可以为 Codex 或 Antigravity 保存多套独立登录配置。新会话可以选择 Profile，已有会话保留原有运行环境和历史。

### Changed

- 设备的 Profile 页只显示已保存的配置。新增页内选择 Agent，切换 Agent 时清空已填写内容。
- Antigravity 配置页显示订阅层级。对话底部显示已报告的用量或地区限制，符合条件的会话可以重试，保留输入框草稿。
- 思考摘要在流式输出时逐步展开，并在回复完成后收起。iPhone 和 iPad 恢复了页签滑动切换和紧凑工具组。

### Fixed

- 修复快速流式输出时对话底部跟随中断，并修正启用「减少动态效果」时状态提示短暂闪现的问题。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用 DeepSeek 和设备级 Profile 需要更新所属设备的执行服务。本版执行服务使用协议 2.62，数据库沿用 schema 17。

## [0.8.4] - 2026-11-24

[源码](https://github.com/senshinya/shioji/tree/v0.8.4) · [与上一正式版 v0.8.3 比较](https://github.com/senshinya/shioji/compare/v0.8.3...v0.8.4)

### Fixed

- 改善 macOS、iPhone 和 iPad 上消息发送、工具结果展开与折叠的动画，减少滚动跳动。修正「正在思考」状态点和文字的对齐。
- 修复 macOS 会话分叉后滚到错误位置、外观主题卡片边框错位，以及在更改侧栏定位评论时的滚动动画问题。
- 修复会话在启动目录克隆仓库后无法确认当前 Git 分支的问题。
- Codex 账号工作区路由暂时不可用时，会话仍可启动。登录过期时仍会提示重新登录。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。Git 分支确认与 Codex 启动修复需要更新所属设备的执行服务。本版执行服务沿用协议 2.61 和 schema 17。

## [0.8.3] - 2026-11-24

[源码](https://github.com/senshinya/shioji/tree/v0.8.3) · [与上一正式版 v0.8.2 比较](https://github.com/senshinya/shioji/compare/v0.8.2...v0.8.3)

### Changed

- Antigravity 的 Skill 目录支持项目内的 `.gemini/skills`，并能读取设备用户通过原生配置或目录链接引用的 `~/.agents/skills`。
- 对话会在整理思考摘要前显示「正在思考」。工具调用之后的摘要归入同组，工具调用之前的摘要保留在原位置。iPhone 和 iPad 在展开单项工具后显示执行结果。

### Fixed

- 修复 Antigravity 重开会话后丢失已登录状态和额度展示的问题，并修正介入当前轮的发送回执和停止状态。
- 改善 macOS 待处理会话的切换、表单校验和键盘操作，以及窄窗中的并排会话导航和分支选择。
- 改善 iPhone 和 iPad 的历史滚动及工具展开。输入框有草稿时仍可停止当前回复，归档会话可从对话页恢复。狭窄布局下已选 Agent 页签保持可见，表单按字段约束校验。
- 修复部分 Mermaid 图表的 SVG 颜色渲染。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。Antigravity 执行及 Skill 目录修复需要更新所属设备的执行服务。本版执行服务使用协议 2.61，数据库沿用 schema 17。

## [0.8.2] - 2026-11-24

[源码](https://github.com/senshinya/shioji/tree/v0.8.2) · [与上一正式版 v0.7.13 比较](https://github.com/senshinya/shioji/compare/v0.7.13...v0.8.2)

### Added

- 本版正式支持 Antigravity CLI（`agy`）。设备上的 Antigravity 可配置账号、模型、权限、MCP 和 Hook。会话支持停止、立即发送、分叉、上下文压缩、文件和 Skill 引用、审批、提问、Goal 和定时任务，并可预览会话产物。
- Antigravity 支持在会话运行期间切换 YOLO。自动通过的审批显示为对应工具的执行记录，后续状态和输出更新同一条记录。

### Changed

- macOS、iPhone 和 iPad 的工具组按顺序直接显示完整思考摘要，保留段落内换行并去掉末尾空行。组标题按工具调用计数。
- 运行中的会话可以确认已在外部切换到的当前 Git 分支。首次发送时会显示执行环境准备和 worktree 创建进度。

### Fixed

- 改进 macOS 和移动端的 Agent 配置页、会话状态扫光以及移动端新消息和工具结果的展开动画。
- 修复首次检出分支、执行服务升级后的旧后台注册，以及登录 Shell PATH 恢复的问题。SSH 升级后的执行服务由 Shioji Runtime 接管。
- 修复 Antigravity 授权状态清理和用量明细展示。macOS 的设备列表和模型按钮使用随系统主题着色的 Antigravity 图标。

GitHub Release 提供适用于 Apple Silicon 的 macOS 安装包。已安装支持自动更新的正式版可在 Shioji 菜单或「设置 → 关于」检查更新。使用 Antigravity 需要在所属执行设备安装并授权 `agy`，并更新该设备的执行服务。执行服务使用协议 2.60 和 schema 17。

## [0.8.1] - 2026-11-23

[源码](https://github.com/senshinya/shioji/tree/v0.8.1) · [与 v0.8.0 Beta 比较](https://github.com/senshinya/shioji/compare/v0.8.0...v0.8.1)

### Fixed

- macOS 的设备 Agent 列表和输入框模型按钮显示 Antigravity 官方单色图标，随浅色和深色主题着色。

更新 Mac App 和 Antigravity 所属设备的执行服务后可看到新图标。执行服务沿用协议 2.60 和 schema 17。

## [0.8.0] - 2026-11-23

[源码](https://github.com/senshinya/shioji/tree/v0.8.0) · [与 v0.7.13 比较](https://github.com/senshinya/shioji/compare/v0.7.13...v0.8.0)

### Added

- 设备可以选用 Antigravity CLI（`agy`）。Shioji 在执行设备上探测已安装的 CLI，并在设备设置中提供账号授权、模型、权限、MCP 和 Hook 配置。
- Antigravity 会话支持停止、立即发送（Steer）、分叉、上下文压缩、文件和 Skill 引用、审批和提问。Goal 由执行服务管理，支持查看、暂停、恢复和清除目标。
- 显示 Antigravity 提供的用量限制信息，并支持在执行设备上安排 Antigravity 定时任务。

### Changed

- 可以在会话运行期间确认已在外部切换到的当前 Git 分支。实际检出其他分支仍须等待共享目录空闲。
- 首次发送时显示会话准备和 worktree 创建进度。

### Fixed

- 修复创建会话时的 Git 检出问题，并改由 Shioji Runtime 接管 SSH 设备升级后的执行服务。
- 统一 macOS 侧栏的左右间距。

本版为 macOS Beta。使用 Antigravity 需要在所属设备安装并授权 `agy`，并将执行服务更新至本版。执行服务使用协议 2.60，数据库沿用 schema 17。

## [0.7.13] - 2026-11-23

[源码](https://github.com/senshinya/shioji/tree/v0.7.13) · [与 v0.7.12 比较](https://github.com/senshinya/shioji/compare/v0.7.12...v0.7.13)

### Fixed

- 修复 Codex 的 MCP 服务启动失败时，Shioji 执行服务误将通知解析为轮次错误，导致新会话发送后立即结束的问题。
- iOS 在会话标题下留出间距，并在折叠工具组或工具结果时保留阅读位置。

会话执行修复需要更新所属设备的执行服务。协议沿用 2.58，数据库继续使用 schema 17。

## [0.7.12] - 2026-11-23

[源码](https://github.com/senshinya/shioji/tree/v0.7.12) · [与 v0.7.11 比较](https://github.com/senshinya/shioji/compare/v0.7.11...v0.7.12)

### Added

- iOS 支持在照片选择器中一次选中多张图片，并在定时任务页查看已连接设备上的任务。

### Fixed

- macOS 对话中的工具组标题显示「已完成」或「调用结束」。单项工具的结果在展开后查看。
- macOS 设备详情分别显示 Tailnet 对端延迟和连接路径，断开时保留可用的历史延迟读数。
- iOS 改善首次发送、普通发送和介入当前轮的动画与状态交接，纯工具回复显示底部操作行。

更新 Mac App 即可获得本版桌面改动。执行服务沿用协议 2.58 和 schema 17。

## [0.7.11] - 2026-11-22

[源码](https://github.com/senshinya/shioji/tree/v0.7.11) · [与 v0.7.10 比较](https://github.com/senshinya/shioji/compare/v0.7.10...v0.7.11)

### Fixed

- macOS 统一对话中工具、Agent 和状态行的图标与文字尺寸，改善介入当前轮时的消息插入与滚动，并保持原工具组的展开状态。
- iOS 的发送消息与介入当前轮动画从输入框开始。正在发送、准备环境和进行中沿用对话末尾的同一状态行，避免切换时闪烁或跳动。
- iOS 定时任务由详情页独立加载，待发队列使用原生操作菜单。
- 本机执行服务断开后按需启动并重新连接。执行服务重启后尝试恢复中断的轮次与仍可接续的对话。

执行服务沿用协议 2.58 和 schema 17。设备需更新执行服务才能获得重启恢复修复。

## [0.7.10] - 2026-11-22

[源码](https://github.com/senshinya/shioji/tree/v0.7.10) · [与 v0.7.9 比较](https://github.com/senshinya/shioji/compare/v0.7.9...v0.7.10)

### Added

- 会话在 Codex 用量受限时显示所属设备和账号对应的提示，并在已知时显示恢复时间。
- 新增原生 iPhone 和 iPad 客户端，使用同一执行设备上的工作区、会话和授权。GitHub Release 提供 macOS 安装包。

### Fixed

- 改善发送消息、介入当前轮和长会话的底部跟随。在 iOS 上，进行中的会话等最新历史就绪后从底部显示，折叠最新工具组时滚动与内容高度同步。
- iOS 的回复增长、完成栏、历史编辑和分叉过渡沿用当前会话的阅读位置。

执行服务使用协议 2.58，数据库继续使用 schema 17。移动端的 Agent 设置和部分 Git 变更确认需要所属设备运行新版执行服务。

## [0.7.9] - 2026-11-22

[源码](https://github.com/senshinya/shioji/tree/v0.7.9) · [与 v0.7.8 比较](https://github.com/senshinya/shioji/compare/v0.7.8...v0.7.9)

### Added

- 图片预览支持旋转和独立缩放，保留 App 的全局缩放设置。

### Changed

- Mac 会话只保留一份可编辑的普通草稿。发送被明确拒绝时，空输入框恢复原文、附件和行内引用，已有内容时保留当前草稿。发送结果未知时继续核对回执，禁止自动重发。升级时，无法恢复到空输入框的旧备用草稿继续保存在本机状态文件中。

### Fixed

- 同一设备的执行服务经另一客户端成功更新后，已核实的成功记录会替换过时的拒绝提示。

## [0.7.8] - 2026-11-22

[源码](https://github.com/senshinya/shioji/tree/v0.7.8) · [与 v0.7.7 比较](https://github.com/senshinya/shioji/compare/v0.7.7...v0.7.8)

### Added

- 支持在对话里直接回答 Codex 的异步提问。Agent 可以继续执行，输入框仍可使用。

### Changed

- 加快长会话的首次加载和历史分页，减少读取子 Agent 和后台任务列表所需的历史数据。
- 在会话里区分设备连接、重连和 Agent 检查进度，发送、停止和 Git 操作的提示会随结果更新，并提供对应的重试或核对入口。
- 开启设备的「保持唤醒」后，接通电源时的 macOS 也会保持唤醒，屏幕仍可熄灭。

### Fixed

- 多个会话同时运行时，新会话的首条消息更早获得执行服务回执，准备环境期间其他会话仍可接收补充消息。减少等待超时后进入「提交结果待核对」的情况。
- 在回复中插入补充消息时，保留插入前回复的底栏和用时，已显示的工具输出保持原位。

## [0.7.7] - 2026-11-21

[源码](https://github.com/senshinya/shioji/tree/v0.7.7) · [与 v0.7.6 比较](https://github.com/senshinya/shioji/compare/v0.7.6...v0.7.7)

### Changed

- 长会话向上滚动时更早预取上一页历史，执行服务加快历史分页读取。
- 全局搜索支持用方向键选择结果、按回车打开会话。设置搜索会滚动到对应设置项，保存失败会在设置窗口内提示。
- 窗口宽度足够时，左侧会话列表、对话和更改侧栏可并排显示。新 Goal 到达时平滑展开目标栏。
- 进行中和已结束的工具组沿展开的时间线反向折叠，明细和箭头同步收起。

### Fixed

- Agent 版本探测短暂超时时保留上次确认可用的模型目录，后续仍可识别实际安装变化。
- 保留失败的更改比较供重试；不可用的端口转发可从列表直接重试。
- 所有工作区已归档时，首页提供查看归档和创建工作区入口。没有待处理会话时，快捷键显示提示并保留当前页面。

## [0.7.6] - 2026-11-20

[源码](https://github.com/senshinya/shioji/tree/v0.7.6) · [与 v0.7.5 比较](https://github.com/senshinya/shioji/compare/v0.7.5...v0.7.6)

### Changed

- 输入框的 Skill 菜单在同一次打开期间复用设备目录，继续输入时即时筛选；重新打开或更换首页执行目录后重新读取，发送前仍核验引用。
- 合并 Git 分支、提交和脏目录状态的读取，减少设备端分支核对所需的进程调用。

### Fixed

- 修复长会话的后台回复核对扫描全部消息并占用执行写入锁，导致发送、设备状态读取和分支核对长时间等待的问题。会话详情改用独立的已提交快照，状态与目录核对不再读取无关的历史内容。
- Agent 状态轮询不再重复探测安装；安装信息随运行环境刷新更新，启动时避免重复探测。
- 已有会话的模型和运行配置跟随所属 worker 的最新记录，同时保留本客户端明确选择的草稿，避免重新发送过时的配置。
- 恢复设备、归档和定时任务等独立页面的顶栏上边距。

## [0.7.5] - 2026-11-20

[源码](https://github.com/senshinya/shioji/tree/v0.7.5) · [与 v0.7.4 比较](https://github.com/senshinya/shioji/compare/v0.7.4...v0.7.5)

### Changed

- 区分进行中和已结束的工具组。进行中状态行的扫光覆盖整行，两个状态都显示未成功的项数。
- 主窗口各页面的顶栏与左侧栏外框上沿对齐，统一留出 8 DIP。

### Fixed

- 工具组展开和折叠时平滑衔接，首条工具调用出现时保持当前阅读位置。展开进行中的工具组时，末条命令下方不再显示多余的连接线。
- 清除 Goal 时平滑收起目标栏，待发送队列和输入框随布局移动。

## [0.7.4] - 2026-11-20

[源码](https://github.com/senshinya/shioji/tree/v0.7.4) · [与 v0.7.3 比较](https://github.com/senshinya/shioji/compare/v0.7.3...v0.7.4)

### Changed

- 将 Goal 状态放在待发送队列上方，队列与输入框保持相接。Agent 提问和提交核对提示出现在目标行上方。
- 在会话及子 Agent 详情中就地显示授权和回答结果，并改进折叠工具组的摘要与对齐。
- 加快 Codex 历史导入的会话查找。支持索引的 Codex 优先查索引，也可补查未索引的旧记录。

### Fixed

- 修复导入的 Codex 会话末轮中断后无法接续的问题。发送前核对独立副本的历史，来源变化时可重新核对。
- 修复存储统计阻塞执行服务升级、跨客户端修复后仍显示旧升级失败，以及正常重连导致设备连接路径反复切换的问题。
- Goal 即将自动续跑时不再发送完成通知。设备页和设置页恢复窗口拖动，批量删除归档时可在页面内查看进度。

## [0.7.3] - 2026-11-20

[源码](https://github.com/senshinya/shioji/tree/v0.7.3) · [与 v0.7.2 比较](https://github.com/senshinya/shioji/compare/v0.7.2...v0.7.3)

### Fixed

- 本机和远程执行服务短暂断线后，从上次收到的事件继续同步。消息和入队结果按原提交核对，保留未接纳的草稿。迟到回执保留原消息行、阅读位置和发送动画进度。
- 停止时撤销还未交给 Agent 的消息，并保留暂停的队列草稿。同一设备中，其他会话仍可发送、审批和停止。
- 修复部分远程执行服务更新失败后的恢复流程。空闲升级会等待仍在活动且需要审批的后台子任务。
- 修复长错误影响 Codex 运行、审批写入失败后卡在「提交中」、输入框右侧文字裁切，以及上下文压缩时对话顺序跳动的问题。

## [0.7.2] - 2026-11-20

[源码](https://github.com/senshinya/shioji/tree/v0.7.2) · [与 v0.7.1 比较](https://github.com/senshinya/shioji/compare/v0.7.1...v0.7.2)

### Added

- 对话中显示「目标自动续跑」标记，便于辨认每次自动继续的位置。

### Changed

- `/goal` 在输入框和已发送消息中显示为行内命令标签。调整目标栏的暂停、恢复和清除按钮布局。

### Fixed

- Goal 自动续跑各计为一轮。打开长 Goal 会话时，默认先加载最近 20 轮。远程会话的历史分页需要同时更新所属设备的执行服务。
- 修复加载会话时停止按钮的圆角，以及对话末尾的上下文压缩提示与输入区间距过小的问题。

## [0.7.1] - 2026-11-19

[源码](https://github.com/senshinya/shioji/tree/v0.7.1) · [与 v0.7.0 比较](https://github.com/senshinya/shioji/compare/v0.7.0...v0.7.1)

### Fixed

- 在支持 Goals 的设备上，输入 `/` 可在原生命令菜单中选择「设置目标」，也可输入 `/go` 筛选。选中后补全 `/goal ` 并保留输入焦点，写完目标后即可发送。

## [0.7.0] - 2026-11-19

[源码](https://github.com/senshinya/shioji/tree/v0.7.0) · [与 v0.6.3 比较](https://github.com/senshinya/shioji/compare/v0.6.3...v0.7.0)

### Added

- 新增 Codex Goal 模式。输入 `/goal 目标内容` 后，目标和耗时固定显示在输入框上方。将指针移到摘要可读全文，移到目标行可暂停或清除，暂停时「恢复」常驻。需要所属设备的执行服务协议 2.51，以及支持且启用了 Goals 的 Codex 运行环境。
- 「显示」菜单新增界面缩放快捷键。用 `⌘+` 放大、`⌘-` 缩小，`⌘0` 恢复默认大小。

### Fixed

- 折叠对话中的长工具结果时，滚动位置会收回到实际内容范围。

## [0.6.3] - 2026-11-19

[源码](https://github.com/senshinya/shioji/tree/v0.6.3) · [与 v0.6.2 比较](https://github.com/senshinya/shioji/compare/v0.6.2...v0.6.3)

### Changed

- 统一定时任务的侧栏入口样式，并对齐编辑器的标题、字段与底部操作。
- 归档或恢复会话时立即显示过渡动画，等待执行服务回执期间保留操作反馈。
- 编辑已排队的消息时，保存按钮显示对勾。

### Fixed

- 等待设备回执时，队列、会话操作和设置控件保留当前反馈，避免短暂跳回旧状态。消息提交失败时可继续编辑草稿。
- 远程执行服务上传因短暂断线中断后，可在重连后从已收到的进度继续，并显示上传、重连和校验状态。

## [0.6.2] - 2026-11-19

[源码](https://github.com/senshinya/shioji/tree/v0.6.2) · [与 v0.6.1 比较](https://github.com/senshinya/shioji/compare/v0.6.1...v0.6.2)

### Changed

- 定时任务编辑器重新组织工作区、运行频率和任务指令，显示接下来的运行时间，并提供分支、模型及权限选择。
- 排队的消息在点击发送后立即以动画移入队列，随后用执行服务的回执确认状态。

### Fixed

- 本机设备行也显示连接状态点。
- 删除归档会话或工作区时，删除回执更新所属设备的归档列表。
- Git 分支或提交读取暂时失败时，分支监控避免误报会话的 Git 上下文已改变。
- 登录 shell 的环境探测短暂失败时，Codex 保留最近成功读取的环境，避免已安装的 CLI 暂时无法识别。

## [0.6.1] - 2026-11-18

[源码](https://github.com/senshinya/shioji/tree/v0.6.1) · [与 v0.6.0 比较](https://github.com/senshinya/shioji/compare/v0.6.0...v0.6.1)

### Changed

- 归档保留期按设备设置。归档页直接定位到各设备的选项，离线时显示上次确认的保留期和待同步的改动。
- 定时任务页集中列出需要更新执行服务的设备，并提供进入设备设置的入口。其他设备的任务仍可查看。

### Fixed

- 修复从 schema 15 更新到 schema 16 的执行服务迁移。设备页通过「备份并迁移」接纳操作，等待当前工作结束后迁移数据库并保留原库备份。重连后可继续核对同一笔更新。
- 修复本机设备图左侧多出的圆点。连接端点随连接线路显示，适用于全部五种设备造型。

## [0.6.0] - 2026-11-18

[源码](https://github.com/senshinya/shioji/tree/v0.6.0) · [与 v0.5.0 比较](https://github.com/senshinya/shioji/compare/v0.5.0...v0.6.0)

### Added

- 侧栏新增「定时任务」。可在所属设备上设定单次、每日、每周或固定间隔运行，也可立即运行并查看记录。定时任务需要所属设备的 worker 协议 2.50，执行服务数据格式升级到 schema 16。

### Changed

- 从侧栏会话菜单进入独立 Hooks 页面，按该会话实际使用的目录查看。窄窗口优先显示搜索和事件名，详情保留完整命令和来源。批量审核时，「信任所选」更易辨认，勾选与取消时底部按钮位置固定。
- 升级原生界面运行库，改善原位文本编辑菜单、附着浮层定位，以及只读差异中含不同换行格式的文本选区。
- 正式版移除可执行文件中的调试符号，缩小 DMG、自动更新包及安装体积。

### Fixed

- 停止回复时立即反馈操作，避免等待执行服务回执期间界面闪回运行状态。
- 修复归档清理与手动删除并发时，已删除的记录仍可能报错的问题。窄窗口下归档列表与返回会话的入口更容易触达。
- 修复调整窗口大小时输入框文字偏移，校正侧栏图标和目录选择控件的对齐。

## [0.5.0] - 2026-11-18

[源码](https://github.com/senshinya/shioji/tree/v0.5.0) · [与 v0.4.0 比较](https://github.com/senshinya/shioji/compare/v0.4.0...v0.5.0)

### Added

- Hooks 的「待审核」页可集中查看命令、来源和匹配条件，并一次信任所选或本页全部可审批的定义版本。批量信任需要所属设备的 worker 协议 2.49，旧 worker 仍可逐项审批。
- 审查侧栏可用 Tab 聚焦标签，再用 Shift+F10 合并、拆分或移动标签组。操作后保留标签焦点、正在查看的文件和会话草稿。

### Changed

- 统一操作菜单、配置字段、工具栏按钮、会话处理卡片、弹窗和信息浮层的圆角、间距与对齐。提高浅色键盘焦点对比度，补充会话行、折叠工作区和运行配置的读屏状态。
- 问题卡可展开长选项，收起后仍显示已选项。预设与自定义答案明确标出本次提交来源，可恢复之前输入的自定义草稿。
- 后台任务输出集中在任务详情，会话正文保留任务状态入口。

### Fixed

- 全局搜索打开后自动聚焦，仅显示当前查询的匹配，单台设备失败时保留其他设备的结果，可在搜索弹层重试。按 Esc 恢复先前焦点。
- 修复首次 SSH 表单在窄窗口放大时裁切、折叠工作区隐藏待处理提示，以及会话归档表头中英文混用。
- 修复进入会话时短暂闪出不完整的历史，以及切换文件或重连后更改侧栏一直显示加载的问题。
- 从归档返回时恢复原会话与阅读位置。批量删除归档在后台处理，等待期间仍可浏览其他界面。
- 修复 Codex 大消息导致完整历史读取失败，以及远程 worker 更新后无法核对回执的情况。

## [0.4.0] - 2026-11-17

[源码](https://github.com/senshinya/shioji/tree/v0.4.0) · [与 v0.3.5 比较](https://github.com/senshinya/shioji/compare/v0.3.5...v0.4.0)

### Added

- 设备、工作区与会话增加原生 Hooks 管理入口，可查看来源与完整定义，并在运行环境支持时启停或信任精确版本；继承项、策略控制及定义不完整的项目保持只读。
- 不支持作为普通附件的本机文件可转为路径引用；向远程设备上传前提供原位确认、大小与进度，支持取消、失败重试及按设备记住选择，上传结果不会串入其他草稿或会话。
- 会话侧栏增加“重新加载”，在空闲时释放旧环境并接续同一历史，保留普通草稿、附件及暂停队列，不发送占位消息。
- 当前设备菜单可更新所属设备的执行服务；设备详情增加原生连接路径图、硬件信息及工作区页签。

### Changed

- 执行服务采用固定 supervisor 管理版本准备、排空、切换与重连；空闲 MCP、Node 内核等常驻工具由后台回收，不再要求逐项选择进程。
- 会话环境在执行闲置 20 分钟后回收，每 30 秒检查；等待原生后台任务的环境最多保留至闲置 24 小时。归档立即开始释放会话资源，自建 worktree 在安全备份后回收并可按需恢复。
- 普通停止在取消请求未及时收尾时自动退休对应环境，保留原线程历史和未确认结果；重新连接只核对原操作，不自动重放输入或继续暂停队列。
- 统一首页与会话输入框宽度，调整首页反馈提示、设备详情、Hooks 导航及会话活动指示的位置与间距。

### Removed

- 删除旧“强制重启／关闭 Worker”、运行环境阻塞处理页面和相关入口；执行环境释放由正常停止、归档、闲置回收及更新流程处理。

### Fixed

- 修复常驻工具、已退出进程、清理竞态及旧历史状态造成执行服务升级额外阻塞的问题，并保留无法确认 writer 退出时的明确失败结果。
- 修复升级排空期间迟到的初始化、上下文压缩与历史重开越过接纳边界的问题；旧运行实例的迟到输出与回执不会覆盖继任实例。
- 修复自建 worktree 的过期登记、部分创建重试、分支与标签同名及归档恢复；保留其他分支、未确认归属目录和用户项目文件，Git 取消与输出收尾有界。
- 修复已读、改名和标题更新延长执行环境闲置计时，以及已回收 worktree 的 Git 读取失败被误报成功的问题。
- 修复中文输入法结束组合后无法发送、较长输入超出滚动区域、快速工具调用状态闪烁，以及首次历史加载与尾部定位的交接问题。

## [0.3.5] - 2026-11-16

[源码](https://github.com/senshinya/shioji/tree/v0.3.5) · [与 v0.3.2 比较](https://github.com/senshinya/shioji/compare/v0.3.2...v0.3.5)

### Added

- 会话主窗口支持 Cmd＋滚轮整体缩放、Cmd＋0 恢复默认，并保存本机缩放比例；调整时短暂显示当前百分比。
- 会话中的 Markdown 图片显示原生缩略图，支持打开和查看；Mermaid 代码块可在原生界面绘制图表，并保留源码查看。
- 新增执行环境强制恢复入口，可在设备详情或会话菜单核对并关闭正在运行或含未登记后台进程的环境；旧版或卡死的执行服务可通过独立恢复程序处理。关闭范围和风险须明确确认，保留历史、附件、草稿与暂停的待发队列。
- 归档页增加“删除全部”，支持会话和工作区；删除确认直接提供“强制删除”及风险警告。无法关闭的运行环境不再阻止强制删除记录，所属设备保留清理待办并继续重试，不删除项目文件或 Git 仓库。

### Changed

- 运行环境关闭后自动核对已退出的旧运行代次；仍待核对的旧轮可经“结束旧轮记录…”明确结束，再继续原会话或整理接续草稿。恢复不会自动续答、重放未知输入或发送队列。
- 新会话完整沿用工作区最近会话的运行配置，包括权限、Plan 与 Fast；不同工作区分别保留。
- 缩小归档删除确认弹窗的留白，统一只读会话提示与通知的布局。

### Fixed

- 修复首次发送消息的计时和操作回执状态，以及中断回复缺少底部操作的问题。
- 修复文件链接打开后未定位并高亮目标行，以及链接弹窗操作文字与工具折叠间距的对齐问题。
- 修复已完成归档会话因常驻插件、hooks 或后台服务而长期无法删除的问题；强制删除后的清理许可跨执行服务重启保留。
- 修复执行服务恢复重试时未保留原签名构建与服务注册、流式输出使关闭确认失效，以及旧轮停止证明与恢复状态不一致的问题。单独恢复不会顺便升级执行服务，Tailnet 与 SSH 控制连接保持独立。
- 修复提前取消恢复后仍暂停或卸载执行服务的问题；尚未发生关闭时恢复原进程并解除本次启动封锁。
- 将新接纳的子 Agent 输入纳入恢复确认范围，避免旧确认授权关闭后来接纳的新任务。
- 修复非 Git 目录的更改侧栏反复报错，改为安静的无仓库状态。
- 修复会话滚到底部时消息导航未高亮最新一轮，以及准备状态切换时计时文字先出现再移动的问题。
- 修复工具、队列与子任务折叠控件的点击范围覆盖整行空白、导致误触展开或收起的问题。

## [0.3.2] - 2026-11-16

### Added

- 新增 `.md`／`.markdown` 文件的原生 Markdown 预览，可在预览与源码之间切换；关联文件与图片由所属设备的 worker 按会话权限读取，相对路径以原文件目录解析。
- 新建工作区时可选择本机或已添加设备，支持重连离线设备，以及添加设备后继续创建；不同设备的目录草稿独立保留。
- 会话首次读取较慢时展示原生加载动画及骨架，失败可重试，已知活动轮仍可停止；已有缓存与后续历史分页不重复播放加载动画。

### Changed

- 单个工具与命令结果默认折叠，保留手动展开状态；新命令到来时收起旧命令结果。
- 空白新会话默认沿用所属目录的当前 Git 分支，保留未发送草稿与手动分支选择；切换分支受未提交改动阻止时，明确说明当前分支及可选操作。
- 改善发送接纳、运行状态、流式回复与输入框高度变化的动效，减少状态交接时的文字跳动及额外空白。
- 只读导入会话在边栏使用眼睛图标，并在会话内持续显示只读原因。

### Fixed

- 修复较长会话因预览上限被裁剪、导入后无法继续原上下文的问题；正式导入完整历史，阅读时分页。旧版留下的部分副本可在原会话中“补全历史”，保留名称、配置与草稿。
- 修复重新进入缓存会话时先显示上次阅读位置再跳到底部的问题；历史补齐不再覆盖用户已开始的滚动阅读。
- 修复首次绘制未准确预留底部输入框和待处理区域高度的问题，避免最新消息被遮挡及后续位置跳变。
- 修复前台正在查看的已完成回复仍保留未读提醒的问题，并将已读状态同步到所属设备。

## [0.3.0] - 2026-11-16

### Added

- 新增原生归档管理页，可搜索、阅读、恢复或彻底删除已归档会话与工作区；返回列表保留查询、分类和阅读位置。
- 新增归档保留期设置，支持 7、14、30 天或永不，默认 30 天；到期后由所属设备永久清理 Shioji 记录及不再引用的自有资源，不删除项目文件。旧归档从升级首次补记时间起算，缩短保留期也适用于已有归档。
- 新增执行服务更新阻塞检查与后台环境恢复流程；可核对并结束已结束会话遗留的后台环境，正常关闭无效时须再次明确确认才能强制结束。处理状态跨客户端与 worker 重启保留，待发队列暂停且不重放未知输入。

### Changed

- 子 Agent 对话按轮次渐进加载：打开时显示最近消息，向上滚动读取更早消息，沿用每次加载轮次设置并保持阅读位置。
- 将自然回复的完成记录和已处理状态同步到所属设备及其他客户端；启动前已经完成的回复不再进入本次「待我处理」。
- 精简最近消息、工具状态和悬浮提示，改善清空反馈、工作区拖拽预览及归档列表的文字与图标对齐。

### Fixed

- 修复发送已被 worker 接纳后输入框仍保留原内容的问题，同时保留失败恢复和随后输入的新草稿。
- 修复子 Agent 对话遗漏初始任务、状态事件位置不一致，以及来源跳转越过可滚动范围的问题。
- 修复附件、文件引用和网页下载未沿用设备当前活动连接的问题。
- 修复 macOS 在托管进程注册前因查询用户服务而偶发阻塞的问题，继续隔离目标命令的凭据与加载器环境直至完成注册。

## [0.2.0] - 2026-11-15

### Added

- 新增设备 CPU／内存负载图表与保持唤醒开关；保持唤醒由所属设备的 worker 持有，关闭 App 或断开连接后仍生效。
- 新增侧栏底部的设备、Tailnet 和端口转发快捷面板，可直接查看连接、对端与转发状态。
- 新增经所属设备认证 worker 的 TCP 端口转发，支持手动指定端口，以及右键将远程会话中的回环／私网 HTTP(S) 链接转发到本机并打开。关闭主窗口时保留转发，退出 App 时释放。
- 新增会话链接的“另存为…”与“用默认应用打开”操作；文件及网页下载由所属设备读取，支持进度、取消和重试。
- 新增最近消息列表，可重新查看有明确设备、工作区与会话来源的操作反馈。

### Changed

- 将持续执行阻塞、恢复与待核对操作集中在输入框上方的状态分页；短暂成功或失败使用右上角反馈，普通草稿与问题答案保持独立。
- 统一右键菜单、编辑菜单和悬浮提示的原生灰阶样式、密度与键盘操作，并让消息导航预览围绕对应刻度居中。
- 历史阅读接近分页边缘时提前加载，保持阅读锚点与滚轮惯性，减少加载行和滚动跳动。
- 待发送消息默认展开，保留用户手动折叠的选择。

### Fixed

- 修复远程历史读取和设备负载查询过早取消 SSH 连接的问题，保持连接直到对应读取或订阅结束。
- 修复一个输入框中无法插入多个 Skill 引用的问题，并保留中文输入法组合状态和子菜单的键盘操作归属。
- 修复普通用户消息中的文件 URL 未由所属设备解析的问题，以及下载中断、响应不完整等失败场景的处理。
- 修复工具调用摘要的流光未覆盖完整文字、等待时长换行和部分图标／状态点未对齐的问题。
- 修复完全磁盘访问已授权后设置仍显示授权入口的问题，以及 Tailnet 设备存储查询未使用当前活动路径的问题。

## [0.1.2] - 2026-11-15

### Added

- 新增按用户消息轮次加载会话历史：默认读取最新 20 轮，可在设置中选择每次加载 5、10、20、50 或 100 轮；插入消息也计为一轮，同一轮的大量工具调用不会因条数上限被截断。
- 新增历史窗口的向前／向后加载、全会话搜索与完整消息导航；跳转到未加载的提问或搜索结果时直接读取对应范围，无需先下载中间全部历史。
- 新增支持模型的 Fast 模式，依据所属设备实际模型目录与协议能力显示，并使用模型声明的服务等级。

### Changed

- 将 Plan 与 Fast 改为整行可点击的原生灰阶开关，在运行配置摘要中用图标显示当前模式。
- 将设备页默认入口改为“设备设置”，Agent 移到第二个 Tab；设备配置中的模型列表按实际内容展开，随页面滚动。
- 将“自动展开最新工具调用”的默认值改为关闭，保留用户已保存的选择。
- 添加 SSH／Tailnet 设备时优先复用已有且兼容的执行服务，仅在明确未安装时部署 worker，避免重复上传造成连接超时。

### Fixed

- 修复部分 macOS 上已有 worker 缺少构建时间时连接检查失败的问题，避免将系统工具的错误输出误当作时间。
- 修复通过 npm 或版本管理器安装的 Codex 在终端可用、设备配置中却无法检测或启动的问题；检测、App Server、受管命令与标题生成统一使用所属设备准备好的启动环境，缺少 Node.js 或探测超时时明确报错。
- 修复长会话消息导航未在窗口中垂直居中、点击最后一条消息越过可滚动范围后再次跳变的问题。
- 修复已在会话底部时发送消息仍先跳到旧位置再滚回底部的问题。
- 修复取消添加 SSH／Tailnet 设备后，重新打开仍自动回填旧连接草稿的问题。
- 修复“回到最新”指示器切换状态文字和长度时缺少动画的问题，保持状态、计时与按钮宽度连续变化。
- 修复深色模式下编辑栏文字选区不易辨认的问题，覆盖普通输入、待发送编辑、历史编辑和配置输入。
- 修复 Agent 安装说明按钮独占一行的问题，将其放到安装／登录说明行的末尾。

## [0.1.1] - 2026-11-15

### Changed

- 将收到新用户消息的会话移到所属工作区的普通会话列表顶部，并以排序动画衔接位置；保留置顶会话顺序、当前选择和草稿，待发送消息实际发出后再排序。
- 将已有会话发送消息后的滚动位置统一为自然底部；仅新建会话保留首轮消息置顶阅读。
- 移除工具调用组标题的展开／收起悬浮提示，以及会话行重复的工作区与设备提示；被截断的会话标题仍可悬浮查看全文。
- 调整设置齿轮和命令提示图标的比例，并对齐边栏工作区标题、添加按钮与下方工作区行的左右边缘。

### Fixed

- 修复长会话的左侧消息导航被顶部工具栏或底部待发送区域遮挡、最新消息刻度无法显示的问题。
- 修复文件变更列表底部无法继续滚动、最后一个文件被遮挡的问题，保持窄侧栏中的文件名与统计信息在可用宽度内。
- 修复新增、删除文件与仅增减行的修改文件难以区分的问题；明确显示“新增”／“删除”，覆盖空文件、二进制文件及正反向比较，并保留新建的空文件。
- 修复发送框和待发送区域圆角外侧被矩形底板遮住的问题；圆角外正常透出会话，卡片内部、编辑状态和底部留白保持遮挡。
- 修复等待工具将“时长”和秒数拆成两行的问题，改为同行展示。
- 修复本机执行服务被已空闲的 MCP 工具服务阻止升级的问题；仅在协议交互与进程归属均确认空闲时允许安全退役，活动任务或状态不明时继续阻止升级。

## [0.1.0] - 2026-11-14

### Added

- 新增原生 App 更新入口和自动检查设置；下载后可选择稍后或立即重启，更新包验证签名、发布身份、版本与架构。
- 新增会话文件链接读取和下载：通过文件所属设备读取已接纳目录或设备临时目录中的文件，支持进度、取消、缓存、原生图片／代码预览，以及使用默认应用打开媒体和文档。
- 新增完全磁盘访问权限设置入口，可分别引导授权本机 App 与 Shioji Runtime；远程设备仍需在对应 Mac 授权。
- 新增“自动展开最新工具调用”设置，可让最新工具调用组默认保持折叠。
- 新增 Git 命令专用的分支图标，便于与普通终端命令区分。

### Changed

- 重排工具调用组：进行中展开时使用“执行工具”标题，调用次数与运行状态留在底部；折叠后只保留一行状态。完成后以调用次数作为可展开／折叠的标题，展开时底部状态不再充当开关。
- 将后台任务和子 Agent 按最新到最老排列，只展示最新已发送用户消息对应范围内的记录；新的用户消息到达时清空旧范围的展示。
- 将命令标题限制为最多两行，并在新命令出现后自动收起之前的命令结果；补齐命令结果收起时的高度动画。
- 在上滑阅读历史时，用最新运行状态、状态指示器和计时替换“最新消息”按钮的普通文案。
- 新会话默认沿用同一设备最近创建会话的 Agent、模型和思考强度，并保留已有草稿和手动选择。
- 增强链接文字辨识度；文件／图片预览的关闭按钮移到文件名左侧，文件链接弹窗直接使用文件名作为标题。
- 缩小添加设备等弹窗的内容边距，统一状态字号与相关行间距；第三方许可页面改用左右滑入／滑出动画。
- 移除用量统计的点击浮层与悬浮效果；待发送行未悬浮时让文字使用右侧空间，悬浮时再留出操作按钮。

### Fixed

- 修复工具调用后出现请求或插入用户消息时未及时自动折叠的问题；切回正在执行工具的会话时，可按设置展开最新工具组。
- 修复大量工具调用展开／收起和子 Agent 对话侧栏缩放时的卡顿，改善新增工具与运行状态交接时的连续性。
- 修复插入消息后滚动位置跳变、与上方内容过近的问题；插入后运行计时从新用户消息重新开始。
- 修复压缩上下文与普通“进行中”状态重复显示的问题，并为进行中的上下文压缩显示时间。
- 修复文件编辑结果出现大块空白代码框的问题，按实际差异内容、换行和分块高度展示。
- 修复长条图片从正方形缩略图放大和关闭时的裁切跳变，以及工作中发送／编辑带图片待发送消息时的动画停顿。
- 修复待发送区域编辑时整块变透明、露出后方内容的问题，改为仅将内容变灰并保持背景不透明。
- 修复设备临时目录中的工具图片无法预览的问题；由所属设备导入图片快照，并继续限制符号链接越界。
- 修复添加不存在地址的设备时长期停在连接状态、取消后重新进入仍在尝试的问题；连接检查最多等待 10 秒，取消会终止尝试并忽略迟到结果。
- 修复 MCP 刷新状态与操作按钮未对齐的问题，刷新时在原按钮位置展示进度；自定义提示词标签与输入框顶部对齐。
- 修复顶栏右缘及发送框下方露出会话内容、长命令超出内容右边界的问题，并缩小内容底部与待发送区域的间距。
- 修复长会话消息导航不跟随当前阅读位置、最后一条刻度难以悬浮的问题。
- 修复子 Agent“继续执行”未居中及展开后文案重复的问题，让提示文字在展开／折叠之间连续移动；右侧栏图标仅在实际拖拽时显示拖拽光标。
- 修复边栏会话标题、状态指示器和更多按钮的垂直对齐，并让进行中的状态点闪动。

## [0.0.1] - 2026-11-13

### Added

- 发布面向 Apple Silicon macOS 的原生 Shioji App，支持亮暗外观、字体设置、快捷键和系统通知。
- 新增按设备管理的工作区，支持本机、直接 SSH 和内嵌 Tailnet 连接；可配置设备名称、图标、Agent 和登录后启动执行服务。
- 接入 Codex，支持设备端账号／API 配置、模型与思考强度选择、流式对话、工具调用、执行授权与问题回答。
- 新增待发送消息队列、运行中追加消息、子 Agent 与后台任务查看，以及双会话阅读。
- 新增会话搜索、消息刻度导航、历史消息编辑、会话分叉，以及文件／Skill 引用和附件。
- 新增原生文件差异、比较范围选择、计划与任务查看，并在消息输入框中选择 Git 分支或创建独立 worktree。
- 新增独立执行 worker 和 Tailnet 网络服务；退出 App 不停止设备端执行或网络连接，运行中状态不明时保留人工核对入口。
- 提供 Developer ID 签名、经 Apple 公证并附带公证票据的 DMG，以及 SHA-256 校验文件。

[Unreleased]: https://github.com/senshinya/shioji/compare/v0.35.1...HEAD
[0.35.1]: https://github.com/senshinya/shioji/compare/v0.35.0...v0.35.1
[0.35.0]: https://github.com/senshinya/shioji/compare/v0.34.0...v0.35.0
[0.34.0]: https://github.com/senshinya/shioji/compare/v0.33.0...v0.34.0
[0.29.3]: https://github.com/senshinya/shioji/compare/v0.29.2...v0.29.3
[0.29.2]: https://github.com/senshinya/shioji/compare/v0.29.1...v0.29.2
[0.29.1]: https://github.com/senshinya/shioji/compare/v0.29.0...v0.29.1
[0.22.1]: https://github.com/senshinya/shioji/compare/v0.22.0...v0.22.1
[0.3.2]: https://github.com/senshinya/shioji/compare/v0.3.0...v0.3.2
[0.3.0]: https://github.com/senshinya/shioji/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/senshinya/shioji/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/senshinya/shioji/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/senshinya/shioji/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/senshinya/shioji/compare/v0.0.1...v0.1.0
[0.0.1]: https://github.com/senshinya/shioji/tree/v0.0.1
