package ui

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func saveCompactionGroupCapture(t *testing.T, ui *n.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SHIOJI_COMPACTION_GROUP_CAPTURE")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, ui.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestToolGroupMergesLeadingMiddleAndTrailingCompaction(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	start := time.Now().Add(-2 * time.Minute)
	d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &start}}
	d.Items = []domain.Item{
		{ID: "prompt", TurnID: "t", Kind: "user", Text: "检查长会话压缩与工具组", Status: "sent", Final: true},
		{ID: "lead-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true},
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1180, 760)
	ui.SetScale(2)
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	ui.Advance(time.Second)

	beforeHeading, ok := ui.Find("上下文已压缩")
	if !ok {
		t.Fatalf("leading compaction did not render standalone before tools: %v", ui.Texts())
	}

	d.Items = append(d.Items,
		domain.Item{ID: "read", TurnID: "t", Kind: "tool", Presentation: "files", Name: "读取 transcript.go", Status: "completed", Final: true},
		domain.Item{ID: "mid-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true},
		domain.Item{ID: "test", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test ./internal/ui", Status: "completed", Final: true},
		domain.Item{ID: "tail-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true},
	)
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	rows := v.transcriptRows(d.Items)
	groupCount := 0
	for _, r := range rows {
		if r.toolTitle {
			groupCount++
			if r.count != 2 {
				t.Errorf("tool group count = %d, want 2 (compaction items must not be counted)", r.count)
			}
		}
		if !r.toolTitle && !r.toolStatus && (r.item.ID == "lead-compact" || r.item.ID == "mid-compact" || r.item.ID == "tail-compact") && r.toolParent != "tool-group:s/read" {
			t.Errorf("compaction item outside the tool group: %+v", r)
		}
	}
	if groupCount != 1 {
		t.Fatalf("expected 1 tool group, got %d", groupCount)
	}
	afterHeading, ok := ui.Find("2 次工具调用")
	if !ok {
		t.Fatalf("merged tool group heading missing: %v", ui.Texts())
	}
	if math.Abs(float64(afterHeading.Y-beforeHeading.Y)) > 1 {
		t.Fatalf("merged tool group did not transform in-place: before=%.1f after=%.1f", beforeHeading.Y, afterHeading.Y)
	}

	compactionCount := 0
	for _, text := range ui.Texts() {
		if text == "上下文已压缩" {
			compactionCount++
		}
	}
	if compactionCount != 3 {
		t.Fatalf("expected 3 settled compaction rows inside expanded tool group, got %d: %v", compactionCount, ui.Texts())
	}

	for _, dark := range []bool{false, true} {
		ui.SetDark(dark)
		ui.Advance(time.Second)
		saveCompactionGroupCapture(t, ui, fmt.Sprintf("compaction-group-expanded-dark-%v.png", dark))
	}
	ui.SetDark(false)

	// Assistant reply folds the merged tool group including all compaction rows.
	d.Turns[0].Status = domain.ExecutionCompleted
	d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "已完成检查。", Final: true})
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	saveCompactionGroupCapture(t, ui, "compaction-group-folded-dark-false.png")
	if !m.ToolDisclosure("tool-group:s/read").Closed() || ui.HasText("上下文已压缩") {
		t.Fatalf("assistant reply did not fold compaction items inside tool group: %v", ui.Texts())
	}

	if err := ui.Click("2 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("上下文已压缩") || !ui.HasText("读取 transcript.go") {
		t.Fatalf("reopening tool group did not restore compaction rows: %v", ui.Texts())
	}
}

func TestExpandedLiveToolGroupHidesDuplicateTailCompactionAndSettles(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			v := liveCompletionModel()
			d := v.Model.Details["s"]
			start := time.Now().Add(-84 * time.Second)
			d.Turns[0].StartedAt = &start
			d.Items = []domain.Item{
				{ID: "prompt", TurnID: "t", Kind: "user", Text: "继续分析仓库", Status: "sent", Final: true},
				{ID: "read", TurnID: "t", Kind: "tool", Presentation: "files", Name: "读取 internal/ui/transcript.go", Status: "completed", Final: true, ActivityOrder: 10},
				{ID: "compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running", ActivityOrder: 20},
			}
			v.Model.Details["s"] = d
			ui := n.NewTester(v.View, 1180, 760)
			ui.SetScale(2)
			ui.SetDark(dark)
			ui.Advance(time.Second)
			saveCompactionGroupCapture(t, ui, fmt.Sprintf("compaction-live-expanded-dark-%v.png", dark))

			// Context ring continuity: currentCompaction still reports the live compaction ID.
			if got := v.currentCompaction(); got != "compact" {
				t.Fatalf("currentCompaction() = %q, want compact", got)
			}
			// Single live progress owner: bottom tool group status row owns the dot, label, and clock.
			if _, dots := findGreenIndicatorDot(ui); dots != 1 {
				t.Fatalf("expected 1 green progress dot, got %d: %v", dots, ui.Texts())
			}
			// opt-dedup: no duplicate silent timeline row for "正在压缩上下文".
			compactingLabels := 0
			for _, text := range ui.Texts() {
				if text == "正在压缩上下文" {
					compactingLabels++
				}
			}
			if compactingLabels != 1 {
				t.Fatalf("expanded live tool group duplicated compaction label (%d): %v", compactingLabels, ui.Texts())
			}
			status, ok := ui.Find("工具组运行状态")
			label, labelOK := ui.Find("正在压缩上下文")
			clock, clockOK := ui.Find("运行时长")
			if !ok || !labelOK || !clockOK || math.Abs(float64(status.Y-label.Y)) > 1 || math.Abs(float64(clock.Y-label.Y)) > 1 {
				t.Fatalf("live tail compaction must render in the tool group status row with elapsed clock: status=%v label=%v clock=%v", status, label, clock)
			}
			if _, ok := v.historyRowBounds["compact"]; ok {
				t.Fatalf("live tail compaction should be hidden from the expanded timeline while active: %+v", v.historyRowBounds["compact"])
			}

			// Collapsing the live tool group moves "正在压缩上下文" into the group title.
			if err := ui.Click("1 次工具调用"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			saveCompactionGroupCapture(t, ui, fmt.Sprintf("compaction-live-collapsed-dark-%v.png", dark))
			if _, dots := findGreenIndicatorDot(ui); dots != 1 {
				t.Fatalf("collapsed live tool group dot count = %d, want 1", dots)
			}
			title, ok := ui.Find("1 次工具调用")
			collapsedLabel, cLabelOK := ui.Find("正在压缩上下文")
			collapsedClock, cClockOK := ui.Find("运行时长")
			if !ok || !cLabelOK || !cClockOK || math.Abs(float64(title.Y-collapsedLabel.Y)) > 1 || math.Abs(float64(collapsedClock.Y-title.Y)) > 1 {
				t.Fatalf("collapsed live tool group did not show compaction phase inline: title=%v label=%v clock=%v", title, collapsedLabel, collapsedClock)
			}

			// Reopen, settle compaction, and start the next tool -> settled row appears in timeline.
			if err := ui.Click("1 次工具调用"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			d.Items[2].Final, d.Items[2].Status, d.Items[2].Name = true, "completed", "上下文已压缩"
			d.Items = append(d.Items, domain.Item{
				ID: "next", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test ./internal/ui", Status: "running", ActivityOrder: 30,
			})
			v.Model.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			saveCompactionGroupCapture(t, ui, fmt.Sprintf("compaction-settled-next-tool-dark-%v.png", dark))
			if !ui.HasText("上下文已压缩") || !ui.HasText("正在执行命令") {
				t.Fatalf("settled compaction did not appear in timeline or hand off live phase: %v", ui.Texts())
			}
			if _, dots := findGreenIndicatorDot(ui); dots != 1 {
				t.Fatalf("expected 1 green dot after compaction settlement, got %d", dots)
			}
		})
	}
}

func TestLeadingCompactionInPlaceMorph(t *testing.T) {
	started := time.Now().Add(-5 * time.Second)
	cases := []struct {
		name           string
		initialFinal   bool
		collapseLatest bool
		reduceMotion   bool
	}{
		{"live-to-expanded", false, false, false},
		{"live-to-collapsed", false, true, false},
		{"settled-to-expanded", true, false, false},
		{"settled-to-collapsed", true, true, false},
		{"live-to-expanded-reduce-motion", false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := liveCompletionModel()
			v.Model.Preferences.CollapseLatestTools = tc.collapseLatest
			d := v.Model.Details["s"]
			d.Turns[0].StartedAt = &started
			comp := domain.Item{
				ID: "compact", TurnID: "t", Kind: "activity", Presentation: "compaction",
				Name: "正在压缩上下文", Status: "running", ActivityOrder: 10,
			}
			if tc.initialFinal {
				comp.Name, comp.Status, comp.Final = "上下文已压缩", "completed", true
			}
			d.Items = []domain.Item{
				{ID: "prompt", TurnID: "t", Kind: "user", Text: "继续执行任务", Status: "sent", Final: true},
				comp,
			}
			v.Model.Details["s"] = d
			ui := n.NewTester(v.View, 1180, 760)
			ui.SetScale(2)
			ui.SetPreferences(n.Preferences{ReduceMotion: tc.reduceMotion})
			ui.Advance(time.Second)

			beforeLabel := "正在压缩上下文"
			if tc.initialFinal {
				beforeLabel = "上下文已压缩"
			}
			beforeRow, ok := ui.Find(beforeLabel)
			if !ok {
				t.Fatalf("standalone leading compaction missing before merge: %v", ui.Texts())
			}
			beforeDot, beforeDots := findGreenIndicatorDot(ui)
			if beforeDots != 1 {
				t.Fatalf("expected 1 green dot before merge, got %d", beforeDots)
			}

			// Complete compaction and emit the first tool call in the same turn.
			d.Items[1].Final, d.Items[1].Status, d.Items[1].Name = true, "completed", "上下文已压缩"
			d.Items = append(d.Items, domain.Item{
				ID: "tool-1", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test ./...", Status: "running", ActivityOrder: 20,
			})
			v.Model.Details["s"] = d
			v.Sync()
			ui.Render()

			if !tc.reduceMotion {
				const groupKey = "tool-group:s/tool-1"
				if v.toolArrivals == nil || v.toolArrivals.groupKeys[groupKey] != "compact" {
					t.Fatalf("merged group did not retain leading compaction row key compact: %+v", v.toolArrivals)
				}
				if frame0Heading, ok := v.historyRowBounds[groupKey]; !ok || math.Abs(float64(frame0Heading.Y-beforeRow.Y)) > 1.5 {
					t.Fatalf("heading jumped on morph frame 0: before=%.1f frame0=%+v (ok=%v)", beforeRow.Y, frame0Heading, ok)
				}
				// Frame 0 of morph: when the green dot already owns the slot (or stays in status row),
				// it must stay anchored without duplicating or jumping.
				if !tc.initialFinal || !tc.collapseLatest {
					if dot, dots := findGreenIndicatorDot(ui); dots != 1 {
						t.Fatalf("morph frame 0 dot count = %d, want 1", dots)
					} else if !tc.initialFinal && math.Abs(float64(dot.Y-beforeDot.Y)) > 1.5 {
						t.Fatalf("live leading compaction dot jumped on morph frame 0: before=%.1f after=%.1f", beforeDot.Y, dot.Y)
					}
				}
				if tc.name == "live-to-expanded" {
					ui.Advance(130 * time.Millisecond)
					saveCompactionGroupCapture(t, ui, "compaction-morph-mid-dark-false.png")
				}
			}

			ui.Advance(time.Second)
			afterHeading, ok := ui.Find("1 次工具调用")
			if !ok {
				t.Fatalf("merged tool group missing after morph: %v", ui.Texts())
			}
			if math.Abs(float64(afterHeading.Y-beforeRow.Y)) > 1.5 {
				t.Fatalf("merged tool group heading shifted vertically: before=%.1f after=%.1f", beforeRow.Y, afterHeading.Y)
			}
			if _, dots := findGreenIndicatorDot(ui); dots != 1 {
				t.Fatalf("settled dot count after morph = %d, want 1", dots)
			}
			if tc.collapseLatest {
				if ui.HasText("上下文已压缩") {
					t.Fatalf("collapsed tool group leaked compaction row: %v", ui.Texts())
				}
			} else if !ui.HasText("上下文已压缩") {
				t.Fatalf("expanded tool group did not preserve leading compaction in timeline: %v", ui.Texts())
			}
		})
	}
}

func TestStandaloneCompactionBoundariesPreserved(t *testing.T) {
	// 1. Automatic compaction separated from tools by prose stays standalone.
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Turns[0].Status = domain.ExecutionCompleted
	d.Items = []domain.Item{
		{ID: "reply-1", TurnID: "t", Kind: "assistant", Text: "第一段回复。", Final: true},
		{ID: "solo-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true},
		{ID: "reply-2", TurnID: "t", Kind: "assistant", Text: "第二段回复。", Final: true},
	}
	v.Model.Details["s"] = d
	rows := v.transcriptRows(d.Items)
	for _, r := range rows {
		if r.toolTitle || r.toolParent != "" {
			t.Fatalf("tool-free compaction created a tool group: %+v", rows)
		}
	}

	// 2. Failed manual /compact stays standalone and keeps its retry button.
	v2, ui := compactView(t)
	d2 := v2.Model.Details["s"]
	d2.Turns = []domain.Turn{{ID: "ct", Presentation: "compaction", Status: domain.ExecutionFailed}}
	d2.Items = []domain.Item{
		{ID: "cmd", TurnID: "ct", Kind: "command", Presentation: "compact", Name: "压缩上下文", Final: true},
		{ID: "fail-compact", TurnID: "ct", Kind: "activity", Presentation: "compaction", Name: "上下文压缩失败", Status: "failed", Final: true},
	}
	v2.Model.Details["s"] = d2
	v2.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("上下文压缩失败") || !ui.HasText("重试压缩") {
		t.Fatalf("failed standalone compaction lost its status or retry control: %v", ui.Texts())
	}
}

func TestCompactionInToolGroupAcceptanceRecording(t *testing.T) {
	baseDir := os.Getenv("SHIOJI_COMPACTION_RECORDING")
	if baseDir == "" {
		t.Skip("opt-in native acceptance recording")
	}
	const (
		winW  = 1120
		winH  = 700
		scale = 2
	)
	cropRect := image.Rect(256*scale, 0, winW*scale, winH*scale)
	writeFrame := func(dir string, frame int, img image.Image) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("frame_%04d.png", frame)))
		if err != nil {
			t.Fatal(err)
		}
		sub := img.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(cropRect)
		err = png.Encode(f, sub)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}

	// Recording 1: Full automatic compaction-in-tool-group lifecycle (light & dark, 60fps).
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run("lifecycle-"+theme, func(t *testing.T) {
			outDir := filepath.Join(baseDir, "lifecycle-"+theme)
			if err := os.MkdirAll(outDir, 0700); err != nil {
				t.Fatal(err)
			}
			v := liveCompletionModel()
			d := v.Model.Details["s"]
			d.Session.Title = "压缩上下文收入工具组"
			v.Model.Snapshot.Sessions[0].Title = d.Session.Title
			d.Items = []domain.Item{
				{ID: "prompt", TurnID: "t", Kind: "user", Text: "重构历史索引并验证自动压缩上下文在工具组中的展示", Status: "sent", Order: 1, Final: true},
				{ID: "lead-compact", TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running", Order: 2, ActivityOrder: 10},
			}
			v.Model.Details["s"] = d
			ui := n.NewTester(v.View, winW, winH)
			ui.SetScale(scale)
			ui.SetDark(dark)
			start := ui.Now().Add(-12 * time.Second)
			d.Turns[0].StartedAt = &start
			v.Model.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(250 * time.Millisecond)

			const totalFrames = 630
			for frame := 0; frame < totalFrames; frame++ {
				switch frame {
				case 72:
					// Leading live compaction settles and first tool arrives -> in-place morph.
					d.Items[1].Final, d.Items[1].Status, d.Items[1].Name = true, "completed", "上下文已压缩"
					d.Items = append(d.Items, domain.Item{
						ID: "tool-read", TurnID: "t", Kind: "tool", Presentation: "files",
						Name: "读取 internal/ui/transcript.go", Status: "running", Order: 3, ActivityOrder: 20,
					})
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
				case 156:
					// Tool completes and automatic tail compaction starts (opt-dedup + spinning context ring).
					d.Items[2].Final, d.Items[2].Status = true, "completed"
					d.Items = append(d.Items, domain.Item{
						ID: "tail-compact", TurnID: "t", Kind: "activity", Presentation: "compaction",
						Name: "正在压缩上下文", Status: "running", Order: 4, ActivityOrder: 30,
					})
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
				case 252:
					// Collapse live tool group -> title shows "1 次工具调用 正在压缩上下文 + clock".
					if err := ui.Click("1 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 336:
					// Re-expand live tool group -> bottom row owns "正在压缩上下文", no duplicate timeline line.
					if err := ui.Click("1 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 396:
					// Tail compaction settles into timeline and hands off to next command tool.
					d.Items[3].Final, d.Items[3].Status, d.Items[3].Name = true, "completed", "上下文已压缩"
					d.Items = append(d.Items, domain.Item{
						ID: "tool-test", TurnID: "t", Kind: "tool", Presentation: "command",
						Name: "go test ./internal/ui ./internal/store", Status: "running", Order: 5, ActivityOrder: 40,
					})
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
				case 486:
					// Command finishes and assistant reply arrives -> tool group auto-folds.
					d.Items[4].Final, d.Items[4].Status = true, "completed"
					d.Items = append(d.Items, domain.Item{
						ID: "reply", TurnID: "t", Kind: "assistant",
						Text: "已完成历史索引重构与回归验证，同轮自动压缩记录已归入工具组时间线。", Order: 6, ActivityOrder: 50, Final: true,
					})
					d.Turns[0].Status = domain.ExecutionCompleted
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
				case 558:
					// Reopen folded historical tool group to inspect both settled compaction rows.
					if err := ui.Click("2 次工具调用"); err != nil {
						t.Fatal(err)
					}
				}
				writeFrame(outDir, frame, ui.Image())
				ui.Advance(time.Second / 60)
			}
		})
	}

	// Recording 2: Goal continuation ordering (opt-goal-aligned) + standalone manual /compact boundary.
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run("goal-and-manual-"+theme, func(t *testing.T) {
			outDir := filepath.Join(baseDir, "goal-and-manual-"+theme)
			if err := os.MkdirAll(outDir, 0700); err != nil {
				t.Fatal(err)
			}
			v, ui := goalLayout(dark, false)
			ui.Resize(winW, winH)
			ui.SetScale(scale)
			m := v.Model
			detail := m.Details[m.SessionID]
			detail.Turns = []domain.Turn{
				{ID: "first", Order: 1, Status: "completed"},
				{ID: "next", Order: 2, Status: "completed"},
			}
			detail.Items = []domain.Item{
				{ID: "first-reply", TurnID: "first", Kind: "assistant", Text: "完成上一轮验证。", Order: 1, Final: true},
				{ID: "compaction", TurnID: "next", Kind: "activity", Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Order: 2, Final: true},
				{ID: "goal-mark", TurnID: "next", Kind: "activity", Presentation: domain.GoalContinuationPresentation, Name: "目标自动续跑", Order: 3, Final: true},
				{ID: "next-tool", TurnID: "next", Kind: "tool", Presentation: "command", Name: "go test ./internal/app -run ToolSpans", Status: "completed", Order: 4, Final: true},
				{ID: "next-reply", TurnID: "next", Kind: "assistant", Text: "目标自动续跑已完成重连验证。", Order: 5, Final: true},
			}
			m.Details[m.SessionID] = detail
			m.FoldToolHistory[m.SessionID] = true
			ui.Frame()
			ui.Advance(time.Second)

			const totalFrames = 360
			for frame := 0; frame < totalFrames; frame++ {
				switch frame {
				case 60:
					// Expand tool group below "目标自动续跑" -> shows absorbed "上下文已压缩" + tool.
					if err := ui.Click("1 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 150:
					// Trigger standalone manual /compact in a separate maintenance turn.
					now := ui.Now()
					detail.Turns = append(detail.Turns, domain.Turn{ID: "ct", Order: 3, Presentation: "compaction", Status: domain.ExecutionRunning, StartedAt: &now})
					detail.Items = append(detail.Items,
						domain.Item{ID: "manual-cmd", TurnID: "ct", Kind: "command", Presentation: "compact", Name: "压缩上下文", Order: 6, Final: true},
						domain.Item{ID: "manual-compact", TurnID: "ct", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running", Order: 7},
					)
					detail.Session.Status = domain.ExecutionRunning
					m.Snapshot.Sessions[0] = detail.Session
					m.Details[m.SessionID] = detail
					v.Sync()
					ui.Frame()
				case 255:
					// Complete manual /compact -> stays standalone with check icon & clearance above dock.
					detail.Items[len(detail.Items)-1].Final = true
					detail.Items[len(detail.Items)-1].Status = "completed"
					detail.Items[len(detail.Items)-1].Name = "上下文已压缩"
					detail.Turns[len(detail.Turns)-1].Status = domain.ExecutionCompleted
					detail.Session.Status = domain.ExecutionCompleted
					m.Snapshot.Sessions[0] = detail.Session
					m.Details[m.SessionID] = detail
					v.Sync()
					ui.Frame()
				}
				writeFrame(outDir, frame, ui.Image())
				ui.Advance(time.Second / 60)
			}
		})
	}
}
