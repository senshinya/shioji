package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func toolFooterFixture(t *testing.T, collapsed, prose, reduced bool) (*View, *n.Tester, string) {
	t.Helper()
	v, ui := nativeQueueFixture()
	v.Model.Readiness.Capabilities.Interrupt = true
	ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
	detail := v.Model.Details["s"]
	start := ui.Now().Add(-12 * time.Second)
	detail.Turns[0].StartedAt = &start
	detail.Queue.Items = nil
	detail.Items = []domain.Item{{ID: "prompt", TurnID: "active", Kind: "user", Text: "检查工具调用结束时的布局。", Status: "sent", Final: true}}
	if prose {
		detail.Items = append(detail.Items, domain.Item{ID: "reply", TurnID: "active", Kind: "assistant", Text: "我先看工具组和回复信息行的交接。", Final: true})
	}
	detail.Items = append(detail.Items, domain.Item{ID: "tool", TurnID: "active", Kind: "tool", Presentation: "command", Name: "go test ./internal/ui", Status: "running"})
	v.Model.Details["s"] = detail
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if collapsed {
		feedbackClick(t, ui, "1 次工具调用")
		ui.Advance(time.Second)
	}
	if _, ok := ui.Find("工具组运行状态"); !ok {
		t.Fatal("fixture did not paint the live tool state")
	}
	return v, ui, v.runningGroup
}

func TestToolStopHandsOffToPendingThenConfirmedFooter(t *testing.T) {
	for _, tc := range []struct{ collapsed, reduced bool }{{false, false}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("collapsed=%v/reduced=%v", tc.collapsed, tc.reduced), func(t *testing.T) {
			v, ui, group := toolFooterFixture(t, tc.collapsed, true, tc.reduced)
			capture := toolFooterRecording(t, ui, "stop-"+fmt.Sprint(tc.collapsed, "-", tc.reduced))
			capture(0)
			heading := v.historyRowBounds[group]
			source, _ := ui.Find("工具组运行状态")
			feedbackClick(t, ui, "停止当前轮")
			job := historyJob(t, v, "turn.interrupt")
			capture(1)
			if !ui.HasText("正在停止") || ui.HasText("已停止") || ui.HasText("本轮用量") {
				t.Fatalf("tool stop did not first acknowledge the click at the source: %v", ui.Texts())
			}
			if !tc.reduced && (math.Abs(float64(v.historyRowBounds[group].Y-heading.Y)) > 1 || tc.collapsed && v.historyRowBounds["turn-footer:active"].H > 33) {
				t.Fatalf("first click frame moved the heading or allocated the whole footer: group=%+v footer=%+v", v.historyRowBounds[group], v.historyRowBounds["turn-footer:active"])
			}
			if !tc.collapsed {
				if footer, ok := ui.Find("回复信息"); !ok || math.Abs(float64(footer.Y-source.Y)) > 1 {
					t.Errorf("expanded stop did not occupy the original progress slot: source=%+v footer=%+v", source, footer)
				}
			}
			job.Apply(v.Model, nil, nil)
			v.Sync()
			ui.Frame()
			if !ui.HasText("正在停止") || ui.HasText("已停止") {
				t.Fatal("command receipt reported a terminal result")
			}
			for frame := 2; frame <= 19; frame++ {
				ui.Advance(time.Second / 60)
				capture(frame)
				if !tc.reduced && tc.collapsed && frame == 5 {
					if got := v.historyRowBounds["turn-footer:active"].H; got <= 33 || got >= 56 {
						t.Errorf("folded tool footer has no intermediate height: %g", got)
					}
				}
			}
			turn := v.Model.Details["s"].Turns[0]
			ended := ui.Now()
			usage := int64(123)
			turn.Status, turn.CompletedAt, turn.InputTokens = domain.ExecutionInterrupted, &ended, &usage
			if err := v.Model.ApplyEvent(domain.Event{Type: "turn", SessionID: "s", Sequence: v.Model.Sequence + 1, Turn: &turn}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
			for frame := 20; frame <= 42; frame++ {
				capture(frame)
				ui.Advance(time.Second / 60)
			}
			if !ui.HasText("已停止") || ui.HasText("正在停止") || !ui.HasText("输入 123") {
				t.Fatal("terminal event did not settle the footer and usage", ui.Texts())
			}
		})
	}
}

func TestFoldedToolStopRejectionRestoresLiveStatus(t *testing.T) {
	v, ui, group := toolFooterFixture(t, true, true, false)
	heading := v.historyRowBounds[group]
	feedbackClick(t, ui, "停止当前轮")
	job := historyJob(t, v, "turn.interrupt")
	ui.Advance(60 * time.Millisecond)
	job.Apply(v.Model, nil, errors.New("stop rejected"))
	v.Sync()
	ui.Frame()
	if _, ok := ui.Find("工具组运行状态"); !ok || ui.HasText("正在停止") || ui.HasText("回复状态：已停止") {
		t.Fatalf("rejected stop did not return to the live tool: %v", ui.Texts())
	}
	if restored := v.historyRowBounds[group]; restored != heading {
		t.Errorf("stop rejection moved the group header: before=%+v after=%+v", heading, restored)
	}
}

func TestToolStopReusesStatusRelocatedBySteer(t *testing.T) {
	v, ui, _ := toolFooterFixture(t, true, false, false)
	now := ui.Now()
	input := domain.Item{ID: "input:other-client", TurnID: "active", Kind: "user", Text: "检查现有结果", Status: "sent", SentAt: &now, Final: true}
	if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &input}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	source, ok := ui.Find("回复信息")
	if !ok || v.runningGroup != "" || !ui.HasText("正在执行命令") {
		t.Fatal("tool status did not settle after the inserted message", ui.Texts())
	}
	feedbackClick(t, ui, "停止当前轮")
	if footer, ok := ui.Find("回复信息"); !ok || math.Abs(float64(footer.Y-source.Y)) > 1 ||
		!ui.HasText("正在停止") || ui.HasText("本轮用量") {
		t.Fatalf("stop lost the relocated progress slot: before=%+v footer=%+v texts=%v", source, footer, ui.Texts())
	}
}

func TestToolSteerKeepsSourceBeforeMessageHandoff(t *testing.T) {
	for _, tc := range []struct{ collapsed, prose bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprintf("collapsed=%v/prose=%v", tc.collapsed, tc.prose), func(t *testing.T) {
			v, ui, _ := toolFooterFixture(t, tc.collapsed, tc.prose, false)
			feedbackClick(t, ui, "消息输入")
			ui.Type("先只看交接，不改实现。")
			ui.Advance(time.Second)
			capture := toolFooterRecording(t, ui, "steer-"+fmt.Sprint(tc.collapsed, "-", tc.prose))
			capture(0)
			source, ok := ui.Find("工具组运行状态")
			if !ok {
				t.Fatal("missing source tool status")
			}
			visibleDot := func(frame int) renderedGreenDot {
				t.Helper()
				dots := detectRenderedGreenDots(ui.Image(), source.X, source.X+toolGlyphSlot, 56, 530, 1)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected one live indicator, got %+v", frame, dots)
				}
				return dots[0]
			}
			var origin, firstStep renderedGreenDot
			if !tc.prose {
				origin = visibleDot(-1)
			}
			ui.Key(n.Cmd, n.KeyEnter)
			job := feedbackJob(t, v, "turn.steer")
			in := job.Input.(protocol.SteerInput).Input
			operation := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
			now := ui.Now()
			input := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Status: "sent", SentAt: &now, Final: true, Text: in.Text}
			body, _ := json.Marshal(operation)
			job.Apply(v.Model, body, nil)
			v.Sync()
			ui.Render()
			if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &operation, Item: &input}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Render()
			capture(1)
			if tc.prose {
				if outgoing, ok := ui.Find("工具组运行状态"); !ok || math.Abs(float64(outgoing.Y-source.Y)) > 1 {
					t.Errorf("source dropped or moved before the reply handoff: before=%+v after=%+v", source, outgoing)
				}
			} else if dot := visibleDot(0); math.Abs(float64(dot.yCenter-origin.yCenter)) > 1 {
				t.Errorf("source dot moved at the same instant: before=%+v after=%+v", origin, dot)
			}
			maxFooterH := float32(0)
			for frame := 2; frame <= 60; frame++ {
				ui.Frame()
				capture(frame)
				if !tc.prose {
					dot := visibleDot(frame - 1)
					if frame == 2 {
						firstStep = dot
					}
					footerH := v.historyRowBounds["turn-footer:active"].H
					if footerH+0.5 < maxFooterH {
						t.Errorf("frame %d: tool-only steer footer shrank from %g to %g", frame, maxFooterH, footerH)
					}
					maxFooterH = max(maxFooterH, footerH)
				}
				if tc.prose && frame == 5 && v.historyRowBounds[input.ID].H != 0 {
					t.Error("message entered before the reply info handoff")
				}
			}
			if v.historyRowBounds[input.ID].H == 0 || !ui.HasText("正在执行命令") {
				t.Fatal("message and relocated live status did not settle", ui.Texts())
			}
			if !tc.prose {
				last := visibleDot(60)
				if first, total := firstStep.yCenter-origin.yCenter, last.yCenter-origin.yCenter; total <= 0 || first <= 0 || first > .4*total {
					t.Errorf("first 60 Hz frame moved %.1f DIP out of a %.1f DIP glide", first, total)
				}
			}
			if got := ui.HasText("复制回复"); got != tc.prose {
				t.Errorf("copy action present=%v, want %v", got, tc.prose)
			}
		})
	}
}

func TestToolOnlySteerCancelsHandoffOnRejectionAndCompletion(t *testing.T) {
	t.Run("rejected", func(t *testing.T) {
		v, ui, group := toolFooterFixture(t, true, false, false)
		heading := v.historyRowBounds[group]
		feedbackClick(t, ui, "消息输入")
		ui.Type("这条插入会被拒绝。")
		ui.Advance(time.Second)
		ui.Key(n.Cmd, n.KeyEnter)
		job := feedbackJob(t, v, "turn.steer")
		if v.steerFooterTransition() == nil {
			t.Fatal("expected tool-only steer handoff during dispatching")
		}
		ui.Advance(60 * time.Millisecond)
		job.Apply(v.Model, nil, &protocol.RemoteError{Code: "notSent", Message: "steer rejected"})
		v.Sync()
		ui.Frame()
		if v.steerFooterTransition() != nil {
			t.Fatal("rejected tool-only steer left handoff active")
		}
		if _, ok := ui.Find("工具组运行状态"); !ok {
			t.Fatalf("rejected steer did not restore live tool status: %v", ui.Texts())
		}
		if restored := v.historyRowBounds[group]; math.Abs(float64(restored.H-heading.H)) > 0.5 {
			t.Errorf("rejected steer kept altered heading clearance: before=%+v after=%+v", heading, restored)
		}
	})

	for _, collapsed := range []bool{false, true} {
		t.Run(fmt.Sprintf("completed/collapsed=%v", collapsed), func(t *testing.T) {
			v, ui, _ := toolFooterFixture(t, collapsed, false, false)
			now := ui.Now()
			input := domain.Item{ID: "input:other-client", TurnID: "active", Kind: "user", Text: "检查现有结果", Status: "sent", SentAt: &now, Final: true}
			if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &input}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
			if v.steerFooterTransition() == nil {
				t.Fatal("expected tool-only steer handoff")
			}
			ui.Advance(60 * time.Millisecond)
			turn := v.Model.Details["s"].Turns[0]
			ended := ui.Now()
			turn.Status, turn.CompletedAt = domain.ExecutionCompleted, &ended
			if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "turn", SessionID: "s", Turn: &turn}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
			if v.steerFooterTransition() != nil {
				t.Fatal("completed turn kept tool-only steer handoff active")
			}
			if _, ok := ui.Find("工具组运行状态"); ok {
				t.Fatalf("completed turn still rendered outgoing tool status: %v", ui.Texts())
			}
		})
	}
}

func TestFoldedToolStopSettlesMidTransition(t *testing.T) {
	for _, status := range []domain.ExecutionState{domain.ExecutionInterrupted, domain.ExecutionCompleted} {
		t.Run(string(status), func(t *testing.T) {
			v, ui, _ := toolFooterFixture(t, true, true, false)
			feedbackClick(t, ui, "停止当前轮")
			job := historyJob(t, v, "turn.interrupt")
			job.Apply(v.Model, nil, nil)
			v.Sync()
			ui.Advance(60 * time.Millisecond)
			if v.toolStopTransition() == nil {
				t.Fatal("expected active tool stop transition")
			}
			turn := v.Model.Details["s"].Turns[0]
			ended := ui.Now()
			usage := int64(88)
			turn.Status, turn.CompletedAt, turn.InputTokens = status, &ended, &usage
			if err := v.Model.ApplyEvent(domain.Event{Type: "turn", SessionID: "s", Sequence: v.Model.Sequence + 1, Turn: &turn}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
			if status == domain.ExecutionInterrupted {
				if v.toolStopTransition() == nil {
					t.Fatal("interrupted event prematurely aborted folded stop transition")
				}
				if ui.HasText("正在停止") || !ui.HasText("已停止") {
					t.Fatalf("mid-transition interruption did not update label to 已停止: %v", ui.Texts())
				}
			} else {
				if v.toolStopTransition() != nil {
					t.Fatal("completed turn left tool stop transition active")
				}
			}
			maxH := v.historyRowBounds["turn-footer:active"].H
			for range 20 {
				ui.Advance(time.Second / 60)
				got := v.historyRowBounds["turn-footer:active"].H
				if got+0.5 < maxH {
					t.Errorf("footer height shrank during mid-transition settlement: %g -> %g", maxH, got)
				}
				maxH = max(maxH, got)
			}
			if !ui.HasText("输入 88") || ui.HasText("正在停止") {
				t.Fatalf("mid-transition terminal event did not settle: %v", ui.Texts())
			}
		})
	}
}

func TestSidebarPendingToolStopSurvivesDeviceSwitch(t *testing.T) {
	m := deviceUIModel()
	m.Readiness.Capabilities.Interrupt = true
	if state := m.DeviceStates["local"]; state != nil {
		state.Readiness.Capabilities.Interrupt = true
	}
	localSession := domain.Session{ID: "local-s", WorkspaceID: "w", Title: "本地工具会话", Status: domain.ExecutionRunning}
	remoteSession := domain.Session{ID: "remote-s", WorkspaceID: "wb", Title: "远端会话", Status: domain.ExecutionCompleted, Context: domain.LaunchContext{DeviceID: "B"}}
	m.ApplyDeviceUpdate("local", func(p *app.Model) {
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:   "A",
			Generation: "a",
			Workspaces: []domain.Workspace{{ID: "w", DeviceID: "A", Name: "Local"}},
			Sessions:   []domain.Session{localSession},
		})
	})
	m.ApplyDeviceUpdate("air", func(p *app.Model) {
		p.ApplySnapshot(domain.Snapshot{
			DeviceID:   "B",
			Generation: "b",
			Workspaces: []domain.Workspace{{ID: "wb", DeviceID: "B", Name: "Remote"}},
			Sessions:   []domain.Session{remoteSession},
		})
	})
	m.WorkspaceID = "w"
	m.SessionID = "local-s"
	m.Details["local-s"] = domain.SessionDetail{
		Session: localSession,
		Turns:   []domain.Turn{{ID: "t1", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "prompt", TurnID: "t1", Kind: "user", Text: "run test", Status: "sent", Final: true},
			{ID: "tool", TurnID: "t1", Kind: "tool", Presentation: "command", Name: "go test", Status: "running"},
		},
	}
	m.Details["remote-s"] = domain.SessionDetail{Session: remoteSession}
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1280, 800)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	feedbackClick(t, ui, "停止当前轮")
	_ = historyJob(t, v, "turn.interrupt")
	if v.pendingToolStop("local-s") == nil {
		t.Fatal("expected pending tool stop for local session")
	}

	// Switch focus to a session on another device; the sidebar row for local-s
	// must still report "正在停止" rather than degrading to "已停止".
	m.WorkspaceID = "wb"
	m.SessionID = "remote-s"
	v.Sync()
	ui.Frame()
	if m.ConnectionID() != "air" {
		t.Fatalf("expected active connection air, got %q", m.ConnectionID())
	}
	if v.pendingToolStop("local-s") == nil {
		t.Fatal("pendingToolStop lost local session when another device was selected")
	}
	if _, ok := ui.Find("正在停止"); !ok {
		t.Fatalf("sidebar degraded pending tool stop after device switch: %v", ui.Texts())
	}
}

func TestRemoteClientSteerAfterToolFooterUsesShortenedDuration(t *testing.T) {
	v, ui, _ := toolFooterFixture(t, true, true, false)
	now := ui.Now()
	input := domain.Item{ID: "input:remote-steer", TurnID: "active", Kind: "user", Text: "来自另一端的插入消息", Status: "sent", SentAt: &now, Final: true}
	if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &input}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Frame()
	if v.steerFooterTransition() == nil {
		t.Fatal("expected steer footer handoff for remote client insertion")
	}
	ui.Advance(steerFooterDuration + 30*time.Millisecond)
	if v.sent == nil || !v.sent.afterToolFooter {
		t.Fatalf("expected remote steer motion with afterToolFooter=true, got sent=%+v handoff=%+v", v.sent, v.steerFooterTransition())
	}
	want := sentScrollDuration - steerFooterDuration
	if got := v.sent.animation().Duration; got != want {
		t.Fatalf("remote steer animation duration=%v, want %v", got, want)
	}
	ui.Advance(time.Second)
	if v.historyRowBounds[input.ID].H == 0 || !ui.HasText("正在执行命令") || !ui.HasText("复制回复") {
		t.Fatalf("remote client steer did not settle: %v", ui.Texts())
	}
}

func toolFooterRecording(t *testing.T, ui *n.Tester, name string) func(int) {
	t.Helper()
	if os.Getenv("SHIOJI_TOOL_FOOTER_RECORDING") == "" {
		return func(int) {}
	}
	return func(frame int) {
		saveNativeSkillImage(t, ui, fmt.Sprintf("tool-footer-%s-%03d.png", name, frame))
	}
}
