package main

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileComposerSendAndStopInkAlign(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tester := ui.NewTesterWith(func() {
			ui.Row().Style(style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): sendButton no longer takes a context: give the key to the element it makes with .Key
				sendButton("停止", stopSymbol, false, false, nil)
				// TODO(mygo 1.0): sendButton no longer takes a context: give the key to the element it makes with .Key
				sendButton("发送", sendSymbol, false, false, nil)
			})
		}, 120, 52, ui.TesterOptions{Dark: dark})
		const scale = 3
		tester.SetScale(scale)
		frame := tester.Image()
		ink := func(title string) (image.Rectangle, image.Point) {
			t.Helper()
			button, ok := tester.AccessByRole(ui.RoleButton, title)
			if !ok {
				t.Fatalf("missing %q button", title)
			}
			b := button.Bounds
			center := image.Pt(int(math.Round(float64((b.X+b.W/2)*scale))), int(math.Round(float64((b.Y+b.H/2)*scale))))
			var bounds image.Rectangle
			const radius = 11 * scale
			for y := center.Y - radius; y < center.Y+radius; y++ {
				for x := center.X - radius; x < center.X+radius; x++ {
					red := frame.RGBAAt(x, y).R
					if dark && red < 100 || !dark && red > 155 {
						bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			if bounds.Empty() {
				t.Fatalf("missing %q glyph ink in dark=%t", title, dark)
			}
			return bounds, center
		}
		stop, stopCenter := ink("停止")
		send, sendCenter := ink("发送")
		withinOnePoint := func(delta int) bool { return -scale <= delta && delta <= scale }
		if !withinOnePoint(send.Dx()-stop.Dx()) || !withinOnePoint(send.Dy()-stop.Dy()) {
			t.Fatalf("glyph ink in dark=%t at %dx: send=%v stop=%v", dark, scale, send.Size(), stop.Size())
		}
		if offset := (send.Min.Add(send.Max)).Div(2).Sub(sendCenter).Sub((stop.Min.Add(stop.Max)).Div(2).Sub(stopCenter)); !withinOnePoint(offset.X) || !withinOnePoint(offset.Y) {
			t.Fatalf("glyph centers differ by %v px in dark=%t at %dx", offset, dark, scale)
		}
	}
}

func TestMobileComposerActionMorphsInPlace(t *testing.T) {
	for _, reduceMotion := range []bool{false, true} {
		symbol := ui.NewSignal(stopSymbol)
		tester := ui.NewTesterWith(func() {
			ui.Row().Children(func() {
				sendButtonReactive(func() string { return "当前操作" }, symbol.Get, false, func() bool { return false }, nil)
			})
		}, 52, 52, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduceMotion}})
		tester.SetScale(3)
		for _, next := range []*ui.SVG{sendSymbol, stopSymbol} {
			from := bytes.Clone(tester.Image().Pix)
			button, _ := tester.AccessByRole(ui.RoleButton, "当前操作")
			symbol.Set(next)
			tester.Frame()
			first := bytes.Clone(tester.Image().Pix)
			tester.Advance(80 * time.Millisecond)
			middle := bytes.Clone(tester.Image().Pix)
			current, _ := tester.AccessByRole(ui.RoleButton, "当前操作")
			if current.Bounds != button.Bounds {
				t.Fatalf("composer action moved from %+v to %+v", button.Bounds, current.Bounds)
			}
			tester.Advance(160 * time.Millisecond)
			to := tester.Image().Pix
			if bytes.Equal(from, to) {
				t.Fatal("composer action did not change glyphs")
			}
			if reduceMotion {
				if !bytes.Equal(first, to) || !bytes.Equal(middle, to) {
					t.Fatal("composer action animated with Reduce Motion enabled")
				}
				continue
			}
			var intermediateInk int
			for i := 0; i < len(to); i += 4 {
				if from[i] < 65 && to[i] < 65 && middle[i] > 155 {
					intermediateInk++
				}
			}
			if intermediateInk < 10 {
				t.Fatalf("expected a distinct intermediate glyph, got %d ink pixels", intermediateInk)
			}
		}
	}
}

func TestMobileToolResultPanelEmptyContentStopsRequestingFrames(t *testing.T) {
	visible := ui.NewSignal(false)
	hasBody := ui.NewSignal(false)
	var panelH float32
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			toolResultPanelReactive(visible.Get, false, func() {
				ui.Show(hasBody.Get, func() {
					ui.Box().Key("body").Style(style.Width(style.Fill), style.Height(50))
				})
			}, nil)
			ui.Box().Key("after").Style(style.Width(style.Fill), style.Height(10)).DrawOver(func(_ *ui.Painter, r ui.Rect) { panelH = r.Y })
		})
	}, 320, 200)

	visible.Set(true)
	tester.Frame()
	tester.Advance(time.Second)
	if tester.FrameRequested() {
		t.Fatal("empty toolResultPanel keeps requesting frames forever")
	}

	hasBody.Set(true)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if panelH <= 0 || panelH >= 50 {
		t.Fatalf("toolResultPanel did not animate open after late content arrived: y=%g", panelH)
	}
	tester.Advance(time.Second)
	if panelH < 49.5 || panelH > 50.5 {
		t.Fatalf("toolResultPanel did not settle at 50: y=%g", panelH)
	}
	if tester.FrameRequested() {
		t.Fatal("settled toolResultPanel still has a pending frame")
	}
}

func TestMobileDisclosureBodyAnimatesFirstExpansion(t *testing.T) {
	expanded := ui.NewSignal(false)
	var siblingY float32
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			mobileDisclosureBody(expanded.Get, func() {
				ui.Box().Key("content").Style(style.Width(style.Fill), style.Height(80))
			})
			ui.Box().Key("sibling").Style(style.Width(style.Fill), style.Height(10)).DrawOver(func(_ *ui.Painter, r ui.Rect) { siblingY = r.Y })
		})
	}, 320, 200)

	if siblingY > 0.5 {
		t.Fatalf("collapsed disclosure reserved height %g", siblingY)
	}

	expanded.Set(true)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if siblingY <= 0 || siblingY >= 80 {
		t.Fatalf("mobileDisclosureBody did not animate on first expansion: mid siblingY=%g, want (0, 80)", siblingY)
	}
	tester.Advance(time.Second)
	if siblingY < 79.5 || siblingY > 80.5 {
		t.Fatalf("mobileDisclosureBody did not reach full height 80: siblingY=%g", siblingY)
	}
	if tester.FrameRequested() {
		t.Fatal("settled mobileDisclosureBody still has a pending frame")
	}
}

func TestMobileRequestPagesDisclosureFollowsChildAndViewportWithoutLag(t *testing.T) {
	expanded := ui.NewSignal(true)
	requestID := "req-1"
	showCustom := ui.NewSignal(false)
	scrollH := ui.NewSignal(float32(120))
	var footerBox, belowBox ui.Element
	cardBottom := func() float32 { return belowBox.LayoutBounds().Y }
	footerBottom := func() float32 { r := footerBox.LayoutBounds(); return r.Y + r.H }

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			mobileRequestPagesDisclosure(expanded.Get, func() {
				ui.Column().Key(requestID).Style(
					style.Width(style.Fill),
					style.Enter(style.Pose(style.Transform{XPercent: 100})),
					style.Exit(style.Pose(style.Transform{XPercent: -100})),
					ui.Animate(&ui.Transition{
						Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut},
						Pose:      true,
						Colors:    true,
					}),
				).Children(func() {
					ui.Box().Key("scroll").Style(style.Width(style.Fill), style.Height(scrollH.Get))
					mobileDisclosureBody(showCustom.Get, func() {
						ui.Box().Key("answer").Style(style.Width(style.Fill), style.Height(80))
					})
					footerBox = ui.Box().Key("footer").Style(style.Width(style.Fill), style.Height(40))
				})
			})
			belowBox = ui.Box().Key("below").Style(style.Width(style.Fill), style.Height(10))
		})
	}, 320, 400)

	if cardBottom() < 159.5 || cardBottom() > 160.5 {
		t.Fatalf("initial open height = %g, want 160", cardBottom())
	}

	// Keyboard shrinking the viewport must not leave a lagging empty void below the footer.
	scrollH.Set(70)
	tester.Frame()
	if cardBottom() < 109.5 || cardBottom() > 110.5 || footerBottom() < 109.5 || footerBottom() > 110.5 {
		t.Fatalf("keyboard shrink lagged behind footer: cardBottom=%g footerBottom=%g, want 110", cardBottom(), footerBottom())
	}

	// Expanding inner custom answer must animate via the inner disclosure alone (1:1 lockstep, no double easing).
	showCustom.Set(true)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if cardBottom() <= 110.5 || cardBottom() >= 189.5 {
		t.Fatalf("inner custom disclosure did not animate smoothly: mid cardBottom=%g", cardBottom())
	}
	if diff := cardBottom() - footerBottom(); diff < -0.5 || diff > 0.5 {
		t.Fatalf("outer card lagged behind inner custom disclosure: cardBottom=%g footerBottom=%g", cardBottom(), footerBottom())
	}
	tester.Advance(time.Second)
	if cardBottom() < 189.5 || cardBottom() > 190.5 {
		t.Fatalf("settled custom disclosure height = %g, want 190", cardBottom())
	}

	// Collapsing the whole request panel still animates smoothly to 0.
	expanded.Set(false)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if cardBottom() <= 0.5 || cardBottom() >= 189.5 {
		t.Fatalf("request panel collapse did not animate: mid cardBottom=%g", cardBottom())
	}
	tester.Advance(time.Second)
	if cardBottom() > 0.5 {
		t.Fatalf("collapsed request panel reserved height %g", cardBottom())
	}
}

func TestMobileTranscriptPictureFadesInAcrossMultipleFrames(t *testing.T) {
	rgba := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			rgba.SetRGBA(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	loaded := ui.NewBitmap(rgba)
	current := ui.NewSignal[*ui.Bitmap](nil)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			box := ui.Box().Key("pic-box").Style(style.Width(48), style.Height(48), style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip), style.Background(style.Hex("#ffffff")))
			box.Children(func() {
				transcriptPictureReactive(current.Get)
			})
		})
	}, 100, 100)

	// Bitmap arrives after placeholder was shown.
	current.Set(loaded)
	tester.Frame()
	start := tester.Image().RGBAAt(24, 24)
	tester.Advance(50 * time.Millisecond)
	mid := tester.Image().RGBAAt(24, 24)
	tester.Advance(time.Second)
	end := tester.Image().RGBAAt(24, 24)

	if mid == end || mid.R <= end.R+10 || start.R <= mid.R {
		t.Fatalf("transcriptPicture did not fade smoothly across frames (killed on frame 2?): start=%v mid=%v end=%v", start, mid, end)
	}
	if tester.FrameRequested() {
		t.Fatal("settled transcriptPicture still has a pending frame")
	}
}

func TestMobileSessionEntryEmergingFadesAcrossMultipleFrames(t *testing.T) {
	m := app.NewModel()
	sid := "s-emerge"
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
	m.SessionID = sid
	m.Connected = true
	a := &mobileApp{
		mobileShared:       newMobileShared(),
		model:              m,
		history:            make(map[string]*mobileTranscriptList),
		latestSessionEntry: sid,
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 360, 400)

	// History finishes loading and replaces the loading placeholder.
	m.Details[sid] = domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Items: []domain.Item{
			{ID: "m1", Order: 1, Kind: "assistant", Text: "████████████████████", Final: true},
		},
	}
	a.Sync()
	tester.Render()
	if a.latestSessionEntry != "" {
		t.Fatal("latestSessionEntry was not cleared on history arrival")
	}

	// At 40ms into the 120ms emerge fade, the fade must still be active and visibly lighter than settled.
	tester.Advance(40 * time.Millisecond)
	midPending := tester.FrameRequested()
	midImg := tester.Image()
	tester.Advance(time.Second)
	endImg := tester.Image()

	if !midPending {
		t.Fatal("emerging session fade was killed before 40ms")
	}
	var maxDiff int
	bounds := midImg.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			aPx := midImg.RGBAAt(x, y)
			bPx := endImg.RGBAAt(x, y)
			d := int(aPx.R) - int(bPx.R)
			if d < 0 {
				d = -d
			}
			if d > maxDiff {
				maxDiff = d
			}
		}
	}
	if maxDiff < 15 {
		t.Fatalf("emerging session transcript snapped to full opacity at 40ms (max pixel diff=%d)", maxDiff)
	}
}

func TestMobileSessionHarnessDotBreathing(t *testing.T) {
	const scale = 3
	// Center of the 6.2x6.2 corner dot at Right(-1), Bottom(-1) inside the 20x20 slot placed at (8, 8).
	dotX := int(math.Round((8 + float64(mobileSessionMarkerSlot) + 1 - 3.1) * scale))
	dotY := int(math.Round((8 + float64(mobileSessionMarkerSlot) + 1 - 3.1) * scale))

	sampleGreenRange := func(liveActive, reduceMotion bool) (minG, maxG uint8, pending bool) {
		tester := ui.NewTesterWith(func() {
			p := palette()
			// TODO(mygo 1.0): .Background(p.canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas), style.Padding(8)).Children(func() {
				renderMobileSessionHarnessMarker(p, "进行中会话", mobileStatusFont(15), "claude", 0, true, liveActive, false, false, false, p.canvas)
			})
		}, 44, 44, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: reduceMotion}})
		tester.SetScale(scale)
		minG, maxG = 255, 0
		for step := 0; step < 8; step++ {
			if step > 0 {
				tester.Advance(175 * time.Millisecond)
			}
			g := tester.Image().RGBAAt(dotX, dotY).G
			if g < minG {
				minG = g
			}
			if g > maxG {
				maxG = g
			}
			if tester.FrameRequested() || tester.Timers() > 0 {
				pending = true
			}
		}
		return minG, maxG, pending
	}

	minG, maxG, pending := sampleGreenRange(true, false)
	if !pending || int(maxG)-int(minG) < 35 {
		t.Fatalf("active connected harness corner dot did not visibly breathe: minG=%d maxG=%d pending=%t", minG, maxG, pending)
	}

	rMin, rMax, rPending := sampleGreenRange(true, true)
	if rPending || rMin != rMax {
		t.Fatalf("harness corner dot animated with ReduceMotion enabled: minG=%d maxG=%d pending=%t", rMin, rMax, rPending)
	}

	cMin, cMax, cPending := sampleGreenRange(false, false)
	if cPending || cMin != cMax {
		t.Fatalf("cached/disconnected active harness dot should not breathe: minG=%d maxG=%d pending=%t", cMin, cMax, cPending)
	}
}
