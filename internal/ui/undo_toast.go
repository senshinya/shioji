package ui

import (
	"fmt"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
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
	root.services.Invalidate()
}

func (v *View) showUndoUnpin(s domain.Session, ref app.SessionLocation) {
	root := v.splitRoot()
	root.undoToastSeq++
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = "未命名会话"
	}
	root.undoToast = &undoToastState{
		id:          root.undoToastSeq,
		kind:        undoUnpinSession,
		workspaceID: s.WorkspaceID,
		sessionID:   s.ID,
		title:       title,
		ref:         ref,
		remaining:   undoToastDuration,
	}
	root.services.Invalidate()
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
		for _, s := range m.Snapshot.Sessions {
			if s.ID == ref.SessionID && !s.Archived {
				seen[s.ID] = true
				order = append(order, ref)
				break
			}
		}
	}
	for _, w := range m.NavigationWorkspaces() {
		if w.Archived {
			continue
		}
		for _, s := range m.NavigationSessions(w) {
			if s.Archived || seen[s.ID] {
				continue
			}
			seen[s.ID] = true
			order = append(order, app.SessionLocation{DeviceID: w.DeviceID, WorkspaceID: w.ID, SessionID: s.ID})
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
		for _, s := range m.Snapshot.Sessions {
			if s.ID == loc.SessionID {
				return !s.Archived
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
				root.navigateSession(order[i].SessionID, order[i].WorkspaceID)
				return
			}
		}
		for i := idx - 1; i >= 0; i-- {
			if isAvailable(order[i]) {
				root.navigateSession(order[i].SessionID, order[i].WorkspaceID)
				return
			}
		}
	} else {
		for _, loc := range order {
			if isAvailable(loc) {
				root.navigateSession(loc.SessionID, loc.WorkspaceID)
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
		for _, s := range root.Model.Snapshot.Sessions {
			if s.ID == u.sessionID {
				rev = s.Revision
				break
			}
		}
		u.busy = true
		if root.changeArchive(u.workspaceID, u.sessionID, false, rev) {
			root.undoToast = nil
			root.navigateSession(u.sessionID, u.workspaceID)
			return true
		}
		u.busy = false
		return false
	case undoUnpinSession:
		ref := u.ref
		root.undoToast = nil
		root.navigationChange(func(m *app.Model) error { return m.SetSessionPinned(ref, true) })
		return true
	}
	return false
}

func (v *View) undoToastOverlay(c *n.Context, t *n.Theme) {
	if v.parent != nil {
		return
	}
	now := c.Now()
	n.Overlay(c.Key("undo-toast"), func() {
		u := v.undoToast
		if u == nil {
			return
		}
		if !u.paused && !u.busy && !u.lastTick.IsZero() {
			u.remaining -= now.Sub(u.lastTick)
		}
		u.lastTick = now
		if u.remaining <= 0 {
			v.undoToast = nil
			return
		}
		width, _ := c.Size()
		boxW := min(float32(410), max(float32(320), width-32))
		paneLeft := float32(0)
		if !(v.devices && v.skillReturn == nil) {
			paneLeft = navigationSidebarWidth(width)
		}
		paneW := max(boxW, width-paneLeft)
		left := max(float32(16), paneLeft+(paneW-boxW)/2)
		bottomY := float32(22)
		if !v.devices && !v.schedulePageOpen() && (v.archive == nil || !v.archive.open) && v.workspaceEditor == nil && v.Model.SessionID != "" && v.dockHeight > 0 {
			bottomY = v.dockHeight + 18
			if v.returnToLatestVisible {
				bottomY = v.dockHeight + 52
			}
		}
		toast := n.Column(c.Key(fmt.Sprintf("undo-toast:%d", u.id))).
			Absolute().Left(left).Width(boxW).
			Radius(9).Background(raised(t)).Border(1, t.Border).
			Shadow(0, 8, 24, 0, n.RGBA(0, 0, 0, .14)).Clip().Gap(0).Label("撤销提示").
			Transition(liftFadeMotion(c, 180*time.Millisecond, 140*time.Millisecond, 8, 6))
		if c.Preferences().ReduceMotion {
			toast.Bottom(toast.Jump("toast-bottom", bottomY))
		} else {
			toast.Bottom(toast.AnimateTo("toast-bottom", bottomY, motionAnimation(c, 160*time.Millisecond)))
		}
		dismissed := toast.OverlayShortcut(0, n.KeyEscape)
		u.paused = toast.Hovered() || toast.FocusWithin()
		if !u.paused && !u.busy && !dismissed {
			c.After(min(16*time.Millisecond, max(time.Millisecond, u.remaining)))
		}
		msg := fmt.Sprintf("已归档「%s」", u.title)
		if u.kind == undoUnpinSession {
			msg = fmt.Sprintf("已取消置顶「%s」", u.title)
		}
		progress := float32(u.remaining) / float32(undoToastDuration)
		if progress < 0 {
			progress = 0
		}
		if progress > 1 {
			progress = 1
		}
		toast.Children(func() {
			n.Row(c).FillWidth().Padding(9, 10, 9, 12).Gap(10).AlignItems(n.Center).Children(func() {
				n.Icon(c, undoArchiveIcon).Size(14, 14).TextColor(t.TextMuted).Shrink(0)
				n.Text(c, msg).Grow(1).MinWidth(0).FontSize(12.5).FixedLineHeight(18).TextColor(t.Text).MaxLines(1)
				undoBtn := control(c.Key("undo-action"), 6).Height(24).PaddingX(9).Radius(6).
					Background(t.Background).Border(1, t.Border).Gap(4).AlignItems(n.Center).
					Label("撤销").Tooltip("撤销（Cmd+Z）").Disabled(u.busy)
				undoBtn.Children(func() {
					n.Icon(c, markupUndoIcon).Size(12, 12).TextColor(t.TextMuted)
					n.Text(c, "撤销").FontSize(12).FontWeight(500).FixedLineHeight(16).TextColor(t.Text).SingleLine()
				})
				if undoBtn.Clicked() {
					v.triggerUndoToast()
				}
				if iconButton(c, closeIcon, "关闭提示").Size(22, 22).Clicked() {
					v.undoToast = nil
				}
			})
			trackBg := n.RGBA(0, 0, 0, .06)
			fillBg := n.RGBA(0, 0, 0, .34)
			if t.Dark {
				trackBg = n.RGBA(255, 255, 255, .08)
				fillBg = n.RGBA(255, 255, 255, .42)
			}
			n.Box(c).FillWidth().Height(2).Background(trackBg).Clip().Children(func() {
				n.Box(c).Width(boxW * progress).Height(2).Background(fillBg)
			})
		})
		if dismissed {
			v.undoToast = nil
			c.AnimationFrame()
		}
	})
}
