package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func countTextOccurrences(ui *n.Tester, needle string) int {
	n := 0
	for _, text := range ui.Texts() {
		if text == needle {
			n++
		}
	}
	return n
}

// P0 #1: Clearing ListState.FollowAnimation (on steer hold or tool reveal) must
// drain active followLag smoothly instead of snapping the transcript in 1 frame.
func TestFollowLagDrainsWithoutSnapOnProseSteerAndToolArrival(t *testing.T) {
	makeOverflowingStream := func() (*View, *n.Tester, string) {
		v, ui := nativeQueueFixture()
		detail := v.Model.Details["s"]
		start := ui.Now().Add(-30 * time.Second)
		detail.Turns = []domain.Turn{
			{ID: "old", Status: domain.ExecutionCompleted},
			{ID: "active", Status: domain.ExecutionRunning, StartedAt: &start},
		}
		detail.Items = nil
		for i := range 22 {
			detail.Items = append(detail.Items, domain.Item{
				ID:     fmt.Sprintf("hist-%d", i),
				TurnID: "old",
				Kind:   "assistant",
				Text:   fmt.Sprintf("历史消息第 %d 条，用来填满首屏以激活滚动跟随。", i),
				Final:  true,
			})
		}
		detail.Items = append(detail.Items,
			domain.Item{ID: "prompt", TurnID: "active", Kind: "user", Text: "请持续流式输出说明。", Status: "sent", Final: true},
			domain.Item{ID: "reply", TurnID: "active", Kind: "assistant", Text: "第一段正在输出的内容。\n\n", Final: false},
		)
		v.Model.Details["s"] = detail
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)
		v.lists["s"].ScrollToEnd()
		ui.Frame()
		return v, ui, "reply"
	}

	t.Run("prose-steer-mid-glide", func(t *testing.T) {
		v, ui, replyID := makeOverflowingStream()
		// Stream a burst to build active followLag while scrolling.
		for step := range 4 {
			detail := v.Model.Details["s"]
			detail.Items[len(detail.Items)-1].Text += fmt.Sprintf("第 %d 批流式输出正文，包含足够长度触发换行并积累跟随滞后。\n\n", step)
			v.Model.Details["s"] = detail
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second / 60)
		}
		prevY := v.historyRowBounds[replyID].Y
		_, prevAfter := v.lists["s"].ScrollEdges()
		if prevAfter < 10 {
			t.Fatalf("fixture did not build active followLag before prose steer: after=%.1f", prevAfter)
		}
		// Remote accepted steer enters the 180ms holdSteerMessage window, which sets FollowAnimation=nil.
		now := ui.Now()
		steer := domain.Item{ID: "input:steer-1", TurnID: "active", Kind: "user", Text: "插话检查", Status: "sent", SentAt: &now, Final: true}
		if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &steer}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		ui.Render()
		_, holdStartAfter := v.lists["s"].ScrollEdges()
		if v.lists["s"].followAnim != nil {
			t.Fatal("expected prose steer hold to clear FollowAnimation")
		}
		if drop := prevAfter - holdStartAfter; drop > 6 {
			t.Fatalf("clearing FollowAnimation snapped followLag on hold frame 0: before=%.1f after=%.1f", prevAfter, holdStartAfter)
		}
		prevAfter = holdStartAfter
		// Drain across the 180ms hold window (10 frames @ 60Hz) without a single-frame cliff.
		for frame := range 10 {
			ui.Frame()
			curY := v.historyRowBounds[replyID].Y
			_, curAfter := v.lists["s"].ScrollEdges()
			if drop := prevAfter - curAfter; drop < -0.5 || drop > 8 {
				t.Fatalf("frame %d had non-smooth followLag drain during prose steer hold: prevAfter=%.1f curAfter=%.1f", frame, prevAfter, curAfter)
			}
			if jump := math.Abs(float64(curY - prevY)); jump > 10 {
				t.Fatalf("frame %d snapped reply Y while draining followLag on prose steer: prev=%.1f cur=%.1f (dY=%.1f)", frame, prevY, curY, curY-prevY)
			}
			prevY, prevAfter = curY, curAfter
		}
	})

	t.Run("tool-arrival-mid-glide", func(t *testing.T) {
		v, ui, _ := makeOverflowingStream()
		for step := range 4 {
			detail := v.Model.Details["s"]
			detail.Items[len(detail.Items)-1].Text += fmt.Sprintf("第 %d 批流式输出正文，用于建立非零 followLag。\n\n", step)
			v.Model.Details["s"] = detail
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second / 60)
		}
		_, prevAfter := v.lists["s"].ScrollEdges()
		if prevAfter < 10 {
			t.Fatalf("fixture did not build active followLag before tool arrival: after=%.1f", prevAfter)
		}
		prevFooterBottom := v.historyRowBounds["turn-footer:active"].Y + v.historyRowBounds["turn-footer:active"].H
		// New live tool arrives mid-glide, triggering ListState.Reveals (FollowAnimation=nil).
		detail := v.Model.Details["s"]
		detail.Items[len(detail.Items)-1].Final = true
		detail.Items = append(detail.Items, domain.Item{
			ID: "tool-new", TurnID: "active", Kind: "tool", Presentation: "command", Name: "go test ./internal/ui", Status: "running",
		})
		v.Model.Details["s"] = detail
		v.Sync()
		ui.Render()
		if v.lists["s"].followAnim != nil {
			t.Fatal("expected tool arrival reveal to clear FollowAnimation")
		}
		_, insertAfter := v.lists["s"].ScrollEdges()
		if drop := prevAfter - insertAfter; drop > 6 {
			t.Fatalf("clearing FollowAnimation on tool arrival snapped followLag in 1 frame: before=%.1f after=%.1f", prevAfter, insertAfter)
		}
		insertFooterBottom := v.historyRowBounds["turn-footer:active"].Y + v.historyRowBounds["turn-footer:active"].H
		if jump := math.Abs(float64(insertFooterBottom - prevFooterBottom)); jump > 2 {
			t.Fatalf("tool arrival snapped transcript bottom on insert frame: before=%.1f after=%.1f", prevFooterBottom, insertFooterBottom)
		}
		prevAfter, prevFooterBottom = insertAfter, insertFooterBottom
		for frame := range 12 {
			ui.Frame()
			_, curAfter := v.lists["s"].ScrollEdges()
			curFooterBottom := v.historyRowBounds["turn-footer:active"].Y + v.historyRowBounds["turn-footer:active"].H
			if drop := prevAfter - curAfter; drop < -0.5 || drop > 8 {
				t.Fatalf("frame %d had non-smooth followLag drain during tool arrival: prevAfter=%.1f curAfter=%.1f", frame, prevAfter, curAfter)
			}
			if jump := math.Abs(float64(curFooterBottom - prevFooterBottom)); jump > 10 {
				t.Fatalf("frame %d snapped transcript bottom while draining followLag: prev=%.1f cur=%.1f", frame, prevFooterBottom, curFooterBottom)
			}
			prevAfter, prevFooterBottom = curAfter, curFooterBottom
		}
	})
}

// P0 #2: When a live reply grows past viewport height so TranscriptScrollable
// flips false -> true mid-spring, AnimatedContentHeight must keep converging
// instead of snapping to natural flow in 1 frame.
func TestStreamingReplyOverflowDoesNotSnapHeight(t *testing.T) {
	v, ui := nativeQueueFixture()
	detail := v.Model.Details["s"]
	start := ui.Now().Add(-5 * time.Second)
	detail.Turns[0].StartedAt = &start
	detail.Items = []domain.Item{
		{ID: "prompt", TurnID: "active", Kind: "user", Text: "请输出长文本。", Status: "sent", Final: true},
		{ID: "reply", TurnID: "active", Kind: "assistant", Text: "开头第一行。\n", Final: false},
	}
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	// Append a large multi-paragraph burst that overflows the viewport mid-spring.
	var burst strings.Builder
	for i := range 36 {
		fmt.Fprintf(&burst, "第 %02d 行流式回复内容，用来触发首屏从不可滚动切换到可滚动的临界点。\n\n", i)
	}
	detail = v.Model.Details["s"]
	detail.Items[1].Text += burst.String()
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()

	prevH := v.historyRowBounds["reply"].H
	maxStep := float32(0)
	for frame := range 45 {
		ui.Advance(time.Second / 60)
		curH := v.historyRowBounds["reply"].H
		step := curH - prevH
		if step > maxStep {
			maxStep = step
		}
		if step > 140 {
			t.Fatalf("frame %d snapped reply height on overflow transition: prev=%.1f cur=%.1f (dH=+%.1f)", frame, prevH, curH, step)
		}
		prevH = curH
	}
	if maxStep <= 0 {
		t.Fatalf("reply did not grow smoothly after burst: finalH=%.1f", prevH)
	}
}

// P0 #3: Progress handoff must expire after 320ms, and a later expanded tool
// must never duplicate the running indicator or hard-cut turn-footer height.
func TestStaleProgressHandoffExpiresAndDoesNotDuplicateStatus(t *testing.T) {
	v, ui, _ := toolFooterFixture(t, false, false, false)
	// Transition from live tool to assistant prose (triggers p.handoff).
	detail := v.Model.Details["s"]
	detail.Items[len(detail.Items)-1].Final = true
	detail.Items[len(detail.Items)-1].Status = "completed"
	detail.Items = append(detail.Items, domain.Item{
		ID: "reply-mid", TurnID: "active", Kind: "assistant", Text: "工具执行完成，继续分析。", Final: false,
	})
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()
	if v.runningProgress == nil || v.runningProgress.handoff == nil {
		t.Fatal("expected progress handoff when transitioning from tool to prose")
	}
	// Advance past tool disclosure (160ms) + fade (140ms) + reclaim (180ms).
	ui.Advance(600 * time.Millisecond)
	if v.runningProgress == nil || v.runningProgress.handoff != nil {
		t.Fatalf("stale progress handoff did not clear after completion: %+v", v.runningProgress)
	}

	// Now a new expanded live tool arrives.
	detail = v.Model.Details["s"]
	detail.Items[len(detail.Items)-1].Final = true
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool-2", TurnID: "active", Kind: "tool", Presentation: "command", Name: "go test ./internal/conversationui", Status: "running",
	})
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()
	for frame := range 24 {
		if count := countTextOccurrences(ui, "正在执行命令"); count > 1 {
			t.Fatalf("frame %d rendered duplicate running command status: texts=%v", frame, ui.Texts())
		}
		if count := countTextOccurrences(ui, "正在思考"); count > 1 {
			t.Fatalf("frame %d rendered duplicate thinking status: texts=%v", frame, ui.Texts())
		}
		if ui.HasText("正在思考") && ui.HasText("正在执行命令") {
			t.Fatalf("frame %d rendered both stale footer and tool status simultaneously: texts=%v", frame, ui.Texts())
		}
		ui.Advance(time.Second / 60)
	}
	if count := countTextOccurrences(ui, "正在执行命令"); count != 1 {
		t.Fatalf("expected exactly one running command status after settling, got %d (%v)", count, ui.Texts())
	}
}

// P0 #4: When a new live tool arrives mid-180ms toolOnly steer handoff, running
// status must never black out for 5 frames or duplicate, and transcript height
// below the steered message must advance monotonically.
func TestNewToolDuringToolOnlySteerAvoidsBlackoutAndHeightReversal(t *testing.T) {
	for _, collapsed := range []bool{false, true} {
		t.Run(fmt.Sprintf("collapsed=%v", collapsed), func(t *testing.T) {
			v, ui, _ := toolFooterFixture(t, collapsed, false, false)
			feedbackClick(t, ui, "消息输入")
			ui.Type("中途插话后立刻有新工具。")
			ui.Advance(time.Second)

			ui.Key(n.Cmd, n.KeyEnter)
			job := feedbackJob(t, v, "turn.steer")
			in := job.Input.(protocol.SteerInput).Input
			op := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
			body, _ := json.Marshal(op)
			now := ui.Now()
			steerItem := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Text: in.Text, Status: "sent", SentAt: &now, Final: true}

			maxBottom := float32(0)
			blackoutFrames := 0
			for frame := 1; frame <= 30; frame++ {
				switch frame {
				case 3:
					job.Apply(v.Model, body, nil)
					if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &op, Item: &steerItem}); err != nil {
						t.Fatal(err)
					}
					v.Sync()
					ui.Frame()
				case 5:
					detail := v.Model.Details["s"]
					for i := range detail.Items {
						if detail.Items[i].ID == "tool" {
							detail.Items[i].Final = true
							detail.Items[i].Status = "completed"
						}
					}
					detail.Items = append(detail.Items, domain.Item{
						ID: "tool2", TurnID: "active", Kind: "tool", Presentation: "command", Name: "go test ./internal/app", Status: "running",
					})
					v.Model.Details["s"] = detail
					v.Sync()
					ui.Frame()
				}
				if count := countTextOccurrences(ui, "正在执行命令"); count > 1 {
					t.Fatalf("frame %d rendered duplicate 正在执行命令: %v", frame, ui.Texts())
				}
				if frame >= 5 && !ui.HasText("正在执行命令") {
					blackoutFrames++
				}
				if ftr := v.historyRowBounds["turn-footer:active"]; ftr.H > 0 {
					bottom := ftr.Y + ftr.H
					if bottom+0.5 < maxBottom {
						t.Fatalf("frame %d reversed transcript bottom from %.1f to %.1f (ftr=%+v)", frame, maxBottom, bottom, ftr)
					}
					maxBottom = max(maxBottom, bottom)
				}
				ui.Advance(time.Second / 60)
			}
			if blackoutFrames > 1 {
				t.Fatalf("tool2 status blacked out for %d frames after arrival", blackoutFrames)
			}
			if !ui.HasText("正在执行命令") {
				t.Fatalf("expected live tool2 status after settling, got %v", ui.Texts())
			}
		})
	}
}

// P0 #5: toolOnly steer must never flash "正在发送", never render 2 simultaneous
// "正在执行命令" indicators, and never drift the steered bubble's destination Y.
func TestToolOnlySteerAvoidsDuplicateStatusAndBubbleDestinationDrift(t *testing.T) {
	for _, collapsed := range []bool{false, true} {
		t.Run(fmt.Sprintf("collapsed=%v", collapsed), func(t *testing.T) {
			v, ui, _ := toolFooterFixture(t, collapsed, false, false)
			feedbackClick(t, ui, "消息输入")
			ui.Type("检查纯工具插话无闪烁无漂移。")
			ui.Advance(time.Second)

			ui.Key(n.Cmd, n.KeyEnter)
			job := feedbackJob(t, v, "turn.steer")
			in := job.Input.(protocol.SteerInput).Input
			inputID := "input:" + in.OperationID
			op := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
			body, _ := json.Marshal(op)
			now := ui.Now()
			steerItem := domain.Item{ID: inputID, TurnID: "active", Kind: "user", Text: in.Text, Status: "sent", SentAt: &now, Final: true}

			minInputY, maxInputY := float32(math.MaxFloat32), float32(0)
			for frame := 1; frame <= 24; frame++ {
				if frame == 3 {
					job.Apply(v.Model, body, nil)
					if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &op, Item: &steerItem}); err != nil {
						t.Fatal(err)
					}
					v.Sync()
					ui.Frame()
				}
				if ui.HasText("正在发送") {
					t.Fatalf("frame %d flashed 正在发送 during toolOnly steer handoff: %v", frame, ui.Texts())
				}
				if count := countTextOccurrences(ui, "正在执行命令"); count > 1 {
					t.Fatalf("frame %d rendered %d simultaneous 正在执行命令 indicators: %v", frame, count, ui.Texts())
				}
				if r := v.historyRowBounds[inputID]; r.H > 0 {
					minInputY = min(minInputY, r.Y)
					maxInputY = max(maxInputY, r.Y)
				}
				ui.Advance(time.Second / 60)
			}
			if maxInputY-minInputY > 1.0 {
				t.Fatalf("steered bubble destination Y drifted during toolOnly handoff: min=%.1f max=%.1f (delta=%.1f)", minInputY, maxInputY, maxInputY-minInputY)
			}
		})
	}
}

// P1 #6: Prose steer handoff must (a) set afterToolFooter for plain prose steer,
// (b) preserve sentAwaitingRow motion on rapid double steer, and (c) keep a
// held post-steer reply's reveal state intact until release.
func TestProseSteerHandoffPreservesHeldReplyRevealAndDoubleSteerMotion(t *testing.T) {
	t.Run("plain-prose-shortens-flight-duration", func(t *testing.T) {
		v, ui := nativeQueueFixture()
		detail := v.Model.Details["s"]
		start := ui.Now().Add(-time.Minute)
		detail.Turns[0].StartedAt = &start
		detail.Items[0].TurnID = "active"
		detail.Items[0].Text = "已经完成第一段正文。"
		detail.Items[0].Final = true
		v.Model.Details["s"] = detail
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)

		now := ui.Now()
		steer := domain.Item{ID: "input:remote-prose", TurnID: "active", Kind: "user", Text: "补充一条要求", Status: "sent", SentAt: &now, Final: true}
		if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &steer}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		ui.Frame()
		ui.Advance(steerFooterDuration + time.Second/60)
		if v.sent == nil || !v.sent.afterToolFooter {
			t.Fatalf("expected plain prose steer handoff to set afterToolFooter=true, got sent=%+v", v.sent)
		}
		if got, want := v.sent.animation().Duration, sentScrollDuration-steerFooterDuration; got != want {
			t.Fatalf("expected shortened flight duration %v, got %v", want, got)
		}
	})

	t.Run("double-steer-preserves-awaiting-motion", func(t *testing.T) {
		v, ui := nativeQueueFixture()
		detail := v.Model.Details["s"]
		start := ui.Now().Add(-time.Minute)
		detail.Turns[0].StartedAt = &start
		detail.Items[0].TurnID = "active"
		detail.Items[0].Text = "已经完成第一段正文。"
		detail.Items[0].Final = true
		v.Model.Details["s"] = detail
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)

		// Submit steer #1 and confirm it so it enters the 180ms hold with sentAwaitingRow.
		feedbackClick(t, ui, "消息输入")
		ui.Type("第一条插话")
		ui.Key(n.Cmd, n.KeyEnter)
		job1 := feedbackJob(t, v, "turn.steer")
		in1 := job1.Input.(protocol.SteerInput).Input
		op1 := domain.Operation{ID: in1.OperationID, SessionID: "s", State: domain.OperationConfirmed}
		body1, _ := json.Marshal(op1)
		now := ui.Now()
		item1 := domain.Item{ID: "input:" + in1.OperationID, TurnID: "active", Kind: "user", Text: in1.Text, Status: "sent", SentAt: &now, Final: true}
		job1.Apply(v.Model, body1, nil)
		if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &op1, Item: &item1}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		ui.Frame()
		if v.sent == nil || v.sent.phase != sentAwaitingRow {
			t.Fatalf("expected steer #1 in sentAwaitingRow during hold, got %+v", v.sent)
		}

		// Submit steer #2 before steer #1's 180ms hold completes.
		feedbackClick(t, ui, "消息输入")
		ui.Type("第二条插话")
		ui.Key(n.Cmd, n.KeyEnter)
		if v.motionForInput(item1.ID) == nil {
			t.Fatal("rapid second steer dropped the first steer's sentAwaitingRow motion")
		}
		// Advance past 180ms hold so steer #1 enters the transcript and transitions to sentAnimating.
		ui.Advance(steerFooterDuration + 2*time.Second/60)
		m1 := v.motionForInput(item1.ID)
		if m1 == nil || m1.phase != sentAnimating {
			t.Fatalf("preserved steer #1 motion did not anchor and animate on release: %+v", m1)
		}
	})

	t.Run("held-post-steer-reply-preserves-reveal", func(t *testing.T) {
		v, ui := nativeQueueFixture()
		detail := v.Model.Details["s"]
		start := ui.Now().Add(-time.Minute)
		detail.Turns[0].StartedAt = &start
		detail.Items[0].TurnID = "active"
		detail.Items[0].Text = "已经完成第一段正文。"
		detail.Items[0].Final = true
		v.Model.Details["s"] = detail
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)

		now := ui.Now()
		steer := domain.Item{ID: "input:steer-hold", TurnID: "active", Kind: "user", Text: "插话后立刻有回复", Status: "sent", SentAt: &now, Final: true}
		if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &steer}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		ui.Frame()
		// A complete post-steer reply arrives while steer is still held for 180ms.
		ui.Advance(2 * time.Second / 60)
		detail = v.Model.Details["s"]
		detail.Items = append(detail.Items, domain.Item{
			ID: "reply2", TurnID: "active", Kind: "assistant", Text: "这是插话后抵达的完整第二段回复内容。", Final: true,
		})
		v.Model.Details["s"] = detail
		v.Sync()
		ui.Frame()
		for range 5 {
			ui.Advance(time.Second / 60)
			stream := v.replyStreams["reply2"]
			if stream == nil || !stream.revealing {
				t.Fatalf("held post-steer reply lost revealing state during hold: %+v", stream)
			}
		}
		// Release the hold: reply2 must mount and reveal smoothly rather than popping in as settled.
		ui.Advance(steerFooterDuration)
		stream := v.replyStreams["reply2"]
		if stream == nil || !stream.live() {
			t.Fatalf("released post-steer reply lost live stream state: %+v", stream)
		}
	})
}

// P1 #7: Steering during liveEmptyReasoning must smoothly collapse the empty
// reasoning slot over 180ms without a 1-frame 24->0 snap, without flashing
// "正在发送", and without duplicating "正在思考".
func TestLiveEmptyReasoningSteerHandsOffSmoothly(t *testing.T) {
	v, ui := nativeQueueFixture()
	detail := v.Model.Details["s"]
	start := ui.Now().Add(-5 * time.Second)
	detail.Turns[0].StartedAt = &start
	detail.Items = []domain.Item{
		{ID: "prompt", TurnID: "active", Kind: "user", Text: "请先思考一下。", Status: "sent", Final: true},
		{ID: "reason-empty", TurnID: "active", Kind: "reasoning", Text: "", Final: false},
	}
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if v.runningReasoning != "reason-empty" {
		t.Fatalf("fixture did not activate liveEmptyReasoning: runningReasoning=%q", v.runningReasoning)
	}
	beforeReason := v.historyRowBounds["reason-empty"]
	if beforeReason.H < 20 {
		t.Fatalf("expected visible empty reasoning row before steer, got %+v", beforeReason)
	}

	feedbackClick(t, ui, "消息输入")
	ui.Type("思考中插话。")
	ui.Advance(time.Second)
	ui.Key(n.Cmd, n.KeyEnter)
	job := feedbackJob(t, v, "turn.steer")
	in := job.Input.(protocol.SteerInput).Input
	op := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
	body, _ := json.Marshal(op)
	now := ui.Now()
	steerItem := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Text: in.Text, Status: "sent", SentAt: &now, Final: true}

	// Frame 1 immediately after dispatching must keep the outgoing reasoning row instead of snapping 24 -> 0.
	firstReason := v.historyRowBounds["reason-empty"]
	if firstReason.H < 18 {
		t.Fatalf("empty reasoning snapped on frame 1 of steer: before=%+v after=%+v", beforeReason, firstReason)
	}
	shrinkingFrames := 0
	prevH := firstReason.H
	for frame := 2; frame <= 24; frame++ {
		if frame == 3 {
			job.Apply(v.Model, body, nil)
			if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &op, Item: &steerItem}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
		}
		if ui.HasText("正在发送") {
			t.Fatalf("frame %d flashed 正在发送 during empty reasoning steer: %v", frame, ui.Texts())
		}
		if count := countTextOccurrences(ui, "正在思考"); count > 1 {
			t.Fatalf("frame %d rendered duplicate 正在思考: %v", frame, ui.Texts())
		}
		curH := v.historyRowBounds["reason-empty"].H
		if curH > 0 && curH < prevH-0.5 {
			shrinkingFrames++
		}
		prevH = curH
		ui.Advance(time.Second / 60)
	}
	if shrinkingFrames < 3 {
		t.Fatalf("expected gradual collapse of empty reasoning row, saw only %d shrinking frames", shrinkingFrames)
	}
	if v.historyRowBounds["reason-empty"].H != 0 || !ui.HasText("正在思考") {
		t.Fatalf("empty reasoning steer did not settle cleanly: reason=%+v texts=%v", v.historyRowBounds["reason-empty"], ui.Texts())
	}
}

// P2 #8: A rejected dispatching toolOnly steer must not write ToolOpenedAfterProse
// onto the preceding tool group; subsequent prose must still fold the group.
func TestRejectedDispatchingSteerDoesNotLockToolDisclosureBoundary(t *testing.T) {
	v, ui, group := toolFooterFixture(t, false, false, false)
	if v.Model.ToolDisclosure(group).SawProse() {
		t.Fatalf("fixture tool group unexpectedly saw prose before steer: %v", v.Model.ToolDisclosure(group))
	}
	feedbackClick(t, ui, "消息输入")
	ui.Type("这条插话会被拒绝。")
	ui.Advance(time.Second)
	ui.Key(n.Cmd, n.KeyEnter)
	job := feedbackJob(t, v, "turn.steer")
	ui.Advance(60 * time.Millisecond)

	// Reject the dispatching steer.
	job.Apply(v.Model, nil, &protocol.RemoteError{Code: "notSent", Message: "steer rejected"})
	v.Sync()
	ui.Frame()
	if v.Model.ToolDisclosure(group).SawProse() {
		t.Fatalf("rejected dispatching steer locked tool group into SawProse state: %v", v.Model.ToolDisclosure(group))
	}

	// Subsequent assistant prose in the same turn must still auto-fold the open group.
	detail := v.Model.Details["s"]
	detail.Items[len(detail.Items)-1].Final = true
	detail.Items[len(detail.Items)-1].Status = "completed"
	detail.Items = append(detail.Items, domain.Item{
		ID: "reply-after-reject", TurnID: "active", Kind: "assistant", Text: "插话被拒绝后继续正常回复。", Final: false,
	})
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()
	ui.Advance(400 * time.Millisecond)
	if !v.Model.ToolDisclosure(group).Closed() {
		t.Fatalf("tool group failed to auto-fold on subsequent prose after rejected steer: %v", v.Model.ToolDisclosure(group))
	}
}
