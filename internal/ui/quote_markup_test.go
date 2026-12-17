package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/markup"
)

func TestSelectionQuoteStagesInlinePillAndLocatesSource(t *testing.T) {
	v := &View{Model: app.NewModel()}
	v.Model.WorkspaceID = "ws-1"
	v.Model.SessionID = "sess-1"
	v.Model.Details["sess-1"] = domain.SessionDetail{
		Session: domain.Session{ID: "sess-1", WorkspaceID: "ws-1"},
		Items: []domain.Item{
			{ID: "item-reply-1", Kind: "assistant", Text: "Use APFS copy-on-write via cp -cR to prewarm node_modules.", Final: true},
		},
	}

	v.quoteExcerptToComposer(quoteSelectionState{
		SessionID: "sess-1",
		ItemID:    "item-reply-1",
		Source:    "reply",
		Text:      "cp -cR to prewarm node_modules",
	})

	drafts := v.Model.Attachments[v.Model.DraftKey()]
	if len(drafts) != 1 {
		t.Fatalf("expected 1 quoted excerpt attachment, got %d", len(drafts))
	}
	if drafts[0].Attachment.Kind != domain.QuotedExcerptResource {
		t.Fatalf("expected QuotedExcerptResource, got %q", drafts[0].Attachment.Kind)
	}
	if drafts[0].Attachment.SourcePath != "item:item-reply-1" {
		t.Fatalf("unexpected sourcePath: %q", drafts[0].Attachment.SourcePath)
	}
	if !strings.HasPrefix(drafts[0].Attachment.Name, "引用：") {
		t.Fatalf("unexpected quote label: %q", drafts[0].Attachment.Name)
	}

	// Clicking the quote pill triggers highlight on the source item.
	v.locateQuotedItem("item-reply-1", drafts[0])
	if v.quoteHighlight == nil || v.quoteHighlight.ItemID != "item-reply-1" {
		t.Fatalf("expected quoteHighlight to target item-reply-1, got %+v", v.quoteHighlight)
	}
}

func TestImageMarkupCommitReplacesDraftAndKeepsNonDestructiveSidecar(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	baseBytes := buf.Bytes()

	v := &View{Model: app.NewModel()}
	v.Model.WorkspaceID = "ws-1"
	key := v.Model.DraftKey()
	origID := domain.NewID()
	v.Model.Attachments[key] = []app.DraftAttachment{{
		Attachment: domain.Attachment{ID: origID, Name: "shot.png", MIME: "image/png", Size: int64(len(baseBytes))},
		Ready:      true,
	}}

	doc := markup.NewDocument(origID)
	doc.Annotations = append(doc.Annotations, markup.Annotation{
		ID:         "step-1",
		Tool:       markup.ToolStep,
		Color:      markup.Palette[0],
		Points:     []markup.Point{{X: 0.5, Y: 0.5}},
		StepNumber: 1,
	})
	ed := &imageMarkupEditorState{
		DraftKey:     key,
		AttachmentID: origID,
		BaseBytes:    baseBytes,
		BaseName:     "shot.png",
		Doc:          doc,
	}
	v.imageMarkupModal = ed
	v.commitImageMarkup(ed)

	if v.imageMarkupModal != nil {
		t.Fatalf("expected markup modal to close after commit, error=%q", ed.Error)
	}
	updated := v.Model.Attachments[key]
	if len(updated) != 1 || updated[0].Attachment.ID == origID {
		t.Fatalf("expected rasterized attachment to replace original ID %q, got %+v", origID, updated)
	}
	if updated[0].Ready {
		t.Fatal("expected re-rasterized image attachment to be marked Ready=false for upload")
	}
	sc := v.imageMarkups[updated[0].Attachment.ID]
	if sc == nil || !bytes.Equal(sc.BaseBytes, baseBytes) || len(sc.Doc.Annotations) != 1 {
		t.Fatalf("expected non-destructive sidecar preserved for re-editing, got %+v", sc)
	}
}

func TestSelectionQuoteOverlayAlignsWithActualSelectedTextAndTracksScroll(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.Snapshot.DeviceID = "dev-local"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "ws-1", DeviceID: "dev-local", Name: "Shioji"}}
	m.Snapshot.Sessions = []domain.Session{{ID: "s-sel", WorkspaceID: "ws-1", Title: "Selection Test", Status: domain.ExecutionIdle}}
	m.WorkspaceID = "ws-1"
	m.SessionID = "s-sel"
	longReply := strings.Join([]string{
		"第一段顶部摘要说明，用于拉开整条回复的高度，避免选区位于回复顶部附近。",
		"第二段补充上下文细节，包含多行布局信息与界面缩放坐标的参考基准。",
		"第三段继续增加段落间距，让第四段位于距离回复顶部超过一百像素的位置。",
		"第四段目标选区文本 alpha-selection-target 用于验证浮层紧贴实际选中位置。",
		strings.Repeat("第五段额外填充内容用于让会话列表可滚动并验证滚动后的选区浮层跟踪效果。\n\n", 18),
	}, "\n\n")
	m.Details["s-sel"] = domain.SessionDetail{
		Session:       m.Snapshot.Sessions[0],
		HistoryLoaded: true,
		Items: []domain.Item{
			{ID: "u-1", Kind: "user", Text: "检查选区浮层位置", Final: true},
			{ID: "a-1", Kind: "assistant", Text: longReply, Final: true},
		},
	}

	v := New(m, nil, "")
	tester := n.NewTester(v.View, 1100, 760)
	tester.Advance(200 * time.Millisecond)

	// Scroll to top so paragraphs 1..4 are visible and the list has room to scroll.
	if list := v.lists["s-sel"]; list != nil {
		list.JumpToTop()
	}
	tester.Advance(100 * time.Millisecond)

	// Locate the fourth paragraph text box (far below the reply top).
	targetPara, ok := tester.Find("第四段目标选区文本 alpha-selection-target 用于验证浮层紧贴实际选中位置。")
	if !ok {
		t.Fatalf("expected fourth paragraph in transcript")
	}
	firstPara, ok := tester.Find("第一段顶部摘要说明，用于拉开整条回复的高度，避免选区位于回复顶部附近。")
	if !ok {
		t.Fatalf("expected first paragraph in transcript")
	}
	if targetPara.Y-firstPara.Y < 80 {
		t.Fatalf("expected fourth paragraph far below first paragraph: first=%+v target=%+v", firstPara, targetPara)
	}

	// Drag-select a substring inside the fourth paragraph.
	dragY := targetPara.Y + targetPara.H/2
	dragStartX := targetPara.X + 80
	dragEndX := min(targetPara.X+targetPara.W-20, dragStartX+220)
	tester.Drag(n.Point{X: dragStartX, Y: dragY}, n.Point{X: dragEndX, Y: dragY})
	tester.Advance(180 * time.Millisecond)

	if v.quoteSelection == nil {
		tester.Key(n.Cmd, n.KeyC)
		t.Fatalf("expected quoteSelection to activate after drag selection; first=%+v target=%+v drag=(%.1f..%.1f, %.1f) clip=%q", firstPara, targetPara, dragStartX, dragEndX, dragY, tester.Clipboard())
	}
	bar, ok := tester.Find("选区操作")
	if !ok {
		t.Fatalf("expected floating selection quote overlay to appear (quoteSelection=%+v)", v.quoteSelection)
	}
	selRect := v.quoteSelection.TopLine
	if selRect.W <= 0 || selRect.H <= 0 {
		t.Fatalf("expected non-empty TopLine selection rect, got %+v", selRect)
	}
	// The bar must sit directly above the selected line, NOT near the reply's first paragraph.
	wantY := selRect.Y - bar.H - 8
	if math.Abs(float64(bar.Y-wantY)) > 4 {
		t.Fatalf("selection bar Y offset from actual selection: bar=%+v sel=%+v wantY=%.1f firstPara=%+v", bar, selRect, wantY, firstPara)
	}
	barCenterX := bar.X + bar.W/2
	selCenterX := selRect.X + selRect.W/2
	if math.Abs(float64(barCenterX-selCenterX)) > 16 {
		t.Fatalf("selection bar X center offset from actual selection: bar=%+v sel=%+v (barCenter=%.1f selCenter=%.1f)", bar, selRect, barCenterX, selCenterX)
	}

	// Scroll the transcript down and verify the floating bar tracks the scrolled text.
	tester.Scroll(n.Point{X: targetPara.X + 100, Y: targetPara.Y + 10}, 0, 48)
	tester.Advance(100 * time.Millisecond)
	targetAfterScroll, ok := tester.Find("第四段目标选区文本 alpha-selection-target 用于验证浮层紧贴实际选中位置。")
	if !ok {
		t.Fatalf("expected fourth paragraph still visible after small scroll")
	}
	barAfterScroll, ok := tester.Find("选区操作")
	if !ok {
		t.Fatalf("expected selection bar still visible after small scroll")
	}
	scrollDelta := targetAfterScroll.Y - targetPara.Y
	barDelta := barAfterScroll.Y - bar.Y
	if math.Abs(float64(scrollDelta)) < 10 {
		t.Fatalf("expected scroll to move fourth paragraph (delta=%.1f)", scrollDelta)
	}
	if math.Abs(float64(barDelta-scrollDelta)) > 4 {
		t.Fatalf("selection bar did not track scroll: scrollDelta=%.1f barDelta=%.1f (before=%+v after=%+v)", scrollDelta, barDelta, bar, barAfterScroll)
	}

	// Clicking "引用" inside the floating bar must stage the selected excerpt into the composer.
	tester.Key(n.Cmd, n.KeyC)
	selected := strings.TrimSpace(tester.Clipboard())
	if err := tester.Click("引用选中内容到输入框"); err != nil {
		t.Fatalf("click quote button failed: %v", err)
	}
	tester.Advance(80 * time.Millisecond)
	drafts := v.Model.Attachments[v.Model.DraftKey()]
	if len(drafts) != 1 || drafts[0].Attachment.Kind != domain.QuotedExcerptResource {
		t.Fatalf("expected 1 staged quoted excerpt after clicking quote button, got %+v", drafts)
	}
	if got := v.quoteExcerptText(drafts[0].Attachment, m.WorkspaceID); selected == "" || got != selected {
		t.Fatalf("quoted %q, want the selected text %q", got, selected)
	}
}

func TestSelectionQuoteSingleCharacterAndReselection(t *testing.T) {
	m := layoutModel()
	const text = "这是选区测试"
	m.Details["s"].Items[0].Text = text
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1100, 720)
	defer ui.Close()
	ui.Advance(time.Second)
	r, ok := ui.Find(text)
	if !ok {
		t.Fatal("missing reply")
	}
	point := func(x float32) n.Point { return n.Point{X: r.X + x, Y: r.Center().Y} }
	ui.Drag(point(1), point(15))
	ui.Advance(200 * time.Millisecond)
	if err := ui.Click("复制选中内容"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(200 * time.Millisecond)
	if ui.Clipboard() != "这" || ui.HasText("选区操作") {
		t.Fatal("expected only the selected character and a dismissed toolbar", ui.Clipboard())
	}
	ui.Drag(point(1), point(60))
	ui.Advance(200 * time.Millisecond)
	if !ui.HasText("选区操作") {
		t.Fatal("missing toolbar on new selection")
	}
	ui.Press(point(15), 0)
	ui.MoveTo(point(60))
	ui.Advance(200 * time.Millisecond)
	if ui.HasText("选区操作") {
		t.Fatal("toolbar visible during selection")
	}
	ui.Release(point(60))
	ui.Advance(200 * time.Millisecond)
	if !ui.HasText("选区操作") {
		t.Fatal("toolbar missing after release")
	}
	ui.ClickAt(point(1))
	ui.Advance(200 * time.Millisecond)
	if ui.HasText("选区操作") {
		t.Fatal("toolbar survived clearing the selection")
	}
}

func TestSelectionQuoteFollowsVisibleTextUntilUnmount(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := range 100 {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint(i), Kind: "assistant", Text: fmt.Sprintf("这是第 %03d 段会话文字。", i), Final: true})
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1080, 660)
	defer ui.Close()
	settle := func() { ui.Advance(250 * time.Millisecond); ui.Frame() }
	settle()
	list := v.lists["s"]
	list.ScrollTo(51, style.Center)
	settle()
	target := d.Items[50].Text
	selectText := func() {
		r, ok := ui.Find(target)
		if !ok {
			t.Fatal("missing target reply")
		}
		ui.Drag(n.Point{X: r.X + 1, Y: r.Center().Y}, n.Point{X: r.X + 110, Y: r.Center().Y})
		settle()
		if !ui.HasText("选区操作") || v.quoteSelection == nil {
			t.Fatal("expected toolbar after selection")
		}
	}
	selectText()
	dock, ok := ui.Find("会话底部面板")
	if !ok {
		t.Fatal("missing composer dock")
	}
	for _, y := range []float32{12, dock.Y + 28} {
		r, _ := ui.Find(target)
		start := list.scroll.Y()
		list.scroll.ScrollTo(0, start+r.Y-y)
		settle()
		if ui.HasText("选区操作") {
			t.Errorf("toolbar visible with text covered at Y=%.1f", y)
		}
		list.scroll.ScrollTo(0, start)
		settle()
		if !ui.HasText("选区操作") {
			t.Fatal("toolbar did not follow the still-mounted selection back")
		}
	}
	for _, action := range []string{"scroll", "escape", "focus composer"} {
		selectText()
		want := v.quoteSelection.Text
		if action == "escape" {
			ui.Key(0, n.KeyEscape)
			settle()
		}
		list.JumpToTop()
		settle()
		if ui.HasText(target) {
			t.Fatal("target row still mounted")
		}
		if ui.HasText("选区操作") || v.quoteSelection != nil {
			t.Errorf("%s: stale actions after row unmounted", action)
		}
		if action == "focus composer" {
			if err := ui.Click("消息输入"); err != nil {
				t.Fatal(err)
			}
		}
		list.ScrollTo(51, style.Center)
		settle()
		if !ui.HasText(target) || ui.HasText("选区操作") || v.quoteSelection != nil {
			t.Errorf("%s: expected remounted text without stale actions", action)
		}
		if action == "scroll" {
			ui.Key(n.Cmd, n.KeyC)
			if ui.Clipboard() != want {
				t.Fatalf("lost native selection after remount: got %q, want %q", ui.Clipboard(), want)
			}
		}
	}
}

func TestSelectionQuoteDismissedOnFocusLeave(t *testing.T) {
	for _, action := range []string{"drag window", "focus composer", "blur window"} {
		t.Run(action, func(t *testing.T) {
			v := New(layoutModel(), nil, "")
			ui := n.NewTester(v.View, 1240, 820)
			defer ui.Close()
			ui.Advance(time.Second)
			r, ok := ui.Find("Aligned reply")
			if !ok {
				t.Fatal("missing reply")
			}
			y := r.Y + r.H/2
			ui.Drag(n.Point{X: r.X + 2, Y: y}, n.Point{X: r.X + 64, Y: y})
			ui.Advance(200 * time.Millisecond)
			if _, ok := ui.Find("选区操作"); !ok || v.quoteSelection == nil {
				t.Fatal("missing selection toolbar")
			}
			switch action {
			case "drag window":
				start := n.Point{X: 750, Y: 30}
				ui.Press(start, 0)
				if ui.WindowDrags() != 1 {
					t.Fatal("title bar press did not start window drag")
				}
				// The system can take over the drag without sending a release.
			case "focus composer":
				if err := ui.Click("消息输入"); err != nil {
					t.Fatal(err)
				}
			case "blur window":
				ui.SetFocused(false)
			}
			ui.Advance(200 * time.Millisecond)
			if _, ok := ui.Find("选区操作"); ok || v.quoteSelection != nil {
				t.Fatalf("selection toolbar survived focus loss: visible=%v, selection=%v", ok, v.quoteSelection != nil)
			}
		})
	}
}

func TestSelectionQuoteDismissedWhenLeavingConversation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		secondary   bool
		leave, back func(*View)
	}{
		{"home", false, (*View).home, func(v *View) { v.navigateSession("s", "w") }},
		{"switch", false, func(v *View) { v.navigateSession("other", "w") }, func(v *View) { v.navigateSession("s", "w") }},
		{"archive", false, (*View).openArchive, (*View).closeArchive},
		{"close secondary", true, (*View).closeParallel, func(v *View) { v.openParallel("other") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := parallelModel()
			reply := "Aligned reply"
			if tc.secondary {
				m.SecondarySessionID = "other"
				reply = "Independent response"
			}
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1440, 800)
			ui.Advance(time.Second)
			pane := v
			if tc.secondary {
				pane = v.secondary
			}
			r, ok := ui.Find(reply)
			if !ok {
				t.Fatal("missing reply")
			}
			y := r.Y + r.H/2
			ui.Drag(n.Point{X: r.X + 2, Y: y}, n.Point{X: r.X + 64, Y: y})
			ui.Advance(200 * time.Millisecond)
			if _, ok := ui.Find("选区操作"); !ok || pane.quoteSelection == nil {
				t.Fatal("missing selection toolbar after drag")
			}

			tc.leave(v)
			ui.Advance(time.Second)
			if _, ok := ui.Find("选区操作"); ok || pane.quoteSelection != nil {
				t.Fatalf("selection survived navigation: toolbar=%v selection=%+v", ok, pane.quoteSelection)
			}
			tc.back(v)
			ui.Advance(time.Second)
			if _, ok := ui.Find(reply); !ok {
				t.Fatal("did not return to the selected conversation")
			}
			if _, ok := ui.Find("选区操作"); ok || pane.quoteSelection != nil {
				t.Fatal("selection toolbar reopened on return")
			}
		})
	}
}

func TestPlaceSelectionQuoteBarFlipsBelowNearTopAndHidesOffscreen(t *testing.T) {
	vp := n.Rect{X: 260, Y: 56, W: 800, H: 600}
	barW, barH := float32(132), float32(30)

	// Selection near the top of the viewport cannot fit above -> must flip below bottomLine without overlapping it.
	nearTop := n.Rect{X: 420, Y: 68, W: 140, H: 20}
	x, y, vis := placeSelectionQuoteBar(nearTop, nearTop, nearTop, vp, 1100, 760, barW, barH)
	if !vis {
		t.Fatalf("expected near-top selection bar to be visible")
	}
	if y < nearTop.Y+nearTop.H+6 {
		t.Fatalf("expected bar to flip cleanly below near-top selection: barY=%.1f selBottom=%.1f", y, nearTop.Y+nearTop.H)
	}
	if math.Abs(float64((x+barW/2)-(nearTop.X+nearTop.W/2))) > 1 {
		t.Fatalf("expected bar horizontally centered on selection: barX=%.1f sel=%+v", x, nearTop)
	}

	// Selection scrolled completely above viewport -> must hide.
	offTop := n.Rect{X: 420, Y: 10, W: 140, H: 20}
	_, _, vis = placeSelectionQuoteBar(offTop, offTop, offTop, vp, 1100, 760, barW, barH)
	if vis {
		t.Fatalf("expected bar to hide when selection is scrolled above viewport")
	}
}
