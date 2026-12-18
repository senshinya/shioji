package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

type contextMeterSnap struct {
	session        domain.Session
	usage          *domain.ContextUsage
	compacting     bool
	known          bool
	fraction       float32
	label          string
	compactReadout string
	showReadout    bool
}

func (v *View) contextMeter(_ *n.Theme, cfg domain.RunConfig) {
	c := n.Current()
	sig := v.signals()

	readSnap := func() contextMeterSnap {
		sig.composerRev.Get()
		sig.headerRev.Get()
		sig.requestsRev.Get()
		sig.activeSessionID.Get()
		v.syncContextInput()
		var session domain.Session
		for _, s := range v.Model.Snapshot.Sessions {
			if s.ID == v.Model.SessionID {
				session = s
				break
			}
		}
		if session.ID == "" {
			return contextMeterSnap{}
		}
		usage := session.ContextUsage
		compacting := v.currentCompaction() != ""
		fraction := float32(0)
		known := usage != nil && usage.UsedTokens != nil && usage.LimitTokens != nil && *usage.LimitTokens > 0
		label := "—"
		if known {
			fraction = min(1, max(0, float32(float64(*usage.UsedTokens)/float64(*usage.LimitTokens))))
			label = fmt.Sprintf("%.0f%%", fraction*100)
		}
		if compacting {
			label = "压缩中"
		}
		compactReadout := ""
		if usage != nil && usage.UsedTokens != nil && *usage.UsedTokens > 0 {
			compactReadout = formatContextCompact(*usage.UsedTokens)
		} else if known {
			compactReadout = label
		}
		showReadout := compactReadout != "" && (v.composerBounds.W == 0 || v.composerBounds.W >= 440)
		return contextMeterSnap{
			session:        session,
			usage:          usage,
			compacting:     compacting,
			known:          known,
			fraction:       fraction,
			label:          label,
			compactReadout: compactReadout,
			showReadout:    showReadout,
		}
	}

	n.Show(func() bool { return readSnap().session.ID != "" }, func() {
		progressAnim := n.AnimateTo(func() float32 { return readSnap().fraction }, motionAnimation(500*time.Millisecond))
		mixAnim := n.AnimateTo(func() float32 {
			if readSnap().compacting {
				return 1
			}
			return 0
		}, motionAnimation(180*time.Millisecond))
		started := c.Now()

		trigger := control().Style(style.MinWidth(28), style.Height(28), style.Padding(0, 5, 0, 5), style.Radius(6)).Label("上下文用量")
		trigger.Children(func() {
			n.Row().Style(style.Gap(4), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ring := n.Box().Key("ring").Style(style.Width(16), style.Height(16), style.NoShrink(true)).Label("上下文圆环").Role(n.RoleNone)
				n.Effect(func() {
					progressAnim.Get()
					mixAnim.Get()
					ring.Repaint()
				})
				ring.Draw(func(p *n.Painter, r n.Rect) {
					muted := p.Theme().TextMuted
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					var track n.Path
					track.Circle(cx, cy, 6.25)
					p.StrokePath(&track, 1.5, muted.Alpha(.2))
					arc := func(from, to float32, alpha float32) {
						if to <= from || alpha <= 0 {
							return
						}
						var path n.Path
						path.Circle(cx, cy, 6.25).Trim(from, to)
						p.Transform(n.Rotation(-90).Around(cx, cy), func() { p.StrokePath(&path, 1.5, muted.Alpha(alpha)) })
					}
					progress := progressAnim.Peek()
					mix := mixAnim.Peek()
					arc(0, progress, 1-mix)
					if mix > 0 {
						phase := float32(0)
						if !p.ReduceMotion() {
							phase = float32(math.Mod(p.Now().Sub(started).Seconds()/1.2, 1))
							p.AnimationFrameRate(60)
						}
						arc(phase, min(1, phase+.25), mix)
						if phase > .75 {
							arc(0, phase-.75, mix)
						}
					}
				})
				n.Show(func() bool { return readSnap().showReadout }, func() {
					n.Text(func() string { return readSnap().compactReadout }).Key("context-inline").
						Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).
						ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(220 * time.Millisecond)}).
						Role(n.RoleNone)
				})
			})
		})

		hoverCard(trigger, 0, func(panel n.Element) {
			informationPopoverSurface(panel, nil).
				Style(style.Width(232)).Label("上下文详情").Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Align(style.Baseline)).Children(func() {
						n.Text("上下文").Style(style.FontSize(13), style.FixedLineHeight(20))
						n.Spacer().Style(style.Grow(1))
						n.Text(func() string { return readSnap().label }).
							Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted)).
							ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(240 * time.Millisecond)})
					})

					barFraction := n.AnimateTo(func() float32 { return readSnap().fraction }, motionAnimation(500*time.Millisecond))
					barKnown := n.AnimateTo(func() float32 {
						if readSnap().known {
							return 1
						}
						return 0
					}, motionAnimation(160*time.Millisecond))
					bar := n.Column().Key("context-bar").Style(
						style.Width(style.Fill),
						style.Height(4),
						style.Radius(2),
						style.Overflow(style.Clip),
						style.Background(style.Palette.TextMuted.Alpha(.12)),
						n.LiveOpacity(barKnown),
					).Label("上下文进度")
					n.Effect(func() {
						barFraction.Get()
						bar.Repaint()
					})
					bar.Draw(func(p *n.Painter, r n.Rect) {
						r.W *= barFraction.Peek()
						p.Fill(r, p.Theme().TextMuted.Alpha(.7), 2)
					})

					n.Column().Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
						contextDetailRowDyn("已用", func() string {
							if u := readSnap().usage; u != nil && u.UsedTokens != nil {
								return contextTokenNumber(*u.UsedTokens)
							}
							return "—"
						})
						contextDetailRowDyn("剩余", func() string {
							snap := readSnap()
							if snap.known {
								return contextTokenNumber(max(0, *snap.usage.LimitTokens-*snap.usage.UsedTokens))
							}
							return "—"
						})
						contextDetailRowDyn("上限", func() string {
							snap := readSnap()
							if snap.known {
								return contextTokenNumber(*snap.usage.LimitTokens)
							}
							return "—"
						})
					})

					n.Text(func() string {
						snap := readSnap()
						status := "尚未报告上下文用量"
						if snap.usage != nil && snap.usage.UsedTokens != nil {
							status = "上限未知"
							if snap.known {
								status = "最近报告"
								if !snap.usage.UpdatedAt.IsZero() {
									status += " " + snap.usage.UpdatedAt.Local().Format("15:04:05")
								}
							}
						}
						if !v.Model.Connected {
							status = "离线 · 上次报告"
						}
						if snap.compacting {
							status = "正在压缩上下文"
						}
						if state := v.contextInput(); state.error != "" {
							status = state.error
						}
						return status
					}).Key("context-status").
						Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted)).
						ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})

					n.Show(func() bool {
						sig.composerRev.Get()
						return v.Model.WorkerMinor >= 29 && v.Model.RunReadiness().Capabilities.CanRequestCompaction()
					}, func() {
						n.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
							n.Column().Style(style.Width(style.Fill), style.Height(1), style.Background(style.Palette.Border))
							n.Show(func() bool {
								session := readSnap().session
								return v.Model.WorkerMinor >= 77 && (session.BackgroundCompact || v.Model.RunReadiness().Capabilities.BackgroundCompact)
							}, func() { v.backgroundCompactionSwitch(func() domain.Session { return readSnap().session }) })
							actionLabel := func() string {
								snap := readSnap()
								state := v.contextInput()
								if state.phase == contextChecking {
									return "正在核对"
								}
								if state.phase == contextUnknown {
									return "核对压缩状态"
								}
								if snap.compacting {
									return "正在压缩"
								}
								if a := v.contextAction(); a != nil && (a.State == "failed" || a.State == "interrupted") {
									return "重试压缩"
								}
								return "压缩上下文"
							}
							button := control().Style(
								style.AlignSelf(style.Stretch),
								style.Margin(0, -6, 0, -6),
								style.Height(26),
								style.Padding(0, 6, 0, 6),
								style.Radius(4),
							).Disabled(func() bool {
								readSnap()
								state := v.contextInput()
								if state.phase == contextUnknown {
									return !v.Model.Connected || v.Controller == nil
								}
								return v.compactReason() != ""
							}).Tooltip(func() string {
								readSnap()
								return v.compactReason()
							}).Label("压缩上下文")

							button.Children(func() {
								font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}
								n.Show(func() bool {
									snap := readSnap()
									return snap.compacting || v.contextInput().phase == contextChecking
								}, func() {
									serviceSpinner("压缩上下文", font, style.Palette.TextMuted)
								}, func() {
									inlineSymbol(compactContextIcon, "压缩上下文", font, 14, style.Palette.TextMuted)
								})
								n.Text(actionLabel).Key("compact-label").
									Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.MarginStart(6)).
									ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
								n.Spacer().Style(style.Grow(1))
								n.Text("/compact").Style(style.FontSize(10), style.TextColor(style.Palette.TextMuted))
							})
							button.OnClick(func() {
								state := v.contextInput()
								if state.phase == contextUnknown {
									v.sendContextOperation(state, true)
								} else {
									v.beginContextCompaction(false)
								}
								v.Sync()
							})
						})
					})
				})
			})
		}, n.Placement{Side: n.SideTop, Align: style.End, Offset: 6})
	})
	_ = cfg
}

func contextDetailRow(_ *n.Theme, label, value string) {
	contextDetailRowDyn(label, func() string { return value })
}

func contextDetailRowDyn(label string, value func() string) {
	n.Row().Style(style.Width(style.Fill), style.Height(18), style.Align(style.Baseline)).Children(func() {
		n.Text(label).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
		n.Spacer().Style(style.Grow(1))
		n.Text(value).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(18)).
			ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(240 * time.Millisecond)})
	})
}

func contextTokenNumber(value int64) string {
	s := strconv.FormatInt(value, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func formatContextCompact(used int64) string {
	switch {
	case used >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(used)/1_000_000)
	case used >= 1000:
		return fmt.Sprintf("%dk", used/1000)
	default:
		return strconv.FormatInt(used, 10)
	}
}
