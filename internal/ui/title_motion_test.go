package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"testing"
	"time"
)

func TestAutomaticTitleCrossfadesInPlaceWithoutLosingComposerFocus(t *testing.T) {
	for _, dark := range []bool{false, true} {
		model := layoutModel()
		v := New(model, nil, "")
		ui := n.NewTester(v.View, 1240, 820)
		ui.SetDark(dark)
		ui.Click("消息输入")
		ui.Type("保留草稿")
		ui.Advance(time.Second)
		heading, _ := ui.Find("会话名称")
		editor, _ := ui.Find("消息编辑器")
		pixels := func() []byte {
			im := ui.Image()
			out := []byte{}
			for y := int(heading.Y); y < int(heading.Y+heading.H); y++ {
				for x := int(heading.X); x < int(heading.X+heading.W); x++ {
					p := im.RGBAAt(x, y)
					out = append(out, p.R, p.G, p.B, p.A)
				}
			}
			return out
		}
		before := pixels()
		session := model.Snapshot.Sessions[0]
		session.Title = "红黑树旋转边界"
		session.TitleRevision++
		if err := model.ApplyEvent(domain.Event{Sequence: 1, Type: "session.title", SessionID: session.ID, Session: &session, Text: session.Title}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		ui.Render()
		first := pixels()
		ui.Advance(80 * time.Millisecond)
		middle := pixels()
		ui.Advance(200 * time.Millisecond)
		last := pixels()
		if !bytes.Equal(before, first) || bytes.Equal(first, middle) || bytes.Equal(middle, last) {
			t.Fatal("title update skipped its fade", dark)
		}
		after, _ := ui.Find("会话名称")
		lastEditor, _ := ui.Find("消息编辑器")
		if heading != after || editor != lastEditor || !ui.Focused("消息输入") || model.Drafts[model.DraftKey()] != "保留草稿" {
			t.Fatal("title update moved layout or lost typing", heading, after, editor, lastEditor)
		}
	}
}

func TestSidebarTitleSpinnerTracksWorkerWithUnchangedTitle(t *testing.T) {
	model := layoutModel()
	model.SessionID = "" // Only the sidebar displays this session.
	v := New(model, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	t.Cleanup(ui.Close)
	v.Sync()
	ui.Advance(200 * time.Millisecond)

	s := model.Snapshot.Sessions[0]
	for _, generating := range []bool{true, false} {
		s.TitleGenerating = generating
		s.TitleRevision++
		model.Snapshot.Sessions[0] = s
		v.Sync()
		ui.Frame()
		if _, visible := ui.Find("正在重新生成标题"); visible != generating {
			t.Fatalf("sidebar spinner visible=%t, worker generating=%t", visible, generating)
		}
	}
}

func TestRegenerateTitleShowsGeneratingSpinnerAndOutcomeFeedback(t *testing.T) {
	model := layoutModel()
	model.WorkerMinor = protocol.TitleRegenerateMinor
	ctrl := app.NewController("")
	v := New(model, ctrl, "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(200 * time.Millisecond)

	sess := model.Snapshot.Sessions[0]
	v.regenerateSessionTitle(sess)
	ui.Frame()

	// Immediate in-place loading indicator on both sidebar & toolbar before RPC returns.
	if !v.sessionTitleGenerating(sess) {
		t.Fatal("expected sessionTitleGenerating=true immediately after clicking regenerate")
	}
	if _, ok := ui.Find("正在重新生成标题"); !ok {
		t.Fatalf("missing visible generating spinner while regenerating title: texts=%v", ui.Texts())
	}
	job := historyJob(t, v, "session.regenerate-title")

	// Worker accepts job and sets TitleGenerating=true.
	accepted := sess
	accepted.TitleGenerating = true
	accepted.TitleRevision++
	raw, _ := json.Marshal(accepted)
	job.Apply(model, raw, nil)
	if err := model.ApplyEvent(domain.Event{Sequence: 1, Type: "session.updated", SessionID: accepted.ID, Session: &accepted}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Frame()
	if _, ok := ui.Find("正在重新生成标题"); !ok {
		t.Fatal("spinner disappeared while worker is still generating title")
	}

	// Worker completes with new title -> spinner clears and title updates in place without an extra success toast.
	done := accepted
	done.Title = "指示器交接与侧栏按钮优化"
	done.SourceTitle = done.Title
	done.TitleGenerating = false
	done.TitleRevision++
	if err := model.ApplyEvent(domain.Event{Sequence: 2, Type: "session.title", SessionID: done.ID, Session: &done, Text: done.Title}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Frame()
	ui.Advance(50 * time.Millisecond)
	if v.sessionTitleGenerating(done) {
		t.Fatal("expected titleGenerating cleared after session.title event")
	}
	if rect, ok := ui.Find("正在重新生成标题"); ok {
		t.Fatalf("title spinner still visible after completion at %+v", rect)
	}
	if !ui.HasText("指示器交接与侧栏按钮优化") || ui.HasText("已更新会话标题") {
		t.Fatalf("expected updated title without redundant success toast: texts=%v", ui.Texts())
	}

	// Worker failure reports explicit warning toast that auto-dismisses while remaining in recent history.
	v.regenerateSessionTitle(done)
	ui.Frame()
	job2 := historyJob(t, v, "session.regenerate-title")
	job2.Apply(model, nil, errors.New("当前 Agent 未就绪"))
	v.Sync()
	ui.Frame()
	ui.Advance(50 * time.Millisecond)
	if v.sessionTitleGenerating(done) {
		t.Fatal("expected titleGenerating cleared after RPC failure")
	}
	if rect, ok := ui.Find("正在重新生成标题"); ok {
		t.Fatalf("title spinner still visible after RPC failure at %+v", rect)
	}
	if !ui.HasText("重新生成标题失败") || !ui.HasText("当前 Agent 未就绪") {
		t.Fatalf("missing error feedback toast on regeneration failure: texts=%v", ui.Texts())
	}
	ui.MoveTo(n.Point{X: 0, Y: 0})
	ui.Advance(8 * time.Second)
	if ui.HasText("重新生成标题失败") {
		t.Fatal("title regeneration failure toast did not auto-dismiss")
	}
}
