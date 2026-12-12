package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestGlobalSearchLocatesTheExactMessageAfterHistoryArrives(t *testing.T) {
	m := layoutModel()
	m.Drafts["session:s"] = "普通草稿保留"
	delete(m.Details, "s")
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	ui.Click("搜索")
	v.searchText, v.searchResultsQuery = "needle", "needle"
	json.Unmarshal([]byte(`[{"sessionId":"s","workspaceId":"w","title":"Layout","itemId":"target","matchStart":7,"matchEnd":13,"snippet":"Target needle"}]`), &v.searchResults)
	v.Sync()
	ui.Frame()
	if err := ui.Click("搜索结果：Layout，Example"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(200 * time.Millisecond)
	if ui.HasText("Target needle") {
		t.Fatal("unloaded history was fabricated")
	}
	d := domain.SessionDetail{Session: m.Snapshot.Sessions[0]}
	for i := 0; i < 60; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("earlier", i), Kind: "assistant", Text: strings.Repeat("Earlier history.\n\n", 3), Final: true})
	}
	d.Items = append(d.Items, domain.Item{ID: "target", Kind: "user", Text: "Target needle", Status: "sent", Final: true}, domain.Item{ID: "tail", Kind: "assistant", Text: strings.Repeat("Later history\n\n", 30), Final: true})
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(900 * time.Millisecond)
	text, ok := ui.Find("Target needle")
	if !ok || text.Y < 95 || text.Y > 200 || ui.HasText("在会话中查找") || !ui.Focused("消息输入") || m.Drafts["session:s"] != "普通草稿保留" {
		t.Fatal("late history did not locate the actual match", text, v.findState().target, v.findState().geometry, v.findState().placement, v.historyRowBounds["target"])
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(200 * time.Millisecond)
	if !ui.Focused("消息输入") {
		t.Fatal("search close did not restore input")
	}
}

func TestConversationFindExcludesToolsAndReasoningEvenWhenExpanded(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "user-1", Kind: "user", Text: "User marker question", Status: "sent", Final: true},
		{ID: "reason-1", Kind: "reasoning", Presentation: "reasoning", Text: "Thinking marker detail", Final: true},
		{ID: "tool-a", Kind: "tool", Text: "Tool marker output", Name: "First tool", Final: true},
		{ID: "between", Kind: "assistant", Text: "Assistant marker reply", Final: true},
		{ID: "tool-b", Kind: "tool", Text: "Other marker output", Name: "Second tool", Final: true},
		{ID: "end", Kind: "assistant", Text: "Final reply", Final: true},
	}
	m.Details["s"] = d
	m.FoldToolHistory["s"] = true
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	// Even after explicitly expanding tools and reasoning, search only matches user and assistant prose.
	m.SetToolDisclosure("tool-group:s/tool-a", app.ToolOpenedAfterProse)
	m.Collapsed[v.commandOutputKey("tool-a", "")] = false
	m.Collapsed["activity:s/reason-1"] = false
	v.Sync()
	ui.Frame()
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("marker")
	ui.Advance(600 * time.Millisecond)
	if !ui.HasText("1/2") && !ui.HasText("2/2") {
		t.Fatalf("expected exactly 2 prose matches (user + assistant), got total=%d entries=%+v", v.findState().total, v.findState().entries)
	}
	for _, e := range v.findState().entries {
		if e.id != "user-1" && e.id != "between" {
			t.Fatalf("non-prose item entered find scope: %+v", e)
		}
	}
	if !m.Collapsed["tool-group:s/tool-b"] {
		t.Fatal("find expanded an unrelated collapsed tool group")
	}
}

func TestConversationFindIsIndependentInParallelPanes(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "a", Kind: "assistant", Text: "Alpha answer", Final: true}}
	m.Details["s"] = d
	other := d
	other.Session.ID, other.Session.Title = "other", "Other session"
	other.Items = []domain.Item{{ID: "b", Kind: "assistant", Text: "Beta answer", Final: true}}
	m.Details["other"] = other
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, other.Session)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1600, 900)
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("Alpha")
	v.Sync()
	ui.Advance(400 * time.Millisecond)
	v.openParallel("other")
	ui.Frame()
	ui.Advance(350 * time.Millisecond)
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("Beta")
	ui.Advance(400 * time.Millisecond)
	if v.finds["s"].query != "Alpha" || v.secondary.findState().query != "Beta" || v.finds["s"].target.id != "a" || v.secondary.findState().target.id != "b" {
		t.Fatal("find state crossed pane/session ownership")
	}
	v.closeParallel()
	ui.Frame()
	v.openParallel("other")
	ui.Frame()
	if v.secondary.findState().query != "Beta" {
		t.Fatal("closing the second pane discarded its query")
	}
}

func TestGlobalFindNeverExpandsToolGroups(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "command", Kind: "tool", Name: "Run command", Text: "Target marker", Final: true},
		{ID: "reply", Kind: "assistant", Text: "Done with marker", Final: true},
	}
	m.Details["s"] = d
	m.FoldToolHistory["s"] = true
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	ui.Click("搜索")
	v.searchText, v.searchResultsQuery = "marker", "marker"
	// Simulate an older worker returning a tool ItemID: clicking the result must
	// never expand the tool group or stall waiting for history.
	v.searchResults = []domain.SearchResult{{SessionID: "s", WorkspaceID: "w", Title: "Layout", ItemID: "command", MatchStart: 7, MatchEnd: 13}}
	v.Sync()
	ui.Frame()
	if err := ui.Click("搜索结果：Layout，Example"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(600 * time.Millisecond)
	if ui.HasText("Target marker") || !m.Collapsed["tool-group:s/command"] || v.findState().mode != findClosed {
		t.Fatalf("global search expanded a collapsed tool group or stalled: collapsed=%v mode=%v", m.Collapsed["tool-group:s/command"], v.findState().mode)
	}
	// Clicking a prose result locates it while keeping the preceding tool group folded.
	ui.Click("搜索")
	v.searchText, v.searchResultsQuery = "marker", "marker"
	v.searchResults = []domain.SearchResult{{SessionID: "s", WorkspaceID: "w", Title: "Layout", ItemID: "reply", MatchStart: 10, MatchEnd: 16}}
	v.Sync()
	ui.Frame()
	if err := ui.Click("搜索结果：Layout，Example"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(600 * time.Millisecond)
	if !m.Collapsed["tool-group:s/command"] || v.findState().target.id != "reply" {
		t.Fatalf("global search prose jump expanded tool group or missed reply: collapsed=%v target=%+v", m.Collapsed["tool-group:s/command"], v.findState().target)
	}
}

func TestConversationFindKeepsOriginalUTF8OffsetsAfterLowercasing(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "unicode", Kind: "user", Text: "😀İx", Status: "sent", Final: true}}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("ix")
	v.Sync()
	ui.Advance(600 * time.Millisecond)
	target := v.findState().target
	if !ui.HasText("1/1") || target.start != 4 || target.end != 7 {
		t.Fatal("case mapping changed the source byte offsets", target, ui.Texts())
	}
}

func TestPreviousFindAfterTheSelectedMessageDisappearsChoosesTheLastMatch(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "removed", Kind: "assistant", Text: "marker one", Final: true}, {ID: "earlier", Kind: "assistant", Text: "marker two", Final: true}, {ID: "last", Kind: "assistant", Text: "marker three", Final: true}}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("marker")
	v.Sync()
	ui.Advance(500 * time.Millisecond)
	d.Items = d.Items[1:]
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Key(n.Shift, n.KeyEnter)
	ui.Advance(500 * time.Millisecond)
	if v.findState().target.id != "last" {
		t.Fatal("previous skipped the last surviving match", v.findState().target)
	}
}

func TestFindTrimsQueryConsistentlyForCountingAndLocating(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "space", Kind: "assistant", Text: "needle", Final: true}}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	ui.Key(n.Cmd, n.KeyF)
	ui.Type(" needle ")
	v.Sync()
	ui.Advance(600 * time.Millisecond)
	if !ui.HasText("1/1") || v.findState().target.id != "space" || v.findState().placement != findPositioned {
		t.Fatal("counted a trimmed query without locating it", v.findState().target)
	}
}

func TestConversationFindRevealsDeepOffscreenMatchesInTallRepliesAndTables(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = 37
	d := m.Details["s"]
	d.History = &domain.HistoryWindow{First: 10900, Last: 10941, Older: true}
	d.Items = []domain.Item{
		{ID: "tail-reply", Kind: "assistant", Order: 10941, Text: "尾部回复中的生态复审说明。", Final: true},
	}
	m.Details["s"] = d
	ctrl := app.NewController("")
	v := New(m, ctrl, "")
	ui := n.NewTester(v.View, 1200, 820)
	v.Sync()
	ui.Frame()

	yellowInViewport := func() int {
		im := ui.Image()
		count := 0
		for y := 70; y < 700; y++ {
			for x := 320; x < 1150; x++ {
				p := im.RGBAAt(x, y)
				if p.R > 180 && p.G > 140 && p.B < 150 {
					count++
				}
			}
		}
		return count
	}

	ui.Key(n.Cmd, n.KeyF)
	ui.Type("生态复审")
	ui.Advance(400 * time.Millisecond)

	j := historyJob(t, v, "session.matches")
	b, _ := json.Marshal(domain.HistoryMatches{
		SessionID: "s",
		Query:     "生态复审",
		Matches: []domain.HistoryMatch{
			{ID: "early-table", Kind: "assistant", Order: 390, Count: 1, Start: 0, End: 12},
			{ID: "tall-list", Kind: "assistant", Order: 10039, Count: 2, Start: 0, End: 12},
			{ID: "tail-reply", Kind: "assistant", Order: 10941, Count: 1, Start: 0, End: 12},
		},
	})
	j.Apply(m, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(400 * time.Millisecond)
	if !ui.HasText("4/4") {
		t.Fatalf("expected initial selection on loaded tail match 4/4, got current=%d total=%d", v.findState().current, v.findState().total)
	}

	// Step to 1/4: deep match inside a Markdown table far below the top of the row (>1500 DIPs down).
	ui.Key(0, n.KeyEnter)
	ui.Frame()
	j = historyJob(t, v, "session.history")
	if q := j.Input.(domain.HistoryQuery); q.AroundID != "early-table" {
		t.Fatalf("expected AroundID=early-table, got %+v", q)
	}
	earlyBody := strings.Repeat("这是很长的背景说明段落，用来把后面的表格推到首屏视口以下很远的位置。\n\n", 36) +
		"| 入口 | 处理逻辑 |\n|---|---|\n| ① 满 90 天保优期结束 | 到期后防弹衣自动失效，等下一次生态复审推新评级时正常处理。 |\n\n" +
		strings.Repeat("后续补充说明段落。\n\n", 10)
	earlyPage := domain.SessionDetail{
		Session:       d.Session,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 390, Last: 390, Older: true, Newer: true},
		Items:         []domain.Item{{ID: "early-table", Kind: "assistant", Order: 390, Text: earlyBody, Final: true}},
	}
	b, _ = json.Marshal(earlyPage)
	j.Apply(m, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(800 * time.Millisecond)
	if s := v.findState(); s.target.id != "early-table" || s.placement != findPositioned || !s.hasOffset {
		t.Fatalf("match 1/4 in deep table was not positioned: target=%+v placement=%v hasOffset=%v", s.target, s.placement, s.hasOffset)
	}
	if y := yellowInViewport(); y < 30 {
		t.Fatalf("match 1/4 in deep table is not visible/highlighted in viewport: yellow=%d offset=%.1f", y, v.findState().matchOffsetY)
	}

	// Step to 2/4: deep match inside a very tall Markdown list reply (>1600 DIPs down),
	// followed by match 3/4 even deeper inside the same reply.
	ui.Key(0, n.KeyEnter)
	ui.Frame()
	j = historyJob(t, v, "session.history")
	if q := j.Input.(domain.HistoryQuery); q.AroundID != "tall-list" {
		t.Fatalf("expected AroundID=tall-list, got %+v", q)
	}
	tallBody := strings.Repeat("前置核对细节段落，确保正文高度远超整个窗口高度。\n\n", 40) +
		"- 现象：直通生态申诉后等生态复审回调再落标。\n\n" +
		strings.Repeat("中间间隔段落，让下一处匹配位于更下方视口之外。\n\n", 30) +
		"- 风险：如果生态复审耗时超过倒计时会提前降级。\n\n" +
		strings.Repeat("末尾收尾段落。\n\n", 10)
	tallPage := domain.SessionDetail{
		Session:       d.Session,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 10039, Last: 10039, Older: true, Newer: true},
		Items:         []domain.Item{{ID: "tall-list", Kind: "assistant", Order: 10039, Text: tallBody, Final: true}},
	}
	b, _ = json.Marshal(tallPage)
	j.Apply(m, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(800 * time.Millisecond)
	if s := v.findState(); s.target.id != "tall-list" || s.placement != findPositioned || !s.hasOffset {
		t.Fatalf("match 2/4 in tall reply was not positioned: target=%+v placement=%v hasOffset=%v", s.target, s.placement, s.hasOffset)
	}
	if y := yellowInViewport(); y < 30 {
		t.Fatalf("match 2/4 in tall reply is not visible/highlighted in viewport: yellow=%d offset=%.1f", y, v.findState().matchOffsetY)
	}
	offset2 := v.findState().matchOffsetY

	// Step to 3/4 inside the SAME tall reply (offscreen below match 2/4).
	ui.Key(0, n.KeyEnter)
	ui.Frame()
	ui.Advance(800 * time.Millisecond)
	if s := v.findState(); s.target.id != "tall-list" || s.current != 2 || s.placement != findPositioned || !s.hasOffset || s.matchOffsetY <= offset2+200 {
		t.Fatalf("match 3/4 inside same tall reply did not scroll deeper: current=%d placement=%v offset2=%.1f offset3=%.1f", s.current, s.placement, offset2, s.matchOffsetY)
	}
	if y := yellowInViewport(); y < 30 {
		t.Fatalf("match 3/4 inside same tall reply is not visible/highlighted in viewport: yellow=%d", y)
	}
}

func TestConversationFindKeepsTheKeywordMarkedUntilClosed(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "reply", Kind: "assistant", Text: "先看 **旋转** 的含义。\n\n```go\n// 旋转只改变局部结构\n```\n\n再解释一次旋转。", Final: true}}
	m.Details["s"] = d
	m.Drafts["session:s"] = "保留普通草稿"
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	ui.Click("消息输入")
	ui.Key(n.Cmd, n.KeyF)
	if !ui.Focused("在会话中查找") {
		t.Fatal("Cmd+F did not focus the conversation find field")
	}
	ui.Type("旋转")
	v.Sync()
	ui.Advance(600 * time.Millisecond)
	if !ui.HasText("1/3") {
		t.Fatal("find did not count repeated matches across prose and code", v.findState(), ui.Texts())
	}
	yellow := func() int {
		im := ui.Image()
		count := 0
		for y := transcriptStartInset; y < 650; y++ {
			for x := 350; x < 1150; x++ {
				p := im.RGBAAt(x, y)
				if p.R > 180 && p.G > 140 && p.B < 150 {
					count++
				}
			}
		}
		return count
	}
	if yellow() < 30 {
		t.Fatal("selected keyword has no yellow mark after its entrance")
	}
	ui.Advance(time.Second)
	if yellow() < 30 {
		t.Fatal("keyword mark disappeared before its reading pause")
	}
	ui.Advance(10 * time.Second)
	if yellow() < 30 {
		t.Fatal("keyword mark disappeared while find remained open")
	}
	ui.Key(0, n.KeyEnter)
	ui.Advance(600 * time.Millisecond)
	if !ui.HasText("2/3") || yellow() < 30 {
		t.Fatal("next match did not navigate into the code block and mark it")
	}
	ui.Key(n.Shift, n.KeyEnter)
	ui.Advance(600 * time.Millisecond)
	if !ui.HasText("1/3") {
		t.Fatal("Shift+Enter did not find the previous match")
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("在会话中查找") || yellow() != 0 || !ui.Focused("消息输入") || m.Drafts["session:s"] != "保留普通草稿" {
		t.Fatal("closing find lost focus or the ordinary draft")
	}
}

func TestGlobalFindTargetsNewSecondarySession(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	other := d
	other.Session.ID, other.Session.Title = "other", "Other"
	target := d
	target.Session.ID, target.Session.Title = "target", "Target session"
	target.Items = []domain.Item{{ID: "target-message", Kind: "assistant", Text: "needle", Final: true}}
	m.Details["other"], m.Details["target"] = other, target
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, other.Session, target.Session)
	v := New(m, nil, "")
	tester := n.NewTester(v.View, 1600, 900)
	v.openParallel("other")
	v.Sync()
	tester.Frame()
	tester.Click("搜索")
	v.searchText, v.searchResultsQuery = "needle", "needle"
	v.searchResults = []domain.SearchResult{{SessionID: "target", WorkspaceID: "w", Title: "Target session", ItemID: "target-message", MatchStart: 0, MatchEnd: 6}}
	v.Sync()
	tester.Frame()
	if err := tester.Click("搜索结果：Target session，Example"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(800 * time.Millisecond)
	if m.SecondarySessionID != "target" || v.secondary.findState().target.id != "target-message" {
		t.Fatalf("secondary=%s secondaryfind=%+v rootfind=%+v", m.SecondarySessionID, v.secondary.findState().target, v.findState().target)
	}
}

func TestConversationFindPositionsLongReplyAccuratelyWithinContent(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < 12; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("u%d", i), Kind: "user", Text: fmt.Sprintf("Question %d", i), Status: "sent", Final: true})
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("a%d", i), Kind: "assistant", Text: strings.Repeat("Normal paragraph content for spacing.\n\n", 5), Final: true})
	}
	d.Items = append(d.Items, domain.Item{
		ID:    "long-reply",
		Kind:  "assistant",
		Text:  strings.Repeat("Leading filler line.\n\n", 18) + "Deep target keyword here.\n\n" + strings.Repeat("Trailing filler line.\n\n", 18),
		Final: true,
	})
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 820)
	v.Sync()
	ui.Advance(time.Second)
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("Deep target keyword")
	ui.Advance(time.Second)
	s := v.findState()
	if s.target.id != "long-reply" || s.placement != findPositioned || !s.hasOffset {
		t.Fatalf("find did not position inside long reply: target=%+v placement=%v hasOffset=%v", s.target, s.placement, s.hasOffset)
	}
	if box, ok := ui.Find("Deep target keyword here."); !ok || box.Y < 60 || box.Y > 220 {
		t.Fatalf("deep match was not aligned near the reading area: box=%+v ok=%v", box, ok)
	}
}

func TestGlobalSearchIntoOlderPagedWindowFinishesSessionLoading(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = 37
	targetSession := m.Snapshot.Sessions[0]
	targetSession.ID = "target-session"
	targetSession.Title = "Older target"
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, targetSession)
	delete(m.Details, targetSession.ID)

	ctrl := app.NewController("")
	v := New(m, ctrl, "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Frame()

	ui.Click("搜索")
	v.searchText, v.searchSent, v.searchResultsQuery = "needle", "needle", "needle"
	v.searchResults = []domain.SearchResult{{
		SessionID:   targetSession.ID,
		WorkspaceID: "w",
		Title:       targetSession.Title,
		ItemID:      "old-hit",
		MatchStart:  0,
		MatchEnd:    6,
		Snippet:     "needle in older window",
	}}
	v.Sync()
	ui.Frame()
	if err := ui.Click("搜索结果：Older target，Example"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !v.loadingBlocksComposer() {
		t.Fatal("expected loading overlay while waiting for target session history")
	}

	// Simulate $select returning the latest window (which does not include old-hit).
	latest := domain.SessionDetail{
		Session:       targetSession,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 600, Last: 600, Older: true},
		Items:         []domain.Item{{ID: "latest-msg", Kind: "assistant", Order: 600, Text: "Latest tail", Final: true}},
	}
	m.Details[targetSession.ID] = latest
	v.Sync()
	ui.Frame()

	// syncPagedHistory should request AroundID for old-hit; session loading stays
	// active instead of flashing the latest window and then getting stuck when
	// AroundID returns Newer: true.
	j := historyJob(t, v, "session.history")
	if q := j.Input.(domain.HistoryQuery); q.AroundID != "old-hit" {
		t.Fatalf("expected AroundID=old-hit, got %+v", q)
	}
	olderPage := domain.SessionDetail{
		Session:       targetSession,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 100, Last: 101, Older: true, Newer: true},
		Items: []domain.Item{
			{ID: "old-hit", Kind: "assistant", Order: 100, Text: "needle in older window", Final: true},
			{ID: "old-after", Kind: "assistant", Order: 101, Text: "following text", Final: true},
		},
	}
	b, _ := json.Marshal(olderPage)
	j.Apply(m, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	if v.loadingBlocksComposer() || ui.HasText("正在读取会话") {
		t.Fatalf("global search stuck in session loading after AroundID page arrived: sessionLoad=%+v", v.sessionLoad)
	}
	if !ui.HasText("needle in older window") {
		t.Fatalf("target message not rendered after global search: %v", ui.Texts())
	}
	if v.findState().target.id != "old-hit" {
		t.Fatalf("global search did not locate old-hit: %+v", v.findState().target)
	}
}

func TestLeavingAndReenteringSessionExitsConversationFind(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "a", Kind: "assistant", Text: "Alpha needle", Final: true}}
	m.Details["s"] = d
	other := d
	other.Session.ID, other.Session.Title = "other", "Other session"
	other.Items = []domain.Item{{ID: "b", Kind: "assistant", Text: "Beta reply", Final: true}}
	m.Details["other"] = other
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, other.Session)

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1400, 860)
	v.Sync()
	ui.Frame()
	ui.Key(n.Cmd, n.KeyF)
	ui.Type("needle")
	ui.Advance(400 * time.Millisecond)
	if !ui.HasText("在会话中查找") || v.findState().mode != findLocal {
		t.Fatal("find bar did not open")
	}

	// Switch to another session and return: find must be closed.
	v.navigateSession("other", "w")
	ui.Frame()
	v.navigateSession("s", "w")
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("在会话中查找") || v.findState().mode != findClosed {
		t.Fatalf("re-entering session kept conversation find open: mode=%v", v.findState().mode)
	}

	// Re-open find, navigate to Devices, then return: find must also close.
	ui.Key(n.Cmd, n.KeyF)
	ui.Advance(200 * time.Millisecond)
	if v.findState().mode != findLocal {
		t.Fatal("find bar did not reopen")
	}
	v.devices = true
	v.Sync()
	ui.Frame()
	v.devices = false
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("在会话中查找") || v.findState().mode != findClosed {
		t.Fatalf("returning from devices view kept conversation find open: mode=%v", v.findState().mode)
	}

	// Re-open find, go to Home, then return: find must also close.
	ui.Key(n.Cmd, n.KeyF)
	ui.Advance(200 * time.Millisecond)
	if v.findState().mode != findLocal {
		t.Fatal("find bar did not reopen before home")
	}
	v.home()
	ui.Frame()
	v.navigateSession("s", "w")
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("在会话中查找") || v.findState().mode != findClosed {
		t.Fatalf("returning from home kept conversation find open: mode=%v", v.findState().mode)
	}
}

func TestConversationFindRevealsWideTableCellAndStepsUpwardInTallReply(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	body := "顶部第一处生态复审说明。\n\n" +
		strings.Repeat("中间长正文段落用于把两处匹配拉远超过一整屏高度。\n\n", 42) +
		"| 列一说明较长文本 | 列二说明较长文本 | 列三说明较长文本 | 列四说明较长文本 | 列五说明较长文本 |\n" +
		"|---|---|---|---|---|\n" +
		"| 单元格甲内容占位文本 | 单元格乙内容占位文本 | 单元格丙内容占位文本 | 单元格丁内容占位文本 | 最右侧的生态复审回调 |\n"
	d.Items = []domain.Item{{ID: "tall", Kind: "assistant", Text: body, Final: true}}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1100, 800)
	v.Sync()
	ui.Advance(time.Second)

	yellowInViewport := func() int {
		im := ui.Image()
		count := 0
		for y := 70; y < 700; y++ {
			for x := 300; x < 1060; x++ {
				p := im.RGBAAt(x, y)
				if p.R > 180 && p.G > 140 && p.B < 150 {
					count++
				}
			}
		}
		return count
	}

	ui.Key(n.Cmd, n.KeyF)
	ui.Type("生态复审")
	ui.Advance(800 * time.Millisecond)
	if !ui.HasText("1/2") && !ui.HasText("2/2") {
		t.Fatalf("expected 2 matches, got current=%d total=%d", v.findState().current, v.findState().total)
	}
	if y := yellowInViewport(); y < 30 {
		t.Fatalf("initial match not visibly highlighted: yellow=%d", y)
	}
	// Step to the other match (either deep wide table or top of the tall reply).
	ui.Key(0, n.KeyEnter)
	ui.Advance(900 * time.Millisecond)
	if y := yellowInViewport(); y < 30 {
		t.Fatalf("second match (across full viewport height / wide table) not visibly highlighted: yellow=%d current=%d", y, v.findState().current)
	}
	// Step back via Shift+Enter to verify upward offscreen reveal inside the same tall reply.
	ui.Key(n.Shift, n.KeyEnter)
	ui.Advance(900 * time.Millisecond)
	if y := yellowInViewport(); y < 30 {
		t.Fatalf("stepping backward to earlier offscreen match failed to highlight: yellow=%d current=%d", y, v.findState().current)
	}
}
