# AGENTS.md

## Product

Build a native macOS application for controlling parallel coding agents across multiple devices, using a self-contained Shioji worker on execution devices.

Add native iOS, iPadOS and Android (mobile and pad) clients for controlling the user's other Shioji execution devices. The mobile clients use the same device-owned workspaces, sessions and authorization boundaries.

The confirmed requirements are:

- Support direct SSH connections to devices.
- Embed a Tailscale node in the application so users can join a tailnet and add reachable devices without installing or running the system Tailscale client on the controlling Mac.
- Organize work by workspace. Each workspace belongs to exactly one device and can contain multiple folders on that device.
- Render agent conversations and working content natively, with t3code and Lody as interaction references.
- Initially support Codex through Codex app-server. Keep a clear extension boundary for additional agent harnesses.

## Project constraints

- Product name: Shioji (潮路 / しおじ); commands use `shioji` and `shioji-worker`. Preserve existing historical filenames and signed artifact identities rather than renaming them retroactively.
- Target macOS on Apple Silicon (`darwin/arm64`) for the desktop client and local execution. Remote execution devices also include Linux (`linux/amd64` and `linux/arm64`). Mac must independently add and control Linux devices over authenticated SSH. iOS, iPadOS and Android (`arm64-v8a`, `minSdk = 30`) are control clients. Intel Macs, a Linux GUI and Windows are out of scope. Minimum supported Apple OS versions remain undecided.
- Implement macOS, iOS, iPadOS and Android in Go with MyGo native UI (`github.com/egoist/mygo/ui`). Use Shioji's pinned MyGo v1.0.0-beta.12 source in `third_party/mygo`. Prefer its native text, Markdown, code and diff components. Use UIKit on Apple mobile and thin Android/Kotlin host plugins on Android for system navigation and platform controls. Keep the main interface native on all platforms.
- Use a complete, self-owned Go worker, including for this Mac as a local target. Do not require, bundle, install or invoke herdr-core as a runtime dependency.
- Embed official `tailscale.com/tsnet` behind the transport interface; its network work and lifecycle stay independent of UI rendering. Support authorized inbound and outbound connections without assuming the system SSH listener is exposed by the embedded node or automatically enabling Remote Login.
- Preserve the frozen design. Verify repository inputs with `python3 scripts/verify-design-freeze.py --repository`; the command without flags also checks the full local design archive.
- Keep confirmed requirements distinct from engineering defaults and unresolved choices. Research probes and mockups do not establish production support; implementation must validate the actual runtime and platform behavior.
- Keep the Git baseline focused as described in `docs/research/README.md`. Do not force-add local research archives, screenshots, reference captures, prototype tooling or generated state.
- Keep credentials, existing user nodes and device permissions intact. Joining a tailnet does not authorize control; additional node enrollment and execution access require the corresponding explicit user action.

## 局域网预览启动顺序

- Ryugi 的 launcher 可能在 `start` 时安装并切换到新版运行时。每次最后一次 `start --no-open` 完成后，运行 `python3 scripts/prepare-lan-preview.py --port <实际端口>`；该脚本按监听进程识别正在提供页面的版本，在主模块前安装 HTTP UUID 兼容补丁，不依赖已知版本的缓存路径。
- 补丁完成后再以实际局域网 HTTP 地址验证外层页面、嵌入画板、控制台及交互，之后分享链接。验证后不得再调用 `start`；如再次调用，必须重新修补、重新验证。回归检查：`python3 -m unittest scripts/test_lan_preview.py`。

## 发布

- CI 和正式发布优先在 Apple Silicon Mac 上执行。按[本机发布手册](docs/local-release.md)在干净工作树运行 `bash scripts/local-release-ci.sh`，核对通过的提交与双远端 main 一致，再构建、签名、公证并验收附件。本机检查通过即可发布，无需等待 GitHub 运行器。检查失败要排查并重验。本机条件不足时再走 GitHub Actions，自动打包仍要求对应提交的远端 main CI 成功。
- 发版前阅读 [双远端与 TestFlight 发布流程](docs/releases.md#双远端与-testflight-发布流程)。双端推送覆盖 `origin` 和 `upstream`。TF 使用项目专用签名库与 `altool`，优先复用已验证的非交互签名路径，避免请求 Mac 登录密码。核实 Shioji Internal 分组及 Apple 实际可测试状态后再报告完成。

## Implementation references

- Product and interaction specification: `design/spec.html`; shared menu geometry: `design/menus.css`.
- Implementation specification: `docs/ryugi/specs/2026-11-03-tahuna-implementation-design.md`.
- Agent model and adapter boundary: `docs/agent-model.md`.
- Shared device workspaces and independent client connections: `docs/multi-client-workspaces.md`.
- Linux execution devices, deployment and verification scope: `docs/linux-execution-devices.md`.
- Android mobile and pad architecture & specification: `docs/android-support.md`.
- Research conclusions and acceptance limits: `docs/research-closeout-2026-11-03.md`, `docs/live-acceptance-2026-11-03.md` and `docs/signed-acceptance-2026-11-03.md`. Read as needed; keep process logs and temporary acceptance status in docs rather than this file.

## Domain boundaries

- Device: a stable execution target, independent of its address or connection method.
- Connection: the transport and authentication used to reach a device. Direct SSH and tailnet connectivity must not create incompatible workspace models.
- Workspace: a named collection of folders on one device. Multiple workspaces may reference the same device.
- Folder: a device-scoped path. Resolve and validate it on the owning device; never interpret a remote path as a path on the controlling Mac.
- Agent session: a conversation and execution context inside a workspace, with an explicit working directory and harness identity.
- Parallel execution must not depend on which session is visible or selected in the UI.
- Workspace folder membership does not itself grant an agent access to every folder. Translate access and working directories through the selected harness's capabilities and permission model.
- A workspace's folder collection does not imply shared Git history. Preserve repository and worktree boundaries.
- Local and remote clients of device B use B’s same authoritative worker/state and stable device/workspace/session IDs. Installing Shioji locally on B must expose the same B-owned workspaces previously accessed from A. Each client lists only itself and devices it explicitly connects to; do not inherit another client’s connection list or replicate worker catalogs across devices.

## Architecture

避免过度抽象和过度防御。优先用直接、清晰的实现满足已确认需求；出现实际重复或明确扩展需求后再提取抽象。校验与错误处理应针对真实的输入、信任和故障边界，避免为假想场景堆叠接口、配置、重复检查或静默兜底。

Keep these responsibilities separate:

1. Native presentation: windows, navigation, conversations, input, approvals, changes, and execution status.
2. Application domain: devices, workspaces, folder membership, sessions, and persisted selection/layout state.
3. Device transport: direct SSH, embedded tailnet connections, authentication, and reconnect behavior.
4. Device worker: process/session lifecycle, app-server ownership, operation acceptance, persistent queues/events, device-local files/Git, and recovery.
5. Harness adapters: Codex app-server initially, with capability-based extension points for future harnesses.

The worker owns harness processes independently of GUI and SSH connection lifetimes. Run the Codex adapter within the worker and expose versioned normalized commands, events, and snapshots to the app over authenticated device connections. Keep app-server stdin/stdout as a dedicated pipe protocol, separate from diagnostic logs. Validate deployment, crash recovery, and request lifecycle; neither process persistence nor saved thread history guarantees recovery of an in-flight turn.

Multiple agent harnesses are a confirmed architectural requirement; Codex is only the first implementation. Keep a harness-neutral intermediate contract between the application/worker orchestration and concrete adapters now, rather than deferring that boundary until a second harness is implemented.

- The intermediate layer owns Shioji's commands, events, capabilities, lifecycle states, content, requests, usage and errors. It must not import a concrete harness or contain its protocol method names, wire structures, permission policies, executor types or error types. Do not reproduce Codex's protocol with generic names, or hide native payloads inside untyped maps to bypass this boundary.
- Each adapter translates in both directions: neutral commands/configuration into the concrete harness, and concrete events/results/errors into neutral semantics. Keep source request encoding and harness-specific recovery/history mechanics inside that adapter. Source identifiers may cross as opaque references scoped by harness and runtime; shared code must not parse them or infer semantics from their spelling.
- Shared worker orchestration depends on neutral interfaces and declared capabilities. Concrete adapters are selected only at the composition/registration boundary. Harness process/executor setup belongs behind the adapter; the worker retains authoritative operation acceptance, persistence, queues, execution ownership and safety checks.
- Capabilities describe the actual adapter/runtime/model support. Unsupported steering, planning, history operations or configuration choices must be explicitly unavailable; never emulate one operation with another silently. Harness names, icons and model labels are catalog data for generic UI rendering, not hardcoded Codex branches in shared presentation.
- Avoid a speculative universal plugin framework or implementing additional harnesses without a concrete requirement. This limits abstraction size; it does not weaken the required neutral boundary. The implemented boundary and verification criteria are recorded in `docs/agent-model.md`.

Run agent tools against the workspace's owning device. The exact remote app-server supervision and transport strategy must be validated before implementation; the UI must not assume the agent runs on the controlling Mac.

## Embedded tailnet

- Embedded connectivity must work without shelling out to a system `tailscale` installation.
- Integrate `tsnet` behind the device transport interface within the Go application. Keep its lifecycle and network work independent of UI rendering.
- Treat the embedded application node's identity and authentication as separate from any system Tailscale installation.
- Show recent RTT for remote devices in compact device rows. In device details, show the active Tailscale path and the DERP region name/code when relaying. Keep current measurements distinct from last-known samples and unknown/offline values; do not present unknown latency as zero. Use the embedded node APIs, never the system CLI. Do not infer DERP use merely from a configured/home relay, and do not substitute local-to-DERP latency for end-to-end peer RTT. Account for direct, DERP, peer relay, and unknown paths using actual reported observations.
- App-local tailnet connectivity is not system-wide routing. All application connections to tailnet devices must use the embedded transport or an explicitly implemented bridge.
- Joining a tailnet does not automatically authorize SSH, deploy the Shioji worker, or install/authenticate Codex on peers. Check device readiness separately.
- Device discovery must respect the embedded node's actual peer visibility and access policy. Do not require an administrative API token just to connect to a known peer.
- Persist node identity securely and keep credentials, private keys, and authentication URLs out of logs.
- Tailnet 节点由本机独立网络后台服务持有，不由 GUI 或执行 worker 持有。关闭窗口、退出 App 或更新 worker 不得停止节点及入站 TCP 转发；App 仅订阅状态、提交明确操作和请求私有 SSH 桥。暂停／退出网络由用户显式控制，恢复原节点身份，不自动重新授权。网络服务与执行服务分别注册，执行服务的“登录后启动服务”开关不控制 Tailnet。

## Native UI and UX

Avoid unnecessary secondary labels and descriptions. Let the layout do the explaining

### 图标与中英文对齐

- 图标按钮的命中区域、图形槽位和实际笔画边界分开处理。本项目紧凑按钮为 28 px，图形槽位为 16 px；同组图标统一线宽、实际可见高度和视觉中心，不能仅凭相同 SVG viewBox 或元素宽高判定已对齐。
- 图标紧邻文字时采用共同的文字基线及字体度量，不用整行盒子的几何中心代替字形中心。拉丁文参考大写字高（`H`），中文参考实际系统回退字体的汉字可见字面（`国`）；中英混排按汉字字面校准，保留文字原有基线与行距。这里的 `H` / `国` 是本项目的测量策略，不是外部规范指定的固定字形。文件／Skill 候选行的图标可按实际名称的 `Font.InkBounds` 校正字面中心。行内标签的文字必须使用稳定基线：拉丁字母统一按包含大写字高与下伸部的 `Hg` 字面留白，中文按 `国`；不得按每个名称的笔画包围盒上下移动文字，否则 `check` 与 `design` 会因是否有 `g/p/y` 而错位。图标保留共同槽位，并用实际名称验证。
- 多行任务、菜单与工具行的图标/状态点对齐第一行文字，不对齐整段高度。复用 `internal/ui/typography.go` 的 `inlineFontMetrics`、`inlineSymbol`、`inlineIconText` 和使用同一度量的 `statusDot`；使用原生 `Font.InkBounds`，不按单个文案堆叠 padding 或 `translateY` 魔数。
- 独立图标在按钮内居中，文字旁的图标按字面光学校准；同组需要的光学修正统一写入图标路径或公共排版计算，不因 hover、选中、状态变化或 Shimmer 改变位置。
- 核对亮暗模式、中文、英文、混排与多行的真实原生截图，检查笔画而非只看布局框；同组可见高度、中心和首行对齐误差控制在 1 逻辑像素（DIP）内，并保留相关原生回归检查。
- 参考：[Apple SF Symbols 的字体尺度与光学对齐](https://developer.apple.com/design/human-interface-guidelines/sf-symbols)、[Apple 自定义符号的基线和字高导引](https://developer.apple.com/documentation/uikit/creating-custom-symbol-images-for-your-app)、[W3C 对拉丁与表意文字基线度量的说明（工作草案）](https://www.w3.org/TR/css-inline-3/#baseline-metrics)。借鉴其排版原则，原生界面仍使用 MyGo，不引入 CSS/WebView。

### 设置

- 设置使用独立原生窗口，分为外观、消息输入、通知、快捷键和关于。侧栏分类切换保持即时，不加内容动画或选中底色移动；内容顶部不重复“设置”总标题、分栏或“当前 Mac”。
- 设置与主窗口共用红绿灯位置；设置侧栏贴边铺满窗口高度，采用平面底色和右侧分隔线，不使用内缩的圆角浮动外框。保留控件内缩、图标与文字左对齐，搜索紧接窗控区域。设置行以水平分隔线组织，不加整组外框或底色；选择器右端、开关右端和分隔线右端对齐。
- 开关采用无阴影灰阶胶囊，系统通知总开关使用相同样式。主题选择保留正常文字颜色，仅用中性边框和对勾表示选中，不依赖原生 Selected 覆盖文字颜色。
- 外观预览使用真实 Markdown 与当前文字配置；消息输入页不重复静态输入框示意。设置即时持久化，当前设置窗口必须显示保存失败。快捷键保持原生输入、选区和 IME 行为，并拒绝冲突。
- 前台通知默认开启，保留用户明确关闭的选择。系统通知须经 macOS 授权，按真实生命周期事件发送；历史重放、停止和补到的用量事件不产生完成通知。通知处理不依赖窗口可见或重新绘制，保留对象与去重记录须有界。

- 设备 Agent 行点击后进入完整配置页，替换当前设备详情内容，不在列表下展开或增加子级缩进；左侧设备列表保持固定。配置页从右侧滑入，返回时向右滑出并恢复设备页；返回不丢弃未保存的当前 Agent 草稿。配置按“常规、模型、MCP、高级”排列，MCP 位于模型之后、高级之前，仅在设备设置展示。MCP 列表使用 Tab 的剩余高度，超出后内部滚动，不沿用模型的 3.5 行上限。添加和编辑留在该 Tab 内，底部操作固定；横向切换与选中标记同步移动，不做淡入淡出。配置直接写入所属设备的 Agent 原生配置，核对修订版本并保留未编辑的私密值；不覆盖项目／策略配置，不因改配置停止当前回复。

### 配置组件

- 设置、设备、欢迎与添加设备流程复用 `internal/ui/configuration_forms.go` 的表单行、文本／多行输入、选择器、分组标题与操作按钮，以及共用的灰阶开关；排版数值集中在 `configuration_layout.go`。保留原生输入焦点、选区、IME、撤销和密码行为，不建立通用表单描述／验证框架。
- Tab 统一使用 `configuration_tabs.go`。横向标题下的内容（包含表单、状态与错误，共用的取消／保存操作保持在切换区外）以及账号/API 分段选择所关联的完整表单按项目顺序作为整体左右滑动，选中线／底色连续移动，使用 260 ms EaseOut，不用透明度切换；设置侧栏的纵向分类保留同组的原生交互与样式，但即时切换内容和选中态，不加位移动画。首次展示不播放切换动画；减少动态效果时立即切换。快速反向选择承接当前位移，旧页退场期间不可交互；选中底色绘制在所有文字下方。
- 动画不重置配置草稿、不发起或取消授权、不影响后台任务。实际高度的动画只有一个负责者，避免内容页与外层折叠区叠加缓动。
- 工作区主目录与附加目录均提供文件夹选择入口。本机使用系统目录选择器；远程使用由所属 worker 提供列表的原生弹窗，不打开控制 Mac 的文件选择器。目录导航只滑动列表，标题、路径栏与取消／确认操作保持固定；空目录可选，失败保留返回和重试。取消不改草稿，迟到结果不得跨设备、连接或草稿回填。详见 `docs/directory-browser.md`。

### 会话分叉与历史修改

- 分叉创建独立会话；修改历史用户消息则在原 SessionID 重新开始，替换该消息及后续对话。保留原普通草稿、手动名称、启动目录和暂停的待发队列，不自动回滚文件或创建 Git worktree。修改首条已发送消息后重新生成自动标题，后续消息修改不触发命名；新标题返回前保留旧名称，并沿用既有标题切换动画。
- 用户消息下方右对齐排列编辑、复制和发送时间，复用回复 footer 的灰色文字、图标与间距；操作行不进入正文选区，发送时间使用 worker 持久化的接纳时间，历史缺失则显示未知。历史消息在原位展开独立编辑框，保留附件；底部 composer 与普通草稿保持独立可用。展开和收起使用真实高度动画，保持编辑消息的阅读位置。原位编辑底部仅保留取消与回车图标确认按钮，不展示说明文案。确认后编辑框立即以真实宽高动画收回为修订消息气泡，与后续消息的顺风散沙退场同时开始；原生内容从左向右风化为细颗粒并向右飘散，不做整块模糊或水晕。最后颗粒退场后再收拢高度，完整退场结束时显示“进行中”并提交重开；减少动态效果跳过碎散。历史 reset 与新输入到达之间保留本地修订消息气泡，新消息承接原消息的阅读锚点。分叉放在回复底部复制右侧、时间与用量之前；所选回复之后的内容先渐隐，分叉视图承接同一回复的位置，避免空视图和默认滚动到末尾。新分叉的预填内容只能来自与 worker 确认的源 ThreadID／revision 对应的不可变历史前缀，并由正常权威加载更新。发送待确认时锁定历史编辑区，失败恢复原内容和编辑草稿。源协议只有轮次边界，轮次内的 Steer 追加消息不能冒充可单独截断的消息。
- 所有历史操作由所属 worker 接纳，持久化稳定操作标识，重连只查询，不重发未知输入。每次实际提交历史替换（含已保存 fork 的继续完成）都重新核对 revision、执行目录、Git、配置及附件；旧线程迟到事件不能恢复被替换内容。
- 保留历史按 worker 拥有的轮次顺序与归属确定，不按消息落盘位置截断，以保留前轮迟到输出。历史替换事件必须同步清理各客户端关联的 items、turns、requests 与 plan。
- 工具历史默认折叠与滚动位置重置分开处理。后台初次／再次加载历史不得释放当前阅读锚点；仅实际切换会话时重置旧滚动状态，分叉和历史修改再交接到指定消息位置。

### 执行服务升级改造

- 用户最终选择直接采用 Lody 的升级、停止与回收机制，接受其对未登记进程的覆盖边界；不为此另造独立会话宿主、事件缓冲交接协议或完整后代追踪架构，也不把补齐未登记进程作为交付门槛。闲置环境到期主动回收，常驻 MCP／Node 进程存活本身不判为执行繁忙；保留真实活动轮、未决输入、待处理请求的业务保护，以及已登记范围的准确身份核对，不按进程名称扩大终止。
- 用户已确认：借鉴 Lody 改造 worker 升级链路后，完整移除上一轮新增的后台环境处理页、强制恢复页及所有相关入口，包括设备页“查看阻塞”、执行服务“强制重启”、会话菜单和待核对面板的“强制关闭运行环境”。不以隐藏到高级菜单的方式保留原流程，不再要求用户选择会话环境、PID 或进程组来完成常规升级。
- 页面和入口移除必须与可替代的后台升级／恢复链路一起交付，不能先删 UI 后留下无限“等待空闲”或失去恢复入口。简化呈现不等于删除进程归属、单写入者、持久化回执和会话恢复证明；旧版首次迁移及未完成历史恢复记录也必须有接续路径。
- 采用 Lody 的闲置回收机制，Shioji 参数按用户确认设为 20 分钟闲置、每 30 秒扫描；已报告的原生后台任务仍保护至闲置 24 小时。活动轮／请求／未决输入等业务守卫保持有效，不以 OS 进程仍存在替代实际工作判断。用户已确认归档也回收运行环境：会话归档被所属 worker 接纳后立即启动该代次 app-server、exec-server 及已登记所属工具的退出，不等待闲置超时或归档到期；工作区归档覆盖其中全部会话。保留历史、草稿、文件与恢复标识；回收待办持久化并与归档接纳一致提交，恢复或阅读归档不自动重启环境、续答或发送队列。不扩大到其他会话，不要求用户选择 PID。
- 该机制已接入源码，正式设备部署与验收另行记录。既有故障记录和历史规格保留，避免将旧实现说明当成必须继续保留复杂页面的产品约束。

### 运行环境升级

- 安装变化只刷新所属设备的模型与能力目录，不中断正在执行的会话。当前轮的停止、Steer 与核对能力以实际会话进程为准；下一轮与队列配置按新目录核验，闲置会话接续新版前仍须确认没有活动轮、待处理请求或后台工具。
- 已选模型下线时保留原选择、普通草稿和队列，不自动切换默认模型。仅将不可用的模型名标红并禁用发送，不额外展示提示条或按钮；保留模型菜单入口，悬停说明原因，颜色变化复用现有动画；新配置通过验证后才接纳下一轮，历史重开也在提交截断前重新校验实际目标进程。

### 输入框引用

- `@` 在当前工作区所属设备搜索文件；已有会话只使用其已接纳目录。读取和预览由 owning worker 处理，不在控制 Mac 解析远端路径。选择后保存不可变快照，发送与队列保留选定内容；不得因目录变化扩大既有会话的访问范围。
- `/` 是跨 harness 一致的 Skill 菜单入口。目录与实际支持情况由所选 harness 提供，选中后保存 typed SkillReference 与所属设备／工作区／harness；具体命令语法和原生 skill 输入由 adapter 翻译，不拼入共享正文或解析 opaque ID。
- 文件与 Skill 选中后在触发位置形成“图标＋名称”行内标签，参与原生光标、整块删除、换行和撤销；不另起输入框上方的引用条。草稿、队列编辑和已发送消息保留引用位置，重开历史与分叉不得丢失；历史原位编辑使用独立的引用草稿，允许增删引用，不改动底部普通草稿。正文选区与整条消息复制包含标签名称。位置属于中立的输入展示数据，不传给 harness。
- 候选列表过滤时保留同一弹窗与既有结果，异步刷新不反复播放开合动画；旧查询回调不能覆盖新查询或重新打开已关闭弹窗。
- 候选列表保留输入框焦点，Enter／Tab 选择、方向键导航、Esc 关闭，IME 组合不触发选择或发送。异步文件／Skill 结果不得污染其他会话或抢回用户后来转移的焦点。标签与弹层复用既有灰阶密度和实际高度动效，尊重减少动态效果。详见 `docs/composer-references.md`。

### 界面行为

- 主窗口内，首页和会话页的顶部间距为 8 DIP，并排会话加载页和更改侧栏沿用会话页的间距。其他独立页面的页头距窗口内容区上沿统一为 24 DIP。设备详情、Tailnet、设备 Agent 配置、工作区设置和会话 Hooks 原有的窄窗布局保留 8 DIP。
- Target the confirmed workflow: individual developer workflow, one focused session with background agents, optional two-session viewing, light/dark system appearance, keyboard-first interaction, next-attention navigation, and this Mac as a local execution target.
- 首次使用以无侧栏整窗显示设备 → Agent → 工作区初始化，采用已确认的 560 DIP 居中内容区。上下步与完成进入首页使用左右滑动，不做淡入淡出；其他展开与控件动效复用设置页／设备页。只有 owning worker 接纳 Agent 配置与工作区后才完成初始化，不创建空会话，保留首页草稿；旧客户端状态不因升级强制重新初始化。
- After setup, app startup opens the same full-page draft composer as New session and Cmd+N. Workspace-specific plus actions open that page with the owning workspace selected. Do not open a creation modal or create an empty runtime session just by entering the page.
- Serve design previews on the local network only. Do not publish designs or enable cloud relays; project-level artifact auto-publishing must remain disabled.
- The user wants no logo in the application UI. Use a restrained, cool monochrome appearance with macOS-like neutral surfaces. Do not use gray-green surface tints or blue selection fills; selected states must remain neutral.
- Keep branch information at the top-left inside the message composer, below pending actions and queued turns. Truncate long branches with the full value available on hover. Home places a searchable branch picker and an adjacent 新建 worktree checkbox in the same position. The checkbox controls isolated Git worktree creation inside the current workspace; it does not create an application workspace. Preserve branch and worktree choices per workspace. Existing sessions can switch branches only when idle and connected, with no pending requests; never switch an active agent’s branch or silently relocate an existing session. Repository state, checkout conflicts, and actual worktree creation must be confirmed on the owning device. Branch choices belong to that device and execution directory, not to all folders in a workspace; changing the main repository resets the home base branch to a valid repository default. Removing a primary folder must persist its replacement so readding it does not silently promote it. Do not repeat directory metadata or offer a directory picker in composers; new sessions inherit the workspace main and additional directories.
- Confirmed branch-switch behavior: treat changing a branch as a mutation of the actual shared checkout, including the main working directory. Navigating between sessions never checks out a branch. Home branch selection records draft intent; validate and perform any required checkout on the owning device at accepted submission time. Block switching if any session sharing that checkout is running, awaiting approval/answers, holds a dispatch reservation, or has indeterminate execution; switching and queue dispatch share the same worker validation/serialization boundary. Initially require a clean index and working directory, including untracked files, when actually changing branches; do not apply that restriction to ordinary same-branch submissions. Never auto-stash, force checkout, reset or discard changes. Preserve history and original launch context; other idle sessions whose accepted branch no longer matches become contextChanged, pause queued dispatch, and require explicit confirmation before continuing. Offer waiting or explicit new worktree creation for parallel branches, without silently relocating an existing session. Detect terminal/agent-initiated Git changes and revalidate context; Shioji's locks cannot prevent external Git commands.
- Workspace folders must not take space from the left session list. Manage the main and additional directories through the workspace menu/settings. Persist an explicit workspace main folder and Git default; new sessions inherit these actual values, while existing sessions retain their accepted launch context. Keep session navigation in the sidebar rather than duplicating it in a top task-tab strip. Sidebar scrollbar tracks and corners have no fill or border; only show the thumb while scrolling or dragging, fade it after idle, and keep the scroll gutter stable.
- Use design/menus.css as the shared popup density layer: action menus use 26 px rows, 13 px labels, 3 px outer insets, 14 px icons and neutral keyboard focus. Information popovers use compact 10 px insets with readable 18 px metadata lines. Permission choices align names, explanations and checkmarks in stable columns. Use the shared choice-controls adapter for workspace, device, appearance and review-file choices; hidden native selects retain form values, while custom listboxes handle visible interaction and keyboard focus. Run and model menus scroll vertically only; dividers must stay inside their scroll container and long model names wrap.
- Keep the toolbar workspace popover compact: 26 px directory and management rows, 3 px outer insets, and no separate tall management footer. Truncate long directory names with full paths on hover, and scroll large folder collections within the popover.
- The user selected Lody as the UI reference. Consult its actual interface and current component/token source for geometry, density, conversation rhythm, and composer treatment. Default to a focused conversation with optional changes UI; file/diff review keeps the conversation alongside it. Preserve this project's monochrome, no-logo, no top task-tabs, and sidebar-folder constraints over conflicting reference details.

- Use workspace as the primary unit of navigation. Show the associated device where users choose or inspect a workspace.
- Home focuses on starting work: one prompt, the workspace selector integrated into a centered contextual heading, branch and Git mode at the top-left within a compact composer sharing the conversation composer surface, and a combined run-configuration control plus an independent Permission control in its footer. Avoid a separate administrative title row with a detached workspace picker, oversized empty textarea, or an extra visible shortcut caption. Preserve the existing sidebar instead of repeating task lists or recent-task cards in the main home area. A workspace determines its device; do not offer an independent device override that contradicts workspace ownership. Keep the bound device visible in the home toolbar, including narrow layouts.
- Preserve the unsent home prompt while switching workspaces or visiting existing sessions. Preserve each workspace's Git mode separately, derive the execution directory and additional directories from that workspace, validate paths on its device, and keep home drafts independent from existing session drafts. Existing sessions retain their accepted execution context; rendering workspace changes must not silently expand a running session's access. Create a session only from an accepted nonempty submission, then clear that home prompt and focus the new session. Disconnection, unavailable runtime, missing workspace/directory and IME composition must not create or replay a task; keep editable drafts and provide the relevant setup/reconnect action.
- Do not add a duplicate All Tasks destination or task-table page. Keep every unarchived task, including completed tasks, in its workspace sidebar and use global search for cross-workspace discovery. Keep 待我处理 as the attention shortcut; when nothing is pending, retain the current view and draft and show a brief empty-attention message.
- Keep active sessions and requests for user input easy to find while other agents continue running. Workspace groups may collapse but must retain an attention cue; navigating to a pending request expands its workspace.
- Use T3 Code as a reference for workspace/thread navigation and pending-input placement, while retaining the Lody visual geometry and this project's explicit visual constraints.
- Put the embedded node's global Tailnet state in device management. The current device menu has one 设备详情 action that targets the bound device; global management remains in the sidebar's 设备 destination, without a redundant 管理连接 action in the popover. The current device menu shows that device's connectivity and readiness; do not show unrelated Tailnet state for local or direct SSH sessions. Do not reserve a sidebar footer row for global network status.
- Separate execution approvals from Codex questions. Dock all pending questions at the bottom of the message area, above the independent message composer, with an explicit submit action and optional custom answer when supported by the request. Keep a lightweight source event at each request’s original position in the conversation. Clicking a pending source opens the corresponding request in the bottom pager. After confirmed submission, keep only the 已处理 marker at that original position and append a separate answer-result component at the current transcript position, after any intervening messages. Store that result as an ordered item so live updates and reopened history have the same chronology; do not expand answers beneath the original source. Keep the normal message composer available at all times; unanswered questions do not block sending ordinary messages. Selecting an option alone must not send it.
- Use the existing approval card as the visual baseline for both approvals and questions: a neutral gray surface, 12 / 14 px insets, a clear compact heading, a white content area, and left-aligned actions at the bottom. Dock pending execution approvals above the composer too; keep one-time allow and deny separate from question submission. When approvals and questions coexist, share one pager while retaining their independent lifecycle and attention states. Keep a lightweight source event for approvals as for questions; after confirmation, mark the original source handled and append the result component at the current transcript position.
- Combine all pending questions in a session into one bottom pager across requests, with one item visible, previous/next controls, and a current/total position. Hide pagination for a single item. Preserve page, collapsed state and per-question drafts across navigation; selecting or typing does not turn the page or submit. Initial questions open only when following latest and not composing. Later arrivals append without replacing the current question, forcing scrolling, or stealing focus. Attention navigation opens the first incomplete question, or targets submit if all drafts are complete. Submit all answers for the current request together; remove only that request's pages and retain the rest. Bound the question body height and scroll within it so the ordinary composer always remains visible.
- Include checkbox styling for multi-select capability examples. Preserve multiple selections and custom answers across disclosure and navigation; gate real harness integration on the pinned request schema rather than assuming the prototype multiple flag is a Codex wire field.
- Support multiple question types within a single request and multiple requests pending concurrently. Submit a complete answer set for one request without resolving other requests. Keep the pager dock visible above the composer after ordinary messages are sent; its collapsed header provides the compact pending-question entry.
- Keep answer drafts keyed by request, question, and session, preserve them across navigation and disconnection, and disable submission while offline or already submitting. Record the submitted answer in the conversation without marking the task complete. Resolve or invalidate pending forms using actual harness request lifecycle events, including serverRequest/resolved, rather than treating them as ordinary chat messages.
- Device management uses a searchable device collection and a persistent selected-device detail view. Keep connection metadata, runtime readiness, and related workspaces in that view. Use the full available height: the title and add-device menu belong in the window toolbar, and Tailnet is a selectable entry in the device collection with its own detail view. Do not stack a full-width network section above the device browser. Use one add-device menu for SSH and Tailnet. Offline peers retain their last known information and cannot be made ready merely by retrying.
- Allow only one right sidebar. By default, show the Changes file list or selected file diff above and structured Tasks below; users can merge them into one icon-tab group or split them again by dragging either view icon. Selecting a file or the explicit Review action shows its diff inside that same sidebar, alongside the original conversation; never open an additional reader column. Put a Back control at the top-left of the file view to return to the Changes list, retaining the sidebar width.
- Keep draggable 28 px icon tabs with centered 16 px glyphs in sidebar group headers. Dropping a view icon beside the other group's icon merges them, selects the moved view and retains file/scroll state. In a merged group, dragging either icon over the lower body shows a neutral translucent split preview; only releasing there moves that view below the other. New splits default to equal upper/lower heights, and the preview matches that half-height destination; subsequent divider drags remain adjustable and persisted. Escape or release outside valid targets leaves the layout unchanged. Keep this scoped to Changes, structured Tasks, Subagents and Background tasks within one sidebar. Persist grouping, view order, merged selection and lower section height as client layout state. Split groups have independent scrollports and a draggable horizontal divider; animate actual lower layout height on split/merge and plan arrival/removal so the upper section follows in sync. File transitions stay inside their own group while view tabs and the sidebar refresh/close controls stay stationary. Tasks are read-only projections of structured harness events, not checkboxes for the user to complete or steps inferred from prose.
- For a fresh work-bearing session, default the same right sidebar to Subagents above and Background tasks below, with Changes and structured Tasks retained as icon tabs. Each work view owns its list, selected detail and scroll; new work must not steal an existing view. Reuse the current whole-page horizontal transitions and actual-height split/merge animation. Keep work metadata/output separate from the parent transcript, lifecycle and usage; parent completion does not complete its children. Read only known owning-worker work. Show individual Stop only for a validated per-work capability, never substitute parent interrupt or a guessed process ID. Active work retains checkout/runtime ownership and blocks unsafe history restart, runtime replacement and worker stop/update; loss of observation uses the existing managed-generation stop-proof boundary.
- Keep task content compact: omit the header's aggregate progress ratio and generic explanatory copy. Show actual task states; active tasks use the same green breathing dot as the reply footer, pending tasks a gray dot and completed tasks a gray check. Apply Shimmer only to active task text and the running footer label, respecting Reduce Motion.
- On desktop, the right sidebar is an independent full-height window column: its divider runs from the window top to bottom, and its own Plan/Changes header aligns with the conversation toolbar. Allow dragging the left divider to resize it, follow the pointer immediately and persist the chosen width within the available layout bounds. End the conversation toolbar at that divider. Keep the current-device button before the conversation's sole sidebar control, inside the conversation column; it must not move into the right sidebar. The left navigation keeps its existing inset card appearance.
- The reply's View changes action and the toolbar sidebar action open the same inspector with identical width and styling. Do not add separate split-conversation or Tasks buttons to the conversation toolbar. Open and close parallel viewing through session context menus; narrow layouts switch conversations through the session list. Select Tasks within the sidebar itself. Changes, file diffs and Tasks share one drawer at narrow widths.
- When opening a file, slide its Back control, filename and diff body in together from the right; on Back, slide them out together to the right. Keep the sidebar divider, refresh and close buttons stationary. Retain the Changes list underneath throughout the transition, progressively covering or revealing it rather than clearing it on click; keep the departing file above the list so their text never overlaps. Respect Reduce Motion.
- Distinguish device connectivity, session execution, and approval state. A disconnected view is not evidence that a remote task stopped or failed.
- Display structured messages, tool activity, changes, and approvals from harness events rather than reconstructing them from terminal text.
- Keep plans outside the reply stream, in the optional right sidebar beside Changes. Plan example fixtures are allowed in the design preview; do not imply they are live events or mandatory in every turn, and keep fixture/disclaimer copy outside the task panel. In the real app, render steps and any supplied explanation from the pinned harness’s explicit structured plan events, never infer them from prose or add explanatory filler. Hide the task view for sessions with no plan and retain each session’s own latest plan.
- The user selected Lody’s run-menu organization after reviewing actual interfaces. The composer footer has two configuration entry points: independent Permission on the left, combined Agent/model/effort run configuration on the right. Keep visual and keyboard order consistent. The run control shows Agent, model and effort, plus compact Plan/Fast indicators only while enabled. Use a 240 px neutral menu, 4 px outer padding, 28 px rows and a 9 px radius. Align setting names on the left and current values on the right; disclose Agent, model and effort in side submenus, with Plan and Fast as direct toggle rows beneath a divider. Do not add Role, model cards, an effort slider, reset actions or a second external Plan toggle. Only home can select the harness; existing sessions display their fixed Agent without a disclosure arrow. Select and display the concrete default model instead of adding a 默认模型 option; use the harness-reported default in the real application. Agent, model and effort use the same color and weight in the summary. Preserve full model names in the choices and on hover for truncated current values. Keep the main menu open after changing a setting so the next setting remains accessible.
- Preserve configuration and ordinary drafts independently per session, and copy home configuration only on accepted creation. Fast and effort are separate dimensions; obtain their actual availability from the pinned harness's model catalog. When switching models, remove unsupported controls and normalize incompatible selections to valid defaults; never leave a stale active Fast marker or unsupported effort. The prototype catalog and capability overrides are illustrative, not a promise of live model support or pricing. Keep permission names visible, including the default; do not collapse them to an unlabeled icon.
- Permission offers Read only, Default, Auto Approve and YOLO in the prototype. Keep Auto Approve (automatic approvals inside the configured sandbox) distinct from YOLO (no sandbox or approvals); do not conflate a disabled approval prompt with unrestricted filesystem access. Real mappings and managed restrictions must use confirmed harness capabilities. Changing a picker must not resolve already pending approval or question requests.
- Put Plan mode in the combined run menu on both home and session composers, with an accessible checked state and independent draft/session persistence. This controls the next submitted turn’s collaboration mode and is distinct from the inspector that displays a structured execution plan. Do not retroactively modify an active turn or claim a runtime mode change without harness confirmation. Plan and Fast use small neutral switches and appear in the summary only while active. Keep Permission visible as its own named control. Support hover and click disclosure, ArrowRight to enter a submenu, ArrowLeft/Escape to return, Up/Down/Home/End to browse, Enter/Space to select, and Escape to close with trigger focus restored. Hover must not steal keyboard focus. Keep menus in the top layer, clamp them to the viewport and flip submenus to the left when needed; if neither side fits, show a replacement view with Back. Long option lists scroll and long names wrap. Narrow composers may place run configuration and Permission on their own row, with attachment and send below.
- Home and conversation composers share the same theme background, border and shadow, including focused states. Primary send, queue and stop controls share a 28 px circular target and 20 px SVG slot; use a substantial send arrow and a filled rounded stop square, rather than undersized thin glyphs.
- Omit provider names, avatars, timestamps and running labels above assistant replies and continuation paragraphs. Keep one quiet footer at the end of each turn: live work and elapsed working time while running, then a small green check and 本轮完成, followed by confirmed duration and per-turn token usage when finished. Completion must be explicit; do not use a clock icon for a finished turn. Keep waiting, stopped, failed and disconnected states distinct; unknown usage is not zero. Retain each completed turn's summary when a new turn starts. Show input, output and cached token counts directly in the footer, in that order, rather than a single aggregate. Keep usage figures as plain text without a click popover or hover feedback. Cached input is a subset of input; never add it twice. Missing individual fields remain unknown even when other counters are reported. Never substitute session/context totals for per-turn consumption. Only the current live clock may tick, without rerendering reply content or stealing focus. Real status, duration and usage must come from confirmed lifecycle/usage events; prototype acknowledgements and metrics are simulated.
- Group consecutive tool calls within a session. Keep the latest group expanded until subsequent visible non-tool content arrives, including accepted user messages, requests, activity and nonempty agent prose; collapse it once without deleting calls or outputs. On macOS, inserting a user message into the same active turn preserves the preceding group's current disclosure. An explicit insertion positions the conversation at the measured end in the first frame that displays the message. Tool completion, late output, unsent drafts and invisible placeholders do not themselves collapse or reopen a group. Calls after visible non-tool content start a new expanded group. Preserve manual disclosure choices during updates; on actual session entry fold historical groups and expand only the latest connected, active group with unfinished calls and no following content. Keep one stable disclosure heading with the tool count and any known unsuccessful count. For a running group, show its green dot, phase and elapsed time in the folded heading or below the calls when expanded. Sweep the entire row that contains the green dot and respect Reduce Motion. End the tool connector at the last call. Finished groups keep a command icon and their known outcome in the heading. The reply, compaction or request dock takes over live status when applicable. The existing return-to-latest control carries offscreen progress. Derive grouping from structured, ordered events with stable identities. Details: `docs/agent-model.md` and `docs/message-area-motion.md`.
- Use a minimum 11 px for functional captions, timestamps, counters, scope metadata and tool results; keep the existing 12 / 13 / 14 px form, navigation and reading tiers. Separate dark card surfaces from inset answers and popovers with distinct neutral luminance steps. Keep metadata legible on normal and selected rows, with gray-only selection and keyboard focus.
- Keep reply components on one 8 px spacing rhythm, with their container owning the gap; do not stack paragraph, tool-group, card and footer margins. Use compact 8 / 10 px padding for the changed-file summary while preserving readable body leading and separate turn spacing.
- Extend the conversation scrollport to the pane bottom so the right scrollbar reaches the window bottom alongside the fixed composer. Reserve the measured height of the entire bottom dock plus reading space in the transcript; keep the latest content visible as questions, queues or multi-line drafts change height. Preserve bottom following only for readers already at the bottom.
- Keep unfinished streamed content readable. Preserve selection and scroll position; follow new output only when the user is already following it.
- Preserve logical text selection across virtualized row unmounts using stable item IDs and text offsets. Extend the native component interface where needed; do not keep the entire history mounted as a workaround. Constrain each native list’s height so virtualization remains effective.
- Use standard macOS keyboard navigation, focus behavior, menus, text selection, copy/paste, and accessibility semantics.
- 动画必须流畅自然、有迹可循：通过连贯的空间关系与状态过渡，让用户看清内容从哪里来、发生了什么变化、将去往哪里。保持焦点、阅读位置和操作响应稳定，尊重系统“减少动态效果”设置；不以装饰性动画干扰阅读或掩盖真实执行状态。
- 消息区动态元素的出现、消失及状态替换必须有连贯过渡，覆盖已有消息内部追加的文件、图片、补丁、工具结果、请求回执和底栏信息；不能仅依赖整条消息的入场动画。高度变化必须参与真实布局，与后文及滚动同步；子元素已有高度动画时不得再叠加外层缓动。既有文本不随增量重新渐显，历史加载、重连水合及虚拟列表重新挂载不重播入场，减少动态效果沿用简化过渡。检查清单与回归见 `docs/message-area-motion.md`。
- 会话活态指示器交接遵循连续单一实体原则：任意时刻至多存在一个活态绿点，禁止双绿点重叠或零绿点空窗；所有新指示器必须源自现有指示器并继承其呼吸相位与运行时钟，不凭空出现或消失。同位交接（底栏、折叠工具组、空思考、独立压缩之间）保持绿点原地不动、仅变化文案在原位渐隐渐现；跨行交接（工具组展开／折叠、折叠工具组转正文底栏、压缩／思考落定交回底栏或新建空思考）由整条指示器（绿点、状态文案与计时）从原位置连续移至新位置并在途中替换文案，原位行先让出活态元素再渐显已完成图标与文案。不变部分（绿点、计时与相同阶段文案）保持不透明并通过宽度或位置动画平滑移动，不做渐隐渐显；文案槽增长时立即外推、缩短时待旧文案淡出后再回收宽度并保留自然最小宽度，杜绝 `…` 截断与尾字裁切。折叠工具组结束活态时在同一尾部槽位先隐后显并收拢 `>`；`AlignItems(Baseline)` 行内不得插入无文字占位盒引起基线抖动。移动／展开期间暂停离屏扫光 Shader（防纹理重分配与裁切），落定后短时长平滑恢复以防单帧亮度跳变；减少动态效果直接切换终态。公共过渡原语集中在 `internal/ui/indicator_motion.go`，60Hz 像素级回归见 `internal/ui/indicator_handoff_test.go`。
- Keep repeated work lists compact: single-line 32 px desktop device rows. Put collection controls in the window toolbar rather than repeating a large page heading. Stack each complete question above a full-width answer or vertical option list, with submission in the card's bottom action area. Do not squeeze questions and answers into separate columns or turn long choices into narrow chips. Keep short fields compact; long answers grow to a bounded height and scroll. For large option sets, offer explicit expansion and preserve the selected option when collapsed.
- Align navigation counts in one right-aligned column with shared font metrics and tabular figures. Use stable columns for file addition/deletion counts, including an invisible empty deletion slot when it is zero.
- Keep status indicators at their original compact size (4 px in the session list); do not enlarge them to improve visibility. Keep session status indicators saturated and legible against both the normal and selected sidebar surfaces. Use distinct light/dark semantic colors rather than muted decorative tints; keep surface and selection colors neutral. Distinguish completed and paused sessions with simple shapes, without pulsing or glow.
- Minimal visible copy does not remove accessible names for icon-only controls.
- Conversation scrollbars use the same transparent-track, idle-hidden thumb treatment as navigation. Their scrollports span from the window top to bottom, including behind independent toolbars and beside the composer; header surfaces and hit targets leave each scrollbar gutter clear. Keep initial messages below the relevant headers and notice, retain bottom-following and history-reading behavior in single, parallel and review layouts.
- Keep a compact conversation tick rail at the left edge of the message pane only for histories with at least four sent user messages. Highlight the current reading position, allow jumping to a message, and fan out the three neighboring ticks on each side on hover with a delayed prompt/reply preview. Match the user-selected rail geometry: 10 px pitch, 2 px line height and 6 px resting width; the hovered tick is 26 px, with adjacent distances 1 / 2 / 3 using 20 / 14 / 10 px, then returning to 6 px. Never expand neighboring ticks to equal lengths. Hover never changes reading position or steals composer focus. Keep the rail outside the scrolling transcript and hide it when a narrow pane cannot fit its reading gutter; queued drafts and agent-only continuations do not create ticks.
- Composer defaults: Shift+Enter inserts a newline, Enter sends or queues, and Cmd+Enter steers an active turn (sends normally when there is no active turn). These bindings are adjustable in Settings with conflict prevention and persisted preferences. Preserve IME composition, offline guards, independent question forms, and empty-draft behavior; Enter on an empty draft must never stop an agent. Do not show composer keyboard captions or shortcut badges in sending menus and tooltips.
- Keep queued turns in a compact disclosure attached to the top of the composer, separate from sent history. Start expanded; preserve each session's expansion and edit state. Running with an empty draft shows Stop; a nonempty draft shows Queue, with Steer and Stop available in a small action menu. Steer does not discard the queue or resolve pending questions. Edit one queued item in the composer, retaining and restoring any displaced draft. Stop and reconnect never silently drain or delete queued turns. Advance only from confirmed runtime lifecycle events; demo completion controls belong to the preview host, not the product.
- Use progressive disclosure for detailed paths, network diagnostics, raw logs, and harness-specific settings.
- Preserve device/workspace/session context across navigation and reconnects.
- Keep an icon entry for the current device in narrow conversation toolbars.

## iOS / iPadOS 界面与交互

移动端以 Shioji iOS／iPadOS 画板（`shioji-ios-reference`）为视觉与交互验收基准，参考 [LodyAI/lody-ios 的 AGENTS.md 及其链接规范](https://github.com/LodyAI/lody-ios/blob/09fcb6f551c19c1e483f7e7b17ffa29bc4ef8663/AGENTS.md) 和同版本的原生实现。会话区的元素、文案、展开折叠、实时追加和读写行为以 Shioji Mac 端为准。下列规则适用于界面源码、组件调用方、预览夹具和验收。改动前核对对应画板状态、Mac 端当前行为及上游视觉细则。

### 原生组件与页面

- 移动端公共组件的抽取与维护以当前原生 App 为基准。页面骨架、按钮、平铺行、表单、分段与面板复用 `cmd/shioji-mobile/components_ios.go`。浅深色语义色、触控尺寸及 MyGo 动效集中在 `appearance_ios.go`，由 Go 向 UIKit 提供共用的画布、侧栏和标题样式。原位面板共用 180 ms 高度与位置过渡，连续布局与开关使用同一无回弹弹簧。导航、工作表与返回手势由 UIKit 驱动，移动端同时尊重系统和 App 的减少动态效果设置。
- MyGo 承载会话列表、正文、输入框、审阅与其他业务内容。系统 Tab 栏、页面导航和手势优先使用 MyGo 已接入的 UIKit 能力。iPad 系统双栏、系统搜索、工作表、Liquid Glass 和滚动边缘效果按设计使用 UIKit；MyGo 的系统接入不足时，在该控件或宿主补齐 UIKit 实现。自有会话页标题区遵循安全区，兼顾 iPad 窗口控制和 iPhone 屏幕圆角；其他页面复用导航栏。工具栏仅在其页面居顶时显示。
- 带导航栏的移动页面只保留一个页面标题。正文直接进入内容；需要说明所属设备、会话或路径时复用紧凑的上下文文字，内容分组使用次级标题。配对和核对主机身份的操作固定在底部安全区，表单随键盘避让并保留滚动。分段控件用紧凑的可见底板，点击区域至少 44 pt；归档、全文搜索和会话导入复用搜索输入样式。
- App 自绘区域按画板落实字级、字重、颜色、间距、圆角、分隔线、图标和浮层材质。MyGo 默认样式有偏差时，通过组件参数或自绘校正。系统控件按目标系统版本核对原生外观与行为；如系统差异影响画板里的布局或交互，记录对应场景，设计如需调整先确认。
- 文字使用系统字体，代码与技术元数据用系统等宽字体；通过语义字级支持 Dynamic Type，图标按钮有 VoiceOver 名称与至少 44 pt 的触控范围。中英文案及系统授权提示进入各自 String Catalog，使用系统复数和格式化规则。保持系统安全区、键盘避让、文字选择和减少动态效果。
- 采用固定 Ink、灰阶选择面和语义前景色，App 自绘深色画布为 `#111113`。仅用状态色表达有意义的状态，例如 diff 增删、警告与错误。设置和设备页用平铺行与从文字列开始的细分隔线；表单标签与值行内对齐。可选值带低强调的尾部箭头，固定值不带箭头。需要独立选择页时，新建会话的选择器可用系统 inset-grouped 样式。
- 导航行在目标页打开时保留选中，跟随返回过渡取消选中，手势取消时恢复；立即执行的操作行随触发解除高亮。由同一原生导航宿主管理页面、工作表和返回；通知、深链接、文件预览都校验目标归属，文件预览的路由占用保留到该预览真正关闭。

### 首页、设备与自适应分栏

- iPhone 首页顶部为工作区胶囊、系统集成搜索和视图菜单。胶囊保留完整工作区名的无障碍读法，视觉上单行截断；展开搜索时让出顶部空间。底部用系统 Tab 栏和独立撰写操作，iOS 27 用 prominent action 且保留系统收缩行为。Shioji 将上游 Schedules 的位置用于「设备」；会话、设备、设置分别保留自己的根页面，详情覆盖整个 Tab 栏。连接反馈与工作区身份分开。
- iPad 横屏常规宽度用系统双栏，主栏以 320 pt 为参考，保留会话列表、选中态与底部操作；会话在详情，改动和文件预览进同一个可关闭检查器。竖屏和窄窗按可用宽度折叠主栏，紧凑宽度用原生页面或工作表呈现检查器。交互调整窗口尺寸时保留当前宿主，结束后再转移页面，保持会话、列表位置、选中文件及草稿。
- iPhone 与 iPad 复用同一平铺会话列表、搜索和归档入口。左上角可选全局视图或单个工作区；只有全局视图的分组菜单提供「按工作区分组」。首行使用常规字重，前置状态标记与 Mac 侧栏一致。单条会话通过状态点和无障碍描述传达待处理状态，折叠分组可保留汇总数字；第二行仅在有可显示的工作区、分支等元数据时出现。分组标题可折叠并吸顶，由下组接替；按渲染后的 header 位置更新原生边缘效果。置顶会话单独成组，搜索覆盖当前允许访问的会话。归档从视图菜单进入，左滑操作需再点击。若支持关联会话，以明确的来源关系分组，子项跟随父项，折叠保留最紧急状态；资料缺失或循环关系不能吞掉行。
- 设备列表和详情区分连通性、主机验证、Worker 就绪与 Agent 就绪。添加方式从同一个入口选择，核对主机身份再建立信任。断线时保留所属设备、上次确认时间、上下文与可编辑草稿；设备或会话切换后丢弃旧范围的迟到结果。上次读取的目录、模型、权限和状态可供阅读，提交仍依赖 owning worker 的当前确认。

### 会话、审阅与输入

- 会话自有紧凑标题区，工作区与设备摘要在标题同一行靠右排列，按文字基线对齐；iPad 摘要仍可进入所属设备详情。输入框上方省去重复的设备按钮。正文用系统 Markdown 与代码字体，阅读区参考 16 pt 边距；用户气泡右对齐，直接展示消息及其附件，气泡下方右对齐显示编辑、复制和发送时间。操作图标紧凑排列并保留至少 44 pt 的触控范围。历史编辑在原位展开；分叉从回复底栏或会话操作直接发起，回执待核对时在原处提供查询与继续完成入口。历史编辑、分叉和复制沿用 Shioji 的原会话、草稿和授权语义。历史或重连水合保留阅读位置，只有实时可见尾部流式更新。
- 会话区沿用 Mac 端 `internal/ui/transcript.go`、`internal/ui/view.go` 与 `docs/message-area-motion.md` 的有序投影、工具组展开折叠、实时追加和阅读锚点。工具组标题和审批来源行采用紧凑内边距。工具组沿用 Mac 的 11 pt 组头、16 pt 图标槽与 8 pt 明细行间距。移动端展开轨道内缩 10 pt、止于最后一个调用图标，命令和输出共用距组头 34 pt 的文字列；普通命令的运行阶段和完成结果由组内状态行或组头统一呈现，单条命令保留失败原因。运行阶段与计时共用文字基线，数字使用等宽字形。会话首行图标和绿／黄状态点共用 16 pt 图形槽，按笔画和字面校准中心。回复和仅有工具输出的轮次都按复制、分叉、信息、完成时间、用时排列，工具轮次的复制来源为该轮已有输出。回复底栏按图标与文字的可见边缘对齐间距，完成时间与耗时独立排布，用量通过信息按钮按需展示。文件改动由会话的改动入口统一进入列表，再打开对应差异；iPad 审阅时保留会话可见。原生预览的复制、分享、缩放或保存依实际资源能力提供。
- 计划与任务、子 Agent 和后台任务集中在右上角「会话活动」。详情使用原生页面，子 Agent 和后台任务的状态、输出及对应工具记录只在活动详情显示。主会话保留对话、普通工具记录和本会话的待处理请求。
- 「计划与任务」中的计划步骤和本轮活动共用平铺行的图标槽、文字列和分隔线。待答面板展开时以向下箭头表示收起；「暂不选择」只折叠当前面板，保留待答状态和已填答案，可从折叠栏或正文来源继续。
- 用户消息底栏保留编辑、复制和发送时间，归档消息省略编辑。已结束的 AI 回复保留复制、分叉、用量入口、完成时间与耗时，当前轮内显示实际回复状态。受能力或状态限制的动作置灰，历史缺失值显示破折号。用量按输入、输出、缓存命中展示所属轮次的独立计数。
- 审批、权限请求和问题在所属会话或子 Agent 的可收起面板处理，不建立独立请求页。「待我处理」和正文来源记录直接展开对应请求，普通草稿保持独立。命令审批按钮来自具体请求的决策目录，同一组按钮平分宽度，窄屏可换行。权限选择器的名称、说明和作用域沿用 Mac 端。确认后原来源转为已处理，结果按接纳顺序追加。未确认的发送始终保留待核对状态，恢复连接只查询结果。若支持系统通知、Live Activity 或分享扩展，入口绑定准确的设备、工作区、会话和请求；扩展只持有必要的无凭据快照并交由主 App 的普通接纳路径处理。
- 新建与会话共用一个原生 composer；空闲收为 Glass 单行，编辑时展开，Agent 标志在两种状态间连续移动且只显示一次。保留独立 Permission 和组合运行配置入口，已有会话的 Agent 固定；模型、推理、Plan、Fast 按所属设备的实际能力显示。发送和加入队列沿用 Mac 端的同一上箭头，按实际动作设置无障碍名称。运行时有文本就进入队列／Steer 选择，空草稿只通过明确点击停止按钮触发停止。软件键盘 Return 插入换行；硬件键盘沿用 Shioji 发送规则并保留中文输入法组合。上下文动作使用独立的紧凑胶囊，窄宽度逐步收起次要标签，完整值与入口仍可访问。
- iPhone 的新建会话为整页推入，iPad 使用原生表单工作表；紧凑排列工作区和适用的分支／worktree。执行设备由工作区决定，表单省去独立设备行。输入框工具行的附件和发送按钮触控区采用相同的左右内边距。上下文单选一次展开一组；选择与搜索有自己的焦点，使用同一个键盘布局管理方。切换上下文、离开页面或后台返回保留草稿；只有首条非空输入被 owning worker 接纳才清空草稿并进入新会话。
- `@` 文件和 `/` Skill 使用贴合键盘的原生候选区，层级导航有返回，筛选保留编辑焦点，候选行不截获输入。引用以内嵌标签保留在草稿、排队及已发送气泡中；始终区分显示文本和 adapter 的原生输入。任何扩展类别或快捷指令都需有实际支持，设备和工作区范围内的候选缓存仅用于显示。
- 设置页直接使用平铺语义组，基础偏好在设置，远程 Agent 与运行环境配置随所属设备。列表可先显示最后一次接纳的快照；写入前核对当前归属和修订版本。私密值不进入列表或缓存，保留未编辑密钥，提交后清除编辑器中输入的值。

### 移动端验收

- 使用 `packaging/build-mobile.sh ios/simulator` 构建移动端。移动端不内置 macOS 执行服务或后台宿主，也不从移动端远程安装、迁移或升级目标 Mac 上的 Worker；目标 Mac 缺失或版本过旧时提示在目标 Mac 上安装／更新 Shioji 后重新检查，已绑定设备添加连接路径时只接受原 Worker 身份。
- 用生产控制器和确定性的设备、Worker 与 Agent 夹具建立可独立复位的原生离线场景。覆盖共享控件的各个宿主，测试从明确场景入口开始，等待可观测状态，避免固定延时。保留系统签名与模拟器隔离，验收不要使用用户凭据、生产设备或云连接。
- 首轮原生实现覆盖会话列表、会话与输入框，以及 iPad 双栏。每个页面按画板对应的 iPhone 或 iPad 尺寸、内容、主题和状态截取原生截图，并排核对 App 自绘区域和系统控件。重点检查标题与返回按钮的间距、浮层遮挡与材质、键盘避让、分栏折叠及选中态。修正可见偏差后再标记视觉验收通过。
- iPhone 和 iPad 都检查浅／深色静态状态、原生返回手势、搜索和键盘、窄窗切换、审阅与断线保留。动态交互提供原生录像，另外核对中文、英文及混排对齐和 IME。HTML 画板可验证布局与演示路径，模拟器验收用于原生渲染、手势和键盘，真实设备接纳另行验证。

## Conversation protocol

- Prototype fixtures are illustrative rather than live runtime evidence. Candidate component styles require user selection before adoption; freezing reference materials does not approve every historical variant.
- Use the pinned Codex contract in `design/protocol/codex-0.166.0/`, accounting for all item, request and notification types. Schema presence does not establish feature enablement or stability; adapters must follow the actual device runtime version and negotiated capabilities.
- Render Skill and file references as compact neutral capsules. Skill references use a visible Skill marker and the skill name, with no dollar sign; file references use the file glyph and filename. Align their height and radius, keep references at their native inline insertion positions with ordinary text, truncate long names and expose the complete name/path on hover.
- Keep Markdown rendering, tool grouping, diff statistics and state aggregation distinct from protocol item types. Deltas update their existing item, and final item/completed payloads are authoritative; do not render both raw and normalized responses as duplicate messages.
- For this snapshot, ordinary tool/requestUserInput questions have no explicit multi-select field. Use MCP array/enum forms for the protocol-backed multi-select example. Respect isBlocking for agent execution while leaving the ordinary composer available, and use serverRequest/resolved for request invalidation. Async agentMessage questions have no JSON-RPC requestId and need a separate answer path.
- In permission requests, keep the permission subset choices separate from grant lifetime. Use the actions 允许本轮 and 允许本会话 to choose response scope turn/session; do not present lifetime as another permission checkbox. Preserve the selected subset and emit only granted permissions in response previews. Keep radio and checkbox geometry isolated from generic text-input styles.
- Keep review interactions faithful to the protocol: mark original request sources handled and append confirmed results in chronological order, retain numeric/boolean form types, validate all supplied fields, and preserve selected permissions plus deny constraints in entries profiles. Scope labels belong to actions. Do not hide Permission on narrow layouts.
- Token usage last means the latest request. Only compose a turn aggregate from a same-thread baseline before turn/started and the matching turn/completed event; otherwise keep the latest-request label and do not invent completion or duration. Compute diff counts and approval file targets from the associated data, never fixed sample labels.
- Preserve native-content boundaries for arbitrary MCP results and UI resources. Provide media/resource/JSON/unknown fallbacks; do not assume an unlimited catalog of provider-supplied business cards or silently embed external HTML.

## Reliability and verification

- 消息区交互验收必须提供原生视频，不能只给静态截图。按改动覆盖展开、折叠、快速反向、展开与折叠状态下新增内容，以及工具、正文、用户插入、请求和压缩之间的状态交接；涉及长列表时，还需覆盖离屏返回、切换会话与结束状态。亮暗主题都检查，保留动作时间线，注明数据夹具、录制方式与真实运行边界；分享前在验收页完整播放视频并检查暂停、跳转和最终状态。

- Keep network operations, process I/O, and expensive parsing away from the UI thread.
- Bound retained output and rendering work. Avoid rebuilding complete conversation history for each streamed delta.
- Distinguish queue (next turn), steer (guidance to active work), and interrupt (cancellation request) in the domain and capability boundary. Do not silently implement steer by cancel-and-restart. Keep user drafts until acceptance is confirmed; an accepted steer is not proof that the model already acted on it.
- Reconnect and resume without silently replaying user prompts or commands. Preserve source session identifiers and distinguish interruption, transport loss, failure, and completion.
- Keep authentication and host verification explicit in the connection layer. Never disable SSH host verification as a convenience default.
- Use the current official Codex app-server documentation and the schema for the pinned version when implementing the adapter.
- Verify lifecycle and protocol behavior with focused integration checks: concurrent sessions, device disconnection, reconnect, pending approval, cancellation, and interrupted streams.
- Verify visible UI on macOS, including Chinese input, text selection, long conversations, keyboard focus, and multiple active agents.
- Report the checks actually performed and unresolved limitations. Mockups and written designs are not evidence of a working runtime integration.

## External documentation

- Codex app-server: https://learn.chatgpt.com/docs/app-server
- Embedded Tailscale: https://tailscale.com/docs/features/tsnet
- MyGo: https://mygo.egoist.dev/docs

- T3 Code navigation: https://github.com/pingdotgg/t3code/blob/main/docs/user/thread-sidebar.md
- T3 Code pending input: https://github.com/pingdotgg/t3code/blob/main/apps/web/src/components/chat/ComposerPendingUserInputPanel.tsx

- Tailscale connection types: https://tailscale.com/docs/reference/connection-types
- Tailscale ping observations: https://github.com/tailscale/tailscale/blob/main/ipn/ipnstate/ipnstate.go
