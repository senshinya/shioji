# Linux 远程执行设备实施方案

2026-12-14 · 已接入开发版，发布验收进行中 · 方案基线 Shioji 0.23.1（`aa30243e`）

## 开发版使用和验证记录

Mac 在「设备 → 添加设备」中通过 SSH 连接普通 Linux 账号。选择远端目录时，目录、Git、工作区和会话都由 Linux worker 处理。已有设备再次连接时会核对服务路径和设备 ID。每个控制端需要独立授权。首次部署不要求服务器安装 Go、Node、桌面环境或 Shioji。Agent 需要另外配置。

| 项目 | 当前结果 |
| --- | --- |
| Mac 独立连接 | 使用实际 Mac 开发包的 Linux 制品，在 Debian 12 x86_64 上经真实 SSH 验证首装、私有桥接、协议 2.75、创建工作区、断开重连、查询 Agent 目录、交互 PTY、升级、查询回执及冷启动。设备与工作区 ID 一致。测试调用应用所用的 Go 传输和协议代码，未点击原生窗口 |
| Linux 进程 | 在临时委派单元内实测进程身份、套接字对端 UID/PID、受管启动、拒绝错误 cgroup inode、主进程退出后的回收及并发登记。未配置资源上限 |
| Agent | 在隔离目录下载并校验固定版本 Codex，真实 app-server 完成 initialize。没有使用现有账号、访问模型或执行真实任务。测试机缺少系统 bubblewrap，CLI 报告使用内置版本。Claude Code 和 Node 已配置双架构制品，未实测登录与会话 |
| 控制端 | 已构建 Apple Silicon Mac 开发包、iOS arm64 模拟器静态库和 Android arm64 共享库。通过真实 SSH 调用了移动端共用的 RemoteWorker 暂存和查询逻辑。尚未通过手机 UI 或已发布的下载地址验收 |
| 仍待发布前验证 | Linux arm64 硬件、Ubuntu、无 systemd 环境、最后一次登出及重启、真实模型回合和审批、Tailnet 实际路由、移动端跨设备接续、升级中断与数据库回滚。Linux 暂未提供 Apple 电源管理、旧版 Mac 迁移或独立 GUI |

### 复验

`bash packaging/build-dev.sh` 会生成两个 Linux ELF 资源。开发签名密钥保存在被忽略的 `build/linux-dev-signing`，只有同一签名身份的制品才能升级该安装。正式版使用应用更新的 Ed25519 签名身份。移动端由 `packaging/build-mobile.sh` 注入 `SHIOJI_UPDATE_PUBLIC_KEY` 和版本，首次安装及手动检查更新需要对应 GitHub Release 下的 `shioji-worker-linux-amd64` 或 `shioji-worker-linux-arm64`。缺少发布配置时仍可连接已有服务。

以下测试只对已核对主机密钥、已授权的普通用户执行。需要可用的 systemd 用户管理器。它使用临时目录和临时单元，结束后清理，不登记开机运行。可选的 `SHIOJI_TEST_LINUX_UPDATE` 指向同一密钥签名的较新 Mac 包中的 worker，启用升级及冷启动检查。

```sh
SHIOJI_TEST_LINUX_HOST=your-ssh-alias \
SHIOJI_TEST_MAC_WORKER="$PWD/build/Shioji.app/Contents/MacOS/shioji-worker" \
go test -ldflags "-X shioji/internal/linuxworker.PublicKey=$(cat build/linux-dev-signing/update.pub)" \
  ./internal/transport -run '^TestLinuxSSHLive$' -count=1 -v
```

## 交付目标

**Mac 端必须能独立添加和控制 Linux 设备。** 仅使用一台 Apple Silicon Mac 和一台可通过 SSH 登录的 Linux 服务器，就能从首次部署走到日常控制和服务升级。无需手机配对、其他控制端或手动预装 Shioji。此项与移动端支持同版交付，单独验收。

用户在 Mac、iPhone、iPad、Android 手机或平板上选择「添加设备」，通过已授权的 SSH 连接一台全新的 Linux 服务器。客户端自动准备执行服务，用户选择并授权 Agent、创建工作区、发送任务。关闭发起任务的客户端后，另一台已独立授权的客户端可以接续同一会话，处理审批、检查 Git 改动并继续工作。全程无需另一台 Mac 在线。

本方案只扩展远端执行平台。Linux 桌面端、云账号中转、系统 SSH 配置修改、自动加入 Tailnet 均不在范围内。保留 Apple Silicon macOS 现有路径。以下为发布目标和验收清单，开发版实测范围以页首记录为准。

| 首发范围 | 交付条件 |
| --- | --- |
| 正式验证 | Debian 12、Ubuntu 24.04 LTS，分别覆盖 x86_64 与 aarch64。普通用户、可执行的本地用户目录、OpenSSH、Git。常驻模式验收要求 systemd 用户服务及 lingering |
| 其他环境 | 按能力探测。无 systemd 可按需使用，明确标示退出登录后可能停止。无可写 cgroup 委派依旧支持进程组回收。容器、WSL、Alpine 和共享网络家目录不进入首发兼容承诺 |
| 连接 | 直连 SSH 或控制端内嵌 tsnet 到已有可达 SSH 服务。目标端已有网络身份与 SSH 授权各自核验。无需对外增加监听端口 |
| Agent | 正式覆盖 Codex、基于 Codex 的 Responses 配置和 Claude Code。Antigravity 走现有 adapter，仅在 Linux 原生 CLI、登录与会话能力实测通过的组合开放。各架构独立报告结果 |

## 实施前的环境探针

在用户指定的局域网服务器上以现有 SSH 主机密钥和普通账号测试。报告不记录内网地址、账号、主机密钥或测试设备标识。

| 检查 | 结果与影响 |
| --- | --- |
| 环境 | Debian 12，Linux 6.1 amd64，glibc 2.36，systemd 252，ext4，Git 2.39.5。用户管理器运行中，Linger=yes。非交互 SSH 与登录 sh 均未找到 Codex、Claude、agy 或 Node，首装必须覆盖空环境 |
| 交叉构建 | 两种 Linux 架构的 domain、protocol、store 可编译。当时完整 worker 在 managedexec、supervisor、devicehealth 处失败，runtimehost 只有 Darwin 实现。Codex adapter 也依赖 managedexec |
| 隔离运行 | 临时 Go 程序使用项目 store.Open 创建工作区，关闭再打开 SQLite（schema 19），设备与工作区归属一致。pidfd_open 自身成功。经 SSH 上传后比对摘要，无系统安装 |
| 断连 | 临时 systemd 用户服务启动后断开启动连接，再经两次独立 SSH 分别运行远端探针客户端。两次 Unix socket 同 UID 校验及项目 protocol.Connect / Welcome 2.75 握手通过，服务 PID 和设备 ID 一致 |
| cgroup | 直接新建的子组有 cgroup.kill，控制器为空。在单独的临时委派单元中将宿主移入 host 子组，按可用项启用父组 subtree_control，session 子组的 cpu.max、memory.max、pids.max、cgroup.kill 可写。未设置资源上限或执行组终止 |

探针已退出，临时单元已回收，临时文件已删除。没有修改登录策略、安装 Agent、读用账号凭据或重启服务器。上述结果没有覆盖完整 worker、跨 SSH 的实际 bridge 数据流、最后一个登录会话退出、开机恢复、真实 Agent 回合或 ARM64。

## 1. 一条添加设备流程

1. 保留主机指纹确认、密钥授权及连接路由选择。登录成功后，运行小型只读 POSIX sh 探测，返回有版本的系统、架构、当前 UID、用户目录和既有安装信息。识别 Darwin arm64、Linux x86_64/amd64 和 aarch64/arm64。仅按白名单映射平台，不能将远端字符串拼进下载地址。探测失败、权限不足、已有安装损坏与明确缺失分别处理。
2. 先查同一用户的已有服务及安装记录。运行中先握手，已安装未启动则复用固定入口。只有明确缺失且用户已选择「连接并准备服务」才允许首次安装。已绑定设备的路径连接到另一身份、或原数据消失时停止并提示，不静默创建新设备。IP、SSH 别名、Tailnet 路径不能决定 DeviceID。
3. 按目标平台获取已签名的固定入口和 worker。客户端完成下载和验证，通过 SSH 标准输入传送。服务器无需访问 GitHub 或预装 Node、Go、桌面环境。进度复用「检查执行服务 → 正在传送 → 启动并核对」。下载与传输使用可取消、可重试的独立预算，不套用 SSH 登录超时。
4. 设备详情提供「开机后保持运行」选项。仅用户明确选择时登记持久服务并在需要时说明 lingering 的账号级影响。其余情况按需启动。用户选了常驻但失败时显示具体原因，可重试或明确选择按需使用。设备详情可随后调整。客户端关闭、移除连接、切换设备只释放各自连接。
5. 通过固定入口的 `--bridge` 接入私有 Unix socket。核对 DeviceID、协议、实际构建、存储版本和能力后再保存设备。安装成功、后台可用、Agent 已就绪分别显示。复用现有 Agent 配置和目录选择，未创建工作区前不创建会话。
6. Mac 与移动端共用探测、包选择、上传和握手逻辑。移动端通过 [Endpoint.Bootstrap](../internal/mobileclient/ssh.go) 和[执行服务页面](../cmd/shioji-mobile/worker_setup.go) 完成准备。手机只传送远端制品字节，不在本机执行。保留旧 Mac 的兼容流程。

### Mac 端独立添加与控制

- **添加入口**涵盖首次使用的设备步骤、设备页「添加设备」和创建工作区时的「添加设备」，各入口共用同一连接流程。直连可输入 SSH 地址或别名，也可选择已有 Tailnet 上的可达设备。确认平台前用「目标设备」描述主机指纹、账号和路径。Linux 目标不出现「在目标 Mac 上安装」或 macOS 专有授权指引。
- **独立部署**需要调整制品选择。[桌面设备控制器](../internal/app/device_controller.go) 当前将同一个 `fleet.workerBinary` 传给远端 Bootstrap 和 InspectWorker，[服务准备](../internal/app/service_preparation.go) 也以它暂存更新。改为按目标系统和架构选择制品，贯穿首次安装、再次连接、升级与恢复。Mac 只验签和传输 Linux 文件，ELF 的运行探测由目标服务器执行。禁止在 Mac 上执行 Linux 候选，或把本机 Mach-O、Runtime.app 发送给 Linux。
- **日常控制**沿用现有界面。在 Mac 设备详情中配置远端 Agent、查看服务状态、管理常驻和发起安全升级。在工作区中浏览 Linux 目录、创建和切换会话、发送与停止任务、处理审批、管理队列、使用远程终端、查看文件与 Git 差异。每项操作按工作区所属设备派发，允许本机 Mac、远端 Mac 与 Linux 同时在线并行工作。
- **退出 Mac 应用**仅关闭本端连接。重新打开后能独立找回同一 Linux 设备、工作区、进行中任务和待处理请求。移除 Mac 上保存的连接不卸载服务器服务，不删除服务器数据，也不影响已授权的其他客户端。

## 2. 安装、身份与版本

- 每个 Linux OS 用户一份服务和设备数据库。以目标账号的实际 home 为锚点，避免交互 Shell、SSH 和 systemd 环境变量不同产生两套目录。默认布局如下。

```text
~/.local/state/shioji/worker/
  shioji-worker                    固定入口，兼容 --bridge 与服务控制
  updates/<buildID>/shioji-worker  按完整制品摘要暂存的版本
  state.sqlite                     设备、工作区和会话
  worker.sock, supervisor.sock      私有业务和控制通道
~/.config/systemd/user/
  shioji-worker.service           用户显式登记后创建
```

- Linux 将固定入口与 supervisor 编入同一个可执行文件，复用已有的锁、更新记录和回执。状态目录权限为 0700。只有首次检查明确返回支持的架构和缺失标识时才上传。上传完成后核对 SHA-256，用安装锁和同目录硬链接发布。已绑定设备丢失数据库时中止连接。
- 签名声明附在 ELF 尾部，绑定 Linux worker 用途、CPU 架构、版本、构建时间、协议、schema、迁移范围、内容大小和摘要。控制端检查签名、ELF 架构及摘要，目标 supervisor 在接纳更新前再次校验。Mac 首装从应用包读取，升级可以断点续传。移动端通过 HTTPS 下载并在私有缓存中验签。保留协议 2.75，新增平台和架构字段可选，旧 Mac 继续使用原路径。

## 3. 服务常驻与进程归属

```text
Mac / iPhone / iPad / Android
    └─ 独立 SSH 连接（直连或 Tailnet）
          └─ 固定入口 --bridge → 私有 socket → 当前 worker
systemd --user 或按需启动
    └─ 固定入口 → supervisor → 单写 worker
          ├─ SQLite / Git / 文件 / PTY / 队列 / 调度
          ├─ 会话 A，代次 1 → Agent、执行器、所属工具
          └─ 会话 B，代次 3 → Agent、执行器、所属工具
```

**常驻模式**使用用户级 unit。固定入口以前台主进程运行，设置 Restart=on-failure、有限重启退避、Delegate=yes。宿主先处理正常退出，配置停止期限和最终组回收。业务停止及升级须先由 worker 准入，不能用 systemctl restart 替代。用户管理器、用户单元已启用且活跃、Linger=yes 和 worker 握手都通过才显示「开机后保持运行」。未开启 lingering 时给出原因，由用户按主机策略自行启用。注销服务不关闭可能被其他应用使用的 lingering。保留已有自定义 unit，冲突时报告。

**按需模式**优先使用临时 systemd 用户单元。没有用户管理器时，用同一入口脱离 SSH 会话，分离标准流，等待真实就绪后返回。保留单写、桥接、并发、闲置回收。无可靠常驻条件时显示「退出登录后服务可能停止」，不承诺开机恢复或离线定时执行。切换托管方式复用设备 ID、锁和接纳守卫，忙碌时保留旧进程，等待空闲再接管。

**进程归属**复用 managedexec 的启动登记及确认。Linux 使用 UID、PID、/proc 启动时间和系统启动时间、进程组及受管代次核对身份。向单个已核对进程发送信号时使用 pidfd。启动器登记前不运行 Agent。进程消失或 PID 复用不得误伤后来的进程。只对能证明属于当前代次的对象回收，不按名称、端口或全用户进程列表批量终止。

**cgroup v2** 仅操作服务已获委派的子树。受管启动器按登记票据创建独立叶组，supervisor 和 worker 留在服务单元中。用受控子进程在执行前入组并核对，避免先启动工具再迁移。分开探测创建、成员迁移、组终止和资源控制器。资源统计按实际可用项显示，默认不施加新的 CPU、内存或 PID 上限。仅需要相应控制器时才启用父组的可用项。只有核验属于目标代次的专用组才允许最终组终止，绝不包含宿主、其他会话或用户已有服务。缺少委派时用现有受管进程组，保留已接受的未登记进程覆盖边界，不额外引入会话宿主。参见 [Linux cgroup v2 规则](https://docs.kernel.org/admin-guide/cgroup-v2.html) 和 [用户 lingering](https://www.freedesktop.org/software/systemd/man/latest/loginctl.html)。

**回收**沿用 [现有规则](runtime-idle-reclamation.md)。每 30 秒扫描，空闲 20 分钟回收，已报告的原生后台任务保护至空闲 24 小时。持久化接纳归档后立即发起该代次退出，工作区归档覆盖所属会话。运行、未决输入、请求与未知执行继续保护。普通常驻 MCP 或 Node 存活不构成业务忙碌。恢复归档和重连不自动发送、续答或恢复队列。

## 4. Agent、工作区和设备体验

- 按 [设备环境探测](runtime-detection.md) 在 worker 所在用户环境发现 CLI，覆盖 Bash、Zsh、nvm、非交互 SSH 和 systemd 精简环境。已安装兼容版本优先；缺少时经用户选择安装到私有目录。按 Linux 架构固定 Codex 包、Claude CLI、Node 与 SDK 的来源、摘要、大小和入口，验签或校验可信清单。无系统 Node 也能完成全新部署。服务端下载受限时允许控制端转送同一已验证制品，模型服务连通性独立检查。
- 使用既有 [Agent 登录流程](agent-signin.md)，无桌面优先用 adapter 实际支持的设备码，浏览器回调经已有 SSH 回环转发，支持已有登录或显式配置 API。凭据只保存在所属设备，私密值、登录链接和环境内容不进诊断。校验 Linux 沙箱实际能力，缺少必需隔离时禁用对应权限模式，不能静默扩大写入权限。安装、登录、列模型、真实一轮分别验证。
- worker 保持中立协议和唯一权威。服务进程与普通 SSH 的 PATH、时区和 Git 凭据环境可能不同，验收时分别检查。目录、文件、附件、终端、分支、worktree、Hooks、计划任务和工具均在执行设备上操作。复用分支互斥、目录成员授权及多端 revision 规则。控制端不解析远端路径。按 Linux 实际大小写、权限和符号链接处理。
- 复用原生设备页、配置页、目录浏览与会话界面。显示系统、架构、服务状态、负载和已知连接路径。按实际能力隐藏 macOS 保持唤醒、完全磁盘访问和 Apple 后台项入口。清查 Mac 专用依赖，例如 APFS 依赖预热、sips 图像转换、BSD stat 及终端默认 Shell。缺少可选优化时保留基础行为，无法提供的功能明确不可用。
- 不自动安装系统 Tailscale、启用 SSH、增加节点、交换账号或继承其他客户端的连接。多个控制端独立授权后看到同一个工作区、会话与审批结果，普通草稿和阅读位置仍归客户端。

## 5. 升级、崩溃与恢复

沿用 [现有更新准入](device-service-preparation.md) 和 [单写服务机制](worker-runtime-ownership.md)，抽取跨平台共用的状态转换和回执。Linux 实现服务登记、文件切换和进程核验。现有 macOS 签名、TCC、旧版迁移路径保持独立。

| 阶段 | 行为 | 失败或断线 |
| --- | --- | --- |
| 准备 | 旧版继续服务。验证签名、架构、协议、磁盘空间、迁移范围及隔离探针 | 清理无效暂存，旧版继续运行 |
| 接纳 | 绑定设备、操作 ID、源与目标构建及策略。与派发共用原子边界，复核真实活动、待处理请求及未知输入 | 忙碌等空闲，不强停。已发出但回执丢失时按 ID 只读查询 |
| 切换 | 暂停接纳，确认旧代次退出并持有控制锁。必要时按现有 SQLite 一致性备份机制保存迁移前快照。候选以暂停状态启动 | 退出未证实则阻止替换。候选尚未接纳业务时可恢复备份和原版本 |
| 提交 | 验证设备身份、schema、实际构建和就绪情况，持久化版本选择及结果后才开放业务 | 已提交后不回滚新业务数据。宿主重启读取持久状态接续，客户端重连核对实际构建 |

宿主升级也必须验证签名和兼容性，单元始终指向稳定路径。worker 升级不重建用户服务。需要刷新固定入口时，同文件系统暂存、保留可回退入口、空闲后在控制锁下切换并核验。客户端升级不强迫远端降级。服务关闭与卸载分开，默认保留工作区、历史、附件、账号和仓库。

**断网、进程崩溃、主机重启分别验收。** 断网不影响健康任务。服务崩溃或主机重启后，以已落盘的操作、来源线程和真正可恢复的 adapter 能力核对结果。无法证明完成的轮次呈现待核对，禁止把历史存在当成任务仍在运行，禁止为恢复进度重放输入。

## 6. 代码落点与合并顺序

以下为同一交付的依赖顺序。每步保留 macOS 和移动端构建，内部探针通过不单独宣布支持。

| 顺序 | 落点 | 合并前证据 |
| --- | --- | --- |
| 1 | internal/managedexec、supervisor、worker、devicehealth、runtimehost、cmd/shioji-worker、cmd/shioji-runtime | 拆出共用 Unix 逻辑，补 Linux 身份、锁、存储遍历、进程与服务实现。两种 Linux 构建成功，真实单写、私有 IPC 和受管子进程测试通过。区分 linux && !android，避免 Android 误编入执行端 |
| 2 | internal/domain、protocol、transport、app、mobileclient、cmd/shioji-mobile | 统一平台探测、制品选择、SSH 上传、状态查询与能力协商。分离 Darwin 专属 bootstrap、后台登记、升级脚本及恢复工具。两台客户端同时首装只产生一台设备 |
| 3 | internal/harness、systemexec、worker、store | Linux Agent 工具链、PTY、Git、文件、权限、资源统计、GC 和归档。覆盖已有安装及无 Node 的全新用户环境 |
| 4 | internal/ui、cmd/shioji-mobile、现有原生平台宿主 | 四类控制端完整走通首装、配置、工作区、审批、重连和升级。核对中英文、窄窗和亮暗模式，不新增 Linux 管理页 |
| 5 | scripts/worker_release.py、签名工具、CI、release 工作流、发布文档 | 按目标计算依赖和制品复用。Linux 和 Darwin 分别验签、冒烟、留回退版本。原有 Apple 更新清单、历史签名与 App-only 发版保持兼容。所有必需制品和清单齐备后再开放入口 |

## 7. 上线验收清单

| 场景 | 必须观察到的结果 |
| --- | --- |
| Mac 独立首装与控制（发布必验） | 全程不使用移动端。从首次使用和已有 Mac 的「添加设备」分别测试干净 Linux 账号，覆盖 SSH 与已有 Tailnet 路径、amd64 与 arm64。完成部署、Agent 配置、选目录、真实任务、审批、停止、终端和 Git 检查。常驻运行时退出并重开 Mac 应用，核对同一任务与设备 ID，再从 Mac 发起空闲升级并确认历史保留 |
| Mac 混合设备并行 | 同一 Mac 同时连接本机、远端 Mac 和 Linux，各自打开同名工作区。切换及并排查看时任务独立运行。Linux 上的终端写入、分支切换与升级只改变目标服务器，本机和远端 Mac 的文件、分支、Worker 与任务均不受影响 |
| 干净服务器 | 普通用户、无预装 Agent 或 Node。分别从 Mac 和手机独立首次部署，创建工作区、登录、完成真实 Codex 和 Claude 回合。手机无需 Mac 中转 |
| 连接与授权 | 直连和 Tailnet 指向相同 DeviceID。错误主机密钥、设备身份变化、跨 UID socket、镜像摘要或签名错误均拒绝。既有其他节点、凭据与服务不变 |
| 断线接续 | Mac 发起长任务后退出客户端并断开 SSH，另一台独立授权的手机继续观察、审批、排队。反向重复。丢弃提交回执后重连不重复执行，两个客户端同时审批只生效一次 |
| 服务托管 | 在隔离测试账号验证 Linger 开关、最后会话退出、用户管理器不可用、按需转常驻、开机启动及关闭自启。另用可重启的隔离虚拟机演练掉电，不能为测试中断共享服务器 |
| 进程回收 | 同时运行两个 Session 和一个无关进程。分别验证有委派、无委派、PID 复用、旧代次迟到、归档立即回收、20 分钟空闲和 24 小时保护边界。仅指定实例退出，其余继续执行 |
| 文件与 Agent | 中文、空格、长路径、大小写、符号链接、只读目录、Git 脏树、共享分支互斥、worktree、附件、终端尺寸、MCP、配置与定时任务。确认沙箱限制和远程授权取消有效 |
| 更新与故障 | 并发上传、传输中断、磁盘不足、错误架构、忙碌升级、未决审批、旧宿主、候选崩溃、迁移失败及提交前后断电。始终单写，状态可查询，旧版或新版按提交边界恢复 |
| 发布回归 | 两个发行版 × 两种 CPU 的原生运行记录，Mac/iOS/iPadOS/Android 控制端实机接续，macOS 原有 Worker 与网络服务回归。冻结设计校验、签名核验和旧版回滚演练通过 |

每次验收按平台记录版本、构建摘要、测试条件、实际结果和失败原因。现有 Debian 测试机优先验证全新安装、跨端接续和受管回收。另备 ARM64 与可重启隔离环境。真实账号登录、主机重启、修改系统设置或操作正式工作区均须使用相应授权，普通验证不触碰这些资源。

## 实现参照

- [T3 Code SSH 安装及复用](https://github.com/pingdotgg/t3code/blob/481184804ebd95b4b40425587e1e675264f5f05d/packages/ssh/src/tunnel.ts#L495)、[断开时的归属判断](https://github.com/pingdotgg/t3code/blob/481184804ebd95b4b40425587e1e675264f5f05d/packages/ssh/src/tunnel.ts#L1192)、[后台服务核对](https://github.com/pingdotgg/t3code/blob/481184804ebd95b4b40425587e1e675264f5f05d/apps/server/src/cloud/bootService.ts#L1196)。借鉴平台选择和就绪检查，Shioji 保留独立于客户端的服务寿命。
- [Lody 自启动](https://github.com/LodyAI/Lody/blob/fcf61f0d661e4403f54e0494022e03124f81b86b/apps/cli/src/commands/daemon-autostart.ts#L117)、[会话 cgroup 与进程组选择](https://github.com/LodyAI/Lody/blob/fcf61f0d661e4403f54e0494022e03124f81b86b/apps/cli/src/session/session-sandbox.ts#L211)、[排空与切换](https://github.com/LodyAI/Lody/blob/fcf61f0d661e4403f54e0494022e03124f81b86b/apps/cli/src/commands/daemon-runner.ts#L1102)。借鉴服务和会话管理，继续使用 Shioji 已授权 SSH 与设备侧存储。
