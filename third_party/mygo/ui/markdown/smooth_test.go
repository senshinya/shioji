package markdown

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSmoothPairedDeltasKeepMoving(t *testing.T) {
	now := time.Unix(100, 0)
	rs := revealState{last: now}
	r := &Reveal{Smooth: true, Unit: ByCharacter}
	src := ""
	last := now
	var gap time.Duration
	for i := 0; i < 20; i++ {
		src += "甲乙丙"
		rs.step(now, src, true, r, false)
		if i >= 5 {
			src += "abc"
			rs.step(now.Add(500*time.Microsecond), src, true, r, false)
		}
		for range 6 {
			now = now.Add(16 * time.Millisecond)
			before := rs.shown
			shown, _ := rs.step(now, src, true, r, false)
			if shown < before || !utf8.ValidString(src[:shown]) {
				t.Fatal("invalid visible prefix")
			}
			if shown > before {
				last = now
			}
			gap = max(gap, now.Sub(last))
		}
	}
	t.Logf("max pause %v, pending %d of %d", gap, rs.cadence.pending, utf8.RuneCountInString(src))
	if gap > 128*time.Millisecond || rs.cadence.pending > 16 {
		t.Fatal("stalled on closely spaced packets")
	}
}

func TestSmoothTailDeliveredWithCompletion(t *testing.T) {
	now := time.Unix(100, 0)
	rs := revealState{}
	r := &Reveal{Smooth: true, Unit: ByCharacter, InitialShown: len("前文")}
	rs.step(now, "前文", true, r, false)
	src := "前文" + strings.Repeat("新内容", 40)
	shown, more := rs.step(now.Add(16*time.Millisecond), src, false, r, false)
	if !more || shown < len("前文") || shown == len(src) {
		t.Fatalf("jumped to %d of %d bytes", shown, len(src))
	}
	for i := 2; i <= 36; i++ {
		shown, more = rs.step(now.Add(time.Duration(i)*16*time.Millisecond), src, false, r, false)
	}
	if more || shown != len(src) {
		t.Fatal("tail did not finish")
	}
}
