package conversationui

import (
	"fmt"
	"strings"
	"testing"

	"shioji/internal/domain"
)

func TestParseToolTitleAllHarnesses(t *testing.T) {
	cases := []struct {
		name           string
		item           domain.Item
		wantFull       string
		wantPrimary    string
		wantVerb       string
		wantTarget     string
		wantMeta       string
		wantCodeTarget bool
		wantInlinePath string
		wantCommand    string
		wantTooltip    string
	}{
		// Claude Code: Bash (description-first strategy opt-bash-desc)
		{
			name: "claude bash description first",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "Bash",
				Text:         `{"command":"git status -sb","description":"查看当前工作区变更"}`,
			},
			wantFull:       "查看当前工作区变更",
			wantPrimary:    "查看当前工作区变更",
			wantTarget:     "查看当前工作区变更",
			wantCodeTarget: false,
			wantCommand:    "git status -sb",
			wantTooltip:    "git status -sb",
		},
		{
			name: "claude bash multiline with description and background",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "Bash",
				Text:         `{"command":"python3 -I - <<'EOF'\nprint(1)\nEOF","description":"核对工具字段覆盖率","run_in_background":true}`,
			},
			wantFull:       "核对工具字段覆盖率 · 多行脚本 · 后台",
			wantPrimary:    "核对工具字段覆盖率",
			wantTarget:     "核对工具字段覆盖率",
			wantMeta:       "多行脚本 · 后台",
			wantCodeTarget: false,
			wantCommand:    "python3 -I - <<'EOF'\nprint(1)\nEOF",
			wantTooltip:    "python3 -I - <<'EOF'\nprint(1)\nEOF",
		},
		{
			name: "claude bash fallback to command without description",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "Bash",
				Text:         `{"command":"go test ./internal/ui -run TestToolHeader"}`,
			},
			wantFull:       "go test ./internal/ui -run TestToolHeader",
			wantPrimary:    "go test ./internal/ui -run TestToolHeader",
			wantTarget:     "go test ./internal/ui -run TestToolHeader",
			wantCodeTarget: true,
			wantCommand:    "go test ./internal/ui -run TestToolHeader",
			wantTooltip:    "go test ./internal/ui -run TestToolHeader",
		},
		{
			name: "claude bash streaming incomplete json fallback",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "Bash",
				Text:         `{"command":"go test`,
			},
			wantFull:    "执行命令",
			wantPrimary: "执行命令",
			wantVerb:    "执行命令",
		},

		// Claude Code: File tools
		{
			name: "claude read with offset and limit",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-read",
				Name:         "Read",
				Text:         `{"file_path":"/repo/internal/ui/content.go","offset":168,"limit":70}`,
			},
			wantFull:       "读取 content.go · 168-237 行",
			wantPrimary:    "读取 content.go",
			wantVerb:       "读取",
			wantTarget:     "content.go",
			wantMeta:       "168-237 行",
			wantCodeTarget: true,
			wantInlinePath: "/repo/internal/ui/content.go",
			wantTooltip:    "/repo/internal/ui/content.go",
		},
		{
			name: "claude read pdf pages",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-read",
				Name:         "Read",
				Text:         `{"file_path":"/docs/spec.pdf","pages":"1-5"}`,
			},
			wantFull:       "读取 spec.pdf · 第 1-5 页",
			wantPrimary:    "读取 spec.pdf",
			wantVerb:       "读取",
			wantTarget:     "spec.pdf",
			wantMeta:       "第 1-5 页",
			wantCodeTarget: true,
			wantInlinePath: "/docs/spec.pdf",
			wantTooltip:    "/docs/spec.pdf",
		},
		{
			name: "claude read streaming incomplete json",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-read",
				Name:         "Read",
				Text:         `{"file_path":"/repo/in`,
			},
			wantFull:    "读取文件",
			wantPrimary: "读取文件",
			wantVerb:    "读取文件",
		},
		{
			name: "claude edit",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "Edit",
				Text:         `{"file_path":"/repo/internal/ui/transcript.go","old_string":"a","new_string":"b"}`,
			},
			wantFull:       "编辑 transcript.go",
			wantPrimary:    "编辑 transcript.go",
			wantVerb:       "编辑",
			wantTarget:     "transcript.go",
			wantCodeTarget: true,
			wantInlinePath: "/repo/internal/ui/transcript.go",
			wantTooltip:    "/repo/internal/ui/transcript.go",
		},
		{
			name: "claude write",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "Write",
				Text:         `{"file_path":"/repo/internal/conversationui/tool_content_test.go","content":"package conversationui"}`,
			},
			wantFull:       "写入 tool_content_test.go",
			wantPrimary:    "写入 tool_content_test.go",
			wantVerb:       "写入",
			wantTarget:     "tool_content_test.go",
			wantCodeTarget: true,
			wantInlinePath: "/repo/internal/conversationui/tool_content_test.go",
			wantTooltip:    "/repo/internal/conversationui/tool_content_test.go",
		},
		{
			name: "claude multiedit",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "MultiEdit",
				Text:         `{"file_path":"/repo/internal/ui/content.go","edits":[{"old_string":"a","new_string":"b"},{"old_string":"c","new_string":"d"}]}`,
			},
			wantFull:       "编辑 content.go · 2 处",
			wantPrimary:    "编辑 content.go",
			wantVerb:       "编辑",
			wantTarget:     "content.go",
			wantMeta:       "2 处",
			wantCodeTarget: true,
			wantInlinePath: "/repo/internal/ui/content.go",
			wantTooltip:    "/repo/internal/ui/content.go",
		},
		{
			name: "claude notebook edit",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "NotebookEdit",
				Text:         `{"notebook_path":"/repo/analysis/bench.ipynb"}`,
			},
			wantFull:       "编辑笔记本 bench.ipynb",
			wantPrimary:    "编辑笔记本 bench.ipynb",
			wantVerb:       "编辑笔记本",
			wantTarget:     "bench.ipynb",
			wantCodeTarget: true,
			wantInlinePath: "/repo/analysis/bench.ipynb",
			wantTooltip:    "/repo/analysis/bench.ipynb",
		},

		// Claude Code: Search & Web
		{
			name: "claude glob with path",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "search",
				Name:         "Glob",
				Text:         `{"pattern":"**/*.go","path":"/Users/dev/shioji/internal/ui"}`,
			},
			wantFull:       "查找文件 **/*.go · internal/ui",
			wantPrimary:    "查找文件 **/*.go",
			wantVerb:       "查找文件",
			wantTarget:     "**/*.go",
			wantMeta:       "internal/ui",
			wantCodeTarget: true,
			wantTooltip:    "**/*.go · /Users/dev/shioji/internal/ui",
		},
		{
			name: "claude grep with path",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "search",
				Name:         "Grep",
				Text:         `{"pattern":"ToolTitle","path":"/Users/dev/shioji/internal/conversationui"}`,
			},
			wantFull:       `搜索 "ToolTitle" · internal/conversationui`,
			wantPrimary:    `搜索 "ToolTitle"`,
			wantVerb:       "搜索",
			wantTarget:     `"ToolTitle"`,
			wantMeta:       "internal/conversationui",
			wantCodeTarget: true,
			wantTooltip:    "ToolTitle · /Users/dev/shioji/internal/conversationui",
		},
		{
			name: "claude tool search",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "search",
				Name:         "ToolSearch",
				Text:         `{"query":"select:mcp__github"}`,
			},
			wantFull:       "查找工具 select:mcp__github",
			wantPrimary:    "查找工具 select:mcp__github",
			wantVerb:       "查找工具",
			wantTarget:     "select:mcp__github",
			wantCodeTarget: true,
			wantTooltip:    "select:mcp__github",
		},
		{
			name: "claude web search",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "web",
				Name:         "WebSearch",
				Text:         `{"query":"mygo richtext ellipsis"}`,
			},
			wantFull:    `搜索网页 "mygo richtext ellipsis"`,
			wantPrimary: `搜索网页 "mygo richtext ellipsis"`,
			wantVerb:    "搜索网页",
			wantTarget:  `"mygo richtext ellipsis"`,
			wantTooltip: "mygo richtext ellipsis",
		},
		{
			name: "claude web fetch",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "web",
				Name:         "WebFetch",
				Text:         `{"url":"https://www.pkg.go.dev/encoding/json"}`,
			},
			wantFull:       "读取网页 pkg.go.dev/encoding/json",
			wantPrimary:    "读取网页 pkg.go.dev/encoding/json",
			wantVerb:       "读取网页",
			wantTarget:     "pkg.go.dev/encoding/json",
			wantCodeTarget: true,
			wantTooltip:    "https://www.pkg.go.dev/encoding/json",
		},

		// Claude Code: Agents, MCP, Skill, Tasks, Plan, Question, Monitor
		{
			name: "claude agent",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "agents",
				Name:         "Agent",
				Text:         `{"description":"核对三端工具标题单测","subagent_type":"Explore","run_in_background":true}`,
			},
			wantFull:    "子代理 核对三端工具标题单测 · Explore · 后台",
			wantPrimary: "子代理 核对三端工具标题单测",
			wantVerb:    "子代理",
			wantTarget:  "核对三端工具标题单测",
			wantMeta:    "Explore · 后台",
			wantTooltip: "核对三端工具标题单测",
		},
		{
			name: "claude mcp tool",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "mcp",
				Name:         "mcp__github__list_prs",
				Text:         `{"repo":"shioji","state":"open"}`,
			},
			wantFull:       "github · list_prs · shioji",
			wantPrimary:    "github · list_prs",
			wantVerb:       "github",
			wantTarget:     "list_prs",
			wantMeta:       "shioji",
			wantCodeTarget: true,
			wantTooltip:    "github · list_prs",
		},
		{
			name: "claude internal goal mcp",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "mcp",
				Name:         "mcp__shioji_goal__report_goal",
				Text:         `{"summary":"已完成 3 个模块验证"}`,
			},
			wantFull:    "汇报目标进度 · 已完成 3 个模块验证",
			wantPrimary: "汇报目标进度",
			wantVerb:    "汇报目标进度",
			wantMeta:    "已完成 3 个模块验证",
			wantTooltip: "已完成 3 个模块验证",
		},
		{
			name: "claude skill",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "skill",
				Name:         "Skill",
				Text:         `{"skill":"ryugi","args":"check"}`,
			},
			wantFull:       "技能 ryugi · check",
			wantPrimary:    "技能 ryugi",
			wantVerb:       "技能",
			wantTarget:     "ryugi",
			wantMeta:       "check",
			wantCodeTarget: true,
			wantTooltip:    "ryugi check",
		},
		{
			name: "claude todo write",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "tasks",
				Name:         "TodoWrite",
				Text:         `{"todos":[{"content":"A","status":"completed"},{"content":"B","status":"in_progress"},{"content":"C","status":"pending"}]}`,
			},
			wantFull:    "更新任务清单 3 项 · 进行中 1",
			wantPrimary: "更新任务清单 3 项",
			wantVerb:    "更新任务清单",
			wantTarget:  "3 项",
			wantMeta:    "进行中 1",
		},
		{
			name: "claude task create",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "tasks",
				Name:         "TaskCreate",
				Text:         `{"subject":"补齐 iOS 窄屏截断单测"}`,
			},
			wantFull:    "创建任务 补齐 iOS 窄屏截断单测",
			wantPrimary: "创建任务 补齐 iOS 窄屏截断单测",
			wantVerb:    "创建任务",
			wantTarget:  "补齐 iOS 窄屏截断单测",
			wantTooltip: "补齐 iOS 窄屏截断单测",
		},
		{
			name: "claude plan mode",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "review",
				Name:         "ExitPlanMode",
			},
			wantFull:    "提交实施计划",
			wantPrimary: "提交实施计划",
			wantVerb:    "提交实施计划",
		},
		{
			name: "claude ask user question",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "result",
				Name:         "AskUserQuestion",
				Text:         `{"questions":[{"header":"方案选型","question":"是否采用双层灰阶层次？"}]}`,
			},
			wantFull:    "向你提问 是否采用双层灰阶层次？",
			wantPrimary: "向你提问 是否采用双层灰阶层次？",
			wantVerb:    "向你提问",
			wantTarget:  "是否采用双层灰阶层次？",
			wantTooltip: "是否采用双层灰阶层次？",
		},
		{
			name: "claude monitor",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "wait",
				Name:         "Monitor",
				Text:         `{"command":"tail -f build.log","description":"监听构建日志"}`,
			},
			wantFull:    "监听 监听构建日志",
			wantPrimary: "监听 监听构建日志",
			wantVerb:    "监听",
			wantTarget:  "监听构建日志",
			wantTooltip: "tail -f build.log",
		},

		// Codex tools
		{
			name: "codex command execution",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "git diff --stat",
			},
			wantFull:       "git diff --stat",
			wantPrimary:    "git diff --stat",
			wantTarget:     "git diff --stat",
			wantCodeTarget: true,
			wantCommand:    "git diff --stat",
			wantTooltip:    "git diff --stat",
		},
		{
			name: "codex file change add",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "编辑 new_file.go",
				Files:        []domain.FileChange{{Path: "/repo/new_file.go", Kind: "add"}},
			},
			wantFull:       "新建 new_file.go",
			wantPrimary:    "新建 new_file.go",
			wantVerb:       "新建",
			wantTarget:     "new_file.go",
			wantCodeTarget: true,
			wantInlinePath: "/repo/new_file.go",
			wantTooltip:    "/repo/new_file.go",
		},
		{
			name: "codex file change move",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "编辑 old.go",
				Files:        []domain.FileChange{{Path: "/repo/old.go", Destination: "/repo/pkg/new.go", Kind: "update"}},
			},
			wantFull:       "移动 old.go · → new.go",
			wantPrimary:    "移动 old.go",
			wantVerb:       "移动",
			wantTarget:     "old.go",
			wantMeta:       "→ new.go",
			wantCodeTarget: true,
			wantInlinePath: "/repo/old.go",
			wantTooltip:    "/repo/old.go → /repo/pkg/new.go",
		},
		{
			name: "codex multi file change",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "编辑 3 个文件",
				Files: []domain.FileChange{
					{Path: "/repo/a.go", Kind: "update"},
					{Path: "/repo/b.go", Kind: "update"},
					{Path: "/repo/c.go", Kind: "add"},
				},
			},
			wantFull:    "编辑 3 个文件 · a.go 等",
			wantPrimary: "编辑 3 个文件",
			wantVerb:    "编辑",
			wantTarget:  "3 个文件",
			wantMeta:    "a.go 等",
			wantTooltip: "/repo/a.go\n/repo/b.go\n/repo/c.go",
		},
		{
			name: "codex web search",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "web",
				Name:         "搜索网页",
				Parts:        []domain.ContentPart{{Kind: "text", Text: "Go 1.24 release notes"}},
			},
			wantFull:    `搜索网页 "Go 1.24 release notes"`,
			wantPrimary: `搜索网页 "Go 1.24 release notes"`,
			wantVerb:    "搜索网页",
			wantTarget:  `"Go 1.24 release notes"`,
			wantTooltip: "Go 1.24 release notes",
		},
		{
			name: "codex web open page",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "web",
				Name:         "打开网页",
				Parts:        []domain.ContentPart{{Kind: "resource", Label: "网页", Text: "https://go.dev/doc/effective_go"}},
			},
			wantFull:       "打开网页 go.dev/doc/effective_go",
			wantPrimary:    "打开网页 go.dev/doc/effective_go",
			wantVerb:       "打开网页",
			wantTarget:     "go.dev/doc/effective_go",
			wantCodeTarget: true,
			wantTooltip:    "https://go.dev/doc/effective_go",
		},
		{
			name: "codex web find in page",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "web",
				Name:         "查找页面内容",
				Parts:        []domain.ContentPart{{Kind: "text", Label: "查找", Text: "sync.Once"}},
			},
			wantFull:       `页内查找 "sync.Once"`,
			wantPrimary:    `页内查找 "sync.Once"`,
			wantVerb:       "页内查找",
			wantTarget:     `"sync.Once"`,
			wantCodeTarget: true,
			wantTooltip:    "sync.Once",
		},
		{
			name: "codex image view",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "image",
				Name:         "查看 screenshot.png",
			},
			wantFull:       "查看图片 screenshot.png",
			wantPrimary:    "查看图片 screenshot.png",
			wantVerb:       "查看图片",
			wantTarget:     "screenshot.png",
			wantCodeTarget: true,
			wantTooltip:    "screenshot.png",
		},
		{
			name: "codex image generation",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "image",
				Name:         "生成图片",
				Parts:        []domain.ContentPart{{Kind: "text", Label: "提示词", Text: "极简深色工具栏图标设计"}},
			},
			wantFull:    "生成图片 极简深色工具栏图标设计",
			wantPrimary: "生成图片 极简深色工具栏图标设计",
			wantVerb:    "生成图片",
			wantTarget:  "极简深色工具栏图标设计",
			wantTooltip: "极简深色工具栏图标设计",
		},
		{
			name: "codex collab agent",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "agents",
				Name:         "启动代理",
				Parts:        []domain.ContentPart{{Kind: "text", Label: "任务", Text: "排查 iOS 侧边栏滚动抖动\n附带日志"}},
			},
			wantFull:    "启动代理 排查 iOS 侧边栏滚动抖动",
			wantPrimary: "启动代理 排查 iOS 侧边栏滚动抖动",
			wantVerb:    "启动代理",
			wantTarget:  "排查 iOS 侧边栏滚动抖动",
			wantTooltip: "排查 iOS 侧边栏滚动抖动\n附带日志",
		},
		{
			name: "codex sleep preserved",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "wait",
				Name:         "等待",
				Parts:        []domain.ContentPart{{Kind: "text", Label: "时长", Text: "30.0 秒"}},
			},
			wantFull:    "等待",
			wantPrimary: "等待",
			wantTarget:  "等待",
		},

		// Antigravity tools
		{
			name: "antigravity read",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "file-read",
				Name:         "Read /workspace/src/main.go",
			},
			wantFull:       "读取 main.go",
			wantPrimary:    "读取 main.go",
			wantVerb:       "读取",
			wantTarget:     "main.go",
			wantCodeTarget: true,
			wantInlinePath: "/workspace/src/main.go",
			wantTooltip:    "/workspace/src/main.go",
		},
		{
			name: "antigravity fetch",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "web",
				Name:         "Fetch https://example.com/docs/api",
			},
			wantFull:       "读取网页 example.com/docs/api",
			wantPrimary:    "读取网页 example.com/docs/api",
			wantVerb:       "读取网页",
			wantTarget:     "example.com/docs/api",
			wantCodeTarget: true,
			wantTooltip:    "https://example.com/docs/api",
		},

		// Generic custom tool & preserved system activities
		{
			name: "generic custom ascii tool",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "result",
				Name:         "deploy_preview",
			},
			wantFull:       "调用 deploy_preview",
			wantPrimary:    "调用 deploy_preview",
			wantVerb:       "调用",
			wantTarget:     "deploy_preview",
			wantCodeTarget: true,
			wantTooltip:    "deploy_preview",
		},
		{
			name: "preserved compaction system activity",
			item: domain.Item{
				Kind:         "activity",
				Presentation: "compaction",
				Name:         "上下文已压缩",
			},
			wantFull:    "上下文已压缩",
			wantPrimary: "上下文已压缩",
			wantTarget:  "上下文已压缩",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseToolTitle(tc.item)
			if got.Full() != tc.wantFull {
				t.Errorf("Full() = %q, want %q", got.Full(), tc.wantFull)
			}
			if got.Primary() != tc.wantPrimary {
				t.Errorf("Primary() = %q, want %q", got.Primary(), tc.wantPrimary)
			}
			if got.Verb != tc.wantVerb {
				t.Errorf("Verb = %q, want %q", got.Verb, tc.wantVerb)
			}
			if got.Target != tc.wantTarget {
				t.Errorf("Target = %q, want %q", got.Target, tc.wantTarget)
			}
			if got.Meta != tc.wantMeta {
				t.Errorf("Meta = %q, want %q", got.Meta, tc.wantMeta)
			}
			if got.CodeTarget != tc.wantCodeTarget {
				t.Errorf("CodeTarget = %v, want %v", got.CodeTarget, tc.wantCodeTarget)
			}
			if got.InlinePath != tc.wantInlinePath {
				t.Errorf("InlinePath = %q, want %q", got.InlinePath, tc.wantInlinePath)
			}
			if tc.wantCommand != "" && got.Command != tc.wantCommand {
				t.Errorf("Command = %q, want %q", got.Command, tc.wantCommand)
			}
			if tc.wantTooltip != "" && got.Tooltip != tc.wantTooltip {
				t.Errorf("Tooltip = %q, want %q", got.Tooltip, tc.wantTooltip)
			}
		})
	}
}

func TestParseCodexCommandActions(t *testing.T) {
	cases := []struct {
		name           string
		item           domain.Item
		wantFull       string
		wantVerb       string
		wantTarget     string
		wantMeta       string
		wantCodeTarget bool
		wantInlinePath string
		wantTooltip    string
		wantCommand    string
		wantIcon       string
	}{
		{
			name: "single read",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         `sed -n "1,80p" device/registry.go`,
				CommandActions: []domain.CommandAction{
					{Type: "read", Name: "registry.go", Path: "/fixture/shioji/device/registry.go"},
				},
			},
			wantFull:       "读取 registry.go",
			wantVerb:       "读取",
			wantTarget:     "registry.go",
			wantCodeTarget: true,
			wantInlinePath: "/fixture/shioji/device/registry.go",
			wantTooltip:    `sed -n "1,80p" device/registry.go`,
			wantCommand:    `sed -n "1,80p" device/registry.go`,
			wantIcon:       "file-read",
		},
		{
			name: "deduplicated read on same file",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "sed -n 1,20p a.go && sed -n 40,60p a.go",
				CommandActions: []domain.CommandAction{
					{Type: "read", Name: "a.go", Path: "/repo/a.go"},
					{Type: "read", Name: "a.go", Path: "/repo/a.go"},
				},
			},
			wantFull:       "读取 a.go",
			wantVerb:       "读取",
			wantTarget:     "a.go",
			wantCodeTarget: true,
			wantInlinePath: "/repo/a.go",
			wantTooltip:    "sed -n 1,20p a.go && sed -n 40,60p a.go",
			wantCommand:    "sed -n 1,20p a.go && sed -n 40,60p a.go",
			wantIcon:       "file-read",
		},
		{
			name: "multi file read",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "cat a.go && cat b.go",
				CommandActions: []domain.CommandAction{
					{Type: "read", Name: "a.go", Path: "/repo/a.go"},
					{Type: "read", Name: "b.go", Path: "/repo/b.go"},
				},
			},
			wantFull:       "读取 a.go · 等 2 个文件",
			wantVerb:       "读取",
			wantTarget:     "a.go",
			wantMeta:       "等 2 个文件",
			wantCodeTarget: true,
			wantTooltip:    "cat a.go && cat b.go",
			wantCommand:    "cat a.go && cat b.go",
			wantIcon:       "file-read",
		},
		{
			name: "search with query and path",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         `rg -n "Subscribe" device`,
				CommandActions: []domain.CommandAction{
					{Type: "search", Query: "Subscribe", Path: "device"},
				},
			},
			wantFull:       `搜索 "Subscribe" · device`,
			wantVerb:       "搜索",
			wantTarget:     `"Subscribe"`,
			wantMeta:       "device",
			wantCodeTarget: true,
			wantTooltip:    `rg -n "Subscribe" device`,
			wantCommand:    `rg -n "Subscribe" device`,
			wantIcon:       "search",
		},
		{
			name: "list files in directory",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "rg --files device",
				CommandActions: []domain.CommandAction{
					{Type: "listFiles", Path: "device"},
				},
			},
			wantFull:       "列出文件 device",
			wantVerb:       "列出文件",
			wantTarget:     "device",
			wantCodeTarget: true,
			wantTooltip:    "rg --files device",
			wantCommand:    "rg --files device",
			wantIcon:       "search",
		},
		{
			name: "list files current directory",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "ls -la",
				CommandActions: []domain.CommandAction{
					{Type: "listFiles"},
				},
			},
			wantFull:    "列出文件",
			wantVerb:    "列出文件",
			wantTooltip: "ls -la",
			wantCommand: "ls -la",
			wantIcon:    "search",
		},
		{
			name: "mixed action kinds fall back to raw command",
			item: domain.Item{
				Kind:         "tool",
				Presentation: "command",
				Name:         "cat a.go | rg foo",
				CommandActions: []domain.CommandAction{
					{Type: "read", Name: "a.go", Path: "/repo/a.go"},
					{Type: "search", Query: "foo"},
				},
			},
			wantFull:       "cat a.go | rg foo",
			wantTarget:     "cat a.go | rg foo",
			wantCodeTarget: true,
			wantTooltip:    "cat a.go | rg foo",
			wantCommand:    "cat a.go | rg foo",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseToolTitle(tc.item)
			if got.Full() != tc.wantFull {
				t.Errorf("Full() = %q, want %q", got.Full(), tc.wantFull)
			}
			if got.Verb != tc.wantVerb {
				t.Errorf("Verb = %q, want %q", got.Verb, tc.wantVerb)
			}
			if got.Target != tc.wantTarget {
				t.Errorf("Target = %q, want %q", got.Target, tc.wantTarget)
			}
			if got.Meta != tc.wantMeta {
				t.Errorf("Meta = %q, want %q", got.Meta, tc.wantMeta)
			}
			if got.CodeTarget != tc.wantCodeTarget {
				t.Errorf("CodeTarget = %v, want %v", got.CodeTarget, tc.wantCodeTarget)
			}
			if got.InlinePath != tc.wantInlinePath {
				t.Errorf("InlinePath = %q, want %q", got.InlinePath, tc.wantInlinePath)
			}
			if got.Tooltip != tc.wantTooltip {
				t.Errorf("Tooltip = %q, want %q", got.Tooltip, tc.wantTooltip)
			}
			if got.Command != tc.wantCommand {
				t.Errorf("Command = %q, want %q", got.Command, tc.wantCommand)
			}
			if got.IconPresentation != tc.wantIcon {
				t.Errorf("IconPresentation = %q, want %q", got.IconPresentation, tc.wantIcon)
			}
		})
	}

	// Verify Codex read actions participate in duplicate-filename disambiguation.
	disambiguated := DisambiguateToolTitles([]domain.Item{
		{
			ID: "c1", Kind: "tool", Presentation: "command", Name: "sed -n 1,20p internal/harness/claudecode/output.go",
			CommandActions: []domain.CommandAction{{Type: "read", Name: "output.go", Path: "/repo/internal/harness/claudecode/output.go"}},
		},
		{
			ID: "c2", Kind: "tool", Presentation: "command", Name: "sed -n 1,20p internal/harness/codex/output.go",
			CommandActions: []domain.CommandAction{{Type: "read", Name: "output.go", Path: "/repo/internal/harness/codex/output.go"}},
		},
	})
	if got := disambiguated["c1"].Full(); got != "读取 claudecode/output.go" {
		t.Fatalf("c1 = %q, want %q", got, "读取 claudecode/output.go")
	}
	if got := disambiguated["c2"].Full(); got != "读取 codex/output.go" {
		t.Fatalf("c2 = %q, want %q", got, "读取 codex/output.go")
	}
}

func TestDisambiguateToolTitles(t *testing.T) {
	items := []domain.Item{
		{
			ID:           "a",
			Kind:         "tool",
			Presentation: "file-read",
			Name:         "Read",
			Text:         `{"file_path":"/repo/internal/harness/claudecode/output.go"}`,
		},
		{
			ID:           "b",
			Kind:         "tool",
			Presentation: "file-read",
			Name:         "Read",
			Text:         `{"file_path":"/repo/internal/harness/codex/output.go"}`,
		},
		{
			ID:           "c",
			Kind:         "tool",
			Presentation: "file-read",
			Name:         "Read",
			Text:         `{"file_path":"/repo/internal/ui/content.go"}`,
		},
	}
	got := DisambiguateToolTitles(items)
	if got["a"].Full() != "读取 claudecode/output.go" {
		t.Fatalf("item a = %q, want 读取 claudecode/output.go", got["a"].Full())
	}
	if got["b"].Full() != "读取 codex/output.go" {
		t.Fatalf("item b = %q, want 读取 codex/output.go", got["b"].Full())
	}
	if got["c"].Full() != "读取 content.go" {
		t.Fatalf("item c = %q, want 读取 content.go", got["c"].Full())
	}

	// Verify multi-depth suffix disambiguation, 1-segment fallback, and duplicate reads.
	deep := []domain.Item{
		{ID: "d1", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/a/shared/handler.go"}`},
		{ID: "d2", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/b/shared/handler.go"}`},
		{ID: "d3", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/b/shared/handler.go"}`},
		{ID: "d4", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"handler.go"}`},
	}
	gotDeep := DisambiguateToolTitles(deep)
	if gotDeep["d1"].Target != "a/shared/handler.go" {
		t.Fatalf("d1 = %q, want a/shared/handler.go", gotDeep["d1"].Target)
	}
	if gotDeep["d2"].Target != "b/shared/handler.go" || gotDeep["d3"].Target != "b/shared/handler.go" {
		t.Fatalf("d2=%q d3=%q, want b/shared/handler.go", gotDeep["d2"].Target, gotDeep["d3"].Target)
	}
	if gotDeep["d4"].Target != "handler.go" {
		t.Fatalf("d4 = %q, want handler.go", gotDeep["d4"].Target)
	}
}

func TestToolCommandAndGitDetection(t *testing.T) {
	bashGit := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         `{"command":"git status -sb","description":"查看变更"}`,
	}
	if got := ToolCommand(bashGit); got != "git status -sb" {
		t.Fatalf("ToolCommand(bashGit) = %q, want git status -sb", got)
	}
	if !IsGitCommand(ToolCommand(bashGit)) {
		t.Fatal("IsGitCommand(ToolCommand(bashGit)) = false, want true")
	}

	streamingBash := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         `{"command":"git`,
	}
	if got := ToolCommand(streamingBash); got != "" {
		t.Fatalf("ToolCommand(streamingBash) = %q, want empty", got)
	}

	codexGit := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "git log -n 5",
	}
	if got := ToolCommand(codexGit); got != "git log -n 5" {
		t.Fatalf("ToolCommand(codexGit) = %q, want git log -n 5", got)
	}
}

func TestCommandOutputTextAndToolResultDeduplication(t *testing.T) {
	// Claude Code Bash with description: expanded view shows real command (not raw JSON).
	bashWithDesc := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         `{"command":"go test ./...","description":"运行全量测试"}`,
		Parts:        []domain.ContentPart{{Kind: "text", Text: "ok shioji/..."}},
	}
	if got := CommandOutputText(bashWithDesc); got != "go test ./..." {
		t.Fatalf("CommandOutputText(bashWithDesc) = %q, want %q", got, "go test ./...")
	}

	// Claude Code Bash without description (heading already shows short command) + output parts: hide redundant JSON.
	bashNoDesc := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         `{"command":"go test ./..."}`,
		Parts:        []domain.ContentPart{{Kind: "text", Text: "ok shioji/..."}},
	}
	if got := CommandOutputText(bashNoDesc); got != "" {
		t.Fatalf("CommandOutputText(bashNoDesc) = %q, want empty", got)
	}

	// Streaming incomplete JSON on Bash: never show partial JSON as stdout.
	bashStreaming := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         `{"command":"go test`,
	}
	if got := CommandOutputText(bashStreaming); got != "" {
		t.Fatalf("CommandOutputText(bashStreaming) = %q, want empty", got)
	}

	// Codex command output remains untouched.
	codexCmd := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "go test ./...",
		Text:         "ok shioji/...\n",
	}
	if got := CommandOutputText(codexCmd); got != "ok shioji/..." {
		t.Fatalf("CommandOutputText(codexCmd) = %q, want %q", got, "ok shioji/...")
	}

	// CommandOutputTextFor must match CommandOutputText for every command item
	// while reusing the already parsed ToolTitleInfo.
	for _, sample := range []domain.Item{
		bashWithDesc,
		bashNoDesc,
		bashStreaming,
		codexCmd,
		{
			Kind:         "tool",
			Presentation: "command",
			Name:         "Bash",
			Text:         `{"command":"echo line1\necho line2"}`,
			Parts:        []domain.ContentPart{{Kind: "text", Text: "line1\nline2"}},
		},
		{
			Kind:         "tool",
			Presentation: "command",
			Name:         "Bash",
			Text:         `{"command":"echo short"}`,
		},
	} {
		info := ParseToolTitle(sample)
		want := CommandOutputText(sample)
		if got := CommandOutputTextFor(sample, &info); got != want {
			t.Fatalf("CommandOutputTextFor(%q) = %q, want %q", sample.Text, got, want)
		}
	}

	// Claude Read with readable output parts hides raw JSON input.
	readWithOutput := domain.Item{
		Kind:         "tool",
		Presentation: "file-read",
		Name:         "Read",
		Text:         `{"file_path":"/repo/main.go","offset":1,"limit":20}`,
		Parts:        []domain.ContentPart{{Kind: "text", Text: "package main"}},
	}
	text, parts, _ := ToolResult(readWithOutput)
	if text != "" || len(parts) != 1 {
		t.Fatalf("ToolResult(readWithOutput) = (%q, %d parts), want empty text + 1 part", text, len(parts))
	}

	// Claude Read without output parts keeps JSON so disclosure is not empty.
	readNoOutput := domain.Item{
		Kind:         "tool",
		Presentation: "file-read",
		Name:         "Read",
		Text:         `{"file_path":"/repo/main.go"}`,
	}
	text, _, _ = ToolResult(readNoOutput)
	if text == "" {
		t.Fatal("ToolResult(readNoOutput) stripped text when no parts/files exist")
	}
}

func TestParseToolTitleSelectiveJSONEdgeCases(t *testing.T) {
	// Permissive scalar conversions match map[string]any jsonString/jsonInt/jsonBool.
	readStringOffset := domain.Item{
		Kind:         "tool",
		Presentation: "file-read",
		Name:         "Read",
		Text:         `{"file_path":"/repo/a.go","offset":"10","limit":20}`,
	}
	if got := ParseToolTitle(readStringOffset); got.Full() != "读取 a.go · 10-29 行" {
		t.Fatalf("Read with string offset = %q, want 读取 a.go · 10-29 行", got.Full())
	}

	// Non-matching JSON value types for fields must not break parsing of valid objects.
	mismatchedTypes := domain.Item{
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         `{"command":["ls"],"description":null,"run_in_background":"true"}`,
	}
	if got := ParseToolTitle(mismatchedTypes); got.Verb != "执行命令" || !got.HideInput || got.Meta != "" {
		t.Fatalf("Bash with mismatched types = %+v, want Verb=执行命令 HideInput=true Meta=''", got)
	}

	// MultiEdit with large unused edit strings still counts edits accurately.
	big := strings.Repeat("x", 16*1024)
	multiEdit := domain.Item{
		Kind:         "tool",
		Presentation: "file-edit",
		Name:         "MultiEdit",
		Text:         `{"file_path":"/repo/large.go","edits":[{"old_string":"` + big + `","new_string":"` + big + `"},{"old_string":"a","new_string":"b"}]}`,
	}
	if got := ParseToolTitle(multiEdit); got.Full() != "编辑 large.go · 2 处" {
		t.Fatalf("MultiEdit large payload = %q, want 编辑 large.go · 2 处", got.Full())
	}

	// Numeric scalar fields (e.g. TaskGet taskId as number) convert cleanly.
	taskGetNum := domain.Item{
		Kind: "tool",
		Name: "TaskGet",
		Text: `{"taskId":42}`,
	}
	if got := ParseToolTitle(taskGetNum); got.Full() != "查看任务 #42" {
		t.Fatalf("TaskGet numeric id = %q, want 查看任务 #42", got.Full())
	}

	// DisambiguateToolTitlesWith delegates parsing while qualifying duplicates.
	items := []domain.Item{
		{ID: "1", Kind: "tool", Presentation: "file-edit", Name: "Edit", Text: `{"file_path":"/repo/a/view.go","old_string":"` + big + `"}`},
		{ID: "2", Kind: "tool", Presentation: "file-edit", Name: "Edit", Text: `{"file_path":"/repo/b/view.go","old_string":"` + big + `"}`},
	}
	calls := 0
	cache := map[string]ToolTitleInfo{}
	parseCached := func(item domain.Item) ToolTitleInfo {
		if info, ok := cache[item.ID]; ok {
			return info
		}
		calls++
		info := ParseToolTitle(item)
		cache[item.ID] = info
		return info
	}
	first := DisambiguateToolTitlesWith(items, parseCached)
	if calls != 2 || first["1"].Target != "a/view.go" || first["2"].Target != "b/view.go" {
		t.Fatalf("first DisambiguateToolTitlesWith calls=%d targets=(%q,%q)", calls, first["1"].Target, first["2"].Target)
	}
	second := DisambiguateToolTitlesWith(items, parseCached)
	if calls != 2 || second["1"].Target != "a/view.go" || second["2"].Target != "b/view.go" {
		t.Fatalf("second DisambiguateToolTitlesWith calls=%d targets=(%q,%q)", calls, second["1"].Target, second["2"].Target)
	}
}

func BenchmarkParseToolTitleLargeEdit(b *testing.B) {
	big := strings.Repeat("line of code for edit payload\\n", 256)
	item := domain.Item{
		ID:           "edit-1",
		Kind:         "tool",
		Presentation: "file-edit",
		Name:         "Edit",
		Text:         `{"file_path":"/repo/internal/ui/transcript.go","old_string":"` + big + `","new_string":"` + big + `"}`,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		info := ParseToolTitle(item)
		if info.Target != "transcript.go" {
			b.Fatalf("unexpected target %q", info.Target)
		}
	}
}

func TestLongGroupTitleCacheKeepsCollisionsAcrossChunks(t *testing.T) {
	items := make([]domain.Item, 1031)
	for i := range items {
		items[i] = domain.Item{ID: fmt.Sprint(i), Kind: "tool", Presentation: "command", Name: "Bash", Text: `{"command":"go test ./..."}`}
	}
	if NeedsGroupTitles(items) {
		t.Fatal("plain commands should mount lazily")
	}
	items[0].Name = "Read"
	items[0].Text = `{"file_path":"/repo/app/main.go"}`
	items[1030].Name = "Edit"
	items[1030].Text = `{"file_path":"/repo/cmd/main.go"}`
	if !NeedsGroupTitles(items) {
		t.Fatal("file actions require path resolution")
	}
	cache := NewToolTitleCache("s")
	first := cache.DisambiguateGroup("group", items)
	if first["0"].Target != "app/main.go" || first["1030"].Target != "cmd/main.go" || first["777"].Command != "go test ./..." {
		t.Fatal("lost path or command", first["0"], first["1030"], first["777"])
	}
	items[0].Text = `{"file_path":"/repo/app/build.go"}`
	second := cache.DisambiguateGroup("group", items)
	if second["0"].Target != "build.go" || second["1030"].Target != "main.go" || first["1030"].Target != "cmd/main.go" {
		t.Fatal("changed path did not remove ambiguity, or mutated previous titles")
	}
	items[1029].CommandActions = []domain.CommandAction{{Type: "read", Name: "main.go", Path: "/repo/test/main.go"}}
	items[1029].Name = "cat main.go"
	if !NeedsGroupTitles(items[1029:1030]) {
		t.Fatal("command read skipped disambiguation")
	}
	third := cache.DisambiguateGroup("group", items)
	if third["1030"].Target != "cmd/main.go" || third["1029"].Target != "test/main.go" {
		t.Fatal("new command action did not requalify titles", third["1029"], third["1030"])
	}
}
