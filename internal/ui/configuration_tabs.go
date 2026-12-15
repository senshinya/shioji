package ui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

const configurationTabDuration = 260 * time.Millisecond

type configurationTabItem struct {
	ID, Label string
	Icon      *n.SVG
}

type configurationTabStyle uint8

const (
	configurationUnderline configurationTabStyle = iota
	configurationSidebar
	configurationSegmented
)

func configurationTabIndex(items []configurationTabItem, selected string) int {
	for i, item := range items {
		if item.ID == selected {
			return i
		}
	}
	return 0
}

// One tab list owns one moving selection, including native arrow-key navigation.
// Sidebar tabs switch immediately without position animation; horizontal
// underline and segmented tabs animate their shared marker over 260 ms EaseOut.
func configurationTabs(selected *n.Signal[string], items []configurationTabItem, tabStyle configurationTabStyle, disabled bool) n.Element {
	c := n.Current()
	indexSig := n.NewSignal(configurationTabIndex(items, selected.Peek()))
	n.Watch(selected.Get, func(id, _ string) {
		idx := configurationTabIndex(items, id)
		if idx != indexSig.Peek() {
			indexSig.Set(idx)
		}
	})
	n.Watch(indexSig.Get, func(idx, _ int) {
		if idx >= 0 && idx < len(items) && items[idx].ID != selected.Peek() {
			selected.Set(items[idx].ID)
		}
	})

	parts := n.TabsBase(indexSig)
	list := parts.List
	switch tabStyle {
	case configurationSidebar:
		list.Style(s.Width(s.Fill), s.Direction(s.Vertical), s.Gap(4)).FocusGroup(n.Vertical)
	case configurationSegmented:
		list.Style(s.Width(s.Fill), s.Height(configurationControlHeight), s.Padding(2), s.Gap(2), s.Radius(5), s.Background(s.Palette.Text.Alpha(.045)))
	default:
		list.Style(s.Width(s.Fill), s.Height(configurationTabHeight), s.Gap(configurationSectionGap), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	}

	animation := n.Animation{Duration: configurationTabDuration, Ease: n.EaseOut}
	var posAnim, xAnim, wAnim *n.Animated

	switch tabStyle {
	case configurationSidebar:
		n.Effect(func() {
			indexSig.Get()
			list.Repaint()
		})
	case configurationSegmented:
		posAnim = n.AnimateTo(func() float32 { return float32(indexSig.Get()) }, animation)
		n.Effect(func() {
			posAnim.Get()
			list.Repaint()
		})
	default:
		underlineMetrics := func(idx int) (x, width float32) {
			fontAttr := s.Of(s.Font(c.Theme().Font), s.FontSize(configurationLabelSize), s.FontWeight(400))
			for i, item := range items {
				w := n.ShapeText(item.Label, fontAttr, 0).Width
				if item.Icon != nil {
					w += 16 + 8
				}
				if i == idx {
					return x, w
				}
				x += w + configurationSectionGap
			}
			return 0, 0
		}
		xAnim = n.AnimateTo(func() float32 {
			x, _ := underlineMetrics(indexSig.Get())
			return x
		}, animation)
		wAnim = n.AnimateTo(func() float32 {
			_, w := underlineMetrics(indexSig.Get())
			return w
		}, animation)
		n.Effect(func() {
			xAnim.Get()
			wAnim.Get()
			list.Repaint()
		})
	}

	// Paint the shared marker below every label so text remains crisp as the
	// marker travels between controls.
	list.Draw(func(p *n.Painter, r n.Rect) {
		switch tabStyle {
		case configurationSidebar:
			pos := float32(indexSig.Peek())
			p.Fill(n.Rect{X: r.X, Y: r.Y + pos*36, W: r.W, H: 32}, s.Palette.Selection, 6)
		case configurationSegmented:
			if len(items) == 0 {
				return
			}
			pos := posAnim.Peek()
			count := float32(len(items))
			w := (r.W - 4 - 2*(count-1)) / count
			rect := n.Rect{X: r.X + 2 + pos*(w+2), Y: r.Y + 2, W: w, H: r.H - 4}
			p.Fill(rect, s.Palette.Border, 4)
			p.Fill(n.Rect{X: rect.X + 1, Y: rect.Y + 1, W: rect.W - 2, H: rect.H - 2}, s.Palette.Background, 3)
		default:
			p.Fill(n.Rect{X: r.X + xAnim.Peek(), Y: r.Y + r.H - 1, W: wAnim.Peek(), H: 1}, s.Palette.Text, 0)
		}
	})

	tabTextStyle := s.Of(
		s.TextColor(s.Palette.TextMuted),
		s.Checked(s.TextColor(s.Palette.Text)),
	)
	list.Children(func() {
		for _, item := range items {
			it := item
			tab := parts.Tab().Label(it.Label).Disabled(disabled)
			radius := float32(0)
			switch tabStyle {
			case configurationSidebar:
				radius = 6
				tab.Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 8), s.Radius(6), tabTextStyle)
			case configurationSegmented:
				radius = 4
				tab.Style(s.Grow(1), s.Height(24), s.Radius(4), s.Justify(s.Center), tabTextStyle)
			default:
				tab.Style(s.Height(configurationTabHeight), s.Padding(0, 8), s.Margin(0, -8), tabTextStyle)
			}
			controlFeedback(tab, radius)
			tab.Children(func() {
				if it.Icon != nil {
					font := n.Font{Family: n.Untrack(c.Theme).Font, Size: configurationLabelSize, Weight: 400}
					inlineIconTextColor(it.Icon, it.Label, font, 16, 8, func() s.Color {
						if selected.Get() == it.ID {
							return s.Palette.Text
						}
						return s.Palette.TextMuted
					})
				} else {
					size := float32(configurationLabelSize)
					if tabStyle == configurationSegmented {
						size = configurationValueSize
					}
					n.Text(it.Label).Style(s.FontSize(size), s.FixedLineHeight(configurationTextLine), s.SingleLine(true))
				}
			})
		}
	})
	return list
}

type configurationPanelLayout uint8

const (
	configurationPanelFill configurationPanelLayout = iota
	configurationPanelFit
)

type configurationTabSelection struct {
	key   string
	index int
}

// configurationTabPanel slides horizontal tab content by item order over 260 ms
// EaseOut without crossfading. Initial mount does not animate unless
// initialMotion is true; rapid reversals carry in-flight position, and exiting
// pages are non-interactive.
func configurationTabPanel(selected func() (key string, index int), layout configurationPanelLayout, build func(key string), initialMotion ...bool) n.Element {
	c := n.Current()
	readSel := func() configurationTabSelection {
		k, idx := selected()
		return configurationTabSelection{key: k, index: idx}
	}
	initial := n.Untrack(readSel)
	shown := n.NewSignal(initial)

	frameAttrs := []s.Attr{s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Overflow(s.Clip)}
	if layout == configurationPanelFill {
		frameAttrs = append(frameAttrs, s.Height(s.Fill), s.Grow(1))
	}
	frame := n.Column().Style(frameAttrs...)

	panelDistance := func() float32 {
		if n.Untrack(c.Preferences).ReduceMotion {
			return 0
		}
		if w := frame.Bounds().W; w > 0 {
			return w
		}
		return c.Size().Peek().Width
	}

	var activePage, retiringPage n.Element
	var activeKey, retiringKey string
	enterDir := float32(1)
	switched := len(initialMotion) > 0 && initialMotion[0]

	// For configurationPanelFit, animate frame height only while transitioning
	// between pages so intra-page disclosures stay in synchronous natural flow.
	resizing := n.NewSignal(false)
	heightAnim := n.NewAnimated(0, n.Animation{Duration: configurationTabDuration, Ease: n.EaseOut})
	var lastHeight float32
	var resizeCancel func()
	stopResize := func() {
		if resizeCancel != nil {
			resizeCancel()
			resizeCancel = nil
		}
	}
	n.OnCleanup(stopResize)

	n.Watch(readSel, func(next, prev configurationTabSelection) {
		if next.key == prev.key {
			return
		}
		dir := float32(1)
		if next.index < prev.index {
			dir = -1
		}
		enterDir = dir
		switched = true
		if activePage.Valid() {
			dist := panelDistance()
			activePage.Style(s.Exit(s.X(-dir * dist)))
		}
		if layout == configurationPanelFit && !c.Preferences().ReduceMotion && lastHeight > 0 {
			resizing.Set(true)
			stopResize()
			resizeCancel = c.After(configurationTabDuration, func() {
				resizeCancel = nil
				if heightAnim.Settled() {
					resizing.Set(false)
				}
			})
		}
		shown.Set(next)
	})

	buildPage := func() {
		n.DynamicOn(func() string { return shown.Get().key }, func(key string) {
			dist := panelDistance()
			attrs := []s.Attr{
				s.Width(s.Fill),
				s.MinWidth(0),
				s.MinHeight(0),
				s.Exit(s.X(-enterDir * dist)),
				n.Animate(&n.Transition{
					Animation: n.Animation{Duration: configurationTabDuration, Ease: n.EaseOut},
					Pose:      true,
				}),
			}
			if switched && dist > 0 {
				start := enterDir * dist
				// Rebuild the page so it installs fresh controls and footer
				// actions, but take over the departing copy's displayed pose.
				if key == retiringKey && retiringPage.Valid() {
					start = retiringPage.Bounds().X - frame.Bounds().X
					retiringPage.Hidden(true)
				}
				attrs = append(attrs, s.Enter(s.X(start)))
			}
			if layout == configurationPanelFill {
				attrs = append(attrs, s.Height(s.Fill), s.Grow(1))
			}
			page := n.Column().Key(key).Style(attrs...)
			retiringPage, retiringKey = activePage, activeKey
			activePage, activeKey = page, key
			page.Children(func() {
				build(key)
			})
		})
	}

	if layout == configurationPanelFit {
		frame.Style(s.Height(func() s.Length {
			if !resizing.Get() {
				return s.Auto
			}
			return s.Px(max(0, heightAnim.Get()))
		}))
		var content n.Element
		frame.Children(func() {
			content = n.Column().Key("natural-content").Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if !resizing.Get() {
						return s.Position(s.Relative)
					}
					return s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0))
				}),
			).Children(buildPage)
		})
		contentSize := content.Size()
		n.Watch(func() n.Size { return contentSize.Get() }, func(sz, _ n.Size) {
			if sz.Height <= 0 {
				return
			}
			if math.Abs(float64(sz.Height-lastHeight)) <= .5 {
				return
			}
			lastHeight = sz.Height
			if resizing.Peek() {
				heightAnim.Animate(sz.Height, motionAnimation(configurationTabDuration))
			} else {
				heightAnim.Jump(sz.Height)
			}
		})
		n.Watch(heightAnim.Settled, func(settled, _ bool) {
			if settled && resizing.Peek() && resizeCancel == nil {
				resizing.Set(false)
			}
		})
	} else {
		frame.Children(buildPage)
	}

	return frame
}
