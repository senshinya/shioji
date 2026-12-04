package worker

import (
	"context"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

type sideChatHarness struct {
	memoryHarness
	answer string
	seen   []harness.SideChatInput
}

type sideChatRuntime struct {
	*memoryRuntime
	owner *sideChatHarness
}

func (h *sideChatHarness) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	rt, err := h.memoryHarness.Start(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &sideChatRuntime{memoryRuntime: rt.(*memoryRuntime), owner: h}, nil
}

func (r *sideChatRuntime) RunSideChat(_ context.Context, input harness.SideChatInput) (string, error) {
	r.owner.seen = append(r.owner.seen, input)
	return r.owner.answer, nil
}

func TestSideChatReadOnlySnapshotDoesNotMutateSessionOrBlockActiveTurn(t *testing.T) {
	h := &sideChatHarness{
		memoryHarness: memoryHarness{id: "alpha"},
		answer:        "这个锁只保护 catalogStates，不会阻塞运行中的会话。",
	}
	s, ws := memoryWorker(t, h)

	op, err := s.store.Accept(domain.Submission{
		OperationID: domain.NewID(),
		WorkspaceID: ws.ID,
		HarnessID:   "alpha",
		Text:        "Explain how catalogStates locking works in worker.",
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.store.Session(op.SessionID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}

	// Run /btw while the main session's operation is still accepted/active.
	res, err := s.runSideChat(context.Background(), protocol.SideChatAskRequest{
		SessionID: op.SessionID,
		Question:  "catalogStates 的锁会阻塞运行中的会话吗？",
		History: []protocol.SideChatMessage{
			{Role: "user", Text: "之前提到哪一把锁？"},
			{Role: "assistant", Text: "runtimeMu。"},
		},
	})
	if err != nil {
		t.Fatalf("runSideChat failed: %v", err)
	}
	if res.Answer != h.answer || res.Revision != before.Session.Revision {
		t.Fatalf("unexpected side-chat result: %+v", res)
	}
	if len(h.seen) != 1 {
		t.Fatalf("expected 1 isolated sidechat call, got %d", len(h.seen))
	}
	if h.seen[0].Scope == nil || !strings.Contains(h.seen[0].ContextSnapshot, "catalogStates") {
		t.Fatalf("expected isolated Scope and context snapshot, got %+v", h.seen[0])
	}

	// Main session transcript, revision, and ThreadID must be completely untouched.
	after, err := s.store.Session(op.SessionID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if after.Session.Revision != before.Session.Revision || len(after.Items) != len(before.Items) || after.Session.ThreadID != before.Session.ThreadID {
		t.Fatalf("side-chat mutated main session: before=%+v after=%+v", before.Session, after.Session)
	}
}
