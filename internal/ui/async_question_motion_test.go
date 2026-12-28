package ui

import (
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func asyncMotionTester(_ *testing.T, m *app.Model, controller *app.Controller) (*View, *n.Tester) {
	v := New(m, controller, "")
	return v, n.NewTester(v.View, 980, 790)
}

const probeAfter = "后续消息作为位置参照"
const probeChoice = "只更新索引"

func asyncMotionFixture(m *app.Model) domain.SessionDetail {
	m.WorkspaceID, m.SessionID = "w", "s"
	m.Connected = true
	m.ConnectionEpoch = "test-connection"
	m.WorkerMinor = protocol.QuestionReplyMinor
	m.Sequence = 1
	m.Readiness = domain.Readiness{State: domain.RuntimeReady, Permissions: []string{"read-only"}, Models: []domain.Model{{ID: "sample", Default: true}}}
	m.Readiness.Harnesses = []domain.HarnessInfo{{ID: "codex", State: domain.RuntimeReady, Models: m.Readiness.Models}}
	s := domain.Session{ID: "s", WorkspaceID: "w", HarnessID: "codex", ThreadID: "th", Title: "问题过渡", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{{ID: "w", DeviceID: "dev", Name: "验收工作区"}}, Sessions: []domain.Session{s}}
	detail := domain.SessionDetail{Session: s, Sequence: 1, HistoryLoaded: true, History: &domain.HistoryWindow{First: 1, Last: 3}, Items: []domain.Item{
		{ID: "before", Kind: "user", Order: 1, Text: "怎么更新目录？", Status: "sent", Final: true},
		{ID: "ask", Kind: "assistant", Order: 2, Text: "这次如何更新？", Final: true, Questions: []domain.Question{{ID: "q", Text: "这次如何更新？", Custom: true, Options: []domain.Option{
			{Label: probeChoice, Description: "保留已有内容"}, {Label: "全部更新", Description: "重建模型和索引"}, {Label: "稍后更新", Description: "等当前任务结束"},
		}}}},
		{ID: "after", Kind: "assistant", Order: 3, Text: probeAfter, Final: true},
	}}
	m.Details["s"] = detail
	m.Drafts["session:s"] = "保留会话草稿"
	return detail
}

func findVisible(tester *n.Tester, text string) (n.Rect, bool) {
	for _, node := range tester.Access().Nodes {
		if node.Label == text {
			return n.Rect{X: float32(node.Bounds.X), Y: float32(node.Bounds.Y), W: float32(node.Bounds.W), H: float32(node.Bounds.H)}, true
		}
	}
	return n.Rect{}, false
}

func TestOpeningAnsweredAsyncQuestionSkipsFormExit(t *testing.T) {
	m := app.NewModel()
	detail := asyncMotionFixture(m)
	detail.Items = append(detail.Items, domain.Item{
		ID: "input:answer", Kind: "user", Order: 4, ReplyTo: "q", Text: probeChoice, Status: "sent", Final: true,
	})
	detail.History.Last = 4
	m.Details["s"] = detail
	_, tester := asyncMotionTester(t, m, app.NewController(""))
	defer tester.Close()

	for _, elapsed := range []time.Duration{0, 70 * time.Millisecond, 200 * time.Millisecond} {
		tester.Advance(elapsed)
		if !tester.HasText("已回答") || !tester.HasText(probeChoice) || tester.HasText("提交答案") || tester.HasText("全部更新") {
			t.Fatalf("answered history replayed the question form after advancing %v: %v", elapsed, tester.Texts())
		}
	}
}

func TestAsyncQuestionSelectionKeepsCardHeight(t *testing.T) {
	m := app.NewModel()
	detail := asyncMotionFixture(m)
	long := strings.Repeat("较长的单个备选答案", 10)
	detail.Items[1].Questions[0].Options[1].Label = long
	_, tester := asyncMotionTester(t, m, app.NewController(""))
	defer tester.Close()
	tester.Advance(time.Second)
	height := func() float32 {
		prompt, found := tester.Find(detail.Items[1].Questions[0].Text)
		next, visible := tester.Find(probeAfter)
		if !found || !visible {
			t.Fatal("missing question or following message")
		}
		return next.Y - prompt.Y
	}
	initial := height()
	for _, choice := range []string{long, probeChoice, "自定义答案", long} {
		if err := tester.Click(choice); err != nil {
			t.Fatal(err)
		}
		if choice == "自定义答案" {
			tester.Type("保留自定义草稿")
		}
		for range 14 {
			tester.Frame()
			if got := height(); got != initial {
				t.Fatalf("changing the selection resized the card: %.1f -> %.1f", initial, got)
			}
		}
	}
}

func TestAsyncQuestionSelectionDuringArrivalKeepsNextQuestionInPlace(t *testing.T) {
	m := app.NewModel()
	detail := asyncMotionFixture(m)
	detail.Items[0].Text = strings.Repeat("之前的对话\n", 36)
	questions := detail.Items[1].Questions
	questions = append(questions, domain.Question{ID: "next", Text: "还需要备份吗？", Custom: true})
	detail.Items[1].Questions = questions
	initial := detail
	initial.Items = detail.Items[:1]
	initial.History = &domain.HistoryWindow{First: 1, Last: 1}
	m.Details["s"] = initial
	v, tester := asyncMotionTester(t, m, app.NewController(""))
	defer tester.Close()
	tester.Advance(time.Second)
	m.Details["s"] = detail
	v.Sync()
	tester.Advance(150 * time.Millisecond)
	spacing := func() float32 {
		first, ok := tester.Find(questions[0].Text)
		next, visible := tester.Find(questions[1].Text)
		if !ok || !visible {
			t.Fatal("expected both question prompts")
		}
		return next.Y - first.Y
	}
	before := spacing()
	if err := tester.Click(probeChoice); err != nil {
		t.Fatal(err)
	}
	for frame := range 24 {
		if got := spacing(); got < before-0.5 || got > before+0.5 {
			t.Fatalf("question spacing changed at frame %d: %.2f -> %.2f", frame, before, got)
		}
		tester.Frame()
	}
}

func TestRunningAsyncQuestionFirstChoiceKeepsBottomBorder(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := app.NewModel()
		d := asyncMotionFixture(m)
		m.Readiness.Harnesses[0].Capabilities.Steer = true
		d.Session.Status = domain.ExecutionRunning
		m.Snapshot.Sessions[0] = d.Session
		d.Turns = []domain.Turn{{ID: "turn", Status: domain.ExecutionRunning}}
		d.Items = d.Items[:2]
		d.History.Last = 2
		d.Items[0].Text = strings.Repeat("之前的对话\n", 36)
		d.Items[0].TurnID, d.Items[1].TurnID = "turn", "turn"
		d.Items[1].Questions[0].Options = []domain.Option{{Label: "继续"}, {Label: "稍后处理"}}
		m.Details["s"] = d
		_, ui := asyncMotionTester(t, m, app.NewController(""))
		defer ui.Close()
		ui.SetScale(2)
		ui.SetDark(dark)
		ui.Advance(time.Second)

		submit, ok := ui.AccessNamed("提交答案")
		if !ok || !submit.Disabled || !m.CanReplyToQuestion("s", "th") {
			t.Fatal("expected a running turn waiting for a choice")
		}
		// Sample the painted edge below the 10 DIP inset, away from the button.
		x := int(2 * (submit.Bounds.X - 20))
		y := int(2 * (submit.Bounds.Y + submit.Bounds.H + 10))
		before := ui.Image()
		if before.RGBAAt(x, y) == before.RGBAAt(x, y-2) {
			t.Fatal("missing bottom border")
		}
		for _, choice := range []string{"继续", "稍后处理"} {
			if err := ui.Click(choice); err != nil {
				t.Fatal(err)
			}
			status, visible := ui.Find("将提交预设「" + choice + "」")
			if !visible || status.X+status.W != submit.Bounds.X-8 {
				t.Fatalf("selection status did not fill the reserved space: %+v", status)
			}
			for frame := range 16 {
				button, found := ui.AccessNamed("提交答案")
				if !found || button.Disabled || button.Bounds != submit.Bounds {
					t.Fatalf("unexpected submit button at frame %d: %+v", frame, button)
				}
				img := ui.Image()
				for row := y - 2; row <= y+3; row++ {
					if img.RGBAAt(x, row) != before.RGBAAt(x, row) {
						t.Fatalf("bottom border changed at frame %d, dark=%v, choice=%s", frame, dark, choice)
					}
				}
				ui.Frame()
			}
		}
	}
}

func TestAsyncAnswerCollapseAtTranscriptEndDoesNotReverse(t *testing.T) {
	for _, multi := range []bool{false, true} {
		name := "single"
		if multi {
			name = "multiple"
		}
		t.Run(name, func(t *testing.T) {
			m := app.NewModel()
			detail := asyncMotionFixture(m)
			detail.Items[0].Text = strings.Repeat("较早的会话内容\n", 36)
			detail.Items[1].Questions[0].MultiSelect = multi
			_, tester := asyncMotionTester(t, m, app.NewController(""))
			defer tester.Close()
			tester.Advance(time.Second)
			if err := tester.Click(probeChoice); err != nil {
				t.Fatal(err)
			}
			if multi {
				if err := tester.Click("全部更新"); err != nil {
					t.Fatal(err)
				}
			}
			tester.Advance(300 * time.Millisecond)
			position := func(text string) float32 {
				r, ok := tester.Find(text)
				if !ok {
					t.Fatalf("missing %q", text)
				}
				return r.Y
			}
			prompt := detail.Items[1].Questions[0].Text
			top, below := position(prompt), position(probeAfter)
			if err := tester.Click("提交答案"); err != nil {
				t.Fatal(err)
			}
			for frame := range 22 {
				tester.Frame()
				nextTop, nextBelow := position(prompt), position(probeAfter)
				if nextTop < top-1 || nextBelow > below+1 {
					t.Fatalf("answer card reversed at frame %d: prompt %.1f -> %.1f, next row %.1f -> %.1f", frame, top, nextTop, below, nextBelow)
				}
				top, below = nextTop, nextBelow
			}
			if !tester.HasText("正在提交答案") || tester.HasExactText("提交答案") {
				t.Fatal("question did not collapse")
			}
		})
	}
}

func TestAsyncAnswerMovesFromOptionIntoItsPendingMessage(t *testing.T) {
	m := app.NewModel()
	detail := asyncMotionFixture(m)
	v, tester := asyncMotionTester(t, m, app.NewController(""))
	tester.Advance(time.Second)
	if err := tester.Click(probeChoice); err != nil {
		t.Fatal(err)
	}
	tester.Advance(300 * time.Millisecond)
	source, ok := findVisible(tester, probeChoice)
	if !ok {
		t.Fatal("selected option is missing")
	}
	if err := tester.Click("提交答案"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	var operation string
	for id := range m.Pending {
		operation = id
	}
	if operation == "" {
		t.Fatalf("no pending answer: %s", m.Error)
	}
	tester.Advance(70 * time.Millisecond)
	// Sample both sides of the receipt on the same frame clock.
	tester.Render()
	moving, ok := findVisible(tester, probeChoice)
	if !tester.HasText("正在提交答案") || !ok || moving.X <= source.X+4 {
		t.Fatalf("expected the selected value to move as a message before the worker receipt: source=%+v current=%+v present=%v texts=%v", source, moving, ok, tester.Texts())
	}
	reply := domain.Item{ID: "input:" + operation, Kind: "user", Order: 4, ReplyTo: "q", Text: probeChoice, Status: "sent", Final: true}
	if err := m.ApplyEvent(domain.Event{Type: "submission", Sequence: 2, SessionID: detail.Session.ID, Item: &reply,
		Operation: &domain.Operation{ID: operation, State: domain.OperationConfirmed}}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	tester.Render()
	handedOff, ok := findVisible(tester, probeChoice)
	if !ok || handedOff.X < moving.X-2 || handedOff.X > moving.X+2 {
		t.Fatalf("worker confirmation restarted or moved the active flight: before=%+v after=%+v", moving, handedOff)
	}
	tester.Advance(350 * time.Millisecond)
	final, ok := findVisible(tester, probeChoice)
	if !ok || final.X <= moving.X+4 || !tester.HasText("已回答") || m.Drafts["session:s"] != "保留会话草稿" {
		t.Fatalf("answer did not settle in the right-aligned message after confirmation: moving=%+v final=%+v texts=%v", moving, final, tester.Texts())
	}
}

func TestRejectedAsyncAnswerReturnsToItsSelectedOption(t *testing.T) {
	m := app.NewModel()
	asyncMotionFixture(m)
	v, tester := asyncMotionTester(t, m, app.NewController(""))
	tester.Advance(time.Second)
	if err := tester.Click(probeChoice); err != nil {
		t.Fatal(err)
	}
	tester.Advance(300 * time.Millisecond)
	source, _ := tester.Find(probeChoice)
	if err := tester.Click("提交答案"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(70 * time.Millisecond)
	if len(m.Pending) != 1 {
		t.Fatalf("expected one pending reply, got %d", len(m.Pending))
	}
	for _, in := range m.Pending {
		m.Reject(in, "答案未送达")
	}
	v.Sync()
	tester.Frame()
	tester.Advance(380 * time.Millisecond)
	restored, ok := tester.Find(probeChoice)
	if !ok || restored.X != source.X || !tester.HasText("提交答案") || tester.HasText("正在提交答案") || m.Drafts["session:s"] != "保留会话草稿" {
		t.Fatalf("rejection did not restore the original form: source=%+v restored=%+v texts=%v", source, restored, tester.Texts())
	}
	if v.submissionFailure() == nil {
		t.Fatal("missing notification for the rejected answer")
	}
	if err := tester.Click("提交答案"); err != nil || len(m.Pending) != 1 {
		t.Fatalf("the restored selection cannot be sent again: %v, %s", err, m.Error)
	}
	for operation := range m.Pending {
		reply := domain.Item{ID: "input:" + operation, Kind: "user", Order: 4, ReplyTo: "q", Text: probeChoice, Status: "sent", Final: true}
		if err := m.ApplyEvent(domain.Event{Type: "submission", Sequence: 2, SessionID: m.SessionID, Item: &reply,
			Operation: &domain.Operation{ID: operation, State: domain.OperationConfirmed}}); err != nil {
			t.Fatal(err)
		}
	}
	v.Sync()
	tester.Frame()
	tester.Advance(450 * time.Millisecond)
	if v.submissionFailure() != nil || tester.HasText("答案未提交") || !tester.HasText("已回答") {
		t.Fatalf("stale failure after retry: notice=%+v texts=%v", v.submissionFailure(), tester.Texts())
	}
}

func TestAsyncAnswerStaysCollapsedWhenReceiptOvertakesJournal(t *testing.T) {
	for _, mode := range app.ProcessModes {
		t.Run(string(mode), func(t *testing.T) {
			m := app.NewModel()
			d := asyncMotionFixture(m)
			m.Preferences.ProcessMode = mode
			m.Readiness.Harnesses[0].Capabilities.Steer = true
			d.Session.Status = domain.ExecutionRunning
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}
			d.Items = d.Items[:2]
			d.History.Last = 2
			d.Items[0].TurnID, d.Items[1].TurnID = "t", "t"
			m.Snapshot.Sessions[0], m.Details["s"] = d.Session, d
			v, ui := asyncMotionTester(t, m, app.NewController(""))
			defer ui.Close()
			ui.Advance(time.Second)
			for _, label := range []string{probeChoice, "提交答案"} {
				if err := ui.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			ui.Advance(350 * time.Millisecond)
			if len(m.Pending) != 1 || !ui.HasText("正在提交答案") {
				t.Fatal("missing pending answer")
			}
			var op domain.Operation
			for id := range m.Pending {
				op = domain.Operation{ID: id, SessionID: "s", Kind: "steer", State: domain.OperationConfirmed}
			}
			// A receipt lookup settles Pending independently of the event stream.
			m.ApplyOperation(op)
			v.Sync()
			for range 24 {
				ui.Frame()
				if ui.HasExactText("提交答案") || ui.HasText("全部更新") {
					t.Fatal("form reopened between confirmation and the first journal row")
				}
			}
			prompt := d.Items[1].Questions[0].Text
			visible := mode == app.ProcessFull
			if ui.HasText(prompt) != visible || ui.HasText("已回答") != visible {
				t.Fatalf("unexpected settled question in %s: %v", mode, ui.Texts())
			}

			// The older dispatching row must not bring a folded card back.
			answer := domain.Item{ID: "input:" + op.ID, Kind: "user", ReplyTo: "q", TurnID: "t", Order: 3, Text: probeChoice, Status: "dispatching", Final: true}
			accepted := op
			accepted.State = domain.OperationAccepted
			sent := answer
			sent.Status = "sent"
			for _, event := range []domain.Event{
				{Type: "submission", Operation: &accepted, Item: &answer},
				{Type: "operation", Operation: &op},
				{Type: "item.upsert", Item: &sent},
			} {
				event.SessionID, event.Sequence = "s", m.Sequence+1
				if err := m.ApplyEvent(event); err != nil {
					t.Fatal(err)
				}
				v.Sync()
				for range 20 {
					ui.Frame()
					if ui.HasText(prompt) != visible || ui.HasText("已回答") != visible || !ui.HasText(probeChoice) {
						t.Fatalf("answer regressed after %s: %v", event.Type, ui.Texts())
					}
				}
				if event.Item != nil && m.Details["s"].Items[2].Status != event.Item.Status {
					t.Fatal("presentation changed the stored answer status")
				}
			}
		})
	}
}
