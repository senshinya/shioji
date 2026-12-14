package ui

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// A latest-window receipt must not repeat the entry scroll after the reader
// has already taken control of the cached transcript.
func TestSessionEntryHydrationPreservesImmediateReaderScroll(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, distance := range []float32{12, 120} {
			t.Run(fmt.Sprintf("dark=%t/scroll=%g", dark, distance), func(t *testing.T) {
				v, ui := progressFollowFixture()
				m := v.Model
				m.WorkerMinor = 37
				v.Controller = app.NewController("")
				d := m.Details["s"]
				d.Session.Status = domain.ExecutionCompleted
				d.Turns[0].Status = domain.ExecutionCompleted
				for i := range d.Items {
					d.Items[i].Order = int64(i + 1)
				}
				d.History = &domain.HistoryWindow{First: 1, Last: 36}
				m.Details["s"] = d
				m.Snapshot.Sessions[0] = d.Session
				v.home()
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
				ui.SetDark(dark)
				read := m.BeginHistoryRead("s")
				v.navigateSession("s", "w")
				v.Sync()
				ui.Frame()
				if !v.lists["s"].AtEnd() {
					t.Fatal("entry did not initially show the latest content")
				}
				ui.Scroll(n.Point{X: 800, Y: 350}, 0, -distance)
				ui.Frame()
				before, ok := ui.Find("进度 30")
				if !ok || v.lists["s"].FollowingEnd() {
					t.Fatal("immediate reader scroll did not leave bottom following")
				}
				capture := func(frame int) {
					if dir := os.Getenv("SHIOJI_ENTRY_SCROLL_CAPTURE"); dir != "" {
						t.Setenv("SHIOJI_SKILL_SNAPSHOTS", fmt.Sprintf("%s/%t-%g", dir, dark, distance))
						saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
					}
				}
				for frame := 0; frame < 60; frame++ {
					if frame == 10 {
						if err := m.MergeHistoryPage(d, read, true, domain.HistoryQuery{SessionID: "s"}); err != nil {
							t.Fatal(err)
						}
						read.Pending = false
						m.FoldToolHistory["s"] = true
						m.HistoryOpenings["s"] = true
						v.Sync()
					}
					ui.Frame()
					ui.Advance(time.Second / 30)
					capture(frame)
				}
				after, ok := ui.Find("进度 30")
				if !ok || math.Abs(float64(after.Y-before.Y)) > 1 || v.lists["s"].FollowingEnd() {
					t.Fatalf("hydration pulled the reader back to latest: before=%v after=%v following=%t", before, after, v.lists["s"].FollowingEnd())
				}
			})
		}
	}
}

func TestSessionEntryHydrationRebasesFollowBeforeNextLayout(t *testing.T) {
	for _, sameFrame := range []bool{false, true} {
		t.Run(fmt.Sprintf("secondSync=%t", sameFrame), func(t *testing.T) {
			v, ui := progressFollowFixture()
			m := v.Model
			m.WorkerMinor = 37
			v.Controller = app.NewController("")
			page := m.Details["s"]
			for i := range page.Items {
				page.Items[i].Order = int64(i + 1)
			}
			page.History = &domain.HistoryWindow{First: 1, Last: 36}
			cached := page
			// The last row is unchanged, but one earlier row is missing.
			cached.Items = append(page.Items[:34:34], page.Items[35])
			v.home()
			ui.Frame()
			m.Details["s"] = cached
			read := m.BeginHistoryRead("s")
			v.navigateSession("s", "w")
			v.Sync()
			ui.Advance(time.Second)
			before, ok := ui.Find("进度 35")
			if !ok || !v.lists["s"].FollowingEnd() {
				t.Fatal("cached transcript not at latest")
			}
			if err := m.MergeHistoryPage(page, read, true, domain.HistoryQuery{SessionID: "s"}); err != nil {
				t.Fatal(err)
			}
			m.FoldToolHistory["s"], m.HistoryOpenings["s"] = true, true
			v.Sync()
			if sameFrame {
				// Another worker update can run after projection and before layout.
				v.Sync()
			}
			ui.Frame()
			after, ok := ui.Find("进度 35")
			_, gap := v.lists["s"].ScrollEdges()
			if !ok || !ui.HasText("进度 34") || math.Abs(float64(after.Y-before.Y)) > 1 || gap > 1 {
				t.Fatalf("history moved latest row: before=%v after=%v gap=%g", before, after, gap)
			}

			// The very next live update must still glide from the hydrated end.
			page.Items = append(page.Items, domain.Item{ID: "live", Kind: "activity", TurnID: "turn", Name: "新增进度", Order: 37, Final: true})
			page.History.Last = 37
			m.Details["s"] = page
			v.Sync()
			ui.Render()
			first, ok := ui.Find("进度 35")
			ui.Advance(time.Second)
			end, visible := ui.Find("进度 35")
			if !ok || !visible || math.Abs(float64(first.Y-after.Y)) > 1 || end.Y >= first.Y-10 || !v.lists["s"].AtEnd() {
				t.Fatalf("first live update lost smooth following: after=%v first=%v end=%v", after, first, end)
			}
		})
	}
}

func TestSessionEntryHydrationKeepsLatestWithoutReaderInterruption(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			v, ui := progressFollowFixture()
			m := v.Model
			m.WorkerMinor = 37
			v.Controller = app.NewController("")
			d := m.Details["s"]
			for i := range d.Items {
				d.Items[i].Order = int64(i + 1)
			}
			d.History = &domain.HistoryWindow{First: 1, Last: 36}
			v.home()
			v.Sync()
			ui.Frame()
			if cached {
				m.Details["s"] = d
			} else {
				empty := d
				empty.Items = nil
				empty.History = &domain.HistoryWindow{Invalidated: true}
				m.Details["s"] = empty
			}
			read := m.BeginHistoryRead("s")
			v.navigateSession("s", "w")
			v.Sync()
			ui.Frame()
			ui.Advance(300 * time.Millisecond)
			if err := m.MergeHistoryPage(d, read, true, domain.HistoryQuery{SessionID: "s"}); err != nil {
				t.Fatal(err)
			}
			read.Pending = false
			m.FoldToolHistory["s"] = true
			m.HistoryOpenings["s"] = true
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			if !v.lists["s"].AtEnd() || !v.lists["s"].FollowingEnd() || !ui.HasText("进度 35") {
				t.Fatal("uninterrupted entry did not remain at the latest hydrated content")
			}
		})
	}
}
