package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func streamingIndicatorY(t *testing.T, ui *n.Tester) float32 {
	t.Helper()
	dot, ok := ui.Find("进行中状态")
	if !ok {
		t.Fatal("missing live reply indicator")
	}
	return dot.Y
}

// Text glides upward while the live status stays at the same screen position.
func TestOverflowingStreamingReplyKeepsListFollowAnimationAndSmoothVelocity(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Session.Status = "running"
	m.Snapshot.Sessions[0].Status = "running"
	d.Turns = []domain.Turn{{ID: "turn", Status: "running"}}
	d.Items = nil
	for i := 0; i < 24; i++ {
		d.Items = append(d.Items, domain.Item{
			ID:     fmt.Sprintf("history-%02d", i),
			TurnID: "prev",
			Kind:   "assistant",
			Text:   fmt.Sprintf("历史段落 %02d：保留足够高度使会话列表已处于可滚动状态。", i),
			Final:  true,
		})
	}
	d.Items = append(d.Items,
		domain.Item{ID: "anchor-user", TurnID: "turn", Kind: "user", Text: "请连续输出一段较长的中文说明。", Final: true},
		domain.Item{ID: "live-reply", TurnID: "turn", Kind: "assistant", Text: "开始输出第一段说明内容。"},
	)
	m.Details["s"] = d

	v := New(m, nil, "")
	var followClearedDuringStream bool
	streamingActive := false
	ui := n.NewTester(func() {
		v.View()
		if streamingActive {
			if list := v.lists["s"]; list != nil && list.followAnim == nil {
				followClearedDuringStream = true
			}
		}
	}, 1200, 760)
	v.Sync()
	ui.Advance(time.Second)

	list := v.lists["s"]
	if list == nil || !list.FollowingEnd() {
		t.Fatal("fixture is not following the live tail")
	}
	before, after := list.ScrollEdges()
	if before <= 0.5 && after <= 0.5 {
		t.Fatalf("fixture did not overflow viewport: before=%g after=%g", before, after)
	}

	streamingActive = true
	pinned := streamingIndicatorY(t, ui)
	prevBefore, _ := list.ScrollEdges()
	var maxStep float32
	var movingFrames int
	var stalledMidStream bool

	// Stream 10 paragraphs spaced by ~200ms (12 frames at 60fps). With a 360ms
	// critically damped spring on the live reply height, scroll offset
	// advances smoothly without jumping a full paragraph in one frame or
	// braking to a dead stop between consecutive chunks.
	for chunk := 1; chunk <= 10; chunk++ {
		d = v.Model.Details["s"]
		d.Items[len(d.Items)-1].Text += fmt.Sprintf("\n\n第 %02d 段流式输出内容：持续追加大段文字用于验证阻尼弹簧在连续换行间的速度连续性与无锯齿滚动表现。", chunk)
		v.Model.Details["s"] = d
		v.Sync()
		ui.Frame()

		chunkMoving := 0
		for frame := 0; frame < 12; frame++ {
			if y := streamingIndicatorY(t, ui); y < pinned-1 || y > pinned+1 {
				t.Fatalf("chunk %d frame %d: live indicator moved from %.1f to %.1f", chunk, frame, pinned, y)
			}
			ui.Advance(time.Second / 60)
			curBefore, _ := list.ScrollEdges()
			step := curBefore - prevBefore
			if step < -0.5 {
				t.Fatalf("scroll offset moved backward during follow at chunk %d frame %d: %g -> %g", chunk, frame, prevBefore, curBefore)
			}
			if step > maxStep {
				maxStep = step
			}
			if step > 0.05 {
				movingFrames++
				chunkMoving++
			}
			prevBefore = curBefore
		}
		if chunk >= 3 && chunkMoving < 6 {
			stalledMidStream = true
		}
	}

	streamingActive = false
	if followClearedDuringStream {
		t.Fatal("streaming prose cleared ListState.FollowAnimation while overflowing")
	}
	if stalledMidStream {
		t.Fatal("streaming scroll stalled between consecutive paragraph chunks")
	}
	if movingFrames < 60 {
		t.Fatalf("expected continuous smooth motion across streaming chunks, only moved on %d/120 frames", movingFrames)
	}
	if maxStep > 16 {
		t.Fatalf("streaming scroll jumped instead of gliding smoothly: maxStep=%g DIP/frame", maxStep)
	}

	// Mark final and allow the spring tail to settle completely.
	d = v.Model.Details["s"]
	d.Items[len(d.Items)-1].Text += "\n\n收尾段落标记。"
	d.Items[len(d.Items)-1].Final = true
	d.Session.Status, d.Turns[0].Status = "completed", "completed"
	v.Model.Snapshot.Sessions[0].Status = "completed"
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(2 * time.Second)

	if !ui.HasText("收尾段落标记。") {
		t.Fatal("final streaming paragraph is not visible after settling")
	}
	if !list.AtEnd() || !list.FollowingEnd() {
		t.Fatalf("list did not remain settled at end after streaming completed: atEnd=%v following=%v", list.AtEnd(), list.FollowingEnd())
	}
}

// Progress follows a short reply down, then stays put from the first frame
// in which the viewport starts scrolling.
func TestStreamingReplyTransitionsSmoothlyFromNonOverflowToOverflow(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Items = []domain.Item{
		{ID: "prompt", TurnID: "t", Kind: "user", Text: "从短对话一直输出到超出一屏。", Final: true},
		{ID: "reply", TurnID: "t", Kind: "assistant", Text: "第一段简短回复。"},
	}
	v.Model.Details["s"] = d

	ui := n.NewTester(v.View, 1200, 620)
	ui.Advance(time.Second)

	list := v.lists["s"]
	if before, after := list.ScrollEdges(); before > 0.5 || after > 0.5 {
		t.Fatalf("expected short initial conversation without overflow, got edges before=%g after=%g", before, after)
	}

	prevBefore := float32(0)
	start := streamingIndicatorY(t, ui)
	var pinned float32
	var maxScrollJump float32
	crossedOverflow := false

	for chunk := 1; chunk <= 24; chunk++ {
		d = v.Model.Details["s"]
		d.Items[1].Text += fmt.Sprintf("\n\n第 %02d 段回复内容：不断延伸正文直至自然跨过首屏底部并交由列表弹簧平滑跟随。", chunk)
		v.Model.Details["s"] = d
		v.Sync()
		ui.Frame()

		for frame := 0; frame < 6; frame++ {
			ui.Advance(time.Second / 60)
			before, _ := list.ScrollEdges()
			y := streamingIndicatorY(t, ui)
			if !crossedOverflow && before > 0.5 {
				crossedOverflow = true
				pinned = y
				if pinned <= start+1 {
					t.Fatal("indicator did not follow the short reply down")
				}
			}
			if crossedOverflow && (y < pinned-1 || y > pinned+1) {
				t.Fatalf("chunk %d frame %d: indicator moved after overflow from %.1f to %.1f", chunk, frame, pinned, y)
			}
			if step := before - prevBefore; step > maxScrollJump {
				maxScrollJump = step
			}
			prevBefore = before
		}
	}

	if !crossedOverflow {
		t.Fatal("streaming reply never crossed into overflowing scroll")
	}
	if maxScrollJump > 24 {
		t.Fatalf("overflow handoff produced a large single-frame scroll jump: %g DIP", maxScrollJump)
	}

	d = v.Model.Details["s"]
	d.Items[1].Final = true
	d.Session.Status, d.Turns[0].Status = "completed", "completed"
	v.Model.Snapshot.Sessions[0].Status = "completed"
	v.Model.Details["s"] = d
	ui.Frame()
	ui.Advance(2 * time.Second)

	if !list.AtEnd() || !list.FollowingEnd() {
		t.Fatalf("list lost end after overflow handoff: atEnd=%v following=%v", list.AtEnd(), list.FollowingEnd())
	}
}

// Streaming reasoning summaries inside an overflowing transcript also hand
// vertical motion to ListState.FollowAnimation while open, then collapse
// smoothly from their live height once complete.
func TestOverflowingStreamingReasoningKeepsListFollowAnimation(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Session.Status = "running"
	m.Snapshot.Sessions[0].Status = "running"
	d.Turns = []domain.Turn{{ID: "turn", Status: "running"}}
	d.Items = nil
	for i := 0; i < 24; i++ {
		d.Items = append(d.Items, domain.Item{
			ID:     fmt.Sprintf("hist-%02d", i),
			TurnID: "prev",
			Kind:   "assistant",
			Text:   fmt.Sprintf("前置历史内容 %02d。", i),
			Final:  true,
		})
	}
	d.Items = append(d.Items, domain.Item{
		ID:     "think-1",
		TurnID: "turn",
		Kind:   "reasoning",
		Name:   "分析思路",
		Text:   "第一步：检查滚动机制。",
		Status: "running",
	})
	m.Details["s"] = d

	v := New(m, nil, "")
	var followCleared bool
	checking := false
	ui := n.NewTester(func() {
		v.View()
		if checking {
			if list := v.lists["s"]; list != nil && list.followAnim == nil {
				followCleared = true
			}
		}
	}, 1200, 760)
	v.Sync()
	ui.Advance(time.Second)

	checking = true
	for i := 0; i < 6; i++ {
		d = v.Model.Details["s"]
		d.Items[len(d.Items)-1].Text += "\n\n" + strings.Repeat("继续推演上下文与滚动约束细节。", 3)
		v.Model.Details["s"] = d
		v.Sync()
		ui.Frame()
		ui.Advance(100 * time.Millisecond)
	}
	checking = false

	if followCleared {
		t.Fatal("streaming reasoning summary cleared ListState.FollowAnimation while overflowing")
	}
	if !v.lists["s"].FollowingEnd() {
		t.Fatal("streaming reasoning lost end follow")
	}
}

func TestStreamingTableCloseKeepsTranscriptAtSameOffset(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Items[1].Text = "各设备版本如下。\n\n| 设备 | 版本 |\n| --- | --- |\n| MBA | 1 |\n| Mini | 2 |\n| MBP | 3 |"
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 900, 440)
	defer ui.Close()
	v.Sync()
	ui.Advance(time.Second)
	list := v.lists["s"]
	before, _ := list.ScrollEdges()
	if before <= 0 || !list.FollowingEnd() {
		t.Fatal("expected a scrolling transcript following the reply")
	}

	// A blank line closes the table before the next paragraph arrives.
	d = v.Model.Details["s"]
	d.Items[1].Text += "\n\n"
	v.Model.Details["s"] = d
	v.Sync()
	for range 45 {
		ui.Advance(time.Second / 60)
		if y, _ := list.ScrollEdges(); y < before-0.5 || y > before+0.5 {
			t.Fatalf("closing the table moved the transcript from %.2f to %.2f", before, y)
		}
	}
	if !ui.HasText("MBP") || ui.HasText("复制表格") || ui.HasText("导出 CSV") {
		t.Fatal("expected table without a toolbar after the blank line")
	}
}
