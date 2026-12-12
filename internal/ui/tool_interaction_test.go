package ui

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func toolHistoryModelItems() []domain.Item {
	var items []domain.Item
	for i := 0; i < 24; i++ {
		items = append(items, domain.Item{ID: fmt.Sprint(i), Kind: "assistant", Text: "Earlier conversation paragraph."})
	}
	for i := 0; i < 8; i++ {
		items = append(items, domain.Item{ID: fmt.Sprint("tool", i), TurnID: "t", Kind: "tool", Name: fmt.Sprint("command ", i), Text: "output\nsecond line\nthird line"})
	}
	return append(items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "Finished."})
}

func copyFrame(ui *n.Tester) *image.RGBA {
	im := ui.Image()
	copy := image.NewRGBA(im.Bounds())
	copy.Pix = append(copy.Pix[:0], im.Pix...)
	return copy
}

func TestToolHoverOnlyChangesText(t *testing.T) {
	const label = "1 次工具调用"
	for _, dark := range []bool{false, true} {
		m := layoutModel()
		d := m.Details["s"]
		d.Items = []domain.Item{{ID: "tool", TurnID: "t", Kind: "tool", Name: "command"}, {ID: "reply", TurnID: "t", Kind: "assistant", Text: "Done"}}
		d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, 1440, 900)
		ui.SetDark(dark)
		r, _ := ui.Find(label)
		before := copyFrame(ui)
		ui.MoveTo(n.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		ui.Advance(180 * time.Millisecond)
		after := ui.Image()
		x, y := int(r.X+r.W/2), int(r.Y+2)
		if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
			t.Fatalf("%s still paints a hover background (dark=%v)", label, dark)
		}
		changed := false
		for y := int(r.Y + 4); y < int(r.Y+r.H-3); y++ {
			for x := int(r.X + 20); x < int(r.X+110) && x < int(r.X+r.W-4); x++ {
				changed = changed || before.RGBAAt(x, y) != after.RGBAAt(x, y)
			}
		}
		if !changed {
			t.Fatalf("%s text has no hover contrast change (dark=%v)", label, dark)
		}
	}
}

func TestWorkspaceHeadingOmitsSidebarWorkspaceCreationButton(t *testing.T) {
	ui := n.NewTester(New(layoutModel(), nil, "").View, 1440, 900)
	if _, ok := ui.Find("创建工作区"); ok {
		t.Fatal("sidebar still exposes a workspace creation plus button")
	}
	r, _ := ui.Find("Example")
	ui.MoveTo(n.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	ui.Advance(180 * time.Millisecond)
	if ui.HasText("在 Example 新建会话") {
		t.Fatal("workspace name still exposes its own plus button")
	}
}

func TestToolDisclosureKeepsClickedHeadingInPlace(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		m := layoutModel()
		d := m.Details["s"]
		d.Items = toolHistoryModelItems()
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, 1440, 700)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		before, _ := ui.Find("8 次工具调用")
		if err := ui.Click("8 次工具调用"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(40 * time.Millisecond)
		mid, midOK := ui.Find("8 次工具调用")
		ui.Advance(180 * time.Millisecond)
		opened, openedOK := ui.Find("8 次工具调用")
		if !midOK || !openedOK {
			t.Fatalf("heading disappeared while opening: reduced=%v mid=%+v opened=%+v", reduced, mid, opened)
		}
		if !(opened.Y < before.Y-20 && opened.Y >= transcriptStartInset-1) {
			t.Fatalf("lower disclosure did not clamped-reveal its tools: reduced=%v before=%+v opened=%+v", reduced, before, opened)
		}
		if !reduced && !(mid.Y < before.Y-1 && mid.Y > opened.Y+1) {
			t.Fatalf("clamped reveal did not glide smoothly: before=%+v mid=%+v opened=%+v", before, mid, opened)
		}
		if reduced && math.Abs(float64(mid.Y-opened.Y)) > .5 {
			t.Fatalf("reduced-motion reveal did not settle immediately: mid=%+v opened=%+v", mid, opened)
		}
		if err := ui.Click("8 次工具调用"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(220 * time.Millisecond)
		closed, ok := ui.Find("8 次工具调用")
		if !ok || math.Abs(float64(closed.Y-before.Y)) > .5 {
			t.Fatalf("collapsing did not return heading cleanly within content bounds: reduced=%v before=%+v closed=%+v", reduced, before, closed)
		}
	}
}

func TestPopoverActuallyExpandsFromItsTrigger(t *testing.T) {
	m := layoutModel()
	m.Readiness.Permissions = []string{"read-only", "default"}
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	trigger, _ := ui.Find("权限")
	baseline := copyFrame(ui)
	if err := ui.Click("权限"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(40 * time.Millisecond)
	entering, _ := ui.Find("菜单选项")
	ui.Advance(180 * time.Millisecond)
	settled, _ := ui.Find("菜单选项")
	if entering.W >= settled.W-.5 {
		t.Fatalf("popover has no expansion: entering=%+v settled=%+v", entering, settled)
	}
	if math.Abs(float64(entering.W/settled.W-entering.H/settled.H)) > .01 {
		t.Fatal("popover is squeezed into a different shape on entrance", entering, settled)
	}
	ex, ey := entering.X+entering.W/2, entering.Y+entering.H/2
	sx, sy := settled.X+settled.W/2, settled.Y+settled.H/2
	tx, ty := trigger.X+trigger.W/2, trigger.Y+trigger.H/2
	if (ex-sx)*(tx-sx)+(ey-sy)*(ty-sy) <= 1 {
		t.Fatalf("popover does not originate at its trigger: trigger=%+v entering=%+v settled=%+v", trigger, entering, settled)
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(40 * time.Millisecond)
	differences := func() int {
		count := 0
		frame := ui.Image()
		for y := int(settled.Y + 2); y < int(settled.Y+settled.H-2); y++ {
			for x := int(settled.X + 2); x < int(settled.X+settled.W-2); x++ {
				if frame.RGBAAt(x, y) != baseline.RGBAAt(x, y) {
					count++
				}
			}
		}
		return count
	}
	if differences() == 0 {
		t.Fatal("popover disappears immediately instead of animating its exit")
	}
	ui.Advance(180 * time.Millisecond)
	if differences() != 0 {
		t.Fatal("popover exit leaves stale content")
	}
}

func TestToolGroupActuallyAnimatesBothDirections(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = toolHistoryModelItems()[24:]
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	if err := ui.Click("8 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(40 * time.Millisecond)
	entering, _ := ui.Find("command 0")
	ui.Advance(180 * time.Millisecond)
	settled, _ := ui.Find("command 0")
	if entering.Y >= settled.Y-.5 {
		t.Fatalf("tools have no content entrance transition: entering=%+v settled=%+v", entering, settled)
	}
	if err := ui.Click("8 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(40 * time.Millisecond)
	if !ui.HasText("command 7") {
		t.Fatal("tool content disappears before its exit animation")
	}
	ui.Advance(180 * time.Millisecond)
	if ui.HasText("command 0") {
		t.Fatal("tool content remains after collapse completed")
	}
}

func TestToolDisclosureCanReverseAndUserScrollReleasesAnchor(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = toolHistoryModelItems()
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 700)
	if err := ui.Click("8 次工具调用"); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Advance(60 * time.Millisecond)
	ui.Frame()
	key := "tool-group:s/tool0"
	prev := v.toolMotions[key]
	if err := ui.Click("8 次工具调用"); err != nil {
		t.Fatal(err)
	}
	before, _ := prev.sample(ui.Now())
	after, _ := v.toolMotions[key].sample(ui.Now())
	if math.Abs(float64(before-after)) > .001 {
		t.Fatalf("reversing tool disclosure restarted its animation: %v -> %v", before, after)
	}
	ui.Advance(40 * time.Millisecond)
	ui.Frame()
	if err := ui.Click("8 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(180 * time.Millisecond)
	heading, _ := ui.Find("8 次工具调用")
	ui.Scroll(n.Point{X: 1300, Y: 400}, 0, -80)
	ui.Frame()
	moved, ok := ui.Find("8 次工具调用")
	if !ok || math.Abs(float64(moved.Y-heading.Y)) < 5 {
		t.Fatalf("the disclosure anchor prevents user scrolling: before=%+v after=%+v", heading, moved)
	}
}

func TestToolDisclosureHeightContinuouslyMovesFollowingText(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "a", Kind: "tool", TurnID: "t", Name: "first", Text: "one\ntwo\nthree"},
		{ID: "b", Kind: "tool", TurnID: "t", Name: "second", Text: "one\ntwo\nthree"},
		{ID: "reply", Kind: "assistant", TurnID: "t", Text: "Following reply"},
	}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	closed, _ := ui.Find("Following reply")
	heading, _ := ui.Find("2 次工具调用")
	ui.Click("2 次工具调用")
	initial, _ := ui.Find("Following reply")
	if math.Abs(float64(initial.Y-closed.Y)) > .5 {
		t.Fatalf("following text jumps to expanded height before animation: %v -> %v", closed.Y, initial.Y)
	}
	ui.Advance(40 * time.Millisecond)
	middle, _ := ui.Find("Following reply")
	ui.Advance(140 * time.Millisecond)
	opened, _ := ui.Find("Following reply")
	if middle.Y <= closed.Y+.5 || middle.Y >= opened.Y-.5 {
		t.Fatalf("following text does not track intermediate content height: closed=%v middle=%v open=%v", closed.Y, middle.Y, opened.Y)
	}
	ui.Click("2 次工具调用")
	initial, _ = ui.Find("Following reply")
	if math.Abs(float64(initial.Y-opened.Y)) > .5 {
		t.Fatal("following text jumps at the start of collapse")
	}
	ui.Advance(40 * time.Millisecond)
	middle, _ = ui.Find("Following reply")
	if middle.Y <= closed.Y+.5 || middle.Y >= opened.Y-.5 {
		t.Fatalf("following text does not track collapsing content: %+v", middle)
	}
	ui.Advance(140 * time.Millisecond)
	final, _ := ui.Find("Following reply")
	finalHeading, _ := ui.Find("2 次工具调用")
	if math.Abs(float64(final.Y-closed.Y)) > .5 || math.Abs(float64(finalHeading.Y-heading.Y)) > .5 {
		t.Fatalf("disclosure does not restore its layout / anchored heading: reply=%+v heading=%+v", final, finalHeading)
	}
}

func TestToolGroupCollapseRetracesOpening(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "a", Kind: "tool", TurnID: "t", Name: "First command", Final: true, Status: "completed"},
		{ID: "b", Kind: "tool", TurnID: "t", Name: "Second command", Final: true, Status: "completed"},
		{ID: "reply", Kind: "assistant", TurnID: "t", Text: "Following reply", Final: true},
	}
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	click := func() {
		t.Helper()
		if err := ui.Click("2 次工具调用"); err != nil {
			t.Fatal(err)
		}
	}
	progress := func() float32 {
		t.Helper()
		ui.Render()
		// The list uses this value to clip and reposition the tool rows.
		// Unmeasured rows can have different estimated heights on first open.
		reveals := v.lists["s"].reveals.Get()
		if len(reveals) != 1 {
			t.Fatalf("expected one tool reveal while animating, got %v", reveals)
		}
		return reveals[0].Progress
	}
	click()
	// Advance(d) adds a trailing 16ms Frame, so 24ms -> 40ms (0.25 of 160ms)
	// and +64ms -> 120ms (0.75 of 160ms), exact symmetric points on the curve.
	ui.Advance(24 * time.Millisecond)
	openingEarly := progress()
	ui.Advance(64 * time.Millisecond)
	openingLate := progress()
	ui.Advance(80 * time.Millisecond)
	if !(0 < openingEarly && openingEarly < openingLate && openingLate < 1) {
		t.Fatalf("opening did not progress through intermediate values: %v, %v", openingEarly, openingLate)
	}
	click()
	ui.Advance(24 * time.Millisecond)
	closingEarly := progress()
	saveNativeSkillImage(t, ui, "tool-group-collapse-40ms.png")
	ui.Advance(64 * time.Millisecond)
	closingLate := progress()
	if math.Abs(float64(closingEarly-openingLate)) > .001 || math.Abs(float64(closingLate-openingEarly)) > .001 {
		t.Fatalf("closing progress %v, %v must match opening in reverse order %v, %v", closingEarly, closingLate, openingLate, openingEarly)
	}
}

func TestToolDisclosureFooterFollowsContentHeight(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "a", Kind: "tool", TurnID: "t", Name: "first", Text: "one\ntwo"}, {ID: "b", Kind: "tool", TurnID: "t", Name: "second", Text: "one\ntwo"}}
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	closed, _ := ui.Find("回复信息")
	ui.Click("2 次工具调用")
	initial, ok := ui.Find("回复信息")
	if !ok || math.Abs(float64(initial.Y-closed.Y)) > .5 {
		t.Fatalf("footer disappears or jumps when disclosure begins: closed=%+v initial=%+v", closed, initial)
	}
	ui.Advance(40 * time.Millisecond)
	middle, _ := ui.Find("回复信息")
	ui.Advance(140 * time.Millisecond)
	opened, _ := ui.Find("回复信息")
	if middle.Y <= closed.Y+.5 || middle.Y >= opened.Y-.5 {
		t.Fatalf("footer does not track the content's visible height: closed=%v middle=%v open=%v", closed.Y, middle.Y, opened.Y)
	}
}

func TestLargeToolDisclosureKeepsHiddenRowsVirtualized(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	for i := 0; i < 10000; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("call", i), TurnID: "t", Kind: "tool", Name: fmt.Sprint("large command ", i), Text: "result\nmore result", Status: "completed", Final: true})
	}
	d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "After large group"})
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	const heading = "10000 次工具调用"
	if err := ui.Click(heading); err != nil {
		t.Fatal(err)
	}
	textLabelCount := func() int {
		count := 0
		for _, label := range ui.Texts() {
			// Inline decorative glyphs are RichText object replacements,
			// not additional history labels or mounted tool rows.
			if label != "\uFFFC" {
				count++
			}
		}
		return count
	}
	for _, delay := range []time.Duration{0, 40, 140} {
		ui.Advance(delay * time.Millisecond)
		if got := textLabelCount(); got > 150 {
			t.Fatalf("tool disclosure mounted hidden history: %d visible labels", got)
		}
	}
	if err := ui.Click(heading); err != nil {
		t.Fatal(err)
	}
	for _, delay := range []time.Duration{0, 140, 40} {
		ui.Advance(delay * time.Millisecond)
		if got := textLabelCount(); got > 150 {
			t.Fatalf("tool collapse mounted its hidden suffix: %d visible labels", got)
		}
	}
}

func largeToolDisclosureModel(count int) *View {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < count; i++ {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("call", i), TurnID: "t", Kind: "tool", Presentation: "command", Name: fmt.Sprint("large command ", i), Text: "result", Status: "completed", Final: true})
	}
	d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "After large group", Final: true})
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	m.Details["s"] = d
	return New(m, nil, "")
}

func TestLargeToolDisclosureAnimatesTheVisibleViewport(t *testing.T) {
	for _, count := range []int{200, 2000, 10000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			v := largeToolDisclosureModel(count)
			ui := n.NewTester(v.View, 1440, 900)
			ui.Advance(time.Second)
			label := fmt.Sprintf("%d 次工具调用", count)
			heading, _ := ui.Find(label)
			if err := ui.Click(label); err != nil {
				t.Fatal(err)
			}
			ui.Advance(40 * time.Millisecond)
			opening, ok := ui.Find("After large group")
			ui.Advance(20 * time.Millisecond)
			ui.Render()
			later, laterOK := ui.Find("After large group")
			if !ok || !laterOK || later.Y <= opening.Y+1 {
				t.Fatal("large expansion skips the visible transition", opening, later)
			}
			key := "tool-group:s/call0"
			prev := v.toolMotions[key]
			if err := ui.Click(label); err != nil {
				t.Fatal(err)
			}
			if prev != nil && v.toolMotions[key] != nil {
				before, _ := prev.sample(ui.Now())
				after, _ := v.toolMotions[key].sample(ui.Now())
				if math.Abs(float64(before-after)) > .001 {
					t.Fatalf("reversing the large disclosure jumped curve: %v -> %v", before, after)
				}
			}
			reversed, _ := ui.Find("After large group")
			if reversed.Y < later.Y-.5 || reversed.Y-later.Y > (later.Y-opening.Y)*2+1 {
				t.Fatal("reversing the large disclosure jumps", later, reversed)
			}
			ui.Advance(20 * time.Millisecond)
			back, ok := ui.Find("After large group")
			if !ok || back.Y >= reversed.Y-1 {
				t.Fatal("reversal does not begin shrinking immediately", reversed, back)
			}
			ui.Click(label)
			ui.Advance(time.Second)
			if err := ui.Click(label); err != nil {
				t.Fatal(err)
			}
			// Sample the same visible part of the curve as the opening above.
			// Advance(d) adds a trailing 16ms Frame, so 84ms -> 100ms and +4ms -> 120ms.
			ui.Advance(84 * time.Millisecond)
			ui.Render()
			middle, ok := ui.Find("After large group")
			if !ok {
				t.Fatal("large collapse did not reveal the following text at the mirrored opening position")
			}
			ui.Advance(4 * time.Millisecond)
			ui.Render()
			next, ok := ui.Find("After large group")
			if !ok || next.Y >= middle.Y-1 {
				t.Fatal("following text does not move continuously", middle, next)
			}
			ui.Advance(time.Second)
			end, _ := ui.Find("After large group")
			after, _ := ui.Find(label)
			if end.Y >= next.Y-1 || math.Abs(float64(after.Y-heading.Y)) > .5 {
				t.Fatal("collapse snaps or loses its heading anchor", middle, next, end, heading, after)
			}
		})
	}
}

func TestStableToolTranscriptDoesNotReallocateCommandKeys(t *testing.T) {
	v := largeToolDisclosureModel(2000)
	items := v.Model.Details["s"].Items
	v.transcriptRows(items)
	allocations := testing.AllocsPerRun(3, func() { v.transcriptRows(items) })
	if allocations > 50 {
		t.Fatalf("unchanged command history allocates per command on every animation frame: %.0f allocations", allocations)
	}
}

func BenchmarkLargeToolDisclosure(b *testing.B) {
	for _, count := range []int{20, 2000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			v := largeToolDisclosureModel(count)
			ui := n.NewTester(v.View, 1440, 900)
			ui.Advance(time.Second)
			label := fmt.Sprintf("%d 次工具调用", count)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				ui.Click(label)
				ui.Advance(180 * time.Millisecond)
				ui.Click(label)
				ui.Advance(180 * time.Millisecond)
			}
		})
	}
}

func TestUnequalToolHeightsDoNotReverseFollowingTextDuringExpansion(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "a", Kind: "tool", TurnID: "t", Name: "tall output", Text: strings.Repeat("line\n", 20)},
		{ID: "b", Kind: "tool", TurnID: "t", Name: "short output"},
		{ID: "reply", Kind: "assistant", TurnID: "t", Text: "Following reply"},
	}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	previous, _ := ui.Find("Following reply")
	ui.Click("2 次工具调用")
	for i := 0; i < 9; i++ {
		ui.Advance(20 * time.Millisecond)
		ui.Frame()
		current, _ := ui.Find("Following reply")
		if current.Y < previous.Y-.5 {
			t.Fatalf("measuring unequal tool rows reversed expansion: %v -> %v", previous.Y, current.Y)
		}
		previous = current
	}
}

func TestToolCollapseAfterScrollingToEndDoesNotLeaveReadingSpace(t *testing.T) {
	for _, scrollBack := range []float32{0, -40} {
		for _, reduced := range []bool{false, true} {
			t.Run(fmt.Sprint(reduced, "/", scrollBack), func(t *testing.T) {
				m := layoutModel()
				d := m.Details["s"]
				d.Items = toolHistoryModelItems()[:26]
				d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "Final reply"})
				m.Details["s"] = d
				v := New(m, nil, "")
				ui := n.NewTester(v.View, 1440, 900)
				ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
				v.Sync()
				ui.Advance(time.Second)
				closed, _ := ui.Find("Final reply")
				if err := ui.Click("2 次工具调用"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
				ui.Scroll(n.Point{X: 1300, Y: 400}, 0, 2000)
				ui.Frame()
				ui.Advance(time.Second)
				if !v.lists["s"].FollowingEnd() {
					t.Fatal("fixture did not reach the end")
				}
				if scrollBack != 0 {
					ui.Scroll(n.Point{X: 1300, Y: 400}, 0, scrollBack)
					ui.Frame()
				}
				if err := ui.Click("2 次工具调用"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
				after, ok := ui.Find("Final reply")
				if !ok || math.Abs(float64(after.Y-closed.Y)) > 1 {
					t.Fatalf("collapse leaves trailing reading space instead of retaining the latest reply: before=%+v after=%+v", closed, after)
				}
			})
		}
	}
}
