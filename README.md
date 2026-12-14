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
  <img src="docs/assets/readme/macos-conversation-queue.png" alt="macOS 并排会话，左侧运行测试并保留两条待发消息，右侧独立审阅" width="100%" /><br />
  <sub>macOS · 并排会话与待发队列</sub>
</p>

---

## 核心能力

Shioji 把执行权留在所属设备。每台执行设备运行独立的 `shioji-worker`，持有 Agent 进程、工作区、会话与持久化状态；客户端只负责连接与呈现。关闭窗口、切换网络或更换设备，都不会中断正在运行的任务。

- **多设备，一套工作流**：支持直连 SSH（校验主机指纹）与内置 Tailscale，无需安装系统 Tailscale 客户端；可查看节点、连接路径与最近 RTT。
- **并行 Agent 会话**：待发队列（Queue）、运行中引导（Steer）与显式停止（Interrupt）分工明确，并支持会话分叉（Fork）与历史消息重跑（Restart）。
- **原生审阅流程**：右侧检查器集中呈现文件更改、Diff 行内评论、工作区文件、任务计划、多 Agent 编排（Team）、后台任务与内置终端；支持 `@` 文件引用、`/` Skill 与 Team Skill 菜单、MCP 与 Hooks。
- **内置远程终端**：macOS 提供多 Tab 终端、等宽字体、内联查找、工作区目录定位与自动端口转发；iOS 提供纯 Go VT100 / TrueColor 终端、中文输入法与完整按键栏。
- **明确的 Git 与权限边界**：目录解析、分支切换与 Git Worktree 创建均在所属设备校验；不隐式 stash 或覆盖未提交更改，Agent 凭据与授权仅保存在设备本地。

## 界面预览

截图中的会话、设备与任务使用演示数据。iPhone 和 iPad 画面取自模拟器。

### macOS

<p align="center">
  <img src="docs/assets/readme/macos-long-conversation.png" alt="macOS 深色长会话，显示历史轮次导航、悬停预览与回到最新按钮" width="100%" /><br />
  <sub>长会话 · 按轮次浏览历史，预览旧消息并跳回最新回复</sub>
</p>

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-team.png" alt="macOS 多 Agent 编排（Team），展示 /feature-team 委派卡片、合批汇报与右侧受管子会话列表" width="100%" />
      <p align="center"><b>多 Agent 编排（Team）</b><br /><sub>跨设备与独立 Worktree 并行委派、合批汇报与子会话检查器</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-inspector.png" alt="在会话旁查看 Go 文件的原生 Diff" width="100%" />
      <p align="center"><b>代码审阅</b><br /><sub>在对话旁查看逐行原生 Diff</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-terminal.png" alt="macOS 右侧检查器内置多 Tab 终端与局部字号缩放" width="100%" />
      <p align="center"><b>内置终端</b><br /><sub>右侧检查器内置多 Tab 终端与局部字号缩放</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-inspector-files.png" alt="macOS 右侧工作区文件浏览器与行内评论" width="100%" />
      <p align="center"><b>文件浏览与行内评论</b><br /><sub>只读浏览工作区源码，选中代码行直接加入消息</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-inspector-tasks.png" alt="macOS 右侧任务计划侧栏，实时显示已完成、进行中与待处理步骤" width="100%" />
      <p align="center"><b>任务计划</b><br /><sub>按步骤实时追踪本轮计划进度</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/hero-macos-dark.png" alt="深色会话里的多问题表单" width="100%" />
      <p align="center"><b>待处理问题</b><br /><sub>在当前会话中逐项查看和回答</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-tailnet.png" alt="内置 Tailnet 的在线节点、DERP 路径和往返延迟" width="100%" />
      <p align="center"><b>内置 Tailnet</b><br /><sub>查看在线节点、连接路径和往返延迟</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/macos-appearance.png" alt="macOS 外观设置与原生 Markdown 预览" width="100%" />
      <p align="center"><b>外观设置</b><br /><sub>即时预览字体、字号和代码样式</sub></p>
    </td>
  </tr>
</table>

### iOS

<table>
  <tr>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-sessions.png" alt="iOS 会话列表" width="100%" />
      <p><b>会话总览</b><br /><sub>按状态查看工作区会话与多 Agent 标记</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-light.png" alt="iOS 浅色会话与待发队列" width="100%" />
      <p><b>会话与队列</b><br /><sub>阅读回复、展开工具调用和查看待发消息</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-dark.png" alt="iOS 深色会话中的命令审批" width="100%" />
      <p><b>命令审批</b><br /><sub>在会话中核对命令并授权</sub></p>
    </td>
  </tr>
  <tr>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-new-conversation.png" alt="iOS 新建会话，选择工作区、分支和 Git worktree" width="100%" />
      <p><b>新建会话</b><br /><sub>选择工作区、分支和 worktree</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-references.png" alt="iOS 文件和 Skill 引用选择器" width="100%" />
      <p><b>插入引用</b><br /><sub>从远程工作区选择文件或 Skill</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-diff.png" alt="iOS 原生代码 Diff，显示修改行和文件切换" width="100%" />
      <p><b>代码审阅</b><br /><sub>查看逐行 Diff，在变更文件之间切换</sub></p>
    </td>
  </tr>
  <tr>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-team.png" alt="iOS 多 Agent 编排受管子会话列表" width="100%" />
      <p><b>多 Agent 编排（Team）</b><br /><sub>查看受管子会话状态与跨设备进度</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-team-skills.png" alt="iOS Team Skills 与项目 Skill 管理列表" width="100%" />
      <p><b>Team Skills</b><br /><sub>管理内置团队剧本与项目 Skill</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-terminal.png" alt="iOS 内置纯 Go VT100 远程终端与快捷按键栏" width="100%" />
      <p><b>远程终端</b><br /><sub>纯 Go VT100 终端与完整快捷按键栏</sub></p>
    </td>
  </tr>
  <tr>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-message-search.png" alt="iOS 会话全文搜索结果" width="100%" />
      <p><b>全文搜索</b><br /><sub>按关键字查找历史消息</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-history.png" alt="iOS 历史消息定位，保留行内文件引用与图片附件" width="100%" />
      <p><b>历史定位与引用</b><br /><sub>跳转历史消息，保留行内文件与图片附件</sub></p>
    </td>
    <td width="33.3%" align="center" valign="top">
      <img src="docs/assets/readme/ios-device-detail.png" alt="iOS 远程设备详情，执行服务已连接且 Agent 就绪" width="100%" />
      <p><b>设备详情</b><br /><sub>查看连接路径、Worker 和 Agent 状态</sub></p>
    </td>
  </tr>
</table>

### iPadOS

<p align="center">
  <img src="docs/assets/readme/ipados-parallel.png" alt="iPad 横屏并排打开两个会话，左侧保留会话列表" width="100%" /><br />
  <sub>并排会话 · 左侧保留导航，两个会话各有自己的输入框</sub>
</p>

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/ipados-conversation.png" alt="iPad 横屏会话列表与对话详情双栏" width="100%" />
      <p align="center"><b>双栏阅读</b><br /><sub>切换会话时保留侧栏</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/ipados-changes.png" alt="iPad 横屏对话右侧的更改检查器" width="100%" />
      <p align="center"><b>更改检查器</b><br /><sub>在对话旁检查文件变更</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/ipados-team.png" alt="iPad 横屏对话与右侧多 Agent 编排子会话检查器" width="100%" />
      <p align="center"><b>多 Agent 编排（Team）</b><br /><sub>在双栏对话旁查看受管子会话进度</sub></p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/readme/ipados-files.png" alt="iPad 横屏只读工作区文件浏览与行内评论" width="100%" />
      <p align="center"><b>文件浏览与行内评论</b><br /><sub>在对话旁阅读工作区源码并添加行内评论</sub></p>
    </td>
  </tr>
</table>

## 支持的 Agent

Shioji 动态探测所属设备上已安装的 Agent 版本与能力，不强绑定单一 CLI 版本，也不会静默安装或覆盖第三方工具。

| Agent / Profile | 接入方式 | 说明 |
| :--- | :--- | :--- |
| **Codex** | `codex` app-server | 使用执行设备上的默认账号，或为其他账号创建独立 Profile |
| **Claude Code** | 官方 Claude Agent SDK + `claude` CLI | 使用执行设备上已登录的订阅账号，或单独授权订阅 Profile。支持查看订阅额度与导入会话 |
| **Antigravity** | `agy` CLI | 使用执行设备上已授权的账号，也支持独立账号 Profile |
| **DeepSeek** | Responses API，经 `codex` app-server | 使用内置 DeepSeek 端点，提供 API Key 即可配置 |
| **自定义 Responses API** | `codex` app-server | 配置兼容 Responses API 的端点、模型 ID 和 API Key |
| **自定义 Anthropic API** | 官方 Claude Agent SDK + `claude` CLI | 配置兼容 Anthropic Messages API 的端点、模型 ID 和 API Key |

自定义 API 端点可位于公网、局域网或执行设备本机。

## 安装

从 [GitHub Releases](https://github.com/senshinya/shioji/releases/latest) 下载已签名并公证的 Apple Silicon macOS 安装包（`.dmg`）。安装后可通过「Shioji → 检查更新」或「设置 → 关于」更新。

### 首次使用

1. 打开 Shioji，按引导完成 **设备 → Agent → 工作区** 初始化。
2. 在目标执行设备上准备至少一个受支持的 Agent，或添加自定义 API Profile；需要登录时可在设备页发起授权。
3. 在首页输入任务并发送。日常按 `Cmd+N` 返回首页新建会话。

> 桌面客户端和本机执行需要 Apple Silicon macOS。iPhone、iPad 和 Android 设备作为控制端。

### 连接 Linux 服务器（开发版）

在 Mac 的「设备 → 添加设备」中选择 SSH，填写普通用户的 `用户名@主机` 或 SSH 别名，核对主机指纹并授权。也可以通过内嵌 Tailnet 连接已有 SSH 服务。首次连接自动识别 x86_64 或 arm64，上传并启动随 Mac 应用提供的签名 worker。随后在设备页配置 Agent，选择服务器上的目录创建工作区。无需手机配对。

- Linux 端需要可执行的本地用户目录、OpenSSH、GNU coreutils 和 `flock`。使用 Git 功能时需要 Git。按需启动无需 root。退出登录后是否能继续运行取决于服务器会话策略。
- 需要开机运行时，在设备详情开启「开机后保持运行」。该选项依赖 systemd 用户服务及已启用的 lingering。Shioji 不会更改账号的 lingering 或系统 SSH 设置。
- 移动端首装和更新依赖与客户端版本匹配的签名 Release 文件。当前开发包尚未发布。实现与实测范围见 [Linux 执行设备](docs/linux-execution-devices.md)。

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
