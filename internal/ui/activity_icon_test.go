package ui

import (
	"fmt"
	"math"
	"os"
	"testing"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func TestActivityIconSemanticMapping(t *testing.T) {
	cases := map[string]*n.SVG{
		"command":                            transcriptCommandIcon,
		"file-read":                          transcriptFileReadIcon,
		"files":                              transcriptFileReadIcon,
		"file-edit":                          transcriptFileEditIcon,
		"search":                             transcriptSearchIcon,
		"web":                                transcriptWebIcon,
		"mcp":                                transcriptMCPIcon,
		"image":                              transcriptImageIcon,
		"wait":                               transcriptWaitIcon,
		"agents":                             transcriptAgentIcon,
		"review":                             transcriptReviewIcon,
		"reasoning":                          transcriptThinkingIcon,
		"skill":                              transcriptSkillIcon,
		"tasks":                              transcriptTasksIcon,
		"context":                            transcriptContextIcon,
		"compaction":                         transcriptCompactIcon,
		"result":                             transcriptWrenchIcon,
		"":                                   transcriptWrenchIcon,
		domain.GoalContinuationPresentation:  transcriptGoalIcon,
		domain.WorkContinuationPresentation:  transcriptAgentIcon,
		domain.AutomaticApprovalPresentation: transcriptShieldIcon,
	}
	for presentation, want := range cases {
		if got := activityIcon(presentation); got != want {
			t.Errorf("activityIcon(%q) returned unexpected icon", presentation)
		}
	}
	if activityIcon("reasoning") == transcriptQuestionIcon {
		t.Fatal("reasoning icon must use thinking brain instead of question speech bubble")
	}
	if activityIcon("result") == transcriptCommandIcon {
		t.Fatal("generic tool result must not fall back to terminal prompt")
	}
	if transcriptToolGroupIcon == transcriptCommandIcon {
		t.Fatal("tool group heading must use its dedicated box icon instead of command terminal icon")
	}
}

func measureRenderedIconOpticalDiameter(t *testing.T, icon *n.SVG, slot float32) (w, h, d float64) {
	t.Helper()
	const scale = float32(2)
	ui := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(s.Palette.Background)).Children(func() {
			n.Icon(icon).Style(s.Width(slot), s.Height(slot), s.TextColor(s.Palette.Text)).Label("icon")
		})
	}, 80, 80)
	ui.SetDark(false)
	ui.SetScale(scale)
	box, ok := ui.Find("icon")
	if !ok {
		t.Fatal("icon element missing")
	}
	im := ui.Image()
	bg := im.RGBAAt(0, 0)
	minX, minY := im.Bounds().Max.X, im.Bounds().Max.Y
	maxX, maxY := -1, -1
	for y := int(box.Y * scale); y < int((box.Y+box.H)*scale); y++ {
		for x := int(box.X * scale); x < int((box.X+box.W)*scale); x++ {
			p := im.RGBAAt(x, y)
			if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
				minX, minY = min(minX, x), min(minY, y)
				maxX, maxY = max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX < 0 || maxY < 0 {
		t.Fatal("icon rendered no visible ink")
	}
	w = float64(maxX-minX+1) / float64(scale)
	h = float64(maxY-minY+1) / float64(scale)
	return w, h, math.Sqrt(w * h)
}

func TestConversationIconsRenderUniformOpticalFootprint(t *testing.T) {
	t.Run("transcript", func(t *testing.T) {
		_, _, baseD := measureRenderedIconOpticalDiameter(t, transcriptCommandIcon, transcriptGlyphSlot)
		icons := map[string]*n.SVG{
			"tool-group": transcriptToolGroupIcon,
			"git":        gitCommandIcon,
			"file-read":  transcriptFileReadIcon,
			"file-edit":  transcriptFileEditIcon,
			"search":     transcriptSearchIcon,
			"web":        transcriptWebIcon,
			"mcp":        transcriptMCPIcon,
			"image":      transcriptImageIcon,
			"wait":       transcriptWaitIcon,
			"agents":     transcriptAgentIcon,
			"review":     transcriptReviewIcon,
			"reasoning":  transcriptThinkingIcon,
			"result":     transcriptWrenchIcon,
			"skill":      transcriptSkillIcon,
			"tasks":      transcriptTasksIcon,
			"context":    transcriptContextIcon,
			"compaction": transcriptCompactIcon,
			"shield":     transcriptShieldIcon,
			"goal":       transcriptGoalIcon,
			"check":      transcriptCheckIcon,
			"question":   transcriptQuestionIcon,
		}
		for name, icon := range icons {
			w, h, d := measureRenderedIconOpticalDiameter(t, icon, transcriptGlyphSlot)
			rel := math.Abs(d-baseD) / baseD
			if rel > 0.16 {
				t.Errorf("transcript icon %s rendered %.1f×%.1f (D=%.2f, %.1f%% vs command D=%.2f)", name, w, h, d, rel*100, baseD)
			}
		}
	})

	t.Run("footer", func(t *testing.T) {
		_, _, baseD := measureRenderedIconOpticalDiameter(t, footerCopyIcon, 14)
		for name, icon := range map[string]*n.SVG{
			"check": footerCheckIcon,
			"edit":  footerEditIcon,
			"fork":  footerForkIcon,
		} {
			w, h, d := measureRenderedIconOpticalDiameter(t, icon, 14)
			rel := math.Abs(d-baseD) / baseD
			if rel > 0.16 {
				t.Errorf("footer icon %s rendered %.1f×%.1f (D=%.2f, %.1f%% vs copy D=%.2f)", name, w, h, d, rel*100, baseD)
			}
		}
	})

	t.Run("inline-tag", func(t *testing.T) {
		_, _, baseD := measureRenderedIconOpticalDiameter(t, inlineTagFileIcon, 14)
		for name, icon := range map[string]*n.SVG{
			"skill":       inlineTagSkillIcon,
			"diffComment": inlineTagDiffCommentIcon,
			"goal":        inlineTagGoalIcon,
			"compact":     inlineTagCompactIcon,
		} {
			w, h, d := measureRenderedIconOpticalDiameter(t, icon, 14)
			rel := math.Abs(d-baseD) / baseD
			if rel > 0.16 {
				t.Errorf("inline tag icon %s rendered %.1f×%.1f (D=%.2f, %.1f%% vs file D=%.2f)", name, w, h, d, rel*100, baseD)
			}
		}
	})
}

// Retain evidence only when explicitly requested; renders all 21 transcript icons
// in one realistic list alongside Chinese/English labels at 2× Retina.
func TestTranscriptIconMatrixNativeEvidence(t *testing.T) {
	if os.Getenv("SHIOJI_SKILL_SNAPSHOTS") == "" {
		t.Skip("native capture")
	}
	type entry struct {
		name  string
		path  string
		icon  *n.SVG
		label string
	}
	entries := []entry{
		{"tool-group", conversationui.ToolGroupIconPath, transcriptToolGroupIcon, "12 次工具调用"},
		{"command", conversationui.CommandIconPath, transcriptCommandIcon, "执行命令 go test ./internal/ui"},
		{"git", conversationui.GitCommandIconPath, gitCommandIcon, "git diff --stat"},
		{"file-read", conversationui.FileReadIconPath, transcriptFileReadIcon, "读取 icons.go"},
		{"file-edit", conversationui.FileEditIconPath, transcriptFileEditIcon, "编辑 typography.go"},
		{"search", conversationui.SearchIconPath, transcriptSearchIcon, "搜索 OpticalNormalize"},
		{"web", conversationui.WebIconPath, transcriptWebIcon, "访问开发者文档"},
		{"mcp", conversationui.MCPIconPath, transcriptMCPIcon, "调用 MCP linear/issues"},
		{"image", conversationui.ImageIconPath, transcriptImageIcon, "查看截图 preview.png"},
		{"wait", conversationui.WaitIconPath, transcriptWaitIcon, "等待 Tools 15 秒"},
		{"agents", conversationui.AgentsIconPath, transcriptAgentIcon, "启动 Agent 代码审查"},
		{"review", conversationui.ReviewIconPath, transcriptReviewIcon, "代码审查 Review"},
		{"reasoning", conversationui.ThinkingIconPath, transcriptThinkingIcon, "思考光学尺寸平衡方案"},
		{"result", conversationui.ToolWrenchIconPath, transcriptWrenchIcon, "通用工具调用 Wrench"},
		{"skill", conversationui.SkillIconPath, transcriptSkillIcon, "加载技能 native-ui-audit"},
		{"tasks", conversationui.TasksIconPath, transcriptTasksIcon, "更新任务列表 Tasks"},
		{"context", conversationui.ContextIconPath, transcriptContextIcon, "注入上下文 Context"},
		{"compaction", conversationui.CompactIconPath, transcriptCompactIcon, "压缩上下文 Compact"},
		{"goal", conversationui.GoalIconPath, transcriptGoalIcon, "目标自动续跑 Goal"},
		{"shield", conversationui.ShieldIconPath, transcriptShieldIcon, "自动授权审批 Shield"},
		{"check", conversationui.CheckIconPath, transcriptCheckIcon, "上下文已压缩 Check"},
		{"question", conversationui.QuestionIconPath, transcriptQuestionIcon, "等待用户回答 Question"},
	}
	for _, e := range entries {
		mw, mh, md, ms := conversationui.OpticalMetrics(e.path, conversationui.TranscriptIconSpec)
		rw, rh, rd := measureRenderedIconOpticalDiameter(t, e.icon, transcriptGlyphSlot)
		t.Logf("%-11s math=%5.2f×%5.2f (D=%5.2f s=%.2f)  rendered=%4.1f×%4.1f (D=%5.2f)", e.name, mw, mh, md, ms, rw, rh, rd)
	}
	for _, dark := range []bool{false, true} {
		const pad, rowH = 16, 22
		ui := n.NewTester(func() {
			c := n.Current()
			th := c.Theme()
			font := n.Font{Family: th.Font, Size: transcriptCaptionSize}
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(pad), s.Background(s.Palette.Background)).Children(func() {
				for _, e := range entries {
					n.Row().Key(e.name).Style(s.Height(rowH), s.NoShrink(true), s.Gap(8), s.Align(s.Baseline)).Children(func() {
						transcriptSymbol(e.icon, e.label, font, s.Palette.TextMuted)
						n.Text(e.label).Key(e.name).Style(s.FontSize(transcriptCaptionSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					})
				}
			})
		}, 340, float32(pad*2+rowH*len(entries)))
		ui.SetDark(dark)
		ui.SetScale(2)
		saveNativeSkillImage(t, ui, fmt.Sprintf("transcript-icon-matrix-dark-%v.png", dark))
	}
}
