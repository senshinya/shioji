package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func liveCompletionModel() *View {
	m := layoutModel()
	m.Snapshot.Sessions[0].Status = "running"
	d := m.Details["s"]
	d.Session.Status = "running"
	d.Items = []domain.Item{{ID: "question", TurnID: "t", Kind: "user", Text: "Explain rotation.", Final: true}, {ID: "live", TurnID: "t", Kind: "assistant", Text: "Prefix."}}
	d.Turns = []domain.Turn{{ID: "t", Status: "running"}}
	m.Details["s"] = d
	return New(m, nil, "")
}

func sidebarMark(ui *n.Tester) *image.RGBA { return sidebarMarkFor(ui, "Layout") }

func sidebarMarkFor(ui *n.Tester, label string) *image.RGBA {
	r, _ := ui.Find(label)
	im := image.NewRGBA(image.Rect(0, 0, 16, 22))
	frame := ui.Image()
	for y := 0; y < 22; y++ {
		for x := 0; x < 16; x++ {
			im.SetRGBA(x, y, frame.RGBAAt(int(r.X)+18+x, int(r.Y)+3+y))
		}
	}
	return im
}

func sameMark(a, b *image.RGBA) bool {
	if len(a.Pix) != len(b.Pix) {
		return false
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return false
		}
	}
	return true
}

func TestVisibleSessionCheckWaitsForNativeTextTailAndFade(t *testing.T) {
	v := liveCompletionModel()
	ui := n.NewTester(v.View, 1200, 820)
	d := v.Model.Details["s"]
	d.Items[1].Text = "Prefix. Final words."
	d.Items[1].Final = true
	d.Session.Status = "completed"
	d.Turns[0].Status = "completed"
	v.Model.Details["s"] = d
	v.Model.Snapshot.Sessions[0].Status = "completed"
	v.Sync()
	ui.Frame()
	if _, active := ui.Find("会话运行状态：s"); !active {
		t.Fatal("sidebar shows completed before the native output animation drains")
	}
	for i := 0; i < 100 && !ui.HasText("Prefix. Final words."); i++ {
		ui.Advance(time.Second / 60)
	}
	if !ui.HasText("Prefix. Final words.") {
		t.Fatal("final text never appears")
	}
	if _, active := ui.Find("会话运行状态：s"); !active {
		t.Fatal("sidebar ignores the last text fade after the full source appears")
	}
	ui.Advance(600 * time.Millisecond)
	if _, active := ui.Find("会话运行状态：s"); active || ui.FrameRequested() {
		t.Fatal("sidebar never becomes a check after all output settles")
	}
	if v.Model.Snapshot.Sessions[0].Status != "completed" {
		t.Fatal("presentation delay modifies runtime completion")
	}
}

func TestVisibleCommentaryReleasesSidebarCompletion(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Items[1].Phase = "commentary"
	d.Items[1].Parts = []domain.ContentPart{{Kind: "text", Text: "Supporting detail."}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1200, 820)

	reply := d.Items[1]
	reply.Text = "Prefix. Final commentary."
	reply.Final = true
	session, turn := d.Session, d.Turns[0]
	session.Status, turn.Status = domain.ExecutionCompleted, domain.ExecutionCompleted
	for _, event := range []domain.Event{
		{Sequence: 1, Type: "item", SessionID: "s", Item: &reply},
		{Sequence: 2, Type: "turn", SessionID: "s", Session: &session, Turn: &turn},
	} {
		if err := v.Model.ApplyEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	v.Sync()
	ui.Frame()
	if !ui.HasText("会话运行状态：s") {
		t.Fatal("sidebar completes before the final commentary reveal")
	}
	ui.Advance(2 * time.Second)
	saveNativeSkillImage(t, ui, "sidebar-commentary-completion.png")
	if !ui.HasText(reply.Text) {
		t.Fatal("final commentary never became visible")
	}
	if ui.HasText("会话运行状态：s") {
		t.Fatal("sidebar still shows a running dot after the completed commentary settles")
	}
}

func TestCommentaryRendersAsAssistantProse(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	const progress = "I’ll check the conversation layout first."
	const answer = "The conversation layout is correct."
	d.Session.Status, d.Turns[0].Status = domain.ExecutionCompleted, domain.ExecutionCompleted
	v.Model.Snapshot.Sessions[0].Status = domain.ExecutionCompleted
	d.Items = append(d.Items[:1],
		domain.Item{ID: "progress", TurnID: d.Turns[0].ID, Kind: "assistant", Phase: "commentary", Text: progress, Final: true},
		domain.Item{ID: "check", TurnID: d.Turns[0].ID, Kind: "tool", Name: "Check layout", Final: true},
		domain.Item{ID: "answer", TurnID: d.Turns[0].ID, Kind: "assistant", Phase: "final_answer", Text: answer, Final: true},
	)
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1050, 680)
	ui.SetDark(true)
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "commentary-prose.png")

	p, foundProgress := ui.Find(progress)
	a, foundAnswer := ui.Find(answer)
	if !foundProgress || !foundAnswer || ui.HasText("执行摘要") {
		t.Fatalf("expected commentary and answer in the transcript: %v", ui.Texts())
	}
	if p.X != a.X || p.H != a.H || p.Y >= a.Y {
		t.Fatalf("commentary should share the answer's alignment and line height: commentary=%+v answer=%+v", p, a)
	}
}

func completionHistory() []domain.Item {
	var history []domain.Item
	for i := 0; i < 80; i++ {
		history = append(history, domain.Item{ID: fmt.Sprint("old-", i), Kind: "assistant", Text: strings.Repeat("Earlier conversation paragraph. ", 8), Final: true})
	}
	return history
}

func TestScrollingAwayDoesNotLeaveCompletionWaitingForUnmountedOutput(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Items = append(completionHistory(), d.Items...)
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1200, 820)
	running := sidebarMark(ui)
	last := len(d.Items) - 1
	d.Items[last].Text += " " + replyBurst
	v.Model.Details["s"] = d
	ui.Frame()
	ui.Advance(50 * time.Millisecond)
	ui.Scroll(n.Point{X: 800, Y: 350}, 0, -100000)
	ui.Frame()
	if ui.HasText("Prefix.") {
		t.Fatal("test did not unmount the live reply")
	}
	d.Items[last].Text += "Final tail."
	d.Items[last].Final = true
	d.Session.Status = "completed"
	d.Turns[0].Status = "completed"
	v.Model.Details["s"] = d
	v.Model.Snapshot.Sessions[0].Status = "completed"
	v.Sync()
	ui.Frame()
	ui.Advance(2 * time.Second)
	if sameMark(running, sidebarMark(ui)) || ui.FrameRequested() {
		t.Fatal("unmounted output keeps the sidebar in progress forever")
	}
}

func TestFooterGreenDotBreathesWithoutRebuildingReply(t *testing.T) {
	v := liveCompletionModel()
	builds := 0
	ui := n.NewTester(func() { builds++; v.View() }, 1200, 820)
	if !ui.HasText("进行中") {
		t.Fatal("running footer is missing")
	}
	dot, ok := ui.Find("进行中状态")
	if !ok {
		t.Fatal("running footer has no green indicator")
	}
	ui.Advance(1400 * time.Millisecond)
	count := builds
	first := ui.Image().RGBAAt(int(dot.X+dot.W/2), int(dot.Y+dot.H/2))
	ui.Advance(700 * time.Millisecond)
	second := ui.Image().RGBAAt(int(dot.X+dot.W/2), int(dot.Y+dot.H/2))
	if first == second {
		t.Fatal("footer green dot does not breathe")
	}
	if builds != count {
		t.Fatal("breathing footer rebuilds the reply view")
	}
}

func TestFooterGreenDotRespectsReducedMotion(t *testing.T) {
	v := liveCompletionModel()
	ui := n.NewTester(v.View, 1200, 820)
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	dot, ok := ui.Find("进行中状态")
	if !ok {
		t.Fatal("Reduce Motion hides the status dot")
	}
	first := copyFrame(ui)
	ui.Advance(700 * time.Millisecond)
	x, y := int(dot.X+dot.W/2), int(dot.Y+dot.H/2)
	if first.RGBAAt(x, y) != ui.Image().RGBAAt(x, y) || ui.FrameRequested() {
		t.Fatal("Reduce Motion still pulses the footer")
	}
}

func TestCompletionDelayAppliesOnlyToTheCurrentlyDisplayedSession(t *testing.T) {
	v := liveCompletionModel()
	v.Model.Snapshot.Sessions = append(v.Model.Snapshot.Sessions, domain.Session{ID: "b", WorkspaceID: "w", Title: "Background task", Status: "completed"})
	ui := n.NewTester(v.View, 1200, 820)
	background := sidebarMarkFor(ui, "Background task")
	d := v.Model.Details["s"]
	d.Items[1].Text += " " + replyBurst
	d.Items[1].Final = true
	d.Session.Status = "completed"
	d.Turns[0].Status = "completed"
	v.Model.Details["s"] = d
	v.Model.Snapshot.Sessions[0].Status = "completed"
	v.Sync()
	ui.Frame()
	if !sameMark(background, sidebarMarkFor(ui, "Background task")) {
		t.Fatal("a different session's completion waits for the visible reply")
	}
	v.Model.SessionID = "b"
	v.Sync()
	ui.Frame()
	ui.Advance(500 * time.Millisecond)
	baseline := n.NewTester(New(v.Model, nil, "").View, 1200, 820)
	if !sameMark(sidebarMark(ui), sidebarMark(baseline)) || ui.FrameRequested() {
		t.Fatal("leaving a conversation keeps its completion delayed")
	}
}

func TestVisibleSessionCheckWaitsForAllReplyFragments(t *testing.T) {
	v := liveCompletionModel()
	ui := n.NewTester(v.View, 1200, 820)
	d := v.Model.Details["s"]
	d.Items[1].Text += " " + strings.Repeat("Long reply. ", 120)
	d.Items[1].Final = true
	d.Items = append(d.Items, domain.Item{ID: "short", TurnID: "t", Kind: "assistant", Text: "Short reply.", Final: true})
	d.Session.Status = "completed"
	d.Turns[0].Status = "completed"
	v.Model.Details["s"] = d
	v.Model.Snapshot.Sessions[0].Status = "completed"
	v.Sync()
	ui.Frame()
	ui.Advance(220 * time.Millisecond)
	if _, active := ui.Find("会话运行状态：s"); !active {
		t.Fatal("a short reply fragment marks the session complete before the longer fragment settles")
	}
	ui.Advance(1200 * time.Millisecond)
	if _, active := ui.Find("会话运行状态：s"); active {
		t.Fatal("completed fragments never release the sidebar check")
	}
}

func TestSidebarCompletionAfterLastOutput(t *testing.T) {
	for _, tc := range []struct {
		name      string
		item      domain.Item
		offscreen bool
	}{
		{"offscreen", domain.Item{Kind: "assistant", Text: "Final response."}, true},
		{"receipt", domain.Item{Kind: "request_result", Text: "已提交回答", Parts: []domain.ContentPart{{Kind: "text", Text: "已回答"}}}, false},
		{"question", domain.Item{Kind: "assistant", Text: "Which one?", Questions: []domain.Question{{ID: "q", Text: "Which one?", Custom: true}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := liveCompletionModel()
			d := v.Model.Details["s"]
			d.Items[1].Final = true
			if tc.offscreen {
				d.Items = append(completionHistory(), d.Items...)
			}
			v.Model.Details["s"] = d
			ui := n.NewTester(v.View, 1200, 820)
			t.Cleanup(ui.Close)
			ui.Advance(time.Second)
			if tc.offscreen {
				ui.Scroll(n.Point{X: 800, Y: 350}, 0, -100000)
				ui.Advance(time.Second)
				if ui.HasText("Prefix.") {
					t.Fatal("expected the tail to be offscreen")
				}
			}
			if !ui.HasText("会话运行状态：s") || !ui.HasText("分区：进行中") {
				t.Fatal(ui.Texts())
			}
			item := tc.item
			item.ID, item.TurnID, item.Final = "tail", "t", true
			d.Items = append(d.Items, item)
			d.Session.Status, d.Turns[0].Status = domain.ExecutionCompleted, domain.ExecutionCompleted
			v.Model.Details["s"] = d
			v.Model.Snapshot.Sessions[0].Status = domain.ExecutionCompleted
			v.Sync()
			ui.Frame()
			ui.Advance(2 * time.Second)
			saveNativeSkillImage(t, ui, "sidebar-"+tc.name+".png")
			if !ui.HasText("会话图标：s") || ui.HasText("会话运行状态：s") || ui.HasText("分区：进行中") {
				t.Fatal("completed session still shows as running")
			}
		})
	}
}

func TestSecondaryReplyReleasesSidebarCompletion(t *testing.T) {
	m := parallelModel()
	m.SecondarySessionID = "other"
	d := m.Details["other"]
	d.Session.Status = domain.ExecutionRunning
	d.Items[0].TurnID = "t"
	d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}
	m.Details["other"] = d
	m.Snapshot.Sessions[1] = d.Session
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1600, 900)
	t.Cleanup(ui.Close)
	ui.Advance(time.Second)
	d.Items[0].Text += " last words."
	m.Details["other"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(50 * time.Millisecond)
	d.Items[0].Final = true
	d.Session.Status, d.Turns[0].Status = domain.ExecutionCompleted, domain.ExecutionCompleted
	m.Details["other"] = d
	m.Snapshot.Sessions[1] = d.Session
	v.Sync()
	ui.Frame()
	if !ui.HasText("会话运行状态：other") {
		t.Error("secondary reply marked complete during fade")
	}
	ui.Advance(2 * time.Second)
	saveNativeSkillImage(t, ui, "sidebar-secondary.png")
	if !ui.HasText(d.Items[0].Text) || !ui.HasText("会话图标：other") || ui.HasText("会话运行状态：other") || ui.HasText("分区：进行中") {
		t.Fatal(ui.Texts())
	}
}

func TestFullTranscriptCompletionHandoff(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduce=%t", reduced), func(t *testing.T) {
			v := liveCompletionModel()
			m := v.Model
			d := m.Details["s"]
			d.Items[1].Text = strings.Repeat("核对正文和底部操作。\n\n", 32) + "最后一行。"
			start := time.Now().Add(-3 * time.Second)
			d.Turns[0].StartedAt = &start
			m.Details["s"] = d
			tt := n.NewTester(v.View, 1100, 780)
			defer tt.Close()
			tt.SetPreferences(n.Preferences{ReduceMotion: reduced, TextScale: 1})
			tt.SetScale(2)
			v.Sync()
			tt.Advance(2 * time.Second)
			r, ok := tt.Find("正在回复")
			if !ok {
				t.Fatal("missing live caption")
			}
			green := func() int { return len(detectRenderedGreenDots(tt.Image(), r.X-22, r.X, r.Y, r.Y+r.H, 2)) }
			if green() != 1 {
				t.Fatal("missing live indicator")
			}
			d.Items = append([]domain.Item(nil), d.Items...)
			d.Turns = append([]domain.Turn(nil), d.Turns...)
			d.Items[1].Final = true
			d.Items[1].Status = "completed"
			now, ms := tt.Now(), int64(5000)
			d.Turns[0].Status = domain.ExecutionCompleted
			d.Turns[0].CompletedAt = &now
			d.Turns[0].DurationMS = &ms
			d.Session.Status = domain.ExecutionCompleted
			m.Details["s"] = d
			m.Snapshot.Sessions[0] = d.Session
			v.Sync()
			for f := range 18 {
				tt.Frame()
				copy, ok := tt.Find("复制回复")
				if !ok || copy.Y < r.Y-1 || copy.Y > r.Y+1 {
					t.Fatalf("frame %d: caption %+v, copy %+v", f, r, copy)
				}
				if f == 0 && !reduced && green() != 1 {
					t.Fatal("indicator disappeared before the receipt faded in")
				}
				if (reduced || f == 17) && green() != 0 {
					t.Fatalf("frame %d: live dot after completion", f)
				}
			}
		})
	}
}
