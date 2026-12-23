package ui

import (
	"errors"
	"path/filepath"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/conversationui/interactive"
	"shioji/internal/domain"
)

func (v *View) bindInteractive(opts *markdown.Options, detail domain.SessionDetail, item domain.Item, offset int, source func() (string, bool)) {
	m := v.Model
	sid := detail.Session.ID
	target, _ := m.AttachmentTarget(v.ControllerDirectory(), detail.Session.WorkspaceID)
	h := interactive.SessionHost(m, detail, item, target)
	if h.Key == "" {
		return
	}
	h.Offset = offset
	h.Memory = &v.interactiveMemory
	h.Source = source
	if list := v.lists[sid]; item.Final && list != nil {
		h.OnHistoryLayout = func() {
			if list.el != nil {
				list.el.ResetFollowBaseline()
			}
		}
	}
	if v.StatePath != "" {
		h.Directory = filepath.Dir(v.StatePath)
	}
	check := h.Allowed
	h.Allowed = func(raw string, write bool) bool {
		if v.Model != m || m.SessionID != sid {
			return false
		}
		if offset != 0 || raw != item.Text && item.Final {
			if offset > len(item.Text) || len(raw) > len(item.Text)-offset || item.Text[offset:offset+len(raw)] != raw {
				return false
			}
			raw = item.Text
		}
		return check(raw, write) && (!write || m.ReadOnlyConversationReason() == "" && m.ArchivedContext() == "" && !v.loadingBlocksComposer())
	}
	h.Append = func(text string) (func() bool, error) {
		key := m.DraftKey()
		b := v.composerDocument(key)
		undo, err := interactive.Append(b.doc, text, func() { v.publishComposer(key, b); v.splitRoot().Sync() })
		return func() bool { return undo != nil && m.DraftKey() == key && v.composerDocument(key) == b && undo() }, err
	}
	h.Ask = func(text string) error {
		key, _ := v.gitQuery()
		if !v.canRetryMessage(sid) || v.gitBlocksSend(key) || v.composerDocument(m.DraftKey()).doc.Composing() {
			return errors.New("当前会话暂时无法追问")
		}
		in, err := m.BeginFollowup(sid, text)
		if err != nil {
			return err
		}
		v.submitNewTurn(in, n.Rect{})
		v.splitRoot().Sync()
		return nil
	}
	interactive.Bind(opts, h)
}
