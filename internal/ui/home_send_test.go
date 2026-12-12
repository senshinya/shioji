package ui

import (
	"encoding/json"
	"fmt"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strings"
	"testing"
	"time"
)

func TestHomeSendAnimatesBeforeWorkerReceipt(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	start, _ := ui.Find("消息编辑器")
	ui.Advance(100 * time.Millisecond)
	mid, _ := ui.Find("消息编辑器")
	if !ui.HasText("Explain a tree rotation.") || !ui.HasText("正在发送") {
		t.Fatal("click leaves the page waiting for remote initialization", ui.Texts())
	}
	if mid.Y <= start.Y+5 {
		t.Fatal("composer waits for the receipt before descending", start, mid)
	}
	in := job.Input.(domain.Submission)
	if v.Model.SessionID != "" || v.Model.Drafts["home"] != in.Text {
		t.Fatal("preview fabricated a session or discarded the authoritative draft")
	}
	ui.Advance(2 * time.Second)
	if !ui.HasText(in.Text) {
		t.Fatal("slow initialization outlived and removed the local input")
	}
	if len(v.Model.Snapshot.Sessions) != 1 {
		t.Fatal("presentation inserted a fabricated runtime session")
	}
}

func TestHomeSendUsesClickTimeUntilAuthoritativeMessageArrives(t *testing.T) {
	before := time.Now()
	v, ui, job := sendFixture(t, true)
	after := time.Now()
	in := job.Input.(domain.Submission)
	items := v.homeSendDetail(domain.SessionDetail{}).Items
	if len(items) != 1 || items[0].SentAt == nil {
		t.Fatal("pending first message has no send time")
	}
	sent := *items[0].SentAt
	if sent.Before(before) || sent.After(after) {
		t.Fatal("pending timestamp is not the time of submission", sent, before, after)
	}
	ui.Advance(2 * time.Minute)
	if got := v.homeSendDetail(domain.SessionDetail{}).Items[0].SentAt; got == nil || !got.Equal(sent) {
		t.Fatal("pending timestamp changed while waiting", got, sent)
	}
	if !ui.HasText("发送时间：" + sent.Local().Format("15:04")) {
		t.Fatal("pending timestamp is not displayed", ui.Texts())
	}
	id := acceptSend(t, v, job, false)
	confirmed := time.Date(2026, 11, 16, 11, 23, 0, 0, time.Local)
	v.Model.Details[id] = domain.SessionDetail{Session: domain.Session{ID: id}, Items: []domain.Item{{ID: "input:" + in.OperationID, Kind: "user", Text: in.Text, Status: "sent", TurnID: "turn", SentAt: &confirmed, Final: true}}}
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("发送时间：11:23") {
		t.Fatal("authoritative send time did not replace click time", ui.Texts())
	}
}

func TestHomeSendReceiptKeepsMessageActionSlots(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint("dark=", dark), func(t *testing.T) {
			v, ui, job := sendFixture(t, true, func(m *app.Model) {
				m.WorkerMinor = 12
				m.Readiness.Capabilities.Restart = true
			})
			ui.SetDark(dark)
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, fmt.Sprintf("home-send-pending-dark-%v.png", dark))
			edit, ok := ui.Find("修改并重新开始")
			if !ok {
				t.Fatal("pending message hides its edit action")
			}
			copy, _ := ui.Find("复制消息")
			stamp, stampOK := ui.Find("发送时间：" + v.homeSend.sentAt.Local().Format("15:04"))
			if !stampOK {
				t.Fatal("pending send time missing")
			}
			_ = ui.Click("修改并重新开始")
			if len(v.Model.HistoryEdits) != 0 || v.Model.Error != "" {
				t.Fatal("pending edit button is active", v.Model.Error)
			}
			if err := ui.Click("复制消息"); err != nil || ui.Clipboard() != job.Input.(domain.Submission).Text {
				t.Fatal("pending message cannot be copied", err)
			}
			id := acceptSend(t, v, job, false)
			ui.Frame()
			check := func(stage, stampLabel string) {
				t.Helper()
				current, ok := ui.Find("修改并重新开始")
				currentCopy, copyOK := ui.Find("复制消息")
				currentStamp, stampOK := ui.Find(stampLabel)
				if !ok || !copyOK || !stampOK || current != edit || currentCopy != copy || currentStamp != stamp {
					t.Fatal(stage+" moved the message actions", edit, current, copy, currentCopy)
				}
			}
			check("receipt before history", "发送时间："+v.homeSend.sentAt.Local().Format("15:04"))
			in := job.Input.(domain.Submission)
			sent := time.Date(2026, 11, 16, 11, 23, 0, 0, time.Local)
			v.Model.Details[id] = domain.SessionDetail{Session: domain.Session{ID: id}, Items: []domain.Item{{ID: "input:" + in.OperationID, Kind: "user", Text: in.Text, Status: "sent", TurnID: "turn", SentAt: &sent, Final: true}}}
			v.Sync()
			for range 30 {
				ui.Advance(time.Second / 60)
				check("authoritative history", "发送时间：11:23")
			}
			saveNativeSkillImage(t, ui, fmt.Sprintf("home-send-confirmed-dark-%v.png", dark))
			if err := ui.Click("修改并重新开始"); err != nil || v.Model.HistoryEdits[id].ItemID != "input:"+in.OperationID {
				t.Fatal("confirmed edit button did not become available", err, v.Model.Error)
			}
		})
	}
}

func TestWorkerAcceptanceStartsRealConversationBeforeHarnessConfirmation(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	in := job.Input.(domain.Submission)
	body, _ := json.Marshal(domain.Operation{ID: in.OperationID, SessionID: "accepted", State: "accepted"})
	v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, domain.Session{ID: "accepted", WorkspaceID: in.WorkspaceID, Status: domain.ExecutionStarting})
	job.Apply(v.Model, body, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(200 * time.Millisecond)
	if v.Model.SessionID != "accepted" || !ui.HasText(in.Text) || !ui.HasText("正在准备会话") {
		t.Fatal("worker receipt waits for harness confirmation", v.Model.SessionID, ui.Texts())
	}
	if v.Model.Drafts["home"] != in.Text || len(v.Model.Pending) != 1 {
		t.Fatal("worker acceptance prematurely confirmed delivery")
	}
	ui.Click("消息输入")
	ui.Type("next draft")
	ui.Key(0, n.KeyEnter)
	if len(v.Model.Pending) != 1 || v.Model.Error != "" {
		t.Fatal("preparation sent a second message", v.Model.Error)
	}
	// Confirmation must preserve independently edited next-turn content.
	v.Model.ApplyOperation(domain.Operation{ID: in.OperationID, SessionID: "accepted", State: "confirmed"})
	ui.Frame()
	if v.Model.Drafts["session:accepted"] != "next draft" {
		t.Fatal("confirmation lost the next draft")
	}
}

func TestHomeSendRejectionRestoresDraftAndDoesNotReplay(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	in := job.Input.(domain.Submission)
	ui.Advance(200 * time.Millisecond)
	job.Apply(v.Model, nil, &protocol.RemoteError{Message: "not sent"})
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if v.Model.Drafts["home"] != in.Text {
		t.Fatal("failed preview lost original draft")
	}
	for len(v.Controller.Jobs) > 0 {
		if next := <-v.Controller.Jobs; next.Method == "session.submit" {
			t.Fatal("failure replayed input")
		}
	}
}

func TestPendingHomeSendSurvivesReconnectWithoutReplayingInput(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	in := job.Input.(domain.Submission)
	ui.Advance(100 * time.Millisecond)
	v.Model.Connected = false
	v.Model.ConnectionEpoch = ""
	v.Sync()
	ui.Frame()
	ui.Advance(600 * time.Millisecond)
	if !ui.HasText(in.Text) || !ui.HasText("等待重新连接") {
		t.Fatal("disconnect discarded pending presentation", ui.Texts())
	}
	v.Model.Connected = true
	v.Model.ConnectionEpoch = "reconnected"
	v.Sync()
	ui.Frame()
	v.submit()
	for len(v.Controller.Jobs) > 0 {
		if next := <-v.Controller.Jobs; next.Method == "session.submit" {
			t.Fatal("reconnect resubmitted unknown input")
		}
	}
	if v.Model.Drafts["home"] != in.Text {
		t.Fatal("reconnect lost the durable draft")
	}
}

func TestLateWorkerReceiptDoesNotRestartCompletedHomeAnimation(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	ui.Advance(time.Second)
	before, _ := ui.Find("用户消息气泡")
	input := job.Input.(domain.Submission)
	ack, _ := json.Marshal(domain.Operation{ID: input.OperationID, SessionID: "late", State: "accepted"})
	v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, domain.Session{ID: "late", WorkspaceID: input.WorkspaceID, Status: domain.ExecutionStarting})
	job.Apply(v.Model, ack, nil)
	v.Sync()
	ui.Frame()
	after, _ := ui.Find("用户消息气泡")
	if before != after {
		t.Fatal("late acceptance moved a settled input", before, after)
	}
	v.Model.Details["late"] = domain.SessionDetail{Session: domain.Session{ID: "late"}, Items: []domain.Item{{ID: "input:" + input.OperationID, Kind: "user", Text: input.Text, Status: "dispatching", Final: true}}}
	v.Sync()
	ui.Frame()
	hydrated, _ := ui.Find("用户消息气泡")
	if hydrated != after {
		t.Fatal("history hydration moved a settled input", after, hydrated)
	}
}

func TestWorkerReceiptBeforeCatalogKeepsPreviewWithoutSelectingUnknownSession(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	in := job.Input.(domain.Submission)
	ack, _ := json.Marshal(domain.Operation{ID: in.OperationID, SessionID: "not-cataloged", State: "accepted"})
	job.Apply(v.Model, ack, nil)
	v.Sync()
	ui.Frame()
	if v.Model.SessionID != "" {
		t.Fatal("receipt selected a session before its owning-device catalog arrived")
	}
	if !ui.HasText("正在准备会话") || !ui.HasText(in.Text) {
		t.Fatal("waiting for catalog removed immediate feedback")
	}
	v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, domain.Session{ID: "not-cataloged", WorkspaceID: in.WorkspaceID, HarnessID: in.HarnessID, Status: domain.ExecutionStarting})
	v.Sync()
	ui.Frame()
	if v.Model.SessionID != "not-cataloged" {
		t.Fatal("authoritative catalog did not hand off the preview")
	}
}

func TestPreparingFooterHandsOffAtTheSamePosition(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	in := job.Input.(domain.Submission)
	session := domain.Session{ID: "ready", WorkspaceID: in.WorkspaceID, Status: domain.ExecutionStarting}
	v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, session)
	ack, _ := json.Marshal(domain.Operation{ID: in.OperationID, SessionID: session.ID, State: domain.OperationAccepted})
	job.Apply(v.Model, ack, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	before, ok := ui.Find("正在准备会话")
	if !ok {
		t.Fatal(ui.Texts())
	}
	item := domain.Item{ID: "input:" + in.OperationID, TurnID: "t", Kind: "user", Text: in.Text, Final: true, Status: "sent"}
	session.Status = domain.ExecutionRunning
	v.Model.Details[session.ID] = domain.SessionDetail{Session: session, Items: []domain.Item{item}, Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}}
	v.Model.ApplyOperation(domain.Operation{ID: in.OperationID, SessionID: session.ID, State: domain.OperationConfirmed})
	v.Sync()
	ui.Frame()
	after, ok := ui.Find("进行中")
	if !ok {
		t.Fatal("real running state disappeared during handoff", ui.Texts())
	}
	if before.X != after.X || before.Y != after.Y {
		t.Fatal("preparing and running footer do not share an anchor", before, after)
	}
}

func TestAcceptedHomeConversationKeepsManualReadingPosition(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	id := acceptSend(t, v, job, true)
	d := v.Model.Details[id]
	for i := 0; i < 40; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("reply-%d", i), Kind: "assistant", Text: strings.Repeat("Earlier answer. ", 12), Final: true})
	}
	v.Model.Details[id] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	ui.Scroll(n.Point{X: 800, Y: 350}, 0, -300)
	ui.Advance(300 * time.Millisecond)
	if v.lists[id].AtEnd() {
		t.Fatal("newly accepted conversation discards the reader's scroll state")
	}
	d.Items = append(d.Items, domain.Item{ID: "more", Kind: "assistant", Text: "Later answer.", Final: true})
	v.Model.Details[id] = d
	v.Sync()
	ui.Frame()
	ui.Advance(300 * time.Millisecond)
	if v.lists[id].AtEnd() {
		t.Fatal("a new reply forces the reader back to latest")
	}
}

func TestNewSessionReentryKeepsRunningIndicatorBeforeReply(t *testing.T) {
	t.Run("running-turn-before-reply", func(t *testing.T) {
		v, ui, job := sendFixture(t, true)
		in := job.Input.(domain.Submission)
		started := ui.Now()
		session := domain.Session{ID: "created", WorkspaceID: in.WorkspaceID, Status: domain.ExecutionRunning, Config: in.Config}
		op := domain.Operation{ID: in.OperationID, SessionID: session.ID, State: domain.OperationDispatched}
		// Deferred-receipt harnesses (Claude Code / Antigravity) emit the running turn
		// before CompleteInput attaches TurnID to the first user message.
		item := domain.Item{ID: "input:" + in.OperationID, Kind: "user", Text: in.Text, Status: "dispatching", Final: true, SentAt: &started}
		turn := domain.Turn{ID: "t1", Status: domain.ExecutionRunning, StartedAt: &started}
		v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, session)
		v.Model.Snapshot.Operations = append(v.Model.Snapshot.Operations, op)
		v.Model.Details[session.ID] = domain.SessionDetail{
			Session:       session,
			HistoryLoaded: true,
			Items:         []domain.Item{item},
			Turns:         []domain.Turn{turn},
		}
		ack, _ := json.Marshal(op)
		job.Apply(v.Model, ack, nil)
		v.Sync()
		ui.Frame()
		ui.Advance(200 * time.Millisecond)
		if v.Model.SessionID != session.ID || !ui.HasText("进行中") {
			t.Fatalf("missing indicator before switching away: sid=%q texts=%v", v.Model.SessionID, ui.Texts())
		}

		// Switch away to an existing session, clearing ephemeral homeSend state, then return.
		v.Model.SessionID = "s"
		v.Sync()
		ui.Frame()
		if v.homeSend != nil {
			t.Fatal("expected switching away to clear homeSend")
		}
		v.Model.SessionID = session.ID
		v.Sync()
		ui.Frame()
		ui.Advance(200 * time.Millisecond)
		saveNativeSkillImage(t, ui, "new-session-reentry-running-turn.png")
		if !ui.HasText("进行中") {
			t.Fatalf("lost in-progress indicator after switching away and back before reply: %v", ui.Texts())
		}
		if _, ok := ui.Find("运行时长"); !ok {
			t.Fatalf("missing elapsed clock for active turn after reentry: %v", ui.Texts())
		}
	})

	t.Run("starting-before-turn", func(t *testing.T) {
		v, ui, job := sendFixture(t, true)
		in := job.Input.(domain.Submission)
		sentAt := ui.Now()
		session := domain.Session{ID: "created", WorkspaceID: in.WorkspaceID, Status: domain.ExecutionStarting, Config: in.Config}
		op := domain.Operation{ID: in.OperationID, SessionID: session.ID, State: domain.OperationAccepted}
		item := domain.Item{ID: "input:" + in.OperationID, Kind: "user", Text: in.Text, Status: "dispatching", Final: true, SentAt: &sentAt}
		v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, session)
		v.Model.Snapshot.Operations = append(v.Model.Snapshot.Operations, op)
		v.Model.Details[session.ID] = domain.SessionDetail{
			Session:       session,
			HistoryLoaded: true,
			Items:         []domain.Item{item},
		}
		ack, _ := json.Marshal(op)
		job.Apply(v.Model, ack, nil)
		v.Sync()
		ui.Frame()
		ui.Advance(200 * time.Millisecond)
		if v.Model.SessionID != session.ID || !ui.HasText("正在准备会话") {
			t.Fatalf("missing preparation indicator before switching away: sid=%q texts=%v", v.Model.SessionID, ui.Texts())
		}

		// Switch away and back while runtime is still starting and no Turn exists yet.
		v.Model.SessionID = "s"
		v.Sync()
		ui.Frame()
		v.Model.SessionID = session.ID
		v.Sync()
		ui.Frame()
		ui.Advance(200 * time.Millisecond)
		saveNativeSkillImage(t, ui, "new-session-reentry-starting.png")
		before, ok := ui.Find("正在准备会话")
		if !ok {
			t.Fatalf("lost preparation indicator after switching away and back during startup: %v", ui.Texts())
		}

		// When the running turn arrives (still before reply content / input.TurnID),
		// it hands off in place to "进行中" with the elapsed clock.
		started := ui.Now()
		d := v.Model.Details[session.ID]
		d.Session.Status = domain.ExecutionRunning
		d.Turns = []domain.Turn{{ID: "t1", Status: domain.ExecutionRunning, StartedAt: &started}}
		v.Model.Details[session.ID] = d
		v.Sync()
		ui.Frame()
		ui.Advance(200 * time.Millisecond)
		after, ok := ui.Find("进行中")
		if !ok || before.X != after.X || before.Y != after.Y {
			t.Fatalf("turn start did not hand off in place from starting status: before=%+v after=%+v texts=%v", before, after, ui.Texts())
		}
		if _, ok := ui.Find("运行时长"); !ok {
			t.Fatalf("missing elapsed clock after turn started: %v", ui.Texts())
		}
		if ui.HasText("正在准备会话") {
			t.Fatalf("stale starting label remained alongside running turn: %v", ui.Texts())
		}
	})
}

func TestNewSessionReentryIndicatorBoundaries(t *testing.T) {
	t.Run("older-history-page-hides-live-footer", func(t *testing.T) {
		m := layoutModel()
		started := time.Now().Add(-5 * time.Second)
		d := m.Details["s"]
		d.Session.Status = domain.ExecutionRunning
		d.History = &domain.HistoryWindow{Newer: true, First: 1, Last: 1}
		d.Items = []domain.Item{{ID: "input:old", Kind: "user", Text: "earlier", Final: true, Order: 1}}
		d.Turns = []domain.Turn{{ID: "active", Status: domain.ExecutionRunning, StartedAt: &started}}
		m.Details["s"] = d
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1200, 820)
		if _, ok := ui.Find("回复信息"); ok {
			t.Fatalf("older history page should not render trailing live footer: %v", ui.Texts())
		}
	})

	t.Run("uncertain-or-failed-input-hides-starting-status", func(t *testing.T) {
		for _, kind := range []string{"uncertain", "failed", "rejected-op"} {
			t.Run(kind, func(t *testing.T) {
				m := layoutModel()
				d := m.Details["s"]
				d.Session.Status = domain.ExecutionStarting
				d.Turns = nil
				item := domain.Item{ID: "input:op1", Kind: "user", Text: "hello", Status: "dispatching", Final: true}
				if kind == "failed" {
					item.Status = "failed"
				}
				d.Items = []domain.Item{item}
				m.Details["s"] = d
				if kind == "uncertain" {
					m.UncertainSubmissions = map[string]bool{"op1": true}
				}
				if kind == "rejected-op" {
					m.Snapshot.Operations = []domain.Operation{{ID: "op1", SessionID: "s", State: domain.OperationRejected}}
				}
				v := New(m, nil, "")
				ui := n.NewTester(v.View, 1200, 820)
				if ui.HasText("正在准备会话") || ui.HasText("进行中") || ui.HasText("正在发送") {
					t.Fatalf("%s input must not show starting status: %v", kind, ui.Texts())
				}
			})
		}
	})

	t.Run("existing-session-second-message-reentry", func(t *testing.T) {
		m := layoutModel()
		started := time.Now().Add(-2 * time.Second)
		d := m.Details["s"]
		d.Session.Status = domain.ExecutionRunning
		d.Items = []domain.Item{
			{ID: "input:op1", TurnID: "t1", Kind: "user", Text: "first", Status: "sent", Final: true},
			{ID: "reply:1", TurnID: "t1", Kind: "assistant", Text: "answer", Final: true},
			{ID: "input:op2", Kind: "user", Text: "second", Status: "dispatching", Final: true},
		}
		d.Turns = []domain.Turn{
			{ID: "t1", Status: domain.ExecutionCompleted},
			{ID: "t2", Status: domain.ExecutionRunning, StartedAt: &started},
		}
		m.Details["s"] = d
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1200, 820)
		if !ui.HasText("进行中") {
			t.Fatalf("second message lost in-progress indicator after reentry: %v", ui.Texts())
		}
	})
}
