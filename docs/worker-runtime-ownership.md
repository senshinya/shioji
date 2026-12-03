# 执行服务的 Runtime 归属

macOS 文件隐私权限以实际负责进程的应用身份核验。SSH、`setsid` 和后台脱离仅处理连接与进程生命周期，不改变 worker 的 TCC 权限归属。

## 宿主与启动

当设备已安装同签名团队的新版 `Shioji.app`（`dev.shioji.app`）时，执行服务（`dev.shioji.app.execution.plist`）与 Tailnet 网络服务（`dev.shioji.app.network.plist`）均由 `Shioji.app` 主二进制 `Contents/MacOS/shioji` 统一承载，避免同 Bundle 内多二进制或嵌套 `.app` 破坏 macOS 本地网络权限（`nehelper` UUID 缓存）和完全磁盘访问权限：

- 用户只需在系统设置中为 **Shioji** 授予一次完全磁盘访问权限与本地网络权限；桌面应用、后台执行服务（含远程热更新到 `updates/<buildId>/shioji-worker` 的版本）与 Tailnet 网络服务共用同一 `dev.shioji.app` 身份与单一主可执行文件 Mach-O UUID。
- `Shioji.app/Contents/MacOS/shioji --background-service [--plist <plist>] --action <status|register|unregister>` 负责 `SMAppService` 注册管理，并在首次注册或 `RuntimeHostRegistrationRefresh` 升级接管期间自动注销旧版独立 `Shioji Runtime.app` 注册，避免双代理并存。
- 旧 `dev.shioji.app.agent` 可能仍绑定 `shioji-runtime` 的签名约束。迁移新入口时使用新 label，在确认新登记启用后移除旧登记。迁移等待执行服务排空或取得空闲控制锁，并沿用原升级回执。若 macOS 要求批准新后台服务，保留旧登记并等待用户批准。
- 后台托管执行模式由 `launchd` 以 `BundleProgram = Contents/MacOS/shioji`（`--serve`，`Interactive`）直接启动，无 Dock 图标；Tailnet 网络服务以 `BundleProgram = Contents/MacOS/shioji`（`--network-serve`，`Background`）直接启动，并将节点私钥一次性迁移至 `dev.shioji.app` 专属 Keychain 条目（`Shioji.Tailnet.app`）；本机非托管按需模式在 `Shioji.app` 进程内直接启动 `shioji --serve --on-demand` 继承 `dev.shioji.app` 权限且无 Dock 图标。
- `Shioji.app` 内置的独立运行时制品以纯 tar 归档（`Contents/Resources/shioji-runtime.tar`）存放，不在 `Shioji.app` 内保留展开的嵌套 `.app`，防止 LaunchServices 扫描到额外 bundle。

未安装 `Shioji.app` 的远程无界面 Mac 以及非 `Shioji.app` 进程发起的非托管 SSH 按需启动，继续回退到独立签名的 `Shioji Runtime.app`（`dev.shioji.runtime`）：

- 执行 Runtime 制品以纯归档形式保存在设备用户的 `Runtime/Execution/<摘要>/shioji-runtime.tar`，所属 worker 的 `execution-host.json` 记录所选归档及摘要，不在 `Runtime/Execution/` 下保留展开的 `.app` 目录。制品经过摘要、签名、Bundle ID 和宿主协议核对后，才可用于接管。
- 正式独立宿主固定收敛在单一路径 `Runtime/Shioji Runtime.app`（同时承载无界面设备的执行与网络服务）。更新采用临时目录准备后 `RENAME_SWAP` 原子替换并刷新 LaunchServices（`lsregister -f`），不注销后台项目，不停止运行中的执行或网络服务，并自动清理旧版本遗留的 `Runtime/Network/<摘要>/` 与 `Runtime/Execution/<摘要>/Shioji Runtime.app`。

Runtime 选择并核验实际 worker 构建，由该构建提供 supervisor 实现；宿主自身保持为负责应用。worker 的 `runtimeHost` 声明接管能力，`runtimeHosted` 表示当前运行代次由 Runtime 启动；二者不等同于登录服务开关 `managed`。

## 升级接续

App 更新由新签名包提供新的执行服务 plist。远程只升级 worker 时，设备有可用的 Shioji.app 就沿用已安装 App 的执行入口和签名身份。v0.11.5 的旧登记已经无法启动时，更新该 Mac 的 App 才能提供新的登记。没有 App 的设备沿用独立 Shioji Runtime.app 的签名身份、执行 label 和固定安装路径。

旧版迁移、数据库升级和现有 SSH supervisor 的普通升级共用所属设备的排空与身份核验。已有 Runtime supervisor 的普通升级继续使用原更新协议。

迁移助手等待业务守卫放行，核对 writer 与 supervisor 的实际进程、排空回执以及原有锁。源进程退出后，在持有控制锁期间持久化 `installing` 回执，再启动 Runtime，最后释放控制锁并退出。助手不成为新的常驻 supervisor，不提前接纳新任务。

Runtime 获取同一控制锁，按回执核对设备、数据库版本与候选构建；候选以暂停状态启动并通过就绪核对后，才提交构建选择并恢复接纳。数据库迁移保留既有备份、原子替换与中断回滚语义。

重新连接只查询原升级操作，不重发未知提交。Runtime 未在启动期限内取得控制时，查询返回可见错误，底层接管回执仍可由正常重连接续。状态查询本身不启动进程或重放输入。

旧宿主缺少当前 writer 身份查询时，仅从经过同用户核验的 worker socket 对端读取 Shioji 的启动标识，并用 worker RPC 及进程身份复核；参数和环境内容不进入日志。新宿主直接提供只读身份查询。
