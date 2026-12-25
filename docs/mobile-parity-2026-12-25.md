# 移动端与 Mac 功能差异核对

以 2026-12-25 的源码（基线 `27d98cec` 加本次 HTML 接入）为准。核对了 macOS 和 iOS、iPadOS、Android 共用移动客户端的界面入口、调用方法与所属 worker 操作。下表列出有代码依据的差异，未逐屏真机验收，也不代表后续版本的实现承诺。

会话中的远程 HTML 文件已接入[资源转发](remote-html-preview.md)。下表各项仅核对，未改动。

| 功能 | Mac 的行为 | 移动端现状 |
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
