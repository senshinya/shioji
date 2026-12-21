package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestAgentMenuDuringTurnAndAfterCompletion(t *testing.T) {
	for _, minor := range []int{protocol.SessionHarnessSwitchMinor, protocol.QueuedHarnessSwitchMinor} {
		m := layoutModel()
		m.WorkerMinor = minor
		m.Readiness = domain.Readiness{HarnessID: "alpha", Harnesses: []domain.HarnessInfo{
			{ID: "alpha", Name: "Alpha Agent", State: domain.RuntimeReady, Models: []domain.Model{{ID: "a", Default: true}}},
			{ID: "beta", Name: "Beta Agent", State: domain.RuntimeReady, Models: []domain.Model{{ID: "b", Default: true}}, Capabilities: domain.HarnessCapabilities{AcceptsHandoff: true}},
		}}
		sid := m.SessionID
		d := m.Details[sid]
		d.Session.HarnessID = "alpha"
		d.Session.Config = domain.RunConfig{Model: "a"}
		d.Session.Status = domain.ExecutionRunning
		m.Details[sid] = d
		for i, s := range m.Snapshot.Sessions {
			if s.ID == sid {
				m.Snapshot.Sessions[i] = d.Session
			}
		}
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1240, 820)
		v.Sync()
		ui.Advance(time.Second)
		click := func(label string) {
			t.Helper()
			if err := ui.Click(label); err != nil {
				t.Fatal(minor, label, err)
			}
			ui.Advance(400 * time.Millisecond)
		}
		click("运行配置")
		if minor < protocol.QueuedHarnessSwitchMinor {
			if m.CanSwitchHarness() {
				t.Fatal("legacy worker accepted active switch")
			}
			d.Session.Status = domain.ExecutionCompleted
			d.Session.Revision++
			if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, SessionID: sid, Session: &d.Session}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Advance(time.Second)
		}
		click("Agent")
		click("Beta Agent")
		if m.HarnessID() != "beta" || m.Config().Model != "b" {
			t.Fatal("failed to select target", minor, m.HarnessID())
		}
	}
}

func TestQueuedAgentLabelsFollowMessageOrder(t *testing.T) {
	v, ui := nativeQueueFixture()
	defer ui.Close()
	m := v.Model
	m.WorkerMinor = protocol.QueuedHarnessSwitchMinor
	m.Readiness.Harnesses = []domain.HarnessInfo{{ID: "alpha", Name: "Alpha"}, {ID: "beta", Name: "Beta"}}
	m.Snapshot.Sessions[0].HarnessID = "alpha"
	q := m.Queue()
	q.Revision++
	q.Items[0].Input.HarnessID = "beta"
	q.Items[1].Input.HarnessID = "alpha"
	m.SetQueue(q)
	v.Sync()
	if err := ui.Click("待发送 2"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	check := func(betaFirst bool) {
		t.Helper()
		b, first := ui.Find("Beta · Review the rotation code")
		a, second := ui.Find("Alpha · Add a small example")
		if !first || !second || (b.Y < a.Y) != betaFirst {
			t.Fatal("agent labels did not track queue items", ui.Texts())
		}
	}
	check(true)
	q.Items = []domain.QueueItem{q.Items[1], q.Items[0]}
	q.Revision++
	m.SetQueue(q)
	v.Sync()
	ui.Advance(time.Second)
	check(false)

	// Removing the only handoff should also update the surviving row.
	q.Items = q.Items[:1]
	q.Revision++
	m.SetQueue(q)
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("Add a small example") || ui.HasText("Alpha · Add a small example") {
		t.Fatal("same-agent queue still shows labels", ui.Texts())
	}
	// An unchanged queue can become cross-agent when the session switches.
	m.Snapshot.Sessions[0].HarnessID = "beta"
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("Alpha · Add a small example") {
		t.Fatal("missing label after handoff", ui.Texts())
	}
}
