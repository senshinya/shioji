package conversationui

import (
	"math"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

const (
	IndicatorHandoffDuration    = 200 * time.Millisecond
	IndicatorGlideDuration      = 180 * time.Millisecond
	IndicatorShimmerResume      = 140 * time.Millisecond
	IndicatorCaptionDelay       = 180 * time.Millisecond
	IndicatorCaptionRest        = 500 * time.Millisecond
	IndicatorReclaimDuration    = 180 * time.Millisecond
	IndicatorSteerDuration      = 180 * time.Millisecond
	IndicatorBreathingPeriodSec = 1.4
)

// IndicatorOwnerKind identifies which transcript surface currently owns the
// single live green indicator dot for a visible conversation surface.
type IndicatorOwnerKind uint8

const (
	IndicatorOwnerNone IndicatorOwnerKind = iota
	IndicatorOwnerTurnFooter
	IndicatorOwnerFoldedTool
	IndicatorOwnerExpandedTool
	IndicatorOwnerEmptyReasoning
	IndicatorOwnerCompaction
)

// IndicatorOwner identifies the single live indicator host in a frame.
type IndicatorOwner struct {
	Kind IndicatorOwnerKind
	Key  string
}

// IndicatorLabelCrossfade holds an in-place caption crossfade independently of
// any spatial glide trajectory so a same-label update never cancels a running
// cross-row glide.
type IndicatorLabelCrossfade struct {
	FromLabel string
	Started   time.Time
	Duration  time.Duration
}

// Fraction returns the normalized linear progress in [0, 1].
func (c *IndicatorLabelCrossfade) Fraction(now time.Time, reduce bool) float32 {
	if c == nil || reduce || c.Duration <= 0 {
		return 1
	}
	elapsed := now.Sub(c.Started)
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= c.Duration {
		return 1
	}
	return float32(elapsed) / float32(c.Duration)
}

// IndicatorGlide holds a cross-row spatial trajectory computed from the
// outgoing host's actual painted position in list content coordinates.
type IndicatorGlide struct {
	FromKind      IndicatorOwnerKind
	FromKey       string
	OriginY       float32 // window Y where the outgoing indicator was last painted
	OriginScrollY float32 // list scroll Y when OriginY was captured
	OriginX       float32 // horizontal offset relative to target metadata X
	Started       time.Time
	Duration      time.Duration
}

// Fraction returns the normalized linear progress in [0, 1].
func (g *IndicatorGlide) Fraction(now time.Time, reduce bool) float32 {
	if g == nil || reduce || g.Duration <= 0 {
		return 1
	}
	elapsed := now.Sub(g.Started)
	if elapsed <= 0 {
		return 0
	}
	if elapsed >= g.Duration {
		return 1
	}
	return float32(elapsed) / float32(g.Duration)
}

// IndicatorHandoff carries both the optional spatial glide and the optional
// label crossfade for an indicator ownership transfer, plus the immutable
// visual phase and elapsed timestamp snapshot.
type IndicatorHandoff struct {
	Label       *IndicatorLabelCrossfade
	Glide       *IndicatorGlide
	Started     *time.Time
	VisualPhase time.Time
}

// NewInPlaceHandoff constructs an IndicatorHandoff for a same-slot transfer
// (stationary green dot, in-place label crossfade, gliding elapsed clock).
func NewInPlaceHandoff(label string, started *time.Time, phase, at time.Time, duration time.Duration) *IndicatorHandoff {
	var lc *IndicatorLabelCrossfade
	if label != "" {
		lc = &IndicatorLabelCrossfade{FromLabel: label, Started: at, Duration: duration}
	}
	return &IndicatorHandoff{
		Label:       lc,
		Started:     started,
		VisualPhase: phase,
	}
}

// RowHandoff transfers a live indicator from the last painted row. When
// no origin was painted, only the caption can transition.
func RowHandoff(owner IndicatorOwner, originY, scrollY float32, label string, started *time.Time, phase, now time.Time) *IndicatorHandoff {
	var glide *IndicatorGlide
	if originY > 0 {
		glide = &IndicatorGlide{FromKind: owner.Kind, FromKey: owner.Key, OriginY: originY, OriginScrollY: scrollY, Started: now, Duration: IndicatorGlideDuration}
	}
	return NewGlideHandoff(label, started, phase, now, IndicatorGlideDuration, glide)
}

// NewGlideHandoff constructs an IndicatorHandoff carrying a cross-row spatial
// glide plus an optional label crossfade.
func NewGlideHandoff(label string, started *time.Time, phase, at time.Time, duration time.Duration, glide *IndicatorGlide) *IndicatorHandoff {
	h := NewInPlaceHandoff(label, started, phase, at, duration)
	h.Glide = glide
	return h
}

// Clone returns a shallow copy with cloned sub-states so callers can store
// snapshots without aliasing.
func (h *IndicatorHandoff) Clone() *IndicatorHandoff {
	if h == nil {
		return nil
	}
	cp := *h
	if h.Label != nil {
		l := *h.Label
		cp.Label = &l
	}
	if h.Glide != nil {
		g := *h.Glide
		cp.Glide = &g
	}
	return &cp
}

// FromLabel returns the outgoing caption label, or "" if none is active.
func (h *IndicatorHandoff) FromLabel() string {
	if h == nil || h.Label == nil {
		return ""
	}
	return h.Label.FromLabel
}

// ProgressSignals returns reactive [0, 1] label and spatial glide
// progress getters driven by n.OnFrame in the current component scope.
func (fh *IndicatorHandoff) ProgressSignals() (labelU func() float32, glideU func() float32) {
	c := n.Current()
	reduce := n.Untrack(c.Preferences).ReduceMotion
	if fh == nil || reduce {
		return func() float32 { return 1 }, func() float32 { return 1 }
	}
	now := c.Now()
	lInit := fh.LabelFraction(now, false)
	gInit := fh.GlideFraction(now, false)
	lSig := n.NewSignal(lInit)
	gSig := n.NewSignal(gInit)
	if lInit < 1 || gInit < 1 {
		n.OnFrame(func(f n.Frame) bool {
			if n.Untrack(c.Preferences).ReduceMotion {
				lSig.Set(1)
				gSig.Set(1)
				return false
			}
			lu := fh.LabelFraction(f.Now, false)
			gu := fh.GlideFraction(f.Now, false)
			lSig.Set(lu)
			gSig.Set(gu)
			return lu < 1 || gu < 1
		})
	}
	return lSig.Get, gSig.Get
}

// IndicatorChevronOpacity lets the label start opening before the disclosure appears.
func IndicatorChevronOpacity(u float32) float32 {
	return n.EaseOut(max(0, min(1, (u-0.25)/0.75)))
}

// LabelFraction returns the label crossfade progress in [0, 1].
func (h *IndicatorHandoff) LabelFraction(now time.Time, reduce bool) float32 {
	if h == nil || h.Label == nil {
		return 1
	}
	return h.Label.Fraction(now, reduce)
}

// GlideFraction returns the spatial glide progress in [0, 1].
func (h *IndicatorHandoff) GlideFraction(now time.Time, reduce bool) float32 {
	if h == nil || h.Glide == nil {
		return 1
	}
	return h.Glide.Fraction(now, reduce)
}

// Active reports whether either the label crossfade or the spatial glide is
// still running at now.
func (h *IndicatorHandoff) Active(now time.Time, reduce bool) bool {
	if h == nil || reduce {
		return false
	}
	return (h.Label != nil && h.Label.Fraction(now, reduce) < 1) ||
		(h.Glide != nil && h.Glide.Fraction(now, reduce) < 1)
}

// ClearLabel clears only the label crossfade sub-state, leaving any active
// spatial glide intact.
func (h *IndicatorHandoff) ClearLabel() {
	if h != nil {
		h.Label = nil
	}
}

// ClearGlide clears only the spatial glide sub-state, leaving any active
// label crossfade intact.
func (h *IndicatorHandoff) ClearGlide() {
	if h != nil {
		h.Glide = nil
	}
}

// IndicatorShimmerGate drives smooth 140ms shimmer ramp-up from the turn state
// machine rather than per-element AnimateTo channels (which jump to target on
// first mount in MyGo).
type IndicatorShimmerGate struct {
	suspended bool
	resumeAt  time.Time
}

// Sample updates the gate and returns the shimmer gain in [0, 1] along with
// whether another animation frame should be scheduled.
func (g *IndicatorShimmerGate) Sample(now time.Time, suspended, reduceMotion bool) (gain float32, animating bool) {
	if reduceMotion {
		g.suspended = suspended
		g.resumeAt = time.Time{}
		return 0, false
	}
	if suspended {
		g.suspended = true
		g.resumeAt = time.Time{}
		return 0, false
	}
	if g.suspended {
		g.suspended = false
		g.resumeAt = now
	}
	if g.resumeAt.IsZero() {
		return 1, false
	}
	elapsed := now.Sub(g.resumeAt)
	if elapsed <= 0 {
		return 0, true
	}
	if elapsed >= IndicatorShimmerResume {
		g.resumeAt = time.Time{}
		return 1, false
	}
	u := float32(elapsed) / float32(IndicatorShimmerResume)
	return n.EaseOut(u), true
}

// TriggerRamp forces a fresh 0 -> 1 ramp starting at now (for example after a
// cross-row glide settles onto a newly mounted surface).
func (g *IndicatorShimmerGate) TriggerRamp(now time.Time) {
	g.suspended = false
	g.resumeAt = now
}

// Reset clears the gate to full settled gain.
func (g *IndicatorShimmerGate) Reset() {
	g.suspended = false
	g.resumeAt = time.Time{}
}

// IndicatorTurnState owns the single authoritative visual phase, owner history,
// shimmer resume gate, and caption debouncer for one active turn so compaction,
// waiting, or row unmounts never lose continuity.
type IndicatorTurnState struct {
	SessionID   string
	Epoch       string
	TurnID      string
	VisualPhase time.Time
	PrevOwner   IndicatorOwner
	PrevLabel   string
	Shimmer     IndicatorShimmerGate
	Caption     ActivityCaptionFilter
}

// SyncTurn binds the state to (sessionID, epoch, turnID), resetting only when
// the turn scope actually changes. Compaction or waiting within the same turn
// preserves VisualPhase so breathing and sweep never jump phase.
func (s *IndicatorTurnState) SyncTurn(sessionID, epoch, turnID string, authoritativeStart *time.Time, now time.Time) {
	if s.SessionID == sessionID && s.Epoch == epoch && s.TurnID == turnID && !s.VisualPhase.IsZero() {
		return
	}
	phase := now
	if authoritativeStart != nil && !authoritativeStart.IsZero() {
		phase = *authoritativeStart
	}
	*s = IndicatorTurnState{
		SessionID:   sessionID,
		Epoch:       epoch,
		TurnID:      turnID,
		VisualPhase: phase,
	}
}

// ResolvePhase returns the authoritative visual phase for turnID, falling back
// to authoritativeStart or fallback when the state is not yet bound to turnID.
// Both transcript rows and the "Return to Latest" pill use this resolver so
// breathing and shimmer stay phase-locked across scroll offscreen/return.
func (s *IndicatorTurnState) ResolvePhase(turnID string, authoritativeStart *time.Time, fallback time.Time) time.Time {
	if s != nil && !s.VisualPhase.IsZero() && (turnID == "" || s.TurnID == turnID) {
		return s.VisualPhase
	}
	if authoritativeStart != nil && !authoritativeStart.IsZero() {
		return *authoritativeStart
	}
	return fallback
}

// IndicatorBreathingAlpha evaluates the unified 1.4s sinusoidal dot breathing
// alpha in [0.4, 1.0] relative to visualPhase.
func IndicatorBreathingAlpha(now, visualPhase time.Time, pulse, reduceMotion bool) float32 {
	if !pulse || reduceMotion {
		return 1
	}
	phase := now.Sub(visualPhase).Seconds() / IndicatorBreathingPeriodSec
	return 0.4 + 0.6*float32((1-math.Cos(2*math.Pi*phase))/2)
}

// IndicatorCrossfadeCurves computes non-clipping box width and outgoing/incoming
// opacities for an in-place status label crossfade at normalized time u in [0,1].
//
// On shrink (inW < outW): outgoing text fades completely to 0 by u=0.38 before
// width starts shrinking at u=0.40, guaranteeing zero clipped outgoing glyphs.
// Incoming text fits within width throughout and fades in over [0.35, 0.90].
//
// On growth (inW >= outW): outgoing text fades over [0, 0.35] while width eases
// rapidly to inW over [0, 0.55] so adjacent elapsed clocks glide immediately;
// incoming text fades in over [0.45, 1.0] once the slot has nearly reached inW.
func IndicatorCrossfadeCurves(outW, inW, u float32) (width, outAlpha, inAlpha float32) {
	u = max(0, min(1, u))
	if inW < outW {
		outAlpha = max(0, 1-u/0.38)
		shrinkU := max(0, min(1, (u-0.40)/0.60))
		width = outW + (inW-outW)*n.EaseOut(shrinkU)
		inAlpha = n.EaseOut(max(0, min(1, (u-0.35)/0.55)))
		return width, outAlpha, inAlpha
	}
	outAlpha = max(0, 1-u/0.35)
	growU := max(0, min(1, u/0.55))
	width = outW + (inW-outW)*n.EaseOut(growU)
	inAlpha = n.EaseOut(max(0, min(1, (u-0.45)/0.55)))
	return width, outAlpha, inAlpha
}

// splitToolPhase keeps the unchanged part of a live caption on one baseline.
// Compare whole runes since unrelated Chinese characters can share UTF-8 bytes.
func splitToolPhase(from, to string) (prefix, outgoing, incoming string) {
	a, b := []rune(from), []rune(to)
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return string(a[:i]), string(a[i:]), string(b[i:])
}

// toolPhaseCurves fades only the changing suffixes. The clock moves early on
// growth and late on shrink. Equal-width replacements leave it stationary.
func toolPhaseCurves(outW, inW, u float32) (width, outAlpha, inAlpha float32) {
	start := float32(0)
	if inW < outW {
		start = .5
	}
	width = outW + (inW-outW)*smoothstep(start, start+.5, u)
	return width, 1 - smoothstep(0, .6, u), smoothstep(.35, 1, u)
}

// IndicatorCrossfadeWidth returns only the width component of
// IndicatorCrossfadeCurves (used when callers manage custom alpha schedules).
func IndicatorCrossfadeWidth(outW, inW, u float32) float32 {
	w, _, _ := IndicatorCrossfadeCurves(outW, inW, u)
	return w
}

// IndicatorPrefixRevealCurves computes synchronized drawer reveal geometry for
// inserting a prefix label (such as "N 次工具调用") to the left of an already
// visible status caption + clock during an in-place handoff.
//
// Using EaseInOut for slot width + right-aligned slide (offsetX = slotW - targetW)
// glued directly to the gliding status caption + immediate smooth alpha starting
// at u=0 prevents an empty gap from opening before the text appears and keeps
// the trailing edge beside the status caption intact without mid-glyph clipping.
func IndicatorPrefixRevealCurves(targetW, gap, u float32) (slotW, leadGap, offsetX, alpha float32) {
	u = max(0, min(1, u))
	e := n.EaseInOut(u)
	slotW = targetW * e
	leadGap = gap * e
	offsetX = slotW - targetW
	alpha = n.EaseInOut(min(1, u/0.75))
	return slotW, leadGap, offsetX, alpha
}

// IndicatorGlideOffset computes the exact Frame 0..N visual translation (dx, dy)
// from a previously painted origin into the target's post-layout window Y,
// compensating for list scroll changes via content coordinates.
//
// Returns valid=false (and zero offset) when origin or target is unmeasurable
// or off-screen, so callers cleanly settle in place instead of flying across
// the viewport.
func IndicatorGlideOffset(originY, originScrollY, currentScrollY, originX, targetY, viewportTop, viewportBottom, u float32) (dx, dy float32, valid bool) {
	if originY <= 0 || u >= 1 {
		return 0, 0, false
	}
	// Map the previously painted origin into the current viewport using list
	// content coordinates so FollowAnimation or touch scrolling cannot drift it.
	originViewportY := originY + (originScrollY - currentScrollY)
	deltaY := targetY - originViewportY
	if viewportBottom > viewportTop {
		margin := float32(48)
		if originViewportY < viewportTop-margin || originViewportY > viewportBottom+margin ||
			targetY < viewportTop-margin || targetY > viewportBottom+margin {
			return 0, 0, false
		}
	}
	if math.Abs(float64(deltaY)) < 0.5 && math.Abs(float64(originX)) < 0.5 {
		return 0, 0, false
	}
	rem := 1 - n.EaseOut(max(0, min(1, u)))
	return originX * rem, -deltaY * rem, true
}

// ShortPhaseLabel returns a lossless compact Chinese phase label for narrow
// mobile widths or large Dynamic Type scales before any ellipsis fallback.
func ShortPhaseLabel(label string) string {
	switch label {
	case "正在压缩上下文":
		return "压缩中"
	case "正在执行命令", "正在执行工具":
		return "执行中"
	case "正在思考":
		return "思考中"
	case "正在回复":
		return "回复中"
	case "正在准备":
		return "准备中"
	default:
		return label
	}
}

// ActivityCaptionFilter debounces transient execution phases (180ms arrival
// delay + 500ms rest hold) consistently across macOS and iOS.
type ActivityCaptionFilter struct {
	Owner     string
	Current   string
	Candidate string
	Since     time.Time
	KeepUntil time.Time
}

// Update filters label for owner at now, returning the caption to display and
// the optional remaining delay before re-evaluation.
func (f *ActivityCaptionFilter) Update(now time.Time, owner, label string, reduceMotion bool) (shown string, retryAfter time.Duration) {
	if owner != "" && f.Owner != owner {
		f.Owner = owner
		f.KeepUntil = time.Time{}
	}
	if f.Current == "" {
		if label != "" {
			f.Current = label
		} else {
			f.Current = "进行中"
		}
	}
	if f.Current == label {
		f.Candidate = ""
		return label, 0
	}
	transient := isTransientPhase(label)
	if !transient {
		f.Candidate = ""
	} else if f.Candidate != label {
		f.Candidate, f.Since = label, now
	}
	wait := f.KeepUntil
	if transient {
		if until := f.Since.Add(IndicatorCaptionDelay); until.After(wait) {
			wait = until
		}
	}
	if now.Before(wait) {
		return f.Current, wait.Sub(now)
	}
	f.Current, f.Candidate = label, ""
	if transient {
		hold := IndicatorCaptionRest
		if !reduceMotion {
			hold += IndicatorReclaimDuration
		}
		f.KeepUntil = now.Add(hold)
	}
	return label, 0
}

// ClearHold releases the rest hold immediately (e.g. on owner switch or prose arrival).
func (f *ActivityCaptionFilter) ClearHold() {
	f.KeepUntil = time.Time{}
}

func isTransientPhase(label string) bool {
	return label == "正在执行命令" || label == "正在执行工具" || label == "正在思考"
}

// HermiteClosingY evaluates the shared C^1-continuous cubic Hermite curve from
// y0 (with initial velocity v0 in DIP/s) down to 0 over duration, guaranteeing
// zero velocity kink when a reasoning summary merges into a closing tool group.
func HermiteClosingY(y0, v0 float32, elapsed, duration time.Duration) float32 {
	if y0 <= 0 || duration <= 0 {
		return 0
	}
	if elapsed <= 0 {
		return y0
	}
	if elapsed >= duration {
		return 0
	}
	u := float32(elapsed) / float32(duration)
	v0T := max(-3*y0, v0*float32(duration.Seconds()))
	oneMinusU := 1 - u
	y := oneMinusU * oneMinusU * (y0*(1+2*u) + v0T*u)
	return max(0, min(y0, y))
}

// ToolToProseHandoff is the unified cross-platform state tracking a live tool
// group (folded or expanded) handing the single green indicator down to the
// arriving assistant prose footer.
type ToolToProseHandoff struct {
	Group         string
	Turn          string
	FadeAt        time.Time
	Label         string
	Started       *time.Time
	OriginY       float32
	OriginScrollY float32
	OriginX       float32
	FromFold      bool
	FromKind      IndicatorOwnerKind
}

// Fraction returns the linear glide progress in [0, 1] over IndicatorGlideDuration.
func (h *ToolToProseHandoff) Fraction(now time.Time) float32 {
	if h == nil {
		return 0
	}
	return min(1, max(0, float32(now.Sub(h.FadeAt))/float32(IndicatorGlideDuration)))
}

// SlotExtent returns the remaining outgoing slot extent in [0, 1].
func (h *ToolToProseHandoff) SlotExtent(now time.Time) float32 {
	if h == nil {
		return 1
	}
	t := float32(now.Sub(h.FadeAt)) / float32(IndicatorGlideDuration)
	return 1 - n.EaseOut(min(1, max(0, t)))
}

// Active reports whether the handoff timeline is still running at now.
func (h *ToolToProseHandoff) Active(now time.Time, reduce bool) bool {
	if h == nil || reduce {
		return false
	}
	return now.Before(h.FadeAt.Add(IndicatorGlideDuration))
}

// ClosingMorphGeometry parameterizes platform spacing for ToolClosingMorph so
// macOS and iOS share identical C^1 Hermite height, body opacity, status lift,
// and chevron rotation derivations.
type ClosingMorphGeometry struct {
	StatusBase    float32 // height of bottom status row + trailing clearance (macOS: 24, iOS: lineHeight + itemGap/2)
	HeadBase      float32 // resting heading bottom padding (macOS: 4, iOS: itemGap/2)
	HeadExtra     float32 // extra heading bottom padding when open (macOS: 4, iOS: rowGap - itemGap/2)
	StatusTopMax  float32 // max top padding above status row during morph (macOS: 8, iOS: itemGap)
	StatusAndGaps float32 // height below reasoning body text (macOS: 36, iOS: StatusBase + rowGap + itemGap/2)
	BodyInset     float32 // bodyNatural margin subtracted in progress denominator (macOS: 8, iOS: rowGap)
}

// ToolClosingMorph derives all synchronized frame values from one C^1 Hermite
// curve Y(t) shared between macOS and iOS.
type ToolClosingMorph struct {
	WasOpen        bool
	BodyNatural    float32
	ClosingY0      float32
	ClosingV0      float32
	Started        time.Time
	ChevronStarted time.Time
	Duration       time.Duration
	Geom           ClosingMorphGeometry
}

func (m ToolClosingMorph) ClosingY(now time.Time) float32 {
	if m.ClosingY0 <= 0 || m.Duration <= 0 {
		return 0
	}
	return HermiteClosingY(m.ClosingY0, m.ClosingV0, now.Sub(m.Started), m.Duration)
}

func (m ToolClosingMorph) HeadingBottom(now time.Time) float32 {
	y := m.ClosingY(now)
	return m.Geom.HeadBase + max(0, min(m.Geom.HeadExtra, y-m.Geom.StatusBase))
}

func (m ToolClosingMorph) BodyProgress(now time.Time) float32 {
	if !m.WasOpen || m.BodyNatural <= m.Geom.BodyInset {
		return 0
	}
	y := m.ClosingY(now)
	return max(0, min(1, (y-m.Geom.StatusAndGaps)/(m.BodyNatural-m.Geom.BodyInset)))
}

func (m ToolClosingMorph) BodyOpacity(now time.Time) float32 {
	rem0 := m.ClosingY0 - m.Geom.StatusAndGaps
	if rem0 <= 0 {
		return 0
	}
	fadeRange := min(float32(20), rem0*0.6)
	if fadeRange <= 0 {
		return 1
	}
	y := m.ClosingY(now)
	return max(0, min(1, (y-m.Geom.StatusAndGaps)/fadeRange))
}

func (m ToolClosingMorph) StatusTop(now time.Time) float32 {
	y := m.ClosingY(now)
	return max(0, min(m.Geom.StatusTopMax, y-(m.Geom.StatusBase+m.Geom.HeadExtra)))
}

func (m ToolClosingMorph) StatusReveal(now time.Time) float32 {
	if m.Geom.StatusBase <= 0 {
		return 0
	}
	y := m.ClosingY(now)
	return max(0, min(1, y/m.Geom.StatusBase))
}

func (m ToolClosingMorph) ChevronAngle(now time.Time, chevronDuration time.Duration) float32 {
	if !m.WasOpen || chevronDuration <= 0 {
		return -90
	}
	start := m.ChevronStarted
	if start.IsZero() {
		start = m.Started
	}
	u := min(1, max(0, float32(now.Sub(start))/float32(chevronDuration)))
	return -90 * n.EaseOut(u)
}

// SteerGlideFraction is linear. IndicatorGlideOffset applies easing after layout.
func SteerGlideFraction(started, now time.Time) float32 {
	if started.IsZero() {
		return 0
	}
	return min(1, max(0, float32(now.Sub(started))/float32(IndicatorSteerDuration)))
}

// SteerTransitionFraction returns the eased [0, 1] progress for a steer footer
// handoff shared by macOS, iOS and Android.
func SteerTransitionFraction(started, now time.Time, reduce bool) float32 {
	if reduce {
		return 1
	}
	return n.EaseOut(SteerGlideFraction(started, now))
}

// SteerOutgoingOpacity returns the outgoing status opacity for a steer handoff.
// On toolOnly steers the prose footer glides the single live dot from frame 0,
// so callers that vacate the outgoing dot override it to 0.
func SteerOutgoingOpacity(p float32, toolOnly bool) float32 {
	if toolOnly {
		return max(0, 1-2*p)
	}
	return 1 - p
}

// SteerIncomingOpacity returns the incoming status opacity for a steer handoff.
func SteerIncomingOpacity(p float32, toolOnly bool) float32 {
	if toolOnly {
		return max(0, 2*p-1)
	}
	return 1
}

// RunningElapsedStart keeps the worker's original turn start intact. Only
// an accepted same-turn input can start a new visible interval.
func RunningElapsedStart(turn domain.Turn, items []domain.Item) *time.Time {
	for i := len(items) - 1; i >= 0; i-- {
		it := &items[i]
		if it.TurnID != turn.ID || it.Kind != "user" || it.WorkID != "" || (it.Status != "" && it.Status != "sent") || it.SentAt == nil || it.SentAt.IsZero() {
			continue
		}
		if turn.StartedAt == nil || it.SentAt.After(*turn.StartedAt) {
			return it.SentAt
		}
		break
	}
	return turn.StartedAt
}

// FirstVisibleReply identifies a new visible row below an existing footer.
// Later text deltas in that row must not restart the glide.
func FirstVisibleReply(prev IndicatorOwner, previousTail string, item domain.Item, turnID string) bool {
	return prev.Kind == IndicatorOwnerTurnFooter && previousTail != "" && previousTail != item.ID && item.Kind == "assistant" && item.TurnID == turnID && !domain.HistorySpacer(item)
}
