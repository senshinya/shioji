//go:build ios || android

package main

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

const commandOutputHeight float32 = 160
const structuredCodeHeight float32 = 180

type outputTextAppend struct {
	start, end int
	at         time.Time
}

type mobileCommandOutput struct {
	codeViewport
	mobileOutputText
	open       bool
	live       bool
	tail       bool
	following  bool
	lastScroll float32
}

type mobileOutputText struct {
	text    string
	appends []outputTextAppend
}

func commandTool(item domain.Item) bool {
	return item.Kind == "tool" && (item.Presentation == "command" || item.Presentation == "")
}

func (s *mobileCommandOutput) render(item domain.Item, open bool, mark *markdown.RangeDecoration, name, font string) {
	c := ui.Current()
	display := conversationui.CommandOutputText(item)
	live := !item.Final && (item.Status == "running" || item.Status == "starting")
	previouslyLive, previouslyOpen := s.live, s.open
	s.live, s.open = live, open && display != ""
	if !open {
		s.tail, s.appends = false, nil
		return
	}
	if !s.open {
		s.tail, s.appends = false, nil
		// Retain the last painted output if display empties while the disclosure
		// panel is still collapsing, so it never folds an empty box.
		if s.text == "" {
			return
		}
		codeViewportSurface("命令输出："+name, s.text, commandOutputHeight, nil, nil, &s.codeViewport,
			mobilePalette.panel, mobilePalette.secondary, font, mobileToolTextSize)
		return
	}
	scroll := s.scrollState()
	follow := live || previouslyLive
	if !previouslyOpen {
		s.appends = nil
		s.following = true
		if follow && mark == nil {
			// Seed the first layout even before it has a measured MaxY.
			scroll.ScrollTo(0, math.MaxFloat32)
		}
	} else {
		if !scroll.Scrolling() && scroll.Y() != s.lastScroll {
			s.following = scroll.MaxY()-scroll.Y() <= 24
		}
		if display != s.text {
			s.tail = follow && s.following && mark == nil
		}
	}
	s.update(display, previouslyOpen && follow)
	if mark != nil {
		s.tail = false
	}

	p := palette()
	spansSig := s.spansSignal(display, p.secondary)
	view := codeViewportSurfaceSignal("命令输出："+name, display, commandOutputHeight, spansSig, mark, &s.codeViewport,
		mobilePalette.panel, mobilePalette.secondary, font, mobileToolTextSize)
	copyLabel, copyFeedback := "复制输出", "已复制命令输出"
	if item.Name == "Bash" && strings.TrimSpace(display) == conversationui.ToolCommand(item) {
		copyLabel, copyFeedback = "复制命令", "已复制命令"
	}
	view.ContextMenu(func(menu *ui.Menu) {
		menu.Item(copyLabel).OnClick(func() {
			copyTextWithFeedback("cmd-output-copied", display, copyFeedback)
		})
	})
	view.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		s.lastScroll = scroll.Y()
		if !s.tail || bounds.H <= 0 {
			return
		}
		s.tail = false
		if scroll.MaxY() > scroll.Y()+.5 {
			scroll.ScrollTo(0, scroll.MaxY(), mobileOutputFollowMotion())
			painter.RepaintNext()
		}
	})
	_ = c
}

func (s *mobileOutputText) update(text string, animate bool) {
	c := ui.Current()
	if text == s.text {
		return
	}
	if animate && !ui.Untrack(c.Preferences).ReduceMotion && strings.HasPrefix(text, s.text) {
		s.appends = append(s.appends, outputTextAppend{len(s.text), len(text), c.Now()})
	} else {
		s.appends = nil
	}
	s.text = text
}

func (s *mobileOutputText) buildSpans(now time.Time, text string, color style.Color) []ui.Span {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion || len(s.appends) == 0 {
		s.appends = nil
		return nil
	}
	var spans []ui.Span
	from := 0
	active := s.appends[:0]
	for _, appendage := range s.appends {
		progress := float32(now.Sub(appendage.at)) / float32(mobilePanelDuration)
		if progress >= 1 {
			continue
		}
		if from < appendage.start && appendage.start <= len(text) {
			spans = append(spans, ui.Span{Text: text[from:appendage.start]})
		}
		active = append(active, appendage)
		end := min(appendage.end, len(text))
		if appendage.start < end {
			spans = append(spans, ui.Span{Text: text[appendage.start:end], Style: style.TextColor(color.Alpha(ui.EaseOut(max(0, progress))))})
		}
		from = end
	}
	s.appends = active
	if len(active) == 0 {
		return nil
	}
	if from < len(text) {
		spans = append(spans, ui.Span{Text: text[from:]})
	}
	return spans
}

func (s *mobileOutputText) spans(text string, color style.Color) []ui.Span {
	return s.buildSpans(ui.Current().Now(), text, color)
}

func (s *mobileOutputText) spansSignal(text string, color style.Color) *ui.Signal[[]ui.Span] {
	c := ui.Current()
	resolve := func(now time.Time) []ui.Span {
		rich := s.buildSpans(now, text, color)
		if len(rich) == 0 {
			return []ui.Span{{Text: text}}
		}
		return rich
	}
	sig := ui.NewSignalFunc(resolve(c.Now()), nil)
	if len(s.appends) > 0 {
		ui.OnFrame(func(f ui.Frame) bool {
			sig.Set(resolve(f.Now))
			return len(s.appends) > 0
		})
	}
	return sig
}

type codeViewport struct {
	scroll               *ui.ScrollState
	view                 ui.Element
	matchStart, matchEnd int
	matchPositioned      bool
}

func (s *codeViewport) scrollState() *ui.ScrollState {
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	}
	return s.scroll
}

func (a *mobileApp) codeViewportView(title, text string, height float32, spans []ui.Span, mark *markdown.RangeDecoration, state *codeViewport) ui.Element {
	return codeViewportSurface(title, text, height, spans, mark, state, mobilePalette.panel, mobilePalette.ink, a.codeFont(), mobileToolTextSize)
}

func codeViewportSurface(title, text string, height float32, spans []ui.Span, mark *markdown.RangeDecoration,
	state *codeViewport, surface, ink style.Color, font string, fontSize float32) ui.Element {
	rich := spans
	if len(rich) == 0 {
		rich = []ui.Span{{Text: text}}
	}
	return codeViewportSurfaceSignal(title, text, height, ui.NewSignalFunc(rich, nil), mark, state, surface, ink, font, fontSize)
}

func codeViewportSurfaceSignal(title, text string, height float32, spans *ui.Signal[[]ui.Span], mark *markdown.RangeDecoration,
	state *codeViewport, surface, ink style.Color, font string, fontSize float32) ui.Element {
	c := ui.Current()
	view := ui.ScrollView().Style(style.Width(style.Fill), style.Radius(6), style.Background(surface))
	if height > 0 {
		view.Style(style.MaxHeight(height))
	} else {
		view.Style(style.Grow(1), style.Basis(0), style.MinHeight(mobileTapSize()))
	}
	if state != nil {
		state.view = view
		view.TrackScroll(state.scrollState())
		mark = state.viewportMark(mark)
	}
	if title != "" {
		view.Label(title)
	}
	return view.Children(func() {
		scale := ui.Untrack(c.Preferences).TextScale
		code := ui.Spans(spans).Label(text).Style(
			style.Wrap(true),
			style.Font(font),
			style.FontSize(fontSize*scale),
			style.FixedLineHeight(18*scale),
			style.TextColor(ink),
			style.Width(style.Fill),
			style.Padding(8, 10),
		).Selectable()
		decorateTranscriptText(code, text, mark, nil)
	})
}

// Let a text match reveal itself inside the code viewport before the
// transcript attempts to position the now-visible match in the outer list.
func (s *codeViewport) viewportMark(mark *markdown.RangeDecoration) *markdown.RangeDecoration {
	if mark == nil {
		s.matchPositioned = false
		return nil
	}
	if s.matchStart != mark.Start || s.matchEnd != mark.End {
		s.matchStart, s.matchEnd, s.matchPositioned = mark.Start, mark.End, false
	}
	scroll := s.scrollState()
	return &markdown.RangeDecoration{Start: mark.Start, End: mark.End, Draw: func(p *ui.Painter, box ui.Rect) {
		if !s.view.Valid() {
			return
		}
		bounds := s.view.LayoutBounds()
		if bounds.H <= 0 {
			return
		}
		if !s.matchPositioned {
			s.matchPositioned = true
			if box.Y < bounds.Y+4 || box.Y+box.H > bounds.Y+bounds.H-4 {
				offset := scroll.Y() + box.Y - bounds.Y - bounds.H/3
				scroll.ScrollTo(0, offset, ui.Animation{})
				p.RepaintNext()
				return
			}
		}
		if !scroll.Scrolling() && box.Y+box.H > bounds.Y && box.Y < bounds.Y+bounds.H {
			mark.Draw(p, box)
		}
	}}
}
