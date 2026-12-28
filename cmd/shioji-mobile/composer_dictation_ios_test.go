package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestDictationReleaseGuard(t *testing.T) {
	start := time.Now()
	for _, test := range []struct {
		name              string
		elapsed, returned int
		armed, want       bool
	}{
		{"short", 499, 0, false, false},
		{"hold", 500, 0, false, true},
		{"cancel", 1000, 0, true, false},
		{"lift jitter", 1000, 880, false, false},
		{"slide back", 1000, 879, false, true},
	} {
		g := dictationGesture{start: start, leftCancel: start.Add(time.Duration(test.returned) * time.Millisecond)}
		if got := g.release(start.Add(time.Duration(test.elapsed)*time.Millisecond), test.armed); got != test.want {
			t.Errorf("%s: release=%v", test.name, got)
		}
	}
}

func TestDictationDraftAndUndo(t *testing.T) {
	a, u := mobileSuggestionFixture(t)
	if _, ok := u.Find("语音听写"); !ok {
		t.Fatal("missing mic in empty composer")
	}
	if err := u.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	u.Type("先做 A，再测。")
	u.Advance(time.Second)
	if _, ok := u.Find("语音听写"); ok {
		t.Fatal("mic replaced the send action on a draft")
	}
	e := a.draftEditorSlot(a.draftTarget())
	take := dictationTake{editor: e, target: e.target, version: e.Doc.Version(), original: a.model.Drafts[e.target.key], from: 3, to: 4}
	if !take.apply(a, a.chat, " 断线重连 ") {
		t.Fatal("failed to transcribe")
	}
	if got := a.model.Drafts[e.target.key]; got != "先做 断线重连，再测。" || a.model.HasPendingInput() {
		t.Fatalf("unexpected draft %q", got)
	}
	if !u.Command("undo") || a.model.Drafts[e.target.key] != take.original {
		t.Fatalf("dictation undo changed original draft %q", a.model.Drafts[e.target.key])
	}
}

func TestDictationIgnoresChangedTarget(t *testing.T) {
	for _, name := range []string{"session", "version", "workspace", "model", "closed", "empty"} {
		t.Run(name, func(t *testing.T) {
			a, u := mobileSuggestionFixture(t)
			e := a.draftEditorSlot(a.draftTarget())
			take := dictationTake{editor: e, target: e.target, version: e.Doc.Version()}
			text := "旧结果"
			switch name {
			case "session":
				a.model.SessionID = "another"
			case "version":
				if err := u.Focus("消息"); err != nil {
					t.Fatal(err)
				}
				u.Type("继续输入")
			case "workspace":
				e.target.workspace = "other"
				a.model.WorkspaceID = "other"
			case "model":
				a.model.Drafts[e.target.key] = "新草稿"
			case "closed":
				delete(a.windows, a.chat)
			case "empty":
				text = " \n "
			}
			before := a.model.Drafts[e.target.key]
			if take.apply(a, a.chat, text) || a.model.Drafts[e.target.key] != before || e.Doc.Version() != take.version && name != "version" {
				t.Fatal("late result modified the document")
			}
		})
	}
}

func TestDictationPreservesStop(t *testing.T) {
	a, u := mobileSuggestionFixture(t)
	a.model.Snapshot.Sessions[0].Status = domain.ExecutionRunning
	d := a.model.Details["s"]
	d.Session.Status = domain.ExecutionRunning
	a.model.Details["s"] = d
	a.refresh()
	u.Advance(time.Second)
	if _, ok := u.Find("语音听写"); ok {
		t.Fatal("microphone replaced stop")
	}
	if _, ok := u.Find("停止"); !ok {
		t.Fatal("missing stop")
	}
}

func TestDictationPreservesInlineReferences(t *testing.T) {
	a, _ := mobileSuggestionFixture(t)
	e := a.draftEditorSlot(a.draftTarget())
	key := e.target.key
	m := a.model
	m.Drafts[key] = "按  检查  的边界"
	m.DraftSkills[key] = []app.DraftSkill{{Reference: domain.SkillReference{ID: "skill", Name: "review-check"}, InlinePosition: 3}}
	m.Attachments[key] = []app.DraftAttachment{
		{Attachment: domain.Attachment{ID: "source", Name: "connection.go", SourcePath: "/work/connection.go"}, Ready: true, InlinePosition: 8},
		{Attachment: domain.Attachment{ID: "upload", Name: "capture.png"}, Transferred: 9},
	}
	e.Sync(m, key, e.chipMaker())
	take := dictationTake{editor: e, target: e.target, version: e.Doc.Version(), original: m.Drafts[key]}
	if !take.apply(a, a.chat, "先") || m.Drafts[key] != "先按  检查  的边界" ||
		len(m.DraftSkills[key]) != 1 || m.DraftSkills[key][0].InlinePosition != 4 ||
		len(m.Attachments[key]) != 2 || m.Attachments[key][1].InlinePosition != 9 || m.Attachments[key][0].Transferred != 9 {
		t.Fatal("dictation lost or moved references and uploads")
	}
	take.version, take.original = e.Doc.Version(), m.Drafts[key]
	delete(m.DraftSkills, key)
	if take.apply(a, a.chat, "迟到") || m.Drafts[key] != take.original || len(m.DraftSkills[key]) != 0 {
		t.Fatal("late dictation restored a removed reference")
	}
}

func TestDictationNeedsExplicitFinish(t *testing.T) {
	a, _ := mobileSuggestionFixture(t)
	e := a.draftEditorSlot(a.draftTarget())
	for _, kind := range []string{"cancel", "permission", "error", "final"} {
		t.Run(kind, func(t *testing.T) {
			var v *composerDictation
			u := ui.NewTester(func() {
				v = newComposerDictation(a, a.chat)
				v.take = &dictationTake{editor: e, target: e.target, version: e.Doc.Version(), commands: make(chan string, 2), unsubscribe: func() {}}
				v.open.Set(true)
			}, 390, 810)
			defer u.Close()
			v.receive(dictationEvent{Kind: "partial", Text: "尚未确认"})
			v.receive(dictationEvent{Kind: "paused", Text: "尚未确认"})
			if v.take == nil || !v.paused.Peek() {
				t.Fatal("recognizer ending removed the user's choice")
			}
			v.receive(dictationEvent{Kind: kind, Text: "尚未确认"})
			v.receive(dictationEvent{Kind: "final", Text: "迟到"})
			if v.take != nil || e.Doc.Text().Len() != 0 || a.model.Drafts[e.target.key] != "" || a.model.HasPendingInput() {
				t.Fatal("unconfirmed speech edited or sent a message")
			}
			if v.permission.Peek() != (kind == "permission") || v.busy() != (kind == "permission" || kind == "error") {
				t.Fatal("incorrect recovery actions")
			}
		})
	}
}

// Sample the intermediate frames too. A correct starting and ending position
// alone would miss a second toolbar sliding through the microphone.
func TestDictationControlBaseline(t *testing.T) {
	var voice *composerDictation
	u := ui.NewTester(func() { voice = newComposerDictation(nil, nil) }, 390, 810)
	defer u.Close()
	u.Frame()
	for _, open := range []bool{true, false} {
		voice.ctx.Post(func() { voice.open.Set(open) })
		u.Frame()
		intermediate := 0
		for range 23 {
			voice.ctx.Post(func() {
				if voice.fade() > 0 && voice.fade() < 1 {
					intermediate++
				}
				if voice.voiceOpacity()*voice.draftOpacity() > 0 {
					t.Errorf("both toolbars visible at progress %.3f", voice.fade())
				}
				for _, expanded := range []float32{0, 1} {
					base := mobileclient.ComposerGeometry(expanded, false, composerLineHeight(), mobileTapSize())
					current := voice.layout(base)
					shift := (current.Height - current.ControlsY) - (base.Height - base.ControlsY)
					if math.Abs(float64(shift)) > .01 {
						t.Errorf("control moved %.2f at progress %.3f", shift, voice.fade())
					}
				}
			})
			u.Frame()
		}
		if intermediate < 8 || voice.showing() != open {
			t.Fatalf("open=%v frames=%d progress=%f", open, intermediate, voice.fade())
		}
	}
}
