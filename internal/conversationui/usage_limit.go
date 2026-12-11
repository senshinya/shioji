package conversationui

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

const (
	usageNoticeMotion = 220 * time.Millisecond
	tideMotion        = 420 * time.Millisecond
	usageTitle        = "使用额度已用尽"
	noticeInset       = float32(12)
	noticePadding     = float32(9)
	noticeGap         = float32(10)
	noticeTideHeight  = float32(40)
)

var (
	noticeFrameStyle   = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
	noticeCardStyle    = s.Of(s.Padding(noticePadding, noticeInset), s.Gap(noticeGap), s.Radius(12), s.Align(s.Center))
	noticeTextColStyle = s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))
	noticeRetryBase    = s.Of(
		s.NoShrink(true),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Radius(6),
		s.BorderWidth(1),
	)
)

// ComposerNoticeOptions configures ComposerNotice for macOS or mobile docks.
type ComposerNoticeOptions struct {
	Warning     func() (turn domain.Turn, itemID string)
	Surface     s.Color
	Ink         s.Color
	Muted       s.Color
	TextScale   func() float32 // defaults to 1 when nil
	TideWidth   float32
	BottomGap   float32
	RetryHeight func() float32 // defaults to 28 when nil
	CanRetry    func() bool    // defaults to OnRetry != nil when nil
	OnRetry     func(button n.Rect)
}

type composerNoticeInput struct {
	id    string
	limit *domain.UsageLimit
}

type noticeLayout struct {
	headline   string
	caption    string
	family     string
	scale      float32
	titleLine  float32
	bodyLine   float32
	retryWidth float32
	tideWidth  float32
	cardHeight float32
}

func cloneUsageLimit(l *domain.UsageLimit) *domain.UsageLimit {
	if l == nil {
		return nil
	}
	cp := *l
	if l.ResetAt != nil {
		t := *l.ResetAt
		cp.ResetAt = &t
	}
	return &cp
}

func sameUsageLimit(a, b *domain.UsageLimit) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.ResetAt == nil || b.ResetAt == nil {
		return a.ResetAt == b.ResetAt
	}
	return a.ResetAt.Equal(*b.ResetAt)
}

func sameNoticeInput(a, b composerNoticeInput) bool {
	return a.id == b.id && sameUsageLimit(a.limit, b.limit)
}

// ComposerWarning selects the notice and the reply it represents. A saved
// relative estimate is anchored to the original turn's completion time.
func ComposerWarning(detail domain.SessionDetail, limit domain.Turn, harnessKind string) (domain.Turn, string) {
	turn, item := latestAntigravityReply(detail, harnessKind)
	_, retryAfter, quota := SplitAntigravityQuotaWarning(harnessKind, item)
	if limit.UsageLimit != nil {
		if quota && turn.ID == limit.ID {
			return limit, item.ID
		}
		return limit, ""
	}
	if quota {
		turn.UsageLimit = &domain.UsageLimit{}
		if turn.CompletedAt != nil && !turn.CompletedAt.IsZero() && retryAfter != nil {
			reset := turn.CompletedAt.Add(*retryAfter)
			turn.UsageLimit.ResetAt = &reset
		}
		return turn, item.ID
	}
	if _, regional := SplitRegionalAccessWarning(item); regional {
		return domain.Turn{}, item.ID
	}
	return domain.Turn{}, ""
}

// ComposerNotice shares the layout and one-shot motion of the notices in the
// Mac and mobile docks, keeping the composer anchored below them.
func ComposerNotice(opts ComposerNoticeOptions) n.Element {
	c := n.Current()
	scaleOf := func() float32 {
		if opts.TextScale != nil {
			if v := opts.TextScale(); v > 0 {
				return v
			}
		}
		return 1
	}
	retryHeightOf := func() float32 {
		if opts.RetryHeight != nil {
			if v := opts.RetryHeight(); v > 0 {
				return v
			}
		}
		return 28
	}
	canRetryOf := func() bool {
		if opts.OnRetry == nil {
			return false
		}
		if opts.CanRetry != nil {
			return opts.CanRetry()
		}
		return true
	}

	warn := n.NewMemoFunc(func() composerNoticeInput {
		if opts.Warning == nil {
			return composerNoticeInput{}
		}
		turn, itemID := opts.Warning()
		id := itemID
		if turn.UsageLimit != nil {
			id = turn.ID
		}
		return composerNoticeInput{id: id, limit: cloneUsageLimit(turn.UsageLimit)}
	}, sameNoticeInput)

	initWarn := warn.Peek()
	shownID := n.NewSignal(initWarn.id)
	shownLimit := n.NewSignalFunc(cloneUsageLimit(initWarn.limit), sameUsageLimit)
	countdownTick := n.NewSignal(0)
	tideStart := n.NewSignal(time.Time{})

	frame := n.Column().Style(noticeFrameStyle)
	frameSize := frame.Size()

	layoutMemo := n.NewMemo(func() noticeLayout {
		_ = shownID.Get()
		limit := shownLimit.Get()
		_ = countdownTick.Get()
		width := frameSize.Get().Width
		if width <= 0 {
			width = 300
		}
		scale := scaleOf()
		retryH := retryHeightOf()
		retryWidth := max(48, 26*scale+16)
		textWidth := width - noticeInset*2 - retryWidth - noticeGap
		minContentHeight := max(noticeTideHeight, retryH)
		tideW := opts.TideWidth
		if textWidth < 240-2*noticeInset || scale > 1.4 {
			tideW = 0
		}
		if tideW > 0 {
			textWidth -= tideW + noticeGap
		}
		family := c.Theme().Font
		titleLine, bodyLine := 18*scale, 17*scale
		titleAttr := s.Of(s.Font(family), s.FontSize(13*scale), s.FontWeight(600))
		bodyAttr := s.Of(s.Font(family), s.FontSize(12*scale), s.FontWeight(400), s.FontFeatures("tnum"))

		headline, caption := regionalAccessTitle, regionalAccessCaption
		if limit != nil {
			headline = usageTitle
			caption, _ = usageResetCaption(limit.ResetAt, c.Now())
		}
		titleHeight := float32(len(n.ShapeText(headline, titleAttr, max(1, textWidth)).Lines)) * titleLine
		bodyHeight := float32(len(n.ShapeText(caption, bodyAttr, max(1, textWidth)).Lines)) * bodyLine
		cardHeight := max(minContentHeight, titleHeight+2+bodyHeight) + 2*noticePadding
		return noticeLayout{
			headline:   headline,
			caption:    caption,
			family:     family,
			scale:      scale,
			titleLine:  titleLine,
			bodyLine:   bodyLine,
			retryWidth: retryWidth,
			tideWidth:  tideW,
			cardHeight: cardHeight,
		}
	})

	initHeight := float32(0)
	if initWarn.id != "" {
		initHeight = layoutMemo.Peek().cardHeight + opts.BottomGap
	}
	heightAnim := n.NewAnimated(initHeight, n.Animation{Duration: usageNoticeMotion, Ease: n.EaseOut})

	// Schedule countdown updates only on second boundaries while a reset timer is active.
	type countdownKey struct {
		active bool
		limit  *domain.UsageLimit
		tick   int
	}
	var cancelCountdown func()
	clearCountdown := func() {
		if cancelCountdown != nil {
			cancelCountdown()
			cancelCountdown = nil
		}
	}
	n.OnCleanup(clearCountdown)
	n.WatchFunc(func() countdownKey {
		return countdownKey{
			active: warn.Get().id != "",
			limit:  shownLimit.Get(),
			tick:   countdownTick.Get(),
		}
	}, func(k, _ countdownKey) {
		clearCountdown()
		if !k.active || k.limit == nil {
			return
		}
		_, next := usageResetCaption(k.limit.ResetAt, c.Now())
		if next > 0 {
			cancelCountdown = c.After(next, func() {
				cancelCountdown = nil
				countdownTick.Update(func(v int) int { return v + 1 })
			})
		}
	}, func(a, b countdownKey) bool {
		return a.active == b.active && a.tick == b.tick && sameUsageLimit(a.limit, b.limit)
	})

	// Drive enter/exit transitions when the active warning changes.
	prevID := initWarn.id
	n.WatchFunc(warn.Get, func(next, _ composerNoticeInput) {
		if next.id != "" {
			if prevID != next.id {
				if !c.Preferences().ReduceMotion {
					tideStart.Set(c.Now())
				} else {
					tideStart.Set(time.Time{})
				}
			}
			shownID.Set(next.id)
			shownLimit.Set(cloneUsageLimit(next.limit))
			target := layoutMemo.Peek().cardHeight + opts.BottomGap
			if prevID == "" {
				heightAnim.Animate(target, n.Animation{Duration: usageNoticeMotion, Ease: n.EaseOut})
			} else {
				heightAnim.Jump(target)
			}
		} else if prevID != "" {
			tideStart.Set(time.Time{})
			heightAnim.Animate(0, n.Animation{Duration: usageNoticeMotion, Ease: n.EaseOut})
		}
		prevID = next.id
	}, sameNoticeInput)

	// Keep active card height synchronized with width/text reflows.
	n.Watch(func() float32 { return layoutMemo.Get().cardHeight }, func(cardH, prevH float32) {
		if prevH == 0 || warn.Peek().id == "" {
			return
		}
		target := cardH + opts.BottomGap
		if heightAnim.Settled() {
			heightAnim.Jump(target)
		} else {
			heightAnim.Animate(target, n.Animation{Duration: usageNoticeMotion, Ease: n.EaseOut})
		}
	})

	// Release retained warning content once an exit collapse finishes.
	n.Watch(func() bool {
		return warn.Get().id == "" && heightAnim.Settled() && heightAnim.Get() <= 0.01
	}, func(collapsed, _ bool) {
		if collapsed && shownID.Peek() != "" {
			shownID.Set("")
			shownLimit.Set(nil)
		}
	})

	visible := n.NewMemo(func() bool {
		return warn.Get().id != "" || heightAnim.Get() > 0.01
	})
	inactive := func() bool { return warn.Get().id == "" }

	frame.Hidden(func() bool { return !visible.Get() }).
		IgnoreInput(inactive).
		AccessHidden(inactive).
		Style(s.Height(func() s.Length { return s.Px(heightAnim.Get()) })).
		Children(func() {
			n.Show(visible.Get, func() {
				noticeCard(opts, layoutMemo, tideStart, retryHeightOf, canRetryOf).Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(func() s.Length { return s.Px(min(opts.BottomGap, heightAnim.Get())) }),
					s.Height(func() s.Length { return s.Px(layoutMemo.Get().cardHeight) }),
				)
			})
		})
	return frame
}

func noticeCard(
	opts ComposerNoticeOptions,
	layoutMemo *n.Memo[noticeLayout],
	tideStart *n.Signal[time.Time],
	retryHeightOf func() float32,
	canRetryOf func() bool,
) n.Element {
	row := n.Row().Style(noticeCardStyle, s.Background(opts.Surface))
	row.Children(func() {
		n.Show(func() bool { return layoutMemo.Get().tideWidth > 0 }, func() {
			var tideBox n.Element
			tideBox = n.Box().Ref(&tideBox).Role(n.RoleNone).Style(
				s.Width(func() s.Length { return s.Px(layoutMemo.Get().tideWidth) }),
				s.Height(noticeTideHeight),
				s.NoShrink(true),
			).Draw(func(p *n.Painter, box n.Rect) {
				started := tideStart.Peek()
				progress := 1.0
				if !started.IsZero() && !p.ReduceMotion() {
					progress = min(1, max(0, float64(p.Now().Sub(started))/float64(tideMotion)))
					if progress < 1 {
						p.AnimationFrameRate(60)
					}
				}
				paintUsageTide(p, box, opts.Muted, 1-math.Pow(1-progress, 3))
			})
			n.Watch(tideStart.Get, func(_, _ time.Time) { tideBox.Repaint() })
		})
		n.Column().Style(noticeTextColStyle).Children(func() {
			n.Text(func() string { return layoutMemo.Get().headline }).Role(n.RoleStatus).Style(
				s.Font(func() string { return layoutMemo.Get().family }),
				s.FontSize(func() float32 { return 13 * layoutMemo.Get().scale }),
				s.FontWeight(600),
				s.FixedLineHeight(func() float32 { return layoutMemo.Get().titleLine }),
				s.TextColor(opts.Ink),
				s.Wrap(true),
			)
			n.Text(func() string { return layoutMemo.Get().caption }).Style(
				s.Font(func() string { return layoutMemo.Get().family }),
				s.FontSize(func() float32 { return 12 * layoutMemo.Get().scale }),
				s.FontFeatures("tnum"),
				s.FixedLineHeight(func() float32 { return layoutMemo.Get().bodyLine }),
				s.TextColor(opts.Muted),
				s.Wrap(true),
			)
		})
		var btn n.Element
		btn = n.ButtonBase().Key("retry").Ref(&btn).Role(n.RoleButton).Label("重试").
			Disabled(func() bool { return !canRetryOf() }).
			KeepFocus().
			OnClick(func() {
				if opts.OnRetry != nil && canRetryOf() {
					opts.OnRetry(btn.Bounds())
				}
			}).
			Style(
				noticeRetryBase,
				s.Width(func() s.Length { return s.Px(layoutMemo.Get().retryWidth) }),
				s.MinHeight(func() s.Length { return s.Px(retryHeightOf()) }),
				s.BorderColor(opts.Ink.Alpha(.15)),
				s.Hover(s.Background(opts.Ink.Alpha(.07))),
				s.FocusVisible(s.Background(opts.Ink.Alpha(.07))),
				s.Pressed(s.Background(opts.Ink.Alpha(.13))),
			).Children(func() {
				n.Text("重试").Style(
					s.FontSize(func() float32 { return 12 * layoutMemo.Get().scale }),
					s.FontWeight(500),
					s.SingleLine(true),
					s.TextColor(func() s.Color {
						if !canRetryOf() {
							return opts.Muted
						}
						return opts.Ink
					}),
				)
			})
	})
	return row
}

func usageResetCaption(reset *time.Time, now time.Time) (string, time.Duration) {
	if reset == nil {
		return "重置时间暂未知", 0
	}
	remaining := reset.Sub(now)
	if remaining <= 0 {
		return "预计重置时间已到", 0
	}
	// Round up so zero is never displayed before the deadline.
	seconds := int64((remaining-1)/time.Second) + 1
	next := remaining - time.Duration(seconds-1)*time.Second
	return fmt.Sprintf("预计 %02d:%02d:%02d 后重置", seconds/3600, seconds/60%60, seconds%60), next
}

func paintUsageTide(p *n.Painter, box n.Rect, ink s.Color, progress float64) {
	sx := box.W / 76
	tick := func(x, y, w float32) {
		p.Fill(n.Rect{X: box.X + x*sx, Y: box.Y + y, W: w * sx, H: 1}, ink.Alpha(.23), 0)
	}
	for _, y := range []float32{8, 15, 22, 29} {
		tick(5, y, 4)
		tick(67, y, 4)
	}
	for x := float32(13); x < 65; x += 5 {
		tick(x, 8, 2)
	}
	var wave, water n.Path
	for step := 0; step <= 24; step++ {
		f := float64(step) / 24
		x := box.X + float32(13+50*f)*sx
		y := box.Y + float32(8+21*progress+(2.7-1.2*progress)*math.Sin(f*2*math.Pi-progress*2.4))
		if step == 0 {
			wave.MoveTo(x, y)
			water.MoveTo(x, y)
		} else {
			wave.LineTo(x, y)
			water.LineTo(x, y)
		}
	}
	water.LineTo(box.X+63*sx, box.Y+34).LineTo(box.X+13*sx, box.Y+34).Close()
	p.FillPath(&water, ink.Alpha(.14))
	p.StrokePath(&wave, 1.4, ink)
}
