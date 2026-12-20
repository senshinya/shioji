package mobileclient

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestConversationItemsHideRoutineMCPStartupHistory(t *testing.T) {
	var detail domain.SessionDetail
	for _, status := range []string{"running", "completed", "interrupted", "failed"} {
		detail.Items = append(detail.Items, domain.Item{ID: status, Kind: "activity", Status: status,
			SystemNotice: &domain.SystemNotice{Category: "mcp_startup"}})
	}
	detail.Items = append(detail.Items, domain.Item{ID: "login", Kind: "activity", Status: "completed",
		SystemNotice: &domain.SystemNotice{Category: "mcp_signin"}})
	items := ConversationItems(detail)
	if len(items) != 2 || items[0].ID != "failed" || items[1].ID != "login" {
		t.Fatalf("unexpected visible notices: %+v", items)
	}
}

func TestToolDisclosureWaitsForVisibleContentAndHonorsManualReopen(t *testing.T) {
	var timeline ToolTimeline
	detail := domain.SessionDetail{Turns: []domain.Turn{
		{ID: "closed", Status: domain.ExecutionCompleted}, {ID: "current", Status: domain.ExecutionRunning},
	}}
	detail.Items = []domain.Item{
		{ID: "old-tool", TurnID: "closed", Kind: "tool", Final: true},
		{ID: "prompt", TurnID: "current", Kind: "user", Text: "verify"},
		{ID: "first", TurnID: "current", Kind: "tool", ActivityOrder: 5},
	}
	groups := func() map[int]ToolGroup {
		items := ConversationItems(detail)
		return timeline.Groups(items, TranscriptRows(items, detail.Turns, true, nil), detail, true, false)
	}
	initial := groups()
	if initial[0].Open || !initial[2].Open || !initial[2].Live {
		t.Fatalf("opening a session did not fold history and expand only current tools: %+v", initial)
	}
	key := initial[2].Key
	detail.Items[2].Final = true
	detail.Items = append(detail.Items,
		domain.Item{ID: "empty-reasoning", TurnID: "current", Kind: "activity", Presentation: "reasoning"},
		domain.Item{ID: "empty-output", TurnID: "current", Kind: "assistant"},
		domain.Item{ID: "next", TurnID: "current", Kind: "tool", ActivityOrder: 6},
	)
	if got := groups()[2]; !got.Open || got.Key != key || got.Count != 2 || !got.Live {
		t.Fatalf("completion, invisible entries and append changed the group: %+v", got)
	}
	detail.Items = append(detail.Items, domain.Item{ID: "late", TurnID: "closed", Kind: "tool", ActivityOrder: 10, Final: true})
	if got := groups()[2]; !got.Open || !got.Live {
		t.Fatalf("old output reclaimed active status or folded the tools: %+v", got)
	}
	detail.Items = append(detail.Items, domain.Item{ID: "reply", TurnID: "current", Kind: "assistant", ActivityOrder: 7, Text: "here it is"})
	if got := groups()[2]; got.Open || got.Live {
		t.Fatalf("visible reply did not take over and fold the group: %+v", got)
	}
	timeline.Toggle(key)
	detail.Items[len(detail.Items)-1].Text += " with details"
	if got := groups()[2]; !got.Open || got.Live {
		t.Fatalf("reply updates overwrote manual disclosure: %+v", got)
	}
}

func TestSteeringDoesNotFoldThePreviousRunningToolGroup(t *testing.T) {
	var timeline ToolTimeline
	detail := domain.SessionDetail{Turns: []domain.Turn{{ID: "turn", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "prompt", Kind: "user", TurnID: "turn", Status: "sent"},
		{ID: "tool", Kind: "tool", TurnID: "turn", Status: "running"},
	}}
	group := func() ToolGroup {
		return timeline.Groups(detail.Items, TranscriptRows(detail.Items, detail.Turns, true, nil), detail, true, false)[1]
	}
	before := group()
	if !before.Open || !before.Live {
		t.Fatalf("fixture must show live tool details: %+v", before)
	}
	detail.Items = append(detail.Items, domain.Item{ID: "steer", Kind: "user", TurnID: "turn", Status: "dispatching"})
	if waiting := group(); !waiting.Open || !waiting.Live || waiting.Key != before.Key {
		t.Fatalf("a dispatching steer moved live progress out of its tool group: %+v", waiting)
	}
	detail.Items[2].Status = "sent"
	if after := group(); !after.Open || after.Live || after.Key != before.Key {
		t.Fatalf("steering closed the outgoing tool details or kept their live status: %+v", after)
	}
}

func TestToolDisclosurePreservesHistoryGroupIdentityAcrossLoadedPages(t *testing.T) {
	var timeline ToolTimeline
	turn := domain.Turn{ID: "turn", Status: domain.ExecutionCompleted}
	tail := domain.Item{ID: "tail", Kind: "tool", TurnID: turn.ID, Order: 4, Final: true}
	detail := domain.SessionDetail{
		Turns: []domain.Turn{turn}, Items: []domain.Item{tail},
		History: &domain.HistoryWindow{First: 4, Last: 4, Older: true, Groups: []domain.HistoryToolGroup{{ID: "scope", TurnID: turn.ID, First: 1, Last: 4, Count: 2, Issues: 1}}},
	}
	groups := func() map[int]ToolGroup {
		return timeline.Groups(detail.Items, TranscriptRows(detail.Items, detail.Turns, false, detail.History), detail, false, false)
	}
	group := groups()[0]
	if group.Open || !group.Ended || group.Count != 2 {
		t.Fatalf("loaded group did not use its whole-history metadata: %+v", group)
	}
	timeline.Toggle(group.Key)
	detail.Items = append([]domain.Item{{ID: "earlier", Kind: "tool", TurnID: turn.ID, Order: 1, Final: true}}, tail)
	detail.History.First, detail.History.Older = 1, false
	if got := groups()[0]; got.Key != group.Key || !got.Open {
		t.Fatalf("loading earlier calls reset the disclosure: %+v", got)
	}
}

func TestToolGroupOutcomeUsesOnlyKnownCalls(t *testing.T) {
	var timeline ToolTimeline
	turn := domain.Turn{ID: "turn", Status: domain.ExecutionCompleted}
	items := []domain.Item{
		{ID: "first", TurnID: turn.ID, Kind: "tool", Status: "completed", Order: 1, Final: true},
		{ID: "last", TurnID: turn.ID, Kind: "tool", Status: "completed", Order: 2, Final: true},
	}
	groups := func(window *domain.HistoryWindow) ToolGroup {
		detail := domain.SessionDetail{Items: items, Turns: []domain.Turn{turn}, History: window}
		return timeline.Groups(items, TranscriptRows(items, detail.Turns, false, detail.History), detail, false, false)[0]
	}
	if got := groups(nil); got.Outcome != ToolGroupCompleted {
		t.Fatalf("confirmed calls did not report completion: %+v", got)
	}
	turn.Status = domain.ExecutionRunning
	if got := groups(nil); got.Outcome != "" {
		t.Fatalf("the unsealed tool tail reported completion before the turn moved on: %+v", got)
	}
	items = append(items, domain.Item{ID: "reply", TurnID: turn.ID, Kind: "assistant", Text: "done"})
	if got := groups(nil); got.Outcome != ToolGroupCompleted {
		t.Fatalf("visible reply did not seal the completed group: %+v", got)
	}
	items = items[:2]
	turn.Status = domain.ExecutionCompleted
	items[1].Status = "unknown"
	if got := groups(nil); got.Outcome != ToolGroupEnded {
		t.Fatalf("unknown result was treated as success: %+v", got)
	}
	items[1].Final = false
	if got := groups(nil); got.Outcome != "" {
		t.Fatalf("unfinished call was treated as closed: %+v", got)
	}
	items = items[:1]
	if got := groups(&domain.HistoryWindow{First: 1, Last: 1, Newer: true,
		Groups: []domain.HistoryToolGroup{{ID: "group", TurnID: "turn", First: 1, Last: 2, Count: 2}}}); got.Outcome != "" {
		t.Fatalf("partial history asserted a result for unavailable calls: %+v", got)
	}
}

func TestConversationItemsHideWorkButKeepConversationHistory(t *testing.T) {
	detail := domain.SessionDetail{
		Works: []domain.WorkActivity{{ID: "task", Kind: "background", SourceItemID: "task-start"}},
		Items: []domain.Item{
			{ID: "question", Kind: "user", Text: "检查后台任务"},
			{ID: "spawn", Kind: "tool", Presentation: "agents"},
			{ID: "old-agent", Kind: "tool", Agents: []domain.AgentActivity{{ID: "older"}}},
			{ID: "task-start", Kind: "tool"},
			{ID: "child-approval", Kind: "request", WorkID: "child"},
			{ID: "task-output", Kind: "tool", WorkID: "task"},
			{ID: "plan", Kind: "plan"},
			{ID: "read", Kind: "tool"},
			{ID: "approval", Kind: "request"},
			{ID: "approved", Kind: "request_result"},
			{ID: "answer", Kind: "assistant", Text: "已检查。"},
			{ID: "async-question", Kind: "assistant", Final: true, Questions: []domain.Question{{ID: "q", Text: "何时继续？"}}},
		},
	}
	var got []string
	for _, item := range ConversationItems(detail) {
		got = append(got, item.ID)
	}
	if want := []string{"question", "read", "approval", "approved", "answer", "async-question"}; !slices.Equal(got, want) {
		t.Fatalf("conversation items = %v, want %v", got, want)
	}
}

func TestConversationReceiptsKeepTheAnchorAndLegacyFallback(t *testing.T) {
	text := func(value string) []domain.ContentPart { return []domain.ContentPart{{Text: value}} }
	answered := string(domain.RequestAnswered)
	detail := domain.SessionDetail{Session: domain.Session{ID: "session"}, Items: []domain.Item{
		{ID: "request:lone", Kind: "request", TurnID: "first", Status: answered},
		{ID: "request:approval", Kind: "request", TurnID: "first", Status: answered},
		{ID: "request:unanswered", Kind: "request", TurnID: "first", Status: "pending"},
		{ID: "reply", Kind: "assistant", TurnID: "second", Text: "Later message"},
		{ID: "request-result:approval", Kind: "request_result", TurnID: "first", Presentation: "approval", Parts: text("stale duplicate")},
		{ID: "request-result:unanswered", Kind: "request_result", TurnID: "first", Presentation: "approval", Parts: text("keep until the anchor is confirmed")},
		{ID: "request-result:legacy", Kind: "request_result", TurnID: "old", Presentation: "questions", Parts: text("older anchor outside window")},
		{ID: "request-result:form", Kind: "request_result", TurnID: "second", Presentation: "form", Parts: text("form result")},
		{ID: "request-result:lone", Kind: "request_result", WorkID: "child", TurnID: "first", Presentation: "questions", Parts: text("wrong work")},
	}, Requests: []domain.PendingRequest{
		{ID: "lone", SessionID: "session", TurnID: "first", WorkID: "child", Kind: "questions", State: domain.RequestAnswered, Receipt: text("wrong scope")},
		{ID: "approval", SessionID: "session", TurnID: "first", Kind: "approval", State: domain.RequestAnswered, Receipt: text("current decision")},
	}}
	items := ConversationItems(detail)
	var ids []string
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	want := []string{"request:lone", "request:approval", "request:unanswered", "reply", "request-result:unanswered", "request-result:legacy", "request-result:form"}
	if !slices.Equal(ids, want) || len(items[0].Parts) != 0 || items[1].Presentation != "approval" ||
		len(items[1].Parts) != 1 || items[1].Parts[0].Text != "current decision" {
		t.Fatalf("unexpected projected receipts: %+v", items)
	}
	if len(detail.Items[1].Parts) != 0 || detail.Items[4].Parts[0].Text != "stale duplicate" {
		t.Fatal("rendering changed the accepted history")
	}
	// Older Workers can provide a journal receipt without the request payload.
	detail.Requests = nil
	if fallback := ConversationItems(detail)[1]; len(fallback.Parts) != 1 || fallback.Parts[0].Text != "stale duplicate" {
		t.Fatalf("legacy reply did not project onto its anchor: %+v", fallback)
	}
}

func TestConversationMovesLateGoalMarkerToItsTurnWithoutChangingHistory(t *testing.T) {
	detail := domain.SessionDetail{Items: []domain.Item{
		{ID: "prior", TurnID: "previous", Kind: "assistant", Text: "Previous result"},
		{ID: "hook", TurnID: "goal", Kind: "activity", Presentation: "context"},
		{ID: "late", TurnID: "previous", Kind: "tool", Final: true},
		{ID: "tool", TurnID: "goal", Kind: "tool", Final: true},
		{ID: "continue", TurnID: "goal", Kind: "activity", Presentation: "goal-continuation", Final: true},
		{ID: "reply", TurnID: "goal", Kind: "assistant", Text: "New result"},
	}}
	ids := func(items []domain.Item) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.ID)
		}
		return out
	}
	want := []string{"prior", "continue", "hook", "late", "tool", "reply"}
	if got := ids(ConversationItems(detail)); !slices.Equal(got, want) {
		t.Fatalf("rendered continuation at the wrong position: got %v, want %v", got, want)
	}
	if got := ids(detail.Items); !slices.Equal(got, []string{"prior", "hook", "late", "tool", "continue", "reply"}) {
		t.Fatalf("presentation changed authoritative history: %v", got)
	}
}

func TestTranscriptRowsKeepOneReceiptOutsideDisclosuresAndActiveAtEnd(t *testing.T) {
	detail := domain.SessionDetail{
		Turns: []domain.Turn{
			{ID: "done", Status: domain.ExecutionCompleted},
			{ID: "active", Status: domain.ExecutionRunning},
			{ID: "compact", Status: domain.ExecutionCompleted, Presentation: "compaction"},
		},
		Items: []domain.Item{
			{ID: "command-a", Kind: "tool", TurnID: "done"},
			{ID: "invisible", Kind: "assistant", TurnID: "done"},
			{ID: "command-b", Kind: "tool", TurnID: "done"},
			{ID: "sent", Kind: "user", TurnID: "active"},
			{ID: "late-result", Kind: "tool", TurnID: "done"},
			{ID: "compaction", Kind: "activity", TurnID: "compact"},
		},
	}
	items := ConversationItems(detail)
	want := []TranscriptRow{
		{First: 0, End: 2, tool: app.ToolSpan{ID: "command-a", End: 2, Count: 2, Loaded: 2, Unfinished: true}},
		{First: 2, End: 3},
		{First: 3, End: 4, tool: app.ToolSpan{ID: "late-result", End: 4, Count: 1, Loaded: 1, Unfinished: true}},
		{Footer: "done"},
		{First: 4, End: 5},
		{Footer: "active"},
	}
	if got := TranscriptRows(items, detail.Turns, true, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %+v, want %+v", got, want)
	}
	if got := TranscriptRows(items, detail.Turns, false, nil); !reflect.DeepEqual(got, want[:len(want)-1]) {
		t.Fatalf("historical window shows current live receipt: %+v", got)
	}
}

func TestConversationAndWorkHidePersistedBrowserCompleteDirectives(t *testing.T) {
	detail := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "cua", TurnID: "t", Kind: "tool", Presentation: "mcp", Name: "cua_repl · js", Final: true},
			{ID: "bc", TurnID: "t", Kind: "assistant", Text: `::browser-complete{title="复现作者明细为空"}`, Final: true},
			{ID: "cmd", TurnID: "t", Kind: "tool", Presentation: "command", Name: "git grep", Final: true},
			{ID: "reply", TurnID: "t", Kind: "assistant", Text: "找到原因了。", Final: true},
		},
	}
	items := ConversationItems(detail)
	if len(items) != 3 || items[0].ID != "cua" || items[1].ID != "cmd" || items[2].ID != "reply" {
		t.Fatalf("ConversationItems = %+v, want [cua cmd reply]", items)
	}
	rows := TranscriptRows(items, detail.Turns, true, nil)
	if len(rows) != 3 || rows[0].tool.Count != 2 || rows[0].End != 2 {
		t.Fatalf("tool calls were split across browser-complete: %+v", rows)
	}
	if !slices.Equal(rows[2].Receipt.Reply, []string{"找到原因了。"}) {
		t.Fatalf("reply receipt included browser-complete: %+v", rows[2].Receipt.Reply)
	}

	workItems := WorkConversationItems(domain.WorkDetail{
		SessionID: "s",
		Items: []domain.WorkItem{
			{Item: domain.Item{ID: "bc", Kind: "assistant", Text: `::browser-complete{title="Checked"}`, Final: true}},
			{Item: domain.Item{ID: "reply", Kind: "assistant", Text: "Done.", Final: true}},
		},
	}, nil)
	if len(workItems) != 1 || workItems[0].ID != "reply" {
		t.Fatalf("WorkConversationItems = %+v, want [reply]", workItems)
	}
}

func TestAcceptedInsertedInputRetainsEarlierReplyFooter(t *testing.T) {
	start := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	inserted := start.Add(80 * time.Second)
	turn := domain.Turn{ID: "turn", Status: domain.ExecutionRunning, StartedAt: &start}
	items := []domain.Item{
		{ID: "prompt", Kind: "user", TurnID: turn.ID, Status: "sent", SentAt: &start},
		{ID: "initial", Kind: "assistant", TurnID: turn.ID, Text: "**初步结果**"},
		{ID: "command", Kind: "tool", TurnID: turn.ID, Text: "命令输出"},
		{ID: "inserted", Kind: "user", TurnID: turn.ID, Status: "dispatching", Text: "补充说明", SentAt: &inserted},
	}
	count := func(rows []TranscriptRow) int {
		footers := 0
		for _, row := range rows {
			if row.Footer == turn.ID {
				footers++
			}
		}
		return footers
	}
	if got := count(TranscriptRows(items, []domain.Turn{turn}, true, nil)); got != 1 {
		t.Fatalf("dispatching insertion created %d footers, want only the live footer", got)
	}
	items[3].Status = "sent"
	rows := TranscriptRows(items, []domain.Turn{turn}, true, nil)
	if got := count(rows); got != 2 {
		t.Fatalf("accepted insertion left %d footers, want an earlier reply receipt and the live footer", got)
	}
	if rows[3].Footer != turn.ID || rows[4].First != 3 || rows[5].Footer != turn.ID {
		t.Fatalf("footers must stay on either side of the inserted message: %+v", rows)
	}
	receipt := rows[3].Receipt
	if receipt.BeforeInput != "inserted" || !slices.Equal(receipt.Reply, []string{"**初步结果**"}) ||
		receipt.CompletedAt == nil || !receipt.CompletedAt.Equal(inserted) || receipt.DurationMS == nil || *receipt.DurationMS != 80000 {
		t.Fatalf("earlier receipt did not retain its own accepted time and reply: %+v", receipt)
	}
	items = append(items, domain.Item{ID: "later", Kind: "assistant", TurnID: turn.ID, Text: "复查结果"})
	turn.Status = domain.ExecutionCompleted
	rows = TranscriptRows(items, []domain.Turn{turn}, true, nil)
	if got := rows[len(rows)-1].Receipt; got.BeforeInput != "" || got.AfterInput != "inserted" || !slices.Equal(got.Reply, []string{"复查结果"}) || len(got.ToolOutput) != 0 {
		t.Fatalf("completed receipt crossed the accepted input: %+v", got)
	}
	items[3].SentAt = &start // An imported thread can only supply the turn start.
	rows = TranscriptRows(items, []domain.Turn{turn}, true, nil)
	if got := rows[3].Receipt; got.CompletedAt != nil || got.DurationMS != nil {
		t.Fatalf("unavailable insertion times must stay unknown: %+v", got)
	}
}

func TestAcceptedInsertedInputRetainsToolOnlyReplyFooter(t *testing.T) {
	turn := domain.Turn{ID: "turn", Status: domain.ExecutionRunning}
	items := []domain.Item{
		{ID: "prompt", Kind: "user", TurnID: turn.ID, Status: "sent"},
		{ID: "command", Kind: "tool", TurnID: turn.ID, Text: "前一段工具输出"},
		{ID: "inserted", Kind: "user", TurnID: turn.ID, Status: "dispatching"},
	}
	rows := TranscriptRows(items, []domain.Turn{turn}, true, nil)
	if len(rows) != 4 || rows[3].Receipt.BeforeInput != "" {
		t.Fatalf("only the live footer should be present before acceptance: %+v", rows)
	}
	items[2].Status = "sent"
	items = append(items, domain.Item{ID: "later", Kind: "tool", TurnID: turn.ID, Text: "后一段工具输出"})
	rows = TranscriptRows(items, []domain.Turn{turn}, true, nil)
	if len(rows) != 6 || rows[2].Footer != turn.ID || rows[2].Receipt.BeforeInput != "inserted" ||
		!slices.Equal(rows[2].Receipt.ToolOutput, []string{"前一段工具输出"}) || rows[3].First != 2 {
		t.Fatalf("earlier tool output should have its own footer before the accepted input: %+v", rows)
	}
	live := rows[5].Receipt
	if live.BeforeInput != "" || live.AfterInput != "inserted" || !slices.Equal(live.ToolOutput, []string{"后一段工具输出"}) {
		t.Fatalf("following output must remain in the current reply: %+v", live)
	}
}

func TestSentMessageRunsPreserveFileAndSkillOrderingWithUnicodeOffsets(t *testing.T) {
	item := domain.Item{
		Text: "查🙂 并核对。",
		Attachments: []domain.Attachment{
			{ID: "snap", Name: "连接.go", SourcePath: "/work/连接.go"},
			{ID: "file", Name: "ordinary.png"},
		},
		Skills: []domain.SkillReference{
			{ID: "skill", Name: "review-check"},
			{ID: "old", Name: "legacy-review"},
		},
		ReferencePositions: []domain.ReferencePosition{
			{SkillID: "skill", Position: 2},
			{AttachmentID: "snap", Position: 6},
		},
	}
	runs := SentMessageRuns(item)
	var words []string
	for _, run := range runs {
		words = append(words, run.Text)
	}
	want := []string{"查", "review-check", "🙂 并", "连接.go", "核对。", " ", "legacy-review"}
	if !slices.Equal(words, want) || runs[1].Skill == nil || runs[3].Attachment == nil || runs[3].Attachment.ID != "snap" {
		t.Fatalf("sent content = %+v, want %v with the original file identity", runs, want)
	}
}

func TestReasoningMergesLeadingAndFollowingIntoToolGroup(t *testing.T) {
	turn := domain.Turn{ID: "t", Status: domain.ExecutionRunning}
	items := []domain.Item{
		{ID: "leading", TurnID: "t", Kind: "activity", Presentation: "reasoning", Text: "Inspect", Final: true},
		{ID: "tool", TurnID: "t", Kind: "tool", Status: "completed", Final: true},
		{ID: "thinking", TurnID: "t", Kind: "activity", Presentation: "reasoning", Text: "Compare", ActivityOrder: 2},
	}
	var timeline ToolTimeline
	detail := domain.SessionDetail{Turns: []domain.Turn{turn}}
	rows := TranscriptRows(items, detail.Turns, true, nil)
	groups := timeline.Groups(items, rows, detail, true, false)
	group, merged := groups[0]
	if !merged || rows[0].First != 0 || rows[0].End != 3 || group.Key != "tool-group:tool" || group.Count != 1 || !group.Live || !group.Open || group.Outcome != "" {
		t.Fatalf("leading and following reasoning did not stay in one live tool group: rows=%+v groups=%+v", rows, groups)
	}
	items = append(items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Text: "Done", ActivityOrder: 3})
	rows = TranscriptRows(items, detail.Turns, true, nil)
	groups = timeline.Groups(items, rows, detail, true, false)
	group = groups[0]
	if rows[0].First != 0 || rows[0].End != 3 || group.Open || group.Live || group.Outcome != ToolGroupCompleted {
		t.Fatalf("reply did not seal the group using the tool result: rows=%+v groups=%+v", rows, groups)
	}
	// A standalone reasoning summary in a later turn counts as visible content
	// and seals an earlier tool group.
	nextTurn := []domain.Turn{{ID: "t1", Status: domain.ExecutionRunning}, {ID: "t2", Status: domain.ExecutionRunning}}
	crossTurn := []domain.Item{
		{ID: "tool", TurnID: "t1", Kind: "tool", Status: "completed", Final: true},
		{ID: "next-thought", TurnID: "t2", Kind: "activity", Presentation: "reasoning", Text: "New turn", Final: true},
	}
	var crossTimeline ToolTimeline
	crossDetail := domain.SessionDetail{Turns: nextTurn}
	crossRows := TranscriptRows(crossTurn, nextTurn, true, nil)
	crossGroups := crossTimeline.Groups(crossTurn, crossRows, crossDetail, true, false)
	if g := crossGroups[0]; g.Open || g.Live || g.Outcome != ToolGroupCompleted {
		t.Fatalf("standalone reasoning in next turn did not seal previous tool group: rows=%+v group=%+v", crossRows, g)
	}
}

func TestToolGroupAbsorbsCompactionAndKeepsLiveStatus(t *testing.T) {
	var timeline ToolTimeline
	detail := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "lead-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true},
			{ID: "goal-mark", TurnID: "t", Kind: "activity", Presentation: domain.GoalContinuationPresentation, Name: "目标自动续跑", Final: true},
			{ID: "read", TurnID: "t", Kind: "tool", Presentation: "files", Name: "读取 transcript.go", Status: "completed", Final: true},
			{ID: "tail-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running"},
		},
	}
	items := ConversationItems(detail)
	if len(items) != 4 || items[0].ID != "goal-mark" || items[1].ID != "lead-compact" {
		t.Fatalf("goal continuation must precede leading compaction before grouping: %+v", items)
	}
	rows := TranscriptRows(items, detail.Turns, true, nil)
	groups := timeline.Groups(items, rows, detail, true, false)
	group, ok := groups[1]
	if !ok || len(rows) < 2 || rows[1].First != 1 || rows[1].End != 4 || group.Count != 1 || !group.Live || !group.Open {
		t.Fatalf("compaction was not absorbed into live tool group: rows=%+v groups=%+v", rows, groups)
	}
	if got := LiveCompaction(items, detail.Turns); got != "tail-compact" {
		t.Fatalf("LiveCompaction must remain active while grouped so context ring spins: got=%q", got)
	}
	// Standalone compaction in a tool-free turn stays outside tool groups.
	soloDetail := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "solo", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "manual-cmd", TurnID: "solo", Kind: "command", Presentation: "compact", Final: true},
			{ID: "manual-compact", TurnID: "solo", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running"},
		},
	}
	var soloTimeline ToolTimeline
	soloItems := ConversationItems(soloDetail)
	soloRows := TranscriptRows(soloItems, soloDetail.Turns, true, nil)
	soloGroups := soloTimeline.Groups(soloItems, soloRows, soloDetail, true, false)
	if len(soloGroups) != 0 {
		t.Fatalf("manual compaction without tools formed a tool group: %+v", soloGroups)
	}
}

func TestWorkContinuationPrecedesCompactionAndStaysVisible(t *testing.T) {
	detail := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted, Presentation: domain.WorkContinuationPresentation}},
		Items: []domain.Item{
			{ID: "lead-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true},
			{ID: "work-mark", TurnID: "t", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Name: "子代理已完成，自动继续", Final: true},
			{ID: "reply", TurnID: "t", Kind: "assistant", Text: "已汇总完成。", Final: true},
		},
	}
	items := ConversationItems(detail)
	if len(items) != 3 || items[0].ID != "work-mark" || items[1].ID != "lead-compact" || items[2].ID != "reply" {
		t.Fatalf("work continuation must stay visible and precede leading compaction: %+v", items)
	}
}

func TestConversationItemsMergesDelegationBatchReportIntoContinuation(t *testing.T) {
	rep := &domain.DelegationBatchReport{
		CoalesceWindowMS: 2000,
		Events: []domain.DelegationReportEntry{
			{ChildSessionID: "c1", Title: "审查认证", State: domain.DelegatedStateCompleted, Summary: "长摘要不平铺"},
			{ChildSessionID: "c2", Title: "回归测试", State: domain.DelegatedStateFailed, Summary: "退出码 1"},
		},
	}
	detail := domain.SessionDetail{
		Items: []domain.Item{
			{ID: "u1", Kind: "user", Text: "并行检查", Final: true},
			{ID: "grp-1", Kind: "delegation_group", DelegationGroup: &domain.DelegationGroup{}},
			{ID: "rep-1", Kind: "delegation_batch_report", Text: "已合批接收 2 个子会话汇报：\n- ...", DelegationReport: rep, Final: true},
			{ID: "input:orch-wakeup-1", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Name: "受管子会话进展汇报，自动继续", Final: true},
			{ID: "a1", Kind: "assistant", Text: "已汇总结果。", Final: true},
		},
	}
	items := ConversationItems(detail)
	if len(items) != 3 {
		t.Fatalf("expected delegation_group hidden and batch report merged into continuation (3 items), got %d: %+v", len(items), items)
	}
	if items[1].ID != "input:orch-wakeup-1" || items[1].DelegationReport == nil || len(items[1].DelegationReport.Events) != 2 {
		t.Fatalf("expected merged continuation item to carry structured DelegationReport, got %+v", items[1])
	}
}

func TestWorkTranscriptRowsAndGroupsMatchSessionToolGrouping(t *testing.T) {
	var timeline ToolTimeline
	items := []domain.Item{
		{ID: "r1", WorkID: "agent-1", Kind: "reasoning", Presentation: "reasoning", Text: "先检查测试目录", Final: true},
		{ID: "t1", WorkID: "agent-1", Kind: "tool", Presentation: "file-read", Name: "读取 rotate.go", Status: "completed", Final: true},
		{ID: "t2", WorkID: "agent-1", Kind: "tool", Presentation: "command", Name: "go test ./...", Status: "running", Final: false},
	}
	rows := WorkTranscriptRows(items, nil)
	if len(rows) != 1 || rows[0].First != 0 || rows[0].End != 3 {
		t.Fatalf("expected one grouped tool span, got %+v", rows)
	}
	groups := timeline.WorkGroups(items, rows, true, true, false)
	g, ok := groups[0]
	if !ok || g.Count != 2 || !g.Live || !g.Open || g.Outcome != "" {
		t.Fatalf("running tail tool group should start open and live: %+v", g)
	}

	// Arriving assistant prose seals and folds the group once, matching main sessions.
	items[2].Status, items[2].Final = "completed", true
	items = append(items, domain.Item{ID: "a1", WorkID: "agent-1", Kind: "assistant", Text: "所有边界测试均通过。", Final: true})
	rows = WorkTranscriptRows(items, nil)
	if len(rows) != 2 {
		t.Fatalf("expected tool group + assistant row, got %+v", rows)
	}
	groups = timeline.WorkGroups(items, rows, false, false, false)
	g = groups[0]
	if g.Live || g.Open || g.Outcome != ToolGroupCompleted {
		t.Fatalf("sealed tool group should fold with completed outcome: %+v", g)
	}

	// Manual toggle reopens the folded group and persists across subsequent projections.
	timeline.Toggle(g.Key)
	groups = timeline.WorkGroups(items, rows, false, false, false)
	if !groups[0].Open {
		t.Fatalf("manual toggle should keep group open: %+v", groups[0])
	}
}

func TestProcessToolOnlyReceipts(t *testing.T) {
	items := []domain.Item{
		{ID: "user", Kind: "user", TurnID: "t", Status: "sent"},
		{ID: "x", Kind: "tool", TurnID: "t", Text: "first"},
		{ID: "steer", Kind: "user", TurnID: "t", Status: "sent"},
		{ID: "other", Kind: "tool", TurnID: "u", Text: "unrelated"},
		{ID: "y", Kind: "tool", TurnID: "t", Text: "second"},
	}
	for _, tc := range []struct{ before, id, text string }{{"steer", "x", "first"}, {"", "y", "second"}} {
		r := ReplyReceipt{HasProcess: true, BeforeInput: tc.before}
		r.RestoreToolOutput(items, "t")
		if r.ToolItem != tc.id || len(r.ToolOutput) != 1 || r.ToolOutput[0] != tc.text {
			t.Fatalf("wrong tools: %+v", r)
		}
	}
}

func TestInlineAnswerReservesReceiptUntilConfirmation(t *testing.T) {
	turn := domain.Turn{ID: "turn", Status: domain.ExecutionRunning}
	items := []domain.Item{
		{ID: "ask", Kind: "assistant", TurnID: turn.ID, Text: "选择范围", Questions: []domain.Question{{ID: "q"}}},
		{ID: "answer", Kind: "user", TurnID: turn.ID, ReplyTo: "q", Status: "dispatching", Text: "只保留错误"},
	}
	project := func() []TranscriptRow { return TranscriptRows(items, []domain.Turn{turn}, true, nil) }
	pending := project()
	if len(pending) != 4 || !pending[1].Receipt.PendingAnswer || pending[1].Receipt.BeforeInput != "answer" || pending[2].First != 1 || pending[3].Receipt.AfterInput != "" || pending[3].Footer != turn.ID {
		t.Fatalf("pending answer changed the live segment or did not reserve the receipt: %+v", pending)
	}
	items[1].Status = "sent"
	confirmed := project()
	if len(confirmed) != len(pending) || confirmed[1].Receipt.PendingAnswer || confirmed[1].Receipt.BeforeInput != "answer" || confirmed[2].First != 1 || confirmed[3].Receipt.AfterInput != "answer" {
		t.Fatalf("confirmation moved the answer or lost its receipt: %+v", confirmed)
	}
}
