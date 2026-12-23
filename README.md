<p align="center">
  <img src="docs/assets/readme/app-icon.png" alt="Shioji" width="88" />
</p>

<h1 align="center">Shioji · 潮路</h1>

<p align="center">
  <strong>跨设备的原生 Coding Agent 工作台</strong><br />
  执行端支持 macOS 和 Linux，控制端支持 macOS、iOS、iPadOS 和 Android。
</p>

<p align="center">
  <a href="https://github.com/senshinya/shioji/releases/latest"><strong>下载客户端</strong></a> ·
  <a href="#安装">安装与配置</a> ·
  <a href="#文档">文档</a> ·
  <a href="CHANGELOG.md">更新日志</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/macos-history-dark.png" />
    <img src="docs/assets/readme/macos-history-light.png" alt="macOS 长会话，左侧跳转条展开消息预览，正文显示缓存优化前后的延迟曲线" width="100%" />
  </picture><br />
  <sub>macOS · 长会话导航与交互式图表</sub>
</p>

---

## 核心能力

- **远程执行**　通过 SSH 直连或经内置 Tailscale 访问 Mac 和 Linux，跨设备继续同一会话。
- **并行开发**　并排查看两个会话，给子 Agent 分派任务，用 Git worktree 隔离改动。
- **代码审阅**　在对话旁查看差异、逐行评论，用内置终端运行测试。
- **会话管理**　排队发送消息，按轮次跳转，从历史回复处分叉会话。

## 支持的 Agent

| Agent | 运行时 | 认证 |
| --- | --- | --- |
| Codex | `codex app-server` | 默认账号或独立 Profile |
| Claude Code | Claude Agent SDK + `claude` CLI | 订阅账号或独立 Profile |
| Antigravity | `agy` CLI | 已授权账号或独立 Profile |
| DeepSeek | `codex app-server` + 内置端点 | API Key |
| 自定义 Responses API | `codex app-server` | API Key |
| 自定义 Anthropic Messages API | Claude Agent SDK + `claude` CLI | API Key |

自定义 API 支持多个模型，执行设备需能访问对应端点。

## 安装

| 平台 | 角色 | 安装方式 |
| --- | --- | --- |
| macOS · Apple Silicon | 控制端、执行端 | [DMG](https://github.com/senshinya/shioji/releases/latest)（已签名、公证） |
| Android 11+ · arm64-v8a | 控制端 | [APK](https://github.com/senshinya/shioji/releases/latest) |
| iOS / iPadOS | 控制端 | TestFlight 内测邀请 |
| Linux · x86_64 / ARM64 | 执行端 | [通过 SSH 部署 Worker](docs/linux-execution-devices.md) |

### 快速开始

1. 选择本机或添加远程设备。移动端连接 Mac 前，先在目标 Mac 上启动 Shioji。
2. 在执行设备上安装对应 CLI，[登录账号或配置 API Key](docs/agent-signin.md)。
3. 选择项目主目录，创建工作区。确认分支和模型后发送任务。

> 输入预测默认开启，可能额外消耗 Codex 用量。可在「设置 → 消息输入」关闭。

<details>
<summary>Linux 部署要求</summary>

在「设备 → 添加设备 → SSH」输入 `用户名@主机`，核对主机指纹并认证。客户端按架构部署并启动 `shioji-worker`。

- **按需启动**　需要 OpenSSH、GNU coreutils、`flock` 和允许执行程序的用户目录，无需 root。
- **开机自启**　另需 systemd 用户服务和 lingering。

</details>

## 工作原理

每个工作区只属于一台执行设备。设备上的 `shioji-worker` 管理 Agent 进程、会话和待发队列。客户端断开连接不会主动停止任务。

<img src="docs/assets/readme/architecture.svg" width="100%" alt="Mac 通过本地 IPC 访问本机 Worker。远程客户端通过 SSH 直连或经 Tailscale 访问 Mac 或 Linux 上的 Worker，共享工作区、会话、文件与 Git，并可打开终端。" />

多个客户端可访问同一工作区和会话。每个远程客户端都需单独通过 SSH 认证，即使已加入同一 Tailnet。

## 界面预览

### 并行开发

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <img src="docs/assets/readme/macos-team.png" alt="macOS · 在主会话旁跟踪三个子任务的进度" width="100%" /><br />
      <b>macOS · 多 Agent 协作</b>
    </td>
    <td width="50%" align="center" valign="top">
      <img src="docs/assets/readme/macos-terminal.png" alt="macOS · 在项目目录中检查 Git 状态、运行测试" width="100%" /><br />
      <b>macOS · 内置终端</b>
    </td>
  </tr>
</table>

### 代码审阅

<table>
  <tr>
    <td width="56.4%" align="center" valign="top">
      <img src="docs/assets/readme/macos-inspector.png" alt="macOS · 对照会话查看 Go 文件的逐行差异" width="100%" /><br />
      <b>macOS · Git 差异</b>
    </td>
    <td width="43.6%" align="center" valign="top">
      <img src="docs/assets/readme/ipados-files.png" alt="iPad · 在右侧检查器阅读源码，为选中的代码行添加评论" width="100%" /><br />
      <b>iPad · 文件与评论</b>
    </td>
  </tr>
</table>

### 移动端控制

<table>
  <tr>
    <td width="33.8%" align="center" valign="top">
      <img src="docs/assets/readme/ios-sessions.png" alt="iPhone · 按状态找到等待确认的任务" width="100%" /><br />
      <b>iPhone · 会话列表</b>
    </td>
    <td width="33.1%" align="center" valign="top">
      <img src="docs/assets/readme/android-approval.png" alt="Android · 核对命令和执行目录后再授权" width="100%" /><br />
      <b>Android · 命令审批</b>
    </td>
    <td width="33.1%" align="center" valign="top">
      <img src="docs/assets/readme/android-chart.png" alt="Android · 切换延迟指标，把结果追加到草稿" width="100%" /><br />
      <b>Android · 交互式回复</b>
    </td>
  </tr>
</table>

<details>
<summary>更多截图（5 张）</summary>

<table>
  <tr>
    <td width="53.6%" align="center" valign="top">
      <img src="docs/assets/readme/macos-tailnet.png" alt="macOS · 查看节点的直连或中继路径与往返延迟" width="100%" /><br />
      <b>macOS · 内置 Tailscale</b>
    </td>
    <td width="46.4%" align="center" valign="top">
      <img src="docs/assets/readme/android-tablet-changes.png" alt="Android 平板 · 在会话旁查看修改的文件和增删行数" width="100%" /><br />
      <b>Android 平板 · 改动列表</b>
    </td>
  </tr>
</table>

<table>
  <tr>
    <td width="33.55%" align="center" valign="top">
      <img src="docs/assets/readme/ios-conversation-light.png" alt="iPhone · 测试运行期间查看下一条待发消息" width="100%" /><br />
      <b>iPhone · 待发队列</b>
    </td>
    <td width="33.55%" align="center" valign="top">
      <img src="docs/assets/readme/ios-diff.png" alt="iPhone · 在变更文件之间切换，检查增删的代码" width="100%" /><br />
      <b>iPhone · 逐行审阅</b>
    </td>
    <td width="32.9%" align="center" valign="top">
      <img src="docs/assets/readme/android-team.png" alt="Android · 查看子会话进度和待审批项" width="100%" /><br />
      <b>Android · 子 Agent</b>
    </td>
  </tr>
</table>

</details>

<sub>截图使用演示数据。macOS 界面由 MyGo 离屏渲染，窗口按钮按实机截图绘制。移动端截图取自模拟器。</sub>

## 从源码构建

- **构建环境**　Apple Silicon Mac、Go 1.27.3、Xcode。原生 UI 使用仓库内的 [MyGo](third_party/mygo)。
- **Android 依赖**　JDK 17、SDK 36、NDK 28.2.13676358。详见 [Android 构建](docs/android-verification.md)。

```bash
# macOS
bash packaging/build-dev.sh
open build/Shioji.app

# iPhone 和 iPad 模拟器
bash packaging/build-mobile.sh ios/simulator

# Android 手机和平板
bash packaging/build-mobile.sh android
```

iOS 和 Android 构建共用依赖文件，需串行执行。

## 文档

- **架构**　[Agent 适配](docs/agent-model.md) · [共享工作区](docs/multi-client-workspaces.md) · [Worker 生命周期](docs/worker-runtime-ownership.md)
- **网络**　[内置 Tailnet](docs/tailnet-connections.md) · [端口转发](docs/port-forwarding.md)
- **会话**　[文件与 Skill 引用](docs/composer-references.md) · [Diff 评论](docs/diff-comments.md) · [交互式回复示例](docs/intelligent-ui-v1)
- **扩展**　[Hooks](docs/hooks.md) · [设备插件](docs/plugins.md) · [插件示例](examples/plugins/change-summary)
- **开发**　[调试、测试与目录结构](docs/development.md) · [Android 构建](docs/android-verification.md)
- **发布**　[构建、签名与公证](docs/releases.md) · [更新日志](CHANGELOG.md)
