package ui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

const undoToastDuration = 5 * time.Second

var undoArchiveIcon = svg("M3 4.5h14v3H3zM4.5 7.5v8a1 1 0 0 0 1 1h9a1 1 0 0 0 1-1v-8M8 11h4")

type undoToastKind int

const (
	undoArchiveSession undoToastKind = iota + 1
	undoUnpinSession
)

type undoToastState struct {
	id           uint64
	kind         undoToastKind
	connectionID string
	workspaceID  string
	sessionID    string
	title        string
	revision     int64
	ref          app.SessionLocation
	remaining    time.Duration
	lastTick     time.Time
	busy         bool
	paused       bool
}

var (
	undoToastBoxStyle = s.Of(
		s.Position(s.Absolute),
		s.Radius(9),
		s.Background(colorRaised),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: s.RGBA(0, 0, 0, .14)}),
		s.Overflow(s.Clip),
		s.Gap(0),
		liftFadeStyle(180*time.Millisecond, 140*time.Millisecond, 8, 6),
	)
	undoToastButtonStyle = s.Of(
		s.Height(24),
		s.Padding(0, 9),
		s.Radius(6),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Gap(4),
		s.Align(s.Center),
	)
)

func (v *View) showUndoArchive(connectionID, workspaceID, sessionID, title string, revision int64, ref app.SessionLocation) {
	root := v.splitRoot()
	root.undoToastSeq++
	if strings.TrimSpace(title) == "" {
		title = "未命名会话"
	}
	root.undoToast = &undoToastState{
		id:           root.undoToastSeq,
		kind:         undoArchiveSession,
		connectionID: connectionID,
		workspaceID:  workspaceID,
		sessionID:    sessionID,
		title:        title,
		revision:     revision,
		ref:          ref,
		remaining:    undoToastDuration,
	}
	root.bump(root.signals().undoToastRev)
}

func (v *View) showUndoUnpin(sess domain.Session, ref app.SessionLocation) {
	root := v.splitRoot()
	root.undoToastSeq++
	title := strings.TrimSpace(sess.Title)
	if title == "" {
		title = "未命名会话"
	}
	root.undoToast = &undoToastState{
		id:          root.undoToastSeq,
		kind:        undoUnpinSession,
		workspaceID: sess.WorkspaceID,
		sessionID:   sess.ID,
		title:       title,
		ref:         ref,
		remaining:   undoToastDuration,
	}
	root.bump(root.signals().undoToastRev)
}

func (v *View) visibleNavigationOrder() []app.SessionLocation {
	root := v.splitRoot()
	if len(root.lastVisibleSessions) > 0 {
		return root.lastVisibleSessions
	}
	m := root.Model
	if m == nil {
		return nil
	}
	seen := map[string]bool{}
	var order []app.SessionLocation
	for _, ref := range m.Navigation.Pinned {
		if seen[ref.SessionID] {
			continue
		}
		for _, sess := range m.Snapshot.Sessions {
			if sess.ID == ref.SessionID && !sess.Archived {
				seen[sess.ID] = true
				order = append(order, ref)
				break
			}
		}
	}
	for _, w := range m.NavigationWorkspaces() {
		if w.Archived {
			continue
		}
		for _, sess := range m.NavigationSessions(w) {
			if sess.Archived || seen[sess.ID] {
				continue
			}
			seen[sess.ID] = true
			order = append(order, app.SessionLocation{DeviceID: w.DeviceID, WorkspaceID: w.ID, SessionID: sess.ID})
		}
	}
	return order
}

// selectAdjacentAfterArchive moves focus to the next visible session in the
// navigation list (or the previous one if archiving the last item, or Home if
// no other visible session remains).
func (v *View) selectAdjacentAfterArchive(archivedSessionID string) {
	root := v.splitRoot()
	m := root.Model
	if m == nil || archivedSessionID == "" {
		return
	}
	if m.SecondarySessionID == archivedSessionID {
		root.closeParallel()
	}
	if m.SessionID != archivedSessionID {
		return
	}
	order := root.visibleNavigationOrder()
	isAvailable := func(loc app.SessionLocation) bool {
		if loc.SessionID == "" || loc.SessionID == archivedSessionID {
			return false
		}
		if root.pendingArchiveChange(loc.WorkspaceID, loc.SessionID) != nil {
			return false
		}
		for _, sess := range m.Snapshot.Sessions {
			if sess.ID == loc.SessionID {
				return !sess.Archived
			}
		}
		return false
	}
	idx := -1
	for i, loc := range order {
		if loc.SessionID == archivedSessionID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		for i := idx + 1; i < len(order); i++ {
			if isAvailable(order[i]) {
				root.navigateDuringSidebarMotion(order[i].SessionID, order[i].WorkspaceID)
				return
			}
		}
		for i := idx - 1; i >= 0; i-- {
			if isAvailable(order[i]) {
				root.navigateDuringSidebarMotion(order[i].SessionID, order[i].WorkspaceID)
				return
			}
		}
	} else {
		for _, loc := range order {
			if isAvailable(loc) {
				root.navigateDuringSidebarMotion(loc.SessionID, loc.WorkspaceID)
				return
			}
		}
	}
	root.home()
}

func (v *View) triggerUndoToast() bool {
	root := v.splitRoot()
	u := root.undoToast
	if u == nil || u.busy || u.remaining <= 0 {
		return false
	}
	switch u.kind {
	case undoArchiveSession:
		rev := u.revision
		for _, sess := range root.Model.Snapshot.Sessions {
			if sess.ID == u.sessionID {
				rev = sess.Revision
				break
			}
		}
		u.busy = true
		if root.changeArchive(u.workspaceID, u.sessionID, false, rev) {
			root.undoToast = nil
			root.navigateSession(u.sessionID, u.workspaceID)
			root.bump(root.signals().undoToastRev)
			root.Sync()
			return true
		}
		u.busy = false
		root.bump(root.signals().undoToastRev)
		return false
	case undoUnpinSession:
		ref := u.ref
		root.undoToast = nil
		root.navigationChange(func(m *app.Model) error { return m.SetSessionPinned(ref, true) })
		root.bump(root.signals().undoToastRev)
		root.Sync()
		return true
	}
	return false
}

func (v *View) undoToastOverlay(_ *n.Theme) {
	if v.parent != nil {
		return
	}
	c := n.Current()
	sig := v.signals()
	size := c.Size()

	dismiss := func() {
		if v.undoToast != nil {
			v.undoToast = nil
			v.bump(sig.undoToastRev)
		}
	}

	n.Overlay(func() {
		n.DynamicOn(func() uint64 {
			sig.undoToastRev.Get()
			if v.undoToast == nil {
				return 0
			}
			return v.undoToast.id
		}, func(id uint64) {
			u := v.undoToast
			if id == 0 || u == nil || u.id != id {
				return
			}
			hovered := n.NewSignal(false)
			busy := n.NewSignal(u.busy)
			remaining := n.NewSignal(u.remaining)
			lastTick := c.Now()

			bottomTarget := func() float32 {
				sig.route.Get()
				sig.overlayRev.Get()
				bottomY := float32(22)
				if !v.devices && !v.schedulePageOpen() && (v.archive == nil || !v.archive.open) && v.workspaceEditor == nil && v.Model.SessionID != "" && v.dockHeight > 0 {
					bottomY = v.dockHeight + 18
					if v.returnToLatestVisible {
						bottomY = v.dockHeight + 52
					}
				}
				return bottomY
			}
			bottomAnim := n.AnimateTo(bottomTarget, motionAnimation(160*time.Millisecond))

			boxWidth := func() float32 {
				width := size.Get().Width
				return min(float32(410), max(float32(320), width-32))
			}
			leftPos := func() float32 {
				sig.route.Get()
				sig.sidebarOpen.Get()
				sig.sidebarRev.Get()
				width := size.Get().Width
				boxW := boxWidth()
				paneLeft := float32(0)
				if !(v.devices && v.skillReturn == nil) {
					paneLeft = v.resolvedSidebarWidth(width)
				}
				paneW := max(boxW, width-paneLeft)
				return max(float32(16), paneLeft+(paneW-boxW)/2)
			}

			msg := fmt.Sprintf("已归档「%s」", u.title)
			if u.kind == undoUnpinSession {
				msg = fmt.Sprintf("已取消置顶「%s」", u.title)
			}

			toast := n.Column().Key(fmt.Sprintf("undo-toast:%d", u.id)).
				Style(
					undoToastBoxStyle,
					s.Left(func() s.Length { return s.Offset(leftPos()) }),
					s.Width(func() s.Length { return s.Px(boxWidth()) }),
					s.Bottom(func() s.Length { return s.Offset(bottomAnim.Get()) }),
				).
				Label("撤销提示").
				OnHover(func(in bool) { hovered.Set(in) }).
				OverlayShortcut(0, n.KeyEscape, dismiss)

			var cancelTick func()
			stopTick := func() {
				if cancelTick != nil {
					cancelTick()
					cancelTick = nil
				}
			}
			var scheduleTick func()
			scheduleTick = func() {
				stopTick()
				if u.paused || u.busy || v.undoToast != u {
					return
				}
				rem := remaining.Peek()
				if rem <= 0 {
					dismiss()
					return
				}
				lastTick = c.Now()
				wait := min(16*time.Millisecond, max(time.Millisecond, rem))
				cancelTick = c.After(wait, func() {
					cancelTick = nil
					if v.undoToast != u || u.paused || u.busy {
						return
					}
					now := c.Now()
					nextRem := remaining.Peek() - now.Sub(lastTick)
					lastTick = now
					u.remaining = nextRem
					if nextRem <= 0 {
						remaining.Set(0)
						dismiss()
						return
					}
					remaining.Set(nextRem)
					scheduleTick()
				})
			}

			n.Watch(func() bool {
				return hovered.Get() || toast.FocusWithin() || busy.Get()
			}, func(paused, _ bool) {
				u.paused = paused
				if paused {
					stopTick()
				} else {
					scheduleTick()
				}
			})
			scheduleTick()
			n.OnCleanup(stopTick)

			toast.Children(func() {
				n.Row().Style(s.Width(s.Fill), s.Padding(9, 10, 9, 12), s.Gap(10), s.Align(s.Center)).Children(func() {
					n.Icon(undoArchiveIcon).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
					n.Text(msg).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12.5), s.FixedLineHeight(18), s.TextColor(s.Palette.Text), s.MaxLines(1))
					undoBtn := control(6).Style(undoToastButtonStyle).
						Label("撤销").Tooltip("撤销（Cmd+Z）").Disabled(busy)
					undoBtn.Children(func() {
						n.Icon(markupUndoIcon).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted))
						n.Text("撤销").Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(16), s.TextColor(s.Palette.Text), s.SingleLine(true))
					})
					undoBtn.OnClick(func() {
						busy.Set(true)
						if !v.triggerUndoToast() {
							busy.Set(false)
						}
					})
					iconButton(closeIcon, "关闭提示").Style(s.Width(22), s.Height(22)).OnClick(dismiss)
				})
				n.Box().Style(s.Width(s.Fill), s.Height(2), s.Background(colorUndoTrack), s.Overflow(s.Clip)).Children(func() {
					n.Box().Style(
						s.Width(func() s.Length {
							p := float32(remaining.Get()) / float32(undoToastDuration)
							p = max(0, min(1, p))
							return s.Percent(p * 100)
						}),
						s.Height(2),
						s.Background(colorUndoFill),
					)
				})
			})
		})
	})
}
