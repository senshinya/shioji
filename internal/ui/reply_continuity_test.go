package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestReplyKeepsCursorAndFadesDuringHandoff(t *testing.T) {
	var normalInk int
	for _, event := range []string{"normal", "tool", "reconnect", "question"} {
		t.Run(event, func(t *testing.T) {
			v := liveCompletionModel()
			m := v.Model
			m.ConnectionEpoch = "first"
			d := m.Details["s"]
			d.Items[0].Order, d.Items[1].Order = 3, 4
			d.HistoryLoaded = true
			d.History = &domain.HistoryWindow{First: 3, Last: 4, Older: true}
			m.Details["s"] = d
			tt := n.NewTester(v.View, 1100, 700)
			defer tt.Close()
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			sync := func() { m.Details["s"] = d; m.Sequence++; v.Sync() }
			count := func() int { return strings.Count(strings.Join(tt.Texts(), ""), "正文") }
			for range 6 {
				d.Items = slices.Clone(d.Items)
				d.Items[1].Text += strings.Repeat("正文", 10)
				sync()
				for range 3 {
					tt.Frame()
				}
			}
			shown := count()
			if shown <= 0 || shown >= 60 {
				t.Fatalf("missing in-flight text, got %d", shown)
			}
			d.Items = slices.Clone(d.Items)
			switch event {
			case "tool":
				d.Items = append(d.Items, domain.Item{ID: "next", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test", Order: 5, Status: "running"})
			case "reconnect":
				m.Connected = false
				m.ConnectionPhase = app.ConnectionReconnecting
				m.ConnectionEpoch = ""
			case "question":
				d.Items[1].Text += "\n\n是否继续？"
				d.Items[1].Questions = []domain.Question{{ID: "q", Text: "是否继续？", Custom: true}}
				d.Items[1].Final = true
			}
			sync()
			for frame := range 60 {
				if event == "reconnect" && frame == 5 {
					m.Connected = true
					m.ConnectionPhase = app.ConnectionIdle
					m.ConnectionEpoch = "second"
					sync()
				}
				tt.Frame()
				next := count()
				if next < shown || next > shown+6 {
					t.Fatalf("frame %d text jumped %d -> %d", frame, shown, next)
				}
				shown = next
				if frame == 0 {
					// The trailing glyphs on the first line must still be fading in.
					im := tt.Image()
					ink := 0
					for y := 168; y < 186; y++ {
						for x := 900; x < 1040; x++ {
							ink += 255 - int(im.RGBAAt(x, y).R)
						}
					}
					if event == "normal" {
						normalInk = ink
					}
					if ink == 0 || normalInk > 0 && (ink < normalInk*9/10 || ink > normalInk*11/10) {
						t.Fatalf("first-line ink %d, uninterrupted %d", ink, normalInk)
					}
				}
			}
			if shown != 60 {
				t.Fatalf("unfinished reply, got %d", shown)
			}
		})
	}
}

func TestRecoveredConnectionCancelsDeferredRedraw(t *testing.T) {
	v := liveCompletionModel()
	m := v.Model
	tt := n.NewTester(v.View, 1100, 700)
	defer tt.Close()
	tt.Advance(time.Second)
	m.Connected = false
	m.ConnectionPhase = app.ConnectionReconnecting
	for range 10 {
		v.Sync()
		tt.Frame()
	}
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	v.Sync()
	tt.Frame()
	banner, rev := v.signals().bannerRev.Peek(), v.transcriptRev("s").Peek()
	tt.Advance(transientConnectionGrace + 100*time.Millisecond)
	if banner != v.signals().bannerRev.Peek() || rev != v.transcriptRev("s").Peek() {
		t.Fatal("recovered connection still woke transcript or banner")
	}
}

func TestRemoteSteerWithoutProseEntersOnce(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		v, tt, _ := toolFooterFixture(t, false, false, reduced)
		now := tt.Now()
		input := domain.Item{ID: "input:remote", Kind: "user", TurnID: "active", Text: "另一端追加消息", Status: "sent", SentAt: &now, Final: true}
		if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Item: &input}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		tt.Frame()
		motion := v.motionForInput(input.ID)
		if reduced {
			if motion != nil {
				t.Fatal("unexpected motion in reduced mode")
			}
			continue
		}
		if motion == nil || motion.phase != sentAnimating || !motion.queued || motion.source.W != 0 {
			t.Fatalf("missing remote insertion fade: %+v", motion)
		}
		started := motion.started
		tt.Advance(48 * time.Millisecond)
		v.Sync()
		tt.Frame()
		if v.motionForInput(input.ID) != motion || motion.started != started {
			t.Fatal("sync restarted insertion")
		}
		tt.Advance(time.Second)
		if v.motionForInput(input.ID) != nil || !tt.HasText(input.Text) {
			t.Fatal("insertion did not settle")
		}
	}
}

func TestReplyFooterStaysWithinBoundsWhenContentArrives(t *testing.T) {
	for _, scene := range []string{"question", "pinnedQuestion", "pinnedTruncation", "pinnedPart"} {
		t.Run(scene, func(t *testing.T) {
			v := liveCompletionModel()
			m := v.Model
			d := m.Details["s"]
			d.HistoryLoaded = true
			d.Items[0].Order, d.Items[1].Order = 1, 2
			pinned := strings.HasPrefix(scene, "pinned")
			if pinned {
				d.Items[0].Text = strings.Repeat("已有会话内容。\n", 27)
			}
			m.Details["s"] = d
			tt := n.NewTester(v.View, 1160, 736)
			defer tt.Close()
			tt.Advance(time.Second)
			sync := func() { m.Details["s"] = d; m.Sequence++; v.Sync() }
			for range 6 {
				d.Items = slices.Clone(d.Items)
				d.Items[1].Text += strings.Repeat("看", 16)
				sync()
				for range 4 {
					tt.Frame()
				}
			}
			if pinned {
				tt.Advance(time.Second)
			}
			footerY := func() float32 {
				r, ok := v.historyRowBounds["turn-footer:t"]
				if !ok {
					t.Fatal("missing turn footer")
				}
				return r.Y
			}
			before := footerY()
			d.Items = slices.Clone(d.Items)
			reply := &d.Items[1]
			reply.Final, reply.Status = true, "completed"
			switch scene {
			case "pinnedTruncation":
				reply.Truncated = true
			case "pinnedPart":
				reply.Parts = []domain.ContentPart{{Kind: "text", Text: "补充内容"}}
			default:
				reply.Text += "\n\n需要检查哪些设备？"
				reply.Questions = []domain.Question{{ID: "choice", Text: "需要检查哪些设备？", Options: []domain.Option{{Label: "当前设备"}, {Label: "所有设备"}}}}
			}
			sync()
			peak := before
			for range 52 {
				tt.Frame()
				peak = max(peak, footerY())
			}
			end := footerY()
			if pinned && (end < before-1 || end > before+1) || !pinned && end < before+100 || peak > end+1 {
				t.Fatalf("footer Y before %.2f, peak %.2f, settled %.2f", before, peak, end)
			}
		})
	}
}
