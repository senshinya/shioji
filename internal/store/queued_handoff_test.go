package store

import (
	"path/filepath"
	"testing"

	"shioji/internal/domain"
)

func TestQueuedHarnessSwitchRestart(t *testing.T) {
	for _, stage := range []string{"before delivery", "awaiting receipt"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.sqlite")
			db, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { db.Close() }()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			ws, err := db.CreateWorkspace("demo", []string{t.TempDir()})
			must(err)
			launch := domain.LaunchContext{DeviceID: db.DeviceID(), CWD: ws.Folders[0]}
			op, err := db.AcceptForHarness(domain.Submission{OperationID: "start", HarnessID: "a", WorkspaceID: ws.ID, Text: "start"}, "a", launch)
			must(err)
			sid := op.SessionID
			session, err := db.SessionRecord(sid)
			must(err)
			session.ThreadID = "thread-a"
			session.Status = domain.ExecutionCompleted
			_, err = db.Apply(sid, domain.Event{Type: "session", Session: &session})
			must(err)
			must(db.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "t1"))
			for _, agent := range []string{"b", "a"} {
				_, err = db.Enqueue(domain.Submission{OperationID: "queue-" + agent, SessionID: sid, WorkspaceID: ws.ID, HarnessID: agent, Text: agent})
				must(err)
			}
			q, err := db.Queue(sid)
			must(err)
			in := q.Items[0].Input
			if _, err = db.AcceptQueued(in, q.Revision); err == nil {
				t.Fatal("ordinary dispatch bypassed handoff")
			}
			if _, err = db.AcceptQueuedHarnessSwitch(in, q.Revision-1, false, "A", "B", launch); err == nil {
				t.Fatal("stale claim accepted")
			}
			_, err = db.AcceptQueuedHarnessSwitch(in, q.Revision, false, "A", "B", launch)
			must(err)
			if stage == "awaiting receipt" {
				target, err := db.SessionRecord(sid)
				must(err)
				target.ThreadID = "thread-b"
				must(db.BindPreparedInput(in.OperationID, target))
				must(db.BeginInputHandoff(in.OperationID))
			}
			db.Close()
			db, err = Open(path)
			must(err)
			must(db.Recover())
			d, err := db.Session(sid, 0, 100)
			must(err)
			if !d.Queue.Paused || len(d.Queue.Items) != 2 || d.Queue.Items[0].Input.OperationID != in.OperationID {
				t.Fatalf("lost queue: %+v", d.Queue)
			}
			if stage == "before delivery" {
				if d.Session.HarnessID != "a" || d.Session.ThreadID != "thread-a" || d.Queue.Items[0].State != domain.QueueItemFailed {
					t.Fatal("handoff did not roll back", d.Session, d.Queue)
				}
				return
			}
			if d.Queue.Items[0].State != domain.QueueItemUnknown {
				t.Fatal("missing uncertain claim", d.Queue)
			}
			if _, err = db.ContinueQueue(sid, d.Queue.Revision); err == nil {
				t.Fatal("unknown input allowed to replay")
			}
			_, err = db.Reconcile(sid, d.Session.Revision, domain.RecoveryHistory{Available: true, State: domain.SourceIdle, Inputs: map[string]string{"input:" + in.OperationID: "t2"}, Turns: []domain.Turn{{ID: "t2", Status: domain.ExecutionCompleted}}}, false)
			must(err)
			d, err = db.Session(sid, 0, 100)
			must(err)
			if !d.Queue.Paused || len(d.Queue.Items) != 1 || d.Queue.Items[0].Input.HarnessID != "a" || d.Session.HarnessID != "b" {
				t.Fatal("incorrect reconciliation", d.Queue, d.Session)
			}
			b, found, err := db.SessionHarnessBinding(sid, "b")
			must(err)
			if !found || b.ThreadID != "thread-b" {
				t.Fatal("missing target binding", b)
			}
			if _, pending, err := db.PendingHarnessSwitch(in.OperationID); err != nil || pending {
				t.Fatal("unresolved switch", err)
			}
		})
	}
}
