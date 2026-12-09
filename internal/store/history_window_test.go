package store_test

import (
	"encoding/json"
	"fmt"
	"os"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestHistoryWindowByteBudgetAndSourceFences(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "bounded-history", WorkspaceID: w.ID, Text: "question", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 120; i++ {
		_, err = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprint(i), Kind: "assistant", Text: strings.Repeat("body ", 4096), Final: true}})
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	if len(b) > 768<<10 || len(d.Items) >= 101 || d.Items[len(d.Items)-1].ID != "119" || !d.History.Older || d.History.Newer {
		t.Fatal("latest byte budget did not preserve the newest item", len(b), len(d.Items), d.History)
	}
	for _, q := range []domain.HistoryQuery{{SessionID: op.SessionID, Generation: "wrong-generation"}, {SessionID: op.SessionID, ThreadID: "wrong-source"}} {
		if _, err = s.SessionHistory(q); err == nil {
			t.Fatal("page accepted obsolete source", q)
		}
		if _, err = s.HistoryOutline(q); err == nil {
			t.Fatal("outline accepted obsolete source", q)
		}
		if _, err = s.HistoryMatches(domain.HistorySearchQuery{HistoryQuery: q, Query: "body"}); err == nil {
			t.Fatal("search accepted obsolete source", q)
		}
	}
	outline, err := s.HistoryOutline(domain.HistoryQuery{SessionID: op.SessionID, Limit: 1})
	if err != nil || len(outline.Prompts) != 1 || outline.Prompts[0].Text != "question" {
		t.Fatal(outline, err)
	}
}

func TestHistorySearchDoesNotAcquireTheExecutionStoreLock(t *testing.T) {
	// The test also checks a real WAL reader can run while writes are committed.
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "parallel-search", WorkspaceID: w.ID, Text: "needle", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 40; i++ {
			if _, e := s.HistoryMatches(domain.HistorySearchQuery{HistoryQuery: domain.HistoryQuery{SessionID: op.SessionID}, Query: "needle"}); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 40; i++ {
		if _, err = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprint(i), Kind: "assistant", Text: "ongoing"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHistoryWindowMeasuredPayload(t *testing.T) {
	if os.Getenv("SHIOJI_HISTORY_MEASURE") == "" {
		t.Skip("opt-in payload measurement")
	}
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "measure", WorkspaceID: w.ID, Text: "Review the long running task", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8000; i++ {
		_, err = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprint(i), Kind: "tool", Name: "go test ./internal/...", Text: strings.Repeat("fixture command output\n", 140), Final: true}})
		if err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	pages, bytes := 0, 0
	var cursor int64
	for {
		d, e := s.Session(op.SessionID, cursor, 100)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(d)
		pages++
		bytes += len(b)
		if !d.HasMore {
			break
		}
		cursor = d.Items[len(d.Items)-1].Order
	}
	oldTime := time.Since(start)
	start = time.Now()
	d, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	t.Logf("fixture=8001 records legacy=%d pages %d bytes %s latest=%d records %d bytes %s tool-total=%d", pages, bytes, oldTime, len(d.Items), len(b), time.Since(start), d.History.Groups[0].Count)
}

func TestHistoryBudgetRetainsThePromptAtItsFinalBoundary(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, e := s.Accept(domain.Submission{OperationID: "context", WorkspaceID: w.ID, Text: "earlier question", Config: domain.RunConfig{Model: "test"}})
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 110; i++ {
		item := domain.Item{ID: fmt.Sprint(i), Kind: "assistant", Text: strings.Repeat("output ", 8192), Final: true}
		if i == 40 {
			item.Kind = "user"
			item.Text = "correct current question"
		}
		if _, e = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); e != nil {
			t.Fatal(e)
		}
	}
	d, e := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID})
	if e != nil {
		t.Fatal(e)
	}
	if d.History.ContextID != "40" || d.Items[0].Text != "correct current question" || d.Items[len(d.Items)-1].ID != "109" {
		t.Fatal("trimming kept the earlier turn context", d.History)
	}
}

func TestHistoryOutlinePagesOnlyUserMetadata(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, e := s.Accept(domain.Submission{OperationID: "outline", WorkspaceID: w.ID, Text: "first", Config: domain.RunConfig{Model: "test"}})
	if e != nil {
		t.Fatal(e)
	}
	for i := 1; i < 4; i++ {
		if _, e = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprint(i), Kind: "user", Text: strings.Repeat("问", 200)}}); e != nil {
			t.Fatal(e)
		}
	}
	q := domain.HistoryQuery{SessionID: op.SessionID, Limit: 2}
	a, e := s.HistoryOutline(q)
	if e != nil || len(a.Prompts) != 2 || !a.Older || len([]rune(a.Prompts[0].Text)) != 120 {
		t.Fatal(a, e)
	}
	q.Before = a.Prompts[len(a.Prompts)-1].Order
	b, e := s.HistoryOutline(q)
	if e != nil || len(b.Prompts) != 2 || b.Older || b.Prompts[1].Text != "first" {
		t.Fatal(b, e)
	}
}

func TestHistoryOutlineExcludesFailedUserMessages(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, e := s.Accept(domain.Submission{OperationID: "outline-sent", WorkspaceID: w.ID, Text: "sent prompt", Config: domain.RunConfig{Model: "test"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "failed-steer", Kind: "user", Text: "undelivered steer", Status: "failed", Final: true}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "second-sent", Kind: "user", Text: "second sent", Status: "sent", Final: true}}); e != nil {
		t.Fatal(e)
	}
	out, e := s.HistoryOutline(domain.HistoryQuery{SessionID: op.SessionID, Limit: 10})
	if e != nil {
		t.Fatal(e)
	}
	if len(out.Prompts) != 2 {
		t.Fatalf("got %d outline prompts (%+v), want 2 (excluding failed)", len(out.Prompts), out.Prompts)
	}
	for _, p := range out.Prompts {
		if p.ID == "failed-steer" {
			t.Fatalf("failed user message leaked into HistoryOutline: %+v", out.Prompts)
		}
	}
}

func TestHistoryToolGroupSpansReasoningAndAutomaticApproval(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "reasoning-group", WorkspaceID: w.ID, Text: "check", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	apply := func(e domain.Event) domain.Event {
		t.Helper()
		got, err := s.Apply(op.SessionID, e)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	upsert := func(id, kind, presentation string) domain.Item {
		t.Helper()
		return *apply(domain.Event{Type: "item.upsert", Item: &domain.Item{
			ID: id, TurnID: "t", Kind: kind, Presentation: presentation,
			Text: id, Status: "completed", Final: true,
		}}).Item
	}
	first := upsert("first-thought", "activity", "reasoning")
	call := upsert("first-call", "tool", "files")
	middle := upsert("middle-thought", "reasoning", "")
	request := domain.PendingRequest{ID: "approval", TurnID: "t", ItemID: call.ID, Kind: "approval", Title: "Allow?", State: domain.RequestPending, Revision: 1}
	apply(domain.Event{Type: "request.open", Request: &request})
	request.State, request.Revision = domain.RequestResolved, 2
	resolved := apply(domain.Event{Type: "request.resolve", Request: &request, AutomaticallyApproved: true})
	if !domain.HistorySpacer(*resolved.Item) {
		t.Fatal("resolved approval should leave only the tool visible", resolved.Item)
	}
	upsert("second-call", "tool", "command")
	last := upsert("last-thought", "reasoning", "")
	upsert("status", "activity", "")
	separate := upsert("separate", "tool", "command")

	wantGroup := domain.HistoryToolGroup{ID: call.ID, TurnID: "t", First: first.Order, Last: last.Order, Count: 2}
	for _, around := range []string{first.ID, call.ID, middle.ID, last.ID} {
		page, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: around, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if got := page.History.Groups; len(got) != 1 || got[0] != wantGroup {
			t.Fatalf("page at %s lost its group: got=%+v want=%+v", around, got, wantGroup)
		}
	}
	summaryFromLeading, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: first.ID, SummaryOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := summaryFromLeading.History.Groups; len(got) != 1 || got[0] != wantGroup {
		t.Fatalf("SummaryOnly on leading reasoning = %+v, want %+v", got, wantGroup)
	}
	page, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: separate.ID, SummaryOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	want := domain.HistoryToolGroup{ID: separate.ID, TurnID: "t", First: separate.Order, Last: separate.Order, Count: 1}
	if got := page.History.Groups; len(got) != 1 || got[0] != want {
		t.Fatalf("activity without a presentation must split tool groups: got=%+v want=%+v", got, want)
	}

	apply(domain.Event{Type: "item.upsert", Item: &domain.Item{
		ID: "progress", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "Checking the result.", Final: true,
	}})
	next := upsert("after-progress", "tool", "command")
	page, err = s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: next.ID, SummaryOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	want = domain.HistoryToolGroup{ID: next.ID, TurnID: "t", First: next.Order, Last: next.Order, Count: 1}
	if got := page.History.Groups; len(got) != 1 || got[0] != want {
		t.Fatalf("commentary must split history tool groups: got=%+v want=%+v", got, want)
	}

	// A reasoning summary with no tool in its contiguous run remains standalone.
	standalone := *apply(domain.Event{Type: "item.upsert", Item: &domain.Item{
		ID: "standalone-thought", TurnID: "t2", Kind: "activity", Presentation: "reasoning",
		Text: "standalone", Status: "completed", Final: true,
	}}).Item
	alonePage, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: standalone.ID, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(alonePage.History.Groups) != 0 {
		t.Fatalf("standalone reasoning without tools must not form a group: %+v", alonePage.History.Groups)
	}
	if _, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: standalone.ID, SummaryOnly: true}); err == nil {
		t.Fatal("SummaryOnly on standalone reasoning without tools should fail")
	}
}

func TestHistoryToolGroupSpansCompactionAndKeepsStandaloneCompactionOut(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "compaction-group", WorkspaceID: w.ID, Text: "check", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	upsert := func(turnID, id, kind, presentation string) domain.Item {
		t.Helper()
		ev, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{
			ID: id, TurnID: turnID, Kind: kind, Presentation: presentation,
			Name: id, Status: "completed", Final: true,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return *ev.Item
	}
	lead := upsert("t", "lead-compact", "activity", "compaction")
	firstCall := upsert("t", "first-call", "tool", "files")
	mid := upsert("t", "mid-compact", "activity", "compaction")
	secondCall := upsert("t", "second-call", "tool", "command")
	tail := upsert("t", "tail-compact", "activity", "compaction")
	wantGroup := domain.HistoryToolGroup{ID: firstCall.ID, TurnID: "t", First: lead.Order, Last: tail.Order, Count: 2}
	for _, around := range []string{lead.ID, firstCall.ID, mid.ID, secondCall.ID, tail.ID} {
		page, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: around, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if got := page.History.Groups; len(got) != 1 || got[0] != wantGroup {
			t.Fatalf("page at %s lost its group: got=%+v want=%+v", around, got, wantGroup)
		}
	}
	summary, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: lead.ID, SummaryOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := summary.History.Groups; len(got) != 1 || got[0] != wantGroup {
		t.Fatalf("SummaryOnly on leading compaction = %+v, want %+v", got, wantGroup)
	}

	// Standalone compaction in a tool-free turn stays outside tool groups.
	solo := upsert("t-solo", "solo-compact", "activity", "compaction")
	alonePage, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: solo.ID, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(alonePage.History.Groups) != 0 {
		t.Fatalf("standalone compaction without tools must not form a group: %+v", alonePage.History.Groups)
	}
	if _, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: solo.ID, SummaryOnly: true}); err == nil {
		t.Fatal("SummaryOnly on standalone compaction without tools should fail")
	}
}

func TestHistoryToolGroupAndSearchIgnorePersistedBrowserCompleteDirectives(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "bc-group", WorkspaceID: w.ID, Text: "check", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	upsert := func(item domain.Item) domain.Item {
		t.Helper()
		ev, err := s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item})
		if err != nil {
			t.Fatal(err)
		}
		return *ev.Item
	}
	first := upsert(domain.Item{ID: "cua", TurnID: "t", Kind: "tool", Presentation: "mcp", Name: "cua_repl · js", Status: "completed", Final: true})
	upsert(domain.Item{ID: "bc", TurnID: "t", Kind: "assistant", Text: `::browser-complete{title="复现作者明细为空"}`, Status: "completed", Final: true})
	second := upsert(domain.Item{ID: "cmd", TurnID: "t", Kind: "tool", Presentation: "command", Name: "git grep", Status: "completed", Final: true})
	upsert(domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "找到原因了。", Status: "completed", Final: true})

	page, err := s.SessionHistory(domain.HistoryQuery{SessionID: op.SessionID, AroundID: first.ID, SummaryOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	wantGroup := domain.HistoryToolGroup{ID: first.ID, TurnID: "t", First: first.Order, Last: second.Order, Count: 2}
	if got := page.History.Groups; len(got) != 1 || got[0] != wantGroup {
		t.Fatalf("persisted browser-complete split history tool group: got=%+v want=%+v", got, wantGroup)
	}

	matches, err := s.HistoryMatches(domain.HistorySearchQuery{SessionID: op.SessionID, Query: "复现作者明细为空"})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches.Matches) != 0 {
		t.Fatalf("persisted browser-complete matched history search: %+v", matches.Matches)
	}
}

func TestHistoryMatchesReportsKindAndCountsOnlyTextMatches(t *testing.T) {
	s := open(t)
	w := workspace(t, s)
	op, err := s.Accept(domain.Submission{OperationID: "m1", WorkspaceID: w.ID, Text: "find needle once", Config: domain.RunConfig{Model: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	// Tool, reasoning, activity, and plan-proposal items must be excluded even when Text matches.
	for _, it := range []domain.Item{
		{
			ID:    "tool-meta",
			Kind:  "tool",
			Name:  "Read needle.go",
			Text:  "needle in tool body",
			Files: []domain.FileChange{{Path: "needle.go"}},
			Parts: []domain.ContentPart{{Kind: "text", Label: "needle", Text: "needle part"}},
			Final: true,
		},
		{
			ID:           "reason-1",
			Kind:         "reasoning",
			Presentation: "reasoning",
			Text:         "needle in reasoning",
			Final:        true,
		},
		{
			ID:           "activity-1",
			Kind:         "activity",
			Presentation: "reasoning",
			Text:         "needle in activity",
			Final:        true,
		},
		{
			ID:           "plan-1",
			Kind:         "assistant",
			Text:         "needle in plan proposal",
			PlanProposal: &domain.PlanProposal{Title: "Plan", Steps: []string{"step"}},
			Final:        true,
		},
	} {
		item := it
		if _, err = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	// Assistant with two text matches.
	if _, err = s.Apply(op.SessionID, domain.Event{Type: "item.upsert", Item: &domain.Item{
		ID:    "reply",
		Kind:  "assistant",
		Text:  "needle and needle",
		Final: true,
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.HistoryMatches(domain.HistorySearchQuery{HistoryQuery: domain.HistoryQuery{SessionID: op.SessionID}, Query: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Matches) != 2 {
		t.Fatalf("expected 2 text-backed matches, got %+v", got.Matches)
	}
	if got.Matches[0].Kind != "user" || got.Matches[0].Count != 1 {
		t.Fatalf("unexpected user match: %+v", got.Matches[0])
	}
	if got.Matches[1].ID != "reply" || got.Matches[1].Kind != "assistant" || got.Matches[1].Count != 2 {
		t.Fatalf("unexpected assistant match: %+v", got.Matches[1])
	}
}

