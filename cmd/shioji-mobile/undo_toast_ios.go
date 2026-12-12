package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	now := time.Now()
	if ctx := root.uiContext(); ctx != nil {
		now = ctx.Now()
	}
	var toast *mobileUndoToast
	toast = &mobileUndoToast{
		message:   fmt.Sprintf("已归档「%s」", title),
		expiresAt: now.Add(mobileUndoToastDuration),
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
func (a *mobileApp) sessionListUndoToast(menu *contextMenuFrame) {
	c := ui.Current()
	root := a.splitRoot()
	sig := root.signals()
	p := mobilePalette
	trackBg := s.LightDark(s.RGBA(0, 0, 0, .06), s.RGBA(255, 255, 255, .08))
	fillBg := s.LightDark(s.RGBA(0, 0, 0, .34), s.RGBA(255, 255, 255, .42))
	ui.Dynamic(func() {
		sig.toastRev.Get()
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
			cancel := c.After(rem, func() {
				if root.undoToast == toast && !toast.isBusy() {
					root.undoToast = nil
					root.bump(sig.toastRev)
				}
			})
			ui.OnCleanup(cancel)
		}
		insetRight := float32(16)
		if !a.prominentCompose {
			insetRight = max(insetRight, 16+mobileTapSize()+12)
		}
		ui.Row().Key("session-list-undo-toast").Style(
			s.Position(s.Absolute), s.Left(16), s.Right(insetRight), s.Bottom(16), s.ZIndex(4),
			mobileLiftFadeStyle(200*time.Millisecond, 10),
		).Children(func() {
			card := floatingSurface(ui.Column().Key("undo-toast-card").Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Gap(0)), 14)
			if menu != nil {
				menu.exclude(card)
			}
			card.Children(func() {
				ui.Row().Key("undo-toast-body").Style(s.Width(s.Fill), s.MinHeight(42), s.Padding(6, 10, 6, 14), s.Gap(8), s.Align(s.Center)).Children(func() {
					oneLine(toast.message, 13.5, p.ink).Style(s.Grow(1), s.MinWidth(0), s.Ellipsis("…")).Role(ui.RoleStatus)
					if toast.undo != nil {
						mobileButton("撤销归档", toast.undo).Key("undo-toast-action").
							Style(s.MinHeight(32), s.Padding(0, 10, 0, 10), s.Radius(8), s.Background(p.selected), s.Align(s.Center), s.Gap(4)).Disabled(busy).Children(func() {
							ui.Icon(undoSymbol).Style(s.Width(13), s.Height(13), s.TextColor(p.ink)).PassThrough(true)
							oneLine("撤销", 13, p.ink).Style(s.FontWeight(600)).PassThrough(true)
						})
					}
					iconButton("关闭提示", closeSymbol, 12, func() {
						if root.undoToast == toast {
							root.undoToast = nil
							a.refresh()
						}
					}).Key("undo-toast-close").Style(s.MinWidth(30), s.MinHeight(30))
				})
				if hasExpiry {
					expiresAt := toast.expiresAt
					paused := busy
					var pausedRem time.Duration
					if toast.inFlight != nil {
						pausedRem = toast.inFlight.pausedRem
					}
					ui.Box().Key("undo-toast-track").Style(s.Width(s.Fill), s.Height(2), s.Background(trackBg), s.Overflow(s.Clip)).Draw(func(p *ui.Painter, r ui.Rect) {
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
						if !paused && !sig.appearanceSig.Peek().ReduceMotion {
							p.RepaintAfter(min(33*time.Millisecond, max(time.Millisecond, rem)))
						}
					})
				}
			})
		})
	})
}
