package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileMarkdownStreamingIsIndependentOfEndFollowing(t *testing.T) {
	for _, mode := range []string{"reading", "parallel", "search"} {
		t.Run(mode, func(t *testing.T) {
			const prefix, suffix = "Already visible reply.", "Last words of the new paragraph."
			session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
			detail := domain.SessionDetail{Session: session, Sequence: 30, HistoryLoaded: true}
			for i := int64(1); i < 30; i++ {
				detail.Items = append(detail.Items, domain.Item{ID: fmt.Sprint(i), Order: i, Kind: "assistant",
					Text: fmt.Sprintf("History line %d.", i), Final: true})
			}
			live := len(detail.Items)
			detail.Items = append(detail.Items, domain.Item{ID: "live", Order: 30, Kind: "assistant", Text: prefix})
			if mode == "reading" {
				// Keep the streaming reply visible while the reader is away
				// from the bottom, with later commentary below it.
				for i := int64(31); i <= 34; i++ {
					detail.Items = append(detail.Items, domain.Item{ID: fmt.Sprint(i), Order: i, Kind: "assistant",
						Text: fmt.Sprintf("Later commentary %d.", i), Final: true})
				}
			}
			a := newAlignmentTestApp(session, detail)
			findSig := ui.NewSignal[*mobileConversationFind](nil)
			if mode == "search" {
				findSig.Set(&mobileConversationFind{run: &transcriptFindRun{}})
			}
			tester := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.DynamicOn(findSig.Get, func(find *mobileConversationFind) {
						a.renderTranscript(nil, session, a.model.Details[session.ID], mode != "parallel", find, nil, nil, ui.Element{}, firstSubmissionView{})
					})
				})
			}, 393, 700)
			tester.Advance(time.Second)
			state := a.history[session.ID]
			if mode == "reading" {
				tester.Scroll(ui.Point{X: 180, Y: 300}, 0, -48)
				tester.Frame()
				if state.FollowingEnd() {
					t.Fatal("fixture did not leave end following")
				}
			}
			before, ok := tester.Find(prefix)
			if !ok || before.H <= 0 {
				t.Fatal("the active reply should start in the viewport")
			}

			detail.Items = slices.Clone(detail.Items)
			detail.Items[live].Text += "\n\n" + strings.Repeat("New text arrives in the visible reply. ", 3) + suffix
			a.model.Details[session.ID] = detail
			a.model.Sequence++
			a.Sync()
			tester.Frame()
			if !tester.HasText(prefix) || tester.HasText(suffix) != (mode == "search") {
				t.Fatalf("unexpected first frame for %s: %v", mode, tester.Texts())
			}
			checkReadingPosition := func() {
				t.Helper()
				after, ok := tester.Find(prefix)
				if !ok || math.Abs(float64(after.Y-before.Y)) > 1 || state.FollowingEnd() {
					t.Fatalf("streaming moved the reader: before=%v after=%v following=%t", before, after, state.FollowingEnd())
				}
			}
			if mode == "reading" {
				for range 10 {
					checkReadingPosition()
					tester.Advance(40 * time.Millisecond)
				}
			}
			tester.Advance(time.Second)
			if !tester.HasText(suffix) {
				t.Fatal("reply did not finish revealing")
			}
			if mode == "reading" {
				checkReadingPosition()
			} else if mode == "parallel" {
				state.ScrollTo(0, s.Start)
				tester.Frame()
				if tester.HasText(prefix) {
					t.Fatal("fixture did not move the streaming reply offscreen")
				}
				tester.Advance(40 * time.Millisecond)
				state.ScrollToEnd()
				tester.Frame()
				if !tester.HasText(prefix) || !tester.HasText(suffix) {
					t.Fatal("returning to the right pane's end replayed received text")
				}
			} else if mode == "search" {
				findSig.Set(nil)
				tester.Frame()
				if !tester.HasText(suffix) {
					t.Fatal("closing search replayed text shown in the results")
				}
			}
		})
	}
}

func cachedMobileTranscript(t *testing.T) (*mobileApp, *ui.Tester, domain.SessionDetail) {
	t.Helper()
	m := app.NewModel()
	session := domain.Session{ID: "cached", WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session,
		{ID: "other", WorkspaceID: "work", ThreadID: "other-thread"}}}
	m.SessionID = session.ID
	cached := domain.SessionDetail{Session: session, Sequence: 40, History: &domain.HistoryWindow{First: 1, Last: 40}}
	for i := 1; i <= 40; i++ {
		cached.Items = append(cached.Items, domain.Item{ID: fmt.Sprint("cached-", i), Order: int64(i),
			Kind: "assistant", Text: fmt.Sprintf("缓存消息 %02d", i)})
	}
	m.Details[session.ID] = cached
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			session := a.session()
			a.renderTranscript(nil, session, m.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 393, 700)
	return a, tester, cached
}

func TestMobileReopenPositionsCompletedCachedSessionAtLatest(t *testing.T) {
	a, tester, detail := cachedMobileTranscript(t)
	tester.Frame()
	state := a.history[detail.Session.ID]
	state.ScrollTo(4, s.Start)
	tester.Frame()
	if state.FollowingEnd() {
		t.Fatal("fixture is still following the end")
	}
	a.selectSession("other")
	tester.Frame()
	a.selectSession(detail.Session.ID)
	tester.Frame()
	if !a.history[detail.Session.ID].AtEnd() || !tester.HasText("缓存消息 40") {
		t.Fatal("reopening a cached completed session restored the previous visit's scroll position")
	}
}

func TestMobileCachedTranscriptRefreshFollowsOnlyAtEnd(t *testing.T) {
	for _, mode := range []string{"following", "reading", "opening", "opening-second-sync", "reduce-motion"} {
		t.Run(mode, func(t *testing.T) {
			a, tester, cached := cachedMobileTranscript(t)
			if mode == "reduce-motion" {
				tester.SetPreferences(ui.Preferences{ReduceMotion: true})
			}
			tester.Frame()
			sid := cached.Session.ID
			state := a.history[sid]
			const marker = "缓存消息 36"
			if !state.FollowingEnd() {
				t.Fatal("cached transcript did not open at its end")
			}
			if mode == "reading" {
				tester.Scroll(ui.Point{X: 180, Y: 300}, 0, -130)
				tester.Frame()
				if state.FollowingEnd() {
					t.Fatal("upward scroll did not leave end following")
				}
			}
			before, ok := tester.Find(marker)
			if !ok {
				t.Fatal("cached marker is outside the viewport")
			}
			a.model.Connected, a.model.ConnectionEpoch = true, "connected"
			read := a.model.BeginHistoryRead(sid)
			a.Sync()
			tester.Frame()
			tester.Advance(100 * time.Millisecond)

			page := cached
			page.Items = append(slices.Clone(cached.Items), domain.Item{
				ID: "catchup", Kind: "assistant", Order: 41, Text: "补齐的新消息",
			})
			page.Sequence = 41
			page.History = &domain.HistoryWindow{First: 1, Last: 41}
			if err := a.model.MergeHistoryPage(page, read, true, domain.HistoryQuery{SessionID: sid}); err != nil {
				t.Fatal(err)
			}
			if mode == "opening" || mode == "opening-second-sync" {
				a.model.FoldToolHistory[sid] = true
			}
			a.Sync()
			if mode == "opening-second-sync" {
				a.Sync()
			}
			tester.Frame()
			first, firstVisible := tester.Find(marker)
			tester.Advance(80 * time.Millisecond)
			middle, middleVisible := tester.Find(marker)
			tester.Advance(time.Second)
			end, ok := tester.Find(marker)
			if !firstVisible || !middleVisible || !ok {
				t.Fatal("cached marker disappeared after one appended message")
			}
			near := func(x, y float32) bool { return math.Abs(float64(x-y)) <= 1 }
			switch mode {
			case "reading":
				if !near(before.Y, first.Y) || !near(before.Y, end.Y) || state.FollowingEnd() {
					t.Fatalf("refresh moved a reader from %g to %g (first %g)", before.Y, end.Y, first.Y)
				}
			case "following":
				if !near(before.Y, first.Y) || !(end.Y < middle.Y && middle.Y < first.Y) {
					t.Fatalf("refresh did not glide from the cached position: before=%g first=%g middle=%g end=%g", before.Y, first.Y, middle.Y, end.Y)
				}
			case "opening", "opening-second-sync", "reduce-motion":
				if !near(first.Y, end.Y) || !(end.Y < before.Y) {
					t.Fatalf("refresh did not immediately show the updated end: before=%g first=%g end=%g", before.Y, first.Y, end.Y)
				}
			}
			if mode != "reading" && (!state.FollowingEnd() || !state.AtEnd() || !tester.HasText("补齐的新消息")) {
				t.Fatal("follower did not reach the updated end")
			}
		})
	}
}

func TestMobileOpeningCompletesCachedReplyWithoutReplayingIt(t *testing.T) {
	a, tester, page := cachedMobileTranscript(t)
	sid := page.Session.ID
	a.model.Connected = true
	read := a.model.BeginHistoryRead(sid)
	a.Sync()
	tester.Advance(time.Second)
	before, ok := tester.Find("缓存消息 40")
	if !ok || !a.history[sid].FollowingEnd() {
		t.Fatal("cached transcript not at latest")
	}
	page.Items = slices.Clone(page.Items)
	page.Items[37].Text += "\n\n补齐已完成的历史回复。"
	page.Items[37].Final = true
	if err := a.model.MergeHistoryPage(page, read, true, domain.HistoryQuery{SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	a.model.FoldToolHistory[sid] = true
	a.Sync()
	a.Sync()
	for frame := range 40 {
		tester.Frame()
		after, ok := tester.Find("缓存消息 40")
		if !ok || math.Abs(float64(after.Y-before.Y)) > 1 || tester.HasText("正在回复") || !tester.HasText("补齐已完成的历史回复。") {
			t.Fatalf("frame %d replayed history or moved the latest row: before=%v after=%v", frame, before, after)
		}
	}
}

func TestMobileLiveReplyKeepsVisiblePrefixAcrossTurnCompletion(t *testing.T) {
	session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{Session: session, Sequence: 2, HistoryLoaded: true,
		Turns: []domain.Turn{{ID: "t", Status: "running"}},
		Items: []domain.Item{{ID: "question", TurnID: "t", Order: 1, Kind: "user", Text: "Explain rotation.", Final: true},
			{ID: "live", TurnID: "t", Order: 2, Kind: "assistant", Status: "running", Text: "Prefix."}}}
	a := newAlignmentTestApp(session, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.renderTranscript(nil, session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 393, 700)
	tester.Advance(time.Second)
	sync := func() {
		a.model.Details[session.ID] = detail
		a.model.Sequence++
		a.Sync()
		tester.Frame()
	}
	detail.Items = slices.Clone(detail.Items)
	detail.Items[1].Text += " " + strings.Repeat("正文", 60) + "结束"
	sync()
	tester.Advance(120 * time.Millisecond)
	visible := func() int { return strings.Count(strings.Join(tester.Texts(), ""), "正文") }
	before := visible()
	if before < 2 || before >= 60 {
		t.Fatalf("expected a partly visible body, got %d", before)
	}
	detail.Items = slices.Clone(detail.Items)
	detail.Turns = slices.Clone(detail.Turns)
	detail.Items[1].Status, detail.Items[1].Final = "completed", true
	detail.Session.Status, detail.Turns[0].Status, session.Status = "completed", "completed", "completed"
	sync()
	if after := visible(); after < before || after >= 60 {
		t.Fatalf("completion replaced the visible prefix, before=%d after=%d", before, after)
	}
	tester.Advance(80 * time.Millisecond)
	if tester.HasText("已完成") {
		t.Fatal("receipt appeared before the visible reply finished")
	}
	tester.Advance(time.Second)
	if !tester.HasText("结束") || !tester.HasText("已完成") {
		t.Fatal("completed reply did not drain")
	}
}

func TestMobileBurstKeepsLiveIndicatorAboveComposer(t *testing.T) {
	for _, source := range []string{"reply", "tools", "folded", "expanded", "reasoning", "compaction"} {
		t.Run(source, func(t *testing.T) {
			const sid = "burst"
			d := makeFilledAuditDetail(sid, 10, true)
			d.HistoryLoaded = true
			last := &d.Items[len(d.Items)-1]
			last.Status = "running"
			switch source {
			case "reasoning", "compaction":
				last.Kind, last.Presentation, last.Text = "activity", source, ""
			case "folded", "expanded":
				last.Kind, last.Presentation, last.Name, last.Text = "tool", "command", "go test ./...", ""
			}
			a, draft := newAuditMobileApp(sid, d)
			a.model.Preferences.CollapseLatestTools = source == "folded"
			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
					a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
				})
			}, 402, 742)
			defer tt.Close()
			tt.Advance(time.Second)
			list := a.history[sid]
			start, _ := list.ScrollEdges()
			if start <= 0 || !list.FollowingEnd() {
				t.Fatal("expected a full transcript following the latest output")
			}
			gap := func(frame int) float32 {
				t.Helper()
				top := draft.sendScroll.composerBounds.Y
				img := tt.Image()
				dots := detectMobileGreenDots2D(img, 0, 50, 0, top, 1)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected one live dot above composer at %.1f, got %v", frame, top, dots)
				}
				// The first line of prose extends past the short status and timer.
				// No ink from that line may enter the status band.
				if frame >= 0 && source != "tools" {
					y := int(dots[0].yCenter)
					for py := y - 8; py < y+8; py++ {
						for x := 190; x < 260; x++ {
							if img.RGBAAt(x, py).R < 150 {
								t.Fatalf("frame %d: prose overlaps the live indicator at (%d,%d)", frame, x, py)
							}
						}
					}
				}
				return top - dots[0].yCenter
			}
			want := gap(-1)
			for f := range 60 {
				tool := source == "tools"
				if f < 32 && (!tool || f%8 == 0) {
					d.Items = slices.Clone(d.Items)
					i := len(d.Items) - 1
					if tool || f == 0 && source != "reply" {
						d.Items[i].Final, d.Items[i].Status = true, "completed"
						next := domain.Item{ID: fmt.Sprintf("next-%d", f), TurnID: d.Items[i].TurnID, Order: d.Items[i].Order + 1, Kind: "assistant", Status: "running"}
						if tool {
							next.Kind, next.Presentation, next.Name = "tool", "command", "go test ./..."
						}
						d.Items = append(d.Items, next)
						d.History.Last++
						i++
					}
					if !tool {
						d.Items[i].Text += fmt.Sprintf("\n\n第 %d 段。核对快速输出时的滚动位置。", f+1)
						// Changing the row structure remounts the still growing Markdown.
						if source == "reply" && f == 31 {
							d.Items[i].Truncated, d.Items[i].Final = true, true
						}
					}
					d.Sequence++
					a.model.Details[sid] = d
					a.Sync()
				}
				tt.Frame()
				if got := gap(f); math.Abs(float64(got-want)) > 1 {
					t.Fatalf("frame %d: gap to composer changed from %.1f to %.1f", f, want, got)
				}
			}
			if end, _ := list.ScrollEdges(); end <= start || !list.AtEnd() {
				t.Fatalf("output did not advance the transcript: %.1f -> %.1f", start, end)
			}
		})
	}
}
