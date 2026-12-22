//go:build ios || android

package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileProcessResumeClearance(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		for _, answer := range []bool{false, true} {
			if !answer && mode == app.ProcessFold {
				continue // the open process has its own status row
			}
			name := string(mode)
			if answer {
				name += "/answer"
			}
			t.Run(name, func(t *testing.T) {
				a, sid, _ := newMobileIndicatorTestApp(true)
				m := a.model
				m.Preferences.ProcessMode = mode
				m.ConnectionEpoch = "one"
				d := m.Details[sid]
				d.Items[0].Text = strings.Repeat("历史问题。\n", 26)
				d.Items = append(d.Items, domain.Item{ID: "note", TurnID: "t1", Kind: "assistant", Order: 2, Phase: "commentary", Text: "检查中。", Final: true})
				marker := "展开过程"
				if answer {
					marker = "这是已经收到的回复。"
					d.Items = append(d.Items, domain.Item{ID: "body", TurnID: "t1", Kind: "assistant", Order: 3, Phase: "final_answer", Status: "running", Text: marker})
				}
				d.History.Last = int64(len(d.Items))
				m.Details[sid] = d
				editor := &mobileDraftEditor{model: m, target: mobileDraftTarget{key: m.DraftKey(), workspace: "w1", session: sid}}
				editor.Sync(m, editor.target.key, nil)
				tt := ui.NewTester(func() {
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
						a.conversationBody(nil, a.session(), m.Details[sid], nil, editor, false, firstSubmissionView{})
					})
				}, 390, 540)
				defer tt.Close()
				tt.Advance(time.Second)
				list := a.history[sid]
				check := func() {
					t.Helper()
					r, ok := tt.Find(marker)
					gap := editor.sendScroll.composerBounds.Y - r.Y - r.H
					if !ok || !list.FollowingEnd() || gap < 13 || gap > 15 {
						t.Fatalf("%v: missing tail or unexpected gap %.1f above composer: %v", m.ConnectionPhase, gap, tt.Texts())
					}
				}
				check()
				a.replyActivation++
				for _, phase := range []app.ConnectionPhase{app.ConnectionReconnecting, app.ConnectionSyncing, app.ConnectionIdle} {
					m.ConnectionPhase = phase
					m.Connected = phase != app.ConnectionReconnecting
					m.ConnectionEpoch = ""
					if phase == app.ConnectionIdle {
						m.ConnectionEpoch = "two"
					}
					a.Sync()
					for range 20 {
						tt.Frame()
						check()
					}
				}
			})
		}
	}
}

func TestMobileFocusStreamsFinalAnswer(t *testing.T) {
	for _, scenario := range []string{"reopen", "pending", "fresh", "empty", "final"} {
		t.Run(scenario, func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			m := a.model
			m.Preferences.ProcessMode = app.ProcessFocus
			d := m.Details[sid]
			d.Items[0].Text = strings.Repeat("历史问题。\n", 32)
			d.Items = append(d.Items, domain.Item{ID: "note", TurnID: "t1", Kind: "assistant", Order: 2, Phase: "commentary", Text: "检查中。", Final: true})
			body := domain.Item{ID: "body", TurnID: "t1", Kind: "assistant", Order: 3, Phase: "final_answer", Status: "running", Text: "这是已经收到的回复。"}
			switch scenario {
			case "reopen", "pending":
				d.Items = append(d.Items, body)
				if scenario == "reopen" {
					m.FoldToolHistory[sid] = true
				} else {
					m.BeginHistoryRead(sid)
				}
			case "empty":
				empty := body
				empty.Text = ""
				d.Items = append(d.Items, empty)
			}
			d.History.Last = int64(len(d.Items))
			m.Details[sid] = d
			width := float32(390)
			if os.Getenv("SHIOJI_TEST_PAD") != "" {
				width = 820
			}
			tt := ui.NewTester(func() {
				a.renderTranscript(nil, a.session(), m.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			}, width, 540)
			defer tt.Close()
			tt.Advance(time.Second)
			if (scenario == "reopen" || scenario == "pending") && !tt.HasText(body.Text) {
				t.Fatal("missing restored prefix")
			}
			delete(m.HistoryReads, sid)
			a.Sync()
			tt.Advance(time.Second)
			list := a.history[sid]
			prev, _ := list.ScrollEdges()
			if prev <= 0 {
				t.Fatal("transcript must overflow")
			}
			chunks := 6
			if scenario == "final" {
				chunks = 1
				body.Final = true
				body.Status = "completed"
			}
			shown := 0
			for frame := range 96 {
				if frame%6 == 0 && frame/6 < chunks {
					body.Text += "\n\n" + strings.Repeat("正文", 12)
					d.Items = append(slices.Clone(d.Items[:2]), body)
					d.History.Last = 3
					m.Sequence++
					m.Details[sid] = d
					a.Sync()
				}
				tt.Frame()
				cur, gap := list.ScrollEdges()
				next := strings.Count(strings.Join(tt.Texts(), ""), "正文")
				if next < shown || next > shown+6 || cur < prev-.5 || cur > prev+15 || gap > 1 || !list.FollowingEnd() {
					t.Fatalf("frame %d: shown %d -> %d, scroll %.1f -> %.1f, remaining %.1f", frame, shown, next, prev, cur, gap)
				}
				shown, prev = next, cur
			}
			if shown != chunks*12 {
				t.Fatalf("incomplete answer: %d", shown)
			}
		})
	}
}
