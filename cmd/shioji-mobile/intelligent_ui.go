//go:build ios || android

package main

import (
	"errors"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	native "shioji/internal/conversationui/interactive"
	"shioji/internal/domain"
)

func (a *mobileApp) bindInteractive(parent *mygo.Window, options *markdown.Options, detail domain.SessionDetail, item domain.Item, draft *mobileDraftEditor, offset int, source func() (string, bool)) {
	m := a.model
	sid := detail.Session.ID
	var target app.AttachmentTarget
	if a.controller != nil {
		target = app.RemoteAttachmentTarget(m.Snapshot.DeviceID, detail.Session.WorkspaceID, a.controller.DialDeviceStream)
	}
	h := native.SessionHost(m, detail, item, target)
	if h.Key == "" {
		return
	}
	h.Memory = &a.interactiveMemory
	h.Source = source
	h.Directory = a.directory
	h.Mobile = true
	h.Offset = offset
	check := h.Allowed
	h.Allowed = func(raw string, write bool) bool {
		if a.model != m || !a.pageCurrent(parent) {
			return false
		}
		if offset != 0 || raw != item.Text && item.Final {
			if offset > len(item.Text) || len(raw) > len(item.Text)-offset || item.Text[offset:offset+len(raw)] != raw {
				return false
			}
			raw = item.Text
		}
		return check(raw, write) && (!write || draft != nil && draft.target.session == sid && draft.current(a, parent) && !draft.pending() && draft.Doc != nil && !draft.Doc.Composing())
	}
	h.Append = func(text string) (func() bool, error) {
		return native.Append(draft.Doc, text, func() {
			if draft.Publish(m, draft.target.key) {
				a.save()
			}
			a.refresh()
		})
	}
	h.Ask = func(text string) error {
		if a.controller == nil || a.gitBlocksSend(detail.Session.WorkspaceID) {
			return errors.New("当前会话暂时无法追问")
		}
		in, err := m.BeginFollowup(sid, text)
		if err != nil {
			return err
		}
		a.presentAndDeliverSubmission(draft, in, "session.submit", "", ui.Rect{})
		return nil
	}
	native.Bind(options, h)
}
