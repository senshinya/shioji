package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestLateCommandFailureDoesNotReplaceAnAcceptedSend(t *testing.T) {
	for _, home := range []bool{false, true} {
		t.Run(fmt.Sprintf("home=%v", home), func(t *testing.T) {
			v, ui, job := sendFixture(t, home)
			in := job.Input.(domain.Submission)
			id := in.SessionID
			if home {
				id = "created"
			}
			session := domain.Session{ID: id, WorkspaceID: in.WorkspaceID, Status: domain.ExecutionStarting, Config: in.Config}
			op := domain.Operation{ID: in.OperationID, SessionID: id, State: domain.OperationAccepted}
			item := domain.Item{ID: "input:" + in.OperationID, Kind: "user", Text: in.Text, Status: "dispatching", Final: true}
			ui.Advance(150 * time.Millisecond)
			if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: id, Session: &session, Operation: &op, Item: &item}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
			before, visible := ui.Find("用户消息气泡")
			composer, composerVisible := ui.Find("消息编辑器")
			motion := v.sent
			started := motion.started
			job.Apply(v.Model, nil, errors.New("command receipt lost"))
			v.Sync()
			ui.Render()
			if v.Model.UncertainSubmissions[in.OperationID] || ui.HasText("消息是否送达仍待确认") || ui.HasText("发送结果待核实") {
				t.Fatal("a late command error hid the owning worker's accepted receipt")
			}
			after, stillVisible := ui.Find("用户消息气泡")
			nextComposer, stillHasComposer := ui.Find("消息编辑器")
			if !visible || !stillVisible || before != after || !composerVisible || !stillHasComposer || composer != nextComposer || v.sent != motion || motion.started != started {
				t.Fatal("late command result changed native layout or restarted the send", before, after, composer, nextComposer)
			}
		})
	}
}

// A receipt may overtake the event stream or arrive after it. Neither ordering
// may remount the already visible status or restart the departing message.
func TestSendReceiptHandoffKeepsNativeRows(t *testing.T) {
	for _, home := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, reduced := range []bool{false, true} {
				for _, delay := range []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond, 900 * time.Millisecond} {
					for _, eventFirst := range []bool{false, true} {
						name := fmt.Sprintf("home=%v/dark=%v/reduced=%v/delay=%s/event-first=%v", home, dark, reduced, delay, eventFirst)
						t.Run(name, func(t *testing.T) {
							v, ui := readySendFixture(t, home)
							ui.SetDark(dark)
							ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
							job := sendFromFixture(t, v, ui)
							ui.Advance(delay)
							in := job.Input.(domain.Submission)
							id := in.SessionID
							if id == "" {
								id = "created"
							}
							session := domain.Session{ID: id, WorkspaceID: in.WorkspaceID, Status: domain.ExecutionRunning, Config: in.Config}
							ack, _ := json.Marshal(domain.Operation{ID: in.OperationID, SessionID: id, State: domain.OperationAccepted})
							accept := func() {
								if home && !eventFirst {
									v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, session)
								}
								job.Apply(v.Model, ack, nil)
								v.Sync()
								ui.Render()
							}
							if !eventFirst {
								accept()
							}
							before, _ := ui.Find("用户消息气泡")
							composer, _ := ui.Find("消息编辑器")
							copyBefore, _ := ui.Find("复制消息")
							editBefore, _ := ui.Find("修改并重新开始")
							motion := v.sent
							var started time.Time
							if motion != nil {
								started = motion.started
							}
							at := v.homeSend.sentAt.Add(time.Minute)
							item := domain.Item{ID: "input:" + in.OperationID, TurnID: "next-turn", Kind: "user", Text: in.Text, Status: "sent", SentAt: &at, Final: true}
							op := domain.Operation{ID: in.OperationID, SessionID: id, State: domain.OperationConfirmed}
							turn := domain.Turn{ID: "next-turn", Status: domain.ExecutionRunning}
							if home {
								// The coherent history load may already have established the
								// new detail before its live confirmation is delivered.
								v.Model.Details[id] = domain.SessionDetail{Session: session}
							}
							if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: id, Session: &session, Item: &item, Turn: &turn, Operation: &op}); err != nil {
								t.Fatal(err)
							}
							v.Sync()
							ui.Render()
							after, ok := ui.Find("用户消息气泡")
							nextComposer, _ := ui.Find("消息编辑器")
							copyAfter, _ := ui.Find("复制消息")
							editAfter, _ := ui.Find("修改并重新开始")
							if !ok || math.Abs(float64(after.Y-before.Y)) > 1 || math.Abs(float64(after.X-before.X)) > 1 || math.Abs(float64(nextComposer.Y-composer.Y)) > .01 ||
								math.Abs(float64(nextComposer.H-composer.H)) > .01 || nextComposer.X != composer.X || nextComposer.W != composer.W {
								t.Fatal("authoritative event moved the message or composer at the same animation time", before, after, composer, nextComposer)
							}
							if copyAfter != copyBefore || editAfter != editBefore {
								t.Fatal("receipt moved or reinserted the message action slots", copyBefore, copyAfter, editBefore, editAfter)
							}
							if key := v.toolArrivals.footerKeys["next-turn"]; key != "home-send-status:"+in.OperationID {
								t.Fatal("receipt remounted the visible waiting status", key)
							}
							if v.sent != nil && (v.sent != motion || v.sent.started != started) || delay < sentScrollDuration && v.sent == nil {
								t.Fatal("event restarted the send animation")
							}
							if eventFirst {
								accept()
								late, _ := ui.Find("用户消息气泡")
								if late != after {
									t.Fatal("late command receipt moved the authoritative message", after, late)
								}
							}
							for range 30 {
								ui.Advance(time.Second / 60)
								if !ui.HasText("进行中") || v.composerDocuments[v.Model.DraftKey()].doc.Text().String() != "" {
									t.Fatal("receipt caused a blank status or restored outgoing text")
								}
							}
						})
					}
				}
			}
		}
	}
}

func TestHomeConfirmationBeforeHistoryKeepsTheMovingPreview(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	ui.Advance(100 * time.Millisecond)
	in := job.Input.(domain.Submission)
	before, _ := ui.Find("用户消息气泡")
	session := domain.Session{ID: "created", WorkspaceID: in.WorkspaceID, Status: domain.ExecutionRunning, Config: in.Config}
	op := domain.Operation{ID: in.OperationID, SessionID: session.ID, State: domain.OperationConfirmed}
	if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: session.ID, Session: &session, Operation: &op}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Render()
	after, ok := ui.Find("用户消息气泡")
	if !ok || after != before || !ui.HasText("进行中") {
		t.Fatal("confirmation removed the preview before history arrived", before, after)
	}
	ui.Advance(200 * time.Millisecond)
	ui.Render() // Sample both sides of hydration at the same animation time.
	before, _ = ui.Find("用户消息气泡")
	item := domain.Item{ID: "input:" + in.OperationID, TurnID: "next-turn", Kind: "user", Text: in.Text, Final: true}
	v.Model.Details[session.ID] = domain.SessionDetail{Session: session, Items: []domain.Item{item}, Turns: []domain.Turn{{ID: "next-turn", Status: domain.ExecutionRunning}}}
	v.Sync()
	ui.Render()
	after, ok = ui.Find("用户消息气泡")
	if !ok || after != before {
		t.Fatal("history loading restarted the moving preview", before, after)
	}
}

func TestSameJournalReconnectKeepsNativeSendUntilReceipt(t *testing.T) {
	v, ui := readySendFixture(t, false)
	m := v.Model
	m.Snapshot.DeviceID, m.Snapshot.Generation = "device", "journal"
	job := sendFromFixture(t, v, ui)
	v.Sync()
	ui.Advance(100 * time.Millisecond)
	motion := v.sent
	if motion == nil {
		t.Fatal("send animation did not start")
	}
	started := motion.started
	before, shown := ui.Find("用户消息气泡")
	m.Connected, m.ConnectionEpoch = false, ""
	v.Sync()
	ui.Render()
	m.Connected, m.ConnectionEpoch = true, "second"
	v.Sync()
	ui.Render()
	in := job.Input.(domain.Submission)
	items := m.Details[in.SessionID]
	session := items.Session
	receipt := domain.Operation{ID: in.OperationID, SessionID: in.SessionID, State: domain.OperationConfirmed}
	item := domain.Item{ID: "input:" + in.OperationID, TurnID: "next-turn", Kind: "user", Text: in.Text, Status: "sent", Final: true}
	turn := domain.Turn{ID: "next-turn", Status: domain.ExecutionRunning}
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "submission", SessionID: in.SessionID, Session: &session, Item: &item, Turn: &turn, Operation: &receipt}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Render()
	after, stillShown := ui.Find("用户消息气泡")
	if !shown || !stillShown || before != after || v.sent != motion || v.sent.started != started {
		t.Fatal("same-journal reconnect moved the outgoing message or restarted the animation", before, after)
	}
}
