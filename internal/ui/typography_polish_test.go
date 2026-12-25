package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
)

func TestReplyThemeScalesCodeAndBlockSpacingProportionally(t *testing.T) {
	p12 := app.ClientPreferences{ReplySize: 12, CodeFont: "SF Mono"}.Normalized()
	p14 := app.ClientPreferences{ReplySize: 14, CodeFont: "SF Mono"}.Normalized()
	p18 := app.ClientPreferences{ReplySize: 18, CodeFont: "SF Mono"}.Normalized()
	p20 := app.ClientPreferences{ReplySize: 20, CodeFont: "SF Mono"}.Normalized()

	th12, th14, th18, th20 := replyTheme(p12), replyTheme(p14), replyTheme(p18), replyTheme(p20)

	// Code should stay smaller than body text at 12px and scale up at 18/20px instead of locking at 12px.
	if got := th12.CodeSize * th12.FontSize; got >= 12 {
		t.Fatalf("12px reply code size = %.2f, want < 12", got)
	}
	if got := th14.CodeSize * th14.FontSize; math.Abs(float64(got-12.04)) > 0.2 {
		t.Fatalf("14px reply code size = %.2f, want ~12px", got)
	}
	if got := th18.CodeSize * th18.FontSize; got < 15 || got > 16 {
		t.Fatalf("18px reply code size = %.2f, want ~15.5px", got)
	}
	if got := th20.CodeSize * th20.FontSize; got < 16.8 || got > 17.8 {
		t.Fatalf("20px reply code size = %.2f, want ~17.2px", got)
	}

	// Paragraph spacing scales above 14px instead of staying stuck at 8px.
	if got := th18.BlockSpacing * th18.FontSize; got < 10.5 {
		t.Fatalf("18px block spacing = %.2f, want >= 10.5px", got)
	}
	if got := th20.BlockSpacing * th20.FontSize; got < 12 {
		t.Fatalf("20px block spacing = %.2f, want >= 12px", got)
	}

	// Leading stays 24/14 at 14px and smoothly tightens for larger reply sizes.
	if math.Abs(float64(th14.LineHeight-24.0/14)) > 1e-4 {
		t.Fatalf("14px line height = %.4f, want 24/14", th14.LineHeight)
	}
	if !(th20.LineHeight < th18.LineHeight && th18.LineHeight < th14.LineHeight) {
		t.Fatalf("expected smoothly tightening line height: 14=%.3f 18=%.3f 20=%.3f", th14.LineHeight, th18.LineHeight, th20.LineHeight)
	}
}

func TestSettingsConversationMessageInputHeadingHasSectionGapAbove(t *testing.T) {
	v := New(layoutModel(), nil, "")
	s := NewSettings(v)
	ui := n.NewTester(s.View, 968, 756)
	if err := ui.Click("对话"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(250 * time.Millisecond)

	prevRow, ok := ui.Find("自动展开最新工具调用")
	if !ok {
		t.Fatalf("missing previous group row; texts=%v", ui.Texts())
	}
	heading, ok := ui.Find("消息输入")
	if !ok {
		t.Fatalf("missing 消息输入 heading; texts=%v", ui.Texts())
	}
	nextRow, ok := ui.Find("输入预测")
	if !ok {
		t.Fatalf("missing 输入预测 row; texts=%v", ui.Texts())
	}

	above := heading.Y - (prevRow.Y + prevRow.H)
	below := nextRow.Y - (heading.Y + heading.H)
	if above < 20 {
		t.Fatalf("消息输入 heading lacks section spacing above it: above=%.1f (prev=%+v heading=%+v)", above, prevRow, heading)
	}
	if above <= below {
		t.Fatalf("heading proximity inverted: above=%.1f below=%.1f", above, below)
	}
}

func TestMarkdownHeadingLineHeightAndProseMaxWidth(t *testing.T) {
	h1Text := "Worker 升级链路改造与闲置运行环境自动回收实施方案与验证边界说明"
	paraText := strings.Repeat("这是一段用于验证文档预览舒适栏宽与宽表格分栏表现的长说明正文。", 6)
	sample := "# " + h1Text + "\n\n" +
		paraText + "\n\n" +
		"| 触发条件 | 扫描周期与闲置阈值 | 业务守卫边界与恢复核对 | 持久化回执标识 |\n" +
		"| --- | --- | --- | --- |\n" +
		"| 普通闲置会话自动回收 | 每 30 秒扫描 · 20 分钟闲置阈值 | 活动轮 / 未决输入 / 待处理审批 | idle-reclaim-receipt |\n"

	var wideH1Height, tightH1Height float32
	uTight := n.NewTester(func() {
		th := markdown.DefaultTheme(n.Current().Theme())
		th.FontSize = 14
		th.LineHeight = 24.0 / 14
		th.ProseMaxWidth = 640
		opts := markdown.Options{Theme: th, Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}}
		markdown.View(sample, &opts).Style()
	}, 860, 600)
	uTight.Frame()
	if h, ok := uTight.Find(h1Text); ok {
		tightH1Height = h.H
	}

	uLoose := n.NewTester(func() {
		th := markdown.DefaultTheme(n.Current().Theme())
		th.FontSize = 14
		th.LineHeight = 24.0 / 14
		th.ProseMaxWidth = 640
		th.Headings[0].LineHeight = 24.0 / 14
		opts := markdown.Options{Theme: th, Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}}
		markdown.View(sample, &opts).Style()
	}, 860, 600)
	uLoose.Frame()
	if h, ok := uLoose.Find(h1Text); ok {
		wideH1Height = h.H
	}

	if tightH1Height <= 0 || wideH1Height <= 0 {
		t.Fatalf("failed to measure wrapped H1 heights: tight=%.1f loose=%.1f texts=%v", tightH1Height, wideH1Height, uTight.Texts())
	}
	if tightH1Height >= wideH1Height-8 {
		t.Fatalf("expected size-tuned H1 line height to tighten wrapped H1: tight=%.1f loose=%.1f", tightH1Height, wideH1Height)
	}

	// Prose paragraph should stay capped at ProseMaxWidth (640) inside an 860px viewport.
	para, ok := uTight.Find(paraText)
	if !ok {
		t.Fatalf("missing prose paragraph; texts=%v", uTight.Texts())
	}
	if para.W > 642 {
		t.Fatalf("prose width = %.1f, want <= 640", para.W)
	}
}
