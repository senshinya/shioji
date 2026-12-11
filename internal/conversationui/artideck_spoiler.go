package conversationui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

const (
	// ArtideckUnspoilerDuration mirrors Telegram iOS MediaDustNode's reveal
	// cadence (~90ms radial repulsion burst + ~480ms expanding circular hole wipe).
	ArtideckUnspoilerDuration = 580 * time.Millisecond

	// ArtideckSpoilerSettleDuration is the calm fade-out duration when a hero
	// preview finishes loading without an image (or retries are exhausted).
	ArtideckSpoilerSettleDuration = 260 * time.Millisecond

	// ArtideckFooterGraceDuration holds the footer blank briefly while fast
	// metadata is still in flight so local/LAN cards never flash a generic
	// placeholder ("画板") before fading in real metadata.
	ArtideckFooterGraceDuration       = 90 * time.Millisecond
	ArtideckFooterPlaceholderFadeIn   = 120 * time.Millisecond
	ArtideckFooterFadeOutDuration     = 110 * time.Millisecond
	ArtideckFooterFadeInDuration      = 170 * time.Millisecond
	ArtideckFooterFadeTotal           = ArtideckFooterFadeOutDuration + ArtideckFooterFadeInDuration

	// Telegram-iOS / Telegram-Android spoiler particle constants
	// (from MediaDustNode.swift, SpoilerEffect2.java & spoiler_vertex.glsl).
	spoilerNoiseScale    = float32(6.0)
	spoilerNoiseSpeed    = float32(0.6)
	spoilerNoiseMovement = float32(4.0)
	spoilerLongevity     = float32(1.4)
	spoilerForceMult     = float32(0.6)
	spoilerMaxVelocity   = float32(6.0)
	spoilerTimeScale     = float32(0.65)
	spoilerCoverBlur     = float32(18.0)
	spoilerCoverScale    = float32(1.06)
	spoilerFlowCols      = 16
	spoilerFlowRows      = 8
)

// ArtideckSpoilerPhase describes the current visual phase of a hero card media
// slot.
type ArtideckSpoilerPhase uint8

const (
	ArtideckSpoilerSettledEmpty ArtideckSpoilerPhase = iota
	ArtideckSpoilerLoading
	ArtideckSpoilerSettlingEmpty
	ArtideckSpoilerUnspoiling
	ArtideckSpoilerRevealed
)

type spoilerParticle struct {
	x, y       float32
	vx, vy     float32
	age        float32
	duration   float32
	brightness float32
	diameter   float32
}

type spoilerSim struct {
	seed       uint32
	w, h       float32
	lastTime   time.Time
	simSec     float32
	repelSec   float32
	particles  []spoilerParticle
	flowX      [spoilerFlowCols * spoilerFlowRows]float32
	flowY      [spoilerFlowCols * spoilerFlowRows]float32
	rngState   uint32
}

// ArtideckSpoilerState tracks per-card Telegram-style spoiler and unspoiler
// animation state.
type ArtideckSpoilerState struct {
	initialized bool
	wasSpoiled  bool
	startedAt   time.Time
	revealStart time.Time
	revealDone  bool
	settleStart time.Time
	settleDone  bool
	sim         *spoilerSim
}

// ArtideckSpoilerFrame holds the sampled render parameters for one frame of a
// hero card preview slot.
type ArtideckSpoilerFrame struct {
	Phase           ArtideckSpoilerPhase
	ShowBaseImage   bool
	ShowCover       bool
	CoverOpacity    float32
	BlurredOpacity  float32
	BlurredBlur     float32
	BlurredScale    float32
	HasHoleMask     bool
	HoleMask        n.RadialGradient
	IconOpacity     float32
	NeedsBuildFrame bool
	NeedsPaintFrame bool
	RevealProgress  float32

	seed      uint32
	dark      bool
	reduced   bool
	startedAt time.Time
	sim       *spoilerSim
}

// Sample advances the spoiler/unspoiler state machine and returns the visual
// parameters for the current frame. Callers drive frame updates (e.g. via
// ui.OnFrame) while NeedsBuildFrame is true.
func (s *ArtideckSpoilerState) Sample(now time.Time, key string, hasImage, loading, dark, reduced, allowAnimate bool) ArtideckSpoilerFrame {
	seed := spoilerSeed(key)
	if !s.initialized {
		s.initialized = true
		s.startedAt = now
		switch {
		case hasImage:
			s.revealDone = true
		case loading:
			s.wasSpoiled = true
		default:
			s.settleDone = true
		}
	}

	if hasImage {
		s.settleStart = time.Time{}
		s.settleDone = false
		if s.revealDone || !s.wasSpoiled || reduced {
			s.revealDone = true
			s.sim = nil
			return ArtideckSpoilerFrame{
				Phase:          ArtideckSpoilerRevealed,
				ShowBaseImage:  true,
				RevealProgress: 1,
				seed:           seed,
				dark:           dark,
				reduced:        reduced,
				startedAt:      s.startedAt,
			}
		}
		if s.revealStart.IsZero() {
			s.revealStart = now
		}
		elapsed := max(0, now.Sub(s.revealStart))
		p := float32(elapsed) / float32(ArtideckUnspoilerDuration)
		if p >= 1 {
			s.revealDone = true
			s.sim = nil
			return ArtideckSpoilerFrame{
				Phase:          ArtideckSpoilerRevealed,
				ShowBaseImage:  true,
				RevealProgress: 1,
				seed:           seed,
				dark:           dark,
				reduced:        reduced,
				startedAt:      s.startedAt,
			}
		}
		sim := s.ensureSim(seed)
		// First ~90ms: blurred preview crossfades into the spoiler cover while
		// Telegram's fingerAttractor bursts particles outward from the center.
		// Then ~90ms..580ms: inverted circular hole mask wipes the entire cover
		// (blurred preview + scrim + particles) cleanly outward, revealing the
		// razor-sharp base image inside the expanding circle.
		blurFade := smoothstep(0.0, 0.16, p)
		wipeT := clamp01((p - 0.14) / 0.86)
		hasMask := wipeT > 0.001
		var mask n.RadialGradient
		if hasMask {
			mask = buildUnspoilerHoleMask(wipeT)
		}
		return ArtideckSpoilerFrame{
			Phase:           ArtideckSpoilerUnspoiling,
			ShowBaseImage:   true,
			ShowCover:       true,
			CoverOpacity:    1,
			BlurredOpacity:  blurFade,
			BlurredBlur:     spoilerCoverBlur,
			BlurredScale:    spoilerCoverScale,
			HasHoleMask:     hasMask,
			HoleMask:        mask,
			NeedsBuildFrame: allowAnimate,
			RevealProgress:  p,
			seed:            seed,
			dark:            dark,
			reduced:         reduced,
			startedAt:       s.startedAt,
			sim:             sim,
		}
	}

	if loading {
		if s.revealDone || s.settleDone || !s.revealStart.IsZero() || !s.settleStart.IsZero() {
			s.revealDone = false
			s.revealStart = time.Time{}
			s.settleDone = false
			s.settleStart = time.Time{}
			if s.sim != nil {
				s.sim.repelSec = 0
			}
			if s.startedAt.IsZero() {
				s.startedAt = now
			}
		}
		s.wasSpoiled = true
		sim := s.ensureSim(seed)
		return ArtideckSpoilerFrame{
			Phase:           ArtideckSpoilerLoading,
			ShowCover:       true,
			CoverOpacity:    1,
			NeedsPaintFrame: !reduced && allowAnimate,
			seed:            seed,
			dark:            dark,
			reduced:         reduced,
			startedAt:       s.startedAt,
			sim:             sim,
		}
	}

	// No image and no longer loading: settle cleanly to the calm static icon.
	if s.settleDone || !s.wasSpoiled || reduced {
		s.settleDone = true
		s.sim = nil
		return ArtideckSpoilerFrame{
			Phase:       ArtideckSpoilerSettledEmpty,
			IconOpacity: 1,
			seed:        seed,
			dark:        dark,
			reduced:     reduced,
			startedAt:   s.startedAt,
		}
	}
	if s.settleStart.IsZero() {
		s.settleStart = now
	}
	elapsed := max(0, now.Sub(s.settleStart))
	q := float32(elapsed) / float32(ArtideckSpoilerSettleDuration)
	if q >= 1 {
		s.settleDone = true
		s.sim = nil
		return ArtideckSpoilerFrame{
			Phase:       ArtideckSpoilerSettledEmpty,
			IconOpacity: 1,
			seed:        seed,
			dark:        dark,
			reduced:     reduced,
			startedAt:   s.startedAt,
		}
	}
	fade := 1 - n.EaseOut(q)
	return ArtideckSpoilerFrame{
		Phase:           ArtideckSpoilerSettlingEmpty,
		ShowCover:       fade > 0.005,
		CoverOpacity:    fade,
		IconOpacity:     n.EaseOut(q),
		NeedsBuildFrame: allowAnimate,
		seed:            seed,
		dark:            dark,
		reduced:         reduced,
		startedAt:       s.startedAt,
		sim:             s.ensureSim(seed),
	}
}

func (s *ArtideckSpoilerState) ensureSim(seed uint32) *spoilerSim {
	if s.sim == nil || s.sim.seed != seed {
		s.sim = &spoilerSim{seed: seed, rngState: seed ^ 0x6d2b79f5}
	}
	return s.sim
}

// buildUnspoilerHoleMask reproduces Telegram-iOS generateMaskImage(inverse: true)
// (transparent inside 0..0.70*R, feathered across 0.70*R..0.95*R, opaque outside).
// Radius=0 targets the farthest corner so the circular wipe scales cleanly to any
// card aspect ratio.
func buildUnspoilerHoleMask(wipeT float32) n.RadialGradient {
	// Front-loaded smooth circular expansion mirroring Telegram's scale 0.33 -> 10.5.
	eased := unspoilerWipeCurve(wipeT)
	holeOuter := 0.04 + 1.44*eased
	inner := holeOuter * 0.70
	outer := holeOuter * 0.95
	transparent := s.RGBA(255, 255, 255, 0)
	opaque := s.RGBA(255, 255, 255, 1)

	if inner >= 1 {
		return n.RadialGradient{
			Center: n.Point{X: 0.5, Y: 0.5},
			Radius: 0,
			Stops: []n.GradientStop{
				{Color: transparent, At: 0},
				{Color: transparent, At: 1},
			},
		}
	}
	if outer >= 1 {
		edgeAlpha := clamp01((1 - inner) / max(0.0001, outer-inner))
		return n.RadialGradient{
			Center: n.Point{X: 0.5, Y: 0.5},
			Radius: 0,
			Stops: []n.GradientStop{
				{Color: transparent, At: 0},
				{Color: transparent, At: inner},
				{Color: s.RGBA(255, 255, 255, edgeAlpha), At: 1},
			},
		}
	}
	return n.RadialGradient{
		Center: n.Point{X: 0.5, Y: 0.5},
		Radius: 0,
		Stops: []n.GradientStop{
			{Color: transparent, At: 0},
			{Color: transparent, At: inner},
			{Color: opaque, At: outer},
			{Color: opaque, At: 1},
		},
	}
}

var unspoilerWipeCurve = n.CubicBezier(0.24, 0.08, 0.22, 1.0)

func (f ArtideckSpoilerFrame) elapsedSeconds(p *n.Painter) float64 {
	if f.reduced || f.startedAt.IsZero() || p == nil {
		return 0
	}
	return max(0, p.Now().Sub(f.startedAt).Seconds())
}

// PaintBackdrop draws the soft, deeply blurred multi-tonal placeholder veil
// behind the dust before the actual preview image arrives.
func (f ArtideckSpoilerFrame) PaintBackdrop(p *n.Painter, r n.Rect) {
	if !f.ShowCover || r.W <= 0 || r.H <= 0 {
		return
	}

	// Rich neutral frosted canvas base so dense pure-white Telegram micro-snow
	// always pops cleanly in both dark and light appearances.
	if f.dark {
		p.Fill(r, s.RGB(24, 28, 36), 0)
	} else {
		p.Fill(r, s.RGB(178, 186, 198), 0)
	}

	type cloudSpec struct {
		colDark  s.Color
		colLight s.Color
		baseX    float32
		baseY    float32
		ampX     float32
		ampY     float32
		freqX    float32
		freqY    float32
		radiusK  float32
	}
	clouds := [5]cloudSpec{
		{
			colDark: s.RGBA(74, 96, 134, 0.42), colLight: s.RGBA(120, 138, 168, 0.46),
			baseX: 0.20, baseY: 0.36, ampX: 0.14, ampY: 0.18, freqX: 0.24, freqY: 0.17, radiusK: 0.62,
		},
		{
			colDark: s.RGBA(104, 88, 142, 0.34), colLight: s.RGBA(146, 136, 174, 0.38),
			baseX: 0.78, baseY: 0.64, ampX: 0.15, ampY: 0.17, freqX: 0.19, freqY: 0.26, radiusK: 0.58,
		},
		{
			colDark: s.RGBA(56, 102, 118, 0.36), colLight: s.RGBA(102, 138, 158, 0.40),
			baseX: 0.52, baseY: 0.24, ampX: 0.16, ampY: 0.15, freqX: 0.16, freqY: 0.22, radiusK: 0.54,
		},
		{
			colDark: s.RGBA(142, 152, 174, 0.22), colLight: s.RGBA(232, 237, 246, 0.44),
			baseX: 0.34, baseY: 0.76, ampX: 0.18, ampY: 0.14, freqX: 0.21, freqY: 0.15, radiusK: 0.50,
		},
		{
			colDark: s.RGBA(88, 102, 124, 0.28), colLight: s.RGBA(112, 124, 146, 0.36),
			baseX: 0.84, baseY: 0.26, ampX: 0.12, ampY: 0.20, freqX: 0.18, freqY: 0.21, radiusK: 0.52,
		},
	}

	diag := float32(math.Hypot(float64(r.W), float64(r.H)))
	t := f.elapsedSeconds(p)
	for i, cl := range clouds {
		h := spoilerHash(f.seed, uint32(i+1), 0x9e3779b9)
		phX := float64(h&0xffff) / 65535.0 * 2 * math.Pi
		phY := float64((h>>16)&0xffff) / 65535.0 * 2 * math.Pi
		cx := cl.baseX + cl.ampX*float32(math.Sin(t*float64(cl.freqX)+phX))
		cy := cl.baseY + cl.ampY*float32(math.Cos(t*float64(cl.freqY)+phY))
		col := cl.colLight
		if f.dark {
			col = cl.colDark
		}
		peak := float32(col.A) / 255.0
		p.FillRadialGradient(r, n.RadialGradient{
			Center: n.Point{X: cx, Y: cy},
			Radius: diag * cl.radiusK,
			Stops: []n.GradientStop{
				{Color: s.RGBA(col.R, col.G, col.B, peak), At: 0},
				{Color: s.RGBA(col.R, col.G, col.B, peak*0.42), At: 0.52},
				{Color: s.RGBA(col.R, col.G, col.B, 0), At: 1},
			},
		}, 0)
	}
}

// PaintDust draws the subtle contrast scrim over bright blurred previews and
// Telegram's dense curl-noise shimmering dust particle field.
func (f ArtideckSpoilerFrame) PaintDust(p *n.Painter, r n.Rect) {
	if !f.ShowCover || r.W <= 0 || r.H <= 0 || f.sim == nil {
		return
	}
	if f.NeedsPaintFrame {
		p.AnimationFrameRate(60)
	}

	// Keep pure white Telegram dust clearly visible even when a bright light-mode
	// artboard preview blooms into the blurred cover layer.
	if f.BlurredOpacity > 0.01 {
		scrimAlpha := float32(0.18) * f.BlurredOpacity
		if f.dark {
			scrimAlpha = 0.14 * f.BlurredOpacity
		}
		p.Fill(r, s.RGBA(14, 18, 26, scrimAlpha), 0)
	}

	sim := f.sim
	sim.step(p.Now(), r.W, r.H, f.Phase == ArtideckSpoilerUnspoiling, f.reduced)

	for i := range sim.particles {
		pt := &sim.particles[i]
		// Telegram spoiler_vertex.glsl: alpha = sin(particleTime * pi) * (0.6 + 0.4 * rand)
		alpha := float32(math.Sin(float64(pt.age)*math.Pi)) * pt.brightness
		if alpha <= 0.02 {
			continue
		}
		d := pt.diameter
		rad := d * 0.5
		p.Fill(n.Rect{X: r.X + pt.x - rad, Y: r.Y + pt.y - rad, W: d, H: d}, s.RGBA(255, 255, 255, alpha), rad)
	}
}

func (sim *spoilerSim) nextRand() float32 {
	// xorshift32
	x := sim.rngState
	if x == 0 {
		x = 0x9e3779b9
	}
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	sim.rngState = x
	return float32(x&0x00ffffff) / float32(0x01000000)
}

func (sim *spoilerSim) initParticles(w, h float32) {
	count := int(w * h * 0.025)
	if count < 550 {
		count = 550
	} else if count > 2200 {
		count = 2200
	}
	sim.w, sim.h = w, h
	sim.particles = make([]spoilerParticle, count)
	for i := range sim.particles {
		sim.particles[i] = spoilerParticle{
			x:          sim.nextRand() * w,
			y:          sim.nextRand() * h,
			age:        sim.nextRand(),
			duration:   0.5 + 2.0*sim.nextRand(),
			brightness: 0.6 + 0.4*sim.nextRand(),
			diameter:   1.05 + 0.45*sim.nextRand(),
		}
	}
}

func (sim *spoilerSim) step(now time.Time, w, h float32, repelling, reduced bool) {
	if len(sim.particles) == 0 || abs32(sim.w-w) > 8 || abs32(sim.h-h) > 8 {
		sim.initParticles(w, h)
		sim.lastTime = now
		return
	}
	if reduced {
		return
	}
	if sim.lastTime.IsZero() {
		sim.lastTime = now
		return
	}
	rawDt := float32(now.Sub(sim.lastTime).Seconds())
	sim.lastTime = now
	if rawDt <= 0 {
		return
	}
	if rawDt > 0.05 {
		rawDt = 0.05
	}
	dt := rawDt * spoilerTimeScale
	sim.simSec += dt

	msz := min(w, h)
	if msz < 1 {
		msz = 1
	}
	sim.sampleCurlField(w, h, msz, sim.simSec)

	maxVel := spoilerMaxVelocity / 100.0 * msz
	forceK := spoilerForceMult * dt * msz * 0.1
	cx, cy := w*0.5, h*0.5
	repelRadius := max(w, h)

	if repelling {
		sim.repelSec += rawDt
	} else {
		sim.repelSec = 0
	}

	invW := float32(spoilerFlowCols-1) / max(1, w)
	invH := float32(spoilerFlowRows-1) / max(1, h)

	for i := range sim.particles {
		pt := &sim.particles[i]
		pt.age += dt * pt.duration / spoilerLongevity
		if pt.age >= 1 {
			pt.age -= float32(math.Floor(float64(pt.age)))
			pt.duration = 0.5 + 2.0*sim.nextRand()
			pt.brightness = 0.6 + 0.4*sim.nextRand()
			pt.vx, pt.vy = 0, 0
			// Gently re-seed position on rebirth when not repelling to prevent
			// long-term density clumping in curl sinks.
			if !repelling {
				pt.x = sim.nextRand() * w
				pt.y = sim.nextRand() * h
			}
		}

		// Bilinear lookup from the coherent 3D curl-noise flow grid.
		fx, fy := sim.lookupFlow(pt.x*invW, pt.y*invH)
		pt.vx += fx * forceK
		pt.vy += fy * forceK

		if repelling {
			// Telegram MediaDustNode fingerAttractor: negative falloff radial
			// repulsion pushes dust outward from the center ahead of the hole.
			dx := pt.x - cx
			dy := pt.y - cy
			dist := float32(math.Hypot(float64(dx), float64(dy)))
			if dist < 0.5 {
				ang := float64(sim.nextRand()) * 2 * math.Pi
				dx, dy = float32(math.Cos(ang)), float32(math.Sin(ang))
				dist = 1
			}
			falloff := clamp01(1 - dist/max(1, repelRadius))
			repelAccel := (260 + 420*falloff) * rawDt
			pt.vx += (dx / dist) * repelAccel
			pt.vy += (dy / dist) * repelAccel
			pt.x += pt.vx * rawDt
			pt.y += pt.vy * rawDt
		} else {
			vlen := float32(math.Hypot(float64(pt.vx), float64(pt.vy)))
			if vlen > maxVel {
				s := maxVel / vlen
				pt.vx *= s
				pt.vy *= s
			}
			pt.x = wrapFloat(pt.x+pt.vx*dt, w)
			pt.y = wrapFloat(pt.y+pt.vy*dt, h)
		}
	}
}

// sampleCurlField evaluates Telegram's smooth 3D curl-noise velocity field on a
// compact grid once per frame so all particles flow in coherent organic eddies.
func (sim *spoilerSim) sampleCurlField(w, h, msz, t float32) {
	aspect := w / max(1, h)
	shift := t * (spoilerNoiseMovement / 100.0 * msz)
	z := t * spoilerNoiseSpeed
	seedOff := float32(sim.seed&0xff) * 0.137

	const eps = float32(0.08)
	for gy := 0; gy < spoilerFlowRows; gy++ {
		py := (float32(gy) / float32(spoilerFlowRows-1)) * h
		ny := wrapFloat((py+shift)/max(1, h), 1) * spoilerNoiseScale
		for gx := 0; gx < spoilerFlowCols; gx++ {
			px := (float32(gx) / float32(spoilerFlowCols-1)) * w
			nx := wrapFloat((px+shift)/max(1, w)*aspect, 1) * spoilerNoiseScale

			// 2D curl of 3D smooth value noise: (dN/dy, -dN/dx)
			dnDy := valueNoise3(nx, ny+eps, z, seedOff) - valueNoise3(nx, ny-eps, z, seedOff)
			dnDx := valueNoise3(nx+eps, ny, z, seedOff) - valueNoise3(nx-eps, ny, z, seedOff)
			fx, fy := dnDy, -dnDx
			mag := float32(math.Hypot(float64(fx), float64(fy)))
			if mag > 1e-4 {
				fx /= mag
				fy /= mag
			}
			idx := gy*spoilerFlowCols + gx
			sim.flowX[idx] = fx
			sim.flowY[idx] = fy
		}
	}
}

func (sim *spoilerSim) lookupFlow(gx, gy float32) (float32, float32) {
	if gx < 0 {
		gx = 0
	} else if gx > spoilerFlowCols-1.001 {
		gx = spoilerFlowCols - 1.001
	}
	if gy < 0 {
		gy = 0
	} else if gy > spoilerFlowRows-1.001 {
		gy = spoilerFlowRows - 1.001
	}
	x0 := int(gx)
	y0 := int(gy)
	tx := gx - float32(x0)
	ty := gy - float32(y0)
	i00 := y0*spoilerFlowCols + x0
	i10 := i00 + 1
	i01 := i00 + spoilerFlowCols
	i11 := i01 + 1

	fx0 := sim.flowX[i00]*(1-tx) + sim.flowX[i10]*tx
	fx1 := sim.flowX[i01]*(1-tx) + sim.flowX[i11]*tx
	fy0 := sim.flowY[i00]*(1-tx) + sim.flowY[i10]*tx
	fy1 := sim.flowY[i01]*(1-tx) + sim.flowY[i11]*tx
	return fx0*(1-ty) + fx1*ty, fy0*(1-ty) + fy1*ty
}

func valueNoise3(x, y, z, seedOff float32) float32 {
	x += seedOff
	ix := int32(math.Floor(float64(x)))
	iy := int32(math.Floor(float64(y)))
	iz := int32(math.Floor(float64(z)))
	fx := x - float32(ix)
	fy := y - float32(iy)
	fz := z - float32(iz)
	ux := fx * fx * (3 - 2*fx)
	uy := fy * fy * (3 - 2*fy)
	uz := fz * fz * (3 - 2*fz)

	c000 := latticeRand(ix, iy, iz)
	c100 := latticeRand(ix+1, iy, iz)
	c010 := latticeRand(ix, iy+1, iz)
	c110 := latticeRand(ix+1, iy+1, iz)
	c001 := latticeRand(ix, iy, iz+1)
	c101 := latticeRand(ix+1, iy, iz+1)
	c011 := latticeRand(ix, iy+1, iz+1)
	c111 := latticeRand(ix+1, iy+1, iz+1)

	x00 := c000 + (c100-c000)*ux
	x10 := c010 + (c110-c010)*ux
	x01 := c001 + (c101-c001)*ux
	x11 := c011 + (c111-c011)*ux
	y0 := x00 + (x10-x00)*uy
	y1 := x01 + (x11-x01)*uy
	return y0 + (y1-y0)*uz
}

func latticeRand(x, y, z int32) float32 {
	h := uint32(x)*374761393 ^ uint32(y)*668265263 ^ uint32(z)*2147483647
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float32(h&0xffff) / 65535.0
}

func spoilerSeed(key string) uint32 {
	seed := uint32(2166136261)
	for i := range len(key) {
		seed = (seed ^ uint32(key[i])) * 16777619
	}
	if seed == 0 {
		seed = 0x811c9dc5
	}
	return seed
}

func spoilerHash(a, b, c uint32) uint32 {
	h := a ^ (b * 374761393) ^ (c * 668265263)
	h = (h ^ (h >> 13)) * 1274126177
	return h ^ (h >> 16)
}

func wrapFloat(v, span float32) float32 {
	if span <= 0 {
		return 0
	}
	m := float32(math.Mod(float64(v), float64(span)))
	if m < 0 {
		m += span
	}
	return m
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func smoothstep(edge0, edge1, x float32) float32 {
	if edge1 <= edge0 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3 - 2*t)
}

// ArtideckFooterFadeState drives the card footer hydration transition:
//   - If metadata is already ready on frame 1 (e.g. prefetched or cached), it
//     renders immediately at full opacity with zero delay.
//   - If metadata is still loading on frame 1, it holds a short grace window
//     (ArtideckFooterGraceDuration) so fast reads fade directly into real
//     content without flashing a generic "画板" placeholder.
//   - On slower connections past the grace window, the placeholder fades in
//     calmly, and real metadata performs a sequential fade-out -> fade-in.
type ArtideckFooterFadeState struct {
	initialized      bool
	wasUnloaded      bool
	placeholderShown bool
	waitStart        time.Time
	placeholder      ArtideckFooterContent
	swapStart        time.Time
	fadeInOnly       bool
	done             bool
}

// ArtideckFooterContent holds the display fields of an Artideck card footer.
type ArtideckFooterContent struct {
	Title      string
	Subtitle   string
	CheckLabel string
	Badge      string
}

// ArtideckFooterFadeFrame is one sampled frame of the footer crossfade.
type ArtideckFooterFadeFrame struct {
	Content         ArtideckFooterContent
	Opacity         float32
	NeedsBuildFrame bool
}

// Sample updates the footer fade state and returns the content and opacity to
// render for the current frame.
func (s *ArtideckFooterFadeState) Sample(now time.Time, loaded, loadingMeta bool, current ArtideckFooterContent, reduced, allowAnimate bool) ArtideckFooterFadeFrame {
	if !s.initialized {
		s.initialized = true
		s.waitStart = now
		if loaded {
			s.done = true
			return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
		}
		s.wasUnloaded = true
		s.placeholder = current
		if !loadingMeta || reduced {
			s.placeholderShown = true
			return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
		}
		return ArtideckFooterFadeFrame{
			Content:         current,
			Opacity:         0,
			NeedsBuildFrame: allowAnimate,
		}
	}

	if !loaded {
		if !s.wasUnloaded {
			s.wasUnloaded = true
			s.done = false
			s.swapStart = time.Time{}
			s.waitStart = now
			s.placeholderShown = false
			s.fadeInOnly = false
		}
		s.placeholder = current
		if reduced {
			s.placeholderShown = true
			return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
		}
		if !loadingMeta {
			if s.placeholderShown {
				return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
			}
			// Loading settled without metadata: fade placeholder in cleanly.
			s.placeholderShown = true
			s.waitStart = now.Add(-ArtideckFooterGraceDuration)
		}
		elapsed := max(0, now.Sub(s.waitStart))
		if elapsed < ArtideckFooterGraceDuration {
			return ArtideckFooterFadeFrame{
				Content:         current,
				Opacity:         0,
				NeedsBuildFrame: allowAnimate,
			}
		}
		s.placeholderShown = true
		inElapsed := elapsed - ArtideckFooterGraceDuration
		if inElapsed < ArtideckFooterPlaceholderFadeIn {
			p := float32(inElapsed) / float32(ArtideckFooterPlaceholderFadeIn)
			return ArtideckFooterFadeFrame{
				Content:         current,
				Opacity:         n.EaseOut(p),
				NeedsBuildFrame: allowAnimate,
			}
		}
		return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
	}

	if s.done || !s.wasUnloaded || reduced {
		s.done = true
		return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
	}

	if s.swapStart.IsZero() {
		s.swapStart = now
		s.fadeInOnly = !s.placeholderShown
	}
	elapsed := max(0, now.Sub(s.swapStart))
	if s.fadeInOnly {
		if elapsed < ArtideckFooterFadeInDuration {
			p := float32(elapsed) / float32(ArtideckFooterFadeInDuration)
			return ArtideckFooterFadeFrame{
				Content:         current,
				Opacity:         n.EaseOut(p),
				NeedsBuildFrame: allowAnimate,
			}
		}
		s.done = true
		return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
	}

	if elapsed < ArtideckFooterFadeOutDuration {
		p := float32(elapsed) / float32(ArtideckFooterFadeOutDuration)
		return ArtideckFooterFadeFrame{
			Content:         s.placeholder,
			Opacity:         1 - n.EaseOut(p),
			NeedsBuildFrame: allowAnimate,
		}
	}
	inElapsed := elapsed - ArtideckFooterFadeOutDuration
	if inElapsed < ArtideckFooterFadeInDuration {
		p := float32(inElapsed) / float32(ArtideckFooterFadeInDuration)
		return ArtideckFooterFadeFrame{
			Content:         current,
			Opacity:         n.EaseOut(p),
			NeedsBuildFrame: allowAnimate,
		}
	}
	s.done = true
	return ArtideckFooterFadeFrame{Content: current, Opacity: 1}
}
