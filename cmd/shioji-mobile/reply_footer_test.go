//go:build ios || android

package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestFullTranscriptCompletion(t *testing.T) {
	for _, tc := range []struct {
		width, scale float32
		reduce       bool
	}{{350, 1, false}, {834, 1, false}, {350, 1.5, false}, {350, 1, true}} {
		t.Run(fmt.Sprintf("width=%g/text=%g/reduce=%v", tc.width, tc.scale, tc.reduce), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			m := a.model
			d := m.Details[sid]
			d.Items = append(d.Items, domain.Item{ID: "body", Kind: "assistant", TurnID: "t1", Order: 2, Text: strings.Repeat("已核对列表、正文和底部操作。\n\n", 32) + "最后一行。", Status: "running"})
			d.History.Last = 2
			m.Details[sid] = d
			editor := &mobileDraftEditor{model: m, target: mobileDraftTarget{key: m.DraftKey(), workspace: "w1", session: sid}}
			editor.Sync(m, editor.target.key, nil)
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
					a.conversationBody(nil, a.session(), m.Details[sid], nil, editor, false, firstSubmissionView{})
				})
			}, tc.width, 640)
			defer tt.Close()
			tt.SetPreferences(ui.Preferences{TextScale: tc.scale, ReduceMotion: tc.reduce})
			tt.SetScale(2)
			tt.Advance(2 * time.Second)
			list := a.history[sid]
			if before, _ := list.ScrollEdges(); before <= 0 || !list.FollowingEnd() {
				t.Fatal("expected a full transcript")
			}
			find := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r
			}
			live, body := find("正在回复"), find("最后一行。")
			if gap := live.Y - body.Y - body.H; math.Abs(float64(gap-transcriptItemGap)) > 1 {
				t.Fatalf("gap from prose to indicator = %.1f, want %d", gap, transcriptItemGap)
			}
			// Leave just the original footer padding, list inset and dock gap.
			if gap := editor.sendScroll.composerBounds.Y - live.Y - live.H; math.Abs(float64(gap-14)) > 1 {
				t.Fatalf("gap from indicator to composer = %.1f, want 14", gap)
			}
			dots := func() int {
				return len(detectMobileGreenDots2D(tt.Image(), live.X-22, live.X, live.Y, live.Y+live.H, 2))
			}
			if dots() != 1 {
				t.Fatal("missing live indicator")
			}
			now := tt.Now()
			ms := int64(5000)
			d.Items = slices.Clone(d.Items)
			d.Turns = slices.Clone(d.Turns)
			d.Items[1].Final = true
			d.Items[1].Status = "completed"
			d.Turns[0].Status = domain.ExecutionCompleted
			d.Turns[0].DurationMS = &ms
			d.Turns[0].CompletedAt = &now
			d.Session.Status = domain.ExecutionCompleted
			d.Sequence++
			m.Snapshot.Sessions[0] = d.Session
			m.Details[sid] = d
			a.Sync()
			for f := range 20 {
				tt.Frame()
				r, last := find("已完成"), find("最后一行。")
				if math.Abs(float64(live.X-r.X)) > 1 || math.Abs(float64(live.Y-r.Y)) > 1 ||
					math.Abs(float64(live.H-r.H)) > 1 || math.Abs(float64(last.Y-body.Y)) > 1 {
					t.Fatalf("frame %d: caption %+v -> %+v, last line %.1f -> %.1f", f, live, r, body.Y, last.Y)
				}
				if f == 0 && !tc.reduce && dots() != 1 {
					t.Fatal("outgoing status disappeared on the first frame")
				}
				if (tc.reduce || f == 19) && dots() != 0 {
					t.Fatalf("frame %d: live dot after completion", f)
				}
			}
			for _, label := range []string{"复制回复", "从这里分叉", "更多回执操作"} {
				r := find(label)
				if r.W < tapSize || r.H < tapSize || r.Y+r.H > editor.sendScroll.composerBounds.Y+1 {
					t.Fatalf("%s target %+v, composer %+v", label, r, editor.sendScroll.composerBounds)
				}
			}
			if !list.AtEnd() {
				t.Fatal("completion lost bottom pin")
			}
		})
	}
}
