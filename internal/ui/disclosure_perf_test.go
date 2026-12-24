package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestDisclosureReusesListIndexAndSkipsUnrelatedSessions(t *testing.T) {
	v := largeToolDisclosureModel(2000)
	ui := n.NewTester(v.View, 1440, 900)
	defer ui.Close()
	ui.Advance(time.Second)
	// A local toggle must not re-hash a second conversation.
	m := v.Model
	m.Details["background"] = domain.SessionDetail{Session: domain.Session{ID: "background"}, Items: []domain.Item{{ID: "queued", Kind: "assistant", Text: "pending"}}}
	rev := v.transcriptRev("background")
	before := rev.Peek()
	if err := ui.Click("2000 次工具调用"); err != nil {
		t.Fatal(err)
	}
	if rev.Peek() != before {
		t.Fatal("local disclosure synchronized an unrelated transcript")
	}
	p := v.transcriptCache
	if p == nil || len(p.listItems) < 2000 {
		t.Fatal("expanded list index missing")
	}
	first := &p.listItems[0]
	ui.Advance(time.Second)
	if err := ui.Click("2000 次工具调用"); err != nil {
		t.Fatal(err)
	}
	if v.transcriptCache != p || &p.listItems[0] != first {
		t.Fatal("closing rebuilt the list index")
	}
	ui.Advance(time.Second)
	if len(v.transcriptCache.listItems) > 10 {
		t.Fatal("closed group retained expanded list index")
	}
}

func TestDisclosureSnapshotsObserveCardEdits(t *testing.T) {
	item := domain.Item{ID: "step", Kind: "tool"}
	empty := makeTranscriptItemSnap(item)
	item.PlanProposal = &domain.PlanProposal{Title: "draft", Steps: []string{"build"}}
	if transcriptItemMatches(item, &empty) {
		t.Fatal("missed inserted plan")
	}
	snap := makeTranscriptItemSnap(item)
	if !transcriptItemMatches(item, &snap) {
		t.Fatal("identical plan missed")
	}
	item.PlanProposal.Steps[0] = "test"
	if transcriptItemMatches(item, &snap) {
		t.Fatal("missed changed plan")
	}
	item.PlanProposal = nil
	if transcriptItemMatches(item, &snap) {
		t.Fatal("missed removed plan")
	}
}

func completedFocusFixture(count int) (*View, *n.Tester) {
	v, ui := processFixture(app.ProcessFocus, count)
	d := v.Model.Details["s"]
	d.Turns[0].Status = domain.ExecutionCompleted
	d.Session.Status = domain.ExecutionCompleted
	v.Model.Details["s"] = d
	addProcessAnswer(v, ui)
	return v, ui
}

// Measure the slowest UI step in each disclosure, including pointer dispatch
// and the first frame. A cycle average can hide a stall near the end.
func BenchmarkDisclosureFrames(b *testing.B) {
	for _, kind := range []string{"completed", "running", "tools"} {
		for _, count := range []int{100, 2000, 10000} {
			b.Run(fmt.Sprintf("%s/%d", kind, count), func(b *testing.B) {
				var v *View
				var ui *n.Tester
				open, closeLabel := "展开过程", "收起过程"
				switch kind {
				case "completed":
					v, ui = completedFocusFixture(count)
				case "running":
					v, ui = processFixture(app.ProcessFocus, count)
				case "tools":
					v = largeToolDisclosureModel(count)
					ui = n.NewTester(v.View, 1440, 900)
					open = fmt.Sprintf("%d 次工具调用", count)
					closeLabel = open
				}
				defer ui.Close()
				ui.Advance(time.Second)
				peaks := [2][]time.Duration{make([]time.Duration, b.N), make([]time.Duration, b.N)}
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					for j, label := range []string{open, closeLabel} {
						if _, ok := ui.Find(label); !ok {
							b.StopTimer()
							v.lists["s"].ScrollTo(0, s.Start)
							ui.Advance(time.Second)
							b.StartTimer()
						}
						start := time.Now()
						if err := ui.Click(label); err != nil {
							b.Fatal(err)
						}
						peak := time.Since(start)
						for range 18 {
							start = time.Now()
							ui.Frame()
							peak = max(peak, time.Since(start))
						}
						peaks[j][i] = peak
					}
				}
				b.StopTimer()
				for j, name := range []string{"open", "close"} {
					slices.Sort(peaks[j])
					b.ReportMetric(float64(peaks[j][(b.N*95-1)/100])/float64(time.Millisecond), "ms/"+name+"-peak-p95")
				}
			})
		}
	}
}

func TestFocusCompletedProcessDoesNotReplayChildArrivals(t *testing.T) {
	v, ui := completedFocusFixture(2000)
	defer ui.Close()
	ui.Advance(time.Second)
	if err := ui.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	for frame := 0; frame < 16; frame++ {
		if got := len(v.toolArrivals.motions); got != 0 {
			t.Fatalf("frame %d: completed process restarted %d child animations", frame, got)
		}
		if got := len(v.historyRowBounds); got > 100 {
			t.Fatalf("frame %d mounted %d rows", frame, got)
		}
		ui.Frame()
	}
	if v.lists["s"].process.Animating() {
		t.Fatal("process motion did not settle")
	}
}

func TestRemovedGroupRetiresDisclosureDuringHistoryUpdate(t *testing.T) {
	v := largeToolDisclosureModel(40)
	ui := n.NewTester(v.View, 1440, 900)
	defer ui.Close()
	ui.Advance(time.Second)
	if err := ui.Click("40 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	if len(v.toolMotions) != 1 {
		t.Fatal("missing tool motion")
	}
	// A refreshed page or a disappearing process can remove the group
	// before the last frame. Its ticker must not keep running offscreen.
	d := v.Model.Details["s"]
	d.Items = d.Items[len(d.Items)-1:]
	v.Model.Details["s"] = d
	v.Sync()
	ui.Advance(time.Second)
	rev := v.transcriptRev("s").Peek()
	ui.Frame()
	if len(v.toolMotions) != 0 || v.transcriptRev("s").Peek() != rev {
		t.Fatal("unmounted group still drives transcript frames", len(v.toolMotions))
	}
}
