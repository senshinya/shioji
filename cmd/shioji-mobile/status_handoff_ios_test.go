package main

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileSendKeepsPositionWhenActivityTakesOverProgress(t *testing.T) {
	for _, tc := range []struct {
		mode     app.ProcessMode
		activity domain.Item
		together bool
	}{
		{app.ProcessFull, domain.Item{Kind: "activity", Presentation: "reasoning"}, true},
		{app.ProcessFull, domain.Item{Kind: "tool", Presentation: "command", Name: "go test"}, true},
		{app.ProcessFold, domain.Item{Kind: "activity", Presentation: "compaction"}, true},
		{app.ProcessFocus, domain.Item{Kind: "assistant", Phase: "commentary", Text: "我先检查一下。"}, true},
		{app.ProcessFocus, domain.Item{Kind: "tool", Presentation: "command", Name: "go test"}, false},
	} {
		t.Run(fmt.Sprint(tc.mode, "/", tc.activity.Kind, "/", tc.activity.Presentation), func(t *testing.T) {
			const sid, op = "send-position", "message"
			d := makeFilledAuditDetail(sid, 6, false)
			a, draft := newAuditMobileApp(sid, d)
			m := a.model
			m.Preferences.ProcessMode = tc.mode
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.conversationBody(nil, a.session(), m.Details[sid], nil, draft, false, firstSubmissionView{})
				})
			}, 390, 720)
			defer tt.Close()
			tt.Advance(400 * time.Millisecond)
			in := domain.Submission{OperationID: op, SessionID: sid, WorkspaceID: "work", Text: "再检查一次"}
			m.Pending[op] = in
			item := domain.Item{ID: "input:" + op, Kind: "user", Text: in.Text, Status: "dispatching", Final: true}
			draft.sendScroll.begin(op, m.ConversationGeneration(), draft.inputBounds, false, false)
			draft.sendScroll.setProvisional(&item, m.ConversationGeneration())
			a.Sync()
			tt.Advance(600 * time.Millisecond)
			marker := d.Items[len(d.Items)-2].Text
			position := func(text string) float32 {
				t.Helper()
				r, ok := tt.Find(text)
				if !ok {
					t.Fatalf("missing %q in %v", text, tt.Texts())
				}
				return r.Y
			}
			historyY, bubbleY := position(marker), position(item.Text)
			check := func() {
				t.Helper()
				if y, b := position(marker), position(item.Text); y > historyY+1 || b > bubbleY+1 {
					t.Fatalf("progress handoff moved history %.1f -> %.1f and bubble %.1f -> %.1f", historyY, y, bubbleY, b)
				}
			}
			publish := func() {
				d.Sequence++
				m.Details[sid], m.Snapshot.Sessions[0] = d, d.Session
				a.Sync()
				tt.Render()
				check()
			}
			now := tt.Now()
			m.Accepted(in, domain.Operation{ID: op, SessionID: sid, State: domain.OperationConfirmed})
			d.Session.Status = domain.ExecutionRunning
			d.Turns = append(d.Turns, domain.Turn{ID: "next", Status: domain.ExecutionRunning, StartedAt: &now})
			d.History.Last++
			item.Order, item.TurnID, item.Status = d.History.Last, "next", "sent"
			d.Items = append(d.Items, item)
			if !tc.together {
				publish()
				tt.Advance(300 * time.Millisecond)
				check()
			}
			d.History.Last++
			activity := tc.activity
			activity.ID, activity.TurnID, activity.Order, activity.Status = "first", "next", d.History.Last, "running"
			d.Items = append(d.Items, activity)
			publish()
			for range 20 {
				tt.Frame()
				check()
			}
		})
	}
}

func TestMobileRunningStatusHandoffToOpenToolGroupIsContinuous(t *testing.T) {
	sid := "s-handoff-open"
	started := time.Now().Add(-2 * time.Second)
	detail := domain.SessionDetail{
		Session:  domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning},
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{{
			ID: "u-1", TurnID: "turn-1", Order: 1, Kind: "user",
			Text: "检查状态交接", Status: "sent", SentAt: &started, Final: true,
		}},
	}
	a, editor := newAuditMobileApp(sid, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	beforeStatus, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected running footer caption 进行中 before tool arrives, got %v", tester.Texts())
	}

	// Tool call arrives on the same active turn in an expanded group.
	detail.Sequence = 2
	detail.History.Last = 2
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool-1", TurnID: "turn-1", Order: 2, Kind: "tool",
		Presentation: "files", Name: "读取配置", Status: "running", ActivityOrder: 1,
	})
	a.model.Details[sid] = detail
	a.Sync()
	tester.Frame()

	// Frame 0 of arrival: status row holds "进行中" motionless with identical
	// height (no 12pt->11pt font/height jump) while tool heading/items reveal above.
	atArrival, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected status row to hold 进行中 across handoff arrival, got %v", tester.Texts())
	}
	if math.Abs(float64(atArrival.H-beforeStatus.H)) > 0.5 {
		t.Fatalf("status caption height jumped on handoff: before=%g after=%g", beforeStatus.H, atArrival.H)
	}
	if math.Abs(float64(atArrival.Y-beforeStatus.Y)) > 0.5 {
		t.Fatalf("status caption jumped vertically on frame 0 of handoff: beforeY=%g arrivalY=%g", beforeStatus.Y, atArrival.Y)
	}

	// Advance past the 180ms caption debounce + width transition.
	tester.Advance(100 * time.Millisecond)
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "…") && strings.Contains(txt, "正在") {
			t.Fatalf("unexpected mid-animation ellipsis truncation: %q", txt)
		}
	}
	tester.Advance(250 * time.Millisecond)
	tester.Advance(300 * time.Millisecond)

	afterStatus, ok := tester.Find("正在执行工具")
	if !ok {
		t.Fatalf("expected debounced caption 正在执行工具 after arrival settles, got %v", tester.Texts())
	}
	if math.Abs(float64(afterStatus.H-beforeStatus.H)) > 0.5 {
		t.Fatalf("status caption height changed after settling to 正在执行工具: before=%g after=%g", beforeStatus.H, afterStatus.H)
	}
}

func TestMobileRunningStatusHandoffToFoldedToolGroupCollapsesInLockstep(t *testing.T) {
	sid := "s-handoff-folded"
	started := time.Now().Add(-2 * time.Second)
	detail := domain.SessionDetail{
		Session:  domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning},
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{{
			ID: "u-1", TurnID: "turn-1", Order: 1, Kind: "user",
			Text: "检查折叠工具组交接", Status: "sent", SentAt: &started, Final: true,
		}},
	}
	a, editor := newAuditMobileApp(sid, detail)
	a.model.Preferences.CollapseLatestTools = true

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	beforeStatus, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected running footer 进行中 before tool arrives, got %v", tester.Texts())
	}

	// Tool arrives into a folded group: outgoing footer must stay mounted and
	// collapse in lockstep with the folded tool heading reveal.
	detail.Sequence = 2
	detail.History.Last = 2
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool-1", TurnID: "turn-1", Order: 2, Kind: "tool",
		Presentation: "files", Name: "读取文件", Status: "running", ActivityOrder: 1,
	})
	a.model.Details[sid] = detail
	a.Sync()
	tester.Frame()

	atZero, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected outgoing footer to remain mounted at p=0 during folded handoff, got %v", tester.Texts())
	}
	if math.Abs(float64(atZero.Y-beforeStatus.Y)) > 1.0 {
		t.Fatalf("outgoing footer jumped at p=0 of folded handoff: beforeY=%g atZeroY=%g", beforeStatus.Y, atZero.Y)
	}

	// Advance past arrival reveal and caption debounce: folded handoff completes cleanly.
	tester.Advance(100 * time.Millisecond)
	tester.Advance(300 * time.Millisecond)
	tester.Advance(250 * time.Millisecond)

	if !tester.HasText("正在执行工具") {
		t.Fatalf("expected folded tool group heading to display 正在执行工具 after handoff, got %v", tester.Texts())
	}
}

func TestMobileSteerKeepsTheProgressLineContinuous(t *testing.T) {
	t.Run("queued", func(t *testing.T) { testMobileSteerProgress(t, true) })
	t.Run("composer", func(t *testing.T) { testMobileSteerProgress(t, false) })
}

func testMobileSteerProgress(t *testing.T, queued bool) {
	const sid = "steer-progress"
	detail := makeFilledAuditDetail(sid, 2, true)
	detail.Items = detail.Items[:len(detail.Items)-1]
	detail.History.Last = detail.Items[len(detail.Items)-1].Order
	entry := domain.QueueItem{ID: "queued", Input: domain.Submission{OperationID: "send", Text: "插入待发消息"}}
	if queued {
		detail.Queue = domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{entry}}
	}
	a, draft := newAuditMobileApp(sid, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 720)
	tester.Advance(time.Second)
	running, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("missing the outgoing progress caption: %v", tester.Texts())
	}
	before := tester.Image()

	turn := detail.Turns[len(detail.Turns)-1]
	var pending domain.Item
	generation := a.model.ConversationGeneration()
	if queued {
		send := draft.queueMotion.beginManual(entry, detail.Queue.Revision, turn.ID, generation, &draft.sendScroll)
		pending = send.item
	} else {
		in := entry.Input
		in.SessionID = sid
		a.model.Pending[in.OperationID] = in
		draft.sendScroll.begin(in.OperationID, generation, draft.inputBounds, true, false)
		pending = domain.Item{ID: "input:" + in.OperationID, TurnID: turn.ID, Kind: "user", Text: in.Text, Status: "dispatching"}
		draft.sendScroll.setProvisional(&pending, generation)
	}
	a.Sync()
	tester.Render()

	sending, ok := tester.Find("正在发送")
	if !ok || math.Abs(float64(sending.Y-running.Y)) > 1 || math.Abs(float64(sending.X-running.X)) > 1 {
		t.Fatalf("first sending frame moved the existing progress slot: before=%+v after=%+v", running, sending)
	}
	after := tester.Image()
	changed, ink := 0, 0
	for y := int(running.Y); y < int(running.Y+running.H); y++ {
		for x := int(running.X); x < int(running.X+running.W); x++ {
			pixel := before.RGBAAt(x, y)
			if pixel.R < 200 && pixel.G < 200 && pixel.B < 200 {
				ink++
				next := after.RGBAAt(x, y)
				if next.R > 220 || next.G > 220 || next.B > 220 {
					changed++
				}
			}
		}
	}
	if ink < 10 || changed > ink/4 {
		t.Fatalf("the outgoing caption vanished on the first frame: %d of %d ink pixels lost", changed, ink)
	}

	lastY, moving := sending.Y, 0
	for range 40 {
		tester.Advance(time.Second / 60)
		status, visible := tester.Find("正在发送")
		if !visible {
			t.Fatal("the progress caption disappeared while the message was moving")
		}
		step := math.Abs(float64(status.Y - lastY))
		if step > 14 {
			t.Fatalf("status jumped by %.1f DIP in a frame", step)
		}
		if step > .3 {
			moving++
		}
		lastY = status.Y
	}
	if moving < 5 || lastY-running.Y < 28 {
		t.Fatalf("expected gradual movement into the footer below the message, movement frames=%d travel=%.1f", moving, lastY-running.Y)
	}

	user := pending
	user.Status, user.Order = "sent", detail.Items[len(detail.Items)-1].Order+1
	user.Final = true
	delete(a.model.Pending, entry.Input.OperationID)
	a.model.Resolved[entry.Input.OperationID] = true
	detail.Items = append(detail.Items, user)
	detail.History.Last = user.Order
	detail.Queue.Items, detail.Queue.Revision = nil, detail.Queue.Revision+1
	a.model.Details[sid] = detail
	a.Sync()
	tester.Frame()
	running, ok = tester.Find("进行中")
	if !ok || math.Abs(float64(running.Y-lastY)) > 1 {
		t.Fatalf("worker receipt moved the same progress line: before=%.1f after=%+v", lastY, running)
	}
}

func TestMobileActivityCaptionResetsKeepUntilOnOwnerChange(t *testing.T) {
	var capState mobileActivityCaption
	owner := ui.NewSignal("")
	label := ui.NewSignal("进行中")
	tick := ui.NewSignal(0)
	var out string
	tester := ui.NewTester(func() {
		ui.Effect(func() {
			_ = tick.Get()
			out = capState.update(owner.Get(), label.Get(), func() {
				tick.Set(tick.Peek() + 1)
			})
		})
		ui.Box().Style(style.Height(10))
	}, 200, 100)

	tester.Frame()
	if out != "进行中" {
		t.Fatalf("initial caption=%q, want 进行中", out)
	}
	// Switch to a tool group owner with a transient caption: must debounce for 180ms.
	owner.Set("group:tool-1")
	label.Set("正在执行工具")
	tester.Frame()
	if out != "进行中" {
		t.Fatalf("expected debounce to hold 进行中 immediately on handoff, got %q", out)
	}
	tester.Advance(100 * time.Millisecond)
	if out != "进行中" {
		t.Fatalf("expected debounce to still hold 进行中 at 100ms, got %q", out)
	}
	tester.Advance(100 * time.Millisecond)
	if out != "正在执行工具" {
		t.Fatalf("expected caption to update to 正在执行工具 after 180ms debounce, got %q", out)
	}
	// Switching to a new owner clears keepUntil so the new owner's immediate non-transient
	// caption isn't trapped by the old owner's minimum hold window.
	owner.Set("compaction:c1")
	label.Set("正在压缩上下文")
	tester.Frame()
	if out != "正在压缩上下文" {
		t.Fatalf("expected owner switch to clear prior keepUntil and apply new non-transient caption immediately, got %q", out)
	}
}

func TestMobileLiveIndicatorDisclosureNeverLosesTheDot(t *testing.T) {
	for _, count := range []int{1, 3} {
		t.Run(fmt.Sprintf("calls=%d", count), func(t *testing.T) {
			testMobileLiveIndicatorDisclosure(t, count)
		})
	}
}

func testMobileLiveIndicatorDisclosure(t *testing.T, count int) {
	const sid, turn = "live-disclosure", "turn"
	started := time.Now().Add(-3 * time.Second)
	detail := domain.SessionDetail{
		Session:  domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionRunning},
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 2},
		Turns:    []domain.Turn{{ID: turn, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "user", TurnID: turn, Order: 1, Kind: "user", Text: "检查工作区状态", Final: true},
			{ID: "tool", TurnID: turn, Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "files", Name: "读取配置", Status: "running"},
		},
	}
	for i := 2; i <= count; i++ {
		order := int64(i + 1)
		detail.Items = append(detail.Items, domain.Item{ID: fmt.Sprintf("tool-%d", i), TurnID: turn, Order: order, ActivityOrder: order, Kind: "tool", Presentation: "files", Name: "读取配置", Status: "running"})
	}
	detail.History.Last = int64(len(detail.Items))
	a, draft := newAuditMobileApp(sid, detail)
	a.model.Preferences.CollapseLatestTools = true
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, draft, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.SetScale(2)
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	check := func(stage string, frame int) {
		img := tester.Image()
		dots := mobileLiveDots(img)
		if len(dots) != 1 {
			t.Errorf("%s at frame %d: got %v visible green dots, want one", stage, frame, dots)
			return
		}
		for _, label := range tester.Texts() {
			if !strings.HasPrefix(label, "本轮计时，开始于 ") {
				continue
			}
			clock, ok := tester.Find(label)
			if !ok {
				break
			}
			// The disclosure only translates the clock vertically. Its natural
			// horizontal slot gives a clock-only sample at the marker's baseline.
			ink := 0
			for y := dots[0] - 6; y <= dots[0]+18; y++ {
				for x := int(clock.X*2) + 2; x < int((clock.X+clock.W)*2)-2; x++ {
					pixel := img.RGBAAt(x, y)
					if pixel.A > 0 && pixel.R < 170 && pixel.G < 170 && pixel.B < 170 {
						ink++
					}
				}
			}
			if ink < 8 {
				t.Errorf("%s at frame %d: no clock ink at the moving dot's baseline (dot %d, clock %+v)", stage, frame, dots[0], clock)
			}
			return
		}
		t.Errorf("%s at frame %d: elapsed clock missing", stage, frame)
	}
	check("folded", 0)
	for _, stage := range []string{"opening", "closing", "reverse opening", "reverse closing"} {
		if err := tester.Click(fmt.Sprintf("%d 次工具调用", count)); err != nil {
			t.Fatal(err)
		}
		frames := 20
		if stage == "reverse opening" {
			frames = 4
		}
		for frame := range frames {
			check(stage, frame)
			tester.Advance(time.Second / 60)
		}
	}
}

// Scan the painted marker column at 2x. The accessibility tree still contains
// offscreen and clipped elements, so it cannot reveal a blank animation frame.
func mobileLiveDots(im *image.RGBA) []int {
	var dots []int
	last := -100
	for y := 0; y < im.Bounds().Dy(); y++ {
		for x := 22; x < 115; x++ {
			pixel := im.RGBAAt(x, y)
			if int(pixel.G)-max(int(pixel.R), int(pixel.B)) >= 15 {
				if y-last > 5 {
					dots = append(dots, y)
				}
				last = y
				break
			}
		}
	}
	return dots
}

func TestMobileLiveIndicatorTransfersAcrossTranscriptRows(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, reduced := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/reduced=%v", dark, reduced), func(t *testing.T) {
				testMobileLiveIndicatorTransfers(t, dark, reduced)
			})
		}
	}
}

func TestMobileFooterHandsOffToFoldedToolAtTheSamePosition(t *testing.T) {
	for _, count := range []int{1, 3} {
		for _, final := range []bool{false, true} {
			t.Run(fmt.Sprintf("calls=%d/final=%v", count, final), func(t *testing.T) {
				const sid, turn = "footer-to-folded", "turn"
				started := time.Now().Add(-3 * time.Second)
				d := domain.SessionDetail{
					Session: domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionRunning},
					History: &domain.HistoryWindow{First: 1, Last: 1},
					Turns:   []domain.Turn{{ID: turn, Status: domain.ExecutionRunning, StartedAt: &started}},
					Items:   []domain.Item{{ID: "user", TurnID: turn, Order: 1, Kind: "user", Text: "检查工作区状态", Final: true}},
				}
				a, draft := newAuditMobileApp(sid, d)
				a.model.Preferences.CollapseLatestTools = true
				tester := ui.NewTester(func() {
					// TODO(mygo 1.0): .Background(palette().canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(palette().canvas)).Children(func() {
						a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, draft, ui.Element{}, firstSubmissionView{})
					})
				}, 390, 640)
				tester.SetScale(2)
				tester.Frame()
				tester.Advance(400 * time.Millisecond)
				before := mobileLiveDots(tester.Image())
				if len(before) != 1 {
					t.Fatalf("before: want one dot, got %v", before)
				}
				status := "running"
				if final {
					status = "completed"
				}
				for i := range count {
					order := int64(i + 2)
					d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("tool-%d", i), TurnID: turn, Order: order, ActivityOrder: order, Kind: "tool", Presentation: "command", Name: "git status --short", Status: status, Final: final})
				}
				d.History = &domain.HistoryWindow{First: 1, Last: int64(count + 1)}
				d.Sequence++
				a.model.Details[sid] = d
				a.Sync()
				tester.Render()
				for frame := range 22 {
					dots := mobileLiveDots(tester.Image())
					if len(dots) != 1 || math.Abs(float64(dots[0]-before[0])) > 2 {
						t.Fatalf("frame %d: expected same-slot y=%v, got %v", frame, before, dots)
					}
					tester.Advance(time.Second / 60)
				}
				if final {
					turns := append([]domain.Turn(nil), d.Turns...)
					turns[0].Status = domain.ExecutionCompleted
					d.Turns, d.Session.Status = turns, domain.ExecutionCompleted
					d.Sequence++
					a.model.Details[sid] = d
				} else {
					a.model.Connected = false
				}
				a.Sync()
				tester.Render()
				if len(mobileLiveDots(tester.Image())) != 1 {
					t.Fatal("folded indicator vanished on the first exit frame")
				}
				tester.Advance(450 * time.Millisecond)
				if dots := mobileLiveDots(tester.Image()); len(dots) != 0 {
					t.Fatalf("exit settled with lingering dots: %v", dots)
				}
			})
		}
	}
}

func testMobileLiveIndicatorTransfers(t *testing.T, dark, reduced bool) {
	const sid, turn = "indicator-owners", "turn"
	started := time.Now().Add(-3 * time.Second)
	detail := domain.SessionDetail{
		Session: domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionRunning},
		History: &domain.HistoryWindow{First: 1, Last: 1},
		Turns:   []domain.Turn{{ID: turn, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items:   []domain.Item{{ID: "user", TurnID: turn, Order: 1, Kind: "user", Text: "检查工作区状态", Final: true}},
	}
	a, draft := newAuditMobileApp(sid, detail)
	a.model.Preferences.CollapseLatestTools = true
	tester := ui.NewTester(func() {
		// TODO(mygo 1.0): .Background(palette().canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(palette().canvas)).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, draft, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.SetScale(2)
	tester.SetDark(dark)
	tester.SetPreferences(ui.Preferences{ReduceMotion: reduced})
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	add := func(item domain.Item) {
		item.TurnID = turn
		item.Order = int64(len(detail.Items) + 1)
		item.ActivityOrder = item.Order
		detail.Items = append(detail.Items, item)
	}
	settle := func() {
		item := &detail.Items[len(detail.Items)-1]
		item.Final, item.Status = true, "completed"
	}
	thinking := func(id string) {
		add(domain.Item{ID: id, Kind: "activity", Presentation: "reasoning", Status: "running"})
	}
	compact := func(id string) {
		add(domain.Item{ID: id, Kind: "activity", Presentation: "compaction", Status: "running"})
	}
	tool := func(id string, final bool) {
		status := "running"
		if final {
			status = "completed"
		}
		add(domain.Item{ID: id, Kind: "tool", Presentation: "command", Name: "git status --short", Status: status, Final: final})
	}
	prose := func(id string) {
		add(domain.Item{ID: id, Kind: "assistant", Text: "工作区干净。", Status: "running"})
	}
	for _, stage := range []struct {
		name     string
		sameSlot bool
		update   func()
	}{
		{"footer to empty reasoning", true, func() { thinking("think1") }},
		{"empty reasoning disappears and returns to footer", true, settle},
		{"footer to a second empty reasoning", true, func() { thinking("think-expanded") }},
		{"empty reasoning to an expanded tool group", false, func() {
			a.model.Preferences.CollapseLatestTools = false
			settle()
			tool("tool-expanded", false)
		}},
		{"expanded tools to reply", false, func() {
			settle()
			prose("reply-expanded")
			a.model.Preferences.CollapseLatestTools = true
		}},
		{"footer to standalone compaction", true, func() { compact("compact1") }},
		{"compaction settles into empty reasoning", false, func() { settle(); thinking("think2") }},
		{"reasoning gains a body", false, func() { detail.Items[len(detail.Items)-1].Text = "先核对当前分支。" }},
		{"reasoning with body settles into tools", false, func() { settle(); tool("tool1", false) }},
		{"folded tool to reply", false, func() { settle(); prose("reply1") }},
		{"prose footer to standalone compaction", true, func() { settle(); compact("compact2") }},
		{"compaction to prose and footer", false, func() { settle(); prose("reply-after-compaction") }},
		{"footer to another compaction", true, func() { settle(); compact("compact-return") }},
		{"compaction to footer", false, settle},
		{"footer to folded tools after settled compaction", false, func() { tool("tool2", false) }},
		{"folded tools to reply", false, func() { settle(); prose("reply2") }},
		{"prose to empty reasoning", true, func() { settle(); thinking("think3") }},
		{"empty reasoning to compaction", true, func() { settle(); compact("compact3") }},
		{"compaction to folded completed tool", false, func() { settle(); tool("tool3", true) }},
		{"folded tools yield to a new reply", false, func() { prose("reply3") }},
		{"footer to empty reasoning after prose", true, func() { settle(); thinking("think-last") }},
		{"empty reasoning to folded completed tool", true, func() { settle(); tool("tool-last", true) }},
	} {
		t.Run(stage.name, func(t *testing.T) {
			before := mobileLiveDots(tester.Image())
			if len(before) != 1 {
				t.Fatalf("before: expected one dot, got %v", before)
			}
			stage.update()
			detail.Sequence++
			detail.History = &domain.HistoryWindow{First: 1, Last: int64(len(detail.Items))}
			a.model.Details[sid] = detail
			tester.Frame()
			var positions []int
			for i := range 22 {
				dots := mobileLiveDots(tester.Image())
				clocks := 0
				for _, text := range tester.Texts() {
					if strings.HasPrefix(text, "本轮计时，开始于 ") {
						clocks++
					}
				}
				if clocks != 1 {
					t.Errorf("frame %d: expected one elapsed clock, got %d", i, clocks)
				}
				if len(dots) != 1 {
					t.Errorf("frame %d: expected one green dot, got %v", i, dots)
				} else {
					positions = append(positions, dots[0])
				}
				tester.Advance(time.Second / 60)
			}
			if !reduced && len(positions) == 22 {
				if jump := math.Abs(float64(positions[0]-before[0])) / 2; jump > 1.5 {
					t.Errorf("first frame jumped %.1f pt", jump)
				}
				if stage.sameSlot {
					for _, y := range positions {
						if move := math.Abs(float64(y-before[0])) / 2; move > 1.5 {
							t.Errorf("same-slot indicator moved %.1f pt", move)
							break
						}
					}
				}
			}
		})
	}
}

func TestMobileThinkingCaptionGlidesAfterDebounce(t *testing.T) {
	const sid, turn = "thinking-caption", "turn"
	started := time.Now().Add(-3 * time.Second)
	detail := domain.SessionDetail{
		Session:  domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionRunning},
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns:    []domain.Turn{{ID: turn, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items:    []domain.Item{{ID: "user", TurnID: turn, Kind: "user", Order: 1, Text: "检查当前分支", Final: true}},
	}
	a, draft := newAuditMobileApp(sid, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, draft, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	clockX := func() float32 {
		t.Helper()
		for _, text := range tester.Texts() {
			if strings.HasPrefix(text, "本轮计时，开始于 ") {
				if box, ok := tester.Find(text); ok {
					return box.X
				}
			}
		}
		t.Fatalf("missing elapsed clock: %v", tester.Texts())
		return 0
	}
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	before := clockX()
	detail.Sequence++
	detail.Items = append(detail.Items, domain.Item{ID: "reasoning", TurnID: turn, Order: 2, ActivityOrder: 2,
		Kind: "activity", Presentation: "reasoning", Status: "running"})
	detail.History = &domain.HistoryWindow{First: 1, Last: 2}
	a.model.Details[sid] = detail
	a.Sync()
	tester.Frame()
	var positions []float32
	for range 25 {
		positions = append(positions, clockX())
		tester.Advance(time.Second/60 + time.Microsecond)
	}
	after := clockX()
	if !tester.HasText("正在思考") || after-before < 6 {
		t.Fatalf("thinking caption never settled: before=%g after=%g, texts=%v", before, after, tester.Texts())
	}
	between := 0
	previous := before
	for _, x := range positions {
		if x > before+1 && x < after-1 {
			between++
		}
		if x < previous-1 || x-previous > (after-before)*.45 {
			t.Errorf("clock jumped or reversed during thinking handoff: %v", positions)
			break
		}
		previous = x
	}
	if between < 4 {
		t.Errorf("only %d intermediate frames in thinking handoff: %v", between, positions)
	}
}

func TestMobileSendReceiptCrossfadesBeforeShowingElapsedTime(t *testing.T) {
	for _, mode := range []string{"together", "receipt-first", "reduced"} {
		t.Run(mode, func(t *testing.T) {
			const sid, op = "receipt", "send"
			d := makeFilledAuditDetail(sid, 1, false)
			a, draft := newAuditMobileApp(sid, d)
			generation := a.model.ConversationGeneration()
			draft.sendScroll.begin(op, generation, ui.Rect{X: 20, Y: 540, W: 300, H: 40}, false, false)
			item := domain.Item{ID: "input:" + op, Kind: "user", Text: "检查状态交接", Status: "dispatching", Final: true}
			draft.sendScroll.setProvisional(&item, generation)
			a.model.Pending[op] = domain.Submission{OperationID: op, SessionID: sid, Text: item.Text}
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
					a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, draft, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 640)
			reduced := mode == "reduced"
			tt.SetReduceMotion(reduced)
			tt.Advance(240 * time.Millisecond)
			old, ok := tt.Find("正在发送")
			if !ok {
				t.Fatalf("missing sending caption: %v", tt.Texts())
			}
			before := tt.Image()
			// Sample the first three characters separately from the incoming clock.
			change := func() int {
				img := tt.Image()
				n := 0
				for y := int(old.Y); y < int(old.Y+old.H); y++ {
					for x := int(old.X); x < int(old.X+old.W*0.75); x++ {
						if before.RGBAAt(x, y).R < 190 && img.RGBAAt(x, y).R > 225 {
							n++
						}
					}
				}
				return n
			}
			delete(a.model.Pending, op)
			a.model.Resolved[op] = true
			if mode == "receipt-first" {
				a.Sync()
				tt.Render()
				if lost := change(); lost > 8 {
					t.Fatalf("receipt immediately removed %d pixels of the sending caption", lost)
				}
				tt.Advance(50 * time.Millisecond)
			}
			// The journal must preserve the current frame, even mid-crossfade.
			beforeJournal := change()
			now := tt.Now()
			d.Session.Status = domain.ExecutionRunning
			d.Sequence++
			d.Turns = append(d.Turns, domain.Turn{ID: "running", Status: domain.ExecutionRunning, StartedAt: &now})
			item.TurnID, item.Status, item.Order, item.SentAt = "running", "sent", 3, &now
			d.Items = append(d.Items, item)
			d.History = &domain.HistoryWindow{First: 1, Last: 3}
			a.model.Details[sid], a.model.Snapshot.Sessions[0] = d, d.Session
			a.Sync()
			tt.Render()

			clockInk := func(at time.Time) int {
				r, ok := tt.Find("本轮计时，开始于 " + at.Local().Format("15:04:05"))
				if !ok {
					return 0
				}
				img := tt.Image()
				n := 0
				for y := int(r.Y); y < int(r.Y+r.H); y++ {
					for x := int(r.X); x < int(r.X+r.W); x++ {
						if img.RGBAAt(x, y).R < 210 {
							n++
						}
					}
				}
				return n
			}
			if !reduced {
				if lost, ink := change(), clockInk(now); lost != beforeJournal || ink != 0 {
					t.Errorf("journal changed the current frame: lost=%d -> %d clock=%d", beforeJournal, lost, ink)
				}
				tt.Advance(60 * time.Millisecond)
				if change() == 0 || clockInk(now) != 0 {
					t.Fatalf("expected a changing caption before clock entry: changed=%d clock=%d", change(), clockInk(now))
				}
				tt.Advance(540 * time.Millisecond)
			}
			if !tt.HasText("进行中") || change() <= 8 || clockInk(now) < 5 {
				t.Fatalf("running status didn't settle: changed=%d clock=%d texts=%v", change(), clockInk(now), tt.Texts())
			}
			// A later accepted input resets the interval, not the clock's opacity.
			tt.Advance(2 * time.Second)
			accepted := tt.Now()
			d.Sequence++
			d.Items = append(d.Items, domain.Item{ID: "input:steer", Kind: "user", TurnID: "running", Status: "sent", Text: "补充", Order: 4, SentAt: &accepted, Final: true})
			d.History = &domain.HistoryWindow{First: 1, Last: 4}
			a.model.Details[sid] = d
			a.Sync()
			tt.Render()
			if clockInk(accepted) < 5 {
				t.Fatal("the visible clock flashed when the elapsed interval changed")
			}
		})
	}
}
