package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func asyncMotionTester(t *testing.T, m *app.Model, controller *app.Controller) (*mobileApp, *n.Tester) {
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	a.controller = controller
	a.stateWriter = app.NewStateWriter(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(a.stateWriter.Close)
	w := &mygo.Window{}
	a.chat = w
	a.windows[w] = true
	mounted := n.NewSignal(false)
	tester := n.NewTester(func() {
		n.Show(mounted.Get, func() {
			a.conversation(w, false)
		})
	}, 390, 810)
	tester.SetWindowActive(false)
	mounted.Set(true)
	a.refresh()
	tester.Frame()
	return a, tester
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

func findVisibleMobile(tester *n.Tester, text string) (n.Rect, bool) {
	var rect n.Rect
	found := false
	for _, node := range tester.Access().Nodes {
		if node.Label == text {
			rect = n.Rect{X: float32(node.Bounds.X), Y: float32(node.Bounds.Y), W: float32(node.Bounds.W), H: float32(node.Bounds.H)}
			found = true
		}
	}
	return rect, found
}

func TestAsyncAnswerMovesFromOptionIntoItsPendingMessage(t *testing.T) {
	m := app.NewModel()
	detail := asyncMotionFixture(m)
	a, tester := asyncMotionTester(t, m, app.NewController(""))
	tester.Advance(time.Second)
	if err := tester.Click(probeChoice); err != nil {
		t.Fatal(err)
	}
	tester.Advance(300 * time.Millisecond)
	source, ok := findVisibleMobile(tester, probeChoice)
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
	moving, ok := findVisibleMobile(tester, probeChoice)
	if !tester.HasText("正在提交答案") || !ok || moving.X <= source.X+4 {
		t.Fatalf("expected the selected value to move as a message before the worker receipt: source=%+v current=%+v present=%v texts=%v", source, moving, ok, tester.Texts())
	}
	reply := domain.Item{ID: "input:" + operation, Kind: "user", Order: 4, ReplyTo: "q", Text: probeChoice, Status: "sent", Final: true}
	if err := m.ApplyEvent(domain.Event{Type: "submission", Sequence: 2, SessionID: detail.Session.ID, Item: &reply,
		Operation: &domain.Operation{ID: operation, State: domain.OperationConfirmed}}); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	tester.Render()
	handedOff, ok := findVisibleMobile(tester, probeChoice)
	if !ok || handedOff.X < moving.X-2 || handedOff.X > moving.X+2 {
		t.Fatalf("worker confirmation restarted or moved the active flight: before=%+v after=%+v", moving, handedOff)
	}
	tester.Advance(350 * time.Millisecond)
	final, ok := findVisibleMobile(tester, probeChoice)
	if !ok || final.X <= moving.X+4 || !tester.HasText("已回答") || m.Drafts["session:s"] != "保留会话草稿" {
		t.Fatalf("answer did not settle in the right-aligned message after confirmation: moving=%+v final=%+v texts=%v", moving, final, tester.Texts())
	}
}

func TestRejectedAsyncAnswerReturnsToItsSelectedOption(t *testing.T) {
	m := app.NewModel()
	asyncMotionFixture(m)
	a, tester := asyncMotionTester(t, m, app.NewController(""))
	tester.Advance(time.Second)
	if err := tester.Click(probeChoice); err != nil {
		t.Fatal(err)
	}
	tester.Advance(300 * time.Millisecond)
	source, _ := findVisibleMobile(tester, probeChoice)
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
	a.refresh()
	tester.Frame()
	tester.Advance(380 * time.Millisecond)
	restored, ok := findVisibleMobile(tester, probeChoice)
	if !ok || restored.X != source.X || !tester.HasText("提交答案") || tester.HasText("正在提交答案") || m.Drafts["session:s"] != "保留会话草稿" {
		t.Fatalf("rejection did not restore the original form: source=%+v restored=%+v texts=%v", source, restored, tester.Texts())
	}
	if err := tester.Click("提交答案"); err != nil || len(m.Pending) != 1 {
		t.Fatalf("the restored selection cannot be sent again: %v, %s", err, m.Error)
	}
}
