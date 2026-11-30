# 全量工具调用标题优化：现状与设计草案

状态：2026-11-30 已定稿并完成落地（已确认 Ryugi 决策：`q-hierarchy = opt-two-tone` 灰阶双层层级、`q-bash = opt-bash-desc` 描述优先回退命令）。

视觉稿：本地 Ryugi `artboard/tool-call-titles`（`preview` 前后对照交互原型、`catalog` 三端全量工具矩阵、`decisions` 双选型与 iOS 深浅双态适配）。画板内容为设计提案与夹具示例，不代表已落地的原生实现。

## 方向

- **产品**：个人开发者在 macOS 原生客户端与 iOS 移动端审阅 Claude Code、Codex、Antigravity 的执行时间线。
- **气质**：克制、高信噪比、位置稳定、三端语言一致。
- **目标**：不点开每一行工具调用，扫一眼时间线就能准确看懂 Agent 读了什么文件、搜了什么词、跑了什么命令、调了哪个 MCP／子代理、哪一步失败。
- **既有约束保持不变**：工具行 hover 仅提亮文字不刷底色（`internal/ui/tool_interaction_test.go`）；单行高度沿用 11 / 20 DIP；组标题继续保留「N 次工具调用 已完成／调用结束」结算回执（`internal/ui/tool_header_test.go`）；系统活动（上下文压缩、目标／后台续跑、自动审批、思考摘要）保留既有文案与交互。

---

## 1. 源码现状与根因

| 层次 | 现有实现 | 问题与副作用 |
| --- | --- | --- |
| Claude Code harness | `internal/harness/claudecode/runtime.go`、`work.go`、`conversations.go` 将 SDK 原始工具名（`Bash`、`Read`、`Glob`、`Grep`、`mcp__...`）直接写入 `item.Name`，把入参 JSON 塞进 `item.Text` | 1. 时间线满屏英文裸工具名，看不到具体命令、文件名、搜索词；2. `conversationui.IsGitCommand(item.Name)` 永远为 `false`，Git 分支图标失效；3. 桌面端右键 `commandCopyMenu(c, item.Name)` 复制的只是 `"Bash"`；4. 中英混排（英文工具名 + 中文「已完成」+ 中文「上下文已压缩」） |
| Codex harness | `internal/harness/codex/content.go` 对 `commandExecution`、`fileChange`、`imageView`、`mcpToolCall` 做了标题整理 | `webSearch` 仅有「搜索网页／打开网页」未带关键词或域名；`collabAgentToolCall` 仅有「启动代理」等动作词未带任务摘要；`imageGeneration` 未带提示词摘要；多文件变更未预告首个文件名 |
| Antigravity harness | `internal/harness/antigravity/events.go` 从 `RawInput` 提取命令，但读／改／搜／抓取保留 provider 原始英文 `update.Title` | 标题常出现 `Read /a/b/foo.go`、`Search ...`、`Fetch https://...` 等英文前缀或过长绝对路径 |
| 共享标题派生 | `internal/conversationui/tool_content.go: ToolTitle` 仅在 `file-read/file-edit/files` 且 `len(item.Files)==1` 时追加 basename | 只覆盖了 `Edit`/`Write` 成功且带 sidecar 的子集；`Read`/`Glob`/`Grep`/`Bash`/`Agent`/`MCP`/`Web*`/`Todo*` 均未覆盖 |
| 桌面 & 移动端渲染 | `internal/ui/content.go: activityHeading` 与 `cmd/shioji-mobile/transcript_content_ios.go: toolItem` | 除 `command` 外，只要 `item.Status != ""` 一律拼上「已完成」，整条时间线充斥冗余「已完成」字样；`MaxLines(2)` 导致长标题撑松纵向节奏 |

---

## 2. 统一信息公式与状态降噪

### 2.1 标题结构：`[动词] + 核心目标 + [· 次要元信息]`

`conversationui.ToolTitle` 从返回 `(title, inlinePath string)` 升级为结构化投影（同时可保留兼容方法或迁移 4 处调用点）：

```go
type ToolTitleInfo struct {
    Verb       string // 简短中文动词或 MCP 服务名；命令类为空
    Target     string // 核心对象：命令、文件名、搜索词、域名、子代理描述、MCP 工具名
    Meta       string // 次要上下文：行号范围、目录、页码、编辑次数、子代理角色、后台/多行标记
    CodeTarget bool   // Target 是否属于代码/路径/命令/正则，供等宽或微调字距使用
    Tooltip    string // 完整路径、完整命令或完整描述（桌面端悬停提示）
    InlinePath string // 标题已内联的文件路径，用于展开区去重
    Command    string // 规范化后的真实可执行命令（供 IsGitCommand 与右键「复制命令」）
    HideInput  bool   // 展开详情时是否跳过原始入参 JSON，避免与标题重复
}
```

### 2.2 单行状态标签降噪规则

| `item.Status` / `ExitCode` | 单条工具行显示 | 视觉语义 | 说明 |
| --- | --- | --- | --- |
| `completed`（且退出码为 0 或空） | **不显示（静默）** | — | 默认成功终态，全品类统一向 `command` 看齐，彻底移除满屏「已完成」 |
| `starting` | `正在启动` | `TextSubtle` | 活跃态保留 |
| `running` | `进行中` | `TextSecondary` | 活跃态保留 |
| `ExitCode != nil && *ExitCode != 0` | `退出码 N` | `Danger` | 非零退出码突出显示 |
| `failed` | `调用失败` | `Danger` | `tool_result.IsError` 或失败终态 |
| `declined` | `已拒绝` | `Warning` | 审批拒绝 |
| `interrupted` / `stopped` | `已中断` / `已停止` | `Warning` | 中断／停止 |
| `unknown` | `状态未知` | `TextSubtle` | 断线或未闭合历史记录 |

**组标题不变边界**：`N 次工具调用 已完成`／`N 次工具调用 调用结束` 属于整组收尾回执，继续保留原规则不动。

---

## 3. 全量工具映射规格（三端覆盖）

### 3.1 命令与文件类

| 来源 | 原始工具 / 类型 | 优化后标题 | 提取来源与兜底 |
| --- | --- | --- | --- |
| Claude / Codex / AG | `Bash` / `commandExecution` / `execute` | `<单行命令>` 或 `<description> · 多行脚本` | 见选型 `q-bash`；提取真实 `command` 同步驱动 `IsGitCommand` 与「复制命令」；`run_in_background=true` 附 `· 后台`；JSON 未闭合回退「执行命令」 |
| Claude | `Read` | `读取 <file>` `[· <start>-<end> 行]` `[· 第 <pages> 页]` | 从 `file_path` 取 basename；同组存在同名文件时补末级父目录（如 `claudecode/output.go`）；JSON 未闭合回退「读取文件」 |
| Claude | `Edit` | `编辑 <file>` | 从 `file_path` 或 `item.Files[0].Path` 取名；未闭合回退「编辑文件」 |
| Claude | `Write` | `写入 <file>` | 区分新建／覆写与局部修改；未闭合回退「写入文件」 |
| Claude | `MultiEdit` | `编辑 <file> · N 处` | 从 `file_path` 与 `len(edits)` 提取；未闭合回退「批量编辑」 |
| Claude | `NotebookEdit` | `编辑笔记本 <file>` | 从 `notebook_path` 取名；未闭合回退「编辑笔记本」 |
| Codex | `fileChange`（单文件） | `编辑/新建/删除/移动 <file>` | 按 `Files[0].Kind`（`add`/`delete`/`update`）及 `Destination != ""` 细分动词 |
| Codex | `fileChange`（多文件） | `编辑 N 个文件 · <first> 等` | 保留文件数量并预览首个文件名 |
| Antigravity | `read` / `edit` / `delete` / `move` | `读取/编辑/删除/移动 <file>` | 识别 `Read `、`Edit ` 等英文前缀或 `Files[0].Path` 统一为中文短动词 + 文件基名 |

### 3.2 代码检索、网页与图片类

| 来源 | 原始工具 / 类型 | 优化后标题 | 提取来源与兜底 |
| --- | --- | --- | --- |
| Claude | `Glob` | `查找文件 <pattern>` `[· <dir>]` | 取 `pattern`；有 `path` 时压缩为相对短目录；未闭合回退「查找文件」 |
| Claude | `Grep` | `搜索 "<pattern>"` `[· <scope>]` | 取 `pattern`；有 `path`/`glob`/`type` 时追加限定范围；未闭合回退「搜索代码」 |
| Claude | `ToolSearch` | `查找工具 <query>` | 延迟工具检索归类为 `search` 图标并展示 `query` |
| Claude | `WebSearch` | `搜索网页 "<query>"` | 提取 `query`；未闭合回退「搜索网页」 |
| Claude | `WebFetch` | `读取网页 <host/short-path>` | 去掉协议前缀并截短路径，完整 URL 放 Tooltip；未闭合回退「读取网页」 |
| Codex | `webSearch` (`search`) | `搜索网页 "<query>"` | 从无标签 text part 或 `查询` part 提取首个非空 query |
| Codex | `webSearch` (`openPage`) | `打开网页 <host/short-path>` | 从 `网页` resource part 提取 host + 短路径 |
| Codex | `webSearch` (`findInPage`) | `页内查找 "<pattern>"` | 从 `查找` part 提取 pattern |
| Codex | `imageView` | `查看图片 <file>` | 保持文件名基名，统一动词 |
| Codex | `imageGeneration` | `生成图片 <prompt 摘要>` | 从 `提示词` part 截取首行前 24 字，空则保持「生成图片」 |
| Antigravity | `search` / `fetch` | `搜索 <主题>` / `读取网页 <host/path>` | 剥离冗余英文前缀，格式与 Claude / Codex 对齐 |

### 3.3 子代理、MCP、技能、任务与控制类

| 来源 | 原始工具 / 类型 | 优化后标题 | 提取来源与兜底 |
| --- | --- | --- | --- |
| Claude | `Agent` / `Task` | `子代理 <description>` `[· <subagent_type>]` | 取 `description`；无描述时取 `prompt` 首行截断；未闭合回退「启动子代理」 |
| Codex | `collabAgentToolCall` | `<中文动作> <prompt 摘要>` | 覆盖全部 9 个动作（启动代理／发送代理输入／恢复代理／等待代理／关闭代理／发送代理消息／追加代理任务／中断代理／查看代理），有「任务」part 时补首行摘要 |
| Claude | `mcp__<server>__<tool>` | `<server> · <tool>` | 拆解双下划线命名，与 Codex `mcpToolCall` 完全统一；内置 `mcp__shioji_goal__report_goal` 专项映射为「汇报目标进度」 |
| Codex | `mcpToolCall` / `dynamicToolCall` | `<server> · <tool>` `[· <短主参>]` | 沿用 `server · tool`；当 JSON `arguments` 含明显短标识（如 `id`/`query`/`path`/`name`）时可选附弱元信息 |
| Claude | `Skill` | `技能 <skill>` `[· <args>]` | 取 `skill` 名称，有简短参数时作元信息 |
| Claude | `TodoWrite` | `更新任务清单 <N 项>` `[· 进行中 M]` | 统计 `todos` 总数与 `in_progress` 数量 |
| Claude | `TaskCreate` / `TaskUpdate` / `TaskList` / `TaskGet` / `TaskOutput` / `TaskStop` | `创建任务 <subject>` / `更新任务 <subject 或 #id>` / `查看任务列表` / `查看任务 <#id>` / `读取任务输出` / `停止任务` | 逐一映射中文语义短语 |
| Claude | `EnterPlanMode` / `ExitPlanMode` | `进入计划模式` / `提交实施计划` | 对应 `review` 展示语义 |
| Claude | `AskUserQuestion` | `向你提问 <首个问题/header>` | 取 `questions[0].question` 或 `header` |
| Claude | `Monitor` | `监听 <description 或首行命令>` | 归入 `wait` 图标 |
| Codex | `sleep` (`wait`) | `等待 <时长>`（行内紧跟） | 保持不可展开、`wait_duration_test.go` 行内对齐；完成后静默隐藏「已完成」 |
| Codex / 通用 | `functionCallOutput` / 未知自定义工具 | `调用 <name>` | 保留原始工具名，统一中文前缀并隐藏「已完成」 |
| 全端系统活动 | `compaction`、`reasoning`、`GoalContinuation`、`WorkContinuation`、`AutomaticApproval`、`review`、`context` | **保持既有专用文案** | 不被普通工具规则覆盖 |

---

## 4. 第 1 轮待确认选型（对应画板 `decisions` 页）

1. **`q-hierarchy`：单行标题是否采用双层灰阶层次？**
   - **方案 A（推荐）**：动词用弱灰（`--color-tool-verb`），核心目标提亮一档中性灰（`--color-tool-target`）且代码／路径／命令使用等宽字体，元信息弱灰（`--color-tool-meta`）；hover 时整行统一提亮到正文色，仍保持无底色克制风格。
   - **方案 B（备选）**：整行沿用现有单一 `TextMuted` 灰阶，零新增颜色层级。
2. **`q-bash`：Bash / 命令工具优先展示命令还是意图描述？**
   - **方案 A（推荐）**：单行命令优先显示规范化命令文本（与 Codex / Antigravity 统一），仅在命令包含换行或超过 120 字符且存在 `description` 时自动回退为 `description · 多行脚本`。
   - **方案 B（备选）**：只要存在 `description` 就优先展示描述，命令原文放入 Tooltip 与展开详情。

---

## 5. 排版、截断、展开去重与两端适配

- **单行收敛与省略**：标题由 `MaxLines(2)` 调整为单行收敛（保留 20 DIP 行高），防止长命令／长路径撑松时间线。文件路径超过宽度时优先中间省略（保留文件名），命令与搜索词尾部省略；桌面端完整内容写入 Tooltip。
- **iOS 移动端适配**：沿用 14 DIP 图标槽位与更紧凑缩进；窄屏宽度不足时优先隐藏 `Meta`（行号／目录／角色），保证 `Verb + Target` 完整可读；无 Tooltip 场景下点击即可展开看到完整路径与结果。
- **展开详情去重**：沿用 `conversationui.ToolResult` 已有思路，当 `HideInput == true` 且 `item.Text` 为原始入参 JSON、同时已存在可读 `item.Parts` 或 `item.Files` 时，隐藏重复的原始 JSON 块（`Bash` 在回退为 `description` 时则保留命令原文头部，确保不丢信息）。

---

## 6. 架构落点与实现避坑

1. **核心派生收敛到 `internal/conversationui/tool_content.go`**
   - Desktop（`internal/ui/`）与 iOS（`cmd/shioji-mobile/`）天然共享同一套结构化标题与 `ToolCommand(item)`。
   - **历史会话零迁移**：已落库的 Claude Code 会话记录中，`item.Name` 为原始工具名、`item.Text` 为入参 JSON，无需改动 `domain.Item` 持久化格式或执行数据迁移，打开旧会话即可生效。
2. **避免破坏 `claudecode` 内部名称匹配**
   - `internal/harness/claudecode/output.go: applyToolResult` 依赖 `item.Name == "Edit" || item.Name == "Write"` 与 `strings.HasPrefix(item.Name, "mcp__")` 判定 sidecar 归类；不要在入库前改写 `item.Name`，展示语义全部在 `conversationui` 派生。
   - 仅在 `sdkToolPresentation` 补齐遗漏分类（`ToolSearch` → `"search"`、`Monitor` → `"wait"`、`EnterPlanMode`/`ExitPlanMode` → `"review"`、`mcp__shioji_goal__report_goal` → `domain.GoalContinuationPresentation` 或保留 `"goal"`）。
3. **统一 `command` 识别链**
   - 新增 `conversationui.ToolCommand(item) string`：对 Claude Code `Bash` 从 JSON 解析 `command`，对 Codex / Antigravity 直接返回 `item.Name`。
   - 将 `internal/ui/transcript.go`、`internal/ui/content.go`、`internal/ui/session_work.go`、`cmd/shioji-mobile/tool_transcript_ios.go` 中传给 `IsGitCommand` 与 `commandCopyMenu` 的 `item.Name` 全部切换为 `conversationui.ToolCommand(item)`。
4. **流式生成态与回归验证**
   - 流式 `tool_use` 刚开始尚未凑齐合法 JSON 时，解析失败自动回退为纯中文兜底动词（如「读取文件」「执行命令」），待 JSON 闭合后借助现有 180 ms `ContentTransition` 平滑过渡。
   - 实施时需同步更新并覆盖单元测试：`internal/conversationui/` 全量工具表驱动单测、同组同名文件消歧单测、流式半截 JSON 兜底单测，以及 `internal/ui/wait_duration_test.go`（已完成 wait 静默状态）、`tool_interaction_test.go`、`tool_header_test.go` 和 iOS 对应回归测试。
