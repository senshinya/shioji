package ui

import (
	"fmt"
	"math"
	"time"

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
		root.devices = true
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
	return true
}

func (v *View) toggleSidebarCollapsed() {
	root := v.splitRoot()
	root.Model.SidebarCollapsed = !root.Model.SidebarCollapsed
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

// renderSidebarElapsedClock paints the ticking MM:SS elapsed time on the GPU
// without triggering full View rebuilds on every 1-second tick.
func renderSidebarElapsedClock(c *n.Context, t *n.Theme, since time.Time, color n.Color) {
	font := n.Font{Family: t.Font, Size: 11, Weight: 400, Features: "tnum"}
	sample := formatSidebarElapsed(since, c.Now())
	if len(sample) < 5 {
		sample = "00:00"
	}
	width, _ := n.ShapeText(sample, font, 0).Size()
	m := inlineFontMetrics("00:00", font)
	clock := n.RichText(c.Key("sidebar-elapsed"), n.Span{Text: "￼", ObjectWidth: width, ObjectHeight: m.ascent, ObjectDescent: m.descent}).
		Font(font.Family).FontSize(11).FontFeatures("tnum").FixedLineHeight(20).TextColor(color).Height(20).Shrink(0).SingleLine().Label(sample).Role(n.RoleNone)
	var text string
	var layout *n.TextLayout
	clock.DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
		now := p.Now()
		value := formatSidebarElapsed(since, now)
		if value != text {
			layout = n.ShapeText(value, font, 0)
			text = value
		}
		if layout != nil && len(layout.Lines()) > 0 {
			actualW, _ := layout.Size()
			p.TextLayout(layout, r.X+r.W-actualW, r.Y+m.ascent-layout.Lines()[0].Ascent, color)
		}
		elapsed := max(time.Duration(0), now.Sub(since))
		p.After(time.Second - elapsed%time.Second)
	})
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

func (v *View) renderSessionHarnessMarker(c *n.Context, t *n.Theme, s domain.Session, font n.Font, pending int, active, unread, failed, stopping, selected bool, stopLabel string, rowBg n.Color) n.Element {
	const slotSize float32 = 16
	token := sessionHarnessIconToken(v.Model, s)
	colored := pending > 0 || active || failed || (s.Status == domain.ExecutionCompleted && unread)

	// Center inside the 20-DIP text row; inlineCenterOffset shifts up slightly to match Han/Latin ink center.
	offsetY := -inlineCenterOffset(s.Title, font) / 2
	slot := n.Box(c.Key("harness-slot:" + s.ID)).Size(slotSize, slotSize).Shrink(0).AlignSelf(n.Center).Transform(n.Translation(0, offsetY))
	if pending > 0 {
		slot.Label("会话等待状态：" + s.ID)
	} else if active {
		slot.Label("会话运行状态：" + s.ID)
	} else if stopping || s.Status == domain.ExecutionInterrupted || s.Status == domain.ExecutionAbandoned {
		slot.Label(stopLabel).Tooltip(stopLabel)
	} else if failed {
		slot.Label("执行失败：" + s.ID)
	} else if s.Status == domain.ExecutionCompleted && unread {
		slot.Label("已完成未读：" + s.ID)
	} else {
		slot.Label("会话图标：" + s.ID)
	}

	mutedColor := t.TextMuted.Alpha(.68)
	if selected && !colored {
		mutedColor = t.TextMuted.Alpha(.88)
	}
	colorDuration := motionAnimation(c, 220*time.Millisecond).Duration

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

	slot.Children(func() {
		if token == "antigravity" {
			// Cross-fade between official full-color AGY gradient and tight monochrome mark (identical viewBox).
			target := float32(0)
			if colored {
				target = 1
			}
			mix := slot.AnimateTo("agy-color", target, motionAnimation(c, 220*time.Millisecond))
			if mix < 1 {
				n.Icon(c.Key("agy-mono"), assets.AntigravityMonoTight).Absolute().Left(left).Top(top).Size(iconW, iconH).TextColor(mutedColor).Opacity(1 - mix).Role(n.RoleNone)
			}
			if mix > 0 {
				n.Image(c.Key("agy-color"), assets.AntigravityColor).Absolute().Left(left).Top(top).Size(iconW, iconH).Opacity(mix).Role(n.RoleNone)
			}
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
			ink := mutedColor
			if colored {
				if brand, ok := assets.HarnessBrandColor(token, t.Dark); ok {
					ink = brand
				} else {
					ink = t.Text
				}
			}
			n.Icon(c.Key("harness-glyph"), icon).Absolute().Left(left).Top(top).Size(iconW, iconH).TextColor(ink).
				Transition(n.ElementTransition{Colors: true, Duration: colorDuration}).Role(n.RoleNone)
		}

		// Corner semantic micro-dot only for active / pending / failed.
		// Completed-unread stays pure brand-colored and fades cleanly to gray when clicked.
		var dotColor n.Color
		dotKey := ""
		breathing := false
		switch {
		case pending > 0:
			dotColor = t.Warning
			if !t.Dark {
				dotColor = n.Hex("#b45309")
			}
			dotKey = "harness-dot:pending"
		case active:
			dotColor = t.Success
			dotKey = "harness-dot:active"
			breathing = true
		case failed:
			dotColor = t.Danger
			dotKey = "harness-dot:failed"
		}
		if dotKey != "" {
			dot := n.Box(c.Key(dotKey)).Absolute().Right(-1).Bottom(-1).Size(6.5, 6.5).PassThrough().Role(n.RoleNone)
			started := *n.Local(dot, "breath-start", func() time.Time { return c.Now() })
			reduce := c.Preferences().ReduceMotion
			dot.Draw(func(p *n.Painter, r n.Rect) {
				p.Fill(r, rowBg, r.H/2)
				inner := n.Rect{X: r.X + 1.1, Y: r.Y + 1.1, W: r.W - 2.2, H: r.H - 2.2}
				fill := dotColor
				if breathing && !reduce {
					phase := math.Mod(p.Now().Sub(started).Seconds(), 2.2) / 2.2
					alpha := float32(0.45 + 0.55*0.5*(1+math.Cos(2*math.Pi*phase)))
					fill = dotColor.Alpha(alpha)
					p.AnimationFrameRate(30)
				}
				p.Fill(inner, fill, inner.H/2)
			})
		}
	})
	return slot
}
