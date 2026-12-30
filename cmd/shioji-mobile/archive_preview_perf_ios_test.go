package main

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestArchivePreviewCacheAndRoundBudget(t *testing.T) {
	if got := previewHistoryRounds(20, 0); got != archivePreviewInitialMaxRounds {
		t.Fatalf("initial preview rounds = %d, want %d", got, archivePreviewInitialMaxRounds)
	}
	if got := previewHistoryRounds(2, 0); got != 2 {
		t.Fatalf("initial preview rounds should honor smaller user preference, got %d", got)
	}
	if got := previewHistoryRounds(20, 100); got != archivePreviewFillMaxRounds {
		t.Fatalf("fill-earlier preview rounds = %d, want %d", got, archivePreviewFillMaxRounds)
	}

	cache := newArchivePreviewCache(2)
	k1 := archivePreviewCacheKey{deviceID: "d1", sessionID: "s1", threadID: "t1", generation: "g1"}
	k2 := archivePreviewCacheKey{deviceID: "d1", sessionID: "s2", threadID: "t2", generation: "g1"}
	k3 := archivePreviewCacheKey{deviceID: "d1", sessionID: "s3", threadID: "t3", generation: "g1"}
	s1 := makeArchivePreviewStamp(domain.Session{ID: "s1", Revision: 3, Status: domain.ExecutionCompleted})
	s2 := makeArchivePreviewStamp(domain.Session{ID: "s2", Revision: 5, Status: domain.ExecutionCompleted})
	s3 := makeArchivePreviewStamp(domain.Session{ID: "s3", Revision: 7, Status: domain.ExecutionCompleted})

	cache.store(k1, s1, domain.SessionDetail{Session: domain.Session{ID: "s1"}, History: &domain.HistoryWindow{First: 1, Last: 2}})
	cache.store(k2, s2, domain.SessionDetail{Session: domain.Session{ID: "s2"}, History: &domain.HistoryWindow{First: 1, Last: 2}})

	// Touch k1 so k2 becomes LRU and gets evicted when k3 is stored.
	if detail, stamp, ok := cache.lookup(k1); !ok || detail.Session.ID != "s1" || stamp != s1 {
		t.Fatalf("expected k1 cache hit, got ok=%v detail=%+v stamp=%+v", ok, detail.Session.ID, stamp)
	}
	cache.store(k3, s3, domain.SessionDetail{Session: domain.Session{ID: "s3"}, History: &domain.HistoryWindow{First: 1, Last: 2}})
	if _, _, ok := cache.lookup(k2); ok {
		t.Fatal("expected LRU entry k2 to be evicted")
	}
	if _, _, ok := cache.lookup(k1); !ok {
		t.Fatal("expected recently accessed k1 to remain cached")
	}
	if _, _, ok := cache.lookup(k3); !ok {
		t.Fatal("expected newest entry k3 to be cached")
	}
}

func TestMobileToolTimelineCachesDisplayRowsAcrossScrollFrames(t *testing.T) {
	a, tester, detail := cachedMobileTranscript(t)
	// Add a tool group to ensure buildDisplayRows exercises group/tool expansion & caching.
	detail.Items = append(detail.Items,
		domain.Item{ID: "tool-1", Order: 41, TurnID: "t1", Kind: "tool", Name: "Read", Presentation: "file-read", Text: "a.go", ActivityOrder: 1, Final: true},
		domain.Item{ID: "tool-2", Order: 42, TurnID: "t1", Kind: "tool", Name: "Read", Presentation: "file-read", Text: "b.go", ActivityOrder: 2, Final: true},
	)
	detail.History.Last = 42
	a.model.Details[detail.Session.ID] = detail
	a.Sync()

	tester.Frame()
	tl := a.toolTimeline(detail.Session)
	if !tl.displayValid || !tl.observeValid {
		t.Fatalf("expected timeline caches to warm on settled frame, displayValid=%v observeValid=%v", tl.displayValid, tl.observeValid)
	}
	if len(tl.cachedDisplay) == 0 {
		t.Fatal("expected cached display rows to be populated")
	}
	firstSlicePtr := &tl.cachedDisplay[0]
	if _, ok := tl.projection.detailItemIDs["cached-1"]; !ok {
		t.Fatal("expected projection detailItemIDs index to contain detail items")
	}

	// Scrolling must reuse the exact cached display slice without rebuilding it.
	state := a.history[detail.Session.ID]
	state.ScrollTo(4, s.Start)
	tester.Frame()
	if !tl.displayValid || &tl.cachedDisplay[0] != firstSlicePtr {
		t.Fatal("expected scroll frame to reuse cached displayRows slice without reallocating")
	}

	// Toggling a tool group must invalidate the cached display rows.
	var groupKey string
	for _, g := range tl.projection.groups {
		groupKey = g.Key
		break
	}
	if groupKey == "" {
		t.Fatal(fmt.Sprintf("expected at least one tool group in projection, got %d rows", len(mobileclient.TranscriptRows(tl.projection.items, nil, true, detail.History))))
	}
	tl.Toggle(groupKey)
	if tl.displayValid {
		t.Fatal("expected Toggle to invalidate cached display rows")
	}
	a.bump(tl.tick)
	tester.Frame()
	// Disclosure animation settles after advancing past its duration, repopulating the cache.
	tester.Advance(time.Second)
	if !tl.displayValid {
		t.Fatal("expected display cache to repopulate after toggle settles")
	}
}

func TestConversationPreviewKeepsLiveToolsFolded(t *testing.T) {
	session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
	cached := domain.SessionDetail{
		Session: session, HistoryLoaded: true,
		Turns: []domain.Turn{{ID: "turn", Status: domain.ExecutionRunning}},
		Items: []domain.Item{{ID: "prompt", TurnID: "turn", Order: 1, Kind: "user", Text: "使用 local-release", Status: "sent", Final: true}},
	}
	for _, tc := range []struct{ mixed, refresh bool }{
		{false, false}, {false, true}, {true, false}, {true, true},
	} {
		mixed, refresh := tc.mixed, tc.refresh
		fresh := cached
		for i := 1; i <= 12; i++ {
			if mixed && i > 1 {
				fresh.Items = append(fresh.Items, domain.Item{
					ID: fmt.Sprint("note-", i), TurnID: "turn", Order: int64(len(fresh.Items) + 1),
					Kind: "assistant", Phase: "commentary", Text: fmt.Sprint("检查进度 ", i), Final: true,
				})
			}
			fresh.Items = append(fresh.Items, domain.Item{
				ID: fmt.Sprint("cmd-", i), TurnID: "turn", Order: int64(len(fresh.Items) + 1), ActivityOrder: int64(i),
				Kind: "tool", Presentation: "command", Name: fmt.Sprint("check-", i), Final: i < 12,
			})
		}
		t.Run(fmt.Sprintf("mixed=%t/refresh=%t", mixed, refresh), func(t *testing.T) {
			a := newAlignmentTestApp(session, cached)
			a.model.Preferences.CollapseLatestTools = false
			live := a.transcriptRuntimeFor(session.ID)
			live.readVisit = [3]string{"s", "turn", "reply"}
			preview := &archiveTranscript{
				list:      newMobileTranscriptList(),
				fitHeight: func(float32) {},
				timeline:  mobileToolTimeline{thread: session.ThreadID, bodies: make(map[string]*bool)},
			}
			loaded := ui.NewSignal(!refresh)
			tester := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Dynamic(func() {
						detail := cached
						if loaded.Get() {
							detail = fresh
						}
						preview.list.ScrollToEnd()
						a.renderTranscript(nil, session, detail, false, nil, preview, nil, ui.Element{}, firstSubmissionView{})
					})
				})
			}, 370, 500)
			defer tester.Close()
			tester.Frame()
			if refresh {
				if !tester.HasText("使用 local-release") {
					t.Fatal("expected cached prompt before refresh")
				}
				loaded.Set(true)
				tester.Frame()
			}
			for _, dt := range []time.Duration{0, 100 * time.Millisecond, time.Second} {
				tester.Advance(dt)
				if mixed && !tester.HasText("检查进度 12") {
					t.Fatalf("missing latest update: %v", tester.Texts())
				}
				if tester.HasText("check-12") || tester.HasText("1 次工具调用") || preview.timeline.hasLiveOpenGroup || !tester.HasText("12 次工具调用") || !tester.HasText("使用 local-release") {
					t.Fatalf("expected only the tool summary below the prompt: %v", tester.Texts())
				}
			}
			if live.readVisit[2] != "reply" || a.model.Preferences.CollapseLatestTools {
				t.Fatal("preview changed the open conversation's read state or disclosure preference")
			}
		})
	}
}

func TestConversationPreviewCountsOnlyToolsAfterLatestInput(t *testing.T) {
	items := []domain.Item{
		{ID: "old", TurnID: "t", Order: 1, Kind: "tool"},
		{ID: "steer", TurnID: "t", Order: 2, Kind: "user"},
		{ID: "last-of-group", TurnID: "t", Order: 6, Kind: "tool"},
		{ID: "note", TurnID: "t", Order: 7, Kind: "assistant", Phase: "commentary", Text: "继续核对"},
		{ID: "last", TurnID: "t", Order: 8, Kind: "tool"},
	}
	history := &domain.HistoryWindow{Groups: []domain.HistoryToolGroup{
		{ID: "partial", TurnID: "t", First: 3, Last: 6, Count: 4},
	}}
	detail := domain.SessionDetail{Items: items, History: history}
	rows := mobileclient.TranscriptRows(items, nil, true, history)
	var timeline mobileclient.ToolTimeline
	p := mobileTranscriptProjection{items: items, rows: rows, groups: timeline.Groups(items, rows, detail, true, true)}
	p.compactPreview()
	if len(p.groups) != 1 || p.groups[4].Count != 5 || len(p.rows) != 3 || p.rows[0].First != 1 {
		t.Fatalf("expected steer, progress and five calls, got %+v %+v", p.rows, p.groups)
	}
}

func TestConversationPreviewPreservesAnswerAfterLateTools(t *testing.T) {
	items := []domain.Item{
		{ID: "prompt", TurnID: "t", Kind: "user"},
		{ID: "note", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "核对中"},
		{ID: "tool", TurnID: "t", Kind: "tool"},
		{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: "核对完成"},
		{ID: "late", TurnID: "t", Kind: "tool"},
		{ID: "ask", TurnID: "t", Kind: "assistant", Phase: "commentary", Questions: []domain.Question{{ID: "q"}}},
	}
	detail := domain.SessionDetail{Items: items}
	rows := mobileclient.TranscriptRows(items, nil, true, nil)
	var timeline mobileclient.ToolTimeline
	p := mobileTranscriptProjection{items: items, rows: rows, groups: timeline.Groups(items, rows, detail, true, true)}
	p.compactPreview()
	if len(p.groups) != 0 || len(p.rows) != 3 || p.rows[0].First != 0 || p.rows[1].First != 3 || p.rows[2].First != 5 {
		t.Fatalf("expected only prompt, answer and question, got %+v", p.rows)
	}
}

func TestConversationPreviewMeasuresBeyondCompactViewport(t *testing.T) {
	session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionCompleted}
	detail := domain.SessionDetail{Session: session, HistoryLoaded: true,
		Items: []domain.Item{
			{ID: "question", Order: 1, Kind: "user", Text: "使用 local-release 检查发布准备情况。", Final: true},
			{ID: "reply", Order: 2, Kind: "assistant", Text: "我会先核对版本号和工作区状态，再检查构建与签名配置。", Final: true},
		},
	}
	a := newAlignmentTestApp(session, detail)
	var height float32
	var requests int
	preview := &archiveTranscript{
		page:        ui.NewSignal(&detail),
		list:        newMobileTranscriptList(),
		fitHeight:   func(h float32) { height = h },
		fillEarlier: func() { requests++ },
	}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			preview.ctx = ui.Current()
			ui.Text("使用local-release").Style(s.Height(44))
			ui.Show(func() bool { return preview.page.Get() != nil }, func() {
				a.renderTranscript(nil, session, *preview.page.Peek(), false, nil, preview, nil, ui.Element{}, firstSubmissionView{})
			})
		})
	}, 370, 88)
	defer tester.Close()
	tester.Frame()
	short := height
	if short <= 88 || short >= 500 {
		t.Fatalf("compact viewport should report the full height of the short conversation, got %.1f", short)
	}
	tester.Resize(370, 500)
	tester.Frame()
	if height < short-1 || height > short+1 {
		t.Fatalf("content height changed from %.1f to %.1f with more space", short, height)
	}
	if requests != 0 {
		t.Fatal("requested history for a complete conversation")
	}
	mounted := preview.list.el
	page := detail
	page.History = &domain.HistoryWindow{First: 2, Last: 3, Older: true}
	preview.showPage(page)
	tester.Frame()
	if requests == 0 || height != short {
		t.Fatalf("expected a read without reserving blank space, got %d reads, %.1f pt", requests, height)
	}
	tester.Resize(370, short)
	tester.Frame()
	prompt, ok := tester.Find(detail.Items[0].Text)
	if !ok {
		t.Fatal("missing current prompt before loading earlier history")
	}
	filled := detail
	filled.Items = append([]domain.Item{{ID: "earlier", Kind: "assistant", Text: "更早的记录。", Final: true}}, detail.Items...)
	preview.showPage(filled)
	tester.Frame()
	if mounted == nil || preview.list.el != mounted {
		t.Fatal("prefix load replaced the mounted list")
	}
	if height <= short || !tester.HasText("更早的记录。") {
		t.Fatalf("expected the card to grow after receiving history, got %.1f pt", height)
	}
	// At every intermediate height the same prompt must keep its distance
	// from the bottom, including the frame before the card starts growing.
	full := height
	for _, h := range []float32{short, (short + full) / 2, full} {
		tester.Resize(370, h)
		tester.Frame()
		current, found := tester.Find(detail.Items[0].Text)
		delta := (h - current.Y) - (short - prompt.Y)
		if !found || delta < -1 || delta > 1 {
			t.Fatalf("prompt moved relative to bottom at height %.1f: found=%v delta=%.1f", h, found, delta)
		}
	}
}

func TestConversationPreviewLooksPastActivityOnlyPage(t *testing.T) {
	session := domain.Session{ID: "s", ThreadID: "thread"}
	detail := domain.SessionDetail{Session: session,
		History: &domain.HistoryWindow{First: 3, Last: 3, Older: true},
		Items:   []domain.Item{{ID: "work", Order: 3, Kind: "assistant", WorkID: "background", Text: "后台活动"}},
	}
	a := newAlignmentTestApp(session, detail)
	reads := 0
	preview := &archiveTranscript{list: newMobileTranscriptList(), fitHeight: func(float32) {}, fillEarlier: func() { reads++ }}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.renderTranscript(nil, session, detail, false, nil, preview, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 370, 240)
	defer tester.Close()
	tester.Frame()
	if reads != 1 || tester.HasText("后台活动") {
		t.Fatalf("expected one history read for an empty page, got %d, %v", reads, tester.Texts())
	}
}

func TestConversationPreviewIgnoresLiveTranscriptRevisions(t *testing.T) {
	session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{Session: session, HistoryLoaded: true,
		Items: []domain.Item{{ID: "prompt", Order: 1, Kind: "user", Text: "原来的问题", Final: true},
			{ID: "reply", Order: 2, Kind: "assistant", Text: "第一条回复", Final: true}},
	}
	a := newAlignmentTestApp(session, detail)
	preview := &archiveTranscript{list: newMobileTranscriptList(), fitHeight: func(float32) {}}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.renderTranscript(nil, session, snapshotPreviewDetail(detail), false, nil, preview, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 370, 240)
	defer tester.Close()
	tester.Frame()
	reply, ok := tester.Find("第一条回复")
	if !ok {
		t.Fatal(tester.Texts())
	}
	projection := preview.timeline.observeStamp.projection
	if projection == nil {
		t.Fatal("preview did not mount")
	}
	detail.Items[1].Text = "正在生成的另一条回复"
	a.model.Sequence++
	a.bump(a.transcriptRev(session.ID))
	tester.Advance(time.Second)
	if preview.timeline.observeStamp.projection != projection || projection.items[1].Text != "第一条回复" {
		t.Fatal("live event rebuilt or mutated the preview projection")
	}
	after, ok := tester.Find("第一条回复")
	if !ok || after != reply || tester.HasText("正在生成的另一条回复") {
		t.Fatalf("open snapshot followed live session: %v", tester.Texts())
	}
}

func TestConversationPreviewRefreshesBeforeShowingCachedHistory(t *testing.T) {
	current := archivePreviewStamp{revision: 3, status: domain.ExecutionCompleted}
	if !current.usable(current, true) {
		t.Fatal("complete, unchanged history should be immediate")
	}
	running := archivePreviewStamp{revision: 3, status: domain.ExecutionRunning}
	if running.usable(running, true) || running.usable(current, true) || current.usable(running, true) {
		t.Fatal("must not flash stale history before reading the latest page")
	}
	if !running.usable(running, false) {
		t.Fatal("lost offline preview")
	}
	edited := current
	edited.revision++
	if current.usable(edited, false) || current.usable(edited, true) {
		t.Fatal("showed replaced history")
	}
}
