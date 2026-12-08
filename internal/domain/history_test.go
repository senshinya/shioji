package domain

import "testing"

func TestHistoryTurnAndMessageRestrictions(t *testing.T) {
	claudeCaps := HarnessCapabilities{Fork: true, Restart: true, AcceptsHandoff: true, CompactionTruncatesHistory: true}
	codexCaps := HarnessCapabilities{Fork: true, Restart: true, AcceptsHandoff: true}

	t1 := Turn{ID: "t1", Order: 1, Status: ExecutionCompleted, HarnessID: "claude"}
	t2 := Turn{ID: "t2", Order: 2, Status: ExecutionCompleted, HarnessID: "claude"}
	t3 := Turn{ID: "t3", Order: 3, Status: ExecutionInterrupted, HarnessID: "claude"}
	t4 := Turn{ID: "t4", Order: 4, Status: ExecutionCompleted, HarnessID: "codex"}
	detail := SessionDetail{
		Session: Session{ID: "s", HarnessID: "claude", ThreadID: "th"},
		Turns:   []Turn{t1, t2, t3, t4},
		Items: []Item{
			{ID: "u1", TurnID: "t1", Kind: "user", Status: "sent", Order: 1},
			{ID: "c1", TurnID: "t1", Kind: "activity", Presentation: "compaction", Status: "completed", Order: 2},
			{ID: "u2", TurnID: "t2", Kind: "user", Status: "sent", Order: 3},
			{ID: "u2-steer", TurnID: "t2", Kind: "user", Status: "sent", Order: 4},
			{ID: "u4", TurnID: "t4", Kind: "user", Status: "sent", Order: 5},
		},
		HistoryLoaded: true,
	}

	if got := detail.LatestCompactionOrder(); got != 1 {
		t.Fatalf("LatestCompactionOrder = %d, want 1", got)
	}
	if reason := detail.ForkTurnRestriction(t1, claudeCaps); reason == "" {
		t.Fatal("pre-compaction turn should be blocked from fork on compaction-truncating harness")
	}
	if reason := detail.ForkTurnRestriction(t1, codexCaps); reason != "" {
		t.Fatalf("codex should still allow pre-compaction fork, got %q", reason)
	}
	if reason := detail.ForkTurnRestriction(t2, claudeCaps); reason != "" {
		t.Fatalf("post-compaction completed turn should allow fork, got %q", reason)
	}
	if reason := detail.ForkTurnRestriction(t3, claudeCaps); reason == "" {
		t.Fatal("interrupted turn should be blocked from fork")
	}
	if reason := detail.ForkTurnRestriction(Turn{ID: "tc", Order: 5, Presentation: "compaction", Status: ExecutionCompleted}, claudeCaps); reason == "" {
		t.Fatal("compaction maintenance turn should be blocked from fork")
	}

	if reason := detail.EditItemRestriction(detail.Items[0], claudeCaps); reason == "" {
		t.Fatal("pre-compaction user message should be blocked from edit on compaction-truncating harness")
	}
	if reason := detail.EditItemRestriction(detail.Items[0], codexCaps); reason != "" {
		t.Fatalf("codex should allow pre-compaction edit, got %q", reason)
	}
	if reason := detail.EditItemRestriction(detail.Items[2], claudeCaps); reason != "" {
		t.Fatalf("first user message of post-compaction turn should allow edit, got %q", reason)
	}
	if reason := detail.EditItemRestriction(detail.Items[3], claudeCaps); reason == "" {
		t.Fatal("mid-turn steer message should be blocked from edit")
	}
	if reason := detail.EditItemRestriction(detail.Items[4], claudeCaps); reason == "" {
		t.Fatal("cross-harness user message should be blocked from edit")
	}

	// Off-window older page relies on CompactedThrough reported by the store.
	olderPage := SessionDetail{
		Session:          Session{ID: "s", HarnessID: "claude"},
		CompactedThrough: 10,
		Turns:            []Turn{{ID: "old", Order: 3, Status: ExecutionCompleted, HarnessID: "claude"}},
		Items:            []Item{{ID: "u-old", TurnID: "old", Kind: "user", Status: "sent", Order: 1}},
		HistoryLoaded:    true,
	}
	if olderPage.ForkTurnRestriction(olderPage.Turns[0], claudeCaps) == "" {
		t.Fatal("off-window pre-compaction turn was not blocked by CompactedThrough")
	}
	if olderPage.EditItemRestriction(olderPage.Items[0], claudeCaps) == "" {
		t.Fatal("off-window pre-compaction edit was not blocked by CompactedThrough")
	}
	if olderPage.CanForkSession(claudeCaps) {
		t.Fatal("loaded session with only pre-compaction turns should report CanForkSession=false")
	}
	unopened := SessionDetail{Session: Session{ID: "s"}}
	if !unopened.CanForkSession(claudeCaps) {
		t.Fatal("unopened session should defer fork eligibility until loaded")
	}
}
