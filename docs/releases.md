# Shioji 发布

当前正式版为 `v0.38.2`，最近的 macOS Beta 为 `v0.8.1`。`VERSION` 保存不带 `v` 的数字构建版本，macOS App 和 Runtime bundle 的版本均由构建脚本写入。iOS 与 iPadOS 的版本号和构建号记录在 `cmd/shioji-mobile/mygo.json`。

## 变更记录与发布说明

完整变更见 [CHANGELOG.md](../CHANGELOG.md)。每次发布前比较上一正式标签与待发布代码的实际差异，核对面向用户的行为、兼容性和升级要求；不能只根据 commit message 生成说明。

使用 `Added`、`Changed`、`Deprecated`、`Removed`、`Fixed`、`Security` 分类，只保留有内容的分类；版本标题包含数字版本、UTC 发布日期和源码／比较链接。说明用户影响，排除本地产物、内部重构和纯测试调整。GitHub Release 正文复用对应版本条目，并补充该版安装与更新方式。修改历史说明保留原发布日期，不移动标签或替换已发布二进制。

v0.38.2 为 iPhone 和 Android 手机的底部导航添加常显标题，移动端额度页改用下拉刷新。修复长按会话预览跳动、工具调用标题挤占对话、HTML 文件弹窗闪烁和会话内重复刷新。无需更新执行服务，沿用协议 2.86 与 schema 19。iPhone 和 iPad 使用 TestFlight 内部构建 132。

v0.38.1 修复跨工作区迁移带大附件的会话时可能失败的问题，改进 iPhone 和 iPad 的长按会话预览，并修复移动端输入框下沿的阴影断层。大附件迁移修复需要更新会话所属设备的执行服务。协议 2.86 与 schema 19 不变。iPhone 和 iPad 使用 TestFlight 内部构建 131。

v0.38.0 在 iPhone 和 iPad 上增加设备端听写，移动端可在输入框内按空格填入会话建议。分支搜索与切换确认提速，减少 Mac 输入框候选刷新时的跳动，并修复会话分组标题、专注模式和异步回答卡片的显示问题。协议 2.86 与 schema 19 不变，远程分支查询提速需更新对应设备的执行服务。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android APK 和 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 130。

v0.37.1 补齐 Mac、iPhone、iPad 和 Android 的 10 项界面连续动效（会话内查找不重挂载、审查页分段与文件步进、iPad 检查器标签联动、桌面端只读文件预览与窄屏设备页滑动、侧栏日分组折叠、弹窗退场、Android 原生宿主过渡及图片/Mermaid 缩放），并优化 Markdown 标题与正文排版、回复字号联动间距、等宽数字对齐与设置页间距。无需更新执行服务，沿用协议 2.86 与 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android APK 和 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 129。

v0.37.0 在 iPhone、iPad 和 Android 接入远程 HTML 资源转发，补齐文件打开方式、空闲自动压缩、子会话工作树合并与丢弃、自定义 Profile 编辑、团队剧本管理及多账号额度面板，并修复断线重连拨号超时、路径切换重复读事件与过期通知、Tailnet 误判占用、Artideck 关窗崩溃、专注与折叠模式下运行中无阶段说明先露后折和加载动画衔接问题。移动端新建和删除项目级团队剧本需要更新所属设备的执行服务。协议 2.86，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android APK 和 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 128。

v0.36.2 修复移动端发送后会话下跳、回到前台时离线提示残留、专注模式标题闪烁和设备事件进度回退。执行服务在 Codex 原线程短暂被占用时重试恢复。建议同时更新客户端和所属设备的执行服务。协议 2.85，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android APK 和 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 127。

v0.36.1 缩短执行服务升级后设备与 Profile 的就绪等待，优先显示长会话的最新消息，减少打开会话时的闪烁和滚动跳动，优化 Mac 展开和收起动画的流畅度。建议同时更新客户端和所属设备的执行服务。协议 2.85，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android APK 和 Linux 执行服务。iPhone 和 iPad 沿用 v0.35.0 的 TestFlight 内部构建 123。

v0.36.0 支持在 Mac 上为自定义 Profile 选择可执行文件和编辑配置，修复路径保存失败、旧版执行服务缺少删除提示和 Retina 屏幕上 Artideck 侧栏模糊的问题。使用新功能请同时更新 Mac 客户端和所属设备的执行服务。协议 2.85，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 继续使用 v0.35.0 的 TestFlight 内部构建 123。

v0.35.1 修复 Mac 打开含交互卡片的会话时二次滚动、专注模式下收起工具组时回弹、展开长进度时卡顿及切换会话时动画残留的问题。从 v0.35.0 升级只需更新 Mac 客户端。沿用协议 2.84 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 继续使用 v0.35.0 的 TestFlight 内部构建 123。

v0.35.0 新增输入预测，支持采纳 Codex、Claude Code 和 Antigravity 提供的下一条消息建议。修复专注模式展开后自动折回、底部指示器消失及 Mac 异步问题卡片高度跳动。使用输入预测请同时更新客户端和工作区所属设备的执行服务。沿用协议 2.84 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 123。

v0.34.0 新增[原生会话交互](intelligent-ui-design-2026-12-22.md)、渐进渲染与 Agent 编写指引，支持插件额度查询，改进 Magpie 推理档位和专注模式，修复多 Agent 任务与工作树处理问题。请同时更新客户端和工作区所属设备的执行服务。协议 2.84，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 122。

v0.33.0 支持在自定义 Profile 中选择多个模型、设置默认模型并在会话中切换，修复 Codex 同步 MCP 时服务商配置丢失和 Claude Code 模型目录启动受阻的问题。请同时更新客户端和工作区所属设备的执行服务。沿用协议 2.82 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 121。

v0.32.0 新增[设备插件](plugins.md)、会话命令和插件提供的 Responses API 来源，改进 API 模式下的自动会话命名。插件与新版命名需要更新所属设备的执行服务。协议 2.82，schema 19。画板双光标修复需要同时更新 Mac 和随本版发布的 Chromium 组件，已安装同版本组件时请卸载组件、重启应用后再安装。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 120。

v0.31.0 在 Mac 会话中统一询问文件打开方式，支持警告后单次打开允许目录外的文件，修复各端专注模式下收起最新进度后未恢复跟随的问题。目录外的单次访问需要更新文件所属设备的执行服务。协议 2.81，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 119。

v0.30.0 支持在回复期间为每条待发消息选择 Agent，受管子会话优先向原轮次汇报。Mac 图片预览支持播放动态 GIF。修复只读续派、汇报重复或丢失、引用卡片闪烁和进度标题错位。跨 Agent 待发队列和新版子会话汇报需要更新所属设备的执行服务。协议 2.80，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 118。

v0.29.3 将受管子会话通知和回执归入过程，支持任务结束后展开最新进度时继续跟随，修复展开过程时正文重播和正文开始输出时的滚动跳变。无需更新执行服务，沿用协议 2.79 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 117。

v0.29.2 修复专注模式收起最新进度时的卡顿和位置跳变，统一各端展开和收起过程时的指示器交接动画。无需更新执行服务，沿用协议 2.79 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 116。

v0.29.1 统一各端专注和折叠过程的分类计数与动画，修复正文底部间距和回复完成时的位置跳变。跟随最新时展开当前进度会继续跟随。无需更新执行服务，沿用协议 2.79 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 115。

v0.29.0 在各端新增完整、折叠过程和专注三种会话显示方式，默认完整。更新模型列表的刷新机制，隐藏常规 MCP 启动通知，修复子会话长回复截断和待发汇报补位问题。模型刷新和子会话汇报修复需要更新所属设备的执行服务。沿用协议 2.79 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 114。

v0.28.0 新增可撤销的会话授权、「拒绝并停止」、AGY 原生目标、历史编辑与子 Agent 控制，以及按会话启用的空闲压缩。更新受管运行环境，修复委派结果重复唤醒、子会话状态不同步和画板跨会话显示问题。使用新增能力需更新所属设备的执行服务。协议 2.79，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 113。

v0.27.6 为 Mac 画板增加 Chromium 渲染预热和退出后的恢复操作，调整图标和运行中追加消息的过渡，统一各端表格上下间距并移除表格操作栏。修复流式回复中的链接短暂露出网址、撑宽表格的问题。已安装可选引擎的用户需将其更新到 158.0.8127.108。无需更新执行服务，沿用协议 2.76 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 112。

v0.27.5 恢复 iPhone、iPad 和 Android 会话指示器与正文、消息栏之间的原有间距，保留回复完成时的原位过渡。无需更新执行服务，沿用协议 2.76 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 111。

v0.27.4 统一各端会话状态行的字号和间距，新增运行指示器与完成信息的原位过渡，修复移动端长回复结束时正文上跳及 Mac 子会话消息排版不一致的问题。无需更新执行服务，沿用协议 2.76 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 110。

v0.27.3 统一主会话与子代理会话的跟随规则及「回到最新」按钮显隐，修复重连、工具展开和表格输出引起的滚动问题，改善 Mac 长会话性能与选中文字时的操作浮层。无需更新执行服务，沿用协议 2.76 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 109。

v0.27.2 将归档保留期和中转权限归入设备常规设置，更新 iPhone 和 iPad 的纯图标导航，修复 iPhone 跨标签新建会话时的多余跳转和 Apple 移动端首条消息上跳的问题，支持 Mac 上的 Chromium 画板引擎默认常驻，修复历史文件链接、移动端图片加载、进度提示和待发消息操作问题。无需更新执行服务，沿用协议 2.76 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 108。

v0.27.1 修复控制端沿用 Mac 旧版执行程序路径导致的中转和重连失败，并修复移动端快速输出时进度提示与正文或输入框重叠的问题。已有连接自动迁移，沿用协议 2.76 和 schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 105。

v0.27.0 支持 Mac、iPhone、iPad 和 Android 通过 Mac 访问内网设备，修复远程设备显示本机画板引擎控件的问题。中转功能需要更新控制端、中转 Mac 上的 Shioji 和配套执行服务，并按目标设备开启访问。协议 2.76，schema 19。GitHub Release 提供 Apple Silicon DMG、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 104。

v0.26.0 为 macOS 侧栏画板提供独立安装的 Chromium 引擎，移动端设备编辑新增确认和取消操作，修复 Android 键盘收起后输入框仍展开的问题。使用指定网卡上的 Artideck Hub 需要更新所属设备的执行服务（协议 2.76，schema 19）。GitHub Release 提供 Apple Silicon macOS 安装包、可选 Chromium 组件、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 103。

v0.25.0 新增 Android 应用内更新和 macOS 远程 HTML 预览，调整平板竖屏导航，改善移动端长会话列表与动画表现。Android 用户需先手动安装本版 APK。远程 HTML 预览需要更新所属设备的执行服务（协议 2.76，schema 19）。GitHub Release 提供 Apple Silicon macOS 安装包、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 构建 102。

v0.24.2 统一各端运行指示器的颜色，修复 macOS 编辑历史消息换行时文字短暂消失、iOS 和 iPadOS 键盘切换时输入框反弹，以及异步问题卡片闪烁和跳动的问题。GitHub Release 提供 Apple Silicon macOS 安装包、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 101。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.24.1 恢复平板横屏会话图标，切换标签时只滑动左栏，修复 Android 平板管理页标题栏变黑和 macOS 发送队列消息时输入框跳动的问题。GitHub Release 提供 Apple Silicon macOS 安装包、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 100。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.24.0 新增 Linux x86_64 和 ARM64 执行服务、目标设备上的 Codex 和 Claude Code 安装、移动端从新会话添加设备与创建工作区，以及 macOS 视频卡片。修复 Artideck 链接、侧栏动画、历史图片滚动和运行状态问题。GitHub Release 提供 Apple Silicon macOS 安装包、Android arm64-v8a APK 和两种 Linux 执行服务。iPhone 和 iPad 使用 TestFlight 内部构建 99。运行环境安装及 Artideck 链接修复需要更新目标设备的执行服务。本版沿用协议 2.75 和 schema 19。

v0.23.1 修复 macOS 从首页进入新会话后权限与运行配置不生效、附件和引用未显示、斜杠菜单、输入建议和重试提示缺失的问题。GitHub Release 提供 Apple Silicon macOS 安装包和 Android arm64-v8a APK，iPhone 和 iPad 使用 TestFlight 内部构建 98。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.23.0 重做 iPad 和 Android 平板横屏双栏布局，新增 Android 正式签名 APK 分发，改善 macOS 工具组、会话滚动与更新检查，修复重连提示和 Artideck 卡片刷新问题。GitHub Release 提供 Apple Silicon macOS 安装包和 Android arm64-v8a APK，iPhone 和 iPad 使用 TestFlight 内部构建 97。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.22.4 修复回复正文首次出现时滚动位置突变的问题，并修复移动端发送动画停顿、打开会话时加载页面闪烁，以及最后一条待发消息自动发出后队列未收起的问题。GitHub Release 分发 Apple Silicon macOS 安装包，iPhone 和 iPad 使用 TestFlight 内部构建 96。Android 本版只提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.22.3 修复移动端发送动画重播、工具组状态切换突变和历史消息加载中断的问题，并改善 macOS 和移动端运行指示器的衔接。GitHub Release 分发 Apple Silicon macOS 安装包，iPhone 和 iPad 使用 TestFlight 内部构建 95。Android 本版只提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.22.2 修复移动端键盘动画掉帧和回跳、iPhone 会话标题栏跳动及 iOS 的 Artideck 卡片预览问题，改善会话列表、待发队列、流式回复和运行指示器的动效。GitHub Release 分发 Apple Silicon macOS 安装包，iPhone 和 iPad 使用 TestFlight 内部构建 94。Android 本版只提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.22.1 修复 Artideck 1.151.1 验收页空白、macOS 回复重播和移动端图片预览不刷新等问题，统一移动端浮动导航栏，改善对话链接和运行状态显示。GitHub Release 分发 Apple Silicon macOS 安装包，iPhone 和 iPad 使用 TestFlight 内部构建 93。Android 本版只提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.22.0 新增 Android 手机和平板控制端源码，调整移动端导航文字，改善长会话滚动与发送体验，并修复移动端草稿卡顿、macOS 浮层点击穿透与媒体链接问题。GitHub Release 分发 Apple Silicon macOS 安装包，iPhone 和 iPad 使用 TestFlight 内部构建 92。Android 本版只提供源码。本版无需更新执行服务，沿用协议 2.75 和 schema 19。

v0.21.2 完成 MyGo 1.0 保留模式升级后的三端全量回归排查与修复：解决 iPhone 和 iPad 上下文用量条与底部消息重叠、键盘弹出时跟随底部对话未同步顶起、输入框光标缺失、4 处滚动视图禁滚及待发队列残影；统一修复 macOS、iPhone 和 iPad 的会话内查找、旁聊、原位历史编辑、审批／提问面板、子 Agent 输入、iPad 检查器、改动页下拉刷新、macOS 副栏弹窗、文件浏览器跳顶、引用与输入建议、设置「跟随系统」深浅色及实时延迟同步等全部回归。本版无需更新执行服务，沿用协议 2.75 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 91。

v0.21.1 修复 v0.21.0 升级 MyGo 1.0 后引入的 iPhone 与 iPad 严重回归：解决会话详情页误现底部三 Tab 标签栏、待发队列与输入框间出现空白断层、打字与聚焦时重建输入框导致丢焦点／字符乱序，以及各页面下拉刷新动画变形和导航栏页面刷新指示器错位至顶部状态栏的问题。本版无需更新执行服务，沿用协议 2.75 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 90。

v0.21.0 将 macOS、iPhone 和 iPad 全面升级至 MyGo v1.0.0-beta.12 保留模式响应式信号架构，为三端新增异步提问回答的气泡飞入与卡片收拢过渡，并在 macOS 自动更新清单接入域隔离的 `signature2` 签名（向后保留旧 `signature`）；同时修复 macOS 状态同步卡顿、右边栏悬浮轨动画缺失、顶栏标题与弹窗闪烁、多设备信号串扰、流式内存驻留、Antigravity 自定义回答、iOS Profile 入口及 Codex 过期配额 token 原地刷新等问题。Codex 过期配额 token 刷新修复需要更新所属设备的执行服务。本版沿用协议 2.75 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 89。

v0.20.5 为三端的 Artideck 视觉卡片新增类 Telegram 的 Spoiler 加载微雪与圆形 Unspoiler 揭晓动效，支持卡片出现前预取元数据与独立通道加载；设备设置支持显式删除与手动添加系统 Agent Profile 而不再静默自动导入；macOS 优化 Artideck 宽画布宽度与顶栏图标对齐，并修复沙箱画板代理子资源 403、Artideck 更新重启注册项目目录与流式卡片闪暗问题。系统 Profile 管理和设备端 Artideck 改进需要更新所属设备的执行服务。本版使用协议 2.75，沿用 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 88。

v0.20.4 加快三端的 Artideck 安装状态检测，保留检测失败前的已知状态，并修复 macOS 检查器误报未安装的问题。更快的状态检测需要更新所属设备的执行服务。本版沿用协议 2.74 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 87。

v0.20.3 将三端的受管子会话回报合并为可展开行，修复 macOS 收到回报和自动继续时的滚动回跳，并改善 Artideck 卡片加载与打开方式。卡片一次读取和 Node.js 路径修复需要更新所属设备的执行服务。本版使用协议 2.74，沿用 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 86。

v0.20.2 改善三端对话运行状态的衔接，修复 macOS 历史重开、工具组转正文和插入消息时的绿点过渡，并包含 v0.20.1 的 Artideck 修复。Artideck 的设备端修复需要更新所属设备的执行服务。本版沿用协议 2.73 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发，构建号为 85。

v0.20.1 为 TestFlight 内部构建 84。改善对话运行状态衔接，修复移动端 Artideck 产物导航，加强产物访问、预览与评论回调的权限核验，并保留 Hub 的局域网监听设置。

v0.20.0 在 macOS、iPhone 和 iPad 接入 Artideck 产物预览，Mac 新增工作区产物库和端口转发实时预览。设备设置新增 Team Skills 管理和自定义 Agent Profile 删除，改善会话标题重新生成及 Mac 工具组和侧栏动效。Artideck 和设备管理功能需要更新客户端和所属设备的执行服务。本版使用协议 2.73，沿用 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.19.3 修复 macOS 对话运行状态指示器过渡，以及团队委派工具挂载和 Claude Code 自定义 API Profile 的子代理模型映射。团队委派和模型映射修复随所属设备的执行服务更新。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.19.2 改善三端的会话搜索和工具组展开，更新 macOS 的工作区菜单、归档入口和内嵌终端。历史搜索、Claude Code 只读审查和内置团队 Skill 的改进随所属设备的执行服务更新。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.19.1 修复 macOS 的历史搜索定位和会话加载，改善三端的计时显示、未读会话状态和布局。历史搜索匹配和 Claude Code 重试时间修复随所属设备的执行服务更新。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.19.0 新增 macOS 会话内嵌终端和检查器悬浮轨，更新三端的会话侧栏和通知控制，并修复 Git 上下文误报及移动端恢复连接时的离线提示闪现。Git 上下文修复需要更新所属设备的执行服务。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.18.4 改善分页历史和会话分叉之间的阅读衔接，修复 Claude Code 后台任务自动续跑轮次的分叉，并禁用当前轮次或 Agent 不支持的历史操作。Claude Code 分叉修复需要更新所属设备的执行服务。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.18.3 改进受管子会话的定位与清理动效，修复后台任务运行期间主会话提前续跑，并合并队列中的重复续跑消息。编排修复需要更新所属设备的执行服务。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.18.2 修复多 Agent 编排的主会话自动续跑、子会话状态和清理，并让 iPhone 打开会话时的底部标签栏随列表一起滑出。编排修复需要更新客户端和所属设备的执行服务。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.18.1 修复 iPhone 会话详情侧滑返回时底部标签栏提前出现的问题。标签栏随会话列表从左侧露出，取消手势时随列表退回。本版沿用协议 2.71 和 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.18.0 新增多 Agent 编排、团队 Skill 以及 macOS、iPhone 和 iPad 的委派进度和子会话视图。Agent Profile 可记录系统提示词与用途说明，并可从运行配置菜单直接选择。编排功能需要更新客户端和所属设备的执行服务。本版使用协议 2.71，数据库迁移到 schema 19。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.17.2 调整 macOS 消息输入框的分支栏、输入建议与历史编辑操作的对齐，并改善 iPhone 和 iPad 输入框及历史消息编辑的留白。本版沿用协议 2.70 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.17.1 改善三端按钮的对齐与文字对比度、移动端大字体适配及会话历史同步时的重试反馈，并修复移动端从后台返回后重连时的对话跳动与归档撤销期间长按菜单的位置更新。本版沿用协议 2.70 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.17.0 支持自动探测第三方模型的上下文窗口，以及在 Codex 和 Claude Code 的 Profile 内按模型手动设置。跨设备交接在对话中标出设备和工作区。iPhone 和 iPad 新增远程终端标签页及输出查找，并改善文件浏览和任务排序。三端修复多处界面闪烁与布局跳动，并改善会话重连时的显示衔接。上下文窗口功能需要更新客户端及所属设备的执行服务。本版使用协议 2.70，沿用 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.16.0 为客户端与执行服务新增事件推送、二进制附件传输和可协商的 Zstd 压缩，并改善弱网恢复、搜索和长会话渲染。使用新的传输能力需要更新客户端和所属设备的执行服务。本版使用协议 2.69，沿用 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.15.0 为 iPad 横屏新增分栏，改进 macOS 和移动端的界面动效，并修复 macOS 快速切换会话时出现过期的历史重新加载提示。移动端安装包缩小，执行服务改在目标 Mac 上安装和更新。本版沿用协议 2.68 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.14.2 修复 macOS 富文本输入框无法输入空格的问题，统一移动端发送与停止图标的尺寸和切换动效，恢复回复期间的原生发送选项菜单，并改进重连补齐和回复过程中的显示衔接。本版沿用协议 2.68 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.14.1 改进移动端回复回执和重连衔接，增加远端视频的下载进度和分叉确认，修复执行服务升级期间的保持唤醒断言丢失。本版沿用协议 2.68 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.14.0 新增回复和会话引用、只读旁聊、图片标注、工作区文件浏览、会话迁移及 worktree 自动化。移动端改进顶部提示和分支行展开动画。部分功能需要更新所属设备的执行服务。本版使用协议 2.68 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.13.0 支持 macOS、iPhone 和 iPad 在空闲会话中切换 Agent 并续接对话上下文，减少短暂重连时闪现的状态提示，并修复移动端原位编辑并重发历史消息时的闪动。会话内切换 Agent 需要更新所属设备的执行服务。本版使用协议 2.67 和 schema 18。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.12.2 修复 macOS、iPhone 和 iPad 的会话分叉时间分组，并让设备页显示执行服务的最新更新回执。分叉时间修复需要同时更新客户端和会话所属设备的执行服务。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.12.1 将 Codex 进度消息显示为正文，精简 Hook 通知，并延迟 macOS 本轮用量浮层的触发。修复 Codex app-server 的 Profile 状态隔离和侧栏运行状态。使用 Profile 状态隔离修复及 Hook 停止原因需要更新所属设备的执行服务。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.12.0 新增 Claude Code 订阅账号、额度和会话导入，支持隔离 Profile 复用用户级配置，补充三种 Agent 的对话运行信息与用量明细，并改善 iPhone／iPad 的设备筛选、远程会话加载和滚动稳定性。Claude Code 订阅、共享配置和新的对话运行信息需要更新所属设备的执行服务。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.11.7 改善会话侧栏排序和分组切换、区分设备可达与执行服务不可用，并修复 Claude Code 追加输入回执、iPhone／iPad 的 Tailnet 前台恢复和待发消息全文预览。更新所属设备的执行服务以获得 Claude Code 修复。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.11.6 修复 macOS 升级后旧后台执行登记阻止 worker 启动的问题。修复随 Mac App 分发，沿用协议 2.66 和 schema 17，现有 iPhone／iPad 客户端无需升级。

v0.11.5 为 macOS 会话侧栏新增状态与时间分组，改善 App 和后台服务升级时的局域网授权与 Tailnet 接续，并修复 iPhone／iPad 弱网发送、分支核对、思考摘要、返回手势和输入选区问题。iPad 横屏分栏缩小了会话侧栏顶部留白。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.11.4 修复 iPhone／iPad 冷启动及唤醒时的 Tailnet 和多设备在线状态误报，改善断线后打开会话及历史同步失败的重试路径。Tailnet 在系统唤醒时立即重试启动，短暂的状态查询超时保留现有连接。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发。

v0.11.3 支持从工作区直接打开终端并进入主目录，优化 macOS 超长工具组滚动及 iPhone／iPad 的 Tailnet 连接反馈和会话动效，并协调 macOS App 更新与后台执行服务切换。更新所属设备的执行服务以获得无 GUI 的运行环境注册修复。本版沿用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包，移动端通过 TestFlight 分发并内置同版本正式签名的 macOS 执行服务。

v0.11.2 在桌面端（macOS）「设置」新增「终端」分组以自定义终端字体与字号（10–24 pt，实时预览并即时生效于已打开标签页及 SSH 设置终端），修复桌面端远程终端顶栏按钮悬停双重 Tooltip 浮层；同时统一移动端（iOS）远程终端原生 Liquid Glass 顶栏与底栏 Dock 风格，修复「文字／按键」切换与 `>_` 激活按钮比例，并内置 `Maple Mono NF`（Regular／Bold）等宽字体以支持 Nerd Font／Powerline 图标显示。本版沿用协议 2.66 和 schema 17，无需更新远程执行服务。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.11.1 优化桌面端独立远程终端窗口顶栏布局与视觉并对标 macOS 端重整移动端命令输出与工具结果展示，修复 macOS 升级后 Tailnet 网络后台服务自动接回，全面修复 iOS 远程终端安全区、等宽单元格网格绘制、触摸回滚与系统键盘／IME／底部 Dock 交互，同时解决 iOS 会话发送与插入消息动画反复、思考合并工具组与打开过期缓存会话闪烁以及会话列表归档重建跳动问题。本版沿用协议 2.66 和 schema 17，无需更新远程执行服务。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.11.0 新增跨平台远程设备终端（涵盖 macOS 独立多 Tab `libghostty-vt` 终端窗口、Protocol `2.66` Worker 代理 PTY 流与旧版直连 SSH 自动回退，以及 iOS 纯 Go VT100/TrueColor 全屏顶栏沉浸式终端、原生系统 IME、折叠快捷栏与 6 行 `Keys` 终端键盘），统一 macOS 后台执行服务注册至 `Shioji.app` 单一完全磁盘访问授权入口，补齐流式代码块与表格柔和淡入及防重闪保护，大幅优化 iOS 会话滚动帧率与长按预览加载，并修复 Claude Code 前台转后台及 `absorbed_mid_turn` 结算丢失、流式输出与插话动画闪烁回弹，以及阻塞目录探测导致分发与升级排空卡死的问题。使用本版 Worker 代理 PTY 流、Claude Code 后台任务修复与目录探测防护需要更新所属设备的执行服务。本版使用协议 2.66 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.9 接入 Claude Code `TodoWrite` 与 `Task*` 任务清单投影并隐藏重复工具行，将桌面端与移动端思考摘要统一改为原生 Markdown 渲染，将 iOS 端重构为多设备连接池架构（移除「当前设备」概念并在设置页新增默认 5 台的同时连接设备上限配置），统一 iOS 归档弹窗与工具组排布，优化桌面端与移动端流式正文阻尼弹簧跟底滚动并加固 Antigravity 额度轮询（延长间隔至 10 分钟并在账号停用／认证失效时暂停自动重试），同时修复 Claude Code 后台子代理完成后无合成回放帧时主会话未自动续跑、远程工作区新建会话卡在「正在核对当前分支」、桌面端工具运行期间插入消息与停止的底栏交接动效及多设备停止状态，以及展开折叠侧栏时的正文重排闪烁、气泡裁切与胶囊重影问题。Claude Code 任务清单投影与后台子代理续跑修复、Antigravity 额度查询加固及远程 `git.status` 扫描优化需要更新所属设备的执行服务。本版沿用协议 2.65 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.8 全面优化桌面端与移动端全量工具调用标题（覆盖 Claude Code、Codex、Antigravity 的双层灰阶层次、同名文件消歧、Claude Code `Bash` 描述优先、单行「已完成」静默与 iOS 窄屏省略），接入 Codex `commandActions` 结构化读／搜／列目录识别与语义图标，同时修复 Claude Code `~/.claude/skills` 发现与软链／frontmatter／感叹号误报以及桌面端存储清理按钮对齐问题。Codex `commandActions` 结构化识别、Claude Code 扩展图标分类及本机 Skill 发现与校验修复需要更新所属设备的执行服务。本版沿用协议 2.65 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.7 支持 Claude Code 后台任务与子 Agent 完成后的独立自动续跑轮次，新增工具组立方体图标并校准全套工具调用图标光学比例，全面优化桌面端欢迎流程、添加设备、设置面板、设备页与移动端审批固定底栏、窄屏适配和错误转译体验，同时修复 Codex 浏览器控制指令 `::browser-complete` 泄漏、Antigravity 换版登录态缓存及远程设备离线状态展示问题。Claude Code 自动续跑、Codex 指令过滤与历史工具分组、Antigravity 换版核验需要更新所属设备的执行服务。本版沿用协议 2.65 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.6 统一桌面端与移动端会话图标光学尺寸并扩展工具调用图标分类，将自动上下文压缩归入相邻工具组并保持单进度归属，优化桌面端与移动端长工具组虚拟化展开折叠性能及桌面端底部工具组展开时的贴底续流与限幅露出滚动，并统一 Claude Code、Antigravity 与 Codex 的单轮 Token 用量口径。单轮 Token 用量口径统一、扩展工具图标分类及历史窗口自动压缩分组需要更新所属设备的执行服务。本版沿用协议 2.65 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.5 在左边栏底部新增跨设备「额度」上拉面板，支持 Codex 订阅账号、Antigravity 系统默认 Profile 与 DeepSeek 余额（选择配置仅保存在本机），工具组自动合并紧邻的上方思考摘要并平滑过渡，Claude Code 多问题改为左右分页切换并支持多选。额度查询与实时推送、Claude Code 多问题交互需要更新所属设备的执行服务。本版使用协议 2.65 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.4 支持在 Claude 和 Codex Profile 中按模型配置推理档位。自动模式优先采用网关声明，缺少声明时采用运行环境报告。Claude Code 中断后可继续原会话，Codex 补报空闲会话恢复能力。相关功能需要更新所属设备的执行服务。本版使用协议 2.64 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.3 为自定义 Anthropic API Profile 探测可用的 Claude Code 权限模式、思考力度和 Fast Mode，并修复回复内容块、历史工具分组和旧思考摘要的显示。运行及历史修复需要更新所属设备的执行服务。本版沿用协议 2.63 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.2 为自定义 API Profile 提供 Codex、DeepSeek、Antigravity 和 Anthropic 图标，允许通过 HTTP 连接公网、局域网和本机 API 地址。使用本版自定义 API 配置需要同步更新所属设备的执行服务。本版沿用协议 2.63 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.1 支持只读导入 Antigravity 历史会话、实时显示 Codex 思考摘要，并将自定义 Anthropic API Profile 切换到官方 Claude Agent SDK。更新所属设备的执行服务以获得导入和运行时改进。本版沿用协议 2.63 和 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.10.0 新增自定义 Responses API 和 Anthropic API Profile，支持探测或手填模型 ID、自选图标，以及在所属设备上按需安装 Codex 或 Claude Code。新增 Profile 表单使用 Agent 下拉菜单。使用自定义 Profile 需要更新所属执行服务，协议为 2.63，数据库沿用 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.9.1 在所属设备执行服务升级时自动导入旧 Agent 登录配置，每个原 Agent ID 对应一条「系统」Profile。macOS 设备页各标签的主操作共用右侧位置。执行服务使用协议 2.62，数据库沿用 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.9.0 新增 DeepSeek Responses 接入和设备级多账号 Profile。DeepSeek 需要 API Key 及执行设备上的 Codex app-server。执行服务使用协议 2.62，数据库沿用 schema 17。GitHub Release 分发 Apple Silicon macOS 安装包。

v0.8.4 改善 macOS、iPhone 和 iPad 的对话动画与滚动，修复 macOS 会话分叉定位和外观主题卡片边框，并修复克隆后无法确认 Git 分支及 Codex 账号路由短暂故障阻止启动的问题。后两项修复需要更新所属设备的执行服务。执行服务沿用协议 2.61 和 schema 17。

v0.8.3 改善 macOS、iPhone 和 iPad 的对话、表单与导航，修复 Antigravity 登录状态、用量、介入回执和停止状态，并扩展 Skill 查找来源。运行时修复需要更新所属设备的执行服务。本版使用协议 2.61 和 schema 17。

v0.8.2 正式支持 Antigravity CLI 和会话内切换 YOLO，macOS、iPhone 和 iPad 在工具组中直接显示思考摘要。Antigravity 所属设备需安装并授权 `agy`，并更新执行服务。执行服务使用协议 2.60 和 schema 17。

v0.8.1 Beta 增加 Antigravity 官方单色图标。Mac App 与 Antigravity 所属设备的执行服务均需更新，执行服务沿用协议 2.60 和 schema 17。

v0.8.0 Beta 增加 Antigravity CLI 支持。请在会话所属设备安装并授权 `agy`，同时更新该设备的执行服务。GitHub 提供 Apple Silicon macOS 安装包，执行服务使用协议 2.60 和 schema 17。

v0.7.13 修复 Codex 在 MCP 服务启动失败时导致会话提前结束的问题，并改善 iOS/iPadOS 的会话标题间距和工具结果折叠时的阅读位置。执行修复需要更新设备的执行服务，沿用协议 2.58 和 schema 17。

v0.7.12 调整 macOS 对话的工具组标题，并在设备详情里显示 Tailnet 对端延迟和连接路径。更新 Mac App 即可获得这两项界面改进。执行服务沿用协议 2.58 和 schema 17。

v0.7.11 改善 macOS 与 iOS 的发送及介入当前轮动画，并修复本机执行服务重新连接和重启后的轮次恢复。执行服务沿用协议 2.58 和 schema 17。设备需更新执行服务才能获得重启恢复修复。

v0.7.10 增加 Codex 用量限制提示，改善发送后和长会话的底部跟随，同时纳入原生 iPhone 和 iPad 客户端。GitHub 发布 macOS 安装包。执行服务使用协议 2.58 与 schema 17。移动端的 Agent 设置和部分 Git 变更确认需要更新所属设备的执行服务。

v0.7.9 增加图片预览的旋转与独立缩放，简化 Mac 会话的发送失败草稿，并修复跨客户端更新执行服务后仍显示旧拒绝提示的问题。执行服务沿用协议 2.55 和 schema 17。更新 App 即可获得本版变更。该版发布时重新构建并签名了 worker，因此已安装 v0.7.8 worker 的设备会看到可用更新。两版的 worker 编译输入相同。

v0.7.8 改善多会话并行时的发送响应，支持回答 Codex 异步提问，并加快长会话加载。本机及远程设备需更新所属执行服务以获得设备端改动。新版执行服务使用协议 2.55，更新时备份并将数据库迁移到 schema 17。回退到只支持 schema 16 的执行服务需要使用迁移前的备份。

v0.7.7 加快长会话历史分页，改进全局搜索、设置、Goal 展开和更改侧栏，并修复 Agent 版本探测短暂超时导致模型目录不可用的问题。执行服务沿用协议 2.53 和 schema 16。本机及远程设备均需更新所属执行服务，才能获得设备端的分页优化与探测修复。

v0.7.6 改善 Skill 菜单筛选、Git 分支核对和长会话的设备响应，修复 Agent 安装探测阻塞状态读取、已有会话沿用过时配置及独立页面顶栏间距。执行服务沿用协议 2.53 和 schema 16。Skill 菜单与会话配置修复通过更新 App 获得；本机及远程设备均需更新所属执行服务，才能获得设备端的读取与核对优化。

v0.7.5 改进工具组的状态呈现和展开／折叠动画，清除 Goal 时平滑收起目标栏，并统一主窗口各页面的顶栏上边距。执行服务沿用协议 2.53 和 schema 16。这些界面改动通过更新 App 获得。

v0.7.4 调整 Goal 与待发送队列的布局，改进对话内的请求回执，并修复 Codex 导入接续及执行服务升级。执行服务沿用协议 2.53 和 schema 16。远程设备需要更新执行服务，才能获得设备端的导入与存储扫描修复。

v0.7.3 修复本机与远程执行服务的断线续接、提交核对、停止、队列和升级。新版连接恢复和目录分页使用协议 2.53，数据格式沿用 schema 16。远程设备需更新执行服务以获得完整修复。

v0.7.2 在对话中标记 Goal 自动续跑，并将每次带标记的续跑计为一个历史轮次。远程会话的分页变化需要更新所属设备的执行服务。执行服务沿用协议 2.51 和 schema 16。

v0.7.1 将 `/goal` 加入原生斜杠菜单。执行服务使用协议 2.51 和 schema 16。

v0.7.0 新增原生 Codex Goal 模式和界面缩放快捷键，并修复长工具结果折叠后的滚动范围。Goal 需要所属设备的执行服务协议 2.51，以及支持且启用了 Goals 的 Codex 运行环境。执行服务继续使用 schema 16。

v0.6.3 改善定时任务布局、队列编辑和会话归档反馈，并支持远程执行服务上传断线续传。执行服务沿用协议 2.50 与 schema 16。

v0.6.2 改善定时任务编辑和消息入队反馈，修复归档删除回执、Git 分支监控及 Codex 登录环境探测。执行服务沿用协议 2.50 与 schema 16。

v0.6.1 支持按设备设置归档保留期，集中显示定时任务所需的执行服务更新，并修复本机设备图的多余连接端点。执行服务支持经设备页确认后从 schema 15 备份并迁移到 schema 16。

v0.6.0 增加设备端定时任务，调整会话 Hooks 入口及审核界面，升级原生界面运行库，并改善停止回复和归档删除。定时任务需要所属设备的 worker 协议 2.50。更新执行服务时数据格式迁移到 schema 16。

v0.5.0 增加 Hook 批量信任与审查侧栏的键盘重排，统一原生配置字段、菜单、浮层与会话处理卡片，并修复全局搜索、首次 SSH 缩放、归档导航及历史加载。批量信任需要所属设备的 worker 协议 2.49，旧 worker 仍可逐项审批。本版沿用 schema 15。

v0.4.0 引入 Hooks 管理、远程文件上传确认与路径引用、空闲会话重新加载和设备菜单中的 worker 更新。执行服务采用固定 supervisor 与自动环境回收，移除旧强制处理页面；执行闲置20分钟、30秒扫描，等待原生后台任务最多保护24小时。归档释放原环境，自建worktree安全备份后回收并可恢复。新能力需worker协议2.48／schema15；旧存量缺失停止接纳字段仍按明确的手动迁移边界处理，不自动重放未知输入，不自动降级存储格式。

v0.3.5 增加原生 Mermaid 图表、Markdown 图片缩略图、会话窗口缩放、执行环境强制恢复，以及归档批量删除与带警告的强制删除；同时修复运行配置继承、文件链接定位、非 Git 目录更改视图及会话控件误触。归档运行环境回收与强制删除需要所属设备的新版 worker（协议 minor 44）；旧版或卡死 worker 的恢复可走独立恢复程序，仍需明确确认关闭范围和风险。恢复不自动续答或发送队列，项目文件不会回滚或删除，独立 Tailnet 节点不随执行服务恢复而关闭。

v0.3.2 修复长会话导入后无法接续的问题，正式导入完整历史并按需分页；已有部分副本可在原会话中“补全历史”，保留名称、配置和草稿。完整导入及补全需要更新所属设备的 worker（协议 minor 42）。同时增加原生 Markdown 文件预览、按设备创建工作区和会话读取状态，改善历史阅读、工具折叠与输入框动效。空白新会话默认沿用所属目录的当前 Git 分支；手动选择及未发送草稿继续保留。文件及 Markdown 关联资源仍由所属设备的 worker 按会话权限读取。

v0.3.0 增加归档管理与到期清理、执行服务阻塞恢复及子 Agent 消息分页，并同步跨客户端的完成提醒状态。归档保留期默认 30 天，可在“外观 → 对话”设置为永不；到期只删除 Shioji 记录与自有资源，项目文件保留。新功能需配套更新所属设备的 worker；归档和维护保护使用 schema 12／13，不能自动降级到忽略这些保护的旧版。

v0.1.0 及之后版本可通过 App 内更新；v0.0.1 没有自动更新入口，需要手动安装新版。设备负载、保持唤醒、端口转发与网页链接下载需配套更新所属设备的 worker；旧 worker 不提供这些能力。GUI 更新不自动升级远程 worker，也不停止独立执行服务或 Tailnet。端口转发当前仅传递 TCP 字节，不改写 HTTPS 证书、Host、Origin 或页面内绝对 URL；真实远程 SSH 与 Tailnet 对端的端到端验收仍待完成。

## 双远端与 TestFlight 发布流程

用户要求「push 双端」时，同步自建仓库 `origin` 与 GitHub `upstream`。用户要求「发 TF」时，向现有的 **Shioji Internal** 组分发 iPhone 和 iPad 的同一个构建。外部测试和 App Store 审核需要另外明确指定。

**CI 和发布都优先使用本机。** 按[本机发布手册](local-release.md)在 Apple Silicon Mac 上验证发布提交、构建、签名、公证和验收附件。本机条件不足时再使用 [GitHub Actions 自动打包](#自动发布)。

### 确定发布提交

1. 获取两个远端的最新引用，核对 `git status`、`git worktree list`、`git branch --no-merged main` 和 `git stash list`。检查本地改动的归属，避免把研究材料、临时构建或签名配置提交到 Git。保留用途不明的 stash。
2. 将实现提交到 `main`，推送两个远端。比较上一正式标签到当前提交的变化，核对 GitHub 最新正式版和 App Store Connect 最新构建号。同步更新 `VERSION`、`cmd/shioji-mobile/mygo.json` 的版本和 iOS 构建号、`CHANGELOG.md` 和本页，提交后再推送两个远端。
3. 在干净工作树运行 `bash scripts/local-release-ci.sh`。本机检查包含全量 Go 测试和远端 CI 的检查项。脚本通过后输出提交 SHA，使用 `git ls-remote` 核对该 SHA 与两个远端的 `refs/heads/main` 一致。提交变化后重新验证。
4. 本机 CI 通过后即可走本机发布流程，无需等待远端队列。使用 GitHub Actions 打包时，先运行 `python3 scripts/require-successful-ci.py --repo senshinya/shioji --commit "$(git rev-parse HEAD)"`，确认远端 main CI 成功。按所选路径完成检查后，创建匹配 `VERSION` 的附注标签并推送到两个远端。使用 `gh release create`，指定 `--repo senshinya/shioji --verify-tag`，正文复用变更日志。
5. 本机发布时先[上传附件到草稿并核对后公开](local-release.md#6-推送标签并发布)，取消该版本重复触发的打包任务，避免覆盖已验收的附件。选择自动打包时，等待 macOS 和 Android 发布工作流完成。
6. 下载并核对 DMG 的校验和、公证票据、自动更新归档的长度、SHA-256 和清单双签名。按[Android 验收步骤](android-verification.md#发布签名)核对同一 Release 的 APK。

### TestFlight 内部分发

- 已验证的路径是项目专用签名库、MyGo 签名 IPA、`xcrun altool` 上传和 App Store Connect API 分组。通常无需用户输入 Mac 登录密码。签名前先准备专用签名库，避免直接触发交互式 `codesign`。无需导出或替换用户证书。
- 发布机的专用目录是 `~/Library/Application Support/Shioji/Release Signing/iOS/0.11.3/`。`0.11.3` 是签名配置目录名，不随应用版本改变。保存用户原钥匙串搜索列表，仅在构建期间把项目专用库置于首位。配套凭据只在本机读取，禁止写入命令日志、仓库或发布产物。
- 构建 92 的原路径返回 `-25293`，同一签名库和同一配套凭据在隔离副本上成功。复用时在专用目录下创建仅本人可访问的临时目录，复制 `release-signing.keychain-db`，关闭交互提示，用 Security.framework 的 `SecKeychainOpen` 和 `SecKeychainUnlock` 打开副本。让签名步骤通过 `codesign --keychain` 明确选用副本。无论成功或失败，都要锁回副本，恢复并核对原搜索列表，清理临时目录。
- 在干净的发布提交上执行 `bash packaging/build-mobile.sh ios/arm64 -o "$PWD/build/mobile/release-$BUILD"`。检查 `ios-arm64/` 下的 IPA，核对 `codesign --verify --strict`、App Store 描述文件、`ai.shioji.mobile`、版本、构建号、arm64 和设备系列 1、2。iOS 与 Android 打包共用许可资源，需串行执行。
- 上传前查重。使用发布机现有的 App Store Connect API 配置，通过 `API_PRIVATE_KEYS_DIR` 指定密钥目录，运行 `xcrun altool --upload-app -f "$IPA" -t ios --apiKey "$KEY_ID" --apiIssuer "$ISSUER_ID"`。保留上传回执。上传超时先查询构建状态，避免重复提交。
- 按应用、平台、版本和构建号核对 Apple 返回的构建。待 `processingState=VALID` 且未过期，确认目标组为内部组，再将尚未分配的构建加入 `Shioji Internal`。从组的 `/v1/betaGroups/{id}/builds` 确认成员关系，并核对 `/v1/builds/{id}/buildBetaDetail` 返回 `internalBuildState=IN_BETA_TESTING`。只有这两项都满足，才报告已开放测试。

## 自动发布

GitHub 仓库：`senshinya/shioji`，本地 remote 为 `upstream`。`origin` 保持原地址。

- CI 在 Apple Silicon macOS 上测试 Swift 权限桥、MyGo 原生更新器和发布脚本，校验设计冻结与第三方许可，扫描源码及完整 Git 历史中的凭据，并构建开发包。
- `.github/workflows/release.yml` 在 GitHub Release **published** 时触发。只推 tag 不触发生产发布。手动触发会构建所选 commit 的版本，上传到该次 Actions 的临时构建附件；不创建或修改 GitHub Release。需要补建时，在最新工作流中将 `rebuild_tag` 设为已发布的原标签。工作流会核对该提交的主分支 CI，使用标签源码和原发布说明生成临时附件。下载并验证附件后，使用 `scripts/publish-app-update.py` 按原顺序上传。保留已有标签和已发布的二进制文件。
- CI 按提交保存 Go 编译／测试缓存，并复用相同源码和 Xcode 版本的 Swift 权限桥缓存。GitHub Actions 自动打包要求发布提交在 `main` 上的最新远端 CI 成功，并重新进行源码校验、构建、签名、公证和打包。全量 Go 测试在发布前本机运行。
- Tag 必须与 `VERSION` 对应。生产构建强制要求 Developer ID Application 签名、hardened runtime、Apple 接受公证以及 stapled tickets；没有降级到 ad-hoc / 未公证包的路径。
- 先公证并 staple App，再生成全量自动更新归档，然后生成、公证并 staple DMG。正式版本将 DMG、签名的 Android APK、两份 SHA-256 校验文件与 `Shioji-<版本>-darwin-arm64-<SHA256>.tar.gz` 上传到原 Release，两个 macOS 归档都上传成功后，再上传 `update-darwin-arm64.json` 和 `update-chromium-darwin-arm64.json`。归档按内容摘要命名，同一 Release 重跑也保留旧清单对应的归档。不创建额外 Release。预发行仅上传 DMG、签名 APK 和各自的校验文件，不向正式客户端发布更新清单。
- 正式打包检查 worker 的传递源码依赖与模块文件。输入沿用时，从 GitHub Release 复用同一 Go 版本构建的原始已签名 worker，以保留 BuildID。打包会核对归档摘要、Developer ID 和构建元数据，再将同一份 worker 放入两个 bundle，由 `cmp` 核验。

### macOS Artideck 可选 Chromium

DMG 和 Shioji 自动更新包使用系统 WebView。正式版在「设备 → Artideck」管理当前 Mac 的画板引擎。安装和更新只下载独立的 `Shioji Engine.app`，卸载只移除本地选择。下次启动时加载所选引擎并回收未使用的旧版本。引擎存放在 `~/Library/Application Support/Shioji/Chromium/v1`，不会写入 Shioji.app。后台检查遵循应用自动检查偏好，用户确认后才下载。

- `packaging/build-chromium-release.sh` 用固定 SHA-256 的 macOS arm64 CEF SDK 构建独立引擎和沙箱 helper，附带许可与致谢。引擎单独签名、公证并 staple，使用 `component-chromium-v1` 签名域和四段 Chromium 版本。应用校验归档签名、开发者团队、组件标识与包内版本。引擎进程通过私有套接字接收事件，使用匿名共享内存把画面交给原生侧栏。
- 只更新 Chromium 时，更新 `scripts/bundle-chromium.py` 的 SDK 版本和摘要，保持仓库根目录的 `VERSION` 与当前正式标签一致。在正式签名环境运行 `bash packaging/build-chromium-release.sh <空输出目录>`。核对 Apple 签名、公证票据、归档摘要、清单大小与组件签名。先向当前正式 Release 添加新摘要归档，再替换 `update-chromium-darwin-arm64.json`，保留旧归档、应用清单和 DMG。后续正式版需携带该版本或更高版本的引擎归档。
- 本地验证执行 `python3 scripts/bundle-chromium.py "out/Shioji Engine.app" -`。运行开发包时用 `SHIOJI_CHROMIUM_DEV_BUNDLE` 指定该包绝对路径。正式版忽略此变量。检查画板首屏、中键平移、⌘＋滚轮缩放、主题、刷新和预览，区分画板空白区域与播放中的交互内容。
- 钥匙串回归：CEF 预热时会初始化 OSCrypt。仅一次性画板引擎使用 `use-mock-keychain`，全局和画板请求上下文均保持空 `cache_path`，每个进程独占临时根目录。若引入持久化登录或浏览器资料，必须重新评估密钥保护。升级 CEF 时，在未授权引擎访问 `Chromium Safe Storage` 的测试账户中连续启动两次，再关闭常驻、按需打开画板，确认没有密码授权弹窗、没有新建引擎钥匙串项且画板正常显示。不要修改已有项目或权限。
- 常驻预热与手动恢复需要同时更新 Mac 客户端和独立引擎。旧版 v1 引擎没有 `ShiojiCEFPrepare` 时只常驻主进程。签名后运行 `python3 scripts/verify-chromium-renderer.py "<引擎路径>/Shioji Engine.app"`，确认首次导航前已有 Renderer、预热页没有传出画面，打开本机测试页后能绘制 JavaScript 指定的颜色。
- 用独立测试实例验证渲染进程退出后的恢复界面。重试应打开原目标，切换系统 WebView 只影响当前画板，打开下一张画板应恢复 Chromium。关闭常驻后确认按需加载仍可用。
- 已安装的引擎只接受更高的四段 Chromium 版本。同版本重打包不会触发更新，v0.27.6 使用 `158.0.8127.108`，可从 `156.0.8078.149` 更新。

## 首次配置 GitHub：只需在这台 Mac 的终端执行

工作流使用 GitHub 的 `release` 环境；已创建该环境。凭据输入不经过聊天、源码或提交记录。

最简单的入口：在 Finder 中双击 `packaging/Configure Release.command`，它会依次完成下方四步；在系统窗口确认，在终端隐藏输入专用密码即可。

### 1. 允许导出这一张开发者签名证书

```sh
python3 scripts/configure-github-release.py certificate
```

脚本自动选取本机唯一有效的 Developer ID Application 身份，只导出这一张身份。导出用随机密码加密，直接通过标准输入写入 GitHub Secrets，最后删除临时副本。原证书、私钥和钥匙串权限不变。macOS 可能要求本机确认；若返回 `-25308`，请在这台 Mac 本身的终端执行并允许系统提示，而非在无人值守或 SSH 进程中反复尝试。多张证书时用 `--identity` 指定公开 SHA-1 指纹。

配置项：`BUILD_CERTIFICATE_BASE64`、`P12_PASSWORD` Secrets，以及公开的 `APPLE_TEAM_ID` 环境 variable。

### 2. 给 Apple 公证创建一个专用密码

用所属开发者账户打开 [Apple 账户](https://account.apple.com/account/manage)，在“登录和安全”中创建 App 专用密码，可命名为 Shioji GitHub。它仅用于公证，**不是 Apple 账户的普通登录密码**。随后执行：

```sh
python3 scripts/configure-github-release.py notarization
```

按提示输入 Apple ID 邮箱和刚生成的专用密码；密码不回显。脚本写入 `APPLE_ID` 与 `APPLE_APP_SPECIFIC_PASSWORD` Secrets。现有本机 notarytool profile 继续留在钥匙串，不能直接给 GitHub runner 使用。工作流在构建前向 Apple 验证新配置。

全部配置完成、CI 通过后，再在 GitHub 的 Releases 页面发布与 `VERSION` 匹配的 Release。不要提前发布一个缺少签名凭据的正式版本。

### 3. 配置 App 自动更新签名

已有证书和公证配置无需重复操作。在这台 Mac 的终端执行：

```sh
python3 scripts/configure-github-release.py updates
```

脚本在 `~/Library/Application Support/Shioji/Release Signing/` 生成独立的 Ed25519 密钥对，私钥权限为 0600；私钥通过标准输入写入 GitHub `release` 环境的 `SHIOJI_UPDATE_PRIVATE_KEY` Secret，公钥写入 `SHIOJI_UPDATE_PUBLIC_KEY` variable。不会打印私钥或把它写入源码。重复执行复用原密钥，并核对 GitHub 已有的公钥；换电脑或丢失本地密钥时，会要求恢复原备份，不生成新身份覆盖远端。请安全备份该目录。**分发首个支持更新的 App 后不得重新生成密钥**，否则已安装客户端无法接受新签名。

首次需要手动安装带更新能力的正式版。之后递增 `VERSION`，使 Release tag 与之匹配。GitHub 最新正式 Release 上的更新清单和对应归档公开后，客户端便能检查到更新。只推 tag、草稿、失败构建和 Actions 临时附件不会发布更新。更新说明使用该 Release 的正文。代码需要先进入 GitHub 发布所选 tag 对应的提交；仅推送另一个 Git remote 不会更新 GitHub 工作流。

App 菜单和设置「关于」提供检查更新，自动检查默认开启、通常每日一次；下载后由用户选择稍后或立即重启。开发包无更新源；不可写的安装位置无法自动替换。更新包在 HTTPS 下载和 Ed25519 验证后，还核对 Developer ID team、Bundle ID、版本、Apple Silicon 架构与最低 macOS 版本。App 退出仍可被草稿保存失败阻止。

更新 GUI 不停止独立 worker 或 Tailnet 服务；本机 worker 继续按 `docs/local-worker-updates.md` 的安全空闲准入升级，远程 worker 仍需明确操作。首版不发布增量包，也不自动降级。

### 4. 配置 Android APK 签名

在装有 JDK 17 的发布机上执行一次。已有 Apple 签名和更新密钥时，只需执行这一项。

```sh
python3 scripts/configure-github-release.py android
```

首次配置在 `~/Library/Application Support/Shioji/Release Signing/Android/` 生成项目专用的 `shioji.p12` 和随机密码文件 `password`。请将整个目录加密离线备份。脚本将证书 SHA-256 写入 GitHub `release` 环境变量 `SHIOJI_ANDROID_CERT_SHA256`，通过标准输入将密钥库和密码写入同一环境的 `SHIOJI_ANDROID_KEYSTORE_BASE64`、`SHIOJI_ANDROID_KEYSTORE_PASSWORD` 两个 Secret。重新配置时复用同一把密钥。若本地备份丢失或指纹不一致，先恢复原始备份，否则已安装的用户将无法覆盖升级。

发布工作流用 JDK 17、SDK 36 和 NDK 28.2.13676358 构建非调试包。仅签名步骤接收 Android 密钥，使用 `apksigner` 替换中间包的调试签名。附件为 `Shioji-<版本>-android-arm64-v8a.apk` 和同名的 `.apk.sha256`，手机与平板共用。上传前复核签名、包标识、版本、调试标志和校验文件。签名失败或附件不完整时停止上传。手动触发工作流可在 Actions 临时附件中验收两端产物。

## 本机构建

完整的正式发布流程见[在本机发布 Shioji](local-release.md)，包括 Android、Linux、Mac 更新归档、Chromium 和 TestFlight。以下是单独验证 Mac 构建的最短命令。

发布前在 Apple Silicon Mac 上运行 Shioji 的 Go 测试。Codex CLI 需在 `PATH` 中，供真实 app-server 集成用例调用。

```sh
python3 scripts/bundle-diagram.py
SHIOJI_DIAGRAM_USVG="$PWD/build/diagram-runtime/usvg" go test -timeout 20m ./cmd/... ./internal/...
```

```sh
bash packaging/build-dev.sh
# 指定本机已有 Developer ID identity 和 notarytool profile 后：
# 另需 APPLE_TEAM_ID、SHIOJI_UPDATE_PUBLIC_KEY 与 SHIOJI_UPDATE_PRIVATE_KEY；
# 私钥从安全文件/CI Secret 注入环境，不要写在命令参数或 shell 历史中。
CODE_SIGN_IDENTITY='<证书指纹>' NOTARY_PROFILE='<本机公证配置名称>' RELEASE_TAG="v$(cat VERSION)" bash packaging/build-release.sh
```

产物位于 `build/release/`。构建不会启动或替换用户正在运行的 GUI、worker 或 Tailnet 节点。

## 图标

采用用户选定的 A「潮路」。`packaging/assets/Shioji-source.png` 是不改动的生成原图；`Shioji.icns` 是应用资源。原生转换脚本负责 macOS 轮廓与各标准分辨率：

```sh
swift packaging/make-app-icon.swift packaging/assets
iconutil -c icns packaging/assets/Shioji.iconset -o packaging/assets/Shioji.icns
```

主界面保持既定无 Logo 设计；图标用于应用包、Finder 和 Dock。

## 凭据检查

```sh
bash scripts/scan-secrets.sh
```

同时检查完整 Git 历史及当前受版本控制/未忽略的源码快照。2026-11-13 初始历史扫描发现一个旧局域网预览访问 key；已从当前文档移除并撤销，旧 key 的实际 HTTP 请求返回 403。`.gitleaksignore` 仅允许该已撤销凭据在单个旧提交中的精确 fingerprint，不放行新凭据、当前文档或其他文件。未发现有效 API key、token 或私钥。构建、预览、研究状态和签名材料仍被 `.gitignore` 排除。

历史文档文件名、冻结稿文字和真实签名/测试身份按仓库约束保留；生产 `cmd/`、`internal/` 和打包/发布脚本不使用旧产品名称。

参考：[GitHub 的 macOS 证书导入流程](https://docs.github.com/en/actions/how-tos/deploy/deploy-to-third-party-platforms/sign-xcode-applications)、[Release 触发事件](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#release)、[Apple 公证要求](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)。
