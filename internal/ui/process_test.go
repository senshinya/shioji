package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strings"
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
			if ui.HasText("4 条命令") != (mode == app.ProcessFocus) {
				t.Fatal(ui.Texts())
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
			if ui.HasText("核对提交记录与启动时序，检查第 1 组。") || !ui.HasText("4 条命令") {
				t.Fatal("missing collapsed summary", ui.Texts())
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
			if !ui.HasText("4 条命令") {
				t.Fatal(ui.Texts())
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
			d.Items[5].Status = "failed"
			d.Items[5].Final = true
			m.Details["s"] = d
			addProcessAnswer(v, ui)
			for i := 0; i < 16; i++ {
				if dots := detectRenderedGreenDots(ui.Image(), 290, 790, 130, 480, 2); len(dots) != 1 {
					t.Fatalf("frame %d: %v, %v", i, dots, ui.Texts())
				}
				ui.Frame()
			}
			if !ui.HasText("4 条命令") || ui.HasText("1 项未成功") || ui.HasText(d.Items[5].Name) {
				t.Fatal(ui.Texts())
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
			if !ui.HasText("正在执行命令") || !ui.HasText("1 条命令") || ui.HasText("git log") {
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
	if !ui.HasText("正在执行命令") || !ui.HasText("1 条命令") || ui.HasText("git log") {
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
	check(domain.Item{ID: "tool", Kind: "tool", Name: "lookup", Presentation: "search", Order: 3, ActivityOrder: 3, Status: "running"}, "正在执行工具", "1 条命令  1 次查阅")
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
			sync := func() {
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
				ui.Frame()
			}
			find := func(label string) n.Rect {
				t.Helper()
				r, ok := ui.Find(label)
				if !ok {
					t.Fatal(label, ui.Texts())
				}
				return r
			}
			// Keep the left caption and clock fixed. Measure the bare
			// disclosure alone before any tools have arrived.
			empty := ui.Image()
			d.Items = append(d.Items, domain.Item{ID: "note", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "核对中", Final: true})
			sync()
			button := find("展开过程")
			arrow := n.Rect{X: button.X + button.W - 14, Y: button.Y, W: 14, H: 20}
			first := latestTextDifference(empty, ui.Image(), arrow)
			ui.Advance(85 * time.Millisecond)
			mid := latestTextDifference(empty, ui.Image(), arrow)
			ui.Advance(200 * time.Millisecond)
			end := latestTextDifference(empty, ui.Image(), arrow)
			if end < 100 || first > end/10 || mid <= first || mid >= end {
				t.Fatalf("instant disclosure: %d %d %d", first, mid, end)
			}
			tool := func(id, kind string) {
				d.Items = append(d.Items, domain.Item{ID: id, TurnID: "t", Kind: "tool", Presentation: kind, Name: "git status", Status: "completed", Final: true})
				sync()
			}
			checkWidth := func(change func(), label string) {
				t.Helper()
				start := find("展开过程").W
				change()
				first := find("展开过程").W
				ui.Advance(100 * time.Millisecond)
				middle := find("展开过程").W
				ui.Advance(220 * time.Millisecond)
				end := find("展开过程").W
				if math.Abs(float64(first-start)) > 1 || middle <= min(start, end)+1 || middle >= max(start, end)-1 {
					t.Fatalf("summary %q jumped: %g -> %g -> %g -> %g", label, start, first, middle, end)
				}
				if label != "" {
					find(label)
				}
				if ui.HasText("git status") {
					t.Fatal("command in collapsed summary")
				}
			}
			checkWidth(func() { tool("one", "command") }, "1 条命令")
			r := find("1 条命令")
			digit := n.Rect{X: r.X, Y: r.Y, W: 8, H: r.H}
			old := ui.Image()
			tool("two", "command")
			start := ui.Image()
			ui.Advance(110 * time.Millisecond)
			moving := ui.Image()
			ui.Advance(180 * time.Millisecond)
			done := ui.Image()
			if a, b, c := latestTextDifference(old, start, digit), latestTextDifference(start, moving, digit), latestTextDifference(moving, done, digit); a > 100 || b < 100 || c < 100 {
				t.Fatalf("count skipped roll: %d %d %d", a, b, c)
			}
			find("2 条命令")
			checkWidth(func() { tool("read", "search") }, "2 条命令  1 次查阅")
			checkWidth(func() { d.Items = d.Items[:2]; sync() }, "")
			d.Items = d.Items[:1]
			sync()
			outgoing := latestTextDifference(empty, ui.Image(), arrow)
			ui.Advance(35 * time.Millisecond)
			fading := latestTextDifference(empty, ui.Image(), arrow)
			ui.Advance(220 * time.Millisecond)
			gone := latestTextDifference(empty, ui.Image(), arrow)
			if outgoing <= fading || fading <= gone || gone > 10 || ui.HasText("展开过程") {
				t.Fatalf("disclosure exit: %d %d %d", outgoing, fading, gone)
			}
		})
	}
}

func TestProcessSummaryFollowsCompletion(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			v, ui := processFixture(mode, 5)
			if mode == app.ProcessFold {
				addProcessAnswer(v, ui)
				ui.Advance(time.Second)
			}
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
		})
	}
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

func TestProcessAnswerBottomAndReceipt(t *testing.T) {
	var clearance, settled float32
	check := func(t *testing.T, mode app.ProcessMode) {
		v, ui := processFixture(mode, 5)
		defer ui.Close()
		m := v.Model
		d := m.Details["s"]
		d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: strings.Repeat("正文内容。\n\n", 30) + "最后一行。"})
		update := func() {
			m.Sequence++
			d.Sequence = m.Sequence
			m.Details["s"] = d
			m.Snapshot.Sessions[0] = d.Session
			v.Sync()
		}
		update()
		ui.Frame()
		ui.Advance(2 * time.Second)
		find := func(label string) n.Rect {
			t.Helper()
			r, ok := ui.Find(label)
			if !ok {
				t.Fatalf("missing %q", label)
			}
			return r
		}
		gap := func(label string) float32 {
			r := find(label)
			return find("会话底部面板").Y - r.Y - r.H
		}
		list := v.lists["s"]
		if before, _ := list.ScrollEdges(); before <= 0 || !list.FollowingEnd() {
			t.Fatal("expected overflow and follow")
		}
		if mode == app.ProcessFull {
			clearance = gap("正在回复")
			settled = gap("最后一行。")
			return
		}
		prev := gap("最后一行。")
		if math.Abs(float64(prev-clearance)) > 1 {
			t.Fatalf("answer gap %.1f, full status %.1f", prev, clearance)
		}
		now := ui.Now()
		d.Items[len(d.Items)-1].Final = true
		d.Turns[0].CompletedAt = &now
		d.Turns[0].Status, d.Session.Status = domain.ExecutionCompleted, domain.ExecutionCompleted
		update()
		for frame := range 24 {
			ui.Frame()
			cur := gap("最后一行。")
			if cur < prev-1 || cur > settled+1 || cur-prev > (settled-clearance)/3 || frame == 0 && cur > prev+1 || !list.FollowingEnd() {
				t.Fatalf("frame %d: gap %.1f -> %.1f (target %.1f)", frame, prev, cur, settled)
			}
			prev = cur
		}
		if math.Abs(float64(prev-settled)) > 1 || math.Abs(float64(find("复制回复").X-find("最后一行。").X)) > 1 {
			t.Fatal("misaligned receipt", prev, settled, find("复制回复"), find("最后一行。"))
		}
	}
	check(t, app.ProcessFull)
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		t.Run(string(mode), func(t *testing.T) {
			check(t, mode)
		})
	}
}

func TestProcessOpenFollowsLatest(t *testing.T) {
	for _, tc := range []struct {
		mode      app.ProcessMode
		completed bool
	}{
		{app.ProcessFocus, false}, {app.ProcessFold, false},
		{app.ProcessFocus, true}, {app.ProcessFold, true},
	} {
		mode := tc.mode
		t.Run(fmt.Sprintf("%s/completed=%t", mode, tc.completed), func(t *testing.T) {
			v, ui := processFixture(mode, 200)
			defer ui.Close()
			list := v.lists["s"]
			if mode == app.ProcessFold {
				addProcessAnswer(v, ui)
			} else {
				// The latest header is already at the bottom of a long conversation.
				d := v.Model.Details["s"]
				d.Items = append([]domain.Item{{ID: "previous", Kind: "assistant", Text: strings.Repeat("上一轮。\n\n", 30), Final: true}}, d.Items...)
				v.Model.Sequence++
				d.Sequence = v.Model.Sequence
				v.Model.Details["s"] = d
				v.Sync()
				ui.Frame()
			}
			if tc.completed {
				m := v.Model
				d := m.Details["s"]
				if mode == app.ProcessFocus {
					d.Items = append(d.Items, domain.Item{ID: "answer", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "提示来自 6fd1de9c。"})
				}
				d.Items[len(d.Items)-1].Final = true
				now := ui.Now()
				d.Turns[0].CompletedAt = &now
				d.Turns[0].Status, d.Session.Status = domain.ExecutionCompleted, domain.ExecutionCompleted
				m.Snapshot.Sessions[0] = d.Session
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
				ui.Frame()
			}
			ui.Advance(time.Second)
			before, _ := list.ScrollEdges()
			if (before > 0) != (mode == app.ProcessFocus) {
				t.Fatal("unexpected initial scroll", before)
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			for i := range 20 {
				ui.Frame()
				if i == 1 {
					reveals := list.process.Reveal(nil, ui.Now())
					if len(reveals) != 1 || reveals[0].FromEnd != (before > 0) {
						t.Fatal("wrong reveal direction", reveals)
					}
				}
				if !list.FollowingEnd() {
					t.Fatalf("lost follow on frame %d", i)
				}
			}
			if before, after := list.ScrollEdges(); before <= 0 || after > 1 {
				t.Fatal("not at end", before, after)
			}
			if mode == app.ProcessFocus && !tc.completed {
				addProcessAnswer(v, ui)
				ui.Advance(time.Second)
			}
			if _, ok := ui.Find("提示来自 6fd1de9c。"); !ok || !list.FollowingEnd() {
				t.Fatal("lost latest answer")
			}
		})
	}
}

func TestProcessOpenKeepsReadingPosition(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(fmt.Sprintf("history=%t", history), func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 100)
			defer ui.Close()
			m := v.Model
			d := m.Details["s"]
			if history {
				d.Turns[0].Status = domain.ExecutionCompleted
				d.Turns = append(d.Turns, domain.Turn{ID: "next", Status: domain.ExecutionRunning})
				d.Items = append(d.Items, domain.Item{ID: "next-input", TurnID: "next", Kind: "user", Text: "下一轮", Status: "sent", Final: true})
			} else {
				d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: strings.Repeat("回答正文。\n\n", 40)})
			}
			m.Sequence++
			d.Sequence = m.Sequence
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(2 * time.Second)
			list := v.lists["s"]
			if !history {
				list.ScrollTo(1, s.Start)
				ui.Frame()
				ui.Advance(time.Second)
			}
			before, ok := ui.Find("展开过程")
			if !ok || list.FollowingEnd() != history {
				t.Fatal("missing heading or wrong follow state", before, list.FollowingEnd())
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			after, ok := ui.Find("收起过程")
			if !ok || list.FollowingEnd() || math.Abs(float64(before.Y-after.Y)) > 1 {
				t.Fatal("lost reading position", before, after, list.FollowingEnd())
			}
		})
	}
}

func TestFocusLiveProcessHeaderBaseline(t *testing.T) {
	_, ui := processFixture(app.ProcessFocus, 5)
	defer ui.Close()
	// The summary shares the title baseline and stays mounted in both states.
	before, ok := ui.Find("4 条命令")
	if !ok {
		t.Fatal("missing process summary")
	}
	for _, label := range []string{"展开过程", "收起过程"} {
		if err := ui.Click(label); err != nil {
			t.Fatal(err)
		}
		for frame := range 16 {
			ui.Frame()
			summary, ok := ui.Find("4 条命令")
			if !ok || math.Abs(float64(summary.Y-before.Y)) > 1 {
				t.Fatalf("%s frame %d: header jumped from %.1f to %.1f", label, frame, before.Y, summary.Y)
			}
		}
	}
}

func TestFocusExpansionSurvivesHistoryDelivery(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 5)
			defer ui.Close()
			m := v.Model
			v.Controller = app.NewController("")
			m.WorkerMinor = 37
			d := m.Details["s"]
			d.History = &domain.HistoryWindow{First: 1, Last: 6}
			for i := range d.Items {
				d.Items[i].Order = int64(i + 1)
			}
			m.Details["s"] = d
			if cached {
				m.HistoryReads["s"] = &app.HistoryRead{Pending: true}
			}
			v.Sync()
			ui.Frame()
			if !cached {
				v.requestHistory(domain.HistoryQuery{}, true)
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(80 * time.Millisecond)
			if cached {
				if err := m.MergeHistoryPage(d, m.HistoryReads["s"], true, domain.HistoryQuery{SessionID: "s"}); err != nil {
					t.Fatal(err)
				}
				m.FoldToolHistory["s"], m.HistoryOpenings["s"] = true, true
			} else {
				body, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				historyJob(t, v, "session.history").Apply(m, body, nil)
			}
			v.Sync()
			ui.Advance(time.Second)
			if _, ok := ui.Find("收起过程"); !ok || !ui.HasText(d.Items[1].Text) {
				t.Fatal("history delivery discarded manual expansion", ui.Texts())
			}
		})
	}
}

func TestFocusIndicatorSurvivesUpdateBeforeLastFrame(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 5)
	defer ui.Close()
	if err := ui.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	// Timers run before frame callbacks. Deliver tool output after the
	// disclosure deadline but before the frame that settles its indicator.
	updated := false
	v.uiContext().After(180*time.Millisecond, func() {
		m := v.Model
		item := m.Details["s"].Items[5]
		item.Text += "\nmore output"
		if err := m.ApplyEvent(domain.Event{Type: "item.upsert", SessionID: "s", Sequence: m.Sequence + 1, Item: &item}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		updated = true
	})
	for frame := range 18 {
		ui.Frame()
		if dots := detectRenderedGreenDots(ui.Image(), 290, 720, 130, 480, 1); len(dots) != 1 {
			t.Fatalf("frame %d: expected one live indicator, got %v", frame, dots)
		}
	}
	if !updated || v.lists["s"].process.Animating() {
		t.Fatal("did not exercise the end of the handoff")
	}
}

func TestFocusCloseLatestSettlesWithReveal(t *testing.T) {
	for _, phase := range []string{"progress", "command", "answer"} {
		t.Run(phase, func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 5)
			defer ui.Close()
			ui.SetScale(2)
			ui.SetDark(true)
			m := v.Model
			d := m.Details["s"]
			d.Items = append([]domain.Item{{ID: "old", Kind: "assistant", Text: strings.Repeat("之前的回复。\n\n", 26), Final: true}}, d.Items...)
			switch phase {
			case "command":
				last := &d.Items[len(d.Items)-1]
				last.Status, last.Final = "running", false
			case "answer":
				d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: "正在输出正文。"})
			}
			m.Sequence++
			d.Sequence = m.Sequence
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			find := func(label string) n.Rect {
				t.Helper()
				r, ok := ui.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r
			}
			target := find("展开过程")
			// Changing ownership must not restart the pulse, teleport the dot,
			// or fade the whole line while an unrelated title disappears.
			var lastY float32
			var prevGreen int
			checkDot := func(frame int) {
				t.Helper()
				dots := detectRenderedGreenDots(ui.Image(), 290, 720, 350, 658, 2)
				if len(dots) != 1 || prevGreen-dots[0].peakGreen > 15 {
					t.Fatalf("frame %d: expected one opaque live dot, got %v", frame, dots)
				}
				y := dots[0].yCenter
				if lastY != 0 && (y < lastY-12 || y > lastY+12) {
					t.Fatalf("frame %d: dot jumped %.1f -> %.1f", frame, lastY, y)
				}
				lastY, prevGreen = y, dots[0].peakGreen
				clock := find("运行时长")
				if math.Abs(float64(clock.Y+10-y)) > 1 {
					t.Fatalf("frame %d: clock left dot %.1f vs %.1f", frame, clock.Y, y)
				}
			}
			checkDot(-1)
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			for frame := range 15 {
				ui.Frame()
				checkDot(frame)
			}
			ui.Advance(time.Second)
			prevGreen = 0
			checkDot(-1)
			prev := find("收起过程").Y
			startX := find("4 条命令").X
			if err := ui.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
			list := v.lists["s"]
			var moved bool
			for frame := range 18 {
				ui.Frame()
				r := find("展开过程")
				if !list.FollowingEnd() || ui.HasText("查看过程") || v.returnToLatestVisible {
					t.Fatal("lost live state", frame, ui.Texts())
				}
				if r.Y < prev-1 || r.Y > target.Y+1 || frame >= 9 && math.Abs(float64(r.Y-target.Y)) > 1 {
					t.Fatalf("frame %d: heading %.2f -> %.2f, target %.2f", frame, prev, r.Y, target.Y)
				}
				checkDot(frame)
				x := find("4 条命令").X
				if frame < 4 && x > startX+1 {
					moved = true
				}
				prev = r.Y
			}
			if !moved || list.process.Animating() || ui.HasText("收起过程") {
				t.Fatal("handoff did not settle")
			}
		})
	}
}

func TestFocusDisclosureClippedToolKeepsMoving(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 12)
	defer ui.Close()
	ui.SetScale(2)
	ui.SetDark(true)
	d := v.Model.Details["s"]
	last := &d.Items[len(d.Items)-1]
	last.Status, last.Final = "running", false
	v.Model.Sequence++
	d.Sequence = v.Model.Sequence
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	var prev float32
	var prevGreen int
	for _, label := range []string{"展开过程", "收起过程"} {
		if err := ui.Click(label); err != nil {
			t.Fatal(err)
		}
		for i := range 15 {
			ui.Frame()
			dots := detectRenderedGreenDots(ui.Image(), 290, 720, 130, 440, 2)
			if len(dots) != 1 || prevGreen-dots[0].peakGreen > 15 {
				t.Fatal(label, i, dots)
			}
			y := dots[0].yCenter
			if prev > 0 && (math.Abs(float64(y-prev)) > 50 || label == "展开过程" && y < prev-1 || label == "收起过程" && y > prev+1) {
				t.Fatalf("%s frame %d: dot %.1f -> %.1f", label, i, prev, y)
			}
			prev, prevGreen = y, dots[0].peakGreen
		}
	}
}

func TestFocusCollapseKeepsProcessContentAboveIndicator(t *testing.T) {
	// The longer process starts closing from the list end, then stops
	// scrolling once its remaining rows fit in the viewport.
	for _, count := range []int{12, 36} {
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("items=%d/scale=%g", count, scale), func(t *testing.T) {
				_, ui := processFixture(app.ProcessFocus, count)
				defer ui.Close()
				ui.SetScale(scale)
				ui.SetDark(scale == 2)
				ui.Advance(time.Second)
				collapsed := ui.Image()
				header, ok := ui.Find("展开过程")
				if !ok {
					t.Fatal("missing process header")
				}
				if err := ui.Click("展开过程"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
				if err := ui.Click("收起过程"); err != nil {
					t.Fatal(err)
				}
				for frame := range 12 {
					ui.Frame()
					clock, ok := ui.Find("运行时长")
					if !ok {
						t.Fatalf("frame %d: missing live clock", frame)
					}
					left := int(header.X * scale)
					bottom := int(math.Ceil(float64((clock.Y + clock.H) * scale)))
					below := image.Rect(left, bottom, left+int(300*scale), bottom+int(clock.H*scale))
					if !samePixelsIn(collapsed, ui.Image(), below) {
						t.Fatalf("frame %d: process ink below live indicator in %v", frame, below)
					}
				}
			})
		}
	}
}

func TestFocusLatestReversalKeepsPinnedToolIndicator(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 200)
	defer ui.Close()
	ui.SetDark(true)
	ui.SetScale(2)
	d := v.Model.Details["s"]
	last := &d.Items[len(d.Items)-1]
	last.Status, last.Final = "running", false
	d.Items = append([]domain.Item{{ID: "old", Kind: "assistant", Text: strings.Repeat("之前的回复。\n\n", 26), Final: true}}, d.Items...)
	v.Model.Sequence++
	d.Sequence = v.Model.Sequence
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	start, ok := ui.Find("展开过程")
	if !ok {
		t.Fatal("missing latest progress")
	}
	for frame := range 22 {
		switch frame {
		case 0, 6:
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
		case 3:
			if err := ui.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
		}
		ui.Frame()
		dots := detectRenderedGreenDots(ui.Image(), 290, 720, 48, 658, 2)
		if len(dots) != 1 || math.Abs(float64(dots[0].yCenter-start.Y-10)) > 1 {
			t.Fatalf("frame %d: pinned tool indicator left the bottom, heading %.2f, dots %v", frame, start.Y, dots)
		}
	}
}

func TestProcessDelegationHandoff(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			v, ui := processFixture(mode, 0)
			defer ui.Close()
			m := v.Model
			d := m.Details["s"]
			d.Items = []domain.Item{
				{ID: "report", Kind: "delegation_batch_report", Final: true, DelegationReport: &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "child", Title: "审查", State: domain.DelegatedStateCompleted}}}},
				{ID: "wake", Kind: "activity", TurnID: "t", Presentation: domain.WorkContinuationPresentation, Status: "sent", Final: true},
				{ID: "final", Kind: "assistant", Phase: "final_answer", TurnID: "t", Text: "汇总完成", Final: true},
			}
			d.Turns[0].Status = domain.ExecutionCompleted
			d.Session.Status = domain.ExecutionCompleted
			m.Snapshot.Sessions[0] = d.Session
			m.Details["s"] = d
			m.Sequence++
			v.Sync()
			ui.Advance(time.Second)
			const caption = "受管子会话已完成，自动继续 · 审查"
			if ui.HasText(caption) || !ui.HasText("汇总完成") {
				t.Fatal(ui.Texts())
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			header, ok := ui.Find("收起过程")
			marker, shown := ui.Find(caption)
			answer, visible := ui.Find("汇总完成")
			if !ok || !shown || !visible || header.Y >= marker.Y || marker.Y >= answer.Y {
				t.Fatalf("header=%v marker=%v answer=%v texts=%v", header, marker, answer, ui.Texts())
			}
			if err := ui.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if ui.HasText(caption) || !ui.HasText("汇总完成") {
				t.Fatal(ui.Texts())
			}
		})
	}
}

func TestProcessManualCompaction(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		for _, source := range []bool{true, false} {
			t.Run(fmt.Sprint(mode, source), func(t *testing.T) {
				m := layoutModel()
				m.Preferences.ProcessMode = mode
				s := m.Snapshot.Sessions[0]
				s.Status = domain.ExecutionCompleted
				s.ThreadID = "source"
				s.ContextAction = &domain.ContextAction{OperationID: "compact", SourceRef: s.ThreadID, TurnID: "ct", State: s.Status}
				m.Snapshot.Sessions[0] = s
				d := m.Details["s"]
				d.Session = s
				d.Turns = []domain.Turn{{ID: "ct", Status: s.Status, Presentation: "compaction"}}
				d.Items = []domain.Item{{ID: "context-command:compact", TurnID: "ct", Kind: "command", Presentation: "compact", Name: "压缩上下文", Final: true}}
				label := "压缩命令已结束"
				if source {
					label = "上下文已压缩"
					d.Items = append(d.Items, domain.Item{ID: "result", TurnID: "ct", Kind: "activity", Presentation: "compaction", Name: label, Status: "completed", Final: true})
				}
				m.Details["s"] = d
				v := New(m, nil, "")
				ui := n.NewTester(v.View, 1160, 760)
				defer ui.Close()
				v.Sync()
				ui.Advance(time.Second)
				if ui.HasText("上下文已压缩") || ui.HasText("压缩命令已结束") {
					t.Fatal(ui.Texts())
				}
				if err := ui.Click("展开过程"); err != nil {
					t.Fatal(err, ui.Texts())
				}
				ui.Advance(time.Second)
				if !ui.HasText(label) {
					t.Fatal(ui.Texts())
				}
			})
		}
	}
}

func TestFocusOpenShowsExistingProseAndStreamsOnlyAdditions(t *testing.T) {
	v, tt := processFixture(app.ProcessFocus, 0)
	defer tt.Close()
	m := v.Model
	d := m.Details["s"]
	d.Items = append(d.Items,
		domain.Item{ID: "first", TurnID: "t", Kind: "assistant", Order: 2, Phase: "commentary", Text: "第一段已在折叠期间完成。", Final: true},
		domain.Item{ID: "live", TurnID: "t", Kind: "assistant", Order: 3, Phase: "commentary", Text: "第二段还有后续内容。"})
	sync := func() {
		m.Details["s"] = d
		m.Sequence++
		v.Sync()
		tt.Frame()
	}
	sync()
	tt.Advance(time.Second)
	open := func() {
		t.Helper()
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(65 * time.Millisecond)
		for _, item := range d.Items[1:] {
			if !tt.HasText(item.Text) || v.replyStreams[item.ID].revealing {
				t.Fatalf("replayed %s on expand: %v", item.ID, tt.Texts())
			}
		}
	}
	open()
	prefix := d.Items[2].Text
	d.Items[2].Text += " " + replyBurst
	sync()
	if !tt.HasText(prefix) || tt.HasText("Stream tail.") {
		t.Fatal("new suffix did not stream separately", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	if !tt.HasText("Stream tail.") {
		t.Fatal("missing new suffix", tt.Texts())
	}
	if err := tt.Click("收起过程"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	d.Items[2].Text += " 折叠时新增的内容。"
	sync()
	tt.Advance(time.Second)
	open()
}

func TestFocusOpenKeepsAnswerStreaming(t *testing.T) {
	v, tt := processFixture(app.ProcessFocus, 1)
	defer tt.Close()
	m := v.Model
	d := m.Details["s"]
	d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: strings.Repeat(replyBurst+" ", 3) + "最终结尾。"})
	m.Details["s"] = d
	m.Sequence++
	v.Sync()
	tt.Advance(90 * time.Millisecond)
	answer := v.replyStreams["answer"]
	before := answer.presentedLen
	if before <= 0 || !answer.revealing {
		t.Fatal("answer did not start streaming", before)
	}
	if err := tt.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(65 * time.Millisecond)
	if answer.presentedLen < before || !answer.revealing || tt.HasText("最终结尾。") {
		t.Fatalf("opening the process disrupted the answer: %d -> %d", before, answer.presentedLen)
	}
	tt.Advance(4 * time.Second)
	if !tt.HasText("最终结尾。") {
		t.Fatal("answer did not finish")
	}
}

func TestProcessAnswerEntranceFollowsMeasuredHeight(t *testing.T) {
	for _, text := range []string{"普通正文。", "# 标题", "~~~go\nfmt.Println(42)\n~~~"} {
		t.Run(text, func(t *testing.T) {
			v, tt := processFixture(app.ProcessFocus, 5)
			defer tt.Close()
			m := v.Model
			d := m.Details["s"]
			d.Items = append([]domain.Item{{ID: "old", Kind: "assistant", Text: strings.Repeat("之前的回复。\n\n", 30), Final: true}}, d.Items...)
			sync := func() {
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
			}
			sync()
			tt.Advance(time.Second)
			list := v.lists["s"]
			start, _ := list.ScrollEdges()
			header, ok := tt.Find("展开过程")
			if !ok || start <= 0 {
				t.Fatal("expected a collapsed process at the end of a long conversation")
			}
			d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: text})
			sync()
			// A change of ownership alone must not consume any space.
			tt.Render()
			prev := start
			for frame := range 40 {
				cur, gap := list.ScrollEdges()
				r, ok := tt.Find("展开过程")
				if !ok || !list.FollowingEnd() || gap > 1 || math.Abs(float64(r.Y-header.Y+cur-start)) > 1 {
					t.Fatalf("frame %d: indicator and scroll diverged, y=%g scroll=%g gap=%g", frame, r.Y, cur, gap)
				}
				if cur < prev-.5 || cur > prev+10 || frame == 0 && cur > start+.5 {
					t.Fatalf("frame %d: scroll jumped %g -> %g", frame, prev, cur)
				}
				prev = cur
				tt.Frame()
			}
			if prev-start < 30 {
				t.Fatal("answer failed to open")
			}
		})
	}
}

func TestFocusCollapseAfterReadingLatestProcess(t *testing.T) {
	for _, phase := range []string{"running", "completed", "long answer"} {
		t.Run(phase, func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 100)
			defer ui.Close()
			m := v.Model
			d := m.Details["s"]
			d.Items[0].Text = strings.Repeat("历史问题。\n", 50)
			if phase != "running" {
				now := ui.Now()
				d.Turns[0].CompletedAt = &now
				d.Turns[0].Status, d.Session.Status = domain.ExecutionCompleted, domain.ExecutionCompleted
				m.Snapshot.Sessions[0] = d.Session
				answer := "检查完成。"
				if phase == "long answer" {
					answer = strings.Repeat("这里还有正文。\n\n", 48)
				}
				d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t", Kind: "assistant", Phase: "final_answer", Text: answer, Final: true})
			}
			m.Sequence++
			d.Sequence = m.Sequence
			m.Details["s"] = d
			v.Sync()
			ui.Advance(time.Second)
			list := v.lists["s"]
			if phase == "long answer" {
				list.ScrollTo(2, s.Center)
				ui.Advance(time.Second)
			}
			if err := ui.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			// The heading is now above the viewport. Scroll back to collapse it.
			list.ScrollTo(2, s.Center)
			ui.Advance(time.Second)
			if list.FollowingEnd() || !ui.HasText("回到最新") {
				t.Fatal("expected to be reading the expanded process")
			}
			if err := ui.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			wantEnd := phase != "long answer"
			before, after := list.ScrollEdges()
			if list.AtEnd() != wantEnd || list.FollowingEnd() != wantEnd || ui.HasText("回到最新") == wantEnd {
				t.Fatalf("scroll=(%.1f,%.1f) end=%v follow=%v latest=%v", before, after, list.AtEnd(), list.FollowingEnd(), ui.HasText("回到最新"))
			}
			if phase == "running" {
				addProcessAnswer(v, ui)
				ui.Advance(time.Second)
				if !list.FollowingEnd() || !list.AtEnd() || ui.HasText("回到最新") {
					t.Fatal("new output detached after collapse")
				}
			}
		})
	}
}

func TestFocusLiveToolCollapseKeepsClockAtEnd(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming=%t", streaming), func(t *testing.T) {
			v, ui := processFixture(app.ProcessFocus, 5)
			defer ui.Close()
			m := v.Model
			d := m.Details["s"]
			d.Items[5].Status, d.Items[5].Final = "running", false
			d.Items[0].Text = strings.Repeat("历史问题。\n", 50)
			update := func() {
				m.Sequence++
				d.Sequence = m.Sequence
				m.Details["s"] = d
				v.Sync()
			}
			update()
			ui.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := ui.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			click("展开过程")
			ui.Advance(time.Second)
			const group = "4 次工具调用"
			target, ok := ui.Find(group)
			if !ok {
				t.Fatal("missing collapsed live group")
			}
			click(group)
			ui.Advance(time.Second)
			clock, ok := ui.Find("运行时长")
			if !ok || !v.lists["s"].FollowingEnd() {
				t.Fatal("expanded group should be following live output")
			}
			click(group)
			for frame := range 18 {
				if streaming {
					d.Items[5].Text += "."
					update()
				}
				ui.Frame()
				now, ok := ui.Find("运行时长")
				if !ok || math.Abs(float64(now.Y-clock.Y)) > 1 {
					t.Fatalf("frame %d: live clock %.1f, want %.1f", frame, now.Y, clock.Y)
				}
				if frame >= 9 {
					if r, ok := ui.Find(group); !ok || math.Abs(float64(r.Y-target.Y)) > 1 {
						t.Fatalf("frame %d: heading %.1f, want %.1f", frame, r.Y, target.Y)
					}
				}
			}
		})
	}
}

func TestFocusReopeningLongProcessDoesNotAnimateOldTools(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 2000)
	defer ui.Close()
	if err := ui.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	for frame := range 16 {
		ui.Frame()
		if n := len(v.historyRowBounds); n > 100 {
			t.Errorf("frame %d: mounted %d rows while opening a single viewport", frame, n)
		}
		if n := len(v.toolArrivals.motions); n != 0 {
			t.Fatalf("frame %d: replayed %d arrivals inside process disclosure", frame, n)
		}
	}
}

func TestFocusSwitchDuringDisclosureRetiresToolMotion(t *testing.T) {
	v, ui := processFixture(app.ProcessFocus, 5)
	defer ui.Close()
	m := v.Model
	other := domain.Session{ID: "other", WorkspaceID: m.Details["s"].Session.WorkspaceID, Title: "另一个会话"}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, other)
	m.Details[other.ID] = domain.SessionDetail{Session: other, Items: []domain.Item{{ID: "reply", Kind: "assistant", Text: "历史回复", Final: true}}}
	if err := ui.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if err := ui.Click("4 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	m.SessionID = other.ID
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("历史回复") {
		t.Fatal("session switch failed", ui.Texts())
	}
	rev := v.transcriptRev(other.ID).Peek()
	ui.Frame()
	if v.transcriptRev(other.ID).Peek() != rev || v.lists[other.ID].followAnim == nil {
		t.Fatal("previous session's disclosure still drives the new transcript")
	}
}
