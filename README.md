<p align="center">
  <img src="docs/assets/readme/app-icon.png" alt="Shioji" width="88" />
</p>

<h1 align="center">Shioji · 潮路</h1>

<p align="center">
  <strong>原生、跨设备的 Coding Agent 工作台</strong><br />
  在 Mac、iPhone 与 iPad 上连接多台执行设备，管理并行 Agent 会话、代码审阅与远程终端。<br />
  使用 Go 与 MyGo 原生构建，无 WebView / Electron 依赖。
</p>

<p align="center">
  <a href="https://github.com/senshinya/shioji/releases/latest">
    <img src="https://img.shields.io/github/v/release/senshinya/shioji?style=flat-square&amp;label=release&amp;color=111113" alt="Latest release" />
  </a>
  <img src="https://img.shields.io/badge/macOS%20arm64%20%C2%B7%20iOS%20%C2%B7%20iPadOS-57606a?style=flat-square" alt="macOS arm64, iOS and iPadOS" />
  <img src="https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27.3" />
  <img src="https://img.shields.io/badge/Native%20UI-MyGo-2f363d?style=flat-square" alt="MyGo native UI" />
</p>

<p align="center">
  <a href="#核心能力">核心能力</a> ·
  <a href="#界面预览">界面预览</a> ·
  <a href="#支持的-agent">支持的 Agent</a> ·
  <a href="#安装">安装</a> ·
  <a href="#从源码构建">开发</a> ·
  <a href="#文档">文档</a>
</p>

<p align="center">
  <img src="docs/assets/readme/hero-macos-light.png" alt="Shioji macOS 主界面" width="100%" /><br />
  <sub>macOS · 并行会话、待发队列与非阻塞审批</sub>
</p>

---

## 核心能力

Shioji 把执行权留在所属设备。每台执行 Mac 运行独立的 `shioji-worker`，持有 Agent 进程、工作区、会话与持久化状态；客户端只负责连接与呈现。关闭窗口、切换网络或更换设备，都不会中断正在运行的任务。

- **多设备，一套工作流**：支持直连 SSH（校验主机指纹）与内置 Tailscale，无需安装系统 Tailscale 客户端；可查看节点、连接路径与最近 RTT。
- **并行 Agent 会话**：待发队列（Queue）、运行中引导（Steer）与显式停止（Interrupt）分工明确，并支持会话分叉（Fork）与历史消息重跑（Restart）。
- **原生审阅流程**：右侧检查器集中呈现文件更改、Diff 行内评论、任务计划、子 Agent 与后台任务；支持 `@` 文件引用、`/` Skill 菜单、MCP 与 Hooks。
- **内置远程终端**：macOS 提供多 Tab 终端、等宽字体、内联查找、工作区目录定位与自动端口转发；iOS 提供纯 Go VT100 / TrueColor 终端、中文输入法与完整按键栏。
- **明确的 Git 与权限边界**：目录解析、分支切换与 Git Worktree 创建均在所属设备校验；不隐式 stash 或覆盖未提交更改，Agent 凭据与授权仅保存在设备本地。

## 界面预览

### macOS

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-conversation-queue.png" alt="并行会话与待发送队列" width="100%" />
      <p align="center"><b>并行会话</b><br /><sub>工作区组织、状态标记、待发队列与分支切换</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-inspector.png" alt="更改检查器与 Diff 审阅" width="100%" />
      <p align="center"><b>更改检查器</b><br /><sub>Diff 行内评论、任务计划、子 Agent 与后台活动</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-tailnet.png" alt="内置 Tailscale 网络管理" width="100%" />
      <p align="center"><b>内置 Tailnet</b><br /><sub>节点、连接路径与实时 RTT 观测</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/hero-macos-dark.png" alt="深色模式与非阻塞审批" width="100%" />
      <p align="center"><b>深色外观</b><br /><sub>非阻塞审批、多问题分页与待处理跳转</sub></p>
    </td>
  </tr>
</table>

### iOS / iPadOS

原生 UIKit 导航，支持多设备连接、iPad 横屏双栏与独立检查器。

<table>
  <tr>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-sessions.png" alt="iOS 会话列表" width="100%" />
      <p><b>会话总览</b><br /><sub>工作区切换、搜索与状态分组</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-light.png" alt="iOS 浅色会话与待发队列" width="100%" />
      <p><b>原生对话 · 浅色</b><br /><sub>Markdown、工具组与待发队列</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-dark.png" alt="iOS 深色会话" width="100%" />
      <p><b>原生对话 · 深色</b><br /><sub>与 macOS 一致的排版和交互</sub></p>
    </td>
  </tr>
</table>

## 支持的 Agent

Shioji 动态探测所属设备上已安装的 Agent 版本与能力，不强绑定单一 CLI 版本，也不会静默安装或覆盖第三方工具。

| Agent / Profile | 接入方式 | 说明 |
| :--- | :--- | :--- |
| **Codex** | `codex` app-server | 支持多账号 Profile；协议基线 `0.166.0`，已实测 `0.167.0` |
| **Antigravity** | `agy` CLI | 使用设备上已安装并授权的 CLI |
| **DeepSeek** | Responses API | API Key + 设备上的 `codex` app-server |
| **Claude Code / 自定义 API** | Anthropic / Responses API | Claude Code 由官方 Claude Agent SDK 驱动，仅支持 API Profile；端点可位于公网、局域网或本机 |

## 安装

从 [GitHub Releases](https://github.com/senshinya/shioji/releases/latest) 下载已签名并公证的 Apple Silicon macOS 安装包（`.dmg`）。安装后可通过「Shioji → 检查更新」或「设置 → 关于」更新。

### 首次使用

1. 打开 Shioji，按引导完成 **设备 → Agent → 工作区** 初始化。
2. 在目标执行 Mac 上准备至少一个受支持的 Agent，或添加自定义 API Profile；需要登录时可在设备页发起授权。
3. 在首页输入任务并发送。日常按 `Cmd+N` 返回首页新建会话。

> 桌面端与执行设备要求 Apple Silicon macOS（`darwin/arm64`）。iPhone 与 iPad 作为控制端，不执行 Agent；iOS / iPadOS 客户端目前通过源码构建。

## 从源码构建

### 前置依赖

- Apple Silicon Mac（`darwin/arm64`）
- Go `1.27.3`（版本由 `go.mod` 锁定）
- Xcode（构建 Swift 权限桥与 iOS / iPadOS 客户端）

### 快速构建

```bash
# macOS 开发版：GUI、shioji-worker、shioji-runtime 与原生组件
bash packaging/build-dev.sh
open build/Shioji.app

# iOS 模拟器：自动内嵌同版 Apple Silicon worker
bash packaging/build-mobile.sh ios/simulator
```

<details>
<summary><b>调试、测试与目录结构</b></summary>

#### 双进程调试

```bash
# 终端 1：启动本机执行服务
env -u GOROOT go run ./cmd/shioji-worker

# 终端 2：启动 GUI 并连接到同一用户级 Worker
env -u GOROOT go run ./cmd/shioji --no-start-worker
```

如需隔离开发数据：

```bash
env -u GOROOT go run ./cmd/shioji-worker --state-dir /tmp/shioji-dev-worker
env -u GOROOT go run ./cmd/shioji --no-start-worker \
  --worker-state /tmp/shioji-dev-worker \
  --client-state /tmp/shioji-dev-client.json
```

#### 本地数据

- **执行服务状态**：`~/Library/Application Support/Shioji/worker/`（`0700`）
- **客户端草稿状态**：`~/Library/Application Support/Shioji/client/state.json`（`0600`）
- 关闭 GUI 不会停止 `shioji-worker`。可在设备详情页开启「登录后启动服务」注册后台服务；闲置运行环境默认 20 分钟回收，会话归档后立即释放。

#### 测试与校验

```bash
# Go 测试与竞态检测
env -u GOROOT go test ./...
env -u GOROOT go test -race ./...

# 设计基线、第三方许可与 Codex 录制夹具
python3 scripts/verify-design-freeze.py --repository
python3 scripts/generate-third-party-notices.py --check
python3 scripts/verify-codex-recordings.py

# Swift 权限桥与发布脚本
swift test --package-path native/permission-flow --scratch-path build/native/permission-flow --force-resolved-versions
python3 -m unittest discover -s scripts -p 'test_*.py'
```

录制测试使用脱敏后的真实 app-server 夹具，不产生在线模型调用，也不读取认证文件。

#### 目录结构

```text
shioji/
├── cmd/
│   ├── shioji/              # macOS 桌面端
│   ├── shioji-mobile/       # iOS / iPadOS 客户端
│   ├── shioji-worker/       # 执行设备后台服务（会话、队列、Git、PTY）
│   ├── shioji-runtime/      # macOS 后台执行与 Tailnet 服务宿主
│   └── shioji-update/       # 原生更新器
├── internal/                # 领域模型、Harness、SSH/Tailnet、Worker、SQLite 与原生 UI
├── native/                  # Swift 权限桥
├── packaging/               # macOS / iOS 构建、签名与公证
├── third_party/mygo/        # Shioji 定制版 MyGo
└── docs/                    # 设计、协议与发布文档
```

</details>

## 文档

- [更新日志](CHANGELOG.md)
- [发布与签名公证](docs/releases.md)
- [Agent 模型与适配边界](docs/agent-model.md) · [多客户端共享工作区](docs/multi-client-workspaces.md) · [内置 Tailnet](docs/tailnet-connections.md)
- [Worker 生命周期](docs/worker-runtime-ownership.md) · [输入框引用](docs/composer-references.md) · [Diff 评论](docs/diff-comments.md) · [端口转发](docs/port-forwarding.md) · [Hooks](docs/hooks.md)
- [阶段一实现边界](docs/implementation-stage-1.md)
