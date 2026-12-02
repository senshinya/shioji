<p align="center">
  <img src="docs/assets/readme/app-icon.png" alt="Shioji App Icon" width="104" />
</p>

<h1 align="center">Shioji · 潮路</h1>

<p align="center">
  <strong>原生 macOS、iOS 与 iPadOS 多设备并行 Coding Agent 控制端</strong><br />
  用 Go 与原生 UI 打造，无 WebView / Electron 依赖。<br />
  通过直连 SSH 或内置 Tailscale，在你的 Mac、iPhone 与 iPad 上统一驾驭分布于多台设备上的 Coding Agent。
</p>

<p align="center">
  <a href="https://github.com/senshinya/shioji/releases/latest">
    <img src="https://img.shields.io/badge/Download-v0.11.2-111113?style=flat-square" alt="Download v0.11.2" />
  </a>
  <img src="https://img.shields.io/badge/macOS%20arm64%20%C2%B7%20iOS%20%C2%B7%20iPadOS-57606a?style=flat-square" alt="Supported Platforms" />
  <img src="https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.3" />
  <img src="https://img.shields.io/badge/Native%20UI-MyGo-2f363d?style=flat-square" alt="MyGo Native UI" />
</p>

<p align="center">
  <a href="#安装与上手">安装与上手</a> ·
  <a href="#核心能力">核心能力</a> ·
  <a href="#界面一览">界面一览</a> ·
  <a href="#支持的-agent">支持的 Agent</a> ·
  <a href="#从源码构建与开发">开发指南</a> ·
  <a href="CHANGELOG.md">更新日志</a>
</p>

<p align="center">
  <img src="docs/assets/readme/hero-macos-light.png" alt="Shioji macOS 主界面预览" width="100%" /><br />
  <sub>原生 macOS 界面 · 支持浅色 / 深色外观、并行多会话、非阻塞提问与权限审批</sub>
</p>

---

## 核心能力

Shioji 将执行权留在目标设备上——每台执行 Mac 运行独立的后台服务 `shioji-worker`，窗口关闭、网络切换或更换终端都不会打断正在运行的 Agent，多个客户端始终共享同一份权威工作区与会话历史。

- **多设备无缝协作**：支持直连 SSH（严格校验主机指纹）与内置 Tailscale 节点，无需安装系统版 Tailscale 客户端即可发现局域网与 Tailnet 节点并实时观测往返延迟与连接路径。
- **真正并行的会话流**：不限当前聚焦窗口的多任务并行执行；清晰区分**待发队列（Queue）**、**运行中插话引导（Steer）**与**显式停止（Interrupt）**，并支持会话分叉（Fork）与原位修改历史消息重跑（Restart）。
- **结构化审阅与工具链**：单右侧可拆分检查器集成文件更改与 Diff 行内评论、任务计划、子 Agent 与后台任务；支持 `@` 远程文件引用、`/` 跨 Agent Skill 菜单、MCP、Hooks 信任审核、设备端定时任务与端口转发。
- **跨平台内置远程终端**：macOS 提供多 Tab 原生远程终端窗口（支持自定义等宽 / Nerd Font 字体与字号、内联查找、从工作区一键定位目录与自动端口转发）；iOS 内置纯 Go VT100 / TrueColor 终端，支持系统中文输入法与完整终端按键栏。
- **安全明确的 Git 与权限边界**：所有目录解析、分支切换与隔离 Git Worktree 创建均在所属设备上校验，绝不隐式 stash 或覆盖未提交更改；Agent 凭据与授权仅保存在所属设备本地。

---

## 界面一览

### macOS 桌面端

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-conversation-queue.png" alt="并行会话与待发送队列" width="100%" />
      <p align="center"><b>并行会话与待发送队列</b><br /><sub>工作区维度组织会话与状态标记；运行中可随时排队、Steer 或查看当前分支</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-inspector.png" alt="右侧更改检查器与 Diff 审阅" width="100%" />
      <p align="center"><b>统一右侧检查器与 Diff 审阅</b><br /><sub>同屏审阅文件改动、行内代码评论、结构化任务、子 Agent 与后台任务</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-tailnet.png" alt="内置 Tailscale 网络管理" width="100%" />
      <p align="center"><b>内置 Tailscale 组网</b><br /><sub>独立后台网络服务维护节点、入站转发与实时 RTT / 连接路径观测</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-device-agents.png" alt="设备级多 Agent 与多账号 Profile" width="100%" />
      <p align="center"><b>多 Agent 与多账号 Profile</b><br /><sub>按执行设备管理不同 Agent、自定义 API 端点与模型推理档位</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-appearance.png" alt="原生外观与字体设置" width="100%" />
      <p align="center"><b>原生设置与排版定制</b><br /><sub>浅色 / 深色 / 跟随系统、界面与代码字体、终端字体字号及实时 Markdown 预览</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/hero-macos-dark.png" alt="深色模式与多问题分页交互" width="100%" />
      <p align="center"><b>深色外观与非阻塞交互</b><br /><sub>审批卡片与多问题分页停靠在输入框上方，不阻塞普通输入，跨会话一键跳转「待我处理」</sub></p>
    </td>
  </tr>
</table>

### iOS / iPadOS 移动端

原生 UIKit 导航与 Liquid Glass 细节，支持多设备实时连接池（默认同时连接 5 台设备，可在设置中调整）、iPad 横屏双栏与独立检查器，以及内置远程终端。

<table>
  <tr>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-sessions.png" alt="iOS 会话列表" width="100%" />
      <p><b>会话总览</b><br /><sub>工作区切换、全局搜索与「待我处理 / 进行中 / 最近」吸顶分组</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-light.png" alt="iOS 浅色会话与待发队列" width="100%" />
      <p><b>原生对话（浅色）</b><br /><sub>结构化工具组、原生 Markdown、待发队列与返回手势</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-dark.png" alt="iOS 深色会话" width="100%" />
      <p><b>原生对话（深色）</b><br /><sub>对齐 macOS 排版与动效，随时随地审批或追问</sub></p>
    </td>
  </tr>
</table>

---

## 支持的 Agent

Shioji 会动态探测所属设备上已安装的 Agent 版本与能力目录，不强绑定单一 CLI 版本，也不会静默安装或覆盖你本机的第三方工具。

| Agent / Profile | 接入方式 | 特色能力 |
| :--- | :--- | :--- |
| **Codex** | 目标设备上的 `codex` app-server（基线 `0.166.0`，已通过 `0.167.0` 实测） | 多账号 Profile、Goal 模式（`/goal`）、结构化 `commandActions` 读/搜/列目录识别、实时思考摘要、账号额度监控、历史导入 |
| **Claude Code** | 官方 Claude Agent SDK（账号 / 自定义 Anthropic API Profile） | `TodoWrite` / `Task*` 任务清单投影、子 Agent 与后台任务自动续跑、多问题分页交互、`~/.claude/skills` 发现、按模型推理档位 |
| **Antigravity** | 目标设备已安装并授权的 `agy` CLI | 思考摘要、会话内切换权限模式、只读历史导入、账号额度轮询 |
| **DeepSeek & 自定义 API** | Responses API / Anthropic API 兼容端点（支持公网 / 局域网 / 本机 HTTP） | 自定义图标与模型探测、DeepSeek 余额查询、按模型配置思考档位与 Fast Mode |

---

## 安装与上手

### 下载正式版（推荐）

前往 [GitHub Releases](https://github.com/senshinya/shioji/releases/latest) 下载经过 Apple 公证的 Apple Silicon macOS 安装包（`.dmg`）。正式版支持通过菜单栏 **「Shioji → 检查更新」** 或 **「设置 → 关于」** 自动更新。

### 首次使用

1. 打开 Shioji，按引导完成 **设备 → Agent → 工作区** 初始化。
2. 确保目标执行 Mac 上已安装至少一个受支持的 Agent（或添加自定义 API Profile）；需要登录时可直接在设备页发起授权。
3. 在首页输入任务并回车发送，日常使用按 `Cmd+N` 随时回到首页新建会话。

> 硬件要求：桌面端与执行设备目前面向 **Apple Silicon macOS（`darwin/arm64`）**，移动端面向 **iOS / iPadOS**。

---

## 从源码构建与开发

### 前置依赖

- Apple Silicon Mac（`darwin/arm64`）
- Go `1.27.3`（已在 `go.mod` 中锁定，可由 Go 工具链自动拉取）
- Xcode（用于构建 Swift 权限桥与 iOS / iPadOS 客户端）

### 快速构建

```bash
# 构建 macOS 开发版应用（含 GUI、shioji-worker、shioji-runtime 及终端/图表组件）
bash packaging/build-dev.sh
open build/Shioji.app

# 构建 iOS 模拟器版本（自动内嵌同版 Apple Silicon worker 安装包）
bash packaging/build-mobile.sh ios/simulator
```

<details>
<summary><b>终端双进程调试、数据目录与测试校验命令</b></summary>

#### 终端双进程开发模式

```bash
# 终端 1：启动本机执行服务
env -u GOROOT go run ./cmd/shioji-worker

# 终端 2：启动 GUI 并连接到同一用户级 Worker
env -u GOROOT go run ./cmd/shioji --no-start-worker
```

如需与日常数据隔离，可指定独立状态路径：

```bash
env -u GOROOT go run ./cmd/shioji-worker --state-dir /tmp/shioji-dev-worker
env -u GOROOT go run ./cmd/shioji --no-start-worker \
  --worker-state /tmp/shioji-dev-worker \
  --client-state /tmp/shioji-dev-client.json
```

#### 本地数据路径与生命周期

- **执行服务状态**：`~/Library/Application Support/Shioji/worker/`（`0700`，SQLite Schema 17 / Protocol `2.66`）
- **客户端草稿状态**：`~/Library/Application Support/Shioji/client/state.json`（`0600`）
- **后台服务与优雅退出**：关闭 GUI 不会停止 `shioji-worker`；在设备详情页开启「登录后启动服务」可注册 macOS 后台服务。手动停止开发版 Worker 可向对应进程发送 `SIGTERM`，它会有序退出托管的 Harness 进程组。闲置运行环境默认 20 分钟自动回收，会话归档后立即释放对应环境。断线重连仅核对持久化回执，绝不静默重放未确认输入。

#### 测试与仓库校验

```bash
# Go 全量测试与竞态检测
env -u GOROOT go test ./...
env -u GOROOT go test -race ./...

# 设计基线冻结与第三方许可校验
python3 scripts/verify-design-freeze.py --repository
python3 scripts/generate-third-party-notices.py --check

# Codex App Server 脱敏录制夹具校验（需要 Python jsonschema）
python3 scripts/verify-codex-recordings.py

# Swift 权限桥与发布脚本单元测试
swift test --package-path native/permission-flow --scratch-path build/native/permission-flow --force-resolved-versions
python3 -m unittest discover -s scripts -p 'test_*.py'
```

> 录制测试全部使用脱敏后的真实 app-server 夹具，不产生在线模型调用，也不会读取认证文件。如需重新生成回环夹具，可使用 `scripts/record-codex.py --kind loopback --out ...`。

#### 目录概览

```text
shioji/
├── cmd/
│   ├── shioji/              # macOS 桌面端主程序
│   ├── shioji-mobile/       # iOS / iPadOS 原生客户端
│   ├── shioji-worker/       # 执行设备后台服务（会话、队列、Git、PTY）
│   ├── shioji-runtime/      # macOS 后台执行与 Tailnet 服务宿主
│   └── shioji-update/       # 原生更新器辅助进程
├── internal/                # 领域模型、Harness 适配层、SSH/Tailnet、Worker、SQLite 与原生 UI
├── native/                  # Swift 原生权限桥
├── packaging/               # macOS / iOS 构建、签名与公证脚本
├── third_party/mygo/        # Shioji 定制补丁版 MyGo 原生 UI 库
└── docs/                    # 设计文档、协议说明与发布指南
```

</details>

---

## 文档与延伸阅读

- [CHANGELOG.md](CHANGELOG.md) — 完整版本变更记录
- [发布与签名公证指南](docs/releases.md) — Developer ID 签名、公证与自动更新流程
- [Agent 模型与中立适配边界](docs/agent-model.md) · [多客户端共享工作区](docs/multi-client-workspaces.md) · [内置 Tailnet 连接](docs/tailnet-connections.md)
- [Worker 生命周期与归属](docs/worker-runtime-ownership.md) · [输入框 `@` / `/` 引用](docs/composer-references.md) · [Diff 行内评论](docs/diff-comments.md) · [端口转发](docs/port-forwarding.md) · [Hooks 管理](docs/hooks.md)
- [阶段一实现说明](docs/implementation-stage-1.md) — 实现边界与已知限制
