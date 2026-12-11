package conversationui

import (
	"testing"
	"time"
)

func TestArtideckSpoilerLifecycleLoadingToUnspoilerToRevealed(t *testing.T) {
	var st ArtideckSpoilerState
	t0 := time.Unix(1000, 0)

	// 1. Starts loading without image -> active animated Telegram spoiler cover.
	f0 := st.Sample(t0, "slot:board-1", false, true, true, false, true)
	if f0.Phase != ArtideckSpoilerLoading || !f0.ShowCover || f0.ShowBaseImage || !f0.NeedsPaintFrame || f0.NeedsBuildFrame {
		t.Fatalf("unexpected loading frame: %+v", f0)
	}
	if f0.IconOpacity != 0 || f0.HasHoleMask {
		t.Fatalf("expected hidden icon and no hole mask during loading, got icon=%.2f mask=%v", f0.IconOpacity, f0.HasHoleMask)
	}

	// 2. Image arrives -> enters Telegram unspoiler: base image sits underneath,
	//    initial ~85ms is the radial repulsion burst before the circular hole opens.
	tReveal := t0.Add(400 * time.Millisecond)
	_ = st.Sample(tReveal, "slot:board-1", true, false, true, false, true)
	fBurst := st.Sample(tReveal.Add(40*time.Millisecond), "slot:board-1", true, false, true, false, true)
	if fBurst.Phase != ArtideckSpoilerUnspoiling || !fBurst.ShowBaseImage || !fBurst.ShowCover || !fBurst.NeedsBuildFrame {
		t.Fatalf("expected unspoiling burst frame, got %+v", fBurst)
	}
	if fBurst.BlurredBlur <= 0 || fBurst.BlurredScale <= 1 {
		t.Fatalf("expected blurred cover layer during unspoiler, got blur=%.2f scale=%.3f", fBurst.BlurredBlur, fBurst.BlurredScale)
	}

	// 3. Mid-reveal (~260ms): inverted circular hole mask is actively wiping the cover outward.
	fMid := st.Sample(tReveal.Add(260*time.Millisecond), "slot:board-1", true, false, true, false, true)
	if fMid.Phase != ArtideckSpoilerUnspoiling || !fMid.HasHoleMask || len(fMid.HoleMask.Stops) < 3 || !fMid.NeedsBuildFrame {
		t.Fatalf("expected active radial hole mask mid-reveal, got %+v", fMid)
	}

	// 4. After ArtideckUnspoilerDuration: fully revealed, cover unmounted, sim freed, zero frame requests.
	fDone := st.Sample(tReveal.Add(ArtideckUnspoilerDuration+10*time.Millisecond), "slot:board-1", true, false, true, false, true)
	if fDone.Phase != ArtideckSpoilerRevealed || !fDone.ShowBaseImage || fDone.ShowCover || fDone.HasHoleMask || fDone.NeedsBuildFrame || fDone.NeedsPaintFrame {
		t.Fatalf("expected quiet revealed frame after unspoiler completion, got %+v", fDone)
	}
	if st.sim != nil {
		t.Fatal("expected particle simulation buffer to be freed once revealed")
	}
}

func TestArtideckSpoilerAlreadyCachedOnFrameOneSkipsAnimation(t *testing.T) {
	var st ArtideckSpoilerState
	t0 := time.Unix(2000, 0)

	f := st.Sample(t0, "slot:cached", true, false, false, false, true)
	if f.Phase != ArtideckSpoilerRevealed || !f.ShowBaseImage || f.ShowCover || f.HasHoleMask || f.NeedsBuildFrame || f.NeedsPaintFrame {
		t.Fatalf("cached image on frame 1 should render immediately without spoiler/unspoiler, got %+v", f)
	}
}

func TestArtideckSpoilerSettlesCleanlyWhenNoPreviewExists(t *testing.T) {
	var st ArtideckSpoilerState
	t0 := time.Unix(3000, 0)

	_ = st.Sample(t0, "slot:empty", false, true, false, false, true)

	// Worker confirms no preview exists (loading becomes false).
	tSettle := t0.Add(200 * time.Millisecond)
	_ = st.Sample(tSettle, "slot:empty", false, false, false, false, true)
	fMid := st.Sample(tSettle.Add(100*time.Millisecond), "slot:empty", false, false, false, false, true)
	if fMid.Phase != ArtideckSpoilerSettlingEmpty || !fMid.NeedsBuildFrame || fMid.IconOpacity <= 0 || fMid.IconOpacity >= 1 || fMid.CoverOpacity <= 0 || fMid.CoverOpacity >= 1 {
		t.Fatalf("expected smooth empty settle transition, got %+v", fMid)
	}

	fDone := st.Sample(tSettle.Add(ArtideckSpoilerSettleDuration+20*time.Millisecond), "slot:empty", false, false, false, false, true)
	if fDone.Phase != ArtideckSpoilerSettledEmpty || fDone.ShowCover || fDone.NeedsBuildFrame || fDone.NeedsPaintFrame || fDone.IconOpacity != 1 {
		t.Fatalf("expected settled static icon with zero animation frames, got %+v", fDone)
	}
	if st.sim != nil {
		t.Fatal("expected particle simulation buffer to be freed once settled empty")
	}
}

func TestArtideckSpoilerReduceMotionAndThemeReload(t *testing.T) {
	var st ArtideckSpoilerState
	t0 := time.Unix(4000, 0)

	// ReduceMotion still renders static spoiler cover while loading, with zero animation ticks.
	fLoad := st.Sample(t0, "slot:rm", false, true, true, true, true)
	if fLoad.Phase != ArtideckSpoilerLoading || !fLoad.ShowCover || fLoad.NeedsPaintFrame || fLoad.NeedsBuildFrame {
		t.Fatalf("expected static spoiler under ReduceMotion, got %+v", fLoad)
	}
	fImg := st.Sample(t0.Add(100*time.Millisecond), "slot:rm", true, false, true, true, true)
	if fImg.Phase != ArtideckSpoilerRevealed || !fImg.ShowBaseImage || fImg.ShowCover || fImg.NeedsBuildFrame {
		t.Fatalf("expected instant reveal under ReduceMotion, got %+v", fImg)
	}

	// Normal motion: theme switch clears image while loading new theme variant -> re-enters spoiler and unspoils cleanly.
	var stTheme ArtideckSpoilerState
	_ = stTheme.Sample(t0, "slot:theme", true, false, false, false, true)
	fReload := stTheme.Sample(t0.Add(50*time.Millisecond), "slot:theme", false, true, true, false, true)
	if fReload.Phase != ArtideckSpoilerLoading || !fReload.ShowCover || !fReload.NeedsPaintFrame {
		t.Fatalf("expected reload on theme switch to re-enter spoiler, got %+v", fReload)
	}
	fUnspoil := stTheme.Sample(t0.Add(150*time.Millisecond), "slot:theme", true, false, true, false, true)
	if fUnspoil.Phase != ArtideckSpoilerUnspoiling || !fUnspoil.ShowCover || !fUnspoil.ShowBaseImage || !fUnspoil.NeedsBuildFrame {
		t.Fatalf("expected theme reload completion to trigger unspoiler, got %+v", fUnspoil)
	}

	// Backgrounded (allowAnimate=false) must never schedule build or paint frames.
	var stBg ArtideckSpoilerState
	fBg := stBg.Sample(t0, "slot:bg", false, true, true, false, false)
	if fBg.NeedsPaintFrame || fBg.NeedsBuildFrame {
		t.Fatalf("backgrounded client must not request frames: %+v", fBg)
	}
}

func TestArtideckFooterFadeSequentialFadeOutAndFadeIn(t *testing.T) {
	placeholder := ArtideckFooterContent{Title: "画板", Subtitle: "画板"}
	hydrated := ArtideckFooterContent{Title: "交互方案对比画板", Subtitle: "画板 · 8 项", CheckLabel: "CLEAN", Badge: "2 待选"}
	t0 := time.Unix(5000, 0)

	// 1. Fast path: metadata arrives within the grace window -> placeholder is never shown,
	//    real content fades directly in (0 -> 1).
	var fast ArtideckFooterFadeState
	fg0 := fast.Sample(t0, false, true, placeholder, false, true)
	if fg0.Opacity != 0 || !fg0.NeedsBuildFrame {
		t.Fatalf("expected blank grace frame while fast metadata loads, got %+v", fg0)
	}
	tFast := t0.Add(20 * time.Millisecond)
	_ = fast.Sample(tFast, true, false, hydrated, false, true)
	ffMid := fast.Sample(tFast.Add(80*time.Millisecond), true, false, hydrated, false, true)
	if ffMid.Content != hydrated || ffMid.Opacity <= 0 || ffMid.Opacity >= 1 || !ffMid.NeedsBuildFrame {
		t.Fatalf("expected direct fade-in of hydrated content on fast path, got %+v", ffMid)
	}
	ffDone := fast.Sample(tFast.Add(ArtideckFooterFadeInDuration+10*time.Millisecond), true, false, hydrated, false, true)
	if ffDone.Content != hydrated || ffDone.Opacity != 1 || ffDone.NeedsBuildFrame {
		t.Fatalf("expected settled hydrated footer on fast path, got %+v", ffDone)
	}

	// 2. Slow path: past the grace window -> placeholder fades in calmly, then real metadata
	//    triggers sequential fade-out -> swap -> fade-in (渐隐渐现).
	var st ArtideckFooterFadeState
	_ = st.Sample(t0, false, true, placeholder, false, true)
	fPh := st.Sample(t0.Add(ArtideckFooterGraceDuration+ArtideckFooterPlaceholderFadeIn+10*time.Millisecond), false, true, placeholder, false, true)
	if fPh.Content != placeholder || fPh.Opacity != 1 || fPh.NeedsBuildFrame {
		t.Fatalf("expected settled placeholder past grace window, got %+v", fPh)
	}

	tSwap := t0.Add(350 * time.Millisecond)
	_ = st.Sample(tSwap, true, false, hydrated, false, true)
	fOut := st.Sample(tSwap.Add(55*time.Millisecond), true, false, hydrated, false, true)
	if fOut.Content != placeholder || fOut.Opacity <= 0 || fOut.Opacity >= 1 || !fOut.NeedsBuildFrame {
		t.Fatalf("expected placeholder fade-out mid-phase, got %+v", fOut)
	}
	fIn := st.Sample(tSwap.Add(ArtideckFooterFadeOutDuration+80*time.Millisecond), true, false, hydrated, false, true)
	if fIn.Content != hydrated || fIn.Opacity <= 0 || fIn.Opacity >= 1 || !fIn.NeedsBuildFrame {
		t.Fatalf("expected hydrated fade-in mid-phase, got %+v", fIn)
	}
	fDone := st.Sample(tSwap.Add(ArtideckFooterFadeTotal+10*time.Millisecond), true, false, hydrated, false, true)
	if fDone.Content != hydrated || fDone.Opacity != 1 || fDone.NeedsBuildFrame {
		t.Fatalf("expected settled hydrated footer, got %+v", fDone)
	}

	// 3. Already loaded on frame 1 (e.g. prefetched before card appeared) -> immediate, zero animation.
	var cached ArtideckFooterFadeState
	fc := cached.Sample(t0, true, false, hydrated, false, true)
	if fc.Content != hydrated || fc.Opacity != 1 || fc.NeedsBuildFrame {
		t.Fatalf("already-loaded footer should skip fade, got %+v", fc)
	}

	// 4. Offline / not loading -> placeholder shows immediately with zero animation.
	var offline ArtideckFooterFadeState
	fo := offline.Sample(t0, false, false, placeholder, false, true)
	if fo.Content != placeholder || fo.Opacity != 1 || fo.NeedsBuildFrame {
		t.Fatalf("offline footer should render immediately without grace delay, got %+v", fo)
	}

	// 5. ReduceMotion -> immediate swap, no animation.
	var rm ArtideckFooterFadeState
	_ = rm.Sample(t0, false, true, placeholder, true, true)
	fr := rm.Sample(tSwap, true, false, hydrated, true, true)
	if fr.Content != hydrated || fr.Opacity != 1 || fr.NeedsBuildFrame {
		t.Fatalf("ReduceMotion footer should swap immediately, got %+v", fr)
	}
}
