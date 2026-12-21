package conversationui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// TranscriptFollowAnimation preserves velocity as the measured tail grows.
// A 360ms critically damped spring carries momentum smoothly across typical
// streaming line-wrap intervals instead of braking to a stop between lines.
var TranscriptFollowAnimation = n.Animation{Spring: n.SpringOptions{Duration: 360 * time.Millisecond}}

// StreamingReplyHeight animates the measured reply even after the transcript
// fills the viewport. FollowEnd then moves the text up by exactly the height
// revealed in each frame, keeping the trailing status on the bottom edge.
// The caller rebases list following on each delta to avoid a second glide.
// When entering, the first measured block grows from zero on the same
// spring as subsequent lines, without an additional ListReveal clip.
func StreamingReplyHeight(frame n.Element, live func() bool, entering bool, build func()) *ContentHeight {
	return AnimatedContentHeightWith(frame, nil, !entering, func() *n.Animation {
		if live() {
			return &TranscriptFollowAnimation
		}
		return nil
	}, build)
}

// TranscriptFollowThreshold is the distance of a deliberate upward gesture in DIPs.
const TranscriptFollowThreshold = 8

// ShowLatest uses follow intent, not the distance from the last rendered row.
// An older history window has more content beyond its local scroll range.
func ShowLatest(scroll *n.ScrollState, following, newer bool) bool {
	return newer || !following && scroll != nil && scroll.ContentMaxY() > .5
}

// TranscriptScrollable reports whether the transcript currently overflows its viewport.
func TranscriptScrollable(scroll *n.ScrollState) bool {
	if scroll == nil {
		return false
	}
	return scroll.MaxY() > .5 || scroll.Y() > .5
}

var (
	contentHeightNaturalWrap = s.Of(s.Width(s.Fill), s.NoShrink(true))
	contentHeightAbsTop      = s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0))
)

// activeContentHeight tracks the enclosing ContentHeight while a parent mounts
// its children so nested AnimatedContentHeight instances automatically forward
// height deltas without interrupting an in-flight parent ease.
var activeContentHeight *ContentHeight

// CurrentContentHeight returns the innermost enclosing ContentHeight while its
// children are being mounted, or nil outside an AnimatedContentHeight builder.
func CurrentContentHeight() *ContentHeight { return activeContentHeight }

// ContentHeight owns an element's animated layout height, transitioning smoothly
// between clipped animated height and synchronous natural flow without rebuilding
// children during animation.
type ContentHeight struct {
	frame         n.Element
	anim          *n.Animated
	isNaturalFlow *n.Memo[bool]
	keepMounted   *n.Memo[bool]
	natural       *n.Signal[float32]
	childOffset   *n.Signal[float32]
	hasReported   *n.Signal[bool]

	fromNatural      bool
	opening          *n.FrameLoop
	lastWidth        float32
	reported         float32
	wasVisible       bool
	wasNaturalFlow   bool
	syncing          bool
	collapseStart    time.Time
	collapseDuration time.Duration
	parent           *ContentHeight
	onDelta          func(float32)
}

// openMeasured drives only the first opening. Limit the first steps so a
// slow frame laying out native controls cannot consume the entire entrance.
// Subsequent content changes use the normal measured height animation.
func (h *ContentHeight) openMeasured(duration time.Duration) {
	var elapsed time.Duration
	h.opening = n.OnFrame(func(f n.Frame) bool {
		natural := h.natural.Peek()
		if natural <= 0 || h.isNaturalFlow.Peek() {
			h.opening = nil
			return false
		}
		elapsed += min(f.Delta, time.Second/50)
		progress := min(1, float32(elapsed)/float32(duration))
		h.anim.Jump(natural * n.EaseOut(progress))
		if progress == 1 {
			h.opening = nil
			return false
		}
		return true
	})
	// Row creation can precede its first measurement by a frame.
	h.opening.Stop()
}

// Element returns the frame element controlled by h.
func (h *ContentHeight) Element() n.Element {
	if h == nil {
		return n.Element{}
	}
	return h.frame
}

// OnDelta reports animated height changes, including child animations
// that pass through a parent in natural flow.
func (h *ContentHeight) OnDelta(fn func(float32)) *ContentHeight {
	if h != nil {
		h.onDelta = fn
	}
	return h
}

// Pending reports reactively whether h is currently mid-transition and has not
// yet caught up to its measured natural height.
func (h *ContentHeight) Pending() bool {
	if h == nil || h.anim == nil {
		return false
	}
	if h.wasNaturalFlow {
		return false
	}
	nat := h.natural.Get()
	if nat <= 0 || !h.hasReported.Get() {
		return false
	}
	shown := max(0, h.anim.Get()+h.childOffset.Get())
	return !h.anim.Settled() || math.Abs(float64(nat-shown)) > .5
}

// ShownHeight lets an enclosing frame follow the same height signal before
// layout. Reading LayoutBounds during an animation would lag by one frame.
func (h *ContentHeight) ShownHeight() float32 {
	if h.isNaturalFlow.Get() || h.fromNatural && !h.hasReported.Get() {
		return h.frame.LayoutBounds().H
	}
	return max(0, h.anim.Get()+h.childOffset.Get())
}

// ShownFraction reports reactively the ratio of h's current animated height to
// its measured natural height in [0, 1], returning 1 in natural flow.
func (h *ContentHeight) ShownFraction() float32 {
	if h == nil || h.anim == nil {
		return 0
	}
	if h.isNaturalFlow.Get() {
		return 1
	}
	nat := h.natural.Get()
	if nat <= 0 {
		if h.keepMounted != nil && h.keepMounted.Get() {
			return 0
		}
		return 0
	}
	return max(0, min(1, (h.anim.Get()+h.childOffset.Get())/nat))
}

// CollapseState reports h's current visible height, natural height, and active
// collapse timeline (if currently collapsing from visible).
func (h *ContentHeight) CollapseState() (reported, natural float32, started time.Time, duration time.Duration) {
	if h == nil || h.natural == nil {
		return 0, 0, time.Time{}, 0
	}
	nat := h.natural.Peek()
	if h.isNaturalFlow.Peek() {
		return nat, nat, time.Time{}, 0
	}
	shown := max(0, h.reported)
	if h.reported < 0 {
		shown = max(0, h.anim.Peek()+h.childOffset.Peek())
	}
	return shown, nat, h.collapseStart, h.collapseDuration
}

// Sync primes tracked height when an external handoff directly drives frame
// height on the same element.
func (h *ContentHeight) Sync(height, naturalHeight float32) {
	if h == nil {
		return
	}
	h.syncing = true
	defer func() { h.syncing = false }()
	h.anim.Jump(height)
	h.wasNaturalFlow = false
	h.natural.Set(naturalHeight)
	h.reported = height
	h.hasReported.Set(true)
	h.childOffset.Set(0)
	h.lastWidth = -1
}

// AddChildDelta absorbs a nested child's own height animation delta as an
// additive offset so it never cancels or restarts an in-flight parent ease.
func (h *ContentHeight) AddChildDelta(delta float32) {
	if h == nil || delta == 0 {
		return
	}
	if h.isNaturalFlow.Peek() {
		// Layout already includes the child's movement. Notify the scroll
		// owner before layout without adding any height to the parent.
		if h.onDelta != nil {
			h.onDelta(delta)
		}
		return
	}
	if h.natural.Peek() > 0 || h.childOffset.Peek() > 0 {
		h.childOffset.Update(func(v float32) float32 { return v + delta })
	}
}

// AnimatedContentHeight mounts build once inside frame and eases frame's actual
// layout height. Live replies enter from zero when initiallyVisible is false;
// history and virtual-row remounts with initiallyVisible true establish their
// measured baseline without replaying the content's entrance.
func AnimatedContentHeight(
	frame n.Element,
	visible func() bool,
	initiallyVisible bool,
	duration time.Duration,
	build func(),
) *ContentHeight {
	var anim *n.Animation
	if duration > 0 {
		a := n.Animation{Duration: duration, Ease: n.EaseOut}
		anim = &a
	}
	return AnimatedContentHeightWith(frame, visible, initiallyVisible, func() *n.Animation { return anim }, build)
}

type contentHeightSnapshot struct {
	visible     bool
	naturalFlow bool
	anim        *n.Animation
	size        n.Size
	settled     bool
	reduce      bool
}

func sameContentHeightSnapshot(a, b contentHeightSnapshot) bool {
	if a.visible != b.visible ||
		a.naturalFlow != b.naturalFlow ||
		a.size != b.size ||
		a.settled != b.settled ||
		a.reduce != b.reduce {
		return false
	}
	if a.anim == nil || b.anim == nil {
		return a.anim == b.anim
	}
	return a.anim.Duration == b.anim.Duration &&
		a.anim.Spring == b.anim.Spring &&
		a.anim.Delay == b.anim.Delay &&
		a.anim.NonMotion == b.anim.NonMotion
}

// AnimatedContentHeightWith mounts build once inside frame and eases frame's
// actual layout height using the animation returned by animFn.
// A nil animation (or Reduce Motion) keeps visible content in synchronous natural flow.
func AnimatedContentHeightWith(
	frame n.Element,
	visible func() bool,
	initiallyVisible bool,
	animFn func() *n.Animation,
	build func(),
) *ContentHeight {
	c := n.Current()
	if visible == nil {
		visible = func() bool { return true }
	}
	if animFn == nil {
		animFn = func() *n.Animation { return nil }
	}

	isNaturalFlow := n.NewMemo(func() bool {
		return visible() && (animFn() == nil || c.Preferences().ReduceMotion)
	})
	natural := n.NewSignal(float32(0))
	childOffset := n.NewSignal(float32(0))
	hasReported := n.NewSignal(false)
	anim := n.NewAnimated(0, n.Animation{Duration: 180 * time.Millisecond, Ease: n.EaseOut})

	h := &ContentHeight{
		frame:          frame,
		anim:           anim,
		isNaturalFlow:  isNaturalFlow,
		natural:        natural,
		childOffset:    childOffset,
		hasReported:    hasReported,
		fromNatural:    initiallyVisible,
		lastWidth:      -1,
		reported:       -1,
		wasNaturalFlow: isNaturalFlow.Peek(),
		parent:         activeContentHeight,
	}

	useAutoHeight := n.NewMemo(func() bool {
		if isNaturalFlow.Get() {
			return true
		}
		return visible() && h.fromNatural && natural.Get() == 0 && childOffset.Get() == 0
	})

	keepMounted := n.NewMemo(func() bool {
		return visible() || anim.Get() > 0 || childOffset.Get() > 0
	})
	h.keepMounted = keepMounted

	var content n.Element
	frame.
		Hidden(func() bool { return !keepMounted.Get() }).
		IgnoreInput(func() bool { return !visible() }).
		AccessHidden(func() bool { return !visible() }).
		Style(s.Height(func() s.Length {
			if useAutoHeight.Get() {
				return s.Auto
			}
			return s.Px(max(0, anim.Get()+childOffset.Get()))
		})).
		Children(func() {
			content = n.Column().Key("natural-content").Style(
				contentHeightNaturalWrap,
				s.Dynamic(func() s.Attr {
					if useAutoHeight.Get() {
						return s.Position(s.Relative)
					}
					return contentHeightAbsTop
				}),
			).Children(func() {
				n.Show(keepMounted.Get, func() {
					prevParent := activeContentHeight
					activeContentHeight = h
					defer func() { activeContentHeight = prevParent }()
					if build != nil {
						build()
					}
				})
			})
		})

	contentSize := content.Size()

	n.WatchFunc(func() contentHeightSnapshot {
		return contentHeightSnapshot{
			visible:     visible(),
			naturalFlow: isNaturalFlow.Get(),
			anim:        animFn(),
			size:        contentSize.Get(),
			settled:     anim.Settled(),
			reduce:      c.Preferences().ReduceMotion,
		}
	}, func(snap, _ contentHeightSnapshot) {
		if h.syncing {
			return
		}
		if snap.naturalFlow {
			h.wasNaturalFlow = true
			h.wasVisible = true
			h.collapseStart = time.Time{}
			h.collapseDuration = 0
			if childOffset.Peek() != 0 {
				childOffset.Set(0)
			}
			if snap.size.Height > 0 {
				natural.Set(snap.size.Height)
				h.lastWidth = snap.size.Width
				anim.Jump(snap.size.Height)
				h.reported = snap.size.Height
				hasReported.Set(true)
			}
			return
		}

		// Transitioning out of natural flow: snapshot the live height before
		// starting any height transition (such as collapsing to zero).
		if h.wasNaturalFlow {
			h.wasNaturalFlow = false
			liveH, liveW := snap.size.Height, snap.size.Width
			if liveH <= 0 {
				if lb := frame.LayoutBounds(); lb.H > 0 {
					liveH, liveW = lb.H, lb.W
				}
			}
			if liveH > 0 {
				natural.Set(liveH)
				h.lastWidth = liveW
				anim.Jump(liveH)
				h.reported = liveH
				hasReported.Set(true)
			}
		}

		// Fold accumulated child deltas back into the channel only once the
		// parent's own height ease is idle or collapsing, so child height
		// animations never interrupt an in-flight parent transition.
		if off := childOffset.Peek(); off != 0 && (!snap.visible || snap.settled) {
			newNat := max(0, natural.Peek()+off)
			newVal := max(0, anim.Peek()+off)
			natural.Set(newNat)
			anim.Jump(newVal)
			// Jump estimates velocity from consecutive updates. This offset is
			// already animated by the child. A subsequent parent reflow must
			// not inherit that velocity and overshoot its measured height.
			anim.Stop()
			childOffset.Set(0)
		}

		if snap.visible {
			h.wasVisible = true
			h.collapseStart = time.Time{}
			h.collapseDuration = 0

			curOff := childOffset.Peek()
			base := max(0, snap.size.Height-curOff)
			widthChanged := h.lastWidth > 0 && snap.size.Width > 0 && math.Abs(float64(snap.size.Width-h.lastWidth)) > .5
			if snap.size.Width > 0 {
				h.lastWidth = snap.size.Width
			}
			curNat := natural.Peek()
			if math.Abs(float64(curNat-base)) > .5 {
				jump := (curNat == 0 && h.fromNatural) || widthChanged || snap.anim == nil || snap.reduce
				natural.Set(base)
				if h.opening != nil {
					h.opening.Start()
					return
				}
				if jump {
					anim.Jump(base)
				} else {
					anim.Animate(base, *snap.anim)
				}
			} else if h.opening == nil && curNat > 0 && math.Abs(float64(anim.Target()-curNat)) > .5 {
				if snap.anim == nil || snap.reduce {
					anim.Jump(curNat)
				} else {
					anim.Animate(curNat, *snap.anim)
				}
			}
			return
		}

		// Collapsing or collapsed.
		if h.wasVisible {
			h.wasVisible = false
			if snap.anim != nil && snap.anim.Duration > 0 && !snap.reduce && natural.Peek() > 0 {
				h.collapseStart = c.Now()
				h.collapseDuration = snap.anim.Duration
			} else {
				h.collapseStart = time.Time{}
				h.collapseDuration = 0
			}
		}
		if anim.Target() != 0 || anim.Peek() != 0 {
			if snap.anim == nil || snap.reduce {
				anim.Jump(0)
			} else {
				anim.Animate(0, *snap.anim)
			}
		}
	}, sameContentHeightSnapshot)

	// Emit height deltas during animated transitions and forward to any parent
	// ContentHeight without emitting deltas during synchronous natural flow.
	type shownState struct {
		naturalFlow bool
		nat         float32
		shown       float32
		hasOffset   bool
	}
	n.Watch(func() shownState {
		nf := isNaturalFlow.Get()
		nat := natural.Get()
		off := childOffset.Get()
		shown := max(0, anim.Get()+off)
		return shownState{naturalFlow: nf, nat: nat, shown: shown, hasOffset: off > 0}
	}, func(st, _ shownState) {
		if st.naturalFlow {
			if st.nat > 0 {
				h.reported = st.nat
				hasReported.Set(true)
			}
			return
		}
		if st.nat > 0 || st.hasOffset {
			delta := float32(0)
			if h.reported >= 0 {
				delta = st.shown - h.reported
			}
			h.reported = st.shown
			hasReported.Set(true)
			if delta != 0 {
				if h.onDelta != nil {
					h.onDelta(delta)
				}
				if h.parent != nil {
					h.parent.AddChildDelta(delta)
				}
			}
		}
	})

	return h
}
