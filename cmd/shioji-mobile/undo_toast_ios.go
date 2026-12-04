package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const mobileUndoToastDuration = 6 * time.Second

type mobileUndoToast struct {
	message   string
	expiresAt time.Time
	busy      bool
	undo      func()
}

func (a *mobileApp) showArchiveUndoToast(session domain.Session) {
	title := strings.TrimSpace(session.Title)
	if title == "" {
		title = "未命名会话"
	}
	root := a.splitRoot()
	var toast *mobileUndoToast
	toast = &mobileUndoToast{
		message:   fmt.Sprintf("已归档「%s」", title),
		expiresAt: time.Now().Add(mobileUndoToastDuration),
		undo: func() {
			if toast.busy {
				return
			}
			toast.busy = true
			if a.preview {
				for i := range a.model.Snapshot.Sessions {
					if a.model.Snapshot.Sessions[i].ID == session.ID {
						a.model.Snapshot.Sessions[i].Archived = false
						a.model.Snapshot.Sessions[i].ArchivedAt = nil
						break
					}
				}
				if root.undoToast == toast {
					root.undoToast = nil
				}
				a.refresh()
				return
			}
			if a.controller == nil || !a.model.Connected {
				toast.busy = false
				a.refresh()
				return
			}
			req := &mobileRequest{}
			input := protocol.SessionChangeInput{
				SessionID: session.ID,
				Revision:  session.Revision,
				Archived:  false,
			}
			a.pageJob(a.home, req, "session.archive", input, decodePage(func(restored domain.Session) error {
				a.applySessionArchiveResult(restored)
				if root.undoToast == toast {
					root.undoToast = nil
				}
				return nil
			}))
		},
	}
	root.undoToast = toast
	// Focus continuity: if the archived session is currently focused, shift to
	// the next available unarchived session in the same workspace.
	if a.model.SessionID == session.ID {
		nextID := ""
		for _, cand := range a.model.Snapshot.Sessions {
			if cand.ID != session.ID && !cand.Archived && cand.WorkspaceID == session.WorkspaceID {
				nextID = cand.ID
				break
			}
		}
		a.model.SessionID = nextID
	}
}

// sessionListUndoToast renders the floating monochrome Undo Toast at the bottom
// of the session list (above the safe area / compose button) for 6 seconds.
func (a *mobileApp) sessionListUndoToast(c *ui.Context) {
	root := a.splitRoot()
	toast := root.undoToast
	if toast == nil {
		return
	}
	now := c.Now()
	if !toast.expiresAt.IsZero() && !now.Before(toast.expiresAt) {
		root.undoToast = nil
		return
	}
	if !toast.expiresAt.IsZero() {
		c.After(toast.expiresAt.Sub(now))
	}
	p := palette(c)
	insetRight := float32(16)
	if !a.prominentCompose {
		insetRight = max(insetRight, 16+mobileTapSize(c)+12)
	}
	ui.Row(c.Key("session-list-undo-toast")).Absolute().Left(16).Right(insetRight).Bottom(16).
		ZIndex(4).Transition(sessionListStatusTransition).Children(func() {
		floatingSurface(c, ui.Row(c.Key("undo-toast-card")).FillWidth().MinHeight(44).
			Padding(6, 10, 6, 14).Gap(8).AlignItems(ui.Center), 14).Children(func() {
			oneLine(c, toast.message, 13.5, p.ink).Grow(1).MinWidth(0).Ellipsis("…").Role(ui.RoleStatus)
			if toast.undo != nil {
				mobileButton(c.Key("undo-toast-btn"), "撤销归档", toast.undo).
					MinHeight(32).PaddingX(10).Radius(8).Background(p.selected).
					Disabled(toast.busy).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Icon(c, undoSymbol).Size(13, 13).TextColor(p.ink).PassThrough()
					oneLine(c, "撤销", 13, p.ink).FontWeight(600).PassThrough()
				})
			}
			iconButton(c.Key("undo-toast-close"), "关闭提示", closeSymbol, 12, func() {
				if root.undoToast == toast {
					root.undoToast = nil
					a.refresh()
				}
			}).MinWidth(30).MinHeight(30)
		})
	})
}
