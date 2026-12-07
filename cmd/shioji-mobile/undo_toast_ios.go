package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const mobileUndoToastDuration = 6 * time.Second

type mobileUndoInFlight struct {
	req        *mobileRequest
	pausedRem  time.Duration
	owner      *mobileApp
	model      *app.Model
	controller *app.Controller
	epoch      string
}

func (f *mobileUndoInFlight) stale() bool {
	if f == nil || f.owner == nil {
		return false
	}
	return f.owner.closed ||
		f.owner.controller != f.controller ||
		f.owner.model == nil ||
		f.owner.model != f.model ||
		f.owner.model.ConnectionEpoch != f.epoch
}

type mobileUndoToast struct {
	message   string
	expiresAt time.Time
	inFlight  *mobileUndoInFlight // nil = counting down; non-nil = undo RPC in flight
	undo      func()
}

func (toast *mobileUndoToast) isBusy() bool {
	return toast.inFlight != nil && toast.inFlight.req.busy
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
			if toast.isBusy() {
				return
			}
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
				a.refresh()
				return
			}
			flight := &mobileUndoInFlight{
				req:        &mobileRequest{},
				pausedRem:  max(0, time.Until(toast.expiresAt)),
				owner:      a,
				model:      a.model,
				controller: a.controller,
				epoch:      a.model.ConnectionEpoch,
			}
			toast.inFlight = flight
			input := protocol.SessionChangeInput{
				SessionID: session.ID,
				Revision:  session.Revision,
				Archived:  false,
			}
			a.runPageJobResult(nil, a.home, flight.req, "session.archive", input, nil, func(data json.RawMessage, err error) error {
				if toast.inFlight != flight {
					return nil
				}
				toast.inFlight = nil
				if err != nil {
					toast.expiresAt = time.Now().Add(mobileUndoToastDuration)
					return err
				}
				var restored domain.Session
				if err := json.Unmarshal(data, &restored); err != nil {
					toast.expiresAt = time.Now().Add(mobileUndoToastDuration)
					return err
				}
				a.applySessionArchiveResult(restored)
				if root.undoToast == toast {
					root.undoToast = nil
				}
				return nil
			})
			if toast.inFlight == flight && !flight.req.busy {
				toast.inFlight = nil
			}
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
func (a *mobileApp) sessionListUndoToast(c *ui.Context, menu *contextMenuFrame) {
	root := a.splitRoot()
	toast := root.undoToast
	if toast == nil {
		return
	}
	now := c.Now()
	if f := toast.inFlight; f != nil {
		if f.stale() {
			toast.inFlight = nil
			if !toast.expiresAt.IsZero() {
				toast.expiresAt = now.Add(mobileUndoToastDuration)
			}
		} else if !f.req.busy {
			toast.inFlight = nil
		}
	}
	busy := toast.isBusy()
	hasExpiry := !toast.expiresAt.IsZero()
	if hasExpiry && !busy {
		rem := toast.expiresAt.Sub(now)
		if rem <= 0 {
			root.undoToast = nil
			return
		}
		c.After(rem)
	}
	p := palette(c)
	insetRight := float32(16)
	if !a.prominentCompose {
		insetRight = max(insetRight, 16+mobileTapSize(c)+12)
	}
	trackBg := ui.RGBA(0, 0, 0, .06)
	fillBg := ui.RGBA(0, 0, 0, .34)
	if c.Theme().Dark {
		trackBg = ui.RGBA(255, 255, 255, .08)
		fillBg = ui.RGBA(255, 255, 255, .42)
	}
	ui.Row(c.Key("session-list-undo-toast")).Absolute().Left(16).Right(insetRight).Bottom(16).
		ZIndex(4).Transition(mobileLiftFade(c, 200*time.Millisecond, 10)).Children(func() {
		card := floatingSurface(c, ui.Column(c.Key("undo-toast-card")).FillWidth().Clip().Gap(0), 14)
		if menu != nil {
			menu.exclude(card)
		}
		card.Children(func() {
			ui.Row(c.Key("undo-toast-body")).FillWidth().MinHeight(42).
				Padding(6, 10, 6, 14).Gap(8).AlignItems(ui.Center).Children(func() {
				oneLine(c, toast.message, 13.5, p.ink).Grow(1).MinWidth(0).Ellipsis("…").Role(ui.RoleStatus)
				if toast.undo != nil {
					mobileButton(c.Key("undo-toast-btn"), "撤销归档", toast.undo).
						MinHeight(32).PaddingX(10).Radius(8).Background(p.selected).
						Disabled(busy).AlignItems(ui.Center).Gap(4).Children(func() {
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
			if hasExpiry {
				expiresAt := toast.expiresAt
				paused := busy
				var pausedRem time.Duration
				if toast.inFlight != nil {
					pausedRem = toast.inFlight.pausedRem
				}
				reduceMotion := c.Preferences().ReduceMotion
				ui.Box(c.Key("undo-toast-track")).FillWidth().Height(2).Background(trackBg).Clip().Draw(func(p *ui.Painter, r ui.Rect) {
					rem := pausedRem
					if !paused {
						rem = expiresAt.Sub(p.Now())
					}
					if rem <= 0 {
						return
					}
					frac := float32(rem) / float32(mobileUndoToastDuration)
					if frac > 1 {
						frac = 1
					}
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * frac, H: r.H}, fillBg, 0)
					if !paused && !reduceMotion {
						p.After(min(33*time.Millisecond, max(time.Millisecond, rem)))
					}
				})
			}
		})
	})
}
