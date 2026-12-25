package conversationui

import (
	"slices"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestProcessBoundaries(t *testing.T) {
	start := time.Unix(120, 0)
	steer := start.Add(6 * time.Second)
	end := steer.Add(4 * time.Second)
	d := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", StartedAt: &start, CompletedAt: &end, Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "u", Kind: "user", TurnID: "t", SentAt: &start},
			{ID: "c", Kind: "assistant", TurnID: "t", Phase: "commentary", Text: "comment", Final: true},
			{ID: "r", Kind: "tool", Presentation: "file-read", TurnID: "t", Final: true},
			{ID: "a", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "first answer", Final: true},
			{ID: "s", Kind: "user", TurnID: "t", SentAt: &steer, Status: "sent"},
			{ID: "cmd", Kind: "tool", Presentation: "command", TurnID: "t", Final: true},
			{ID: "b", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "second answer", Final: true},
		}}
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		var p ProcessState
		opt := ProcessOptions{Mode: mode, Now: end, Following: true, Connected: true}
		rows := p.Project(d, opt)
		if len(rows) != 6 || rows[1].Text != "用时 6 秒" || rows[2].ID != "a" || rows[3].ID != "s" || rows[4].Text != "用时 4 秒" || rows[5].ID != "b" || p.Animating() {
			t.Fatalf("bad summaries: %+v", rows)
		}
		if rows[1].Name != "1 次查阅" || rows[4].Name != "1 条命令" {
			t.Fatal(rows)
		}
		p.Toggle(rows[1].ID, end, true, false)
		rows = p.Project(d, opt)
		if len(rows) != 8 || rows[2].ID != "c" || rows[3].ID != "r" || rows[6].Status != "closed" {
			t.Fatal(rows)
		}
		if d.Items[1].ID != "c" || d.Items[5].ID != "cmd" {
			t.Fatal("mutated canonical data")
		}
	}
}

func TestProcessKeepsHarnessSwitchBeforeInput(t *testing.T) {
	d := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "new", Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "previous", TurnID: "old", Kind: "assistant", Phase: "final_answer", Text: "已修复"},
			{ID: "switch", TurnID: "new", Kind: "system", Presentation: "system_notice", SystemNotice: &domain.SystemNotice{Category: "harness_switch"}},
			{ID: "input", TurnID: "new", Kind: "user", Status: "sent"},
			{ID: "tool", TurnID: "new", Kind: "tool"},
			{ID: "answer", TurnID: "new", Kind: "assistant", Phase: "final_answer", Text: "复审完成"},
		},
	}
	for _, mode := range app.ProcessModes {
		t.Run(string(mode), func(t *testing.T) {
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Reduced: true}
			want := []string{"previous", "switch", "input", "process:tool", "answer"}
			if mode == app.ProcessFull {
				want[3] = "tool"
			}
			if got := processIDs(p.Project(d, opt)); !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestProcessAttentionAndPartialAnswer(t *testing.T) {
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "u", Kind: "user", TurnID: "t"},
			{ID: "comment", Kind: "assistant", Phase: "commentary", TurnID: "t", Text: "checking", Final: true},
			{ID: "call", Kind: "tool", TurnID: "t", Presentation: "command", Name: "go test", Final: true},
			{ID: "request", Kind: "request", TurnID: "t", Status: "pending"},
		}}
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		var p ProcessState
		opt := ProcessOptions{Mode: mode, Now: time.Unix(80, 0), Following: true, Connected: true}
		d.Turns[0].Status = domain.ExecutionRunning
		d.Requests = []domain.PendingRequest{{TurnID: "t", State: domain.RequestPending}}
		rows := p.Project(d, opt)
		if rows[len(rows)-1].ID != "request" || p.Live != "" {
			t.Fatal("request obscured")
		}
		d.Requests = nil
		tmp := d
		tmp.Items = tmp.Items[:3]
		for _, status := range []domain.ExecutionState{domain.ExecutionFailed, domain.ExecutionInterrupted, domain.ExecutionUnknown} {
			tmp.Turns[0].Status = status
			rows = p.Project(tmp, opt)
			if (rows[1].Status == "open") != (mode == app.ProcessFold && status == domain.ExecutionUnknown) || p.Live != "" {
				t.Fatal("stopped without answer", status, rows)
			}
		}
		tmp.Items = append(tmp.Items[:3:3], domain.Item{Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "unfinished"})
		opt.Reduced = true
		rows = p.Project(tmp, opt)
		if rows[len(rows)-1].Text != "unfinished" || p.Animating() {
			t.Fatal("lost partial answer")
		}
	}
}

func TestFocusLatePrependKeepsOnlyTheExpandedSegment(t *testing.T) {
	var p ProcessState
	opt := ProcessOptions{Mode: app.ProcessFocus, Connected: true, Now: time.Unix(20, 0)}
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "first", TurnID: "t", Kind: "tool"},
		{ID: "steer", TurnID: "t", Kind: "user", Status: "sent"},
		{ID: "latest", TurnID: "t", Kind: "tool"},
	}}
	p.Project(d, opt)
	p.Toggle(p.LatestHeader, opt.Now, false, false)
	opt.Now = opt.Now.Add(80 * time.Millisecond)
	d.Items = append(d.Items[:2:2],
		domain.Item{ID: "earlier", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "checking"},
		d.Items[2])
	rows := p.Project(d, opt)
	if len(rows) != 5 || rows[0].Status != "closed" || rows[2].Status != "open" || rows[3].ID != "earlier" || rows[4].ID != "latest" || !p.Animating() {
		t.Fatal("late item changed manual disclosure", processIDs(rows))
	}
	opt.Now = opt.Now.Add(time.Second)
	if rows := p.Project(d, opt); len(rows) != 5 || rows[2].Status != "open" || p.Animating() {
		t.Fatal("expansion did not settle", processIDs(rows))
	}
	opt.Reset = true
	if rows := p.Project(d, opt); len(rows) != 3 || rows[2].Status != "live" {
		t.Fatal("session re-entry kept a previous disclosure", processIDs(rows))
	}
}

func TestProcessHeightAndReverse(t *testing.T) {
	now := time.Unix(60, 0)
	var p ProcessState
	opt := ProcessOptions{Mode: app.ProcessFocus, Following: true, Now: now, Connected: true}
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{{ID: "one", Kind: "tool", TurnID: "t", Presentation: "command", Name: "go test", Final: false}}}
	rows := p.Project(d, opt)
	if p.Live != "t" || rows[0].Name != "1 条命令" {
		t.Fatal(rows)
	}
	key := rows[0].ID
	p.Toggle(key, now, false, false)
	bind := func() {
		p.Bind(8, func(i int) string {
			if i == 1 {
				return key
			}
			return ""
		}, func(i int) bool { return i < 6 }, 300)
	}
	bind()
	at := now.Add(60 * time.Millisecond)
	rv := p.Reveal([]n.ListReveal{{First: 0, End: 1}, {First: 2, End: 5}, {First: 6, End: 7}}, at)
	if len(rv) != 3 || rv[1].MaxHeight != 300 || rv[1].First != 2 || rv[1].End != 6 || rv[1].Progress <= 0 || rv[1].Progress >= 1 {
		t.Fatal(rv)
	}
	p.Toggle(key, at, false, false)
	bind()
	if rev := p.Reveal(nil, at); rev[0].Progress != rv[1].Progress {
		t.Fatal("jumped", rev)
	}
	opt.Now = now.Add(time.Second)
	opt.Connected = false
	if out := p.Project(d, opt); len(out) != 1 || out[0].Name != "1 条命令" || p.Live != "" || p.Animating() {
		t.Fatal("disconnected", out)
	}
}

func TestProcessStreamingAndReducedMotion(t *testing.T) {
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "u", TurnID: "t", Kind: "user"},
		{ID: "body", TurnID: "t", Kind: "assistant", Text: "work", Phase: "commentary", Final: true},
	}}
	opt := ProcessOptions{Mode: app.ProcessFold, Now: time.Unix(3, 0), Following: true, Connected: true}
	var p ProcessState
	rows := p.Project(d, opt)
	p.Toggle(rows[1].ID, opt.Now, false, false)
	d.Items = append(d.Items, domain.Item{ID: "a", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "one"})
	opt.Now = opt.Now.Add(60 * time.Millisecond)
	if got := p.Project(d, opt); got[len(got)-1].ID == "a" {
		t.Fatal("answer visible while closing")
	}
	d.Items[2].Text = "one two"
	opt.Reduced = true
	if got := p.Project(d, opt); len(got) != 3 || got[2].Text != "one two" || p.Animating() {
		t.Fatal("latest answer lost")
	}
	opt.Mode = app.ProcessFull
	if got := p.Project(d, opt); len(got) != 3 || got[1].ID != "body" {
		t.Fatal("failed to restore raw rows")
	}
}

func TestFocusKeepsCompletedNoticesInsideLiveProcess(t *testing.T) {
	var p ProcessState
	opt := ProcessOptions{Mode: app.ProcessFocus, Connected: true, Following: true, Reduced: true, Now: time.Unix(1, 0)}
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "u", Kind: "user", TurnID: "t", Text: "检查任务"},
		{ID: "first", Kind: "assistant", TurnID: "t", Phase: "commentary", Text: "正在检查", Final: true},
		{ID: "cmd", Kind: "tool", TurnID: "t", Presentation: "command", Final: true},
		{ID: "second", Kind: "assistant", TurnID: "t", Phase: "commentary", Text: "正在核对", Final: true},
	}}
	rows := p.Project(d, opt)
	if len(rows) != 2 || rows[1].Text != "进行中" || p.LiveAnswer {
		t.Fatalf("progress escaped the collapsed process: %+v", rows)
	}
	d.Items = append(d.Items, domain.Item{ID: "answer", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "核对完成"})
	rows = p.Project(d, opt)
	if len(rows) != 3 || rows[2].ID != "answer" || !p.LiveAnswer {
		t.Fatalf("lost streaming answer: %+v", rows)
	}
	p.Toggle(rows[1].ID, opt.Now, true, false)
	if rows = p.Project(d, opt); len(rows) != 6 || rows[2].ID != "first" || rows[4].ID != "second" {
		t.Fatalf("missing notices on expansion: %+v", rows)
	}
}

func TestAsyncQuestionIsNotAnAnswerBoundary(t *testing.T) {
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "u", TurnID: "t", Kind: "user", Text: "检查启动通知"},
		{ID: "c", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "我先检查两端。", Final: true},
	}}
	question := domain.Item{ID: "q", TurnID: "t", Kind: "assistant", Text: "需要检查哪些客户端？", Final: true, Questions: []domain.Question{{ID: "platform"}}}
	for _, mode := range app.ProcessModes {
		var state ProcessState
		opt := ProcessOptions{Mode: mode, Following: true, Connected: true, Now: time.Unix(1, 0)}
		state.Project(d, opt)
		next := d
		next.Items = append(d.Items[:2:2], question)
		rows := state.Project(next, opt)
		if state.Animating() || rows[len(rows)-1].ID != "q" {
			t.Errorf("%s treated a question as final prose", mode)
		}
	}
	// A second question may arrive during the short hold on final prose.
	var state ProcessState
	opt := ProcessOptions{Mode: app.ProcessFold, Following: true, Connected: true, Now: time.Unix(1, 0)}
	state.Project(d, opt)
	question.Phase = "final_answer"
	d.Items = append(d.Items, domain.Item{ID: "final", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: "已完成"}, question)
	rows := state.Project(d, opt)
	if !state.Animating() || rows[len(rows)-1].ID != "q" {
		t.Error("answer hold swallowed an independent question")
	}
}

func TestApprovalReceiptsStayInTheirProcess(t *testing.T) {
	for _, mode := range app.ProcessModes {
		for _, kind := range []string{"approval", "permissions"} {
			t.Run(string(mode)+"/"+kind, func(t *testing.T) {
				var p ProcessState
				opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Now: time.Unix(40, 0), Reduced: true}
				d := domain.SessionDetail{Session: domain.Session{ID: "s"}, Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
					{ID: "u", TurnID: "t", Kind: "user", Status: "sent"},
					{ID: "c", TurnID: "t", Kind: "tool", Name: "git log", Presentation: "command", Final: true},
					{ID: "request:r", TurnID: "t", Kind: "request", Status: "pending", Text: "允许测试？"},
				}, Requests: []domain.PendingRequest{{ID: "r", SessionID: "s", TurnID: "t", Kind: kind, State: domain.RequestPending}}}
				for _, state := range []domain.RequestState{domain.RequestPending, domain.RequestSubmitting} {
					d.Requests[0].State = state
					d.Items[2].Status = string(state)
					d.Items[2].Final = state == domain.RequestSubmitting
					rows := p.Project(d, opt)
					if rows[len(rows)-1].ID != "request:r" || p.Live != "" {
						t.Fatal("approval hidden while actionable", rows)
					}
				}
				d.Requests[0].State = domain.RequestAnswered
				d.Requests[0].Receipt = []domain.ContentPart{{Kind: "text", Text: "已拒绝"}}
				d.Items[2].Status = "answered"
				rows := p.Project(d, opt)
				if mode == app.ProcessFocus && (len(rows) != 2 || p.Live != "t" || rows[1].Name != "1 条命令") {
					t.Fatal("confirmed decision outside focus summary", rows)
				}
				d.Items = append(d.Items, domain.Item{ID: "request-result:r", TurnID: "t", Kind: "request_result", Presentation: kind, Status: "answered", Final: true, Parts: d.Requests[0].Receipt}, domain.Item{ID: "a", TurnID: "t", Kind: "assistant", Text: "结果", Phase: "final_answer"})
				d.Requests = nil
				rows = p.Project(d, opt)
				if mode == app.ProcessFull {
					if len(rows) != len(d.Items) {
						t.Fatal("full history changed")
					}
					return
				}
				if len(rows) != 3 || rows[1].ID != "process:c" || rows[2].ID != "a" {
					t.Fatal("journal receipt split the process", rows)
				}
				p.Toggle(rows[1].ID, opt.Now, true, false)
				rows = p.Project(d, opt)
				if len(rows) != 5 || rows[3].ID != "request:r" || rows[3].Presentation != kind || len(rows[3].Parts) != 1 || rows[3].Parts[0].Text != "已拒绝" {
					t.Fatal("missing or duplicated approval when expanded", rows)
				}
				if d.Items[2].Presentation != "" || len(d.Items[2].Parts) != 0 {
					t.Fatal("changed authoritative request")
				}
			})
		}
	}
}

func TestProcessApprovalBoundaries(t *testing.T) {
	var p ProcessState
	for _, it := range []domain.Item{
		{Kind: "request", Presentation: "approval", Status: "pending"},
		{Kind: "request", Presentation: "permissions", Status: "submitting", Final: true},
		{Kind: "assistant", Phase: "final_answer", Text: "最终回复"},
		{Kind: "assistant", PlanProposal: &domain.PlanProposal{Status: "pending"}},
		{Kind: "assistant", Questions: []domain.Question{{ID: "open"}}},
		{Kind: "request", Presentation: "approval", Status: "pending", WorkID: "child"},
	} {
		it.TurnID = "t"
		if p.InProcess(&it) {
			t.Errorf("unexpectedly folded %+v", it)
		}
	}
}

func TestProcessKeepsOnlyFinalProseAndUserMessages(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Following: true, Connected: true, Reduced: true}
			d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}, Items: []domain.Item{
				{ID: "input", Kind: "user", Status: "sent"},
				{ID: "explain", Kind: "assistant", Text: "开始检查"},
				{ID: "question", Kind: "request", Presentation: "questions", Status: "answered"},
				{ID: "form", Kind: "request_result", Presentation: "form", Status: "answered", Parts: []domain.ContentPart{{Text: "form receipt"}}},
				{ID: "plan", Kind: "assistant", PlanProposal: &domain.PlanProposal{Status: "approved"}},
				{ID: "review", Kind: "activity", AutoApprovalReview: &domain.AutoApprovalReview{Status: "approved"}},
				{ID: "app", Kind: "tool", McpApp: &domain.McpAppSurface{Summary: "完成"}},
				{ID: "compact", Kind: "activity", Presentation: "compaction"},
				{ID: "other", Kind: "activity", Presentation: "context"},
				{ID: "final", Kind: "assistant", Phase: "final_answer", Text: "检查完毕"},
				{ID: "notice", Kind: "system", SystemNotice: &domain.SystemNotice{Category: "model_rerouted"}},
				{ID: "extra", Kind: "user", Status: "sent"},
				{ID: "prior", Kind: "assistant", Text: "稍等"},
				{ID: "result", Kind: "assistant", Text: "第二段回复"},
			}}
			for i := range d.Items {
				d.Items[i].TurnID = "t"
				d.Items[i].Final = true
			}
			rows := p.Project(d, opt)
			if len(rows) != 6 || rows[0].ID != "input" || rows[1].Kind != ProcessHeader || rows[2].ID != "final" || rows[3].ID != "extra" || rows[4].Kind != ProcessHeader || rows[5].ID != "result" {
				t.Fatalf("expected two segments, got %v", rows)
			}
			p.Toggle(rows[1].ID, opt.Now, true, false)
			rows = p.Project(d, opt)
			if len(rows) != 15 || rows[10].ID != "notice" || rows[11].ID != "final" || rows[12].ID != "extra" || d.Items[9].ID != "final" || d.Items[1].Phase != "" {
				t.Fatal("expansion lost history or changed authoritative ordering", rows)
			}
		})
	}
}

func TestProcessWaitsForAllAsyncAnswers(t *testing.T) {
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "q", Kind: "assistant", TurnID: "t", Questions: []domain.Question{{ID: "a"}, {ID: "b"}}, Final: true},
		{ID: "r1", Kind: "user", TurnID: "t", ReplyTo: "a", Status: "sent"},
		{ID: "r2", Kind: "user", TurnID: "t", ReplyTo: "b"},
	}}
	var state ProcessState
	opt := ProcessOptions{Mode: app.ProcessFocus, Connected: true, Following: true, Reduced: true}
	for _, status := range []string{"dispatching", "unknown", "failed", "sent"} {
		d.Items[2].Status = status
		rows := state.Project(d, opt)
		if (rows[0].Kind == ProcessHeader) != (status == "sent") || len(rows) != 3 || rows[1].ID != "r1" || rows[2].ID != "r2" {
			t.Fatalf("%s changed question or reply ownership: %v", status, rows)
		}
	}
}

func TestFocusCountsSurviveRapidUpdatesAndRemounts(t *testing.T) {
	var p ProcessState
	opt := ProcessOptions{Mode: app.ProcessFocus, Connected: true, Now: time.Unix(20, 0)}
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}}
	p.Project(d, opt)
	d.Items = []domain.Item{{ID: "cmd", TurnID: "t", Kind: "tool", Name: "git status", Presentation: "command", Status: "running"}}
	first := p.Project(d, opt)[0]
	start := opt.Now
	if first.Name != "1 条命令" || p.blocks[first.ID].arrivedAt != start {
		t.Fatal(first)
	}
	opt.Now = opt.Now.Add(40 * time.Millisecond)
	d.Items = append(d.Items, domain.Item{ID: "cmd2", TurnID: "t", Kind: "tool", Name: "git log", Presentation: "command", Status: "running"})
	p.Project(d, opt)
	second := opt.Now
	opt.Now = opt.Now.Add(30 * time.Millisecond)
	d.Items = append(d.Items, domain.Item{ID: "read", TurnID: "t", Kind: "tool", Name: "private.txt", Presentation: "file-read"})
	mixed := p.Project(d, opt)[0]
	g := p.blocks[first.ID].summary.groups
	if mixed.Name != "2 条命令  1 次查阅" || g[0].appeared != start || g[0].count.changed != second || g[1].appeared != opt.Now {
		t.Fatal(mixed, g)
	}
	d.Turns[0].Status = domain.ExecutionFailed
	d.Items[2].Status = "failed"
	if got := p.Project(d, opt)[0].Name; got != mixed.Name {
		t.Fatal(got)
	}
	for _, reset := range []bool{false, true} {
		opt.Reset, opt.Reduced = reset, !reset
		p.Project(d, opt)
		b := p.blocks[first.ID]
		if !b.arrivedAt.IsZero() || !b.summary.visibilityChanged.IsZero() || b.summary.groups[0].count.moving(opt.Now) {
			t.Fatal("replayed motion", reset)
		}
	}
	p.Toggle(first.ID, opt.Now, true, false)
	opt.Reset = false
	if rows := p.Project(d, opt); len(rows) != 4 || rows[1].Name != "git status" {
		t.Fatal("expanded details lost", rows)
	}
}

func TestProcessCollapsedStatsKeepToolOutcomesInDetails(t *testing.T) {
	exitCode := 1
	detail := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "u", TurnID: "t", Kind: "user", Status: "sent"},
			{ID: "c", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "检查中"},
			{ID: "cmd", TurnID: "t", Kind: "tool", Presentation: "command", Name: "git diff --exit-code", Final: true, ExitCode: &exitCode},
			{ID: "r", TurnID: "t", Kind: "tool", Presentation: "file-read", Name: "path", Final: true, Status: "failed"},
			{ID: "e", TurnID: "t", Kind: "tool", Presentation: "file-edit", Final: true},
			{ID: "m", TurnID: "t", Kind: "tool", Presentation: "mcp", Final: true},
		},
	}
	const counts = "1 条命令  1 次查阅  1 次编辑  1 次工具调用"
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Now: time.Unix(200, 0), Connected: true, Following: true}
			rows := p.Project(detail, opt)
			key := rows[1].ID
			if mode == app.ProcessFold {
				if rows[1].Name != "" {
					t.Fatal("expanded fold duplicated counts", rows[1])
				}
				p.Toggle(key, opt.Now, true, false)
				rows = p.Project(detail, opt)
			}
			if len(rows) != 2 || rows[1].Name != counts || p.LiveHeader != key {
				t.Fatal(rows)
			}
			p.Toggle(key, opt.Now, true, false)
			rows = p.Project(detail, opt)
			if len(rows) != len(detail.Items)+1 || rows[3].Name != "git diff --exit-code" || rows[3].ExitCode == nil || *rows[3].ExitCode != 1 || rows[4].Status != "failed" {
				t.Fatal("missing tool details", rows)
			}
			opt.Now = opt.Now.Add(time.Second)
			if mode == app.ProcessFold && p.Project(detail, opt)[1].Name != "" {
				t.Fatal("expanded fold kept summary")
			}
		})
	}
}

func TestProcessDelegationNotifications(t *testing.T) {
	report := &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "child", ParentTurnID: "parent", State: domain.DelegatedStateCompleted}}}
	group := &domain.DelegationGroup{Children: []domain.DelegatedChild{{SessionID: "child", ParentTurnID: "parent"}}}
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "parent", Status: domain.ExecutionCompleted}}, Items: []domain.Item{
		{ID: "user", Kind: "user", TurnID: "parent"},
		{ID: "group", Kind: "delegation_group", TurnID: "parent", DelegationGroup: group},
		{ID: "answer", Kind: "assistant", Phase: "final_answer", Text: "已委派", TurnID: "parent"},
	}}
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		t.Run(string(mode), func(t *testing.T) {
			d := d
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Reduced: true, Following: true, Connected: true}
			rows := p.Project(d, opt)
			if len(rows) != 3 || rows[1].Kind != ProcessHeader || rows[2].ID != "answer" {
				t.Fatal("standalone dispatch card escaped process", rows)
			}
			d.Items = append(d.Items, domain.Item{ID: "report", Kind: "delegation_batch_report", DelegationReport: report},
				domain.Item{ID: "wake", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Status: "dispatching"})
			rows = p.Project(d, opt)
			if len(rows) != 3 || rows[1].ID != "process:group" || rows[2].ID != "answer" {
				t.Fatal("dispatching wakeup leaked into transcript", rows)
			}
			p.Toggle(rows[1].ID, opt.Now, true, false)
			rows = p.Project(d, opt)
			if len(rows) != 5 || rows[2].DelegationGroup != group || rows[3].DelegationReport != report || rows[4].ID != "answer" {
				t.Fatal("missing report in parent process", rows)
			}
			d.Items[4].TurnID, d.Items[4].Status = "next", "sent"
			d.Turns = append(d.Turns, domain.Turn{ID: "next", Status: domain.ExecutionCompleted})
			d.Items = append(d.Items, domain.Item{ID: "final", Kind: "assistant", TurnID: "next", Phase: "final_answer", Text: "已汇总"})
			rows = p.Project(d, opt)
			if len(rows) != 6 || rows[3].ID != "answer" || rows[4].ID != "process:wake" || rows[5].ID != "final" {
				t.Fatal("wake did not absorb report", rows)
			}
			p.Toggle(rows[4].ID, opt.Now, true, false)
			rows = p.Project(d, opt)
			if len(rows) != 7 || rows[5].ID != "wake" || rows[5].DelegationReport == nil || len(rows[5].DelegationReport.Events) != 1 {
				t.Fatal("lost wakeup details", rows)
			}
			if d.Items[3].TurnID != "" || d.Items[4].DelegationReport != nil {
				t.Fatal("changed worker history")
			}
		})
	}
}

func TestProcessDelegationLateContinuation(t *testing.T) {
	interim := &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "first", State: "interim"}}}
	done := &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "second", State: domain.DelegatedStateCompleted}}}
	d := domain.SessionDetail{Turns: []domain.Turn{{ID: "parent", Status: domain.ExecutionCompleted}, {ID: "next", Status: domain.ExecutionRunning}}, Items: []domain.Item{
		{ID: "ask", Kind: "user", TurnID: "parent"},
		{ID: "first", Kind: "delegation_batch_report", TurnID: "parent", DelegationReport: interim},
		{ID: "second", Kind: "delegation_batch_report", TurnID: "parent", DelegationReport: done},
		{ID: "compact", Kind: "activity", TurnID: "next", Presentation: "compaction"},
		{ID: "wake", Kind: "activity", TurnID: "next", Presentation: domain.WorkContinuationPresentation},
	}}
	var p ProcessState
	if full := p.Project(d, ProcessOptions{Mode: app.ProcessFull}); len(full) != 5 || full[2].ID != "second" || full[3].ID != "compact" {
		t.Fatal("full projection changed")
	}
	opt := ProcessOptions{Mode: app.ProcessFocus, Following: true, Connected: true, Reduced: true}
	rows := p.Project(d, opt)
	if len(rows) != 3 || rows[1].ID != "process:first" || rows[2].ID != "process:wake" || p.Live != "next" {
		t.Fatal("unexpected live process", rows)
	}
	p.Toggle(rows[1].ID, opt.Now, true, false)
	p.Toggle(rows[2].ID, opt.Now, true, false)
	rows, _ = MergeDelegationBatchReports(OrderContinuationItems(p.Project(d, opt)))
	if len(rows) != 6 || rows[2].DelegationReport != interim || rows[3].ID != "process:wake" || rows[4].ID != "wake" || rows[4].DelegationReport != done || rows[5].ID != "compact" {
		t.Fatal("reports or compaction moved outside the disclosure", rows)
	}
}

func TestProcessChildReceiptsAndLooseNotices(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}, Items: []domain.Item{
				{ID: "u", TurnID: "t", Kind: "user"},
				{ID: "step", TurnID: "t", Kind: "assistant", Text: "检查中", Phase: "commentary"},
				{ID: "notice", Kind: "activity", SystemNotice: &domain.SystemNotice{Category: "config_warning"}},
				{ID: "request:c", WorkID: "w", TurnID: "t", Kind: "request", Status: "answered"},
				{ID: "request-result:c", WorkID: "w", TurnID: "t", Kind: "request_result", Presentation: "approval", Parts: []domain.ContentPart{{Text: "已批准"}}},
				{ID: "ready", Kind: "activity", SystemNotice: &domain.SystemNotice{Category: "mcp_startup"}, Status: "completed"},
				{ID: "tool", Kind: "tool", TurnID: "t"},
				{ID: "a", Kind: "assistant", TurnID: "t", Text: "完成", Phase: "final_answer"},
				{ID: "login", Kind: "activity", SystemNotice: &domain.SystemNotice{Category: "mcp_signin"}},
				{ID: "moved", Kind: "system", SystemNotice: &domain.SystemNotice{Category: "session_migration"}},
			}}
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Reduced: true}
			rows := p.Project(d, opt)
			if len(rows) != 4 || rows[1].ID != "process:step" || rows[2].ID != "a" || rows[3].ID != "moved" {
				t.Fatalf("unexpected rows: %v", processIDs(rows))
			}
			p.Toggle(rows[1].ID, opt.Now, true, false)
			rows = p.Project(d, opt)
			if len(rows) != 9 || rows[3].ID != "notice" || rows[4].WorkID != "w" || len(rows[4].Parts) != 1 || rows[6].ID != "login" || rows[7].ID != "a" {
				t.Fatal(processIDs(rows))
			}
			if d.Items[2].TurnID != "" || d.Items[3].Parts != nil {
				t.Fatal("worker data modified")
			}
		})
	}
}

func processIDs(rows []domain.Item) []string {
	var ids []string
	for _, item := range rows {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestProcessLateReportDoesNotSplitNewerTurn(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		var p ProcessState
		opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Reduced: true}
		d := domain.SessionDetail{Turns: []domain.Turn{{ID: "old", Status: domain.ExecutionCompleted}, {ID: "t", Status: domain.ExecutionCompleted}}, Items: []domain.Item{
			{ID: "u1", Kind: "user", TurnID: "old"},
			{ID: "start", Kind: "activity", TurnID: "old"},
			{ID: "a1", Kind: "assistant", TurnID: "old", Text: "已委派"},
			{ID: "u2", Kind: "user", TurnID: "t"},
			{ID: "step", Kind: "tool", TurnID: "t"},
			{ID: "report", Kind: "delegation_batch_report", TurnID: "old", DelegationReport: &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ParentTurnID: "old"}}}},
			{ID: "step2", Kind: "tool", TurnID: "t"},
			{ID: "a2", Kind: "assistant", TurnID: "t", Text: "已完成"},
		}}
		rows := p.Project(d, opt)
		if len(rows) != 6 || rows[1].ID != "process:start" || rows[2].ID != "a1" || rows[4].ID != "process:step" {
			t.Fatal(processIDs(rows))
		}
		p.Toggle(rows[1].ID, opt.Now, true, false)
		rows = p.Project(d, opt)
		if len(rows) != 8 || rows[3].ID != "report" || rows[4].ID != "a1" || d.Items[5].ID != "report" {
			t.Fatal(processIDs(rows))
		}
		d.Items = d.Items[3:]
		for _, turns := range [][]domain.Turn{d.Turns, d.Turns[1:]} {
			d.Turns = turns
			rows = p.Project(d, opt)
			if len(rows) != 3 || rows[1].ID != "process:step" || rows[2].ID != "a2" {
				t.Fatal("report split visible turn", processIDs(rows))
			}
			p.Toggle(rows[1].ID, opt.Now, true, false)
			rows = p.Project(d, opt)
			if len(rows) != 6 || rows[3].ID != "report" || d.Items[2].TurnID != "old" || rows[3].DelegationReport.Events[0].ParentTurnID != "old" {
				t.Fatal(processIDs(rows))
			}
			p.Toggle(rows[1].ID, opt.Now, true, false)
		}
	}
}

func TestProcessUnphasedTextBeforeExecution(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		t.Run(string(mode), func(t *testing.T) {
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Reduced: true}
			d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
				{ID: "u", Kind: "user", TurnID: "t"},
				{ID: "note", Kind: "assistant", TurnID: "t", Text: "我先检查", Final: true},
			}}
			rows := p.Project(d, opt)
			if mode == app.ProcessFocus {
				if !slices.Equal(processIDs(rows), []string{"u", "process:note"}) || rows[1].Status != "live" || p.Live != "t" || p.LiveAnswer {
					t.Fatalf("active unphased narration escaped focus process: %v %+v", processIDs(rows), rows)
				}
			} else if !slices.Equal(processIDs(rows), []string{"u", "note"}) {
				t.Fatalf("sole unphased text added premature fold header: %v", processIDs(rows))
			}

			d.Items = append(d.Items, domain.Item{ID: "tool", Kind: "tool", TurnID: "t", Status: "running"})
			rows = p.Project(d, opt)
			if len(rows) < 2 || rows[1].ID != "process:note" || mode == app.ProcessFocus && len(rows) != 2 || mode == app.ProcessFold && (len(rows) != 4 || rows[2].Phase != "commentary" || rows[3].ID != "tool") {
				t.Fatal(processIDs(rows))
			}

			d.Items = append(d.Items, domain.Item{Kind: "assistant", ID: "answer", TurnID: "t", Text: "结果"})
			rows = p.Project(d, opt)
			if mode == app.ProcessFocus {
				if !slices.Equal(processIDs(rows), []string{"u", "process:note"}) || p.LiveAnswer {
					t.Fatalf("active unphased reply escaped focus process: %v", processIDs(rows))
				}
				p.Toggle(rows[1].ID, opt.Now, true, false)
				expanded := p.Project(d, opt)
				if !slices.Equal(processIDs(expanded), []string{"u", "process:note", "note", "tool", "answer"}) || !p.InProcess(&expanded[4]) {
					t.Fatalf("expanded active process lost unphased reply membership: %v", processIDs(expanded))
				}
				p.Toggle(rows[1].ID, opt.Now, true, false)
				p.Project(d, opt)
			} else if !slices.Equal(processIDs(rows), []string{"u", "process:note", "note", "tool", "answer"}) || rows[1].Status != "open" || !p.InProcess(&rows[4]) {
				t.Fatalf("active unphased reply prematurely collapsed fold process: %v status=%q", processIDs(rows), rows[1].Status)
			}

			d.Turns[0].Status = domain.ExecutionCompleted
			rows = p.Project(d, opt)
			if !slices.Equal(processIDs(rows), []string{"u", "process:note", "answer"}) || rows[1].Status != "closed" || rows[2].Phase != "" || d.Items[1].Phase != "" || d.Items[3].Phase != "" {
				t.Fatalf("settled turn did not reveal final answer cleanly: %v", processIDs(rows))
			}
		})
	}
}

func TestProcessActiveUnphasedPureReplyAndInterruption(t *testing.T) {
	t.Run("pure-reply-settles-without-header", func(t *testing.T) {
		for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Reduced: true}
			d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
				{ID: "u", Kind: "user", TurnID: "t"},
				{ID: "reply", Kind: "assistant", TurnID: "t", Text: "直接回答"},
			}}
			rows := p.Project(d, opt)
			if mode == app.ProcessFocus && !slices.Equal(processIDs(rows), []string{"u", "process:reply"}) {
				t.Fatalf("focus leaked active pure reply: %v", processIDs(rows))
			}
			if mode == app.ProcessFold && !slices.Equal(processIDs(rows), []string{"u", "reply"}) {
				t.Fatalf("fold added header to active pure reply: %v", processIDs(rows))
			}
			d.Turns[0].Status = domain.ExecutionCompleted
			rows = p.Project(d, opt)
			if !slices.Equal(processIDs(rows), []string{"u", "reply"}) || rows[1].Phase != "" {
				t.Fatalf("%s left header on completed pure reply: %v", mode, processIDs(rows))
			}
		}
	})

	t.Run("interrupted-and-failed-reveal-partial-reply", func(t *testing.T) {
		for _, status := range []domain.ExecutionState{domain.ExecutionInterrupted, domain.ExecutionFailed} {
			for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
				var p ProcessState
				opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Reduced: true}
				d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
					{ID: "u", Kind: "user", TurnID: "t"},
					{ID: "note", Kind: "assistant", TurnID: "t", Text: "先查一下", Final: true},
					{ID: "tool", Kind: "tool", TurnID: "t", Final: true},
					{ID: "partial", Kind: "assistant", TurnID: "t", Text: "已查到一半"},
				}}
				p.Project(d, opt)
				d.Turns[0].Status = status
				rows := p.Project(d, opt)
				if !slices.Equal(processIDs(rows), []string{"u", "process:note", "partial"}) || rows[1].Status != "closed" {
					t.Fatalf("%s/%s did not reveal partial reply: %v", status, mode, processIDs(rows))
				}
			}
		}
	})

	t.Run("explicit-final-answer-still-streams-live", func(t *testing.T) {
		for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
			var p ProcessState
			opt := ProcessOptions{Mode: mode, Connected: true, Following: true, Reduced: true}
			d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
				{ID: "u", Kind: "user", TurnID: "t"},
				{ID: "note", Kind: "assistant", TurnID: "t", Text: "先查一下", Final: true},
				{ID: "tool", Kind: "tool", TurnID: "t", Final: true},
				{ID: "final", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "正在流式输出"},
			}}
			rows := p.Project(d, opt)
			if !slices.Equal(processIDs(rows), []string{"u", "process:note", "final"}) || rows[1].Status != "live" || !p.LiveAnswer {
				t.Fatalf("%s did not stream explicit final_answer live: %v liveAnswer=%v", mode, processIDs(rows), p.LiveAnswer)
			}
		}
	})

	t.Run("fold-collapses-once-on-completion-with-motion", func(t *testing.T) {
		var p ProcessState
		now := time.Unix(100, 0)
		opt := ProcessOptions{Mode: app.ProcessFold, Connected: true, Following: true, Now: now}
		d := domain.SessionDetail{Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}, Items: []domain.Item{
			{ID: "u", Kind: "user", TurnID: "t"},
			{ID: "tool", Kind: "tool", TurnID: "t", Presentation: "command", Final: true},
			{ID: "answer", Kind: "assistant", TurnID: "t", Text: "已完成"},
		}}
		rows := p.Project(d, opt)
		if !slices.Equal(processIDs(rows), []string{"u", "process:tool", "tool", "answer"}) || p.Animating() {
			t.Fatalf("fold animated prematurely while active: %v animating=%v", processIDs(rows), p.Animating())
		}
		opt.Now = now.Add(50 * time.Millisecond)
		d.Turns[0].Status = domain.ExecutionCompleted
		rows = p.Project(d, opt)
		if !p.Animating() || !slices.Equal(processIDs(rows), []string{"u", "process:tool", "tool"}) {
			t.Fatalf("fold did not animate collapse with held answer on completion: %v animating=%v", processIDs(rows), p.Animating())
		}
		opt.Now = opt.Now.Add(ProcessDuration)
		rows = p.Project(d, opt)
		if p.Animating() || !slices.Equal(processIDs(rows), []string{"u", "process:tool", "answer"}) || rows[1].Status != "closed" {
			t.Fatalf("fold did not reveal final answer after collapse: %v animating=%v", processIDs(rows), p.Animating())
		}
	})
}

func TestLatestProcessHeaderRequiresTranscriptEnd(t *testing.T) {
	var p ProcessState
	opt := ProcessOptions{Mode: app.ProcessFocus, Following: true}
	d := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionInterrupted}},
		Items: []domain.Item{{ID: "step", TurnID: "t", Kind: "tool", Presentation: "command", Final: true}},
	}
	rows := p.Project(d, opt)
	if len(rows) != 1 || p.LatestHeader != rows[0].ID || p.LiveHeader != "" {
		t.Fatal("the interrupted process should follow without a live indicator")
	}
	key := p.LatestHeader
	d.Turns[0].Status = domain.ExecutionCompleted
	d.Items = append(d.Items,
		domain.Item{ID: "part1", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: "一", Final: true},
		domain.Item{ID: "part2", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: "二", Final: true})
	p.Project(d, opt)
	if p.LatestHeader != key {
		t.Fatal("multiple final answer items detached the latest process")
	}
	d.History = &domain.HistoryWindow{Newer: true}
	p.Project(d, opt)
	if p.LatestHeader != "" {
		t.Fatal("the end of a partial history window is not the transcript end")
	}
}
