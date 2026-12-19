package ui

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/ui/assets"
)

const (
	sidebarMinWidth         float32 = 224
	sidebarMaxWidth         float32 = 380
	sidebarCollapseDuration         = 220 * time.Millisecond
	sidebarNeedsPreviewCap          = 3
)

type navHistoryEntry struct {
	Kind        string
	SessionID   string
	WorkspaceID string
}

func (v *View) currentNavEntry() navHistoryEntry {
	root := v.splitRoot()
	switch {
	case root.devices:
		return navHistoryEntry{Kind: "devices"}
	case root.schedulePageOpen():
		return navHistoryEntry{Kind: "schedules"}
	case root.archive != nil && root.archive.open:
		return navHistoryEntry{Kind: "archive"}
	case root.focusedSessionID() != "":
		m := root.Model
		ws := m.WorkspaceID
		sid := root.focusedSessionID()
		if sid == m.SecondarySessionID && m.SecondaryWorkspaceID != "" {
			ws = m.SecondaryWorkspaceID
		}
		return navHistoryEntry{Kind: "session", SessionID: sid, WorkspaceID: ws}
	default:
		return navHistoryEntry{Kind: "home", WorkspaceID: root.Model.WorkspaceID}
	}
}

func (v *View) syncNavHistory() {
	root := v.splitRoot()
	if root.navHistoryApplying {
		root.navHistoryApplying = false
		return
	}
	cur := root.currentNavEntry()
	if len(root.navHistory) == 0 {
		root.navHistory = []navHistoryEntry{cur}
		root.navHistoryIdx = 0
		return
	}
	if root.navHistoryIdx >= 0 && root.navHistoryIdx < len(root.navHistory) && root.navHistory[root.navHistoryIdx] == cur {
		return
	}
	if root.navHistoryIdx < len(root.navHistory)-1 {
		root.navHistory = root.navHistory[:root.navHistoryIdx+1]
	}
	root.navHistory = append(root.navHistory, cur)
	const maxHistory = 60
	if len(root.navHistory) > maxHistory {
		root.navHistory = root.navHistory[len(root.navHistory)-maxHistory:]
	}
	root.navHistoryIdx = len(root.navHistory) - 1
}

func (v *View) canNavigateBack() bool {
	root := v.splitRoot()
	return root.navHistoryIdx > 0 && len(root.navHistory) > 1
}

func (v *View) canNavigateForward() bool {
	root := v.splitRoot()
	return root.navHistoryIdx >= 0 && root.navHistoryIdx < len(root.navHistory)-1
}

func (v *View) navigateHistory(delta int) bool {
	root := v.splitRoot()
	next := root.navHistoryIdx + delta
	if next < 0 || next >= len(root.navHistory) {
		return false
	}
	root.navHistoryIdx = next
	root.navHistoryApplying = true
	entry := root.navHistory[next]
	switch entry.Kind {
	case "devices":
		root.closeSchedulePage()
		if root.archive != nil {
			root.archive.open = false
		}
		root.openDeviceList()
	case "schedules":
		root.devices = false
		if root.archive != nil {
			root.archive.open = false
		}
		root.openSchedulePage()
	case "archive":
		root.devices = false
		root.closeSchedulePage()
		root.openArchive()
	case "session":
		root.navigateSession(entry.SessionID, entry.WorkspaceID)
	default:
		if entry.WorkspaceID != "" {
			root.Model.WorkspaceID = entry.WorkspaceID
		}
		root.home()
	}
	root.Sync()
	return true
}

func (v *View) toggleSidebarCollapsed() {
	root := v.splitRoot()
	root.Model.SidebarCollapsed = !root.Model.SidebarCollapsed
	root.Sync()
}

func (v *View) resolvedExpandedSidebarWidth(viewportWidth float32) float32 {
	root := v.splitRoot()
	w := root.Model.SidebarWidth
	if w <= 0 {
		w = navigationSidebarWidth(viewportWidth)
	}
	maxW := min(sidebarMaxWidth, max(sidebarMinWidth, viewportWidth-420))
	return min(max(w, sidebarMinWidth), maxW)
}

func (v *View) resolvedSidebarWidth(viewportWidth float32) float32 {
	if v.splitRoot().Model.SidebarCollapsed {
		return 0
	}
	return v.resolvedExpandedSidebarWidth(viewportWidth)
}

func (v *View) sidebarFixedControlsMetrics(viewportWidth float32) (left, gap, right float32) {
	contentW := max(v.resolvedExpandedSidebarWidth(viewportWidth)-1, sidebarMinWidth-1)
	titleStart, titleGap := float32(68), float32(2)
	if contentW < 235 {
		titleStart, titleGap = 62, 0
	}
	left = sidebarLeadingInset + titleStart
	gap = titleGap
	right = left + 3*toolbarActionSize + 2*gap
	return left, gap, right
}

func (v *View) sessionElapsedStart(s domain.Session) (time.Time, bool) {
	m := v.Model
	if since := m.SendingSince(s); !since.IsZero() {
		return since, true
	}
	var started time.Time
	if detail, ok := m.Details[s.ID]; ok {
		for i := len(detail.Turns) - 1; i >= 0; i-- {
			turn := detail.Turns[i]
			if turn.StartedAt != nil && !turn.StartedAt.IsZero() && (turn.Status.Active() || turn.CompletedAt == nil) {
				started = *turn.StartedAt
				break
			}
		}
	}
	if started.IsZero() {
		started = m.SessionUpdatedAt(s)
	}
	return started, !started.IsZero()
}

func formatSidebarElapsed(since, now time.Time) string {
	d := max(time.Duration(0), now.Sub(since))
	totalSec := int(d.Seconds())
	if totalSec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", totalSec/3600, (totalSec%3600)/60, totalSec%60)
	}
	return fmt.Sprintf("%02d:%02d", totalSec/60, totalSec%60)
}

// renderSidebarElapsedClock updates only this single Text node on each 1-second
// tick via liveClockText without rebuilding any surrounding view or row.
func renderSidebarElapsedClock(t *n.Theme, since time.Time, color style.Color) {
	family := ""
	if t != nil {
		family = t.Font
	} else if c := n.TryCurrent(); c != nil {
		family = n.Untrack(c.Theme).Font
	}
	font := n.Font{Family: family, Size: 11, Weight: 400, Features: "tnum"}
	liveClockText(font, 20, color, true, "00:00", func(now time.Time) (string, time.Duration) {
		elapsed := max(time.Duration(0), now.Sub(since))
		return formatSidebarElapsed(since, now), nextSecondTick(elapsed)
	}).Key("sidebar-elapsed").Role(n.RoleNone)
}

func navigationSessionCompactTime(stamp, now time.Time) string {
	if stamp.IsZero() {
		return ""
	}
	day := app.InputDay(stamp, now)
	switch day {
	case app.SessionInputToday:
		return stamp.In(now.Location()).Format("15:04")
	case app.SessionInputYesterday:
		return "昨天"
	case app.SessionInputEarlier:
		local := stamp.In(now.Location())
		if local.Year() == now.Year() {
			return local.Format("01/02")
		}
		return local.Format("2006/01")
	default:
		return ""
	}
}

type harnessMarkerState struct {
	colored   bool
	pending   int
	active    bool
	unread    bool
	failed    bool
	stopping  bool
	selected  bool
	status    domain.ExecutionState
	stopLabel string
	rowBg     style.Color
}

func (v *View) renderSessionHarnessMarker(t *n.Theme, s domain.Session, font n.Font, pending int, active, unread, failed, stopping, selected bool, stopLabel string, rowBg style.Color) n.Element {
	return v.renderSessionHarnessMarkerReactive(t, s, font, func() harnessMarkerState {
		return harnessMarkerState{
			colored:   pending > 0 || active || failed || (s.Status == domain.ExecutionCompleted && unread),
			pending:   pending,
			active:    active,
			unread:    unread,
			failed:    failed,
			stopping:  stopping,
			selected:  selected,
			status:    s.Status,
			stopLabel: stopLabel,
			rowBg:     rowBg,
		}
	})
}

func (v *View) renderSessionHarnessMarkerReactive(_ *n.Theme, s domain.Session, font n.Font, readState func() harnessMarkerState) n.Element {
	c := n.Current()
	const slotSize float32 = 16
	token := sessionHarnessIconToken(v.Model, s)

	// Center inside the 20-DIP text row; inlineCenterOffset shifts up slightly to match Han/Latin ink center.
	offsetY := -inlineCenterOffset(s.Title, font) / 2
	slot := n.Box().Key("harness-slot:"+s.ID).
		Style(style.Width(slotSize), style.Height(slotSize), style.NoShrink(true), style.AlignSelf(style.Center), style.Y(offsetY)).
		Label(func() string {
			st := readState()
			switch {
			case st.pending > 0:
				return "会话等待状态：" + s.ID
			case st.active:
				return "会话运行状态：" + s.ID
			case st.stopping || st.status == domain.ExecutionInterrupted || st.status == domain.ExecutionAbandoned:
				return st.stopLabel
			case st.failed:
				return "执行失败：" + s.ID
			case st.status == domain.ExecutionCompleted && st.unread:
				return "已完成未读：" + s.ID
			default:
				return "会话图标：" + s.ID
			}
		}).
		Tooltip(func() string {
			st := readState()
			if st.pending == 0 && !st.active && (st.stopping || st.status == domain.ExecutionInterrupted || st.status == domain.ExecutionAbandoned) {
				return st.stopLabel
			}
			return ""
		})

	colorDuration := motionAnimation(220 * time.Millisecond).Duration

	// Optical sizing per harness so all 4 marks carry equal visual weight in the 16×16 slot.
	iconW, iconH := float32(13.5), float32(13.5)
	switch token {
	case "deepseek":
		iconW, iconH = 15, 11.2
	case "antigravity":
		iconW, iconH = 13.5, 12.8
	}
	left := (slotSize - iconW) / 2
	top := (slotSize - iconH) / 2

	mutedColorFn := func() style.Color {
		st := readState()
		if st.selected && !st.colored {
			return style.Palette.TextMuted.Alpha(.88)
		}
		return style.Palette.TextMuted.Alpha(.68)
	}

	slot.Children(func() {
		if token == "antigravity" {
			// Cross-fade between official full-color AGY gradient and tight monochrome mark (identical viewBox).
			mixAnim := n.AnimateTo(func() float32 {
				if readState().colored {
					return 1
				}
				return 0
			}, motionAnimation(220*time.Millisecond))
			n.Icon(assets.AntigravityMonoTight).Key("agy-mono").Style(
				style.Position(style.Absolute),
				style.Left(left),
				style.Top(top),
				style.Width(iconW),
				style.Height(iconH),
				style.TextColor(mutedColorFn),
				n.LiveOpacity(func() float32 { return 1 - mixAnim.Get() }),
			).Role(n.RoleNone)
			n.Image(assets.AntigravityColor).Key("agy-color").Style(
				style.Position(style.Absolute),
				style.Left(left),
				style.Top(top),
				style.Width(iconW),
				style.Height(iconH),
				n.LiveOpacity(mixAnim),
			).Role(n.RoleNone)
		} else {
			var icon *n.SVG
			switch token {
			case "openai":
				icon = assets.OpenAITight
			case "deepseek":
				icon = assets.DeepSeekTight
			case "claude":
				icon = assets.Claude
			default:
				icon = harnessIcon(domain.HarnessDescriptor{Icon: token})
			}
			inkFn := func() style.Color {
				st := readState()
				if !st.colored {
					return mutedColorFn()
				}
				dark := c.Theme().Dark
				if brand, ok := assets.HarnessBrandColor(token, dark); ok {
					return brand
				}
				return style.Palette.Text
			}
			n.Icon(icon).Key("harness-glyph").Style(
				style.Position(style.Absolute),
				style.Left(left),
				style.Top(top),
				style.Width(iconW),
				style.Height(iconH),
				style.TextColor(inkFn),
				n.Animate(&n.Transition{Animation: n.Animation{Duration: colorDuration, Ease: n.EaseOut}, Colors: true}),
			).Role(n.RoleNone)
		}

		// Corner semantic micro-dot only for active / pending / failed.
		// Completed-unread stays pure brand-colored and fades cleanly to gray when clicked.
		dotKeyFn := func() string {
			st := readState()
			switch {
			case st.pending > 0:
				return "harness-dot:pending"
			case st.active:
				return "harness-dot:active"
			case st.failed:
				return "harness-dot:failed"
			default:
				return ""
			}
		}
		n.DynamicOn(dotKeyFn, func(dotKey string) {
			if dotKey == "" {
				return
			}
			started := c.Now()
			dot := n.Box().Key(dotKey).
				Style(style.Position(style.Absolute), style.Right(-1), style.Bottom(-1), style.Width(6.5), style.Height(6.5)).
				PassThrough(true).Role(n.RoleNone)
			dot.Draw(func(p *n.Painter, r n.Rect) {
				st := n.Untrack(readState)
				th := p.Theme()
				p.Fill(r, st.rowBg, r.H/2)
				inner := n.Rect{X: r.X + 1.1, Y: r.Y + 1.1, W: r.W - 2.2, H: r.H - 2.2}
				var dotColor style.Color
				breathing := false
				switch dotKey {
				case "harness-dot:pending":
					dotColor = th.Warning
					if !th.Dark {
						dotColor = style.Hex("#b45309")
					}
				case "harness-dot:active":
					dotColor = th.Success
					breathing = true
				case "harness-dot:failed":
					dotColor = th.Danger
				}
				fill := dotColor
				if breathing && !p.ReduceMotion() {
					phase := math.Mod(p.Now().Sub(started).Seconds(), 2.2) / 2.2
					alpha := float32(0.45 + 0.55*0.5*(1+math.Cos(2*math.Pi*phase)))
					fill = dotColor.Alpha(alpha)
					p.AnimationFrameRate(30)
				}
				p.Fill(inner, fill, inner.H/2)
			})
		})
	})
	return slot
}
