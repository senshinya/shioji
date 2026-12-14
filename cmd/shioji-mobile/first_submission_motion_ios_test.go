package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestFirstMessageRemountKeepsBubbleOnOneFlight(t *testing.T) {
	for _, at := range []time.Duration{200 * time.Millisecond, 2 * time.Second} {
		t.Run(at.String(), func(t *testing.T) {
			var send mobileSendScroll
			send.begin("first", "epoch", ui.Rect{X: 20, Y: 600, W: 280, H: 44}, false, false)
			send.workspace = "work"
			var mount *ui.Signal[int]
			var bubble ui.Element
			tester := ui.NewTester(func() {
				mount = ui.NewSignal(0)
				ui.Dynamic(func() {
					stage := mount.Get()
					send.advance(ui.Element{})
					bubble = ui.Column().Key(stage).Style(style.Width(120), style.Height(40), style.Background(style.Hex("#aaaaaa")))
					if send.bubbleActive("input:first") {
						send.bubble(bubble, "input:first")
					}
				})
			}, 390, 720)
			tester.Frame()
			tester.Advance(at)
			before := bubble.Bounds().Y
			if at < mobileSendScrollAnimation.Duration && (before <= 0 || before >= send.source.Y) {
				t.Fatalf("expected a moving bubble, got y=%.1f", before)
			}
			mount.Set(1)
			tester.Frame()
			if y := bubble.Bounds().Y; y > before+1 {
				t.Fatalf("receipt replayed the bubble from %.1f to %.1f", before, y)
			}
			tester.Advance(300 * time.Millisecond)
			if y := bubble.Bounds().Y; y > 1 {
				t.Fatalf("bubble missed the original landing time, y=%.1f", y)
			}
		})
	}
}

func TestDarkIndicatorSweepNeverDimsBelowRest(t *testing.T) {
	var minRed uint8 = 255
	tester := ui.NewTester(func() {
		row := ui.Row().Style(style.Width(120), style.Height(22))
		sweep := newMobileToolSweep(row, ui.Current().Now())
		row.Draw(func(p *ui.Painter, r ui.Rect) {
			if !p.Theme().Dark {
				return
			}
			for gain := 1; gain <= 10; gain++ {
				sweep.strength = float32(gain) / 10
				for x := 0; x < 120; x++ {
					color := sweep.color(p, ui.Rect{X: float32(x), W: 1}, mobilePalette.secondary)
					minRed = min(minRed, p.Theme().Resolve(color).R)
				}
			}
		})
	}, 120, 22)
	tester.SetDark(true)
	tester.Advance(2200 * time.Millisecond)
	if minRed < darkColors.secondary.R || minRed == 255 {
		t.Fatalf("dark sweep flashed below resting brightness: min red %d, rest %d", minRed, darkColors.secondary.R)
	}
}

func TestFirstSubmissionKeepsSweepThroughPromotion(t *testing.T) {
	const op = "first"
	d := makeFilledAuditDetail("accepted", 1, true)
	d.Items = d.Items[:1]
	d.Items[0].ID = "input:" + op
	a, _ := newAuditMobileApp("accepted", d)
	send := &mobileSendScroll{operation: op, workspace: "work", source: ui.Rect{X: 20, Y: 610, W: 250, H: 40}}
	var step *ui.Signal[int]
	tester := ui.NewTester(func() {
		step = ui.NewSignal(0)
		ui.Dynamic(func() {
			stage := step.Get()
			s := d.Session
			initial := firstSubmissionView{key: op}
			detail := d
			if stage < 2 {
				if stage == 0 {
					s = domain.Session{}
				}
				s.Status = domain.ExecutionStarting
				initial.motion = send
				initial.caption = "正在发送"
				if stage == 1 {
					initial.caption = "正在准备会话"
				}
				detail = domain.SessionDetail{Session: s, HistoryLoaded: true, Items: []domain.Item{{ID: "input:" + op, Kind: "user", Text: "第一条消息"}}}
			}
			ui.Column().Key(stage).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				a.renderTranscript(nil, s, detail, true, nil, nil, nil, ui.Element{}, initial)
			})
		})
	}, 390, 720)
	tester.Frame()
	phase := a.toolTimeline(domain.Session{}).liveSweepStart
	if phase.IsZero() {
		t.Fatal("missing first sweep")
	}
	tester.Advance(time.Second)
	if !send.settled(tester.Now()) {
		t.Errorf("first flight did not settle: progress %.2f, settledAt %v", send.progress, send.settledAt)
	}
	for stage := 1; stage <= 2; stage++ {
		step.Set(stage)
		tester.Frame()
		if got := a.toolTimeline(d.Session).liveSweepStart; !got.Equal(phase) {
			t.Errorf("stage %d restarted sweep by %s", stage, got.Sub(phase))
		}
		if stage == 2 {
			clock := "本轮计时，开始于 " + d.Turns[0].StartedAt.Local().Format("15:04:05")
			if !tester.HasText("正在准备会话") {
				t.Fatalf("missing outgoing preparation caption: %v", tester.Texts())
			}
			tester.Frame()
			before, ok := tester.Find(clock)
			tester.Advance(250 * time.Millisecond)
			mid, _ := tester.Find(clock)
			tester.Advance(250 * time.Millisecond)
			after, _ := tester.Find(clock)
			if !ok || !(before.X > mid.X && mid.X > after.X) || !tester.HasText("进行中") {
				t.Fatalf("preparation snapped into running: %v -> %v -> %v, %v", before, mid, after, tester.Texts())
			}
		} else {
			tester.Advance(250 * time.Millisecond)
		}
	}
}

func TestFirstMessageFadesActionsWithoutRebuildingRow(t *testing.T) {
	const op = "first"
	d := domain.SessionDetail{
		Session: domain.Session{Status: domain.ExecutionStarting}, HistoryLoaded: true,
		Items: []domain.Item{{ID: "input:" + op, Kind: "user", Text: "第一条消息"}},
	}
	a, _ := newAuditMobileApp("", d)
	send := &mobileSendScroll{operation: op, workspace: "work", source: ui.Rect{X: 20, Y: 610, W: 250, H: 40}}
	tester := ui.NewTester(func() {
		a.renderTranscript(nil, d.Session, d, true, nil, nil, nil, ui.Element{},
			firstSubmissionView{key: op, caption: "正在发送", motion: send})
	}, 390, 720)
	tester.Advance(320 * time.Millisecond)
	before := tester.Stats().Made
	if _, ok := tester.AccessNamed("复制消息"); ok {
		t.Fatal("message actions exposed before fade")
	}
	tester.Advance(64 * time.Millisecond)
	if opacity := send.actionsOpacity(d.Items[0].ID); opacity <= 0 || opacity >= 1 {
		t.Fatalf("expected partial action fade, got %v", opacity)
	}
	if made := tester.Stats().Made - before; made != 0 {
		t.Fatalf("footer fade rebuilt %d nodes", made)
	}
	tester.Advance(150 * time.Millisecond)
	if _, ok := tester.AccessNamed("复制消息"); !ok {
		t.Fatal("message actions missing after landing")
	}
}

func TestSteerGrowsRowWithoutRefreshingTranscriptEachFrame(t *testing.T) {
	const sid, op = "active", "steer"
	d := makeFilledAuditDetail(sid, 4, true)
	d.Items = d.Items[:len(d.Items)-1] // No prose handoff, grow the row above the live footer.
	a, editor := newAuditMobileApp(sid, d)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.renderTranscript(nil, d.Session, d, true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			a.drawComposer(nil, d.Session, editor, false, false)
		})
	}, 390, 720)
	tester.Advance(500 * time.Millisecond)
	send := &editor.sendScroll
	send.begin(op, a.model.ConversationGeneration(), ui.Rect{X: 24, Y: 620, W: 300, H: 44}, true, false)
	d.History.Last++
	d.Items = append(d.Items, domain.Item{ID: "input:" + op, TurnID: "turn-4", Order: d.History.Last,
		Kind: "user", Text: "插入当前执行轮的消息", Status: "sent", Final: true})
	a.model.Details[sid] = d
	a.Sync()
	tester.Frame()
	rev := send.tick.Peek()
	for i := 0; i < 25; i++ {
		before := send.progress
		tester.Frame()
		reveals := a.history[sid].Reveals()
		if len(reveals) != 1 || !reveals[0].LayoutOnly || reveals[0].Progress != send.progress || send.progress <= before {
			t.Fatalf("frame %d: row reveal %+v out of sync with flight %.3f", i, reveals, send.progress)
		}
		if send.tick.Peek() != rev {
			t.Fatalf("frame %d invalidated transcript during flight", i)
		}
	}
	tester.Advance(200 * time.Millisecond)
	if send.operation != "" || len(a.history[sid].Reveals()) != 0 {
		t.Fatal("steer did not release its row after landing")
	}
}
