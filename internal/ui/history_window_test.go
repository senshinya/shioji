package ui

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestPagedHistoryShowsCompleteToolCountAndKeepsManualExpansion(t *testing.T) {
	v := toolTailFixture(2)
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.Items[1].Order = 100
	d.Items[2].Order = 101
	d.History = &domain.HistoryWindow{First: 100, Last: 101, Older: true, ContextID: d.Items[0].ID, Groups: []domain.HistoryToolGroup{{ID: "original-call", TurnID: "t", First: 2, Last: 101, Count: 100}}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("100 次工具调用") {
		t.Fatal("partial window only counted loaded calls", ui.Texts())
	}
	if e := ui.Click("100 次工具调用"); e != nil {
		t.Fatal(e)
	}
	ui.Advance(time.Second)
	if e := ui.Click("100 次工具调用"); e != nil {
		t.Fatal(e)
	}
	ui.Advance(time.Second)
	d.Items = append(d.Items[:1], append([]domain.Item{{ID: "original-call", TurnID: "t", Kind: "tool", Order: 2, Name: "earlier command", Final: true}}, d.Items[1:]...)...)
	v.Model.Details["s"] = d
	v.historyBaseline = true
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("earlier command") || v.Model.ToolDisclosure("tool-group:s/original-call").Closed() {
		t.Fatal("paging changed the stable group identity or manual expansion")
	}

}

func TestPagedHistoryLoadsOlderAndOutlineWithoutFullHydration(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Text: "latest body", Order: 100, Final: true}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	ui.Scroll(n.Point{X: 900, Y: 350}, 0, -1)
	ui.Advance(20 * time.Millisecond)
	var seenOutline, seenPage bool
	for len(v.Controller.Jobs) > 0 {
		j := <-v.Controller.Jobs
		switch j.Method {
		case "session.outline":
			seenOutline = true
			b, _ := json.Marshal(domain.HistoryOutline{SessionID: "s", Prompts: []domain.HistoryPrompt{{ID: "old-question", Order: 1, Text: "older question"}}})
			j.Apply(v.Model, b, nil)
		case "session.history":
			seenPage = true
			q, ok := j.Input.(domain.HistoryQuery)
			if !ok || q.Before != 100 || q.Rounds != 20 || q.Limit != 0 {
				t.Fatal("incorrect older page request", j.Input)
			}
			page := d
			page.Items = []domain.Item{{ID: "old-question", Kind: "user", Order: 1, Text: "older question", Final: true}}
			page.History = &domain.HistoryWindow{First: 1, Last: 99, Newer: true}
			b, _ := json.Marshal(page)
			j.Apply(v.Model, b, nil)
		}
	}
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !seenOutline || !seenPage || !ui.HasText("latest body") || !ui.HasText("older question") {
		t.Fatal("paging did not preserve tail and add older content", seenOutline, seenPage, ui.Texts())
	}
}

func TestPagedHistoryDoesNotDrainHiddenPagesWithoutAScrollGesture(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Frame()
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true, Newer: true}
	d.Items = []domain.Item{{ID: "middle", Kind: "assistant", Text: "middle window", Order: 100, Final: true}}
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	for len(v.Controller.Jobs) > 0 {
		j := <-v.Controller.Jobs
		if j.Method == "session.history" {
			t.Fatal("a short or folded window automatically drained unloaded history")
		}
	}
	ui.Wheel(n.Point{X: 900, Y: 350}, 0, -1, false, 0)
	ui.Advance(20 * time.Millisecond)
	ui.Advance(time.Second)
	seen := false
	for len(v.Controller.Jobs) > 0 {
		j := <-v.Controller.Jobs
		if j.Method == "session.history" {
			q := j.Input.(domain.HistoryQuery)
			seen = q.Before == 100
		}
	}
	if !seen {
		t.Fatal("scrolling above a short window did not request older history")
	}
}

func historyJob(t *testing.T, v *View, method string) app.Job {
	t.Helper()
	for len(v.Controller.Jobs) > 0 {
		j := <-v.Controller.Jobs
		if j.Method == method {
			return j
		}
	}
	t.Fatal("missing history job", method)
	return app.Job{}
}

func TestPagedHistoryOutlineJumpsDirectlyAndReturnsToLatest(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 800, Last: 800, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "user", Text: "latest question", Order: 800, Final: true}}
	v.Model.Details["s"] = d
	v.Model.HistoryOutlines["s"] = domain.HistoryOutline{SessionID: "s", Prompts: []domain.HistoryPrompt{{ID: "old", Order: 1, Text: "first question"}, {ID: "u2", Order: 200, Text: "second question"}, {ID: "u3", Order: 400, Text: "third question"}, {ID: "latest", Order: 800, Text: "latest question"}}}
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	if e := ui.Click("跳转到消息 1"); e != nil {
		t.Fatal(e)
	}
	j := historyJob(t, v, "session.history")
	q := j.Input.(domain.HistoryQuery)
	if q.AroundID != "old" || q.Before != 0 || q.After != 0 || q.Rounds != 20 || q.Limit != 0 {
		t.Fatal("outline scanned the intervening history", q)
	}
	old := d
	old.History = &domain.HistoryWindow{First: 1, Last: 2, Newer: true}
	old.Items = []domain.Item{{ID: "old", Kind: "user", Text: "first question", Order: 1, Final: true}, {ID: "old-answer", Kind: "assistant", Text: "earlier answer", Order: 2, Final: true}}
	b, _ := json.Marshal(old)
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("first question") || !ui.HasText("earlier answer") {
		t.Fatal("target window was not revealed", ui.Texts())
	}
	if e := ui.Click("回到最新"); e != nil {
		t.Fatal(e)
	}
	ui.Frame()
	if v.returnToLatestVisible {
		t.Fatal("latest button stayed active while loading the requested tail")
	}
	j = historyJob(t, v, "session.history")
	q = j.Input.(domain.HistoryQuery)
	if q.AroundID != "" || q.Before != 0 || q.After != 0 {
		t.Fatal("latest navigation paged through all missing history", q)
	}
	b, _ = json.Marshal(d)
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("latest question") || ui.HasText("earlier answer") {
		t.Fatal("return to latest did not replace the old window")
	}
}

func TestPagedHistorySearchResolvesOldBodiesAndRepeatedMatches(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 800, Last: 800, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Text: "latest answer", Order: 800, Final: true}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.openConversationFind()
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if e := ui.Click("在会话中查找"); e != nil {
		t.Fatal(e)
	}
	ui.Type("needle")
	ui.Advance(time.Second)
	j := historyJob(t, v, "session.matches")
	b, _ := json.Marshal(domain.HistoryMatches{SessionID: "s", Query: "needle", Matches: []domain.HistoryMatch{{ID: "old", Order: 1, Count: 2, Start: 0, End: 6}}})
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	j = historyJob(t, v, "session.history")
	if q := j.Input.(domain.HistoryQuery); q.AroundID != "old" {
		t.Fatal("find did not load only the matching window", q)
	}
	old := d
	old.History = &domain.HistoryWindow{First: 1, Last: 1, Newer: true}
	old.Items = []domain.Item{{ID: "old", Kind: "assistant", Order: 1, Text: "needle needle", Final: true}}
	b, _ = json.Marshal(old)
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	s := v.findState()
	if s.total != 2 || s.target.id != "old" || s.target.start != 0 || s.target.end != 6 {
		t.Fatal("remote match did not resolve to native text", s.total, s.target)
	}
	if e := ui.Click("下一个匹配"); e != nil {
		t.Fatal(e)
	}
	ui.Advance(time.Second)
	if s.target.start != 7 || s.target.end != 13 {
		t.Fatal("second occurrence lost its original text offset", s.target)
	}
}

func TestPagedHistoryCanceledReplyCannotRepopulateTheSession(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Text: "latest body", Order: 100, Final: true}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	ui.Scroll(n.Point{X: 900, Y: 350}, 0, -1)
	ui.Advance(20 * time.Millisecond)
	j := historyJob(t, v, "session.history")
	v.home()
	old := d
	old.History = &domain.HistoryWindow{First: 1, Last: 99}
	old.Items = []domain.Item{{ID: "abandoned", Kind: "user", Order: 1, Text: "abandoned body"}}
	b, _ := json.Marshal(old)
	j.Apply(v.Model, b, nil)
	if len(v.Model.Details["s"].Items) != 1 || v.Model.Details["s"].Items[0].ID != "latest" {
		t.Fatal("late canceled history replaced the current cache")
	}
}

func TestHistoryOutlineRetainsPromptArrivingBeforeItsReply(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Order: 100, Text: "latest"}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	j := historyJob(t, v, "session.outline")
	if e := v.Model.ApplyEvent(domain.Event{Sequence: 1, Type: "item.upsert", SessionID: "s", Item: &domain.Item{ID: "new-question", Kind: "user", Order: 101, Text: "just arrived"}}); e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(domain.HistoryOutline{SessionID: "s", Prompts: []domain.HistoryPrompt{{ID: "old-question", Order: 1, Text: "older"}}})
	j.Apply(v.Model, b, nil)
	if len(v.Model.HistoryOutlines["s"].Prompts) != 2 {
		t.Fatal("outline reply lost a newer prompt", v.Model.HistoryOutlines["s"])
	}
}

func TestHistoryCallbacksUseTheOwningDeviceEpoch(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	v.Model.ConnectionEpoch = "device-b"
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Order: 100, Text: "latest"}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	key := v.Model.ConnectionID()
	v.Model.DeviceStates[key] = &app.DeviceState{ConnectionEpoch: "device-b"}
	v.Model.ConnectionEpoch = "device-a" // callback receives root, whose primary device differs
	j := historyJob(t, v, "session.outline")
	b, _ := json.Marshal(domain.HistoryOutline{SessionID: "s", Prompts: []domain.HistoryPrompt{{ID: "old", Order: 1, Text: "old question"}}})
	j.Apply(v.Model, b, nil)
	if len(v.Model.HistoryOutlines["s"].Prompts) != 1 {
		t.Fatal("owning-device outline callback was discarded")
	}
}

func TestPagedHistoryRefreshesOffWindowToolOutcomesWithoutLoadingBodies(t *testing.T) {
	v := toolTailFixture(2)
	v.Controller = app.NewController("")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.Items[1].Order = 100
	d.Items[2].Order = 101
	d.History = &domain.HistoryWindow{First: 100, Last: 101, Older: true, Groups: []domain.HistoryToolGroup{{ID: "original", TurnID: "t", First: 2, Last: 101, Count: 100}}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	v.Model.ApplyEvent(domain.Event{Sequence: 1, Type: "item.upsert", SessionID: "s", Item: &domain.Item{ID: "off-window", Kind: "tool", TurnID: "t", Order: 20, Final: true, Status: "failed"}})
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	j := historyJob(t, v, "session.history")
	q := j.Input.(domain.HistoryQuery)
	if !q.SummaryOnly || q.AroundID != "original" {
		t.Fatal("off-window update hydrated bodies", q)
	}
	page := domain.SessionDetail{Session: d.Session, Sequence: 1, History: &domain.HistoryWindow{Groups: []domain.HistoryToolGroup{{ID: "original", TurnID: "t", First: 2, Last: 101, Count: 100, Issues: 1}}}}
	b, _ := json.Marshal(page)
	j.Apply(v.Model, b, nil)
	if got := v.Model.Details["s"]; len(got.Items) != len(d.Items) || got.History.Groups[0].Issues != 1 {
		t.Fatal("off-window completion did not update only metadata", got.History)
	}
}

func TestPrependingHistoryKeepsTheVisibleMessageStationary(t *testing.T) {
	for _, atTop := range []bool{true, false} {
		t.Run(fmt.Sprint("top=", atTop), func(t *testing.T) {
			v := New(layoutModel(), app.NewController(""), "")
			v.Model.WorkerMinor = 37
			d := v.Model.Details["s"]
			d.History = &domain.HistoryWindow{First: 100, Last: 119, Older: true}
			d.Items = nil
			for i := 100; i < 120; i++ {
				d.Items = append(d.Items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "user", Text: fmt.Sprint("Question ", i), Final: true})
			}
			v.Model.Details["s"] = d
			ui := n.NewTester(v.View, 1440, 900)
			v.Sync()
			ui.Advance(time.Second)
			marker := "Question 109"
			if atTop {
				v.lists["s"].ScrollTo(0, style.Start)
				marker = "Question 100"
			} else {
				v.lists["s"].ScrollToRow(10, 160, n.Animation{Duration: time.Millisecond})
			}
			ui.Frame()
			ui.Advance(time.Second)
			before, ok := ui.Find(marker)
			if !ok {
				t.Fatal("anchor not visible", ui.Texts())
			}
			saveNativeSkillImage(t, ui, fmt.Sprintf("prepend-top-%v-before.png", atTop))
			v.requestHistory(domain.HistoryQuery{Before: 100}, false)
			j := historyJob(t, v, "session.history")
			page := d
			page.History = &domain.HistoryWindow{First: 80, Last: 99, Older: true, Newer: true}
			page.Items = nil
			for i := 80; i < 100; i++ {
				page.Items = append(page.Items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "user", Text: fmt.Sprint("Question ", i), Final: true})
			}
			b, _ := json.Marshal(page)
			j.Apply(v.Model, b, nil)
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, fmt.Sprintf("prepend-top-%v-after.png", atTop))
			after, ok := ui.Find(marker)
			if !ok || math.Abs(float64(after.Y-before.Y)) > 1 {
				t.Fatal("prepend moved the reader", before, after, ok)
			}

		})
	}
}

func TestDelayedHistorySummaryCannotOverwriteALaterLoadedToolCompletion(t *testing.T) {
	v := toolTailFixture(2)
	v.Controller = app.NewController("")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.Items[1].Order = 100
	d.Items[2].Order = 101
	d.History = &domain.HistoryWindow{First: 100, Last: 101, Older: true, Groups: []domain.HistoryToolGroup{{ID: "original", TurnID: "t", First: 2, Last: 101, Count: 100}}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	v.Model.ApplyEvent(domain.Event{Sequence: 1, Type: "item.upsert", SessionID: "s", Item: &domain.Item{ID: "old", Kind: "tool", TurnID: "t", Order: 20, Final: true, Status: "failed"}})
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	j := historyJob(t, v, "session.history")
	loaded := d.Items[2]
	loaded.Final = true
	loaded.Status = "failed"
	v.Model.ApplyEvent(domain.Event{Sequence: 2, Type: "item.upsert", SessionID: "s", Item: &loaded})
	page := domain.SessionDetail{Session: d.Session, Sequence: 1, History: &domain.HistoryWindow{Groups: []domain.HistoryToolGroup{{ID: "original", TurnID: "t", First: 2, Last: 101, Count: 100, Issues: 1}}}}
	b, _ := json.Marshal(page)
	j.Apply(v.Model, b, nil)
	if v.Model.Details["s"].History.SummaryDirty != 2 {
		t.Fatal("stale summary was accepted without refreshing after a newer completion")
	}
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	j = historyJob(t, v, "session.history")
	page.Sequence = 2
	page.History.Groups[0].Issues = 2
	b, _ = json.Marshal(page)
	j.Apply(v.Model, b, nil)
	if v.Model.Details["s"].History.Groups[0].Issues != 2 {
		t.Fatal("metadata refresh lost a concurrent loaded completion")
	}
}

func TestPagedHistoryPrefetchesBeforeReachingTheEdge(t *testing.T) {
	for _, newer := range []bool{false, true} {
		t.Run(fmt.Sprint("newer=", newer), func(t *testing.T) {
			v := New(layoutModel(), app.NewController(""), "")
			v.Model.WorkerMinor = 37
			ui := n.NewTester(v.View, 1440, 900)
			v.Sync()
			ui.Frame()
			d := v.Model.Details["s"]
			d.History = &domain.HistoryWindow{First: 100, Last: 139, Older: true, Newer: true}
			d.Items = nil
			for i := 100; i < 140; i++ {
				d.Items = append(d.Items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "user", Text: fmt.Sprint("Question ", i), Final: true})
			}
			v.Model.Details["s"] = d
			v.Sync()
			ui.Advance(time.Second)
			for _, label := range []string{"加载更早消息", "加载后续消息", "正在加载历史…"} {
				if ui.HasText(label) {
					t.Error("normal paging exposes a loading row", label)
				}
			}
			row, dy := 0, float32(-60)
			if newer {
				// The dock is measured even while its trailing rows are offscreen.
				// Stay within 3/4 of this 900-DIP viewport's actual scroll end,
				// rather than relying on an unmeasured spacer's smaller estimate.
				row, dy = 30, 1
			}
			v.lists["s"].ScrollTo(row, style.Start)
			ui.Frame()
			ui.Advance(time.Second)
			if !newer {
				ui.Scroll(n.Point{X: 1000, Y: 350}, 0, 1400)
				ui.Advance(time.Second)
			}
			first, last := v.lists["s"].Visible()
			if !newer && first <= 2 || newer && last >= 40 {
				t.Fatal("fixture already reached the page edge", first)
			}
			before, after := v.lists["s"].ScrollEdges()
			if !newer && (before < 1200 || before > 1600) || newer && after > 675 {
				t.Fatal("fixture is outside the intended scroll range", before, after)
			}
			ui.Scroll(n.Point{X: 1000, Y: 350}, 0, dy)
			ui.Advance(20 * time.Millisecond)
			saveNativeSkillImage(t, ui, fmt.Sprintf("history-prefetch-newer-%v.png", newer))
			j := historyJob(t, v, "session.history")
			if q := j.Input.(domain.HistoryQuery); !newer && q.Before != 100 || newer && q.After != 139 {
				t.Fatal("did not prefetch the matching edge", q)
			}
			if ui.HasText("正在加载历史…") {
				t.Fatal("pending prefetch inserts a loading row")
			}

		})
	}
}

func TestAppendingNewerHistoryDoesNotFollowThePageEnd(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Frame()
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 119, Older: true, Newer: true}
	d.Items = nil
	for i := 100; i < 120; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "user", Text: fmt.Sprint("Question ", i), Final: true})
	}
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	v.lists["s"].ScrollToEnd()
	ui.Frame()
	ui.Advance(time.Second)
	before, ok := ui.Find("Question 119")
	if !ok {
		t.Fatal("missing last message")
	}
	v.requestHistory(domain.HistoryQuery{After: 119}, false)
	j := historyJob(t, v, "session.history")
	page := d
	page.History = &domain.HistoryWindow{First: 120, Last: 139, Older: true}
	page.Items = nil
	for i := 120; i < 140; i++ {
		page.Items = append(page.Items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "user", Text: fmt.Sprint("Question ", i), Final: true})
	}
	b, _ := json.Marshal(page)
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	after, ok := ui.Find("Question 119")
	if !ok || math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatal("appending a page followed its new end", before, after, ok)
	}
}

func TestPagedHistoryOutlineJumpIntoLargerWindowUsesUpdatedRowKeys(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 800, Last: 800, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "user", Text: "latest question", Order: 800, Final: true}}
	v.Model.Details["s"] = d
	v.Model.HistoryOutlines["s"] = domain.HistoryOutline{SessionID: "s", Prompts: []domain.HistoryPrompt{
		{ID: "target", Order: 25, Text: "target question"},
		{ID: "u2", Order: 200, Text: "second question"},
		{ID: "u3", Order: 400, Text: "third question"},
		{ID: "latest", Order: 800, Text: "latest question"},
	}}
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	if e := ui.Click("跳转到消息 1"); e != nil {
		t.Fatal(e)
	}
	j := historyJob(t, v, "session.history")
	page := d
	page.History = &domain.HistoryWindow{First: 1, Last: 40, Older: true, Newer: true}
	page.Items = nil
	for i := 1; i <= 40; i++ {
		id := fmt.Sprintf("item-%d", i)
		text := fmt.Sprintf("Message %d", i)
		if i == 25 {
			id = "target"
			text = "target question"
		}
		page.Items = append(page.Items, domain.Item{ID: id, Kind: "user", Order: int64(i), Text: text, Final: true})
	}
	b, _ := json.Marshal(page)
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if got, ok := ui.Find("target question"); !ok || got.Y < 48 || got.Y > 180 {
		t.Fatal("target row was not anchored after jumping into a larger history window", got, ok)
	}
}

func TestPagedHistoryFindPrefersLoadedVisibleMatchAndSkipsCollapsedTools(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 800, Last: 801, Older: true}
	d.Items = []domain.Item{
		{ID: "collapsed-tool", Kind: "tool", Name: "Run needle", Text: "needle in collapsed tool", Order: 800, Final: true},
		{ID: "latest-reply", Kind: "assistant", Text: "visible needle reply", Order: 801, Final: true},
	}
	v.Model.Details["s"] = d
	v.Model.FoldToolHistory["s"] = true
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	v.openConversationFind()
	ui.Frame()
	ui.Advance(time.Second)
	if e := ui.Click("在会话中查找"); e != nil {
		t.Fatal(e)
	}
	ui.Type("needle")
	ui.Advance(50 * time.Millisecond)
	// Immediate local match selects visible reply without firing AroundID or expanding tool.
	if s := v.findState(); s.target.id != "latest-reply" || s.total != 1 {
		t.Fatalf("immediate local find did not stay on visible match: target=%+v total=%d", s.target, s.total)
	}
	if !v.Model.Collapsed["tool-group:s/collapsed-tool"] {
		t.Fatal("find expanded collapsed tool group")
	}
	ui.Advance(time.Second)
	j := historyJob(t, v, "session.matches")
	b, _ := json.Marshal(domain.HistoryMatches{
		SessionID: "s",
		Query:     "needle",
		Matches: []domain.HistoryMatch{
			{ID: "old-tool", Kind: "tool", Order: 10, Count: 2, Start: 0, End: 6},
			{ID: "old-reply", Kind: "assistant", Order: 20, Count: 1, Start: 0, End: 6},
			{ID: "collapsed-tool", Kind: "tool", Order: 800, Count: 1, Start: 0, End: 6},
			{ID: "latest-reply", Kind: "assistant", Order: 801, Count: 1, Start: 8, End: 14},
		},
	})
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	// Must keep the current visible match selected (2/2), filter out both collapsed tool matches,
	// and NOT trigger session.history AroundID just because an older match exists.
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method == "session.history" {
			t.Fatalf("find unexpectedly replaced history window while a visible match was active: %+v", job.Input)
		}
	}
	if s := v.findState(); s.target.id != "latest-reply" || s.total != 2 || s.current != 1 {
		t.Fatalf("remote matches disrupted visible selection or failed to filter collapsed tools: target=%+v current=%d total=%d", s.target, s.current, s.total)
	}
	if !v.Model.Collapsed["tool-group:s/collapsed-tool"] {
		t.Fatal("collapsed tool group expanded after remote matches arrived")
	}
}

func TestPagedHistoryFindSkipsLegacyUnmatchableToolWithoutStalling(t *testing.T) {
	v := New(layoutModel(), app.NewController(""), "")
	v.Model.WorkerMinor = 37
	d := v.Model.Details["s"]
	d.History = &domain.HistoryWindow{First: 800, Last: 800, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Text: "unrelated tail", Order: 800, Final: true}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	v.openConversationFind()
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if e := ui.Click("在会话中查找"); e != nil {
		t.Fatal(e)
	}
	ui.Type("needle")
	ui.Advance(time.Second)
	j := historyJob(t, v, "session.matches")
	// Simulate an older worker (Kind == "") returning a tool item followed by an assistant item.
	b, _ := json.Marshal(domain.HistoryMatches{
		SessionID: "s",
		Query:     "needle",
		Matches: []domain.HistoryMatch{
			{ID: "real-reply", Order: 10, Count: 1, Start: 0, End: 6},
			{ID: "legacy-tool", Order: 20, Count: 1, Start: 0, End: 6},
		},
	})
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	j = historyJob(t, v, "session.history")
	page := d
	page.History = &domain.HistoryWindow{First: 10, Last: 21, Newer: true}
	page.Items = []domain.Item{
		{ID: "real-reply", Kind: "assistant", Order: 10, Text: "needle reply", Final: true},
		{ID: "legacy-tool", Kind: "tool", Name: "needle in name", Order: 20, Text: "", Final: true},
		{ID: "after-tool", Kind: "assistant", Order: 21, Text: "after", Final: true},
	}
	b, _ = json.Marshal(page)
	j.Apply(v.Model, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	s := v.findState()
	if s.target.id != "real-reply" || s.total != 1 || s.placement != findPositioned {
		t.Fatalf("legacy tool match stalled or polluted search: target=%+v total=%d placement=%v", s.target, s.total, s.placement)
	}
}

func TestOpeningShortSessionDoesNotFlashAHistoryLoaderAtTheTop(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprint("cached=", cached), func(t *testing.T) {
			m := layoutModel()
			m.WorkerMinor = 37
			v := New(m, app.NewController(""), "")
			d := m.Details["s"]
			d.Session.ThreadID = "short-source"
			short := []domain.Item{{ID: "short-question", Order: 1, Kind: "user", Text: "A short question", Final: true}, {ID: "short-answer", Order: 2, Kind: "assistant", Text: "A short answer", Final: true}}
			d.Items = nil
			if cached {
				d.Items = short
			}
			d.History = &domain.HistoryWindow{Invalidated: true}
			m.Details["s"] = d
			m.HistoryReads["s"] = &app.HistoryRead{Pending: true}
			ui := n.NewTester(v.View, 1240, 820)
			assertSilent := func() {
				t.Helper()
				for _, text := range ui.Texts() {
					if strings.Contains(text, "加载历史") || strings.Contains(text, "加载更早") || strings.Contains(text, "加载后续") {
						t.Fatal("opening a short session exposed a history loader", text)
					}
				}
				if _, ok := ui.Find("消息编辑器"); !ok {
					t.Fatal("opening history removed the composer")
				}
			}
			for _, dt := range []time.Duration{0, 16 * time.Millisecond, 80 * time.Millisecond, 300 * time.Millisecond} {
				ui.Frame()
				ui.Advance(dt)
				assertSilent()
				if cached && !ui.HasText("A short question") {
					t.Fatal("opening cleared cached short history")
				}
			}
			delete(m.HistoryReads, "s")
			d.Items = short
			d.History = &domain.HistoryWindow{First: 1, Last: 2, WindowFirst: 1, WindowLast: 2}
			m.Details["s"] = d
			m.HistoryOpenings["s"] = true
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			assertSilent()
			question, ok := ui.Find("A short question")
			if !ok || question.Y < 48 || question.Y > 120 {
				t.Fatal("short history did not remain at its natural top", question, ok)
			}
			if _, ok := ui.Find("A short answer"); !ok {
				t.Fatal("opening never displayed the loaded reply")
			}
		})
	}
}

func TestFastSwitchSupersededHistoryReadDoesNotShowRetryOnShortSession(t *testing.T) {
	for _, uiReplyErr := range []error{nil, fmt.Errorf("transient read error")} {
		t.Run(fmt.Sprintf("err=%v", uiReplyErr != nil), func(t *testing.T) {
			m := layoutModel()
			m.WorkerMinor = 37
			d := m.Details["s"]
			d.Session.ThreadID = "short-source"
			m.Snapshot.Sessions[0].ThreadID = "short-source"
			short := []domain.Item{
				{ID: "short-question", Order: 1, Kind: "user", Text: "A short question", Final: true},
				{ID: "short-answer", Order: 2, Kind: "assistant", Text: "A short answer", Final: true},
			}
			// Fast switching away before the previous opening read finished leaves
			// cached items invalidated with no pending HistoryRead entry.
			d.Items = short
			d.History = &domain.HistoryWindow{First: 1, Last: 2, Invalidated: true}
			m.Details["s"] = d
			v := New(m, app.NewController(""), "")
			ui := n.NewTester(v.View, 1240, 820)
			v.Sync()
			ui.Frame()
			j := historyJob(t, v, "session.history")

			// The controller's $select read arrives and supersedes the UI read.
			ctrlRead := m.BeginHistoryRead("s")
			v.Sync()
			ui.Frame()
			if ui.HasText("重试加载历史") || ui.HasText("重试加载提问目录") {
				t.Fatal("superseded UI read flashed retry while controller read was pending", ui.Texts())
			}

			// The superseded UI read finishes late (either with data or an error).
			page := d
			page.History = &domain.HistoryWindow{First: 1, Last: 2, WindowFirst: 1, WindowLast: 2}
			b, _ := json.Marshal(page)
			j.Apply(m, b, uiReplyErr)
			v.Sync()
			ui.Frame()
			if ui.HasText("重试加载历史") || ui.HasText("重试加载提问目录") {
				t.Fatal("late superseded UI read exposed retry", ui.Texts())
			}

			// The controller read completes with the full single-screen session.
			if err := m.MergeHistoryPage(page, ctrlRead, true, domain.HistoryQuery{SessionID: "s"}); err != nil {
				t.Fatal(err)
			}
			m.HistoryOpenings["s"] = true
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			if ui.HasText("重试加载历史") || ui.HasText("重试加载提问目录") {
				t.Fatal("short session kept retry button after controller read completed", ui.Texts())
			}
			for len(v.Controller.Jobs) > 0 {
				if job := <-v.Controller.Jobs; job.Method == "session.outline" {
					t.Fatal("single-screen session requested an unnecessary outline RPC")
				}
			}
		})
	}
}

func TestFastSwitchAcrossDevicesClearsStaleHistoryErrorWithoutFlashingRetry(t *testing.T) {
	m := deviceUIModel()
	m.ApplyDeviceUpdate("local", func(p *app.Model) {
		p.WorkerMinor = 37
		p.Snapshot.Generation = "gen-local"
		p.Snapshot.Sessions = []domain.Session{{ID: "local-s", WorkspaceID: "wa", ThreadID: "local-thread", Title: "本地会话"}}
		p.Details["local-s"] = domain.SessionDetail{
			Session: p.Snapshot.Sessions[0],
			History: &domain.HistoryWindow{First: 1, Last: 1},
			Items:   []domain.Item{{ID: "l1", Order: 1, Kind: "assistant", Text: "Local reply", Final: true}},
		}
	})
	m.ApplyDeviceUpdate("air", func(p *app.Model) {
		p.WorkerMinor = 37
		p.Snapshot.Generation = "gen-air"
		p.Snapshot.Sessions = []domain.Session{{ID: "remote-s", WorkspaceID: "wb", ThreadID: "remote-thread", Title: "远端会话"}}
		p.Details["remote-s"] = domain.SessionDetail{
			Session: p.Snapshot.Sessions[0],
			History: &domain.HistoryWindow{First: 1, Last: 2, Invalidated: true},
			Items: []domain.Item{
				{ID: "r1", Order: 1, Kind: "user", Text: "Remote question", Final: true},
				{ID: "r2", Order: 2, Kind: "assistant", Text: "Remote answer", Final: true},
			},
		}
	})
	m.SessionID, m.WorkspaceID, m.ActiveConnection = "local-s", "wa", "local"
	m.RefreshDevices()
	// A failed read from an earlier visit must not flash when switching back.
	m.HistoryReads["remote-s"] = &app.HistoryRead{Error: "previous timeout"}
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Frame()
	for len(v.Controller.Jobs) > 0 {
		<-v.Controller.Jobs
	}

	// Click the remote session in the sidebar so navigation happens mid-frame
	// before View.View dispatches SelectDevice.
	if err := ui.Click("远端会话"); err != nil {
		t.Fatal(err)
	}
	if m.ConnectionEpoch != "b" || m.Snapshot.Generation != "gen-air" {
		t.Fatalf("device switch did not refresh epoch/generation immediately: epoch=%q gen=%q", m.ConnectionEpoch, m.Snapshot.Generation)
	}
	if ui.HasText("重试加载历史") || ui.HasText("重试加载提问目录") {
		t.Fatal("stale remote history error flashed on switch frame", ui.Texts())
	}
	var pendingUI []app.Job
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method == "session.outline" {
			t.Fatalf("unexpected outline RPC on invalidated remote session: %+v", job)
		}
		if job.Method == "session.history" {
			q := job.Input.(domain.HistoryQuery)
			if job.ConnectionID != "air" || job.ConnectionEpoch != "b" || q.Generation != "gen-air" {
				t.Fatalf("remote history read used stale device context: conn=%q epoch=%q gen=%q", job.ConnectionID, job.ConnectionEpoch, q.Generation)
			}
			pendingUI = append(pendingUI, job)
		}
	}
	// Controller processes $select and finishes loading the 1-screen session;
	// any superseded UI read finishing late must not surface a retry control.
	read := m.BeginHistoryRead("remote-s")
	v.Sync()
	ui.Frame()
	for _, job := range pendingUI {
		job.Apply(m, nil, fmt.Errorf("superseded read failed"))
	}
	v.Sync()
	ui.Frame()
	if ui.HasText("重试加载历史") || ui.HasText("重试加载提问目录") {
		t.Fatal("superseded remote history error flashed while controller read was pending", ui.Texts())
	}
	page := m.Details["remote-s"]
	page.History = &domain.HistoryWindow{First: 1, Last: 2, WindowFirst: 1, WindowLast: 2}
	if err := m.MergeHistoryPage(page, read, true, domain.HistoryQuery{SessionID: "remote-s"}); err != nil {
		t.Fatal(err)
	}
	m.HistoryOpenings["remote-s"] = true
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if ui.HasText("重试加载历史") || ui.HasText("重试加载提问目录") {
		t.Fatal("retry button remained after remote session loaded", ui.Texts())
	}
}

func TestControllerInitialReadClearsPreviousPagedHistoryError(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = 37
	d := m.Details["s"]
	d.History = &domain.HistoryWindow{First: 1, Last: 2, Invalidated: true}
	d.Items = []domain.Item{
		{ID: "u1", Order: 1, Kind: "user", Text: "Short prompt", Final: true},
		{ID: "a1", Order: 2, Kind: "assistant", Text: "Short answer", Final: true},
	}
	m.Details["s"] = d
	m.HistoryReads["s"] = &app.HistoryRead{Error: "temporary failure"}
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Frame()
	if !ui.HasText("重试加载历史") {
		t.Fatal("expected initial error to show retry button")
	}
	read := m.BeginHistoryRead("s")
	v.Sync()
	ui.Frame()
	if ui.HasText("重试加载历史") {
		t.Fatal("retry button stayed visible while controller read was pending")
	}
	page := d
	page.History = &domain.HistoryWindow{First: 1, Last: 2, WindowFirst: 1, WindowLast: 2}
	if err := m.MergeHistoryPage(page, read, true, domain.HistoryQuery{SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	m.HistoryOpenings["s"] = true
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if ui.HasText("重试加载历史") {
		t.Fatal("retry button reappeared after controller read succeeded")
	}
}

func TestScrollDuringPendingOpeningReadPreservesOpeningAndLoadsOlderAfterward(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = 37
	d := m.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true, Invalidated: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Text: "latest body", Order: 100, Final: true}}
	m.Details["s"] = d
	opening := m.BeginHistoryRead("s")
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Frame()
	for len(v.Controller.Jobs) > 0 {
		<-v.Controller.Jobs
	}
	// Scrolling up while the controller's opening refresh is still pending must not
	// overwrite m.HistoryReads["s"] or send a conflicting older-page RPC.
	ui.Scroll(n.Point{X: 900, Y: 350}, 0, -1)
	ui.Advance(20 * time.Millisecond)
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method == "session.history" {
			t.Fatalf("prefetch fired during pending opening read: %+v", job.Input)
		}
	}
	if m.HistoryReads["s"] != opening {
		t.Fatal("scroll clobbered pending controller opening read")
	}
	// Once the opening refresh finishes, scrolling up must load the older page normally.
	fresh := d
	fresh.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true}
	if err := m.MergeHistoryPage(fresh, opening, true, domain.HistoryQuery{SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	m.HistoryOpenings["s"] = true
	v.Sync()
	ui.Frame()
	ui.Scroll(n.Point{X: 900, Y: 350}, 0, -1)
	ui.Advance(20 * time.Millisecond)
	var seenOlder bool
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method != "session.history" {
			continue
		}
		q := job.Input.(domain.HistoryQuery)
		if q.Before != 100 {
			t.Fatalf("unexpected older query: %+v", q)
		}
		seenOlder = true
		page := fresh
		page.Items = []domain.Item{{ID: "old-q", Kind: "user", Order: 1, Text: "older prompt", Final: true}}
		page.History = &domain.HistoryWindow{First: 1, Last: 99, Newer: true}
		b, _ := json.Marshal(page)
		job.Apply(m, b, nil)
	}
	v.Sync()
	ui.Frame()
	if !seenOlder || !ui.HasText("older prompt") || !ui.HasText("latest body") {
		t.Fatalf("scrolling after opening read did not load older page: seenOlder=%v texts=%v", seenOlder, ui.Texts())
	}
}

func TestOutlinePaginationFinishesAfterScrollingLoadsAllOlderPages(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = 37
	d := m.Details["s"]
	d.History = &domain.HistoryWindow{First: 100, Last: 100, Older: true}
	d.Items = []domain.Item{{ID: "latest", Kind: "assistant", Text: "latest body", Order: 100, Final: true}}
	m.Details["s"] = d
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Frame()
	var firstOutline app.Job
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method == "session.outline" {
			firstOutline = job
		}
	}
	if firstOutline.Method != "session.outline" {
		t.Fatal("expected initial outline RPC on multi-page session")
	}
	// First outline page reports more older prompts (Before will advance to 50).
	b1, _ := json.Marshal(domain.HistoryOutline{
		SessionID: "s",
		Older:     true,
		Prompts:   []domain.HistoryPrompt{{ID: "p2", Order: 50, Text: "middle prompt"}},
	})
	firstOutline.Apply(m, b1, nil)
	// Meanwhile, scrolling finishes loading all older history so Older/Newer are both false.
	loaded := m.Details["s"]
	loaded.History = &domain.HistoryWindow{First: 1, Last: 100}
	m.Details["s"] = loaded
	v.Sync()
	ui.Frame()
	var secondOutline app.Job
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method == "session.outline" {
			secondOutline = job
		}
	}
	if secondOutline.Method != "session.outline" {
		t.Fatal("expected in-progress outline pagination to finish even after Older became false")
	}
	q := secondOutline.Input.(domain.HistoryQuery)
	if q.Before != 50 {
		t.Fatalf("expected second outline page with Before=50, got %+v", q)
	}
	b2, _ := json.Marshal(domain.HistoryOutline{
		SessionID: "s",
		Older:     false,
		Prompts:   []domain.HistoryPrompt{{ID: "p1", Order: 1, Text: "first prompt"}},
	})
	secondOutline.Apply(m, b2, nil)
	if len(m.HistoryOutlines["s"].Prompts) != 2 || m.HistoryOutlines["s"].Older {
		t.Fatalf("outline pagination did not complete: %+v", m.HistoryOutlines["s"])
	}
}
