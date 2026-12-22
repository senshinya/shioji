# Harness 中立模型与适配边界

Shioji 提供 Codex、Claude Code、Antigravity、deepseek 和自定义 API Profile。独立内存驱动用于多 harness 契约测试。本文的接口说明以实际 Worker、adapter 和目录能力为准。Codex 的协议依据为 [冻结 schema](../design/protocol/codex-0.166.0/inventory.json) 和[官方 App Server 文档](https://developers.openai.com/codex/app-server/)。

Codex adapter 启动时检查当前安装导出的协议形状和实际能力，不再按单一 CLI 版本白名单拒绝正常升级；0.166.0 保留为冻结录制基线，0.167.0 已通过真实 App Server 集成测试。缺少可选能力时显式关闭，必需上下文／安全契约不兼容时拒绝启动。详见 [本机版本与更新](local-worker-updates.md)。

消息来源由执行设备的 worker 标记。Codex 按实际协议支持发送 `turnTrigger`，区分用户输入、定时任务及自动唤醒、Agent 委派及回调。恢复续接省略来源，操作回执仍以原输入 ID 关联。创建线程时，支持 `threadSource` 的运行环境会收到普通或受管子会话标识。

Codex 按线程记录运行中实际报告的模型、推理强度与服务档位，分别显示在轮次用量和子任务详情中。模型改道只更新对应的执行记录，保留用户下次发送的配置。MCP 启动通知按线程、环境和服务名归并。正常启动不创建会话记录，仅在启动失败或需要重新登录时显示提示。重试期间保留警告，恢复或取消后原位更新并隐藏。历史中的启动中、已就绪和已取消提示也不显示。无所属线程的事件不写入会话，原始错误信息不进入提示。

受管父会话通过 `orch_send` 续派任务时，worker 保存接收方的完整原文。Codex 在沙箱内直接接收续派原文，避免只读会话因无法申请 MCP 审批而读不到消息。仅在接收方已使用完全访问权限（`yolo`）、纯文本续派消息的引用更短时，才可用 `orch_inspect` 的 `messageRef` 读取。读取受接收会话身份、操作交接状态和消息来源限制，不确认子任务结果。首次委派、命令、Skill、附件和人工编辑后的队列项保留原文。未配置读取服务或已知服务不可用时直接发送原文。

运行边界已由用户确定：采用自有完整 worker，取消 herdr-core 依赖。Codex adapter 位于 owning device 的 worker 内；客户端通过版本化 worker 协议接收中间结构，不自行持有远端 app-server 连接。

首期执行设备限定为 macOS。最新可行性实验见 [macOS worker 技术验证](macos-worker-research-2026-11-03.md)；研究夹具与当前生产实现分别验证。

## Claude Code 运行与恢复

受管 CLI 和 TypeScript Agent SDK 分别固定为 2.1.321 和 0.3.321。恢复前在目标账号的原生历史中核对会话是否含有效对话记录。切换运行环境时若原绑定缺少历史，worker 可在提交新输入前通过已有的上下文交接流程创建新线程。普通恢复缺少记录时返回错误，不重发输入。收到原生历史或配置写入丢失通知时，按所属会话提示磁盘空间或配额问题，保留已经确认的轮次结果。

## Claude Code 订阅账号

Claude Code 同时提供系统默认 Agent（`claude`，复用本机 `~/.claude` 凭据和配置，不读写 macOS 钥匙串）与隔离订阅 Profile（通过「新增 Profile → Claude Code → 账号授权」创建，仅设置字面 `CLAUDE_CONFIG_DIR` 隔离凭据、配置与会话，不改写 `HOME`）。两种订阅形态均与 Codex、Antigravity 一样复用内置目录、账号检测与按需安装的受管 Node.js + 官方 TypeScript Claude Agent SDK（`agent-runtimes/`，多个 Profile 共享）。运行环境缺失时，未登录入口显示「安装并登录」并在登录前流式上报下载进度；已认证账号或已绑定 Profile 缺失运行环境时提供「安装运行环境」补齐依赖。登录后不提供重新登录或登出操作，切换账号通过新建独立订阅 Profile 完成。

Claude Code 订阅账号直接复用官方 CLI 登录流程，无需凭据代理；凭据由 Claude CLI 写入对应配置目录，worker 仅通过官方 CLI / SDK 核验认证状态、账号信息、模型目录与推理档位。订阅额度通过官方 SDK 实验性 `usage` API 定时轮询（60 秒）并在运行中接收 `rate_limit_event` 实时推送，映射到中立 `QuotaSnapshot`（`kind: "claude"`），复用额度面板与「订阅」标签。支持导入本机或对应 `CLAUDE_CONFIG_DIR` 下的外部 Claude Code 对话历史，只读暂存到 Shioji 私有目录后再开启独立接续会话，并在系统默认模式下过滤 Shioji 内部已管理或分叉生成的对话。

Claude Code 会话级模型回退只更新实际运行模型并显示通知，用户选择、草稿和队列保持不变。下一轮按用户选择切回模型，切换失败时拒绝发送。局部回退只在所属回复记录。过滤历史重放、其他会话、普通信息和不阻止继续的 Stop 提示，保留警告与阻塞原因。

## 自定义 API Profile

在设备 Profile 页通过 Agent 下拉菜单选择「自定义」。Responses API 使用 Codex App Server，Anthropic API 使用 Claude Code（`anthropic`）。API 类型固定所属执行引擎，Profile ID 独立路由会话。macOS、iOS 和 iPadOS 的模型查询、配置验证及运行环境安装均由所属 worker 执行。图标可以选择内置单色标记，或将客户机选取的 PNG、JPEG、WebP 缩小为独立的 PNG 图标。图标属于 Profile。

一个自定义 Profile 共用一组服务地址和凭据，可在会话的运行配置中切换模型。「获取模型」按所选协议读取目录，无需启动或安装 CLI。模型菜单初始全选，勾选结果按所属设备和 Profile 保存在当前客户端，其他客户端独立选择。菜单可见性不改变设备可用模型和已有会话配置。

默认模型可留空，接入时按目录顺序使用第一个勾选的模型，未获取目录时由所属 worker 自动查询。也可以指定默认模型，网关未提供目录时需手填模型 ID。接入只验证默认模型，其他模型的实际调用权限由服务端决定。凭据存放在所属设备的私有 Profile 配置目录。

已有兼容可执行文件时复用。「安装并连接」按需安装校验过的固定版本。缓存目录位于 worker 状态目录的 `agent-runtimes/<agent>/<version>/`。多个 Profile 可共享二进制。版本目录在下载校验和解包后发布。

自定义 Anthropic API Profile 入口（`anthropic`）继续仅用于「新增 Profile → 自定义 → Anthropic API」，Agent 列表使用已创建的 Profile 名称。该执行引擎与订阅模式共享同一套 [t3code 的直接 SDK 接法](https://github.com/pingdotgg/t3code/blob/b20bb177b5e077600e749147b394e953387d1169/apps/server/src/orchestration-v2/Adapters/ClaudeAdapterV2.ts#L1826-L1835)。所属 Go worker 通过受管辅助进程调用官方 TypeScript Claude Agent SDK 的 `query()`。SDK 启动 Claude Code，worker 继续负责会话接纳、审批、回执和回收。Node.js 与 SDK 按固定版本在设备端下载、校验，多个 Profile 共享。已有 Profile 可使用「安装运行环境」补齐依赖，沿用设备保存的配置和会话标识。

自定义 Anthropic API Profile 使用 Shioji 提供的回环凭据代理；订阅模式直连原生 Claude Code 凭据。受限模式限制工作目录，Shell 工具使用原生沙箱并保留人工审批。普通输入和同轮追加分别核对接纳，断线后读取所属会话的 SDK 回执。尚未确认的输入留待核对。原生压缩以 SDK 边界事件确认，历史分叉及原位修改使用已核对的独立原生线程。设备本机的 Claude CLI 历史通过只读目录导入，接续从核对过的副本开始。

Anthropic Profile 支持结构化问题、Plan、上下文用量、标题、工具图像和会话附件快照。Goal 的暂停和接续由 Shioji 管理，Claude 通过专用工具回报所属轮次的进度。后台任务可按所属原生任务标识停止。MCP 配置限于 Profile，配置变更在下一轮采用。项目 Hooks 只读，Profile 的命令型 Hooks 需要逐项核对内容后授权，由空闲会话加载新版本。Skill 发现覆盖 Profile 私有目录、本机已安装的 Claude Code 用户目录（`~/.claude/skills`，支持限定在用户主目录内且隔离私有 Profile 目录的软链）及当前工作区目录，启停状态按 Profile 独立保存，动态命令或额外执行设置的 Skill 不出现在可发送目录。

Claude 和 Codex 的推理档位按所选模型解析。Profile「模型」页的手工档位优先，其次使用网关目录的声明，缺少声明时使用 Claude SDK 或 Codex app-server 对该模型报告的档位。空的声明或手工列表隐藏档位控件，恢复自动会移除手工值。Claude SDK 使用选定模型初始化并读取能力，无需发送推理请求。Fast 独立检测。档位配置由所属 worker 保存，下一次提交按当前选项核对，正在执行的轮次继续运行。

## deepseek

deepseek 通过执行设备上的独立 Profile 接入。新增时选择 Agent 并填写 API Key，所属 worker 固定使用 `https://api.deepseek.com`，从 `/models` 读取目录，由复用的 app-server 执行引擎通过 `/responses` 请求模型。每个 Profile 有独立的 `CODEX_HOME`、会话路由标识和凭据，API Key 保存在该目录的原生配置。默认优先选择目录中存在的 `deepseek-flash`。[DeepSeek Responses 文档](https://api-docs.deepseek.com/zh-cn/guides/responses_api/) · [DeepSeek 模型目录文档](https://api-docs.deepseek.com/api/list-models/)

## Antigravity

执行设备的 worker 用与 Codex 共用的登录 Shell 环境解析系统 `agy`。它也可使用设备配置中的绝对路径，或探测常见的系统安装目录。Shioji 的安装包只分发 Shioji 自身组件。默认路径找不到 [Antigravity CLI](https://antigravity.google/docs/getting-started?tab=cli) 时，用户发起登录或为已授权 Profile 补装运行环境，worker 才会下载托管版本。指定路径失效时需修正配置。

托管安装固定使用 Codex 0.177.3 和 Antigravity 1.6.0。执行设备按 macOS arm64、Linux amd64 或 Linux arm64 选择安装包，核对长度与 SHA-256 后解包到私有版本目录。补装沿用原 Profile 凭据，不改系统安装，不切换活跃进程。

设备设置的 Google 登录由所属 worker 启动官方 `agy acp --login`。控制端打开 Google 授权页，将一次性授权码或对应回调地址送回原登录进程。取消会结束该进程组。凭据由执行设备的 CLI 保存。授权结果与模型目录分别确认。已有 Gemini API key、Enterprise 和 Agent Platform 配置继续由设备的原生 CLI 管理。[官方认证说明](https://antigravity.google/docs/install) · [Lody 登录方式](https://github.com/LodyAI/Lody/blob/2e1bb69/apps/cli/src/agent/README.md#authentication)

受管 Google 账号的登录、会话和导入使用所属 Profile 的文件凭据，同时设置新版和旧版 CLI 的文件存储开关。系统默认账号保留原凭据来源。额度面板按设备与 Profile 分开查询和缓存。受管账号调用 `agy usage --json` 时使用私有临时 HOME，仅复制当前登录文件。新版文件与旧文件并存时按统一登录开关和会话标记选择，标记指定的文件缺失时不借用其他登录。查询期间凭据变化则丢弃结果。仅系统账号可在旧版 CLI 不支持独立命令时改用 `/usage`。

后台探测执行 ACP 握手并读取适用于当前可执行文件和设备配置目录的缓存。已确认账号的 Profile 在 agy 可执行文件变更后，会用空的探测会话重新核验账号和目录。首次发现仍由显式配置或重新检测触发，获取模型、思考强度和执行模式。每个执行会话持有独立 ACP 进程，恢复时重新核对模型、思考强度和模式。只有当前会话公布 `auto` 选项时才能使用原生 Auto，仍由 AGY 判断哪些操作需要用户批准。Plan 是 Antigravity 的执行模式，进入 Plan 时使用默认权限选项。未确认的输入在恢复时保持待核对。

Antigravity 会话可以选择 YOLO。新会话以 `--dangerously-skip-permissions` 启动。现有会话切换后，所属 worker 立即一次性批准待处理及之后的工具审批，不弹出权限请求或审批通知。以启动参数进入 YOLO 的会话在空闲后回收原进程，随后可以恢复人工审批。

普通提交和立即发送分别持久化交接回执。立即发送向当前原生会话并发提交独立输入。AGY 正常结束被接管的请求时，确认对应介入输入的交接回执。逻辑轮次等待其所有请求和批准收尾。停止指令发送后，该轮请求若返回 `-32603` 则按中断收尾，尚未确认的输入保留待核对状态。分叉在 worker 内复制所选轮次之前的历史及该轮次，首条新消息创建独立的原生会话，并附上有界的只读对话上下文。

支持内嵌上下文和关闭会话的 AGY 可在原 Shioji 会话内修改历史消息。worker 准备独立的原生会话，复核历史版本、目录、Git、运行配置和附件后，原子替换编辑点及之后的轮次。保留原会话的前缀、草稿、名称和暂停的队列，不回滚工作区文件。新原生会话只接收编辑点之前最近 32 条用户和助手文本，每条至多 8 KiB，总计至多 32 KiB。更早的内容、旧附件和工具执行状态不会随文本重放。

AGY 原生子 Agent 使用独立任务记录，与 Shioji 受管子会话分开。适配器只读核对所属 Profile 内父会话的原生子任务名册、消息与启动工具标识。启动工具结束后继续跟踪子任务。收到回报后结束本次活动，后续新指令可重新激活同一子任务。Swarm 成员的工作、等待和停止以原生名册为准。记录持续无法读取时标记未知，不推断成功。子任务列表按父子关系排列，最多追踪四层。详情只读取已核对归属的子任务公开日志 `logs/transcript.jsonl`，按原生步骤编号增量更新消息、思考摘要、工具调用与结果。不会读取内部完整日志或跟随工具返回的路径。每次扫描最多读取 16 MiB，单个子任务最多读取末尾 4 MiB 和 1024 行，超出范围会标记截断。

父会话发起的任务和 Swarm 成员仍由原生调度器管理。普通子任务收到明确的系统空闲报告后，支持恢复和关闭会话的 ACP 才允许续发。每次续发重新核对父子关系和原生名册，按原生 ID 恢复子会话，不附加父会话专用的历史、编排或目标服务。独立运行期间可停止，支持并发输入的版本可立即发送。审批绑定到对应子任务。无法确认投递时保留待核对状态，不自动重发。

AGY 在交接前记录所属会话的步骤位置。ACP 返回 `end_turn` 时，如原生记录中本次输入对应的末步为错误，按失败处理。Steer 后收到用量且静默 10 秒，或普通请求静默 15 分钟，会触发一次只读核对。只有本次输入已消费、原生最终回答与输出一致、无未结束工具或待处理请求等情况下才补收尾。原生 Goal 不凭单步回答判定结束。格式无法识别或证据不足时继续等待原请求，禁止自动重发。步骤格式以 AGY 1.5.30 的隔离实测为准。

会话通过 ACP 公告 `goal` 时，worker 将独立目标作为一次 [原生 `/goal`](https://antigravity.google/docs/commands/goal/) 提交。AGY 在该请求内自行迭代，无需 MCP。提交前按实际会话复核公告。请求正常结束后移除活动目标，保留会话历史。ACP 的结束原因无法证明目标已达成，worker 不从回复文字推断成功，也不自动追加轮次。

暂停和清除由 worker 先持久化，再取消当前请求。用户明确恢复时，在原会话重新提交同一目标。执行中失联或重启需要核对，已中断的输入不会自动重发。未公告 `goal` 且支持 HTTP MCP 的会话沿用 worker 托管目标。仅该路径接受与本轮目标绑定的结构化进度报告，续跑经过普通输入的接纳边界。报告工具仅监听执行设备的回环地址，每个会话有独立认证。

会话的原生命令公告用于判断手动压缩能力。输入框的 `/` 菜单使用 Shioji 命令和所选 Agent 的 Skill 目录。手动压缩复用 worker 的独立维护操作。冷会话可从现有压缩入口发起操作，worker 恢复并核对目标会话的命令公告，发送不带附件和附加指令的 `/compact`。原生 prompt 正常结束时显示「压缩命令已结束」。上下文圆环使用可归属的 `usage_update`，等待新报告期间用量显示为未知。Stop 等待原 prompt 返回；运行实例失联时保留待核对状态，恢复操作只查询已有回执。

Antigravity 的选择题通过 ACP 表单进入会话的待处理面板，支持单选、多选和自由填写。答复经所属 worker 核对请求版本后返回原 ACP 请求。请求属于当前会话，已知工具 ID 可将迟到的表单、审批和真实工具结束状态归回该工具的原轮次。普通轮次结束时只发送一次回复完成通知。文本中的提问可以用普通消息回答。[Lody 表单映射](https://github.com/LodyAI/Lody/blob/2e1bb69/packages/shared/src/acp/ask-user-question.ts) · [t3code ACP 事件与请求](https://github.com/pingdotgg/t3code/blob/8851fb79/packages/provider-acp/src/server/adapter.ts)

定时任务的计划与运行回执保存在所属 worker。AGY 定时运行保留任务所选的 Agent、运行配置和工作区，使用普通提交入口。

AGY 受管会话向原生 Hook 提供 `SHIOJI_CALLBACK_URL` 和 `SHIOJI_CALLBACK_TOKEN`。Hook 可向执行设备的回环端点发送带 Bearer 令牌的 HTTP POST，正文为 `{"id":"稳定事件标识","text":"排队消息"}`。worker 以当前会话、原生来源和执行代次核对接纳，使用稳定回执去重。重复事件沿用原回执，用户暂停的队列保持暂停。接口返回 202 时，消息已进入普通持久队列。

设备重新检测或登录完成时，从 ACP `session/new` 响应的 `_meta.antigravity.tier` 读取订阅层级并随模型目录缓存保存；设备 Agent 配置页在账号行展示订阅层级，不额外展示额度行。

文本 `@` 引用使用 worker 已保存的不可变快照。二进制路径附件只传执行设备上的已验证路径，访问仍受 Antigravity 当前权限约束。代码评论携带已选 diff 片段和比较基准。工具结果的内嵌图片、文本和设备文件链接由所属 worker 校验并保存为可跨客户端读取的附件。会话标题仅采纳同一原生会话的标题事件，用户手工命名优先。

只读 Skill 目录扫描执行设备上已接纳的项目和附加目录，以及设备原生配置。项目的 `.gemini/skills` 提供兼容来源，同名时沿用已有来源。目录还包含清单声明的条目和继承，以及已启用的设备插件。用户配置的 `config/skills.json` 可显式引用该设备用户的 `~/.agents/skills`，标准用户 Skill 目录也可以链接到该共享目录。清单按名称或相对路径筛选，继承内的相对路径沿用原项目或个人配置基准。授权范围之外的来源由 CLI 管理。行内引用绑定文件位置及内容摘要，编辑、停用或替换文件后需要重新选取。[Antigravity Skill 查找规则](https://antigravity.google/docs/customization-discovery?tab=cli)

设备设置的 MCP 页读取和编辑所属设备原生配置目录中的 `config/mcp_config.json`。默认原生目录为 `~/.gemini`，绝对路径 `GEMINI_HOME` 会传给 ACP 进程。设备页支持 stdio 和 Streamable HTTP 的基本配置及启停，保留未编辑的原生字段。环境变量和请求头读取时只返回名称。原文件修订和所属配置目录共同限定写入，文件仅对设备账户可读。服务迁移到其他来源时需要重新配置凭据。保存回执表示配置已写入，新会话由 CLI 加载，当前会话的连接、OAuth 和生效状态由原生 CLI 管理。[Antigravity MCP 配置](https://antigravity.google/docs/mcp?tab=cli)

Hooks 按 `hooks.json` 中的命名定义展示和启停，每个开关对应整个原生定义及其处理器。设备页写入设备配置，会话 Hooks 页面仅允许编辑已接纳目录中的项目定义。配置数据和定义修订都须匹配请求。保存只修改指定定义的 `enabled` 字段。项目与会话的 MCP 检查和 Hooks 列表覆盖已接纳目录及其中可观察到的 Git 父级和原生目录别名。范围外的继承配置和插件来源由 CLI 管理。当前会话生效状态以原生可观察结果为准。[Antigravity Hooks 配置](https://antigravity.google/docs/hooks?tab=cli) · [配置发现规则](https://antigravity.google/docs/customization-discovery?tab=cli)

## 子工作来源与待处理请求

已有外部会话通过可选 `ConversationReader` 发现与只读预览，正式导入通过独立的 `ConversationImporter` 读取设备上的完整快照；共享的 `ConversationCandidate`、`ConversationPreview`、`ConversationOrigin` 不含具体 harness 结构。`SourceRef` 与 `ResumeRef` 由 adapter 生成并解释。worker 负责范围验证、持久去重、原子导入及旧部分副本的显式补全，首次提交通过 `ConversationContinuation` 准备独立的已导入历史上下文，不恢复外部进程。详见[会话导入](conversation-import.md)。

`PendingRequest.WorkID` 与请求来源／回执 `Item.WorkID` 是 session 内的不透明工作引用；没有引用就是主会话请求。adapter 只从已确认的结构化子执行关系建立引用，保留原生请求 ID、子线程与子轮次，不交给 UI 推断。快速子请求可以在已知 spawn 执行期间暂存，最多 32 项／256 KiB，归属确认前不进入 UI；不能建立归属则显式拒绝。

worker 验证会话、工作、根轮次、当前执行来源及请求 revision；请求的归属不可变。来源事件同时保存在主 transcript 与子详情，确认回答后只更新原标识，并在最新位置追加有序回执。父轮完成不解决子请求；停止、原生 resolved、执行替换与运行时丢失按实际生命周期处理。UI 把主／子请求放进同一个 pager，来源链接只打开已有侧栏，回答不会切换其他请求或消费普通草稿。

当前 Codex 0.167 的子命令授权已通过隔离真实 App Server 集成测试，子文件授权也通过隔离 App Server 探针确认了请求、resolved 与实际文件完成；其部分子提问会被运行时转发到主线程，缺少原始子来源时按主请求展示，不猜测归属。测试 provider 的确定性模型输出与真实模型行为分别看待。

## 受管子会话的接纳与执行

执行 worker 只接纳与父会话同设备、同工作区的受管委派。配对记录保留，缺少目标 worker 接纳通道的设备不宣告可达。旧远端镜像标记为待核对，不占本机并发名额，不拖住本机普通结果。客户端直接操作所属设备上的工作区沿用设备连接权限。

新委派从父会话已接纳目录建立执行上下文。共享执行继承直接父级检出，独立工作树从实际分支的已核验提交创建。worker 在最终接纳前复核工作区、目录、权限、嵌套深度、并发和共享写入冲突，在同一事务记录子会话、输入、监听和委派回执。合并和清理要求所属工作树、父子关系、检出和运行状态经过核对。合并要求目标分支已经检出，源与目标均清洁。worker 按已核验的源提交执行操作，随后复读实际分支、提交和提交关系。外部 Git 操作不受 worker 互斥约束，结果无法核实时须检查仓库。`cherry-pick` 仅选择源分支尖端的一次提交。

`orch_stop` 的 `cancelRequested` 表示已登记取消意图，`stopped` 仅列出确认停止的任务，`unconfirmed` 表示未能确认停止的原因。点名取消会撤回指定任务未发送的回报，保留用户输入。无指定目标的级联停止只撤销活动任务，已完成任务的待发回报仍可送达。停止意图与原生交接在同一写入边界核对，运行环境尚未启动时可撤销未交接输入。存在待核对交接、活动轮次、原生工作或待处理请求时，不提前释放工作树。

## 受管子会话的结果确认

父 Agent 替换或放弃某个委派时，使用原 `childSessionId` 调用 `orch_stop`。工具说明和 Team Skill 展开后的指令都要求执行这一步。新建委派本身不会取消任何已有任务。停止会撤销该子会话未发送的回报，保留已完成的结果和其他子会话的待发回报。

worker 按父会话和委派所在的父轮次分别保存汇报和待发汇总。每次委派监听有独立的 `taskId`。默认续派及 `mode=queue` 替换该子会话当前监听。人工编辑排队续派后按新的人类输入处理。删除或替换尚未派发的排队续派时，worker 按原操作回执或仍在队列中的输入恢复前一个有效监听，无法证明归属时显示待核对。独立任务可在上一任务结束后使用 `mode=task`，保留上次待投递结果。`orch_send` 与 `orch_stop` 可携带当前 `taskId`，标识过期时拒绝操作。监听随输入接纳一起写入 SQLite，记录实际派发的操作 ID。排队续派使用队列项中的输入操作 ID，入队回执只证明排队成功。执行回执提供子轮次 ID。子轮次终态与回执允许乱序到达，后到的一方在同一事务中完成匹配、结果结算与待投递记录更新。明确拒绝输入时，即使没有创建轮次也能结束相应委派。

本机子会话的执行状态与续派消息的投递状态独立。当前轮次运行时，`orch_send` 默认尝试 Steer，显式 `queue` 只排队。仅当消息位于未暂停队首、没有未决输入或待处理请求、当前运行环境支持 Steer 时才尝试追加。明确拒绝后，消息以新的派发操作 ID 留在原队列位置；交接结果不明时暂停队列并核对原操作。后续轮次的监听不消费前轮结果。

`orch_send` 返回稳定的 `operationId`、`childSessionId`、已知的 `turnId` 和消息的 `delivery`。新轮次已接纳为 `started`，等待派发为 `queued`，追加待确认或已接纳分别为 `steering`、`steered`，明确未发送且未保留在队列为 `rejected`，送达不明为 `indeterminate`。未发送时 `readStatus` 为 `notSent`，无法证明模型已读时为 `unknown`。使用相同操作 ID 和输入重查回执不会重新派发。

指定本机受管子会话的 `orch_inspect` 返回当前或最近执行轮次、最近活动时间、工具数、运行中的工具数、等待消息数、队列暂停状态及最近续派回执。活动时间取 worker 观察到的条目更新与轮次时间，历史无时间时留空。`activity: true` 或命令行 `shioji orch inspect -activity` 只查活动，附带最近十项工具的名称、状态与可用时间，不返回工具参数、输出或推理正文，不确认最终结果。父会话等待完成通知，不因暂无正文或续派排队而停止、重派仍在运行的任务。

`progress.workState` 区分工作、等待用户、等待下级、等待后台、已请求取消、结果可读和其他终态。父会话可查询尚未完成或尚未投递的下级、提问与审批数量，不能代替用户授权。待处理请求触发不含问题正文和审批参数的提醒，解决请求时撤回未发送的提醒。下级完成但仍有待发通知时保留等待，后续汇总轮承担最终回答。原生工作结束或请求解决时重新核对已结束的轮次。单个当前任务可传入 `waitMs` 或命令行 `-wait-ms`，最长 30 秒，超时返回 `waitTimedOut`，不取消任务或消费通知。

自动唤醒只携带设备、子会话与 `resultRef`。worker 按委派监听、所属轮次与结果版本保存不可变快照。父会话调用 `orch_inspect` 并传入上述三项才能取回对应版本。续派后仍可查原结果，清理关联或删除会话时移除快照。批量清理跳过有未交付回报、活动下级或待处理输入的会话。内部汇总通过读取结果或明确撤回处理，不允许直接编辑或删除队列中的汇总。

合批汇总沿用待发队列。汇总到达未暂停的队首、发起委派的父轮次仍在运行、没有未决输入或待处理请求且实际运行环境支持 Steer 时，worker 优先将结果引用追加到该轮次。投递成功即消费汇总，不再为同一批结果启动新轮次。旧汇总不会插入后来的轮次，也不会越过用户消息。

运行环境不支持 Steer 时，保留汇总等待正常派发。Steer 明确被拒或在交接前遇到运行环境退出、worker 重启时，保留原回执。父会话在等待回执期间读取的结果仍会记为已读。只有未读且未撤销的结果才使用新的操作 ID 等待普通派发。此限制跟随结果版本，重新合批不会让同一份结果再次进入 Steer。已交接但结果不明时暂停队列，只核对原操作。

停止某个子任务时，若合批 Steer 仍在等待交接，按实际队列项撤销该次预留。剩余子任务仍可向原轮次即时汇报。会话及工作区归档时，在归档事务内撤销尚未交接的汇报预留，保留已经交接的操作回执。

直接查看与按 `resultRef` 读取子会话结果时，`maxBytes` 约束每页 `detail` 正文的 UTF-8 字节数，默认 8,192，最大 65,536。每页保留完整字符。还有正文时返回 `remainingBytes` 和 `nextCursor`，调用方保持相同的子会话、设备和结果引用，把 `nextCursor` 作为下一次的 `cursor`，按顺序拼接正文。直接查看的结果发生变化时需要从头读取。按引用续读使用原快照。命令行 `shioji orch inspect` 支持 `-max-bytes`、`-result-ref` 和 `-cursor`。仅成功读取终态的末页确认该版本。多条明确标记为最终回答的条目按顺序以空行分隔，缺少阶段标记时取末条普通回答。进度文字不能作为最终报告。

主动汇报 `orch_report(completed)` 只表示进展，工具本身无法证明执行已结束。阻塞与失败可提前通知。主 Agent 指定子会话调用 `orch_inspect` 时，worker 在一致的快照中读取状态与该轮回答，确认返回的终态版本，包括正文为空的终态。列举子会话、查看运行中或阻塞状态、客户端打开详情都不会确认。确认发生在工具生成结果时，无法保证模型已经接收或分析。已确认的结果从未发送的汇总中移除，全部确认后撤回该条汇总。确认腾出队列容量时，在同一事务内重新检查待投递的汇总，按原有容量和派发规则补位。用户消息保留原顺序。已预留发送的消息保留原回执，迟到的确认不能撤回或重发。

停止和归档撤回待发汇总。停止时已接纳但尚未交给运行环境的输入一并撤销。送达结果未知时只核对原操作。放弃核对、普通派发明确失败或升级时无法关联版本的旧汇总会从可发送队列移除，保留原回执和历史。用户点击继续队列不会重新发送这些汇总。历史中的自动继续呈现为活动行，旧版误标为用户消息的记录按 worker 操作标识在读取时兼容。

重启从监听记录恢复待投递结果。只有父会话已完成或空闲、上下文可用、队列仅含可安全派发的内部汇总，才可解除重启造成的暂停。用户待发消息保留原有恢复流程。恢复核对找回输入或终态时，须用原操作和实际轮次证明归属后再结算。

## 手动上下文压缩

从协议 minor 77 起，桌面端可在上下文用量弹窗按会话开启“空闲时自动压缩”，默认关闭。Codex 和 Claude Code 仅在实际运行环境支持原生压缩时执行。worker 每 15 秒检查已加载的会话，最近完成的普通轮次及对应的用量报告均已超过 30 秒、用量达到已知上限的 85% 时才安排压缩。排队消息、审批、待核对输入、活动目标、子任务、受管子会话和归档均阻止自动压缩。

后台压缩复用下述维护轮次，可能消耗模型额度。它不唤醒休眠的 Agent，不创建用户命令标签。每个来源轮次只接纳一次，失败或投递不确定时不自动重发。新分叉默认关闭此设置。

可选 `harness.ContextCompactor` 与 `HarnessCapabilities.Compact` 表达真实运行时支持。共享契约只包含操作、状态与不透明来源引用；具体压缩调用和历史识别留在 adapter。Worker 协议 minor 29 增加 `session.context.compact` 与只读 `session.context.operation`，回执包含持久操作和对应 Session revision。minor 30 为手动压缩新增持久的用户侧操作标签记录；旧 worker 的压缩入口保持不可提交，避免产生无法保留记录的操作。

接纳先在 dispatch 序列化边界验证会话、目录、Git、请求和子执行，再持久化独立 `compact` operation 与占用。它没有普通输入，不改配置、草稿、队列暂停或标题。重复操作只返回已有回执；结果未知时只查源历史，不再次发送。独立维护轮次使用 `Turn.Presentation=compaction`，完成后恢复原会话状态，不产生普通回复 footer 或完成通知。执行期间的普通输入排队，不能作为 Steer 注入维护轮次。

当前主轮次的自动压缩活动行承接实时运行状态与计时，隐藏重复的通用“进行中”行；压缩完成后交回后续回复或工具状态。自动压缩沿用当前轮最新已接纳用户消息的计时起点，手动压缩使用独立维护轮次的开始时间；不把轮次运行时长标为压缩自身耗时。时间未知时不以界面挂载时间补零，已完成或旧轮次的压缩记录不继续计时。

同一主轮次只保留一个实时活动状态。Adapter 以中立 `Event.ActivityStart` 标记活动开始，worker 首次接纳时持久化 `Item.ActivityOrder`；后续输出、进度、完成回执、重复开始与历史核对均保留原值。界面按开始顺序选择当前活动，不以内容展示位置或最后更新的记录争夺绿点；工具摘要、正文 footer、压缩行、上下文圆环与“回到最新”使用同一判定。子工作与旧轮次不参与主轮次的交接，等待用户或断线时停止运行指示。尚未收到终态、但已被后续活动接替的压缩记录显示静态待确认状态，不虚构成功或重发压缩。旧 worker／历史没有开始顺序元数据时保留既有展示顺序回退。

活动判定与展示位置分开：主会话中的唯一绿点、阶段文案和计时始终位于全部已显示内容之后。压缩活动行在展示投影中移到末尾；只有末尾工具组包含当前活动时才由它承接状态，其余情况使用末尾回复 footer，旧轮次的迟到结果也不能排在当前状态之后。新正文出现即移除上方工具摘要的绿点，保留摘要自身的宽度回收动效；不能用旧位置绿点的淡出制造两个同时运行的指示。内容折叠期间底部状态跟随实际布局移动，稳定后保持位置。

当前 Codex adapter 的 `thread/compact/start` 没有客户端幂等键；空 RPC 响应只证明接纳，完成依赖真实轮次和压缩内容事件。重启后按持久操作前的轮次边界、已知源轮次与独立压缩历史核对；不能唯一关联则保持未知。已确认投递仍须核对执行终态，进程停止证明继续沿用现有恢复安全边界。

详见[手动上下文压缩规格与验证](ryugi/specs/2026-11-11-context-compaction.md)。真实 App Server 加本地确定性 provider、worker 完整链路及原生交互测试分别验证；不把测试夹具当作真实模型回复。

## 目标

自动会话命名使用可选 `harness.TitleGenerator`，由 owning worker 保存任务并接纳标题结果；具体模型选择、辅助进程与认证留在 adapter。当前实现和验证边界见 [自动会话命名](session-titles.md)。

工具图片与文本文件通过可选的 `StartOptions.ImportResource` 回调导入 owning worker 的资源仓库；adapter 翻译编码与源资源身份，共享事件只携带不可变附件引用。文件路径范围、快照保存与独立传输由 worker 负责，详见[工具图片结果](tool-image-results.md)与[工具文件结果](tool-file-results.md)。

让原生 UI 渲染稳定的会话内容、操作状态、变更和待处理请求；Codex 的 JSON RPC 方法、wire union、数字／字符串 request ID 及响应编码保留在 Codex adapter 中。接第二个 harness 时增加 adapter 和必要能力，不复制 Codex 的整个协议做“通用协议”。

中间层分成四项：

1. 领域实体：设备、工作区、会话和被接受的运行上下文。
2. 语义事件：有标识、有序、可增量更新的内容与生命周期。
3. 状态投影：供 UI 查询的消息、工具组、pending 请求、plan、changes 和统计。
4. 操作与能力：当前 harness／模型／环境实际允许什么，以及用户操作是否被接受。

这些不是一个 `role + text` 消息数组，也不是让 UI 对 `map[string]any` 自行判断 Codex 类型。

## 已确认的依赖边界

```text
原生 UI／应用层
        ↕ Shioji 的版本化命令、事件、快照与能力描述
Worker 编排／通用领域模型
        ↕ harness 中立的接口
具体 Harness Adapter（双向翻译）
        ↕ 该 harness 的协议、配置、错误与进程接入
Codex app-server／Antigravity CLI ACP
```

中间层定义产品语义：提交输入、引导当前执行、中断、处理请求、计划、用量、历史分叉与恢复等。它不以某个 harness 的 RPC 方法、枚举或对象形状作为自己的定义。执行、连接、投递、请求和呈现状态继续独立；上一轮显式状态重构不表示 harness 解耦也已经完成。

翻译层属于具体 adapter，必须双向工作：

- 出站：把中立输入、附件引用、权限意图和选项映射成该 harness 实际支持的命令；保留提交结果未知与明确拒绝的区别。
- 入站：把该 harness 的事件、请求、结果、用量与错误转换为中立语义；原生 request ID、响应编码和专有状态机留在 adapter 内。
- 生命周期：把该 harness 的启动、连接、执行代理、历史操作及恢复机制封装在 adapter 后面。Worker 继续拥有设备端的接纳、队列、持久化、进程所有权与安全边界，不能把这些权威责任下放给 UI 或外部进程。

组合／注册入口可以选择具体 adapter；共享编排仅依赖中立契约。仅增加一个包住 `codex.Runtime` 的接口还不够：如果签名依然传递 Codex 的附件、错误或执行代理类型，或调用方仍须识别 Codex 状态与请求格式，边界仍未成立。

能力是差异的明确表达，不要求所有 harness 实现相同功能。引导、中断、计划、分叉、原位重开、恢复及模型选项分别按实际支持情况声明。不支持的操作明确禁用或返回中立的“不支持”错误；不得把引导实现成取消后重发，也不得把分叉能力冒充原会话重开能力。

模型、推理配置、速度偏好和权限控制使用中立语义或有类型的选项描述。具体可选值及映射由 adapter 提供，不让通用模型固定携带 Codex 的 `serviceTier`、`SandboxPolicy` 或 `collaborationMode` 结构。没有对应能力的 harness 不显示这些选项。名称、图标、型号等目录数据可以包含具体 harness 的内容；共享 UI 通过相同结构展示，不硬编码产品名称或按名称切换协议逻辑。

不透明来源标识只用于关联和交还对应 adapter。共享代码不解析其格式，也不把完整原生 payload 放进 `any`、任意 JSON 或 `harnessOptions` 来规避隔离。受限诊断材料与中间事件分开保存，不供普通 UI 或业务状态机解释。

## 当前实现与验证

| 职责 | 实现边界 |
| --- | --- |
| 设备侧中立接口 | `internal/harness/harness.go` 定义 Adapter、Runtime、中立附件、历史准备／激活、投递错误与不支持错误；不导入具体实现 |
| 通用目录与能力 | `domain.HarnessInfo` 分别携带模型、权限选项、Plan 和执行／历史能力；不合并不同 harness 的选项 |
| Codex 双向翻译 | `internal/harness/codex/adapter.go` 封装 app-server 和 Executor，协议状态、审批原始决策及来源响应保留在该包 |
| Worker 组合入口 | CLI 和 `internal/worker/defaults.go` 注册实际 adapter；共享编排只依赖中立契约 |
| 会话路由 | 创建时持久化 HarnessID；后续提交、队列、恢复、分叉和重开按该身份路由，未知或缺失实现明确失败，不使用设备默认实现替代 |
| 生命周期与安全 | Worker 继续拥有接纳、幂等、队列、进程归属、停止证明和持久化；adapter 只报告允许的会话事件，不能更新 Worker 的工作区／会话身份 |
| 历史操作 | Worker 持久化准备结果并原子接纳激活；Codex 内部执行 fork、释放和切换。Restart 与 Fork 独立声明，不强制其他实现使用新来源 ID |
| 宿主消息回传 | Adapter 将宿主 IPC 转为 `IncomingMessage`；worker 校验当前执行代次、会话和 opaque 历史来源后接纳到持久队列，不绕过暂停、权限或执行管理 |
| 原生呈现 | 运行菜单和设备信息从目录展示名称、图标及选项；已有会话固定 Agent；不支持的操作禁用或隐藏 |

`RunConfig` 中 Plan、Fast、effort 和权限 ID 表达 Shioji 的产品选项；具体目录及原生映射由 adapter 决定。不支持这些配置的驱动不显示对应控件。PermissionChoice 的名称和说明来自 adapter，原生沙盒结构不进入通用配置。内存驱动使用与 Codex 不同的模型／权限并省略 effort、Fast 和 Plan，以检验这一约束。

运行配置菜单的 Plan／Fast 采用“左侧图标与名称、右侧灰阶开关”的原生整行开关，点击文字、留白或指示器均可切换，Space 沿用原生开关行为；切换保持菜单展开。两个选项各自独立，模型不支持 Fast 时隐藏并清除该选项，不修改普通草稿。开启后在模型摘要旁显示对应图标，完整状态仍进入 tooltip 和可访问名称。交互参考 [Lody 运行配置菜单](https://github.com/LodyAI/Lody/blob/main/packages/components/src/components/sessions/desktop-run-config-menu.tsx)的整行开关，同时对照 [T3 Code 的速度分段入口](https://github.com/pingdotgg/t3code/blob/main/apps/web/src/components/chat/ComposerModelEffort.tsx)；继续使用本项目已有原生组件与中性色。

Codex 的 Fast 是中立配置的 adapter 映射，不将 `serviceTier` 放入共享领域模型。当前设备目录的 Fast 档位 ID 为 `priority`；兼容目录显式提供的旧 `fast`，仅在现代目录字段缺失时读取旧 `additionalSpeedTiers`，显式空目录不回退。发送优先使用运行时 schema 实际声明的单轮档位，关闭时明确指定标准速度；旧协议的线程档位区分省略、显式 null 清除和字符串设置，避免开关关闭后继承 Fast，也避免单轮选项修改线程默认值。该三态来自 [Codex 的原生协议](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/turn.rs)，由保留线程状态的真实管道 fixture 验证。模型与协议均未声明支持时不开放 Fast。

Codex adapter 为所属运行实例提供私有 Unix socket，兼容 Ryugi 1.58.0 已使用的桌面 IPC（`tools/list` 与 `send_message_to_thread`）。仅该子进程获得宿主连接环境；App Server 继续使用独占 stdio。Ryugi 的源码、安装内容和配置保持不变。环境需要 Ryugi 原本依赖的 Node；没有 Node 时仍可正常使用 Codex。此 IPC 是版本固定的兼容接口，不是通用插件框架，也不开放 App Server API。退出关闭 socket；旧历史／旧执行代次的回调被拒绝。回执在队列持久化后返回，同一 call ID 的重试复用已接纳操作；Ryugi 另起 call ID 的重试不具有端到端恰好一次保证。暂停队列保持暂停。

验证原版 watcher 可运行 `SHIOJI_RYUGI_ROOT=/absolute/path/to/installed/ryugi go test ./internal/worker -run TestInstalledRyugiWatcher -count=1`；测试只在独立 `CODEX_HOME` 和临时项目中信任并执行已安装脚本，使用本地模型服务，不修改用户或插件配置。

兼容规则：

- Worker 协议为 **major 2 / minor 58**。minor 10 增加多 harness 目录，minor 11 增加文件引用和 typed Skill 目录／输入（见 [输入框引用](composer-references.md)）。保留顶层默认目录投影供旧客户端读取，新客户端按 HarnessID 选择独立目录；旧 worker 的能力兼容限于已协商的 minor <= 9 单运行时协议。
- 已保存的 `ThreadID` 继续是不透明来源引用，不因改名重写数据库。历史阶段名 `forked` 保留既有存储含义，表示已有可重试的准备结果，不要求其他 harness 真正创建 fork。
- 旧提交的空 HarnessID 不改变其操作摘要；Worker 将默认身份作为接纳元数据写入新会话。已有会话身份不会随首页或设备默认变化。
- 根目录 catalog 的归属保存在 `catalog-owner`，与当前默认选择独立。无归属文件但存在旧根进程记录时，由组合入口明确识别旧单 Codex 布局。
- 首页按工作区和 harness 保存运行配置；离线首帧、目录暂不可用或应用重启不清空已选配置、普通草稿与附件。
- 打开新会话的空白首页时，Agent、模型、思考强度、权限、Plan 与 Fast 默认取同设备最近创建的会话，可跨工作区；创建顺序沿用 worker 快照的持久化插入顺序，旧会话更新、最近浏览和边栏排序不改变它。权限、Plan 与 Fast 继续按当前 Agent／模型能力校验，不支持的权限沿用现有默认规则，不支持的模式关闭；没有可继承的历史时沿用既有选择和目录默认规则。已有正文、附件、Skill、待确认提交和接续草稿保留当前选择，后台新会话不覆盖正在编辑的配置。重启后的空白首页等待所属设备的新快照再取默认，手动离线选择保持有效；继承到已不可用的 Agent／模型时保留选择并阻止提交，不静默替换。
- 每个启动实例提供独有且稳定的 Done channel，Worker 用它识别生命周期，避免对接口实现值施加 Go 可比较性要求。

验证包括：

1. `internal/architecture` 的 AST 依赖检查禁止 domain、protocol、app、ui、共享 worker 以及中立 harness 包导入具体 adapter，组合入口除外。
2. 独立内存驱动覆盖多目录／会话路由、未知身份、能力拒绝、未知投递保留输入与暂停队列、越界事件、不可比较的实现值、独立启动超时、稳定进程归属，以及仅支持原会话重开的实现。
3. 应用测试覆盖配置独立性、保存／重载、首次离线渲染、目录到达与草稿保留；原生 UI 测试覆盖实际目录菜单和能力对应控件。
4. Codex 保留协议测试及真实 app-server／Worker 集成测试。集成测试使用本机 Codex 二进制与测试模型服务，不等同于第二个真实 harness 或真实模型端到端验收。

本轮不包含第二个真实 harness、动态插件装载或通用工作流引擎。下文建议结构与当前 Go API 不一致时，以实现及上述边界为准。

## 身份与运行上下文

| 实体／标识 | 含义与规则 |
| --- | --- |
| DeviceID | 稳定的执行设备身份；地址和连接方式另存 |
| WorkspaceID | 一个设备上的目录集合，显式 primary folder 和 Git 默认 |
| SessionID | Tahuna 自己的会话 ID，不等同于 wire thread ID |
| HarnessID | 会话当前执行的 Agent 或 Profile。会话内交接保留 SessionID，首页选择独立 |
| RuntimeInstanceID | 持有 harness 进程／连接的运行实例；重建时变化 |
| SourceRef | adapter 保留的 source thread／turn／item 和不透明 request key |
| OperationID | 用户操作的应用 ID，贯穿提交、确认、失败和核实 |
| StreamID + Sequence | worker 分配的事件顺序和恢复游标；不是 Codex 原生序号 |

`LaunchContext` 至少保存 owning device、workspace、harness、真实 working directory、实际接纳的 additional directories、仓库／worktree 身份、实际权限和生效运行配置。远端 path 是带 DeviceID 的资源，不能传给控制 Mac 的 `os.ReadFile`。

Workspace 的权威定义和 session 索引归 owning worker 保存。A 远程访问 B 与 B 本地访问取得 B 的同一份定义；B 安装客户端时复用既有 worker 和数据目录。客户端独立管理主动连接的设备，不交换连接列表，也不在 worker 之间复制其他设备的目录。工作区集合需要版本与变更订阅，使本地和远程视图收敛到相同已接受状态；断线缓存明确标记为上次已知状态。具体一致性与并发建议见 [多客户端需求](multi-client-workspaces.md)。

添加 workspace folder 不自动授予 agent 访问；adapter 把已选择目录映射到该版 harness 的 roots、sandbox 和 permission 能力，回传实际接受的 context。不能用 workspace folder 数组替代权限模型。

source identifiers 可以作为不透明值存在 domain；Codex 的 `ThreadItem`、`ServerRequest`、`SandboxPolicy` 等 wire 类型不得离开 adapter。JSON RPC 的 ID 必须保留原始类型，不能将数字 1 和字符串 `"1"` 合并；数字 0 是有效 ID，不能用真假值判断是否存在。

### 跨 Agent 待发队列

协议 2.80 起，回复期间可以预选下一条普通消息的 Agent。每条消息在所属 worker 入队时固定目标 `HarnessID`、模型、运行参数和权限。编辑正文、调整顺序和后续选择都保留已有消息的配置。停止、审批和回答仍归当前执行的 Agent。不同 Agent 的消息不能通过 Steer 插入当前轮。旧版执行服务沿用原有的空闲切换条件。

待发送列表中的消息都交给会话当前 Agent 时，隐藏 Agent 名称。只要有一条交给其他 Agent，每条消息都显示目标 Agent。输入框预选的 Agent 不影响此判断。

队首需要交接时，等待当前轮、进行中的 Goal、待处理请求和所属后台工作结束。派发时重新核验目标能力、运行配置、引用和执行目录，将队列版本核对、派发占用和交接计划一并提交。首次交接提供上下文，切回时优先恢复已有线程并补齐增量。若目标无法启动，保留消息并暂停队列。已经交付但未确认的输入只核对原操作，确认后完成线程绑定并消费对应消息，重启后的剩余队列仍等待用户恢复。

## 内容模型

建议 `TimelineItem` 是带稳定 ID 和 `ContentRevision` 的有类型 union；`Message` 只是其中一类。以下名称表达语义，最终 Go 命名可在实现时调整。

| 中间类型 | 主要内容 |
| --- | --- |
| Message | user／assistant、文本块、图片／音频／资源引用、Skill／文件引用、交付状态 |
| Context | hook 等注入上下文，有来源，默认轻量折叠 |
| ReasoningSummary | harness 明确公开的摘要或状态；不推测隐藏思维链 |
| ToolActivity | 工具名、typed 参数概要、状态、输出引用、退出／错误信息、父子关联 |
| FileChange | device-scoped 路径、操作、patch／revision、状态；显示与应用结果分开 |
| ResourceResult | text、image、audio、resource、JSON、unknown 等受限内容 |
| RequestAnchor | pending request 的来源位置，处理后同 ID／位置变为 receipt |
| ReviewBoundary | 审阅开始／结束与原始结果内容 |
| CompactionBoundary | 压缩状态与范围，不能当普通 assistant 回复 |
| Notice | 有级别、来源和作用域的警告／说明 |
| UnsupportedContent | 来源类型、可读概要及受限诊断引用 |

ToolActivity 保留 command、MCP、client tool、web search、delegation、media generation、wait 等 detail variant；工具结果可能是混合内容，不能强制变成字符串。子 agent 关联保留 source child thread 和父子关系，不自动创建应用 workspace，也不把子 agent 输出重复拼成主 agent 正文。

`Reference` 指向 file／skill／URI 等资源，含 owning device、完整目标和显示名称；胶囊只负责展示。Markdown 的本地相对链接／图片也通过此资源解析器访问 owning device；不能直接使用控制 Mac 的 `markdown.FileImages(remoteDir)`。外部 HTML／MCP UI 默认原生资源入口，未经产品决定不嵌入浏览器。

## 事件和投影

建议事件 envelope 带 `SchemaVersion`、SessionID、source、StreamID／Sequence、观测时间和有类型 payload。观测时间不是服务器执行时间，跨设备时钟也不构成全局顺序。

| 事件 | 投影操作 |
| --- | --- |
| SessionSnapshot | 原子接纳一个 revision 的会话状态，再处理更高序号事件 |
| TurnStarted／TurnEnded | 创建／结束对应 turn，不从最后一句文字推断 |
| ItemUpserted | 同 ID 创建或补齐内容，固定原始事件顺序 |
| TextAppended／OutputAppended | 只更新目标 item 和 revision，重复事件不重复追加 |
| ItemFinalized | 用最终 payload 替换／核对内容，纠正 streaming，不追加第二份正文 |
| RequestOpened／RequestResolved | 更新 pending 集合和原位来源／回执 |
| PlanReplaced | 替换该 session 最新结构化步骤，不插入正文 |
| ChangesReplaced | 替换指定 turn／revision 的聚合变更；不与 item patch 重复计数 |
| UsageObserved | 保存统计值、范围、来源、计数 epoch 和完整性 |
| OperationChanged | 更新发送、介入、中断、回答操作的确认状态 |
| RuntimeConnectionChanged | 连接视图变化，不擅自改 turn 结果 |

UI 消费 projection patch，渲染由各自稳定 ID 定位的可见项。adapter 处理 wire 乱序、重复 final、历史 hydration 和未知事件；应用 reducer 保持确定性。最终状态到达后若 delta 又来，按 source revision／生命周期规则忽略过期数据或报告诊断，不重开已完成 item。

工具组是投影层派生结构：连续工具构成一组，最新组保持展开；后续可见的非工具内容首次出现时立即开始自动折叠前组，包括已发送的用户消息、请求、活动状态、正文和有内容的回答结果，不等待工具完成或 Agent 正文。Mac 端在同一轮内插入用户消息时保留前组当时的展开状态，并记录内容边界。tool completion、late output、未发送的用户草稿和不可见的空占位不触发折叠；没有答案内容及来源的请求结果不占空白行，有内容的结果保留原有顺序。用户显式展开状态独立于自动折叠标记，当前阅读过程中的后续内容和 rerender 不反复关闭已手动展开的组；重新进入会话时，较早工具组和已结束的工具历史默认折叠；设备已连接、当前轮仍活动且末尾最新工具组含未结束调用时，该组默认展开。组后已有非工具内容、执行状态未知或连接断开时，不按执行中组展开。历史布局的 `:prose` 标记继续保存这一非工具内容边界，以兼容已保存状态。

单个工具的展开独立于工具组：展开工具组后，各工具正文与输出默认折叠，单独点击标题后展开。主会话与子 Agent 对话的新命令均默认折叠；新命令开始时立即收起旧输出，不等待 stdout。工具可手动展开，普通输出更新和工具组收起后重开保留手动选择，命令输出的选择保留到下一条新命令到来。状态按设备、会话、子工作及原始命令标识隔离，历史查找可显式展开目标。命令标题最多显示两行并在可用宽度内省略，悬停查看、右键复制保留完整原文；后台任务详情的命令标题采用相同省略，独立终端的连续输出不因父会话新命令被收起。

当前轮插入消息（包括从队列立即介入）以实际内容末尾作为滚动终点，按底部面板的真实高度保持最新状态可见；后续输出继续跟随，手动滚动可以中断。队列消息按 worker 给出的轮次归属与先前历史判断是本轮插入还是新轮输入，不依赖哪个客户端发起。消息仍保留从输入位置进入对话的动效，普通新轮次沿用既有的阅读定位。底部与工具组的实时用时从当前轮最新用户消息的 worker 持久化接纳时间重新起算；草稿、未投递队列、其他轮次或子 Agent 的输入不触发重置。缺少新消息时间时保留已知计时起点，不以本地挂载时间补零；切换与重连沿用相同历史时间。原轮次开始时间、完成总用时与用量不变，状态指示器的呼吸相位独立保持。历史原位编辑器为避开底部面板而上移时使用阅读锚点；补到历史保持编辑位置，不启用发送后的自动追尾。

工具失败属于具体调用，不能推导整轮失败。命令旁原位显示非零退出码；没有退出码的失败、拒绝和中断显示对应状态，展开查看实际输出。折叠组以“Ｎ 项未成功”保留轻量提示，不显示整组“执行失败”。当前调用全部结束不意味着工具组封口；只有后续可见非工具内容或确认的终止轮次，才允许在全部调用已结束时显示收尾。全成功显示“已完成”，包含未成功或未知结果显示中性的“调用结束”。整轮由 harness 明确报告 failed 时，回复 footer 显示“本轮失败”及实际原因；单条调用的重试不抹除之前的退出信息。

建议用以下独立状态描述界面，而不是单一 `SessionStatus`：

```text
Connection: connected | reconnecting | disconnected
Execution: idle | running | completed | interrupted | failed | unknown
Attention: pending approvals 集合 + pending questions 集合
Operation: prepared | dispatched | accepted | rejected | indeterminate
```

运行中可以有非阻塞问题；断线时保留最后确认的 execution，并给出当前确认程度。发出 interrupt 不等于 execution 已 interrupted。一个 turn 完成不等于整个任务／session 永远结束。

## 请求模型和回答

`PendingRequest` 具有独立 RequestKey、session、source turn／item、阻塞性、能力来源、状态和 typed body。UI 可把审批／问题合成 pager，但 domain 保持生命周期独立。

| body | 内容与响应 |
| --- | --- |
| ExecutionApproval | 命令／目录／文件／网络上下文和 harness 明确允许的 decisions |
| PermissionGrant | 请求的权限集合、可选择子集、支持的 grant scopes；拒绝约束另存 |
| QuestionSet | 多个 question、稳定 question ID、字段类型、选项、自定义答案支持及约束 |
| ExternalInteraction | URL／外部认证／扩展流程，不当作普通单选问题 |

表单类型保留 text、secret、integer、number、boolean、single choice、multi choice、object 等真实类型。QuestionSet 的回答是结构化值，数字和布尔不能转成展示字符串后丢失类型；adapter 再按该请求精确编码成 wire response。

Codex `item/tool/requestUserInput` 的普通问题没有显式 multiple 字段，不能用 answers 的字符串数组推断多选。该版本的 protocol-backed 多选来自 MCP elicitation 的 array／enum schema。MCP 扩展 schema 未支持时明确显示受限流程，不能给未知字段编造选项。

draft key 是 `(SessionID, RequestKey, QuestionID)`，不是当前页面索引。pager 的 page key 是稳定 question／approval identity；新请求只追加，不替换当前项或抢焦点。一次提交当前 request 的完整答案，成功只移除该 request 的页。

「允许本轮」和「本会话允许所选项」分别决定已选权限的有效期，不作为权限复选项。响应只含所选且确实请求过的权限；修改 Permission picker 不回答任何现有审批。

协议 78 起，适配器通过 `AllowOnce` 标识当前请求可用的单次授权选项。选择「本会话允许」时，所属 worker 先按本次选择提交审批，成功后只在当前 Shioji 会话保存授权，自动处理其余待批和后续的权限请求。每次使用当前请求的单次选项，额外权限只授予当次请求中可授予的项目，保留拒绝约束。问题、表单、外部交互和没有单次允许选项的请求仍由用户处理。授权不写入 CLI 规则，不传给分叉或其他会话。权限菜单可「恢复逐次询问」，更换 Agent 或权限模式也会清除授权。自动提交失败时显示请求，结果不确定时禁止重发。

协议 79 起，适配器在支持停止的权限请求上提供 `DenyAndStop`。「拒绝」只拒绝当前操作。「拒绝并停止」优先使用能停止该轮的原生拒绝选项，否则中断发起审批的轮次并取消待批操作。主会话沿用停止时暂停队列和托管目标的流程。子任务只使用自身的原生选项或独立停止能力，不中断父会话。

请求至少有 pending／submitting／answered／invalidated／unknown 状态。离线可编辑 draft，不能发送。若服务端先 resolved，则 invalidated，即使表单本地已填写；已提交的 receipt 不能被迟到的 resolved 覆盖为空。resolved 若没有可确认的用户回答，只显示“已结束／已失效”等真实结果，不编造回答回执。

Codex 的 `agentMessage.delivery=async` 表示轮次可以继续执行。没有问题的异步提醒即使标记为 `final_answer`，适配器也将其归入 `commentary`。专注模式默认收起提醒，展开过程可查看原文。消息本身的完成状态与轮次结束相互独立。

异步消息中的 `questions` 属于原位会话问卷，普通 composer 与待处理审批独立。答案由所属 worker 核对会话、问题和既有提交回执，当前有可引导轮次时使用同一轮输入，空闲时使用下一轮输入。Codex adapter 负责原生回答信封和问题标识。重新加载会话时，worker 可依据同一线程的历史为轮次、消息标识与正文均匹配的已完成消息补回问卷或修正过程分类。

## 操作接口草图

以下仅表达职责，不是可编译的最终 API；未列出的参数类型也需要在实施规格中确定。

```go
type HarnessAdapter interface {
    Describe(context.Context) (HarnessDescriptor, error)
    CreateSession(context.Context, LaunchContext) (AcceptedSession, error)
    LoadSession(context.Context, SourceSessionRef) (SessionSnapshot, error)
    StartTurn(context.Context, TurnSubmission) (SubmissionReceipt, error)
    Steer(context.Context, SteerSubmission) (SubmissionReceipt, error)
    Interrupt(context.Context, InterruptRequest) (OperationReceipt, error)
    Respond(context.Context, RequestResponse) (OperationReceipt, error)
    Subscribe(context.Context) (EventStream, error)
}
```

`HarnessAdapter` 是 worker 内部接口。`Subscribe` 是适配器当前连接上的事件流，不承诺持久 cursor；snapshot／journal replay 是 worker 对应用提供的另一层版本化协议。已接受队列由 worker 管理，不要求每种 harness 提供队列 wire 方法。客户端仍持有未发送草稿和问题答案草稿，接收 worker snapshot／patch 后维护本地显示投影。

`SubmissionReceipt` 含 OperationID、source turn ID、接受状态与生效配置；adapter 无法确认的响应不得写 accepted。非空新建提交发生在 app service 的完整流程里，只有 `CreateSession` 成功仍不足以清掉 home prompt；首轮明确被拒绝时保留草稿，并清理／标记已确认未开始的临时 thread。确认不明时保留 provisional 会话和 OperationID 用于核实，不自动销毁、重发或显示成已启动任务。

`HarnessDescriptor` 提供模型列表、具体 default、effort、service tiers、协作模式、输入格式、权限约束、history／steer／interrupt 等能力，每项 supported／unsupported／unknown。固定 agent 的已有会话只读展示 Agent；改变 model 时正规化 effort／Fast。另一个 harness 不支持 steer 时禁用该操作并说明，不能 cancel 后重新发一轮伪装 steer。

`LoadSession` 默认接回已接受的 launch context，不向 thread/resume 填入当前 workspace 最新目录覆盖历史。切分支是拥有设备与 repository 锁的 Git 操作，只在 idle、connected、无 pending 请求时执行，明确确认实际 checkout 结果后更新状态。

Go 实现建议在 adapter 内手写最小 transport／RPC dispatcher，按固定 schema 维护或生成必要的 wire structs，再转换为 domain union。生成器需验证 nullable、optional、union 和数字／字符串 ID，不能把任意 JSON Schema 到 Go 的生成结果当成已经验证的客户端。`json.RawMessage` 仅用于 adapter 的分派、未知分支和受限诊断；UI 不解析它。第二个 adapter 未出现前，不增加动态插件加载器或自定义脚本运行平台。

## Codex 类型映射

这份表覆盖冻结版本的 19 种 ThreadItem；语义结构可复用，source variant 留给诊断与 adapter。

| Codex type | 中间层去向 |
| --- | --- |
| userMessage | Message，user，保留混合输入和关联 client ID |
| hookPrompt | Context |
| agentMessage | Message，assistant；异步问题另行关联 |
| functionCallOutput | ResourceResult，关联工具与受限内容 |
| plan | 独立 Plan 文本内容；不是结构化步骤 |
| reasoning | ReasoningSummary |
| commandExecution | ToolActivity，command detail |
| fileChange | FileChange，关联 patch 和实际应用状态 |
| mcpToolCall | ToolActivity，MCP detail 与混合结果 |
| dynamicToolCall | ToolActivity，client-tool detail |
| collabAgentToolCall | ToolActivity，delegation detail |
| subAgentActivity | 子 agent 活动关联 |
| webSearch | ToolActivity，search／open／find detail |
| imageView | ResourceResult，device-scoped image |
| sleep | ToolActivity，wait detail |
| imageGeneration | ToolActivity 与生成资源引用 |
| enteredReviewMode | ReviewBoundary，开始 |
| exitedReviewMode | ReviewBoundary，结束与原始结果 |
| contextCompaction | CompactionBoundary |

11 种服务端请求的职责如下；并非每一种都生成用户表单。

| 请求 | 处理位置 |
| --- | --- |
| item/commandExecution/requestApproval | ExecutionApproval |
| item/fileChange/requestApproval | ExecutionApproval，通过 item ID 找文件／patch |
| item/permissions/requestApproval | PermissionGrant |
| item/tool/requestUserInput | QuestionSet |
| mcpServer/elicitation/request | QuestionSet／ExternalInteraction，按 schema 类型 |
| item/tool/call | 客户端工具桥；未注册工具时明确失败，不执行未知工具 |
| account/chatgptAuthTokens/refresh | adapter 认证服务；不进入会话表单 |
| attestation/generate | 可选宿主能力桥；没有提供者则不宣称支持 |
| currentTime/read | 可选时间桥，按实际能力协商 |
| applyPatchApproval | 旧协议文件审批兼容 |
| execCommandApproval | 旧协议命令审批兼容 |

85 种通知不都属于 timeline：thread／turn／item 与 request 更新投影；account／模型／配置归运行环境；fs／search／process 归对应服务；realtime 音频／SDP 是媒体通道数据；Windows、remote control 等首期未启用能力明确分类为不支持或内部诊断。现已据 [inventory](../design/protocol/codex-0.166.0/inventory.json) 建立 [逐项研究路由表](research/macos-2026-11-03/codex-routes.json)，coverage 检查通过；它不是已实现的 adapter。增加类型时检查遗漏，不能用默认静默忽略掩盖 coverage。

## 用量、时间和错误

`UsageObservation` 建议包含 `Scope`（latestRequest／turn／session）、可空 input／output／cachedInput、source、turn ID、计数 epoch 与完整性。缺字段保持 unknown；cachedInput 是 input 子集。只有满足同一线程、可靠基线和完成边界时才生成 turn aggregate；其他 harness 也必须说明自己提供的是哪种口径。

`TurnTiming` 分开记录 harness elapsed、明确等待区间和应用 observed 时间。服务端 `durationMs` 不自动等于排除等待后的“工作耗时”；缺乏完整等待边界时不能悄悄减去猜测值。历史恢复没有时间证据时显示未知，实时本地时钟只能作为当前计时，完成后用确认数据冻结。

错误规范化为 authRequired、hostKeyUntrusted、deviceUnavailable、runtimeUnavailable、unsupportedCapability、invalidInput、conflict、overloaded、protocolMismatch、storageFailure 和 executionFailure 等。保留来源错误代码／可重试性／受限诊断引用；不能把 SSH 断线当成模型失败。

## 验证契约

优先使用真实 schema 校验过的 fixtures 和回放事件测试 reducer，再进行真实 runtime 检查：

- delta → final 一份内容；迟到 output 不重排 item；恢复 snapshot 后不重复回执。
- 两个 session 同时 streaming／pending，切换 UI 不停执行、不串草稿／模型／pager。
- 一个 request 多题完整提交、多 request 独立；resolved 和 submitting 竞态；多选、secret、数值／布尔类型。
- queue、steer、interrupt 的接受与终态分离；停止、断线和重启都不自动排空／重发队列。
- 没有 turn usage baseline、统计重置和断线补史时保持正确范围或未知。
- 远端 resource path 不读控制 Mac；工作区变化不扩大运行 session 的目录与权限。
- 未知 item 可读兜底，未知 server request 不默认允许；敏感参数不进入持久 raw log。

原始 wire payload 只在需要诊断或恢复的受限存储中保留，按类型脱敏并限额；不把账户 token、私钥、登录 URL 与秘密答案放进通用事件日志。中间结构自身带 schema version；新增字段可兼容读取，改语义时迁移 snapshot／journal，不能让新 adapter 用不同含义解释旧事件。

### Device runtime defaults and account presentation

Runtime options are typed Shioji launch defaults (`RuntimeOptions`), owned and atomically persisted by the device worker. Adapters declare the supported fields and translate arguments, configuration directories, environment variables, initial instructions and auxiliary title-model choices. Existing execution runtimes retain their accepted adapter; changing defaults does not stop their processes. The Codex adapter validates its allowed CLI options and reserves transport and ownership variables. Options are version-gated for older workers.

Account presentation uses a small public `RuntimeAccount` projection (authentication label, subscription label, identity and actual state). Credentials and native authentication response structures do not enter shared events or UI state. Login guidance and commands come from the adapter and are scoped to the selected device; unknown authentication state is never reported as logged in.

Model visibility, favorites and order are client menu preferences scoped by stable DeviceID and harness. They do not remove models from the authoritative catalog, modify accepted session configurations or turn a hidden model into an unavailable one.

## 应用内认证

2026-11-09 增量：独立可选 `harness.AuthenticationProvider` 提供中立的浏览器／设备验证码授权。worker 持有临时授权状态与稳定操作 ID，adapter 负责具体协议、来源登录 ID 与凭据存储；共享配置、事件与会话状态不携带具体认证结构。认证不借用会话运行时，不隐式退出已有账号，也不改变 Agent 启用选择。账号和模型经真实回读后更新，挑战不进入持久化投影。详见 [Agent 登录](agent-signin.md)。

### Skills management (protocol 2.25)

`runtime.skills.list/read/change` adds a harness-neutral inventory alongside the existing enabled-only `skills.list` reference picker. Device queries have no workspace; project queries carry only a stable workspace ID, resolved by its owning worker to accepted main/additional directories. The adapter reports ownership, display paths, actual enabled state, opaque identities/revisions and write availability. Shared code neither scans directories nor opens display paths.

The Codex adapter reads the installed runtime's `skills/list` output including disabled items and source scopes. Content reads revalidate the offered identity and accept bounded regular UTF-8 files only. Enablement is a version-checked native `config/batchWrite` to the user configuration's per-path Skill settings, preserving unrelated entries. This is native user-owned configuration for that offered path, not a synthetic workspace-local policy. Managed/built-in sources and project-inherited entries are read-only. Worker serialization and native expected versions protect concurrent changes; uncertain writes require refresh and are never automatically replayed.

Device settings place Skills before MCP. Workspace settings provide General and Skills tabs, scoped to the saved workspace and selected supported harness. Inherited sources link to the owning device configuration and return to the original workspace draft and reading state. These settings are absent from welcome/add-device setup. Catalog refreshes retain rows, connection/configuration/workspace changes invalidate callbacks, and unavailable configuration remains explicit rather than silently enabling a fallback.

## 会话的独立工作投影（2026-11-10）

`WorkActivity`、`WorkItem` 与 `WorkDetail` 表达子 Agent 和实际后台执行，与父会话的 Item／Turn／用量分开。Adapter 只从已拥有来源的结构化关系确认子工作；`Reference`、`OriginRef` 与 ID 为不透明引用，共享层不解析。主轮结束不结束子工作，观察中断改为 unknown，历史替换只清理被移除根轮次的工作；分叉保留前缀观察，但不继承实时控制权。

Worker 协议 minor 27 新增 `session.work` 只读查询及 `session.work.stop`。查询只读已接纳的 session-owned 数据，不启动或恢复执行。列表最多返回 128 项／96 KiB 摘要，优先活动工作，截断时明确提示；不删除设备端记录。详情最多返回最近 64 个 Item／384 KiB，客户端只保留 32 份详情。可选 `harness.WorkRestorer` 恢复已知关系，`WorkController` 执行独立停止；每项 `CanStop` 还需经过当前运行实例、来源和活动轮次检查。Codex 当前验证支持停止已知子 Agent 的活动轮；后台命令不提供未验证的停止按钮。

真实 Codex 0.167.0 集成测试使用独立 CODEX_HOME 与本地确定性模型服务，覆盖子轮开始先于启动工具返回、父轮完成后后台存活、独立停止子 Agent、命令后续输出与退出。UI 使用同一条右侧栏中的独立列表与详情，不创建应用会话承载子 Agent。

右侧子 Agent 与后台任务列表只展示最新已接纳用户消息所关联的工作，按来源创建顺序从新到旧排列，后续输出和状态修订不改变创建顺序。新的用户消息（包含当前轮次内的插入）清空旧列表、阅读位置和旧详情选择；Agent 正文、工具／请求结果、子工作输入、普通草稿和未投递队列均不触发。已有来源通过稳定 Item／Turn 引用及结构化 Agent 关联判断，不解析不透明 ID；轮次内插入后的未知来源记录不会猜测为当前消息的工作。清空仅改变展示，保留 worker 记录、运行中的执行、待处理请求和输入草稿；用户明确点击请求来源时仍能查看该来源的详情。

Minor 28 增加 `WorkInput`、`WorkInputOperation` 和可选 `harness.WorkMessenger`。`CanSteer` 与 `CanContinue` 分别说明当前子执行是否能追加或继续；共享层不解析源标识、不继承父会话的具体配置，也不把子输入替换为父输入。Worker 在调用 adapter 前持久化稳定操作标识并保留接纳顺序，快速输出不抢到用户消息前面；重复操作只返回回执，未知接纳只查询。进程恢复撤销实时能力，将未决发送置为 indeterminate，不自动重发。子输入不改变父消息、轮次或用量；未决输入仍占有执行边界，阻止共享 checkout 切换及服务替换。

原生详情采用 B 方案：默认收起输入入口，点击后以真实高度展开，草稿按设备／会话／子执行保留。发送、失败与查询状态仅影响当前子输入，主输入和共用请求栏保持独立。Codex 转译保留子线程已有配置，仅向已确认绑定的子执行追加或继续；隔离的真实 App Server 测试验证两种操作及回执查找。

`WorkDetail.PendingInput` 恢复未决输入的标识和正文，重开 GUI 或换客户端后仍只能查询，不自动重发。已验证停止的执行代际在同一恢复事务中撤销子执行控制、释放执行占用，并在未决回执中记录 `ExecutionStopped`；历史送达结果仍保留 indeterminate，不误报拒绝，也不永久阻挡目录切换与服务维护。Adapter 在异步调用前后核对不可变归属；查询成功还须匹配源消息的实际正文，不能只相信回显的客户端标识。

### Hooks management (protocol 2.46)

`HookCatalog`, `HookEntry`, `HookChange`, `HookRequest` and `HookOperation` are typed neutral contracts; the optional `harness.HookProvider` owns discovery, exact-definition mutation and process adoption. Source identifiers/revisions remain opaque. Per-entry capabilities keep managed, unknown and inherited definitions read-only. Adapter-specific hook handler names and native configuration paths remain inside the adapter.

The owning worker resolves device-global, workspace-primary and accepted-session contexts. It revalidates scope and catalog/definition revisions before writing, serializes with other native configuration changes and the next input boundary, and persists schema-14 definition-bound operation receipts. Uncertain delivery is reconciled by receipt and authoritative reads, never by resending approval onto a revised definition. Trust and enabled state are independent.

Global and workspace Hooks pages follow Skills navigation. Session run configuration inspects the existing process when supported; unloaded/archived sources remain configuration-only. Configuration refresh does not restart or interrupt an active turn. Every subsequent creation/resume/input confirms native hook configuration before dispatch; inability to confirm rejects that input rather than silently using stale trust. See [Hook management and validation limits](hooks.md).
