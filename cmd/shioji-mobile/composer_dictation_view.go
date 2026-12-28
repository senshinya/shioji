//go:build ios || android

package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/mobileclient"
)

var microphoneSymbol = mobileSymbol(`<rect x="9" y="2" width="6" height="12" rx="3"/><path d="M5 10a7 7 0 0 0 14 0M12 17v5"/>`)

func (v *composerDictation) backdrop() {
	ui.Show(v.showing, func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0),
			s.Background(s.RGBA(12, 12, 18, .19)), s.Opacity(v.fade)).
			OnClick(func() {
				if !v.held.Peek() || v.take == nil {
					v.dismiss()
				}
			}).AccessHidden(true)
	})
}

// Keep the action and both toolbars on the same baseline throughout the
// transition. The editor and voice layers take turns occupying the same space.
func (v *composerDictation) draftOpacity() float32 { return max(0, 1-2*v.fade()) }
func (v *composerDictation) voiceOpacity() float32 { return max(0, 2*v.fade()-1) }

// When filling an empty draft, the transcript and the editor show the same
// words. Keep the transcript visible until it reaches the editor's text metrics.
func (v *composerDictation) editorOpacity() float32 {
	if v != nil && v.landing.Get() {
		return max(0, 1-5*v.fade())
	}
	return v.draftOpacity()
}

func (v *composerDictation) layout(g mobileclient.ComposerMetrics) mobileclient.ComposerMetrics {
	if v.fade() == 0 {
		return g
	}
	h := float32(146)
	if isTablet() {
		h = 127
	}
	h += max(0, composerLineHeight()-20)*3 + mobileTapSize() - 44
	if v.problem.Get() != "" {
		h = max(h, 155)
	}
	delta := (h - g.Height) * v.fade()
	g.Height += delta
	g.ControlsY += delta
	return g
}

func (v *composerDictation) controls(active *ui.Signal[*mobileDraftEditor], available func() bool, layout func() mobileclient.ComposerMetrics, home bool) {
	c, p := ui.Current(), mobilePalette
	ui.OnCleanup(func() {
		v.gesture.clear()
		if v.open.Peek() {
			v.dismiss()
		}
	})
	controlsY := func() float32 { return layout().ControlsY }
	ui.Watch(func() bool {
		if !v.open.Get() {
			return true
		}
		e := active.Get()
		v.app.signals().composerRev.Get()
		v.app.signals().detailRev.Get()
		return v.take == nil || (v.take.editor == e && v.take.target == e.target && e.Doc.Version() == v.take.version && e.current(v.app, v.window))
	}, func(ok, _ bool) {
		if !ok {
			v.dismiss()
		}
	})

	ui.Show(v.showing, func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0)).Children(func() {
			ui.DynamicOn(v.problem.Get, func(message string) {
				if message != "" {
					ui.Column().Style(s.Opacity(v.voiceOpacity), s.Padding(15, 18, 6), s.Height(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
						if v.permission.Get() {
							label(message, bodyTextSize, p.ink).Style(s.FontWeight(600))
							label("请在系统设置中允许 Shioji 听写，或继续打字。", captionTextSize, p.secondary)
						} else {
							label(message, bodyTextSize, p.ink)
						}
						ui.Row().Style(s.Justify(s.End)).Children(func() {
							action("继续打字", func() { v.dismiss(); active.Peek().focusRequested = true; v.app.bump(v.app.signals().composerRev) })
							if v.permission.Get() {
								action("打开设置", func() { v.dismiss(); v.app.callUIKit("openAppSettings", nil, nil) })
							}
						})
					})
					return
				}
				v.listening(controlsY)
			})
		})
	})

	// This target is outside the dynamic run controls. Rebuilding those controls
	// for a model update must not lose a captured finger or move the microphone.
	ui.Show(func() bool { return (v.showing() && v.problem.Get() == "") || (!v.showing() && available()) }, func() {
		title := func() string {
			switch {
			case !v.open.Get():
				return "语音听写"
			case v.cancel.Get():
				return "松开取消"
			case v.finishing.Get():
				return "正在完成听写"
			case v.held.Get():
				return "松开填入草稿"
			default:
				return "完成听写"
			}
		}
		click := func() {
			if v.gesture.consumed {
				v.gesture.consumed = false
				return
			}
			if v.open.Peek() {
				v.finish()
				return
			}
			if available() {
				v.start(active.Peek(), 0, 0, false)
			}
		}
		button := ui.ButtonBase().Role(ui.RoleButton).Label(title).Description("轻点听写，或按住说话，上滑取消").KeepFocus().
			OnClick(click).OnPointer(func(ev ui.PointerEvent) { v.pointer(c, active.Peek(), ev) }).Key("dictation-action")
		// One opaque disc owns this slot until the final frame, at which
		// point the real action takes over with the same size and position.
		button.Style(s.Position(s.Absolute), s.Right(mobileclient.ComposerControlInset), s.Top(controlsY),
			s.Width(mobileTapSize), s.Height(mobileTapSize), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			send := func() float32 {
				if available() {
					return 0
				}
				return 1 - v.fade()
			}
			diameter := func() float32 {
				if home {
					return tapSize - (tapSize-30)*send()
				}
				return tapSize
			}
			ui.Box().Style(s.Width(diameter), s.Height(diameter), s.Radius(tapSize/2),
				s.Background(func() s.Color { return p.ink.Mix(p.danger, v.warning.Get()) })).PassThrough(true).Children(func() {
				for _, sym := range []*ui.SVG{microphoneSymbol, closeSymbol, checkSymbol, composerSendSymbol} {
					opacity := func() float32 {
						switch sym {
						case composerSendSymbol:
							return send()
						case closeSymbol:
							return v.warning.Get()
						case checkSymbol:
							if !v.held.Get() {
								return v.fade()
							}
						case microphoneSymbol:
							if v.held.Get() {
								return (1 - send()) * (1 - v.warning.Get())
							}
							if available() {
								return 1 - v.fade()
							}
						}
						return 0
					}
					size := func() float32 {
						target := float32(21)
						if sym == composerSendSymbol {
							target = 17
							if home {
								target = 14
							}
						}
						return 9 + (target-9)*opacity()
					}
					edge := func() float32 { return (diameter() - size()) / 2 }
					ui.Icon(sym).Style(s.Position(s.Absolute), s.Top(edge), s.Left(edge), s.Width(size), s.Height(size), s.Opacity(opacity), s.TextColor(p.canvas)).PassThrough(true)
				}
			})
		})
	})
}

func (v *composerDictation) listening(controlsY func() float32) {
	p := mobilePalette
	ink := func() s.Color { return p.ink.Mix(p.danger, v.warning.Get()) }
	live := func() float32 {
		if !v.landing.Get() {
			return 1
		}
		return max(0, (v.fade()-.2)/.8)
	}
	opacity := func() float32 {
		if v.landing.Get() {
			return 1 - v.editorOpacity()
		}
		return v.voiceOpacity()
	}
	side := func() float32 { return 16 + 2*live() }
	scale := mobileScaledSize(1)
	size := func() float32 { return (bodyTextSize + (18-bodyTextSize)*live()) * scale() }
	ui.Column().Style(s.Position(s.Absolute), s.Opacity(opacity), s.Top(func() float32 { return 14 - live() }), s.Left(side), s.Right(side), s.Bottom(mobileTapSize()+10), s.Overflow(s.Clip)).Children(func() {
		ui.ScrollView().FollowEnd().Style(s.MaxHeight(mobileScaledSize(51)), s.Width(s.Fill)).Children(func() {
			ui.Text(v.text.Get).Style(s.FontSize(size), s.FixedLineHeight(func() float32 { return size() * 1.24 }), s.NoShrink(true), s.TextColor(func() s.Color { return p.ink.Mix(p.secondary, v.warning.Get()) }))
		})
	})
	ui.Row().Style(s.Position(s.Absolute), s.Opacity(v.voiceOpacity), s.Left(7), s.Right(mobileTapSize()+20), s.Top(controlsY), s.Height(mobileTapSize), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Show(func() bool { return !v.held.Get() }, func() {
			iconButton("取消听写", closeSymbol, 18, v.dismiss).KeepFocus().Style(s.Background(p.inset), s.Radius(25))
		})
		oneLineDyn(func() string {
			if v.paused.Get() {
				return "已停止"
			}
			t := v.seconds.Get()
			return fmt.Sprintf("● %02d:%02d", t/60, t%60)
		}, captionTextSize, p.ink).Style(s.TextColor(ink), s.Margin(0, 0, 0, 6))
		wave := ui.Box().Style(s.Grow(1), s.Height(34))
		var levels [32]float32
		ui.Watch(v.level.Get, func(level, _ float32) {
			copy(levels[:], levels[1:])
			levels[len(levels)-1] = level
			wave.Repaint()
		})
		ui.Effect(func() {
			v.progress.Get()
			v.warning.Get()
			v.paused.Get()
			wave.Repaint()
		})
		wave.Draw(func(g *ui.Painter, r ui.Rect) {
			n := int(r.W / 5.5)
			progress, alert := v.progress.Peek(), v.warning.Peek()
			color := p.ink.Mix(p.danger, alert)
			paused, reduce := v.paused.Peek(), g.ReduceMotion()
			for i := 0; i < n; i++ {
				x := (float32(i) - float32(n-1)/2) * 5.5
				if x > progress*r.W/2 || x < -progress*r.W/2 {
					continue
				}
				// Stretch recent samples across the wider iPad meter.
				age := (n - 1 - i) * min(n, len(levels)) / n
				amp := levels[len(levels)-1-age]
				if paused {
					amp = 0
				} else if reduce {
					amp = .25
				}
				h := max(2, (3+28*amp)*progress*(1-.72*alert))
				g.Fill(ui.Rect{X: r.X + r.W/2 + x - 1.2, Y: r.Y + (r.H-h)/2, W: 2.4, H: h}, color, 1.2)
			}
		})
	})
}

func (v *composerDictation) holdHint(surface ui.Element) {
	p := mobilePalette
	surface.Style(s.MarginTop(func() float32 {
		if v.held.Get() && v.problem.Get() == "" {
			return v.fade() * (mobileTapSize() + 6)
		}
		return 0
	}))
	surface.Children(func() {
		ui.Show(func() bool { return v.held.Get() && v.problem.Get() == "" && v.fade() > 0 }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(func() float32 { return -(mobileTapSize() + 5) * v.fade() }),
				s.Opacity(v.voiceOpacity), s.Left(0), s.Right(0), s.Justify(s.Center)).PassThrough(true).Children(func() {
				ui.Box().Style(s.Radius(22), s.Background(func() s.Color { return p.floating.Mix(p.danger, v.warning.Get()) })).Children(func() {
					oneLine("上滑取消  ·  松开填入草稿", captionTextSize, p.ink).Style(s.Padding(8, 15), s.FontWeight(550), s.Opacity(func() float32 { return max(0, 1-2*v.warning.Get()) }))
					ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Opacity(func() float32 { return max(0, 2*v.warning.Get()-1) })).Children(func() {
						oneLine("松开取消", captionTextSize, p.canvas).Style(s.FontWeight(550))
					})
				})
			})
		})
	})
}
