package ui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestToolTitlesBashDescriptionFirstCopiesAndShowsCommand(t *testing.T) {
	v := New(layoutModel(), nil, "")
	v.Model.Collapsed[v.commandOutputKey("bash-desc", "")] = true
	bashJSON := `{"command":"git status -sb","description":"检查当前仓库状态"}`
	item := domain.Item{
		ID:           "bash-desc",
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         bashJSON,
		Status:       "completed",
		Final:        true,
		Parts: []domain.ContentPart{
			{Kind: "text", Text: "M internal/ui/content.go"},
		},
	}
	ui := n.NewTester(func() {
		theme := applyAppearance(v.Model.Preferences.Normalized())
		// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(theme.Background)).Children(func() {
			v.item(theme, item)
		})
	}, 640, 260)
	v.Sync()
	ui.Advance(time.Second)

	if !ui.HasText("检查当前仓库状态") {
		t.Fatalf("expected Bash description in heading, got %v", ui.Texts())
	}
	if ui.HasText("Bash") || ui.HasText("已完成") {
		t.Fatalf("raw tool name or settled completed status leaked into heading: %v", ui.Texts())
	}

	if err := ui.RightClick("检查当前仓库状态"); err != nil {
		t.Fatal(err)
	}
	if err := ui.Click("复制命令"); err != nil {
		t.Fatal(err)
	}
	if got := ui.Clipboard(); got != "git status -sb" {
		t.Fatalf("clipboard = %q, want %q", got, "git status -sb")
	}

	if err := ui.Click("检查当前仓库状态"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("git status -sb") || !ui.HasText("M internal/ui/content.go") {
		t.Fatalf("expanded Bash detail should show command and output, got %v", ui.Texts())
	}
	if ui.HasText(bashJSON) {
		t.Fatalf("raw Bash JSON should not leak into expanded detail: %v", ui.Texts())
	}
}

func TestToolTitlesSilenceCompletedAndPreserveNonCompletedStatuses(t *testing.T) {
	v := New(layoutModel(), nil, "")
	exitCode := 2
	items := []domain.Item{
		{ID: "done-read", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/internal/ui/content.go","offset":10,"limit":20}`, Status: "completed", Final: true},
		{ID: "running-grep", Kind: "tool", Presentation: "search", Name: "Grep", Text: `{"pattern":"activityHeading","path":"internal/ui"}`, Status: "running", Final: false},
		{ID: "failed-cmd", Kind: "tool", Presentation: "command", Name: "go test ./...", Status: "failed", ExitCode: &exitCode, Final: true},
		{ID: "declined-mcp", Kind: "tool", Presentation: "mcp", Name: "mcp__github__list_prs", Text: `{"repo":"shioji"}`, Status: "declined", Final: true},
	}
	ui := n.NewTester(func() {
		theme := applyAppearance(v.Model.Preferences.Normalized())
		// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(6), s.Background(theme.Background)).Children(func() {
			for _, it := range items {
				n.Column().Key(it.ID).Style(s.Width(s.Fill)).Children(func() {
					v.item(theme, it)
				})
			}
		})
	}, 720, 320)
	ui.Advance(time.Second)

	if ui.HasText("已完成") {
		t.Fatalf("completed status should be silenced on individual tool rows: %v", ui.Texts())
	}
	for _, want := range []string{
		"读取 content.go · 10-29 行",
		"搜索 \"activityHeading\" · internal/ui",
		"进行中",
		"go test ./...",
		"退出码 2",
		"github · list_prs · shioji",
		"已拒绝",
	} {
		if !ui.HasText(want) {
			t.Fatalf("missing expected text %q in %v", want, ui.Texts())
		}
	}
}

func TestToolGroupDisambiguatesDuplicateFilenames(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "u1", Kind: "user", Text: "对比两个 harness 的输出", Final: true, TurnID: "t1"},
		{ID: "r1", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/internal/harness/claudecode/output.go"}`, Status: "completed", Final: true, TurnID: "t1"},
		{ID: "r2", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/internal/harness/codex/output.go"}`, Status: "completed", Final: true, TurnID: "t1"},
		{ID: "a1", Kind: "assistant", Text: "已经核对完成。", Final: true, TurnID: "t1"},
	}
	d.Turns = []domain.Turn{{ID: "t1", Status: "completed"}}
	m.Details["s"] = d

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1100, 760)
	v.Sync()
	ui.Advance(time.Second)

	// Tool group header keeps its completion receipt.
	if !ui.HasText("2 次工具调用") || !ui.HasText("已完成") {
		t.Fatalf("expected tool group header receipt, got %v", ui.Texts())
	}
	if err := ui.Click("2 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)

	if !ui.HasText("读取 claudecode/output.go") || !ui.HasText("读取 codex/output.go") {
		t.Fatalf("duplicate filenames in the same group were not disambiguated: %v", ui.Texts())
	}
}

func TestToolTitlesCodexCommandActionsRenderAndCopyCommand(t *testing.T) {
	v := New(layoutModel(), nil, "")
	v.Model.Collapsed[v.commandOutputKey("codex-read", "")] = true
	rawCmd := `sed -n "1,80p" device/registry.go`
	item := domain.Item{
		ID:           "codex-read",
		Kind:         "tool",
		Presentation: "command",
		Name:         rawCmd,
		Text:         "package device\ntype Registry struct{}",
		Status:       "completed",
		Final:        true,
		CommandActions: []domain.CommandAction{
			{Type: "read", Name: "registry.go", Path: "/fixture/shioji/device/registry.go"},
		},
	}
	ui := n.NewTester(func() {
		theme := applyAppearance(v.Model.Preferences.Normalized())
		// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(theme.Background)).Children(func() {
			v.item(theme, item)
		})
	}, 640, 260)
	v.Sync()
	ui.Advance(time.Second)

	if !ui.HasText("读取 registry.go") {
		t.Fatalf("expected Codex read commandAction heading, got %v", ui.Texts())
	}
	if err := ui.RightClick("读取 registry.go"); err != nil {
		t.Fatal(err)
	}
	if err := ui.Click("复制命令"); err != nil {
		t.Fatal(err)
	}
	if got := ui.Clipboard(); got != rawCmd {
		t.Fatalf("clipboard = %q, want %q", got, rawCmd)
	}
	if err := ui.Click("读取 registry.go"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("package device") {
		t.Fatalf("expected command output when expanded, got %v", ui.Texts())
	}
}
