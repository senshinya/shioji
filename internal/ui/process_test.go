package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func processFixture(mode app.ProcessMode, count int) (*View, *n.Tester) {
	m := layoutModel()
	m.Preferences.ProcessMode = mode
	m.Preferences.CollapseLatestTools = true
	d := m.Details["s"]
	now := time.Now().Add(-10 * time.Second)
	d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &now}}
	d.Items = []domain.Item{{ID: "question", TurnID: "t", Kind: "user", Text: "查一下 MCP 就绪提示来自哪次提交。", Final: true, Status: "sent", SentAt: &now}}
	for i := 0; i < count; i++ {
		it := domain.Item{ID: fmt.Sprintf("step-%d", i), TurnID: "t", Kind: "tool", Name: "git log -S mcp_startup", Presentation: "command", Text: "6fd1de9c", Status: "completed", Final: true}
		if i%5 == 0 {
			it.Kind = "assistant"
			it.Phase = "commentary"
			it.Presentation = ""
			it.Text = fmt.Sprintf("核对提交记录与启动时序，检查第 %d 组。", i/5+1)
		}
		d.Items = append(d.Items, it)
	}
	d.Session.Title = "核对 MCP 就绪提示"
	d.Session.Status = domain.ExecutionRunning
	m.Snapshot.Sessions[0] = d.Session
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1160, 760)
	v.Sync()
	ui.Advance(time.Second)
	return v, ui
}

func addProcessAnswer(v *View, ui *n.Tester) {
	m := v.Model
	d := m.Details["s"]
	d.Items = append(d.Items, domain.Item{ID: "answer", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "提示来自 6fd1de9c。"})
	m.Details["s"] = d
	m.Sequence++
	v.Sync()
	ui.Frame()
}

func TestProcessBeforeAnswer(t *testing.T) {
	for _, mode := range app.ProcessModes {
		t.Run(string(mode), func(t *testing.T) {
			v, ui := processFixture(mode, 5)
			defer ui.Close()
			l := v.lists["s"]
			_, visible := ui.Find("核对提交记录与启动时序，检查第 1 组。")
			if visible != (mode != app.ProcessFocus) {
				t.Fatal(ui.Texts())
			}
			if mode == app.ProcessFocus {
				if _, ok := ui.Find("4 条命令"); !ok {
					t.Fatal(ui.Texts())
				}
			}
			addProcessAnswer(v, ui)
			if mode == app.ProcessFold {
				if !l.process.Animating() {
					t.Fatalf("no process animation: %v", ui.Texts())
				}
				ui.Advance(65 * time.Millisecond)
				if _, ok := ui.Find("提示来自 6fd1de9c。"); ok {
					t.Fatal("answer during collapse")
				}
			}
			ui.Advance(time.Second)
			if _, ok := ui.Find("提示来自 6fd1de9c。"); !ok {
				t.Fatal(ui.Texts())
			}
			if mode == app.ProcessFull {
				return
			}
			if _, ok := ui.Find("核对提交记录与启动时序，检查第 1 组。"); ok {
				t.Fatal("process still visible")
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if _, ok := ui.Find("核对提交记录与启动时序，检查第 1 组。"); !ok {
				t.Fatal(ui.Texts())
			}
			if err := ui.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if l.process.Animating() {
				t.Fatal("reveal never settled")
			}
			if p := v.transcriptCache; p != nil {
				for _, r := range p.rows {
					if l.process.InProcess(&r.item) {
						t.Fatal("retained process row")
					}
				}
			}
		})
	}
}

func TestLongProcessViewport(t *testing.T) {
	v, ui := processFixture(app.ProcessFold, 10000)
	defer ui.Close()
	list := v.lists["s"]
	if !list.FollowingEnd() {
		t.Fatal("fixture not following")
	}
	addProcessAnswer(v, ui)
	if !list.process.Animating() {
		t.Fatal("did not start closing")
	}
	rv := list.process.Reveal(nil, ui.Now())
	if len(rv) != 1 || rv[0].End-rv[0].First < 1000 || rv[0].MaxHeight <= 0 || rv[0].MaxHeight > list.el.Bounds().H || !rv[0].FromEnd {
		t.Fatal(rv)
	}
	for i := 0; i < 9; i++ {
		ui.Frame()
		if _, ok := ui.Find("提示来自 6fd1de9c。"); ok {
			t.Fatal("early answer", i)
		}
		// Visible returns outer indices, which straddle the clipped prefix.
		// Count mounted row boxes instead, including any overscan.
		if n := len(v.historyRowBounds); n == 0 || n > 100 || ui.HasText("核对提交记录与启动时序，检查第 500 组。") {
			t.Fatalf("unexpected number of mounted rows: %d", n)
		}
	}
	ui.Advance(time.Second)
	if len(v.Model.Details["s"].Items) != 10002 || len(v.transcriptCache.rows) > 5 || !ui.HasText("提示来自 6fd1de9c。") {
		t.Fatal("collapsed projection", len(v.transcriptCache.rows), ui.Texts())
	}
	before, _ := ui.Find("展开过程")
	if err := ui.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	ui.Frame()
	if err := ui.Click("收起过程"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	after, ok := ui.Find("展开过程")
	if !ok || math.Abs(float64(before.Y-after.Y)) > 1 {
		t.Fatal("lost anchor", before, after)
	}
}

func TestReadingProcessDefersFold(t *testing.T) {
	v, ui := processFixture(app.ProcessFold, 200)
	defer ui.Close()
	list := v.lists["s"]
	list.ScrollTo(9, s.Start)
	ui.Frame()
	ui.Advance(time.Second)
	if list.FollowingEnd() {
		t.Fatal("still following")
	}
	first, _ := list.Visible()
	addProcessAnswer(v, ui)
	ui.Advance(time.Second)
	if now, _ := list.Visible(); !list.process.Deferred() || first != now {
		t.Fatal("reading anchor moved", first, now)
	}
	list.ScrollToEnd()
	ui.Frame()
	ui.Advance(time.Second)
	if list.process.Deferred() || !ui.HasText("提示来自 6fd1de9c。") || ui.HasText("收起过程") {
		t.Fatal("did not fold after return", ui.Texts())
	}
}

func TestProcessIndicatorHandoff(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		t.Run(string(mode), func(t *testing.T) {
			v, ui := processFixture(mode, 5)
			defer ui.Close()
			ui.SetScale(2)
			m := v.Model
			d := m.Details["s"]
			d.Items[5].Status = "running"
			d.Items[5].Final = false
			m.Details["s"] = d
			m.Sequence++
			v.Sync()
			ui.Advance(time.Second)
			d.Items[5].Status = "completed"
			d.Items[5].Final = true
			m.Details["s"] = d
			addProcessAnswer(v, ui)
			for i := 0; i < 16; i++ {
				if dots := detectRenderedGreenDots(ui.Image(), 290, 790, 130, 480, 2); len(dots) != 1 {
					t.Fatalf("frame %d: %v, %v", i, dots, ui.Texts())
				}
				ui.Frame()
			}
		})
	}
}

func TestSwitchProcessModeDuringTurn(t *testing.T) {
	v, ui := processFixture(app.ProcessFull, 5)
	defer ui.Close()
	m := v.Model
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFull, app.ProcessFold} {
		m.Preferences.ProcessMode = mode
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)
		_, visible := ui.Find("核对提交记录与启动时序，检查第 1 组。")
		if visible != (mode != app.ProcessFocus) || v.lists["s"].process.Animating() {
			t.Fatal(mode, ui.Texts())
		}
	}
}

func TestProcessSummaryClockWidth(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 5)
			defer ui.Close()
			ui.SetScale(2)
			ui.SetDark(dark)
			addProcessAnswer(v, ui)
			started := *v.Model.Details["s"].Turns[0].StartedAt
			var firstWidth float32
			for _, elapsed := range []time.Duration{13500 * time.Millisecond, 61500 * time.Millisecond} {
				ui.Advance(started.Add(elapsed).Sub(ui.Now()))
				ui.Advance(300 * time.Millisecond)
				clock, ok := ui.Find("运行时长")
				summary, shown := ui.Find("4 条命令")
				if !ok || !shown {
					t.Fatal(ui.Texts())
				}
				gap := summary.X - clock.X - clock.W
				t.Logf("elapsed %v, clock %.1f DIP, gap %.1f DIP", elapsed, clock.W, gap)
				if math.Abs(float64(gap-13)) > 1 {
					t.Errorf("expected 6 DIP on each side of the divider, got %.1f DIP total", gap)
				}
				if firstWidth == 0 {
					firstWidth = clock.W
					if firstWidth > 35 {
						t.Errorf("reserved excess space for a two-digit clock: %.1f", clock.W)
					}
				} else if clock.W <= firstWidth {
					t.Error("clock did not grow at the minute boundary")
				}
			}
		})
	}
}

func TestFocusCommandKeepsQuestionAndIndicatorSteady(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			m := app.NewModel()
			d := asyncMotionFixture(m)
			m.Preferences.ProcessMode = app.ProcessFocus
			m.Readiness.Capabilities.Steer = true
			d.Session.Status = domain.ExecutionRunning
			start := time.Now().Add(-2 * time.Second)
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &start}}
			ask := d.Items[1]
			ask.TurnID, ask.Phase = "t", "commentary"
			d.Items = d.Items[:1]
			d.Items[0].TurnID = "t"
			m.Snapshot.Sessions[0] = d.Session
			m.Details["s"] = d
			v, ui := asyncMotionTester(t, m, app.NewController(""))
			defer ui.Close()
			const scale = 1.5
			ui.SetScale(scale)
			ui.SetDark(dark)
			v.Sync()
			ui.Advance(time.Second)
			appendRow := func(it domain.Item) {
				d.Items = append(d.Items, it)
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
			}
			appendRow(ask)
			ui.Advance(time.Second)
			card := v.historyRowBounds[ask.ID]
			footer := v.historyRowBounds["turn-footer:t"]
			if card.H == 0 || footer.H == 0 {
				t.Fatal(ui.Texts())
			}
			dot := func() renderedGreenDot {
				img := ui.Image()
				// The dot pulses, but the caption must stay legible throughout.
				var contrast int
				for y := int(footer.Y * scale); y < int((footer.Y+24)*scale); y++ {
					for x := int((footer.X + 22) * scale); x < int((footer.X+96)*scale); x++ {
						ink := int(img.RGBAAt(x, y).R)
						if !dark {
							ink = 255 - ink
						}
						contrast = max(contrast, ink)
					}
				}
				if contrast < 100 {
					t.Fatalf("status text faded during handoff: %d", contrast)
				}
				dots := detectRenderedGreenDots(img, footer.X, footer.X+18, footer.Y-4, footer.Y+28, scale)
				if len(dots) != 1 {
					t.Fatalf("expected a single visible indicator, got %v", dots)
				}
				return dots[0]
			}
			base := dot()
			appendRow(domain.Item{ID: "check", Order: 3, ActivityOrder: 3, Kind: "tool", TurnID: "t", Presentation: "command", Name: "git log", Status: "running"})
			for i := 0; i < 32; i++ {
				ui.Frame()
				if got := v.historyRowBounds[ask.ID]; got != card {
					t.Fatalf("question moved on frame %d: %v -> %v", i, card, got)
				}
				current := dot()
				if math.Abs(float64(current.yCenter-base.yCenter)) > 1 {
					t.Fatalf("indicator moved on frame %d: %v -> %v", i, base, current)
				}
				if got := v.historyRowBounds["process:check"]; got.Y != footer.Y || got.H != footer.H {
					t.Fatalf("status row changed on frame %d: %v -> %v", i, footer, got)
				}
			}
			if !ui.HasText("正在执行命令") {
				t.Fatal(ui.Texts())
			}
		})
	}
}

func TestLiveAsyncAnswerFlight(t *testing.T) {
	for _, mode := range app.ProcessModes {
		for _, confirmAt := range []int{4, 19} {
			t.Run(fmt.Sprintf("%s/confirm-%d", mode, confirmAt), func(t *testing.T) {
				m := app.NewModel()
				d := asyncMotionFixture(m)
				m.Preferences.ProcessMode = mode
				m.Preferences.CollapseLatestTools = true
				m.Readiness.Capabilities.Steer = true
				m.Readiness.Harnesses[0].Capabilities.Steer = true
				d.Session.Status = domain.ExecutionRunning
				start := time.Now().Add(-8 * time.Second)
				d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &start}}
				d.Items[0].TurnID, d.Items[1].TurnID = "t", "t"
				d.Items[1].Phase = "commentary"
				d.Items[2] = domain.Item{ID: "tool", Kind: "tool", Presentation: "command", Name: "git log", TurnID: "t", Order: 3, ActivityOrder: 3, Final: true, Status: "completed"}
				m.Snapshot.Sessions[0] = d.Session
				m.Details["s"] = d
				v, ui := asyncMotionTester(t, m, app.NewController(""))
				defer ui.Close()
				ui.SetScale(1.5)
				ui.SetDark(mode == app.ProcessFocus)
				v.Sync()
				ui.Advance(time.Second)
				if err := ui.Click(probeChoice); err != nil {
					t.Fatal(err)
				}
				ui.Advance(350 * time.Millisecond)
				from, ok := findVisible(ui, probeChoice)
				if !ok {
					t.Fatal(ui.Texts())
				}
				if err := ui.Click("提交答案"); err != nil {
					t.Fatal(err)
				}
				if len(m.Pending) != 1 {
					t.Fatal(m.Error, ui.Texts())
				}
				prev := from
				var prevY float32
				for frame := 0; frame < 35; frame++ {
					if frame == confirmAt {
						for op, in := range m.Pending {
							now := ui.Now()
							answer := domain.Item{ID: "input:" + op, Kind: "user", ReplyTo: "q", TurnID: "t", Order: 4, Text: in.Text, Status: "sent", Final: true, SentAt: &now}
							if err := m.ApplyEvent(domain.Event{Type: "submission", Sequence: m.Sequence + 1, SessionID: "s", Item: &answer, Operation: &domain.Operation{ID: op, State: domain.OperationConfirmed}}); err != nil {
								t.Fatal(err)
							}
						}
						v.Sync()
					}
					ui.Frame()
					dots := detectRenderedGreenDots(ui.Image(), from.X-30, from.X+135, from.Y-75, 665, 1.5)
					if len(dots) != 1 {
						t.Fatalf("frame %d: indicators %v, texts %v", frame, dots, ui.Texts())
					}
					if frame > 0 && math.Abs(float64(dots[0].yCenter-prevY)) > 36 {
						t.Fatalf("frame %d: indicator jumped from %.1f to %.1f", frame, prevY, dots[0].yCenter)
					}
					prevY = dots[0].yCenter
					cur, ok := findVisible(ui, probeChoice)
					if !ok || cur.X < prev.X-1 || cur.X-prev.X > 150 || frame == 5 && cur.X <= from.X+50 || frame >= 18 && (math.Abs(float64(cur.X-prev.X)) > 1 || math.Abs(float64(cur.Y-prev.Y)) > 36 || mode == app.ProcessFull && math.Abs(float64(cur.Y-prev.Y)) > 1) {
						t.Fatalf("frame %d: answer moved from %v to %v, visible=%t", frame, prev, cur, ok)
					}
					prev = cur
				}
				ui.Advance(time.Second)
				if mode != app.ProcessFull {
					if ui.HasText("已回答") {
						t.Fatal("answered question left outside process")
					}
					if err := ui.Click("展开过程"); err != nil {
						t.Fatal(err, ui.Texts())
					}
					ui.Advance(time.Second)
				}
				if prev.X < from.X+300 || !ui.HasText("已回答") || m.Drafts["session:s"] != "保留会话草稿" {
					t.Fatal(prev, ui.Texts())
				}
			})
		}
	}
}

func TestLiveProcessCaptionTransitions(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 0)
	defer ui.Close()
	m := v.Model
	d := m.Details["s"]
	update := func(item domain.Item) {
		item.TurnID = "t"
		if d.Items[len(d.Items)-1].ID == item.ID {
			d.Items[len(d.Items)-1] = item
		} else {
			d.Items = append(d.Items, item)
		}
		m.Sequence++
		d.Sequence = m.Sequence
		m.Details["s"] = d
		v.Sync()
	}
	clockX := func() float32 {
		clock, ok := ui.Find("运行时长")
		if !ok {
			t.Fatal(ui.Texts())
		}
		return clock.X
	}
	command := domain.Item{ID: "check", Kind: "tool", Presentation: "command", Name: "git log", Status: "running", Order: 2, ActivityOrder: 2}
	update(command)
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("正在执行命令") {
		t.Fatal(ui.Texts())
	}
	check := func(item domain.Item, caption, summary string) {
		t.Helper()
		start := clockX()
		update(item)
		var positions []float32
		for i := 0; i < 60; i++ {
			ui.Frame()
			positions = append(positions, clockX())
		}
		end := clockX()
		if !ui.HasText(caption) || !ui.HasText(summary) {
			t.Fatal(ui.Texts())
		}
		for _, x := range positions {
			if x > min(start, end)+1 && x < max(start, end)-1 {
				return
			}
		}
		t.Errorf("%s clock jumped from %.1f to %.1f without intermediate frames", caption, start, end)
	}
	command.Status, command.Final = "completed", true
	check(command, "进行中", "1 条命令")
	check(domain.Item{ID: "tool", Kind: "tool", Name: "lookup", Presentation: "search", Order: 3, ActivityOrder: 3, Status: "running"}, "正在执行工具", "lookup")
	// Same-width captions must still crossfade, even if the summary changes
	// on exactly the same frame. Sample at matching shimmer phases.
	label, ok := ui.Find("正在执行工具")
	if !ok {
		t.Fatal(ui.Texts())
	}
	first, middle, end, remaining := captionCrossfadeInk(ui, label, func() {
		d.Items[len(d.Items)-1].Final = true
		update(domain.Item{ID: "next", Kind: "tool", Presentation: "command", Name: "git diff", Order: 4, ActivityOrder: 4, Status: "running"})
	})
	if end < 500 || first > end/10 || middle < 100 || remaining < 100 {
		t.Fatalf("caption replaced without crossfade: %d %d %d %d", first, middle, end, remaining)
	}
	d.Items[len(d.Items)-1].Final = true
	reason := domain.Item{ID: "reason", Kind: "activity", Presentation: "reasoning", Text: "核对差异", Order: 5, ActivityOrder: 5}
	check(reason, "正在思考", "2 条命令  1 次查阅")
	reason.Final = true
	check(reason, "进行中", "2 条命令  1 次查阅")
	check(domain.Item{ID: "reply", Kind: "assistant", Phase: "final_answer", Text: "结果", Order: 6, ActivityOrder: 6}, "正在回复", "2 条命令  1 次查阅")
}

func TestFocusSummaryEntersAndChangesInPlace(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 0)
			defer ui.Close()
			ui.SetDark(dark)
			ui.Advance(time.Second)
			m := v.Model
			d := m.Details["s"]
			push := func(name string) {
				order := int64(len(d.Items) + 1)
				d.Items[len(d.Items)-1].Final = true
				d.Items = append(d.Items, domain.Item{ID: name, Kind: "tool", Name: name, Presentation: "command", Status: "running", TurnID: "t", Order: order, ActivityOrder: order})
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
			}
			const command = "git log -S mcp_startup"
			push(command)
			ui.Frame()
			r, ok := ui.Find(command)
			if !ok {
				t.Fatal(ui.Texts())
			}
			first := ui.Image()
			ui.Advance(55 * time.Millisecond)
			middle := ui.Image()
			ui.Advance(80 * time.Millisecond)
			end := ui.Image()
			// Before the left caption starts growing, the new suffix has
			// already passed through multiple distinct opacity levels.
			if a, b := latestTextDifference(first, middle, r), latestTextDifference(middle, end, r); a < 500 || b < 500 {
				t.Fatalf("first command snapped into place: %d %d", a, b)
			}
			ui.Advance(time.Second)
			before, _ := ui.Find(command)
			push("git status")
			ui.Frame()
			after, ok := ui.Find("git status")
			if !ok || math.Abs(float64(before.X-after.X)) > 1 {
				t.Fatalf("summary lost its origin: %v %v", before, after)
			}
			start := ui.Image()
			ui.Advance(55 * time.Millisecond)
			changing := ui.Image()
			ui.Advance(time.Second)
			if a, b := latestTextDifference(start, changing, before), latestTextDifference(changing, ui.Image(), before); a < 500 || b < 500 {
				t.Fatalf("command replaced without a transition: %d %d", a, b)
			}
		})
	}
}

func TestFocusSummaryFollowsCompletion(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 5)
	defer ui.Close()
	origin, ok := ui.Find("4 条命令")
	if !ok {
		t.Fatal(ui.Texts())
	}
	m := v.Model
	d := m.Details["s"]
	ms := int64(9000)
	d.Turns[0].DurationMS = &ms
	d.Turns[0].Status = domain.ExecutionCompleted
	d.Session.Status = domain.ExecutionCompleted
	m.Sequence++
	d.Sequence = m.Sequence
	m.Details["s"] = d
	m.Snapshot.Sessions[0] = d.Session
	v.Sync()
	var samples []float32
	for i := 0; i < 24; i++ {
		ui.Frame()
		if rect, ok := ui.Find("4 条命令"); ok {
			samples = append(samples, rect.X)
		} else {
			t.Fatal(ui.Texts())
		}
	}
	end := samples[len(samples)-1]
	if math.Abs(float64(samples[0]-origin.X)) > 1 || !ui.HasText("用时 9 秒") {
		t.Fatalf("completion moved the summary too early: %.1f -> %v, %v", origin.X, samples, ui.Texts())
	}
	for _, x := range samples {
		if x < origin.X-1 && x > end+1 {
			return
		}
	}
	t.Fatalf("summary snapped to the receipt: %.1f -> %v", origin.X, samples)
}

func TestProcessApprovalReceiptReopensWithDecision(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			v, ui := processFixture(mode, 2)
			defer ui.Close()
			m := v.Model
			d := m.Details["s"]
			const prompt = "允许运行测试？"
			d.Items = append(d.Items, domain.Item{ID: "request:r", TurnID: "t", Kind: "request", Status: "pending", Text: prompt})
			d.Requests = []domain.PendingRequest{{ID: "r", SessionID: "s", TurnID: "t", State: domain.RequestPending, Title: prompt, Kind: "approval"}}
			sync := func() {
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
			}
			sync()
			if !ui.HasText(prompt) {
				t.Fatal("pending approval missing", ui.Texts())
			}
			d.Requests[0].State = domain.RequestAnswered
			d.Requests[0].Receipt = []domain.ContentPart{{Kind: "text", Text: "已拒绝"}}
			d.Items[3].Final, d.Items[3].Status = true, "answered"
			d.Items = append(d.Items, domain.Item{ID: "request-result:r", TurnID: "t", Kind: "request_result", Presentation: "approval", Parts: d.Requests[0].Receipt, Final: true, Status: "answered"})
			sync()
			if ui.HasText("· 已拒绝") != (mode == app.ProcessFold) {
				t.Fatal("receipt outside its process", ui.Texts())
			}
			addProcessAnswer(v, ui)
			ui.Advance(time.Second)
			if ui.HasText("· 已拒绝") || !ui.HasText("提示来自 6fd1de9c。") {
				t.Fatal(ui.Texts())
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err, ui.Texts())
			}
			ui.Advance(time.Second)
			if !ui.HasText("· 已拒绝") || !ui.HasText(prompt) {
				t.Fatal(ui.Texts())
			}
		})
	}
}

func TestProcessPagedReceipt(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 0)
	defer ui.Close()
	m := v.Model
	d := m.Details["s"]
	const decision = "本会话允许执行测试"
	d.Items = append(d.Items, domain.Item{ID: "request-result:r", Kind: "request_result", TurnID: "t", Status: "answered", Presentation: "approval", Final: true, Parts: []domain.ContentPart{{Text: decision}}})
	m.Sequence++
	d.Sequence = m.Sequence
	m.Details["s"] = d
	v.Sync()
	ui.Advance(time.Second)
	if ui.HasText(decision) {
		t.Fatal("receipt outside its process")
	}
	if err := ui.Click("展开过程"); err != nil {
		t.Fatal(err, ui.Texts())
	}
	ui.Advance(time.Second)
	if !ui.HasText(decision) {
		t.Fatal("receipt missing when the original request is on an earlier page", ui.Texts())
	}
}
