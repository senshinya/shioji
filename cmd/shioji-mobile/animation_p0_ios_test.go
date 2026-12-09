package main

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileComposerSendAndStopInkAlign(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tester := ui.NewTesterWith(func(c *ui.Context) {
			ui.Row(c).Gap(8).Children(func() {
				sendButton(c.Key("stop"), "停止", stopSymbol, false, false, nil)
				sendButton(c.Key("send"), "发送", sendSymbol, false, false, nil)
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
		symbol := stopSymbol
		tester := ui.NewTesterWith(func(c *ui.Context) {
			ui.Row(c).Children(func() {
				sendButton(c.Key("running-action"), "当前操作", symbol, false, false, nil)
			})
		}, 52, 52, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduceMotion}})
		tester.SetScale(3)
		for _, next := range []*ui.SVG{sendSymbol, stopSymbol} {
			from := bytes.Clone(tester.Image().Pix)
			button, _ := tester.AccessByRole(ui.RoleButton, "当前操作")
			symbol = next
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
	visible := false
	hasBody := false
	var panelH float32
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			toolResultPanel(c.Key("tool-panel"), visible, false, nil, func(c *ui.Context) {
				if hasBody {
					ui.Box(c.Key("body")).FillWidth().Height(50)
				}
			})
			ui.Box(c.Key("after")).FillWidth().Height(10).DrawOver(func(_ *ui.Painter, r ui.Rect) { panelH = r.Y })
		})
	}, 320, 200)

	visible = true
	tester.Frame()
	tester.Advance(time.Second)
	if tester.FramePending() {
		t.Fatal("empty toolResultPanel keeps requesting frames forever")
	}

	hasBody = true
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if panelH <= 0 || panelH >= 50 {
		t.Fatalf("toolResultPanel did not animate open after late content arrived: y=%g", panelH)
	}
	tester.Advance(time.Second)
	if panelH < 49.5 || panelH > 50.5 {
		t.Fatalf("toolResultPanel did not settle at 50: y=%g", panelH)
	}
	if tester.FramePending() {
		t.Fatal("settled toolResultPanel still has a pending frame")
	}
}

func TestMobileDisclosureBodyAnimatesFirstExpansion(t *testing.T) {
	expanded := false
	var siblingY float32
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			mobileDisclosureBody(c.Key("disclosure"), expanded, func(body *ui.Context) {
				ui.Box(body.Key("content")).FillWidth().Height(80)
			})
			ui.Box(c.Key("sibling")).FillWidth().Height(10).DrawOver(func(_ *ui.Painter, r ui.Rect) { siblingY = r.Y })
		})
	}, 320, 200)

	if siblingY > 0.5 {
		t.Fatalf("collapsed disclosure reserved height %g", siblingY)
	}

	expanded = true
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if siblingY <= 0 || siblingY >= 80 {
		t.Fatalf("mobileDisclosureBody did not animate on first expansion: mid siblingY=%g, want (0, 80)", siblingY)
	}
	tester.Advance(time.Second)
	if siblingY < 79.5 || siblingY > 80.5 {
		t.Fatalf("mobileDisclosureBody did not reach full height 80: siblingY=%g", siblingY)
	}
	if tester.FramePending() {
		t.Fatal("settled mobileDisclosureBody still has a pending frame")
	}
}

func TestMobileRequestPagesDisclosureFollowsChildAndViewportWithoutLag(t *testing.T) {
	expanded := true
	requestID := "req-1"
	showCustom := false
	scrollH := float32(120)
	var cardBottom, footerBottom float32

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			mobileRequestPagesDisclosure(c.Key("request-pages"), expanded, requestID, func(body *ui.Context) {
				ui.Column(body.Key(requestID)).FillWidth().Transition(ui.ElementTransition{
					Duration: 240 * time.Millisecond, Ease: ui.EaseOut, Colors: true,
					Enter: &ui.Motion{XPercent: 100, Opacity: 1}, Exit: &ui.Motion{XPercent: -100, Opacity: 1},
				}).Children(func() {
					ui.Box(body.Key("scroll")).FillWidth().Height(scrollH)
					mobileDisclosureBody(body.Key("custom"), showCustom, func(inner *ui.Context) {
						ui.Box(inner.Key("answer")).FillWidth().Height(80)
					})
					ui.Box(body.Key("footer")).FillWidth().Height(40).DrawOver(func(_ *ui.Painter, r ui.Rect) {
						footerBottom = r.Y + r.H
					})
				})
			})
			ui.Box(c.Key("below")).FillWidth().Height(10).DrawOver(func(_ *ui.Painter, r ui.Rect) {
				cardBottom = r.Y
			})
		})
	}, 320, 400)

	if cardBottom < 159.5 || cardBottom > 160.5 {
		t.Fatalf("initial open height = %g, want 160", cardBottom)
	}

	// Keyboard shrinking the viewport must not leave a lagging empty void below the footer.
	scrollH = 70
	tester.Frame()
	if cardBottom < 109.5 || cardBottom > 110.5 || footerBottom < 109.5 || footerBottom > 110.5 {
		t.Fatalf("keyboard shrink lagged behind footer: cardBottom=%g footerBottom=%g, want 110", cardBottom, footerBottom)
	}

	// Expanding inner custom answer must animate via the inner disclosure alone (1:1 lockstep, no double easing).
	showCustom = true
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if cardBottom <= 110.5 || cardBottom >= 189.5 {
		t.Fatalf("inner custom disclosure did not animate smoothly: mid cardBottom=%g", cardBottom)
	}
	if diff := cardBottom - footerBottom; diff < -0.5 || diff > 0.5 {
		t.Fatalf("outer card lagged behind inner custom disclosure: cardBottom=%g footerBottom=%g", cardBottom, footerBottom)
	}
	tester.Advance(time.Second)
	if cardBottom < 189.5 || cardBottom > 190.5 {
		t.Fatalf("settled custom disclosure height = %g, want 190", cardBottom)
	}

	// Collapsing the whole request panel still animates smoothly to 0.
	expanded = false
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if cardBottom <= 0.5 || cardBottom >= 189.5 {
		t.Fatalf("request panel collapse did not animate: mid cardBottom=%g", cardBottom)
	}
	tester.Advance(time.Second)
	if cardBottom > 0.5 {
		t.Fatalf("collapsed request panel reserved height %g", cardBottom)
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
	var current *ui.Bitmap

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.Hex("#ffffff")).Children(func() {
			box := ui.Box(c.Key("pic-box")).Size(48, 48).Center().Clip().Background(ui.Hex("#ffffff"))
			box.Children(func() {
				transcriptPicture(c, box, current)
			})
		})
	}, 100, 100)

	// Bitmap arrives after placeholder was shown.
	current = loaded
	tester.Frame()
	start := tester.Image().RGBAAt(24, 24)
	tester.Advance(50 * time.Millisecond)
	mid := tester.Image().RGBAAt(24, 24)
	tester.Advance(time.Second)
	end := tester.Image().RGBAAt(24, 24)

	if mid == end || mid.R <= end.R+10 || start.R <= mid.R {
		t.Fatalf("transcriptPicture did not fade smoothly across frames (killed on frame 2?): start=%v mid=%v end=%v", start, mid, end)
	}
	if tester.FramePending() {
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
		history:            make(map[string]*ui.ListState),
		latestSessionEntry: sid,
	}

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.Hex("#ffffff")).Children(func() {
			s := a.session()
			a.renderTranscript(c, nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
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
	tester.Frame()
	if a.latestSessionEntry != "" {
		t.Fatal("latestSessionEntry was not cleared on history arrival")
	}

	// At 40ms into the 120ms emerge fade, the fade must still be active and visibly lighter than settled.
	tester.Advance(40 * time.Millisecond)
	midPending := tester.FramePending()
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
		tester := ui.NewTesterWith(func(c *ui.Context) {
			p := palette(c)
			ui.Box(c).Fill().Background(p.canvas).Padding(8).Children(func() {
				renderMobileSessionHarnessMarker(c, p, "进行中会话", mobileStatusFont(c, 15), "claude", 0, true, liveActive, false, false, false, p.canvas)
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
			if tester.FramePending() {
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
