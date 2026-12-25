# 移动端与 Mac 功能差异核对

## 本轮接入

在 `79af925a` 的移动端 HTML 转发基础上，iPhone、iPad、Android 手机和平板共用以下原生界面。功能可用性以所属设备的协议版本、实际 Agent 能力与操作回执为准。

| 功能 | 移动端入口与行为 | 所属 worker 要求 |
| --- | --- | --- |
| [文件打开方式](../cmd/shioji-mobile/file_links.go) | 点按会话文件链接，核对设备、文件路径和大小。可在 Shioji 中预览、通过系统应用打开或另存为。目录外文件需本次单独授权，失败重试需重新选择。系统打开普通文件时，Apple 平台使用系统分享面板，Android 发送只读打开请求。 | [HTML 资源转发](remote-html-preview.md)需要 minor 76，目录外单文件授权需要 81，二者不可叠加。 |
| [空闲时自动压缩](../cmd/shioji-mobile/context_compaction.go) | 点按输入区上方的用量或进入“会话活动 → 上下文用量”。按会话保存开关，保留立即压缩。 | minor 77。由执行设备在用量达到 85%、空闲 30 秒且有可用运行环境等条件满足后压缩。 |
| [子会话工作树](../cmd/shioji-mobile/orchestration.go) | 子 Agent → 已完成的同设备子会话 → 操作。分别确认合并到父分支或丢弃工作树。合并不自动清理，丢弃保留分支和历史。 | minor 71。worker 核验归属、活动状态和实际 Git 检出。 |
| [自定义 Profile](../cmd/shioji-mobile/agent_profiles.go) | 设备 → 远程 Agent → 自定义 Profile → 编辑 Profile。可改名称、可执行文件、适用场景和编排系统提示词。创建时也可从所属设备选择可执行文件，留空自动检测。 | minor 85。保存核对原配置和返回目录，不修改账号凭据。 |
| [团队剧本](../cmd/shioji-mobile/skills.go) | 从设备或会话活动进入，选择设备或项目范围。项目写入工作区主目录，继承和附加目录中的剧本只读。编辑页可恢复内置剧本或确认删除自建剧本所在目录。 | 新建和项目删除需要 minor 86。新建在所属设备独占创建目录，同名时拒绝覆盖。编辑和删除携带预期路径供新版 worker 核对。 |
| [多 Profile 额度](../cmd/shioji-mobile/quota.go) | 设备列表、设备详情、会话活动或输入区的额度读数 → 额度 → 管理。选择当前连接池可查询的 Profile，按设备 ID 和 Profile ID 在本地保存选择。 | minor 65。额度页在前台时按缓存有效期和失败退避刷新，也可手动刷新。离线不触发新连接，保留内存中已有读数和时间。 |

本轮未改动 Diff 评论草稿、旧版执行服务迁移和终端字体。移动端回归入口见 [mobile_parity_test.go](../cmd/shioji-mobile/mobile_parity_test.go)。模拟器和协议测试不涵盖真实账号额度、系统外部应用接收文件和实际设备部署。

## 改造前的差异清单

以下记录对应 `79af925a`，用于保留最初的对照依据。

| 功能 | Mac 的行为 | 移动端改造前行为 |
| --- | --- | --- |
| 文件打开方式 | [检查文件后选择预览或默认应用](../internal/ui/file_open_choice.go)，显示设备和路径。会话目录外文件经确认只授权本次单文件读取。 | [按文件类型直接预览](../cmd/shioji-mobile/file_links.go)，没有同等的打开方式选择和单文件授权。目录外文件仍受 worker 限制。 |
| Diff 评论草稿 | [开始写评论时保留原始快照](../internal/ui/diff_comments.go)，按比较范围与文件保存未提交的评论草稿。 | [支持选区评论](../cmd/shioji-mobile/review.go)和[查看已保存评论](../cmd/shioji-mobile/diff_comment_review.go)。开始编辑时未调用 `diff.snapshot.retain`，保存前原快照仍可能被回收。 |
| 空闲时自动压缩 | [按会话开关](../internal/ui/context_compaction.go)，执行设备在上下文用量达到 85% 且空闲 30 秒、满足执行条件时压缩。 | [可手动压缩](../cmd/shioji-mobile/context_compaction.go)，缺少设置 `session.context.background` 的入口。在 Mac 已开启的任务仍由 worker 执行。 |
| 子会话工作树 | [已完成且符合条件的同设备子会话](../internal/ui/orchestration.go)可以合并分支或丢弃隔离工作树。 | [子会话操作](../cmd/shioji-mobile/orchestration.go)有停止、重试、提升独立等，缺少合并和丢弃。[工作区清理](../cmd/shioji-mobile/worktree_settings.go)已支持。 |
| 自定义 Profile | [编辑已有 Profile](../internal/ui/profile_edit.go) 的名称、可执行文件、适用场景与编排系统提示词，可在所属设备选择可执行文件。 | [可创建 Profile](../cmd/shioji-mobile/agent_profiles.go) 和[管理模型等设置](../cmd/shioji-mobile/device_pages.go)，未接入 `runtime.profile.edit` 和对应的可执行文件选择器。 |
| 团队剧本 | [新建、编辑、恢复内置默认值、删除自建剧本](../internal/ui/skill_management.go)。 | [可编辑和恢复默认](../cmd/shioji-mobile/skills.go)，缺少新建与删除入口。 |
| 多 Profile 额度 | [选择多个设备上的 Profile 并主动查询和刷新额度](../internal/ui/quota_panel.go)。 | [会话栏读取已有额度状态](../cmd/shioji-mobile/conversation_cards.go)，没有对应的选择面板和 `runtime.quota` 轮询。 |
| 旧协议执行服务迁移 | [对不支持常规更新的旧版本提供“停止旧版并升级”](../internal/ui/worker_migration.go)。 | [添加设备时发现旧协议或未完成迁移](../cmd/shioji-mobile/worker_setup.go)，提示在目标设备更新后重新检查。这与已支持的常规服务更新不同。 |
| 终端字体 | [终端字体和字号独立设置](../internal/ui/settings.go)。 | [终端字体跟随代码字体](../cmd/shioji-mobile/appearance.go)，[字号使用移动终端自己的状态](../cmd/shioji-mobile/terminal.go)，没有同等的独立设置项。 |

平台特有能力单独看待。Mac 可作为本机执行设备，可[调起桌面编辑器或 Finder](../internal/ui/open_in.go)。移动端定位为控制客户端，未把这些差异计入上表。
