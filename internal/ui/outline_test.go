package ui

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestConversationOutlineJumpsWithoutChangingDraft(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < 8; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("u", i), Kind: "user", Text: fmt.Sprintf("Prompt %d", i)}, domain.Item{ID: fmt.Sprint("a", i), Kind: "assistant", Text: strings.Repeat("A readable explanation.\n\n", 12)})
	}
	m.Details["s"] = d
	m.Drafts["session:s"] = "keep draft"
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	if _, ok := ui.Find("跳转到消息 1"); !ok {
		t.Fatal("outline missing")
	}
	if err := ui.Click("消息输入"); err != nil {
		t.Fatal(err)
	}
	tick, _ := ui.Find("跳转到消息 1")
	ui.MoveTo(n.Point{X: tick.X + 3, Y: tick.Y + tick.H/2})
	ui.Advance(400 * time.Millisecond)
	if !ui.Focused("消息输入") || m.Drafts["session:s"] != "keep draft" {
		t.Fatal("outline hover stole draft or focus")
	}
	if err := ui.Click("跳转到消息 1"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(500 * time.Millisecond)
	first, _ := v.lists["s"].Visible()
	if first > 2 {
		t.Fatal("outline did not jump to first prompt", first)
	}
	if _, ok := ui.Find("回到最新"); !ok {
		t.Fatal("reading mode has no return to latest")
	}
	ui.Click("回到最新")
	ui.Advance(500 * time.Millisecond)
	if !v.lists["s"].AtEnd() {
		t.Fatal("could not resume bottom following")
	}
}

func TestConversationOutlineHidesInNarrowPane(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "a", Kind: "user", Text: "a"}, {ID: "b", Kind: "user", Text: "b"}, {ID: "c", Kind: "user", Text: "c"}, {ID: "d", Kind: "user", Text: "d"}}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 900, 650)
	if _, ok := ui.Find("跳转到消息 1"); ok {
		t.Fatal("rail overlaps narrow reading gutter")
	}
}

func TestOutlineHighlightsLatestRoundAtEnd(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint("dark=", dark), func(t *testing.T) {
			m := layoutModel()
			d := m.Details["s"]
			d.Items = nil
			for i := 0; i < 9; i++ {
				reply := "简短回复。"
				if i < 7 {
					reply = strings.Repeat("前面的较长回复。\n\n", 12)
				}
				d.Items = append(d.Items,
					domain.Item{ID: fmt.Sprint("u", i), Order: int64(i*2 + 1), Kind: "user", Text: fmt.Sprintf("第 %d 轮问题", i+1)},
					domain.Item{ID: fmt.Sprint("a", i), Order: int64(i*2 + 2), Kind: "assistant", Text: reply})
			}
			m.Details["s"] = d
			m.Drafts["session:s"] = "保留普通草稿"
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1440, 900)
			ui.SetDark(dark)
			v.Sync()
			ui.Advance(time.Second)
			state := v.lists["s"]
			state.ScrollToEnd()
			ui.Advance(time.Second)
			ui.Click("消息输入")
			saveNativeSkillImage(t, ui, fmt.Sprintf("latest-round-%v.png", dark))
			if !state.AtEnd() {
				t.Fatal("fixture did not reach the bottom")
			}
			if v.outline.Current != 8 {
				t.Errorf("bottom highlights round %d, want latest round 8", v.outline.Current)
			}
			// Scrolling away must restore the ordinary top-based reading marker.
			state.ScrollTo(0, s.Start)
			ui.Advance(time.Second)
			if state.AtEnd() || v.outline.Current != 0 {
				t.Fatal("scrolling away did not restore the first round", v.outline.Current)
			}
			ui.Click("回到最新")
			ui.Advance(time.Second)
			if !state.AtEnd() || v.outline.Current != 8 {
				t.Errorf("return to latest did not highlight last round: atEnd=%v current=%d", state.AtEnd(), v.outline.Current)
			}
			if !ui.Focused("消息输入") || m.Drafts["session:s"] != "保留普通草稿" {
				t.Fatal("reader marker changed composer focus or draft")
			}
			// A loaded page's end is not the conversation's end.
			d.History = &domain.HistoryWindow{First: 1, Last: 18, Newer: true}
			m.Details["s"] = d
			m.HistoryOutlines["s"] = domain.HistoryOutline{SessionID: "s"}
			index := m.HistoryOutlines["s"]
			for i := 0; i < 10; i++ {
				index.Prompts = append(index.Prompts, domain.HistoryPrompt{ID: fmt.Sprint("u", i), Order: int64(i*2 + 1), Text: "历史问题"})
			}
			m.HistoryOutlines["s"] = index
			v.Sync()
			ui.Advance(time.Second)
			if v.outline.Current != 6 {
				t.Fatal("page end did not retain its top-based reader position", v.outline.Current)
			}
		})
	}
}

func TestLongConversationSelectionSurvivesVirtualRowUnmount(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < 120; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("u", i), Kind: "user", Text: fmt.Sprintf("Prompt number %03d", i)}, domain.Item{ID: fmt.Sprint("a", i), Kind: "assistant", Text: strings.Repeat("Readable **Markdown** with a [link](https://example.com).\n\n", 3)})
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	v.lists["s"].ScrollTo(0, s.Start)
	v.Sync()
	ui.Frame()
	ui.Click("Prompt number 000")
	ui.Key(n.Cmd, n.KeyA)
	ui.Key(n.Cmd, n.KeyC)
	selected := ui.Clipboard()
	if selected != "Prompt number 000" {
		t.Fatal("initial selection failed", selected)
	}
	v.lists["s"].ScrollToEnd()
	ui.Frame()
	if ui.HasText("Prompt number 000") {
		t.Fatal("selected history row remained mounted")
	}
	ui.SetClipboard("sentinel")
	ui.Key(n.Cmd, n.KeyC)
	if ui.Clipboard() != selected {
		t.Fatal("selection lost when row unmounted")
	}
}

func TestConversationOutlineNeedsFourSentUserMessages(t *testing.T) {
	for count := 0; count <= 4; count++ {
		m := layoutModel()
		d := m.Details["s"]
		d.Items = nil
		for i := 0; i < count; i++ {
			d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("u%d", i), Kind: "user", Text: "Sent prompt"})
		}
		for i := 0; i < 6; i++ {
			d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("a%d", i), Kind: "assistant", Text: "Continuation"})
		}
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, 1440, 900)
		ui.Advance(time.Second)
		_, visible := ui.Find("对话导航")
		if visible != (count >= 4) {
			t.Fatal("rail visibility does not follow sent user message count", count, visible)
		}
	}
}

func TestFailedUserMessageMarkedUndeliveredAndExcludedFromOutline(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "u1", Order: 1, Kind: "user", Text: "First prompt", Status: "sent"},
		{ID: "a1", Order: 2, Kind: "assistant", Text: "Reply 1"},
		{ID: "u2", Order: 3, Kind: "user", Text: "Second prompt", Status: "sent"},
		{ID: "a2", Order: 4, Kind: "assistant", Text: "Reply 2"},
		{ID: "u3", Order: 5, Kind: "user", Text: "Third prompt", Status: "sent"},
		{ID: "u4", Order: 6, Kind: "user", Text: "Rejected steer", Status: "failed"},
	}
	m.Details["s"] = d
	m.HistoryOutlines["s"] = domain.HistoryOutline{
		SessionID: "s",
		Prompts: []domain.HistoryPrompt{
			{ID: "u1", Order: 1, Text: "First prompt"},
			{ID: "u2", Order: 3, Text: "Second prompt"},
			{ID: "u3", Order: 5, Text: "Third prompt"},
			{ID: "u4", Order: 6, Text: "Rejected steer"},
		},
	}
	v := New(m, nil, "")
	if got := v.presentedInputStatus(domain.Item{ID: "u4", Kind: "user", Status: "failed"}); got != "未送达" {
		t.Fatalf("presentedInputStatus(failed) = %q, want 未送达", got)
	}
	rows := make([]transcriptRow, 0, len(d.Items))
	for _, item := range d.Items {
		rows = append(rows, transcriptRow{key: item.ID, item: item})
	}
	base := outlineEntries(rows)
	if len(base) != 3 {
		t.Fatalf("outlineEntries included failed prompt: %+v", base)
	}
	merged := mergeHistoryOutline(base, rows, m.HistoryOutlines["s"])
	if len(merged) != 3 {
		t.Fatalf("mergeHistoryOutline included failed prompt: %+v", merged)
	}
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	if _, visible := ui.Find("对话导航"); visible {
		t.Fatal("failed user message counted toward conversation outline threshold")
	}
	if !ui.HasText("未送达") {
		t.Fatal("failed user message did not render 未送达 status label")
	}
}

func TestConversationOutlineHoverFansOutToDifferentLengths(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < 9; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("u%d", i), Kind: "user", Text: fmt.Sprintf("Prompt %d", i)})
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	ui.Click("消息输入")
	center, _ := ui.Find("跳转到消息 5")
	ui.MoveTo(n.Point{X: center.X + 3, Y: center.Y + center.H/2})
	ui.Advance(220 * time.Millisecond)
	image := ui.Image()
	want := []int{6, 10, 14, 20, 26, 20, 14, 10, 6}
	for i, width := range want {
		line, ok := ui.Find(fmt.Sprintf("跳转到消息 %d", i+1))
		if !ok {
			t.Fatal("navigation tick missing", i)
		}
		// Edge hit boxes extend into the gutter; visible lines retain the
		// agreed 10 DIP pitch around the unchanged middle tick.
		x, y := int(line.X), int(center.Y+center.H/2+float32(i-4)*10)
		// The 200ms preview is now visible here; its shadow may shade the
		// empty gutter. Count the tick's own ink, not every non-background pixel.
		ink := image.RGBAAt(x, y)
		length := 0
		for dx := 0; dx < 30; dx++ {
			if image.RGBAAt(x+dx, y) == ink {
				length++
			}
		}
		if length != width {
			t.Fatal("hovered rail does not match the graduated reference", i, length, width)
		}
	}
	if !ui.Focused("消息输入") {
		t.Fatal("rail hover stole input focus")
	}
}

func TestConversationOutlineLastTickUsesItsWholeHitArea(t *testing.T) {
	for _, count := range []int{9, 64, 120} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			v, ui := outlineHitUI(count)
			v.outline.List.ScrollToEnd()
			ui.Frame()
			track, _ := ui.Find("对话导航")
			for _, index := range []int{count} {
				tick, ok := ui.Find(fmt.Sprintf("跳转到消息 %d", index))
				if !ok || tick.W <= 0 || tick.H <= 0 {
					t.Fatal("tick missing", index)
				}
				for _, dx := range []float32{3, 18, 28, 33} {
					for dy := float32(1); dy < tick.H; dy++ {
						ui.MoveTo(n.Point{X: tick.X + dx, Y: tick.Y + dy})
						ui.Advance(20 * time.Millisecond)
						if v.outline.Hover != index-1 {
							t.Errorf("tick %d cannot be hovered (%g,%g) DIP from its top-left: hover=%d, tick=%+v, track=%+v", index, dx, dy, v.outline.Hover, tick, track)
						}
					}
				}
			}
		})
	}
}

func outlineHitUI(count int) (*View, *n.Tester) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < count; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprintf("u%d", i), Kind: "user", Text: fmt.Sprintf("Prompt %d", i)}, domain.Item{ID: fmt.Sprintf("a%d", i), Kind: "assistant", Text: strings.Repeat("A readable explanation.\n\n", 8)})
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	v.lists["s"].ScrollToEnd()
	ui.Frame()
	ui.Advance(time.Second)
	return v, ui
}

func TestConversationOutlineEdgePaddingBelongsToEdgeTicks(t *testing.T) {
	v, ui := outlineHitUI(9)
	ui.Click("消息输入")
	track, _ := ui.Find("对话导航")
	for _, edge := range []struct {
		index int
		y     float32
	}{{0, track.Y + 1}, {8, track.Y + track.H - 1}} {
		ui.MoveTo(n.Point{X: track.X + 18, Y: edge.y})
		ui.Advance(400 * time.Millisecond)
		if v.outline.Hover != edge.index {
			t.Errorf("edge padding dropped hover: want %d, got %d", edge.index, v.outline.Hover)
		}
		if !ui.Focused("消息输入") {
			t.Fatal("edge hover took composer focus")
		}
	}
	ui.ClickAt(n.Point{X: track.X + 18, Y: track.Y + track.H - 1})
	ui.Advance(time.Second)
	message, ok := ui.Find("Prompt 8")
	dock, _ := ui.Find("会话底部面板")
	if !ok || message.H <= 0 || message.Y < 48 || message.Y+message.H > dock.Y || !v.lists["s"].AtEnd() {
		t.Fatal("clicking the bottom edge did not return to the last prompt", message)
	}
	if !ui.Focused("消息输入") {
		t.Fatal("bottom-edge navigation took composer focus")
	}
}

func TestLongConversationOutlineFollowsReader(t *testing.T) {
	v, ui := outlineHitUI(120)
	current := v.outline.Current
	first, last := v.outline.List.Visible()
	saveNativeSkillImage(t, ui, "outline-reader-latest.png")
	if current != 119 || current < first || current > last {
		t.Fatalf("latest reader marker %d is outside outline viewport [%d,%d]", current, first, last)
	}
	if _, ok := ui.Find("跳转到消息 120"); !ok {
		t.Fatal("latest reader marker is not rendered")
	}
	for _, target := range []int{0, 120, 220} {
		v.lists["s"].ScrollTo(target, s.Start)
		ui.Frame()
		ui.Advance(time.Second)
		current = v.outline.Current
		first, last = v.outline.List.Visible()
		if current < first || current > last {
			t.Fatalf("reader marker %d is outside outline viewport [%d,%d] after main scroll to %d", current, first, last, target)
		}
	}
}

func TestOutlineResumesPendingFollowAfterHoverAndResize(t *testing.T) {
	v, ui := outlineHitUI(120)
	ui.Click("消息输入")
	track, _ := ui.Find("对话导航")
	ui.MoveTo(n.Point{X: track.X + 18, Y: track.Y + track.H/2})
	ui.Advance(400 * time.Millisecond)
	v.lists["s"].ScrollTo(0, s.Start)
	ui.Frame()
	ui.Advance(time.Second)
	// Main reading position changes while the user browses the rail. The
	// rail must defer following, without losing that pending change.
	ui.MoveTo(n.Point{X: 900, Y: 200})
	ui.Advance(time.Second)
	first, last := v.outline.List.Visible()
	if v.outline.Current != 0 || first > 0 || last <= 0 {
		t.Fatal("outline failed to catch up after pointer leave", v.outline.Current, first, last)
	}
	v.lists["s"].ScrollTo(120, s.Start)
	ui.Frame()
	ui.Advance(time.Second)
	current := v.outline.Current
	ui.Resize(1440, 600)
	ui.Advance(time.Second)
	first, last = v.outline.List.Visible()
	if current < first || current > last {
		t.Fatal("resizing hid the unchanged current marker", current, first, last)
	}
	if !ui.Focused("消息输入") {
		t.Fatal("following the reader stole composer focus")
	}
}

func TestOutlineManualBrowsingDoesNotMoveConversation(t *testing.T) {
	v, ui := outlineHitUI(120)
	track, _ := ui.Find("对话导航")
	mainBefore, _ := v.lists["s"].Visible()
	before, _ := v.outline.List.Visible()
	ui.MoveTo(n.Point{X: track.X + 18, Y: track.Y + track.H/2})
	ui.Wheel(n.Point{X: track.X + 18, Y: track.Y + track.H/2}, 0, -180, false, 0)
	ui.Advance(time.Second)
	after, _ := v.outline.List.Visible()
	mainAfter, _ := v.lists["s"].Visible()
	if after >= before || mainAfter != mainBefore {
		t.Fatal("rail wheel did not remain independent", before, after, mainBefore, mainAfter)
	}
	ui.MoveTo(n.Point{X: 900, Y: 200})
	ui.Advance(time.Second)
	settled, _ := v.outline.List.Visible()
	if settled != after {
		t.Fatal("leaving the rail snapped back during manual browsing", after, settled)
	}
}

func TestOutlineReappearsAtReaderPosition(t *testing.T) {
	v, ui := outlineHitUI(120)
	ui.Resize(900, 900)
	ui.Advance(time.Second)
	ui.Resize(1440, 900)
	ui.Advance(time.Second)
	first, last := v.outline.List.Visible()
	if v.outline.Current < first || v.outline.Current > last {
		t.Fatal("outline remount lost current reader marker", v.outline.Current, first, last)
	}
}

func TestLatestOutlineTickIsNotCoveredByTheComposer(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, height := range []int{600, 820} {
			for _, queued := range []bool{false, true} {
				t.Run(fmt.Sprintf("dark=%v/height=%d/queued=%v", dark, height, queued), func(t *testing.T) {
					v, ui := outlineHitUI(93)
					ui.SetDark(dark)
					ui.Resize(1277, float32(height))
					if queued {
						q := domain.QueueState{SessionID: "s", Revision: 1}
						for i := 0; i < 8; i++ {
							q.Items = append(q.Items, domain.QueueItem{ID: fmt.Sprint("queued-", i), Input: domain.Submission{OperationID: fmt.Sprint("queued-", i), Text: fmt.Sprint("待发送消息 ", i)}})
						}
						v.Model.SetQueue(q)
						v.Model.QueueExpanded["s"] = true
					}
					v.Sync()
					ui.Frame()
					ui.Advance(time.Second)
					v.lists["s"].ScrollToEnd()
					ui.Advance(time.Second)
					ui.Click("消息输入")
					ui.Advance(time.Second)
					tick, ok := ui.Find("跳转到消息 93")
					if !ok {
						t.Fatal("latest message has no outline target")
					}
					dock, dockOK := ui.Find("会话底部面板")
					toolbar, toolbarOK := ui.Find("会话顶栏")
					rail, railOK := ui.Find("对话导航")
					saveNativeSkillImage(t, ui, fmt.Sprintf("outline-dock-dark-%v-height-%d-queue-%v.png", dark, height, queued))
					if !dockOK || !toolbarOK || !railOK {
						t.Fatal("missing fixed conversation surfaces")
					}
					if rail.Y < toolbar.Y+toolbar.H || rail.Y+rail.H > dock.Y || tick.Y+tick.H > dock.Y {
						t.Fatalf("latest marker is underneath a fixed surface: tick=%+v rail=%+v toolbar=%+v dock=%+v", tick, rail, toolbar, dock)
					}
					ui.MoveTo(n.Point{X: tick.X + 18, Y: tick.Y + tick.H/2})
					ui.Advance(400 * time.Millisecond)
					if v.outline.Hover != 92 {
						t.Fatal("latest marker exists but cannot be hovered", v.outline.Hover)
					}
					if !ui.Focused("消息输入") {
						t.Fatal("outline hover took composer focus")
					}
				})
			}
		}
	}
}

func TestConversationOutlineCentersInWindow(t *testing.T) {
	for _, count := range []int{9, 93} {
		for _, height := range []int{600, 900} {
			t.Run(fmt.Sprintf("count=%d/height=%d", count, height), func(t *testing.T) {
				_, ui := outlineHitUI(count)
				ui.SetDark(false)
				ui.Resize(1440, float32(height))
				ui.Advance(time.Second)
				rail, ok := ui.Find("对话导航")
				history, _ := ui.Find("对话记录")
				dock, _ := ui.Find("会话底部面板")
				saveNativeSkillImage(t, ui, fmt.Sprintf("center-count-%d-height-%d.png", count, height))
				if !ok || math.Abs(float64(rail.Y+rail.H/2-history.Y-history.H/2)) > 1 {
					t.Fatalf("outline is not centered in the window: rail=%+v history=%+v dock=%+v", rail, history, dock)
				}
				if rail.Y < history.Y+48 || rail.Y+rail.H > dock.Y {
					t.Fatal("centered outline overlaps a fixed surface", rail, dock)
				}
			})
		}
	}
}

func TestOutlineLastPromptStaysWithinNaturalScrollRange(t *testing.T) {
	for _, count := range []int{9, 120} {
		for _, reply := range []string{"", "简短的末尾回复。", strings.Repeat("A readable explanation.\n\n", 24)} {
			t.Run(fmt.Sprintf("count=%d/reply=%d", count, len(reply)), func(t *testing.T) {
				v, ui := outlineHitUI(count)
				ui.SetDark(false)
				d := v.Model.Details["s"]
				d.Items[len(d.Items)-1].Text = reply
				v.Model.Details["s"] = d
				v.Sync()
				v.lists["s"].ScrollTo(0, s.Start)
				ui.Frame()
				ui.Advance(time.Second)
				v.outline.List.ScrollToEnd()
				ui.Frame()
				frame := 0
				advance := func(d time.Duration) {
					if count != 9 || reply != "简短的末尾回复。" {
						ui.Advance(d)
						return
					}
					for elapsed := time.Duration(0); elapsed < d; elapsed += time.Second / 60 {
						saveNativeSkillImage(t, ui, fmt.Sprintf("motion-frame-%04d.png", frame))
						frame++
						ui.Advance(time.Second / 60)
					}
				}
				advance(time.Second)
				if e := ui.Click(fmt.Sprintf("跳转到消息 %d", count)); e != nil {
					t.Fatal(e)
				}
				advance(time.Second)
				marker := fmt.Sprintf("Prompt %d", count-1)
				before, ok := ui.Find(marker)
				if !ok {
					t.Fatal("last prompt was not revealed")
				}
				saveNativeSkillImage(t, ui, fmt.Sprintf("last-count-%d-reply-%d.png", count, len(reply)))
				ui.Scroll(n.Point{X: 900, Y: 350}, 0, -1)
				advance(time.Second)
				after, ok := ui.Find(marker)
				saveNativeSkillImage(t, ui, fmt.Sprintf("wheel-count-%d-reply-%d.png", count, len(reply)))
				if !ok || math.Abs(float64(after.Y-before.Y)) > 3 {
					t.Fatalf("a one-pixel scroll repairs an unreachable outline anchor: before=%+v after=%+v", before, after)
				}
			})
		}
	}
}
