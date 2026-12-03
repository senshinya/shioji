# Claude Code 订阅账号接入与会话导入设计方案

为 Shioji 接入原生 Claude Code 订阅登录（系统默认账号 + 多账号独立 Profile）、订阅额度查询与外部 Claude Code 会话导入；本机无可用 Claude 订阅账号，所有协议、CLI 调用、SDK 探测、字段映射与错误语义均严格对齐 Lody 与 t3code 源码实现。

## 1. 上游基线与本机核验事实

- **Lody**：`LodyAI/Lody@799ed29544d7f041851bdf6d42d65ac0d3484879`
  - 登录/探测驱动：`apps/cli/src/agent/acp-authentication.ts`、`acp-authentication-output.ts`、`setting.ts`、`claude-env-conflict.ts`
  - 订阅额度资格规则：`packages/shared/src/subscription-quota.ts`
- **Lody Claude Adapter**：`LodyAI/acp-extension-claude@f5245face1736ad72e84c314032612abfb38699a`
  - `claude auth status --json` 解析与 `planTier` 映射：`src/auth-status.ts`、`src/auth-status-reporter.ts`
- **t3code**：`pingdotgg/t3code@e0661db2c851d1c8c2f126d37c40dc3e665e5ec6`
  - SDK 无推理探测、认证判定、模型目录与额度查询：`apps/server/src/provider/ClaudeProvider.ts`、`Drivers/ClaudeHome.ts`、`claudeUsageLimits.ts`、`orchestration-v2/Adapters/ClaudeAdapterV2.ts`
- **Shioji 本机核验**：
  - 已锁定受管依赖 `@anthropic-ai/claude-agent-sdk@0.3.312`（`internal/harness/managedagent/install.go`），实测原生包含 `initializationResult()`、`accountInfo()`、`supportedModels()` 及 `usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET({ skipBehaviors: true })`（走控制请求 `get_usage`）。
  - 本机 `claude 2.1.312` 原生支持 `claude auth login --claudeai`、`claude auth status --json`（未登录时退出码为 `1` 且 `stdout` 仍打印合法 JSON）、`claude auth logout`。

---

## 2. 目标、非目标与已确认决策

### 目标（用户已确认）
1. **一步到位支持两种订阅形态**：
   - **系统默认 Claude Code**（`id: "claude"`）：复用执行设备原生 `~/.claude` 登录态。
   - **独立订阅 Profile**（`ProfileModes: [AgentProfileAccount]`）：在执行设备创建独立 `agent-profiles/<uuid>` 目录，通过 `CLAUDE_CONFIG_DIR` 隔离多账号。
2. **一步到位接入订阅额度（Quota）**：新增 `domain.QuotaKindClaude = "claude"`，支持左侧额度面板轮询刷新与运行期 `rate_limit_event` 实时更新。
3. **不提供重新登录 / 退出登录入口**：
   - 系统默认 `claude` 在未登录或登录过期时显示「登录」，已登录后不提供「重新登录」或「退出登录」按钮（仅保留账号展示与「重新检测」），worker 侧同时拒绝已认证状态下的重复登录请求。
   - 独立订阅 Profile 沿用现有绑定规则（`Authorized=true` 后永久绑定不可重新登录，含凭据过期场景；换号或过期恢复需新建 Profile，或在设备终端刷新该目录凭据后点击「重新检测」）。
4. **放开导入 Claude Code 会话**：为 `claudecode`（系统默认 `claude`、独立订阅 Profile 以及既有的 `anthropic` API Profile）打开 `Capabilities.ConversationImport = true`，完整支持列表、预览、只读导入与独立分叉接续。
5. **严格复用既有基础设施，不破坏自定义 Anthropic API**：保留 `domain.AgentAnthropic`（`ProfileOnly: true`，`AgentProfileAPI`）及其回环凭据代理、单模型配置。

### 非目标
- 不通过 `/usr/bin/security` 直接读取 macOS Keychain（避免系统授权弹窗、SSH 无头会话卡死及凭据越界读取）。
- 不支持自定义 API Profile（`anthropic`）查询订阅额度。
- 不实现自动多账号轮换（规避服务条款风险，与 t3code 一致）。
- 不接入 Anthropic Console API 计费登录（`--console`）；订阅登录固定使用 `--claudeai`。

---

## 3. 架构与核心设计

### 3.1 同包双角色注册（`internal/harness/claudecode`）

参照 `codex` 同包注册 `codex` / `deepseek` / `responses` 的模式（`internal/worker/defaults.go`），在 `claudecode` 包内通过模式字段区分三种实例：

| 实例形态 | `Descriptor.ID` | `ProfileOnly` | `ProfileModes` | `claudeConfigDir`（传给 CLI/SDK） | `stateDir`（Shioji 私有状态） | 认证方式 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 系统默认 Claude Code | `domain.AgentClaude` (`"claude"`) | `false` | `[AgentProfileAccount]` | **不传 `CLAUDE_CONFIG_DIR`**（原生 `~/.claude`） | `<workerState>/claude-system` (0700) | 订阅 OAuth |
| 独立订阅 Profile | `<profile-uuid>` | — | `nil` | `CLAUDE_CONFIG_DIR=<workerState>/agent-profiles/<uuid>` | `<workerState>/agent-profiles/<uuid>` | 订阅 OAuth |
| 自定义 Anthropic API Profile | `<profile-uuid>`（来自 `domain.AgentAnthropic`） | `true`（模板） | `[AgentProfileAPI]`（模板） | `CLAUDE_CONFIG_DIR=<workerState>/agent-profiles/<uuid>` | `<workerState>/agent-profiles/<uuid>` | 回环代理 + `settings-api.json` |

**目录与安全隔离原则**（严格对齐 t3code `ClaudeHome.ts`）：
- **绝不修改 `HOME`**：改变 `HOME` 会隐藏 macOS Keychain 中的 Claude 凭据；多账号隔离只用 `CLAUDE_CONFIG_DIR`。
- **保持 `CLAUDE_CONFIG_DIR` 字面路径一致**：不对其做 `EvalSymlinks`，确保登录、探测与会话进程在 macOS Keychain 中命中同一个 service hash。
- **不污染原生 `~/.claude`**：系统默认模式下，`capabilities.json`、`shioji-history/*.json`、`shioji-skill-plugins/`、`skillSelections`、`hookTrustFile`、`.mcp.json`、附件目录、`.import-*` 临时目录均写入 `stateDir`（`<workerState>/claude-system`）；Hooks 用户级定义只读扫描原生 `~/.claude/settings.json`，Skills 发现扫描原生 `~/.claude/skills` + 项目 `.claude/skills`。
- **统一配置隔离（默认工程裁定）**：系统默认 `claude` 与独立订阅 Profile 均维持 `settingSources: []`（由 Shioji 显式注入已审批的 Hooks、托管 `<stateDir>/.mcp.json` 与发现到的 Skills），不静默加载未核对的 `~/.claude.json` MCP、项目 `.mcp.json` 或自动执行项目 Hooks，保证与既有安全边界一致。
- **沙箱读保护**：继续保持 `denyRead: ["/Users"]` 与 `privateProfiles` 保护，防止 Agent 工具读取本机 `~/.claude` 或其他 Profile 目录。

### 3.1.1 已有设备发现、可见性与受管工具链补装（默认工程裁定）

1. **老设备 `runtime-settings.json` 兼容发现**：
   - 现有设备若 `runtime-settings.json` 已有非空 `selected` 列表（早于 `claude` 上线），worker 启动时若 `"claude"` 不在 `selected` 且未在 `system-agent-profiles.json` 中登记，仍允许一次轻量级系统发现探测（不阻断启动）；仅当探测确认设备原生 `~/.claude` 已存在有效登录时，通过 `migrateSystemAgentProfiles()` 自动纳入 `system-agent-profiles.json` 并启用。
2. **未登录系统 `claude` 的界面可见性**：
   - 与 Codex / Antigravity 保持完全一致：Device → Profiles（macOS `deviceProfileRows` / iOS `device_pages_ios.go`）只展示 `HasSystemProfile() == true` 的系统 Profile 与已创建的独立 Profile；未登录的设备统一通过「新增 Profile」或欢迎引导接入 Claude Code（欢迎页展示全部内置系统 Agent，首次登录后自动登记系统 Profile）。
3. **缺失受管工具链（Node / SDK / CLI）时的入口与补装**：
   - 在 `domain.RuntimeInstallation` 新增中立能力字段 `AutoInstall bool`（`json:"autoInstall,omitempty"`）与 `CanRepairRuntime()` 能力扩展（覆盖系统默认 `claude` 与账号型 Profile，不再局限于 `AgentProfileAPI`）。
   - `claudecode` 声明 `AutoInstall: true`：macOS（`device_profiles.go`）与 iOS（`device_pages_ios.go` / `agent_profiles_ios.go`）对 `AutoInstall == true` 的 Agent，即使 `Issue == RuntimeMissing` 也允许在「新增 Profile」中选中，登录按钮文案为「安装并登录」并实时展示 `SignInStatus.Setup` 下载进度。
   - 若设备已登录原生 `~/.claude` 但缺少受管 Node/SDK（约 51 MB）：Layer 1（`claude auth status --json`）确认已登录后，**不在 20s 后台 catalog 探测中静默下载**，而是置 `Installation.Issue = RuntimeMissing`、`Installation.CanRepair = true` 并保留已识别的 `Account` 信息，在设备配置页提供显式「安装运行环境」按钮（复用 `runtime.signin.start` 的 runtime repair 路径与下载进度展示）。

### 3.2 订阅登录流程（对齐 Lody `acp-authentication.ts` + Shioji `SignInChallenge`）

1. **受管运行时按需准备（突破 `BeginSignIn` 25s 限制）**：
   - `worker/signin.go` 新增可选接口 `harness.SignInProgressProvider`（`BeginSignInWithProgress(ctx, method, progress)`），并在 `SignInStarting` 阶段对实现该接口的 adapter 解除 25s 短超时（沿用整个登录的 10 分钟 context，下载进度经 `SignInStatus.Setup` 推送给客户端；真正拉起 CLI 后对“等待首条 OAuth URL”仍保留 25s 超时）。
   - 登录前调用 `ensureToolchain(ctx, progress)`：若设备已有兼容 `claude` CLI 且受管 Node/SDK 已安装，直接秒过；若缺失，自动下载校验受管工具链，使裸 Mac 也能零手动配置完成订阅登录。
2. **启动命令与环境变量**：
   - 命令：`<claude-binary> auth login --claudeai`
   - 工作目录：独立临时目录或 `os.homedir()`（仅用于进程 cwd，不写入文件）
   - 进程组：`SysProcAttr{Setpgid: true}`，取消或超时统一 `syscall.Kill(-pid, syscall.SIGKILL)`
   - 管道：`stdin`/`stdout`/`stderr` 全接 pipe
   - 环境变量：
     - 保留真实 `HOME` 与登录 shell `PATH`；
     - 注入 `NO_COLOR=1`、`DISABLE_AUTOUPDATER=1`、`BROWSER=/usr/bin/true`（防止在远端/无头机拉起远端浏览器；**不设 `SSH_CONNECTION` 或 `NO_BROWSER`**，避免改变 `auth login --claudeai` 行为）；
     - 独立订阅 Profile 注入字面 `CLAUDE_CONFIG_DIR=<profile-home>`；系统默认不设 `CLAUDE_CONFIG_DIR`；
     - **剥离冲突变量**（对齐 Lody `claude-env-conflict.ts` + t3code `ClaudeHome.ts`）：删除 `ANTHROPIC_API_KEY`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_BASE_URL`、`ANTHROPIC_CUSTOM_HEADERS`、`ANTHROPIC_MODEL`、`ANTHROPIC_DEFAULT_*_MODEL`、`CLAUDE_CODE_USE_BEDROCK`/`VERTEX`/`FOUNDRY`、`CLAUDE_CODE_SKIP_*_AUTH`、`AWS_BEARER_TOKEN_BEDROCK`、`ANTHROPIC_VERTEX_PROJECT_ID`、`CLOUD_ML_REGION`、`CLAUDE_CODE_OAUTH_TOKEN`、`CLAUDE_CODE_OAUTH_REFRESH_TOKEN`、`CLAUDE_CODE_SESSION_ACCESS_TOKEN`、`FORCE_COLOR`、`ELECTRON_RUN_AS_NODE` 以及 12 个宿主会话变量（`CLAUDECODE`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_HOST_SESSION_ID`, `CLAUDE_CODE_CHILD_SESSION`, `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_MESSAGING_SOCKET`, `CLAUDE_CODE_MESSAGING_TOKEN`, `CLAUDE_CODE_EXECPATH`, `CLAUDE_CODE_DESKTOP_APP_VERSION`, `CLAUDE_EFFORT`, `CLAUDE_PID`, `CLAUDE_AGENT_SDK_VERSION`）。
3. **增量输出解析与授权码提交（已实测确认）**：
   - 本机实测 `claude 2.1.312` 在非 TTY pipe + `BROWSER=/usr/bin/true` 下输出：
     `If the browser didn't open, visit: https://claude.com/cai/oauth/authorize?code=true&...&redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&...` 及 `Paste code here if prompted > `。
   - CLI 使用网页端 `platform.claude.com/oauth/code/callback` 展示授权码并从 `stdin` 读回，**不监听 localhost 回调端口**，因此**不需要 `SignInChallenge.Callback` 端口转发**，本机 Mac、远程 Mac（SSH / Tailscale）与 iOS / iPadOS 三端完全统一走 `ManualCode: true`。
   - 增量缓冲 stdout + stderr（上限 32 KiB），先剥离 ANSI VT 控制符，匹配 `https://` URL，校验域名白名单：host 为 `claude.com` / `*.claude.com` / `claude.ai` / `*.claude.ai` 且 path 包含 `/oauth/`（对齐 Lody `acp-authentication-output.ts:24-29`），去掉尾部标点 `),.;`。
   - 捕获 URL 后立即返回 `domain.SignInChallenge{URL: url, ManualCode: true}`。
   - 用户在浏览器完成授权后复制授权码粘贴进输入框，通过 `runtime.signin.code` 调用 `SubmitCode(ctx, code)`；校验 `trim` 后非空、长度 ≤ 4096、不含 `\r`/`\n`/`\x00`，写入 `code + "\n"` 并关闭 `stdin`（写入失败按 `DeliveryError{Uncertain: true}` 处理，与 Antigravity 一致）。若未来版本 CLI 在本机直接自动完成并 exit 0，`Wait()` 同样无缝进入登录确认。
4. **登录后确认（`Wait`）**：
   - 进程退出码非 `0` 直接失败。
   - 进程退出码 `0` 后，先执行一次 `claude auth status --json` 核验 `loggedIn == true && authMethod != "none"`（确保该 `CLAUDE_CONFIG_DIR` 确实已落盘/入 Keychain，**不检查 `.credentials.json` 文件**，因为 macOS 2.x 存在 Keychain）。
   - 再触发一次完整 SDK 探测刷新模型目录、账号信息与权限能力；若探测暂未成功但账号已确认，返回 `SetupError{Account: account, Message: "已登录，模型目录暂未确认，请重新检测"}`（沿用 Antigravity 既有语义）。
5. **禁止重新登录的精确实现（不破坏新增 Profile 入口）**：
   - 在 `domain.RuntimeInstallation` 新增 `NoReSignIn bool`（`json:"noReSignIn,omitempty"`）。
   - 系统默认 `claude` 的 `Installation()` 始终在 `SignInMethods` 中声明 `[domain.SignInBrowser]`（保证 `deviceProfileProviders()` 始终能列出 Claude Code 作为「新增 Profile」候选），同时设置 `NoReSignIn: true`。
   - UI（`internal/ui/agent_signin.go`）：当 `accountAuthenticated(info.Account) && info.Installation.NoReSignIn` 时，不渲染「登录/重新登录」按钮，仅展示脱敏邮箱/订阅状态与「重新检测」按钮。
   - Worker / Adapter 守卫：`claudecode.Adapter.BeginSignIn` 在启动前先探测状态，若当前已是 `authenticated` 则直接返回 `harness.Unsupported("already-authenticated")`，防止任何客户端绕过 UI 触发重复登录。
   - 独立 Profile 沿用现有 `applyProfileBinding()`（`Authorized=true` 后清空 `SignInMethods`）。

### 3.3 状态探测、账号元数据与模型目录（CLI JSON + SDK 组合）

分两层探测，兼顾启动速度与字段完整度：

#### 第一层：`claude auth status --json`（超时 8s）
- 执行同环境（已剥离冲突 env、独立 Profile 带字面 `CLAUDE_CONFIG_DIR`）的 `<claude-binary> auth status --json`。
- **退出码处理**（对齐 `acp-extension-claude/src/auth-status-reporter.ts:304-314`）：
  - 若因超时被 kill，返回 `unknown`（不覆盖已有缓存，不误判未登录）；
  - 若退出码为 `1` 但 `stdout` 包含合法 JSON 且 `loggedIn` 为布尔值，正常解析（这是官方 CLI 的未登录约定）。
- 解析字段：`loggedIn`, `authMethod`, `apiProvider`, `apiKeySource`, `email`, `orgId`, `orgName`, `subscriptionType`, `planTier`。
- 未登录快捷返回：当 `apiProvider == "" || apiProvider == "firstParty"` 且 `!loggedIn` 且 `apiKeySource == ""` 时，直接返回 `&harness.SetupError{Issue: domain.RuntimeSignInRequired, Message: "请登录 Claude Code 订阅账号"}`，无需启动 Node/SDK 进程。

#### 第二层：SDK 无推理初始化探测（改造 `model-sdk.mjs`，超时 25s）
- 仅在第一层确认已登录（或无法确定需要 SDK 裁决）时执行。
- 复用并扩展 `model-sdk.mjs` 支持两种模式：
  - `mode=api`：保留现有逻辑（无真实凭据、假 endpoint 仅探测权限与静态模型能力）；
  - `mode=account`：保留真实 `HOME`、剥离冲突 env、独立 Profile 传字面 `CLAUDE_CONFIG_DIR`，调用 `query()` 传入**永不 yield 的 `Readable`/async generator**，等待 `const init = await session.initializationResult()`，然后并行调用 `session.supportedModels()`、`session.setPermissionMode` 探测和可选的 `session.usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET({ skipBehaviors: true })`，最后 `prompts.push(null); session.close()`。
- **副作用隔离**（对齐 t3code `ClaudeProvider.ts:274-294`）：
  - `persistSession: false`、`settingSources: []`、`tools: []`（主探测用最小工具集或空集）、`mcpServers: {}`、`settings: { disableAllHooks: true, ... }`；
  - 环境变量增加 `ENABLE_CLAUDEAI_MCP_SERVERS=false`、`CLAUDE_CODE_AUTO_CONNECT_IDE=0`、`CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL=1`；
  - 检测 `/Library/Application Support/ClaudeCode/managed-mcp.json`（macOS）：存在时省略 `strictMcpConfig: true`，不存在时传 `strictMcpConfig: true`。
- **认证判定与模式归类规则**（对齐 t3code `ClaudeProvider.ts:211-225` + `acp-extension-claude/src/auth-status.ts:295-354`，消除 Layer 1 与 Layer 2 歧义）：
  - Layer 1 与 Layer 2 均使用同一套已剥离冲突 env 的环境（且 Layer 1 传入 `--settings '{"env":{}}'` 或在非订阅判定时与 SDK 一致）。
  1. 若 `apiProvider` 存在且不为 `"firstParty"` → 归类为非订阅外部后端（`Account.Mode = "api"`, `Label = 外部后端名`，**不启用订阅 Quota**）；
  2. 若 `apiKeySource` 非空且不为 `"none"`（例如本机 `~/.claude/settings.json` 配置了 `apiKeyHelper`）→ 归类为 `Account.Mode = "api"`（**不启用订阅 Quota**，与 Claude Code 鉴权优先级及 Lody/t3code 保持一致）；
  3. 否则若 `tokenSource != "none"` 或 `email` / `subscriptionType` 非空或 CLI `loggedIn == true` → 归类为订阅账号（`Account.Mode = "account"`, `State = "authenticated"`, 启用订阅 Quota）；
  4. 否则判定为 `RuntimeSignInRequired`（未认证）。
- **订阅层级归一化**（合并 CLI `planTier` 与 SDK `subscriptionType`）：
  - `max_20x` / `claudemax20xsubscription` / `max20` → `Claude Ultra`
  - `max_5x` / `claudemax5xsubscription` / `claudemaxsubscription` / `max` / `maxplan` / `max5` → `Claude Max`
  - `claudeprosubscription` / `pro` → `Claude Pro`
  - `claudeteamsubscription` / `team` → `Claude Team`
  - `claudeenterprisesubscription` / `enterprise` → `Claude Enterprise`
  - `claudefreesubscription` / `free` → `Claude Free`
  - 其余非空字符串做 Title Case，前缀保持恰好一个 `"Claude "`。
- 填充 `domain.RuntimeAccount`：`Mode: "account"`, `State: "authenticated"`, `Label: "Claude Code"`, `Identity: email`, `Subscription: planLabel`。
- **多模型目录**：把 `supportedModels()` 返回的模型列表完整映射为 `[]domain.Model`（含 `ID: value`、`Name: displayName || value`、`Efforts`、`Fast: supportsFastMode`），并按 `runtimeVersion`（CLI/Node/SDK 文件指纹 + account 身份哈希）缓存于 `stateDir/capabilities.json`（schema 升为 v3，缓存键包含账号标识，切换账号自动失效）。

### 3.4 订阅执行期与 `runtime.go` / `agent-sdk.mjs` 解耦

1. **跳过回环代理**：订阅模式下 `runtime.start()` 不调用 `r.config.connect()`，不设置 `ANTHROPIC_BASE_URL` / `ANTHROPIC_API_KEY`。
2. **环境变量构造**：
   - API 模式保持现状；
   - 订阅模式保留真实 `HOME`，按 3.2 剥离冲突与宿主会话变量，设置 `DISABLE_AUTOUPDATER=1`、`CLAUDE_CODE_RESUME_INTERRUPTED_TURN=0`（**不设 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`**）；独立 Profile 设置字面 `CLAUDE_CONFIG_DIR=<profile-home>`，系统默认不设 `CLAUDE_CONFIG_DIR`。
3. **动态模型路由**：
   - `runtime.Validate(cfg)`：API 模式校验 `cfg.Model == r.config.Model`；订阅模式校验 `cfg.Model` 在 `r.ready.Models` 目录中（允许为空时由 `r.ready.Models[0]` 兜底或按既有 worker 模型核验逻辑）。
   - `runtime.start()` 传入 `s.Config.Model` 而非 `r.config.Model`；同会话换模型时通过 `agent-sdk.mjs` 支持 `setModel` 或重启 session（对齐既有会话模型切换行为）。
   - `title.go`：订阅模式下使用当前会话模型（或目录中轻量 Haiku/默认模型）生成标题，不再依赖 `r.config.Model`。
4. **managed-mcp.json 兼容**：`agent-sdk.mjs` 接收 `strict_mcp_config: boolean`，存在系统 `managed-mcp.json` 时传 `false`。
5. **运行期认证过期处理**（对齐 t3code `ClaudeAdapterV2.ts:12277-12293`，默认工程裁定）：
   - 捕获流式帧中的 `error === "authentication_failed"`；若伴随 HTTP `403`（权限拒绝），原样透传错误信息，不误导重登；
   - 否则以 `TurnFailure{Class: "auth"}` 结束当前轮，并让 `worker/adapters.go` 的 `onHarnessEvent` 在收到 `auth` 类终态且消息明确指向登录失效时触发一次 `reportRuntimeSetup(sessionID, runtime, &harness.SetupError{Issue: domain.RuntimeAuthenticationExpired, ...})`，及时将设备目录状态更新为 `RuntimeAuthenticationExpired`（无需新增专用事件类型）。
   - 系统默认 `claude` 在 `RuntimeAuthenticationExpired` 时恢复显示「登录」按钮；已绑定的独立订阅 Profile 维持既有绑定规则，不提供原位重登，提示新建 Profile 或在终端刷新凭据后重新检测。

### 3.5 订阅额度查询与实时推送（对齐 t3code `claudeUsageLimits.ts`）

1. **领域与资格**（`internal/domain/quota.go`、`internal/worker/quota.go`）：
   - 新增 `domain.QuotaKindClaude = "claude"`。
   - `QuotaSupportKind()` 与 `worker.quotaEligibilityError()`：
     - 系统默认 `claude`（且 `Account.Mode != "api"`）→ `QuotaKindClaude`；
     - 独立 Profile（`Profile.HarnessID == domain.AgentClaude && Profile.Mode == domain.AgentProfileAccount` 且未停用）→ `QuotaKindClaude`；
     - `domain.AgentAnthropic` 及其自定义 API Profile → 不支持。
2. **轮询实现（`harness.QuotaProvider` + `harness.QuotaRuntime`）**：
   - 在 `claudecode.Adapter` 实现 `Quota(ctx, scope)`，在 `runtime` 实现 `ReadQuota(ctx)`：
     - 存在活跃会话 `agent-sdk.mjs` 时，可直接复用同一会话的 `session.usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET({ skipBehaviors: true })`（新增 bridge 指令 `get_usage`），零额外进程开销；
     - 无活跃会话时，启动 `model-sdk.mjs`（`usageOnly` 模式，超时 20s）完成 `initializationResult()` 后立即调 `usage_EXPERIMENTAL_...({ skipBehaviors: true })` 并退出。
   - **字段映射**（严格对齐 `t3code/apps/server/src/provider/claudeUsageLimits.ts`）：
     - 若 `!rate_limits_available` → 返回 `&harness.QuotaError{Message: "当前账号不支持订阅额度查询", Unsupported: true}`；
     - `five_hour` → `QuotaWindow{ID: "five_hour", Label: "5h", WindowMinutes: 300, UsedPercent: clamp(utilization), ResetAt}`；
     - `seven_day` → `QuotaWindow{ID: "seven_day", Label: "7d", WindowMinutes: 10080, UsedPercent: clamp(utilization), ResetAt}`；
     - `model_scoped[]` → `QuotaWindowGroup{ID: "seven_day_<token>", Name: display_name, Windows: [QuotaWindow{Label: display_name, WindowMinutes: 10080, UsedPercent, ResetAt}]}`，并记录首个 `overageIncluded` 名称供流式事件对齐；
     - `spend`（优先，检查 `enabled` 与币种/小数位一致）或 `extra_usage`（`is_enabled == true`）→ 映射为 `QuotaSpendLimit`；
     - `PlanType` 取账号归一化后的订阅层级（如 `Claude Max` / `Claude Pro`）。
     - 若探测判定未登录，返回 `&harness.QuotaError{AuthUnavailable: true, Message: "尚未登录 Claude Code 订阅账号"}`。
3. **运行期流式推送**：
   - `agent-sdk.mjs` 将 SDK 的 `rate_limit_event`（含 `rateLimitType`, `utilization`, `resetsAt`, `status`）转发给 Go `runtime`。
   - `runtime` 换算 `usedPercent = utilization * 100`（注意：`get_usage` 是 `0–100`，`rate_limit_event` 是 `0–1`），合并到最近快照后经 worker 的 `recordQuotaPush` 广播（遵循 `worker/quota.go` 现有 push 优先于旧 poll 规则）。
   - 未曾探测到 `overageIncluded` 名称前，丢弃匿名的 `seven_day_overage_included` 流式帧，防止出现无法归并的重复行（对齐 t3code `claudeUsageLimits.ts:166-184`）。

### 3.6 放开 Claude Code 会话导入（`conversations.go`）

1. **打开能力开关**：在 `claudecode` 的 `readiness()` 中设置 `Capabilities.ConversationImport = r.externalHome != ""`（或目标来源目录存在）。系统默认 `claude`、独立订阅 Profile 及既有 `anthropic` API Profile 均可导入本机 `~/.claude` 中的外部 Claude Code 历史。
2. **修复系统默认模式的目录隔离（复审关键发现）**：
   - `Conversations()` / `ReadConversation()` / `ImportConversation()` 继续只读扫描 `r.externalHome`（`~/.claude`）。
   - `PrepareConversation()`：
     - 临时 `staging` 目录建在 `r.stateDir` 下（`<workerState>/claude-system/.import-*` 或 `<profile-home>/.import-*`），**绝不在 `~/.claude` 下建临时目录**；
     - Shioji 分叉元数据 `forkPath()` 写入 `r.stateDir/shioji-history/<thread>.json`；
     - 分叉产出的独立 `fork.SessionID.jsonl` 写入 Claude 实际会话目录（系统默认写入 `~/.claude/projects/...`，独立 Profile 写入 `<profile-home>/projects/...`），源 `.jsonl` 文件全程只读不改。
   - **去重**：worker 层 `listConversations` 已通过 `s.store.ImportedConversation(w.ID, harnessID, sourceRef)` 标记已导入项；同时系统默认 `claude` 的 `Conversations()` 应过滤掉 `r.stateDir/shioji-history/` 中已登记为 Shioji 内部 fork 目标的 `fork.SessionID`（避免 Shioji 自己分叉出的副本再次作为外部 CLI 会话出现在导入列表中）。

### 3.7 UI 与跨端适配

- **macOS（`internal/ui`）**：
  - `agent_signin.go`：
    - `agentManualAuthorization()` 将 `Label("Google 授权码")` 改为 harness 中立的 `Label("授权码")`，placeholder 改为 `"粘贴授权码或回调地址"`。
    - `agentAuthentication()`：当 `accountAuthenticated(info.Account) && info.Installation.NoReSignIn` 时隐藏「重新登录」按钮，仅显示账号信息与「重新检测」；当 `info.Installation.Issue == domain.RuntimeMissing && info.Installation.CanRepair` 且已登录时提供「安装运行环境」按钮。
    - 登录准备阶段若 `u.status.Setup != nil && u.status.Setup.Phase == "downloading"`，在状态文本展示受管运行环境下载进度（复用已有 `SignInStatus.Setup`）。
  - `quota_panel.go`：`quotaKindTag()` 增加 `case domain.QuotaKindClaude: return "订阅"`。
  - `device_profile_page.go` / `device_profiles.go`：`claude` 的新增 Profile 表单仅展示「账号授权」模式，对 `AutoInstall == true` 不因 `RuntimeMissing` 过滤，创建后直接进入「安装并登录」/ 浏览器授权 + 授权码回填流程。
  - `domain.AgentProfile.SupportsEffortOverrides()` 补充 `domain.AgentClaude`。
- **iOS / iPadOS（`cmd/shioji-mobile`）**：
  - `device_pages_ios.go` / `agent_profiles_ios.go` / `agent_signin_ios.go` 同步支持 `AutoInstall`、`NoReSignIn`、`CanRepairRuntime()` 与通用 `ManualCode` 文案，复用既有通用 `QuotaSnapshot` 展示。

---

## 4. 无真机订阅账号下的验证策略

因本机无可用 Claude 订阅，交付验证严格分层，不混淆夹具与真机行为：
1. **真实未登录 CLI 探测测试**：使用本机真实 `claude 2.1.312` + 受管 `claude-agent-sdk@0.3.312` 实测 `auth status --json`（exit 1 + JSON）、未登录拒绝与受管工具链路径解析。
2. **伪造 CLI + 伪造 SDK 完整契约测试**（对齐 Lody `acp-authentication.test.ts` 与 t3code `ClaudeProvider.test.ts` / `claudeUsageLimits.test.ts` 的真实响应格式）：
   - 覆盖本机自动回调（exit 0，不提交 code）与远程手工回填（stdout 输出 `claude.ai/oauth/...`，经 `SubmitCode` 写 `stdin` 后 exit 0）；
   - 覆盖取消（杀进程组）、超时、坏 URL 拒收、已认证拒绝重新登录、独立 Profile `CLAUDE_CONFIG_DIR` 字面路径透传与冲突 env 剥离；
   - 覆盖 `auth status --json` 与 SDK `init.account` 合并、`planTier`（`max_5x`/`max_20x`/`pro`/`team`/`enterprise`）映射、第三方网关与 API Key 优先级；
   - 覆盖 `get_usage`（0–100）与 `rate_limit_event`（0–1）换算、`model_scoped` 分组、匿名 `seven_day_overage_included` 丢弃、`spend`/`extra_usage`、`rate_limits_available=false`、`AuthUnavailable`；
   - 覆盖外部 `~/.claude` 会话列表、预览、导入、独立分叉接续以及系统默认模式下过滤内部 fork 副本；
   - 覆盖 `NoReSignIn` 下系统默认 `claude` 隐藏「重新登录」但仍保留「新增 Profile → Claude Code」入口的原生 UI 测试。
3. **文档与设计冻结校验**：更新 `docs/agent-model.md`，运行 `python3 scripts/verify-design-freeze.py --repository` 与 `go test ./...`。

---

## 5. 留给实施阶段的工程细化项（Builder's Calls）

- `model-sdk.mjs` 是扩展为单一脚本通过参数切换 `api` / `account` / `usageOnly` 模式，还是拆分独立子脚本。
- `claude-system` 目录下 `capabilities.json` 的缓存 TTL 与失败回退细节（建议沿用 t3code 的 5 分钟 TTL，失败/无 usage 不缓存）。
- 系统默认 `claude` 已安装旧版不兼容 `claude` CLI 时，优先回退到受管 `managedagent.Claude` 还是提示升级（建议延续现有 `adapter.go:74-85` 的 `compatible()` 检查 + 回退受管二进制）。
