package mobile

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"unicode"
	"unicode/utf16"

	"github.com/egoist/mygo/internal/mobile/wire"
)

// The text of native UI on Android, which the host's Paint measures and
// draws (internal/text's engine): any goroutine but the UI thread. It goes
// straight to the host on the caller's thread: a screen of new text is
// hundreds of calls, which must not wait for the UI thread each.

func textCall(m message, reply interface{ Decode(*wire.Reader) }) bool {
	b := current.Load()
	if b == nil || b.t == nil {
		// No backend before App.Run, where an app's main registers its
		// fonts: the host's glue, which start found, answers already.
		h, ok := theHost.(hereCaller)
		if ok {
			callHost(h, m, reply)
		}
		return ok
	}
	if !callHere(b, m, reply) {
		b.t.call(m, reply)
	}
	return true
}

// hereCaller is a host's glue that calls the host on the caller's thread.
type hereCaller interface{ callHere(msg []byte) []byte }

// callHere calls the host on the caller's thread, where the host's glue can.
func callHere(b *Backend, m message, reply interface{ Decode(*wire.Reader) }) bool {
	h, ok := b.t.h.(hereCaller)
	if ok {
		callHost(h, m, reply)
	}
	return ok
}

func callHost(h hereCaller, m message, reply interface{ Decode(*wire.Reader) }) {
	var w wire.Writer
	m.Encode(&w)
	out := h.callHere(w.Buf)
	if reply != nil {
		reply.Decode(&wire.Reader{Buf: out})
	}
}

// The sound's output: blocking calls of the host on the audio's own thread,
// which must not wait for the UI thread, nor the UI thread for it.

// AudioOpen opens the output.
func AudioOpen(rate, aheadMS int) error {
	b := current.Load()
	if b == nil || b.t == nil {
		return errUnsupported
	}
	var r wire.AudioOpenReply
	if !callHere(b, &wire.AudioOpen{Rate: rate, Ahead: aheadMS}, &r) {
		return errUnsupported
	}
	return errorOf(r.Error)
}

// AudioWrite plays samples after those written.
func AudioWrite(samples []byte) error {
	b := current.Load()
	if b == nil || b.t == nil {
		return errUnsupported
	}
	var r wire.AudioWriteReply
	if !callHere(b, &wire.AudioWrite{Samples: samples}, &r) {
		return errUnsupported
	}
	return errorOf(r.Error)
}

// AudioClose closes the output.
func AudioClose() {
	if b := current.Load(); b != nil && b.t != nil {
		callHere(b, &wire.AudioClose{}, nil)
	}
}

// TextMetrics returns the metrics of a font.
func TextMetrics(family, features, lang string, size float64, weight int, italic bool) (r wire.TextMetricsReply, ok bool) {
	ok = textCall(&wire.TextMetrics{Family: family, Features: features, Lang: lang, Size: size, Weight: weight, Italic: italic}, &r)
	return r, ok
}

// A standalone Android Go process has no Activity or Paint bridge. Use
// the same half-em convention as text.stubEngine, with a full em for
// East Asian scripts. Keep UTF-16 indices consistent with Paint.
func headlessAdvances(text string, size float64) []float64 {
	adv := make([]float64, 0, len(text))
	for _, r := range text {
		var w float64
		switch {
		case unicode.IsMark(r) || !unicode.IsGraphic(r):
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul), r >= 0x1f000:
			w = size
		default:
			w = size / 2
		}
		adv = append(adv, w)
		if utf16.RuneLen(r) == 2 {
			adv = append(adv, 0)
		}
	}
	return adv
}

// MeasureText returns how wide each text is in a font.
func MeasureText(family, features, lang string, size float64, weight int, italic, noKern bool, texts []string) []float64 {
	var r wire.MeasureTextReply
	if !textCall(&wire.MeasureText{Family: family, Features: features, Lang: lang, Size: size, Weight: weight, Italic: italic, NoKern: noKern, Texts: texts}, &r) {
		r.Widths = make([]float64, len(texts))
		for i, text := range texts {
			for _, w := range headlessAdvances(text, size) {
				r.Widths[i] += w
			}
		}
	}
	return r.Widths
}

// TextAdvances returns the advance of each UTF-16 unit of text laid out
// as a whole.
func TextAdvances(family, features, lang string, size float64, weight int, italic, noKern bool, text string, rtl bool) []float64 {
	var r wire.TextAdvancesReply
	if !textCall(&wire.TextAdvances{Family: family, Features: features, Lang: lang, Size: size, Weight: weight, Italic: italic, NoKern: noKern, Text: text, RTL: rtl}, &r) {
		return headlessAdvances(text, size)
	}
	return r.Advances
}

// MeasureTextRun returns how wide text's UTF-16 units [start, end) are,
// laid out within the whole of text, right to left if rtl.
func MeasureTextRun(family, features, lang string, size float64, weight int, italic, noKern bool, text string, start, end int, rtl bool) float64 {
	var r wire.MeasureTextRunReply
	if !textCall(&wire.MeasureTextRun{Family: family, Features: features, Lang: lang, Size: size, Weight: weight, Italic: italic, NoKern: noKern, Text: text, Start: start, End: end, RTL: rtl}, &r) {
		adv := headlessAdvances(text, size)
		if start >= 0 && start <= end && end <= len(adv) {
			for _, w := range adv[start:end] {
				r.Width += w
			}
		}
	}
	return r.Width
}

// DrawText draws text in white, as DrawText's reply tells: all of it, or,
// when end > 0, its UTF-16 units [start, end) laid out within the whole,
// right to left if rtl.
func DrawText(family, features, lang string, size float64, weight int, italic bool, text string, scale, dx float64, start, end int, rtl bool) wire.DrawTextReply {
	var r wire.DrawTextReply
	textCall(&wire.DrawText{Family: family, Features: features, Lang: lang, Size: size, Weight: weight, Italic: italic, Text: text, Scale: scale, DX: dx, Start: start, End: end, RTL: rtl}, &r)
	return r
}

// earlyFonts are the fonts registered before the glue started Go with its
// host, as an app's init functions register them: start hands them to the
// host before the app's main runs.
var earlyFonts struct {
	sync.Mutex
	fonts []wire.RegisterFont
}

// RegisterFont adds a font file under family, or its own, and returns the
// family.
func RegisterFont(data []byte, family string) (string, error) {
	earlyFonts.Lock()
	if theHost == nil {
		defer earlyFonts.Unlock()
		// The host names a font that has no family, which it can't before
		// it is there.
		if family == "" {
			return "", errors.New("mygo: a font registered before main needs a family on " + runtime.GOOS)
		}
		earlyFonts.fonts = append(earlyFonts.fonts, wire.RegisterFont{Data: data, Family: family})
		return family, nil
	}
	earlyFonts.Unlock()
	var r wire.RegisterFontReply
	if !textCall(&wire.RegisterFont{Data: data, Family: family}, &r) {
		return "", errUnsupported
	}
	return r.Family, errorOf(r.Error)
}

// registerEarlyFonts hands the host the fonts registered before it was
// there. The app had no error from RegisterFont for them, so one the host
// gives goes to the system's log.
func registerEarlyFonts(h hereCaller) {
	earlyFonts.Lock()
	defer earlyFonts.Unlock()
	for _, f := range earlyFonts.fonts {
		var r wire.RegisterFontReply
		callHost(h, &f, &r)
		if err := errorOf(r.Error); err != nil {
			fmt.Fprintf(os.Stderr, "%v (font %q)\n", err, f.Family)
		}
	}
	earlyFonts.fonts = nil
}
