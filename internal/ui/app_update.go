package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
)

// appUpdate renders the updater's real session with the same native controls,
// typography and neutral surfaces as settings and device configuration.
type appUpdate struct {
	model            *app.Model
	session          updater.Session
	prompt, answered int
	automatic        bool
	preview          markdown.Options
	fitted, release  bool
	snapSig          *n.Signal[updater.Snapshot]
	automaticSig     *n.Signal[bool]
	answeredSig      *n.Signal[int]
}

func newAppUpdate(model *app.Model, session updater.Session) *appUpdate {
	var initial updater.Snapshot
	if session != nil {
		initial, _ = session.Current()
	}
	return &appUpdate{
		model:        model,
		session:      session,
		prompt:       -1,
		answered:     -1,
		snapSig:      n.NewSignalFunc(initial, nil),
		automaticSig: n.NewSignal(initial.Checked),
		answeredSig:  n.NewSignal(-1),
	}
}

func (w *appUpdate) applySnapshot(v updater.Snapshot) {
	if w.prompt != v.Prompt {
		w.prompt, w.automatic = v.Prompt, v.Checked
		w.automaticSig.Set(v.Checked)
	}
	if !w.fitted || w.release != v.Release {
		if w.session != nil {
			if v.Release {
				w.session.Fit(620, 440)
			} else {
				w.session.Fit(520, 220)
			}
		}
		w.fitted, w.release = true, v.Release
	}
	w.snapSig.Set(v)
}

func (w *appUpdate) Sync() {
	if w == nil || w.session == nil {
		return
	}
	v, _ := w.session.Current()
	w.applySnapshot(v)
}

func OpenAppUpdate(model *app.Model, session updater.Session) {
	mygo.RunOnMain(func() {
		w := newAppUpdate(model, session)
		snap, changed := session.Current()
		w.applySnapshot(snap)
		win := session.NewWindow(n.View(w.View))
		// NewWindow owns cancellation, sizing and close behavior. Closing the
		// window cancels the current network operation through that session.
		go func() {
			for {
				select {
				case <-session.Done():
					return
				case <-changed:
					next, ch := session.Current()
					changed = ch
					win.Update(func() {
						w.applySnapshot(next)
					})
				}
			}
		}()
		if session.User() || mygo.App.IsActive() {
			win.Show()
			win.Focus()
		} else {
			win.ShowInactive()
		}
	})
}

func (w *appUpdate) respond(v updater.Snapshot, b updater.Button) {
	if b.Disabled || w.answered == v.Prompt {
		return
	}
	w.answered = v.Prompt
	w.answeredSig.Set(v.Prompt)
	w.automatic = w.automaticSig.Peek()
	w.session.Respond(v.Prompt, b.Action, w.automatic)
}

func appUpdateButtonsKey(v updater.Snapshot, answered int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d:%d", v.Prompt, answered)
	for _, btn := range v.Buttons {
		fmt.Fprintf(&b, "|%s:%s:%t:%t:%t:%t", btn.Action, btn.Label, btn.Aside, btn.Default, btn.Cancel, btn.Disabled)
	}
	return b.String()
}

func (w *appUpdate) View() {
	w.Sync()
	p := w.model.Preferences.Normalized()
	t := applyAppearance(p)
	w.preview.Theme = replyTheme(p)

	n.Shortcut(0, n.KeyEscape, func() {
		w.Sync()
		v := w.snapSig.Peek()
		for _, b := range v.Buttons {
			if b.Cancel {
				w.respond(v, b)
				return
			}
		}
	})
	n.Shortcut(0, n.KeyEnter, func() {
		w.Sync()
		v := w.snapSig.Peek()
		for _, b := range v.Buttons {
			if b.Default {
				w.respond(v, b)
				return
			}
		}
	})

	notesMemo := n.NewMemo(func() string { return w.snapSig.Get().NotesMarkdown })

	n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(configurationDialogInset), s.Gap(16)).Children(func() {
		n.ScrollView().Key("update-content").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			n.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				n.Text(func() string { return w.snapSig.Get().Title }).Style(s.Width(s.Fill), s.FontSize(configurationTitleSize), s.FontWeight(400), s.FixedLineHeight(configurationTitleLine))
				n.Show(func() bool { return w.snapSig.Get().Message != "" }, func() {
					n.Text(func() string { return w.snapSig.Get().Message }).Style(s.Width(s.Fill), s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
				})
				n.Show(func() bool { return w.snapSig.Get().Bar }, func() {
					n.ProgressBar(func() float64 { return w.snapSig.Get().Progress }).Style(s.Width(s.Fill), s.Height(4), s.Margin(8, 0))
				})
				n.Show(func() bool { return w.snapSig.Get().Detail != "" }, func() {
					n.Text(func() string { return w.snapSig.Get().Detail }).Style(s.Width(s.Fill), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted)).Selectable()
				})
				n.Show(func() bool { return notesMemo.Get() != "" }, func() {
					n.Column().Style(s.Width(s.Fill), s.Height(.5), s.Background(s.Palette.Border), s.Margin(8, 0))
					markdown.View(notesMemo, &w.preview).Style(s.Width(s.Fill))
				})
			})
		})
		n.Show(func() bool { return w.snapSig.Get().Checkbox }, func() {
			configurationCheckbox(w.automaticSig, "自动下载更新", n.Font{Family: t.Font, Size: configurationValueSize}).OnChange(func() {
				w.automatic = w.automaticSig.Peek()
			})
		})
		n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			n.DynamicOn(func() string {
				return appUpdateButtonsKey(w.snapSig.Get(), w.answeredSig.Get())
			}, func(_ string) {
				v := w.snapSig.Peek()
				answered := w.answeredSig.Peek()
				buttons := func(aside bool) {
					for _, b := range v.Buttons {
						b := b
						if b.Aside != aside {
							continue
						}
						var e n.Element
						if b.Default {
							e = controlFeedback(n.PrimaryButton(b.Label).Key(string(b.Action)).Style(s.Radius(6)), 6, true).
								Style(s.Height(configurationControlHeight), s.Padding(0, 12), s.FontSize(configurationValueSize), s.MinWidth(64)).
								Label("App 更新：" + b.Label).Disabled(b.Disabled || answered == v.Prompt)
						} else {
							e = configurationAction(b.Label).Key(string(b.Action)).Label("App 更新："+b.Label).Disabled(b.Disabled || answered == v.Prompt).Style(s.MinWidth(64), s.Justify(s.Center))
						}
						e.OnClick(func() {
							w.respond(v, b)
						})
					}
				}
				buttons(true)
				n.Spacer().Style(s.Grow(1))
				buttons(false)
			})
		})
	})
}
