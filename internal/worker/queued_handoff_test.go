package worker

import (
	"encoding/json"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestQueuedHarnessSwitch(t *testing.T) {
	alpha := &switchTestAdapter{id: "alpha", name: "Alpha", acceptsHandoff: true}
	beta := &switchTestAdapter{id: "beta", name: "Beta", acceptsHandoff: true}
	gamma := &switchTestAdapter{id: "gamma", name: "Gamma"}
	srv, ws := memoryWorker(t, alpha, beta, gamma)
	var sid string
	message := func(id, agent string) domain.Submission {
		return domain.Submission{OperationID: id, WorkspaceID: ws.ID, SessionID: sid, HarnessID: agent, Text: id, Config: domain.RunConfig{Model: agent + "-model", Permission: "default"}}
	}
	op, err := srv.submit(message("implement", "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	sid = op.SessionID
	awaitReceipt(t, srv, op.ID)
	waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if _, err = srv.enqueue(message("unsupported", "gamma")); err == nil {
		t.Fatal("unsupported handoff was queued")
	}
	// Enqueue through the public worker command while the current Agent is active.
	turn := domain.Turn{ID: "active", Status: domain.ExecutionRunning}
	emitTurn := func() {
		t.Helper()
		if err := srv.onEvent(domain.Event{SessionID: sid, Type: "turn", Turn: &turn}); err != nil {
			t.Fatal(err)
		}
	}
	emitTurn()
	work := domain.WorkActivity{ID: "agent", Kind: "agent", State: "running", TurnID: turn.ID}
	emitWork := func() {
		t.Helper()
		if err := srv.onEvent(domain.Event{SessionID: sid, Type: "work.upsert", Work: &work}); err != nil {
			t.Fatal(err)
		}
	}
	emitWork()
	review := message("review", "beta")
	body, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = srv.handle("turn.enqueue", body); err != nil {
		t.Fatal(err)
	}
	if _, err = srv.enqueue(review); err != nil {
		t.Fatal("duplicate receipt", err)
	}
	if _, err = srv.enqueue(message("repair", "alpha")); err != nil {
		t.Fatal(err)
	}
	q, err := srv.store.Queue(sid)
	if err != nil || q.Paused || len(q.Items) != 2 || q.Items[0].Input.HarnessID != "beta" || q.Items[1].Input.HarnessID != "alpha" {
		t.Fatalf("wrong queue %+v %v", q, err)
	}
	current, err := srv.store.SessionRecord(sid)
	if err != nil || current.HarnessID != "alpha" || current.Status != domain.ExecutionRunning {
		t.Fatal("preselection interrupted the current turn", current, err)
	}
	turn.Status = domain.ExecutionCompleted
	emitTurn()
	ids, err := srv.store.ReadyQueueSessions()
	if err != nil || len(ids) != 0 {
		t.Fatal("must wait for live work", ids, err)
	}
	if _, err = srv.changeQueue("queue.send", protocol.QueueInput{SessionID: sid, ID: review.OperationID, Revision: q.Revision, TurnID: work.TurnID}); err == nil {
		t.Fatal("cross-Agent steer accepted")
	}
	work.State = "completed"
	emitWork()
	for _, item := range q.Items {
		if receipt := awaitReceipt(t, srv, item.Input.OperationID); receipt.State != domain.OperationConfirmed {
			t.Fatal(receipt)
		}
	}
	d := waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if d.Session.HarnessID != "alpha" || d.Session.ThreadID != "thr-alpha-1" || len(d.Queue.Items) != 0 {
		t.Fatalf("unexpected final session %+v, queue %+v", d.Session, d.Queue)
	}
	for _, item := range q.Items {
		var notice, input int64
		for _, it := range d.Items {
			if it.ID == "switch:"+item.Input.OperationID {
				notice = it.Order
			}
			if it.ID == "input:"+item.Input.OperationID && it.Kind == "user" {
				input = it.Order
			}
		}
		if notice == 0 || notice >= input {
			t.Fatalf("switch notice %d should precede message %d", notice, input)
		}
	}
	for _, a := range []*switchTestAdapter{alpha, beta} {
		a.mu.Lock()
		last := a.receivedHandoffs[len(a.receivedHandoffs)-1]
		a.mu.Unlock()
		want := domain.HandoffModeFull
		if a == alpha {
			want = domain.HandoffModeDelta
		}
		if last == nil || last.Mode != want {
			t.Fatalf("wrong handoff for %s: %+v", a.id, last)
		}
	}
	beta.mu.Lock()
	beta.failStart = true
	beta.mu.Unlock()
	if _, err = srv.enqueue(message("failed", "beta")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		q, err = srv.store.Queue(sid)
		if err != nil {
			t.Fatal(err)
		}
		if q.Paused {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !q.Paused || len(q.Items) != 1 || q.Items[0].State != domain.QueueItemFailed || q.Items[0].Input.HarnessID != "beta" {
		t.Fatal("failed input not retained", q)
	}
	d = waitSwitchSessionStatus(t, srv, sid, domain.ExecutionFailed)
	if d.Session.HarnessID != "alpha" || d.Session.ThreadID != "thr-alpha-1" {
		t.Fatal("failed switch did not roll back", d.Session)
	}
	beta.mu.Lock()
	beta.failStart = false
	beta.mu.Unlock()
	retry, err := srv.changeQueue("queue.continue", protocol.QueueInput{SessionID: sid, Revision: q.Revision})
	if err != nil || len(retry.Items) != 1 || retry.Items[0].Input.OperationID == q.Items[0].Input.OperationID {
		t.Fatal("retry did not receive a fresh dispatch identity", retry, err)
	}
	if receipt := awaitReceipt(t, srv, retry.Items[0].Input.OperationID); receipt.State != domain.OperationConfirmed {
		t.Fatal(receipt)
	}
	d = waitSwitchSessionStatus(t, srv, sid, domain.ExecutionCompleted)
	if d.Session.HarnessID != "beta" || len(d.Queue.Items) != 0 {
		t.Fatal("retry lost its target", d.Session, d.Queue)
	}
}
