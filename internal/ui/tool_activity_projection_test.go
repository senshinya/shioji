package ui

import (
	"fmt"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestFoldedToolKeepsProgressWhenEmptyStreamEnds(t *testing.T) {
	for _, kind := range []string{"assistant", "reasoning"} {
		t.Run(kind, func(t *testing.T) {
			v := toolTailFixture(1)
			m := v.Model
			m.Preferences.CollapseLatestTools = true
			d := m.Details["s"]
			d.Items = []domain.Item{
				{ID: "prose", TurnID: "t", Kind: "assistant", Text: "检查中", Final: true, ActivityOrder: 1},
				{ID: "late", TurnID: "t", Kind: "tool", Name: "检查", Status: "completed", Final: true},
				{ID: "stream", TurnID: "t", Kind: kind, ActivityOrder: 2},
			}
			m.Details["s"] = d
			ui := n.NewTester(v.View, 1200, 820)
			defer ui.Close()
			ui.Advance(time.Second)
			group := v.runningGroup
			if group == "" {
				t.Fatal("empty stream did not delegate progress to the tool group")
			}
			stream := d.Items[2]
			stream.Final = true
			if err := m.ApplyEvent(domain.Event{Type: "item.upsert", SessionID: "s", Sequence: m.Sequence + 1, Item: &stream}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			for frame := 0; frame < 30; frame++ {
				ui.Frame()
				title, found := ui.Find("1 次工具调用")
				status, live := ui.Find("进行中状态")
				if v.runningGroup != group || !found || !live || title.Y != status.Y {
					t.Fatalf("frame %d: group=%q title=%v status=%v", frame, v.runningGroup, title, status)
				}
			}
		})
	}
}

func TestToolProgressSurvivesEarlierReportMerge(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			v := toolTailFixture(64)
			m := v.Model
			m.Preferences.CollapseLatestTools = true
			d := m.Details["s"]
			start := time.Now().Add(-4 * time.Minute)
			d.Turns[0].StartedAt = &start
			d.Items[0] = domain.Item{ID: "resume", TurnID: "t", Kind: "activity", Presentation: domain.WorkContinuationPresentation, Final: true}
			for i := range d.Items {
				d.Items[i].Order = int64(i + 2)
				d.Items[i].ActivityOrder = int64(i + 2)
				d.Items[i].Final = true
			}
			d.Items[64].Status = "completed"
			d.History = &domain.HistoryWindow{First: 2, Last: 66, Older: true}
			m.Details["s"] = d
			ui := n.NewTester(v.View, 1240, 820)
			ui.SetDark(dark)
			ui.Advance(time.Second)

			check := func() {
				t.Helper()
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
				count, ok := ui.Find("64 次工具调用")
				phase, thinking := ui.Find("正在思考")
				clock, timed := ui.Find("运行时长")
				if !ok || !thinking || !timed || phase.Y != count.Y || clock.Y != count.Y || !activityGreenIn(ui, count) {
					t.Fatalf("expected a single folded progress line, count=%v phase=%v clock=%v group=%q", count, phase, clock, v.runningGroup)
				}
			}

			// The live event arrives while the page with the report is in flight.
			read := m.BeginHistoryRead("s")
			thinking := domain.Item{ID: "thinking", TurnID: "t", Kind: "activity", Presentation: "reasoning", Order: 67, ActivityOrder: 67}
			if err := m.ApplyEvent(domain.Event{Type: "item.upsert", SessionID: "s", Sequence: m.Sequence + 1, Item: &thinking}); err != nil {
				t.Fatal(err)
			}
			check()
			report := &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{
				{ChildSessionID: "child", Title: "检查", State: domain.DelegatedStateCompleted},
			}}
			page := domain.SessionDetail{
				Session: d.Session,
				History: &domain.HistoryWindow{First: 1, Last: 1, Newer: true},
				Items:   []domain.Item{{ID: "report", Kind: "delegation_batch_report", Order: 1, Final: true, DelegationReport: report}},
			}
			if err := m.MergeHistoryPage(page, read, false, domain.HistoryQuery{Before: 2}); err != nil {
				t.Fatal(err)
			}
			check()
			saveNativeSkillImage(t, ui, fmt.Sprintf("tool-progress-after-merge-dark-%v.png", dark))
			m.ConnectionEpoch = "reconnected"
			m.FoldToolHistory["s"] = true
			check()

			// A late tool result after visible prose must not inherit the
			// newer activity just because one earlier row was absorbed.
			d = m.Details["s"]
			d.Items = append(d.Items,
				domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "检查完毕", Order: 68, ActivityOrder: 68},
				domain.Item{ID: "late", TurnID: "t", Kind: "tool", Name: "迟到的结果", Order: 69, ActivityOrder: 10, Final: true})
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			if v.runningGroup != "" || !ui.HasText("正在回复") {
				t.Fatalf("late tool claimed the reply status, group=%q", v.runningGroup)
			}
		})
	}
}

func TestThinkingAfterHiddenReceiptUsesVisibleToolTail(t *testing.T) {
	for _, tc := range []struct {
		name      string
		receipt   domain.Item
		toolTurn  string
		wantGroup bool
	}{
		{"unscoped", domain.Item{ID: "receipt", Kind: "request_result", Final: true}, "t", true},
		{"late", domain.Item{ID: "request-result:child", TurnID: "older", Kind: "request_result", Presentation: "approval", WorkID: "child", Final: true}, "t", true},
		{"prior-turn", domain.Item{ID: "receipt", Kind: "request_result", Final: true}, "older", false},
		{"visible", domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "继续核对", Final: true}, "t", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := toolTailFixture(1)
			m := v.Model
			m.Preferences.CollapseLatestTools = true
			d := m.Details["s"]
			d.Items = []domain.Item{
				{ID: "call", Kind: "tool", TurnID: tc.toolTurn, Name: "检查", Status: "completed", Final: true, ActivityOrder: 1},
				tc.receipt,
				{ID: "thinking", TurnID: "t", Kind: "activity", Presentation: "reasoning", ActivityOrder: 3},
			}
			m.Details["s"] = d
			ui := n.NewTester(v.View, 1240, 820)
			ui.Advance(time.Second)
			count, ok := ui.Find("1 次工具调用")
			phase, thinking := ui.Find("正在思考")
			if !ok || !thinking || (count.Y == phase.Y) != tc.wantGroup {
				t.Fatalf("expected grouped=%v, count=%v phase=%v", tc.wantGroup, count, phase)
			}
			if !tc.wantGroup {
				return
			}
			for _, open := range []bool{true, false} {
				if err := ui.Click("1 次工具调用"); err != nil {
					t.Fatal(err)
				}
				for frame := 0; frame < 30; frame++ {
					ui.Advance(time.Second / 60)
					dots := detectRenderedGreenDots(ui.Image(), count.X-4, count.X+count.W, count.Y-4, count.Y+140, 1)
					if len(dots) != 1 {
						t.Fatalf("open=%v frame=%d: expected one live dot, got %v", open, frame, dots)
					}
				}
				clock, ok := ui.Find("运行时长")
				if !ok || (clock.Y > count.Y) != open {
					t.Fatalf("open=%v: count=%v clock=%v", open, count, clock)
				}
			}
		})
	}
}

func TestFoldedToolKeepsIndicatorAcrossBackgroundHandoff(t *testing.T) {
	v := toolTailFixture(2)
	m := v.Model
	m.Preferences.CollapseLatestTools = true
	d := m.Details["s"]
	for i := range d.Items {
		d.Items[i].Order = int64(i + 1)
		d.Items[i].ActivityOrder = int64(i + 1)
	}
	m.Details["s"] = d
	ui := n.NewTester(v.View, 1240, 820)
	defer ui.Close()
	ui.Advance(time.Second)
	check := func(phase string) {
		t.Helper()
		v.Sync()
		for frame := 0; frame < 60; frame++ {
			ui.Advance(time.Second / 60)
			title, found := ui.Find("2 次工具调用")
			clock, timed := ui.Find("运行时长")
			dots := detectRenderedGreenDots(ui.Image(), title.X-4, title.X+title.W, title.Y-4, title.Y+140, 1)
			if !found || !timed || clock.Y != title.Y || len(dots) != 1 || dots[0].yCenter < title.Y || dots[0].yCenter > title.Y+title.H {
				t.Fatalf("%s frame %d: title=%v clock=%v dots=%v", phase, frame, title, clock, dots)
			}
		}
		if !ui.HasText(phase) {
			t.Fatalf("missing %s: %v", phase, ui.Texts())
		}
	}
	apply := func(event domain.Event) {
		t.Helper()
		event.SessionID, event.Sequence = "s", m.Sequence+1
		if err := m.ApplyEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	check("正在执行命令")
	thinking := domain.Item{ID: "thinking", TurnID: "t", Order: 4, ActivityOrder: 4, Kind: "activity", Presentation: "reasoning"}
	apply(domain.Event{Type: "item.upsert", Item: &thinking})
	check("正在思考")
	apply(domain.Event{Type: "work.upsert", Work: &domain.WorkActivity{
		ID: "task", TurnID: "t", Kind: "background", SourceItemID: d.Items[2].ID,
	}})
	check("正在思考")
	thinking.Final = true
	apply(domain.Event{Type: "item.upsert", Item: &thinking})
	check("进行中")
}
