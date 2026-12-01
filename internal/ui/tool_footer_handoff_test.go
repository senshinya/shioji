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
			ui.Key(n.Cmd, n.KeyEnter)
			job := feedbackJob(t, v, "turn.steer")
			in := job.Input.(protocol.SteerInput).Input
			operation := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
			now := ui.Now()
			input := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Status: "sent", SentAt: &now, Final: true, Text: in.Text}
			body, _ := json.Marshal(operation)
			job.Apply(v.Model, body, nil)
			ui.Frame()
			if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &operation, Item: &input}); err != nil {
				t.Fatal(err)
			}
			ui.Frame()
			capture(1)
			if outgoing, ok := ui.Find("工具组运行状态"); !ok || math.Abs(float64(outgoing.Y-source.Y)) > 1 {
				t.Errorf("source dropped or moved in the first frame: before=%+v after=%+v", source, outgoing)
			}
			for frame := 2; frame <= 60; frame++ {
				ui.Advance(time.Second / 60)
				capture(frame)
				if tc.prose && frame == 5 && v.historyRowBounds[input.ID].H != 0 {
					t.Error("message entered before the reply info handoff")
				}
			}
			if v.historyRowBounds[input.ID].H == 0 || !ui.HasText("正在执行命令") {
				t.Fatal("message and relocated live status did not settle", ui.Texts())
			}
			if got := ui.HasText("复制回复"); got != tc.prose {
				t.Errorf("copy action present=%v, want %v", got, tc.prose)
			}
		})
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
