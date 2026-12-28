//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// Recognition never owns the draft. Only the final result edits the original
// document, in one undo step, if that draft is still current.
type dictationTake struct {
	id          int
	editor      *mobileDraftEditor
	target      mobileDraftTarget
	original    string
	version     uint64
	from, to    int
	commands    chan string
	unsubscribe func()
}

type dictationEvent struct {
	ID         int
	Kind, Text string
	Level      float32
}

var nextDictationID int // UI thread, shared by the two iPad panes

type composerDictation struct {
	app                                    *mobileApp
	window                                 *mygo.Window
	ctx                                    *ui.Context
	take                                   *dictationTake
	open, held, cancel, finishing, landing *ui.Signal[bool]
	problem, text                          *ui.Signal[string]
	permission, paused                     *ui.Signal[bool]
	level                                  *ui.Signal[float32]
	seconds                                *ui.Signal[int]
	progress, warning                      *ui.Animated
	present                                *ui.Memo[bool]
	gesture                                dictationGesture
	started                                time.Time
	disposed                               bool
}

func newComposerDictation(a *mobileApp, parent *mygo.Window) *composerDictation {
	if runtime.GOOS != "ios" {
		return nil
	}
	v := &composerDictation{
		app: a, window: parent, ctx: ui.Current(),
		landing: ui.NewSignal(false), open: ui.NewSignal(false), held: ui.NewSignal(false), cancel: ui.NewSignal(false), finishing: ui.NewSignal(false),
		text: ui.NewSignal(""), problem: ui.NewSignal(""), permission: ui.NewSignal(false), paused: ui.NewSignal(false),
		level: ui.NewSignal(float32(0)), seconds: ui.NewSignal(0),
	}
	v.progress = ui.AnimateTo(func() float32 {
		if v.open.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 300 * time.Millisecond, Ease: dictationEase})
	v.present = ui.NewMemo(func() bool { return v.open.Get() || v.progress.Get() > 0 })
	v.warning = ui.AnimateTo(func() float32 {
		if v.open.Get() && v.cancel.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 180 * time.Millisecond, Ease: dictationEase})
	ui.OnCleanup(func() {
		v.disposed = true
		v.gesture.clear()
		v.detach(true)
	})
	return v
}

// Start and stop at rest, including the first frame after a native callback.
func dictationEase(t float32) float32 { return t * t * (3 - 2*t) }

func (v *composerDictation) showing() bool { return v != nil && v.present.Get() }
func (v *composerDictation) busy() bool    { return v != nil && v.open.Get() }
func (v *composerDictation) fade() float32 {
	if v == nil {
		return 0
	}
	return v.progress.Get()
}

func (v *composerDictation) start(editor *mobileDraftEditor, from, to int, held bool) {
	if v.disposed || v.open.Peek() || !editor.current(v.app, v.window) || editor.pending() ||
		editor.Doc.Composing() || editor.target.queueEdit != "" || editor.target.history {
		return
	}
	if held && (editor.Doc.Text().Len() != 0 || editor.model.HasDraftContent(editor.target.key)) {
		return
	}
	nextDictationID++
	t := &dictationTake{
		id: nextDictationID, editor: editor, target: editor.target,
		original: editor.model.Drafts[editor.target.key], version: editor.Doc.Version(),
		from: min(from, to), to: max(from, to), commands: make(chan string, 2),
	}
	v.take = t
	v.landing.Set(false)
	v.held.Set(held)
	v.cancel.Set(false)
	v.finishing.Set(false)
	v.permission.Set(false)
	v.paused.Set(false)
	v.problem.Set("")
	v.text.Set("正在聆听…")
	v.level.Set(0)
	v.seconds.Set(0)
	v.started = time.Now()
	v.open.Set(true)
	t.unsubscribe = uikit.On("dictation", func(data []byte) {
		var event dictationEvent
		if json.Unmarshal(data, &event) == nil && event.ID == t.id {
			v.ctx.Post(func() {
				if v.take == t {
					v.receive(event)
				}
			})
		}
	})
	// Keep start, finish and cancel ordered even for a quick lift during startup.
	go func() {
		for action := "start"; action != ""; action = <-t.commands {
			err := uikit.Call(context.Background(), "dictation", map[string]any{"action": action, "id": t.id}, nil)
			if err != nil {
				v.ctx.Post(func() {
					if v.take == t {
						v.receive(dictationEvent{Kind: "error", Text: "无法启动听写，请重试。"})
					}
				})
				return
			}
		}
	}()
}

func (v *composerDictation) detach(cancel bool) {
	if t := v.take; t != nil {
		v.take = nil
		t.unsubscribe()
		if cancel {
			t.commands <- "cancel"
		}
		close(t.commands)
	}
}

func (v *composerDictation) dismiss() {
	v.detach(true)
	v.open.Set(false)
}

func (v *composerDictation) finish() {
	if v.take != nil && !v.finishing.Peek() {
		v.finishing.Set(true)
		v.take.commands <- "finish"
	}
}

func (t *dictationTake) apply(a *mobileApp, parent *mygo.Window, text string) bool {
	e := t.editor
	text = strings.TrimSpace(text)
	if text == "" || e.target != t.target || !e.current(a, parent) || e.pending() || e.Doc.Composing() ||
		a.model.Drafts[t.target.key] != t.original || e.Doc.Version() != t.version || e.target.queueEdit != "" || e.target.history {
		return false
	}
	// A file or Skill may have arrived without changing the plain draft.
	// Reconcile its chip before using the saved selection.
	e.Sync(a.model, t.target.key, e.chipMaker())
	if e.Doc.Version() != t.version {
		return false
	}
	e.Doc.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(t.from, t.to, text, richtext.Attributes{})
		end := t.from + utf8.RuneCountInString(text)
		edit.Select(end, end)
	})
	if !e.Publish(a.model, e.target.key) {
		return false
	}
	delete(a.model.PromptSuggestions, e.target.session)
	return true
}

func (v *composerDictation) receive(event dictationEvent) {
	t := v.take
	if t == nil {
		return
	}
	switch event.Kind {
	case "level":
		v.level.Set(event.Level)
		v.seconds.Set(int(time.Since(v.started) / time.Second))
	case "partial", "paused":
		v.text.Set(event.Text)
		if event.Kind == "paused" {
			v.paused.Set(true)
			v.level.Set(0)
		}
	case "permission", "error":
		v.detach(false)
		v.permission.Set(event.Kind == "permission")
		v.problem.Set(event.Text)
	case "final":
		v.detach(false)
		empty := t.editor.Doc.Text().Len() == 0
		applied := v.finishing.Peek() && t.apply(v.app, v.window, event.Text)
		if applied && empty {
			v.text.Set(strings.TrimSpace(event.Text))
		}
		v.landing.Set(applied && empty)
		v.open.Set(false)
		if applied {
			v.app.save()
			v.app.refresh()
		}
	case "cancel":
		v.dismiss()
	}
}

// The ordinary click handles tapping and VoiceOver. A hold consumes its
// following click, including when permission or an interruption closed the take.
type dictationGesture struct {
	start, leftCancel time.Time
	y                 float32
	timer             func()
	consumed          bool
}

func (g *dictationGesture) clear() {
	if g.timer != nil {
		g.timer()
		g.timer = nil
	}
	g.start = time.Time{}
}
func (g *dictationGesture) release(now time.Time, armed bool) bool {
	return !armed && now.Sub(g.start) >= 500*time.Millisecond && now.Sub(g.leftCancel) > 120*time.Millisecond
}

func (v *composerDictation) pointer(c *ui.Context, e *mobileDraftEditor, ev ui.PointerEvent) {
	g := &v.gesture
	now := c.Now()
	switch ev.Kind {
	case ui.PointerPress:
		g.clear()
		g.consumed = false
		if v.open.Peek() || ev.Button != 0 {
			return
		}
		g.start, g.y, g.leftCancel = now, ev.Window.Y, time.Time{}
		g.timer = c.After(250*time.Millisecond, func() {
			g.timer = nil
			g.consumed = true
			v.start(e, 0, 0, true)
			if v.take != nil {
				mygo.Haptics.Light()
			}
		})
	case ui.PointerMove, ui.PointerRelease:
		if g.start.IsZero() {
			return
		}
		if v.take != nil && v.held.Peek() {
			armed := (g.y-ev.Window.Y)*c.Zoom() >= 60
			if armed != v.cancel.Peek() {
				if !armed {
					g.leftCancel = now
				}
				v.cancel.Set(armed)
				mygo.Haptics.Light()
			}
			if ev.Kind == ui.PointerRelease {
				if g.release(now, armed) {
					v.finish()
				} else {
					v.dismiss()
				}
			}
		}
		if ev.Kind == ui.PointerRelease {
			g.clear()
		}
	case ui.PointerCancel:
		g.clear()
		if v.held.Peek() && v.take != nil {
			v.dismiss()
		}
	}
}
