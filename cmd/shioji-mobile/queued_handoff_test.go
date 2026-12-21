//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileQueueKeepsEachAgentWithItsPrompt(t *testing.T) {
	session := domain.Session{ID: "s", HarnessID: "alpha", WorkspaceID: "w", Status: domain.ExecutionRunning}
	m := app.NewModel()
	m.SessionID, m.WorkspaceID, m.WorkerMinor = session.ID, session.WorkspaceID, protocol.QueuedHarnessSwitchMinor
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
	m.Readiness.Harnesses = []domain.HarnessInfo{
		{ID: "alpha", Name: "Alpha", Capabilities: domain.HarnessCapabilities{Steer: true}},
		{ID: "beta", Name: "Beta", Capabilities: domain.HarnessCapabilities{AcceptsHandoff: true}},
	}
	m.Details[session.ID] = domain.SessionDetail{Session: session, Queue: domain.QueueState{SessionID: session.ID, Revision: 1, Items: []domain.QueueItem{
		{ID: "review", Input: domain.Submission{SessionID: session.ID, WorkspaceID: "w", HarnessID: "beta", Text: "审查代码"}},
		{ID: "fix", Input: domain.Submission{SessionID: session.ID, WorkspaceID: "w", HarnessID: "alpha", Text: "修复问题"}},
	}}}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if a.draftTarget().harness != "beta" {
		t.Fatal("mobile editor still targets the live Agent")
	}
	editor := &mobileDraftEditor{model: m, target: a.draftTarget()}
	a.Sync()
	tt := ui.NewTester(func() { ui.Column().Children(func() { a.queue(nil, session, editor, &mobileRequest{}, false) }) }, 360, 640)
	defer tt.Close()
	tt.Advance(time.Second)
	beta, b := tt.Find("Beta")
	alpha, aok := tt.Find("Alpha")
	if !aok || !b || beta.Y >= alpha.Y || !tt.HasText("审查代码") || !tt.HasText("修复问题") {
		t.Fatal("missing queued Agent or prompt", tt.Texts())
	}
	q := m.Queue()
	q.Items = q.Items[1:]
	q.Revision++
	m.SetQueue(q)
	a.Sync()
	tt.Advance(time.Second)
	if tt.HasText("Alpha") || tt.HasText("Beta") || !tt.HasText("修复问题") {
		t.Fatal("same-agent queue used the draft Agent for comparison", tt.Texts())
	}
}
