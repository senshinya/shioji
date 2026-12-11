package markdown

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/internal/l10n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"
)

// CodeBlockView is a code block as Options.CodeBlock and Options.Code
// make it.
type CodeBlockView struct {
	// Language is the language its fence names, as "go", and Info the
	// whole info string after the fence.
	Language, Info string
	// TabSize is the width of a tab, in columns: four when zero, as in
	// editors. A hook sets it before it makes the block, as for a
	// language whose code is indented by two:
	//
	//	CodeBlock: func(b *markdown.CodeBlockView) {
	//		if b.Language == "js" {
	//			b.TabSize = 2
	//		}
	//		markdown.DefaultCodeBlock(b)
	//	},
	TabSize float32

	st *viewState
	r  *blockRow
	cs *codeState
}

// Code returns the block's code, its lines ending with newlines: read in
// a binding, it follows the block as it is written.
func (b *CodeBlockView) Code() string { return b.cs.text.Get() }

// Open reports whether the block is still being written, its closing
// fence not come: heavy renderers, as of diagrams, wait for it to close.
// Read in a binding, it follows the block.
func (b *CodeBlockView) Open() bool { return b.cs.open.Get() }

// SourceLine returns the line of the view's source the block starts on,
// from 1: its opening fence, or indented code's first line. Line k of a
// fenced block's Code, from 1, is line SourceLine()+k of the source, and
// of indented code line SourceLine()+k-1: an app that makes the block a
// view of its own, as of the Markdown in it, maps that view's lines
// (Options.OnTask's) back to the source so.
func (b *CodeBlockView) SourceLine() int {
	return lineAt(b.st.doc.Source(), b.r.key.start)
}

// codeState is what a view keeps of a code block: the tokens of its lines
// and the spans of its chunks of lines, to highlight only what changed.
type codeState struct {
	lang   string
	tok    syntax.Tokenizer
	lines  []string
	ends   []uint64
	toks   [][]syntax.Token
	chunks []*codeChunk
	// list is the chunks shown, text the code and open whether it is
	// still being written; copied says the code was copied a moment ago.
	list   *ui.Signal[[]*codeChunk]
	text   *ui.Signal[string]
	open   *ui.Signal[bool]
	copied *ui.Signal[bool]
}

// codeChunk is chunkLines lines of a code block, laid out as one text, so
// that a block growing as it streams lays out only its last chunk anew.
type codeChunk struct {
	spans     *ui.Signal[[]ui.Span]
	baseSpans []ui.Span
	colors    []Color // base color of each span in baseSpans
	offsets   []int   // source byte offset of each span in baseSpans
	faded     []ui.Span
	isFaded   bool
	ok        bool
}

const chunkLines = 32

// syncCode makes the code block j's state follow it.
func (st *viewState) syncCode(r *blockRow, j int) {
	d := st.doc
	b := d.Block(j)
	cs := r.code
	lang := b.Language()
	if cs == nil || cs.lang != lang {
		if cs == nil {
			cs = &codeState{list: ui.NewSignalFunc[[]*codeChunk](nil, slices.Equal), text: ui.NewSignal(""),
				open: ui.NewSignal(false), copied: ui.NewSignal(false)}
			r.code = cs
		}
		cs.lang, cs.tok = lang, nil
		cs.lines, cs.ends, cs.toks = cs.lines[:0], cs.ends[:0], cs.toks[:0]
		for _, ch := range cs.chunks {
			ch.ok = false
		}
		if l := syntax.LanguageNamed(lang); l != nil && lang != "" {
			cs.tok = l.Tokenizer
		}
	}
	cs.text.Set(d.Lines(j))
	cs.open.Set(b.Open)
	st.highlight(cs, j)
}

// highlight tokenizes the lines of code block i that changed, and makes
// the spans of the chunks they are in anew.
func (st *viewState) highlight(cs *codeState, i int) {
	d := st.doc
	n := d.LineCount(i)
	// The first line that differs from those tokenized.
	k0 := 0
	for k0 < n && k0 < len(cs.lines) {
		line, _ := d.Line(i, k0)
		if line != cs.lines[k0] {
			break
		}
		k0++
	}
	chunks := max((n+chunkLines-1)/chunkLines, 1)
	if !(k0 == n && len(cs.lines) == n && len(cs.chunks) == chunks && !slices.ContainsFunc(cs.chunks, func(c *codeChunk) bool { return !c.ok })) {
		cs.lines, cs.ends, cs.toks = cs.lines[:k0], cs.ends[:k0], cs.toks[:k0]
		blockOpen := d.Block(i).Open
		fromCache := false
		if k0 == 0 && cs.tok != nil && !blockOpen && n > 0 {
			if cached, ok := lookupCachedCode(cs.lang, d.Lines(i)); ok && len(cached.lines) == n {
				cs.lines = append(cs.lines[:0], cached.lines...)
				cs.ends = append(cs.ends[:0], cached.ends...)
				cs.toks = append(cs.toks[:0], cached.toks...)
				k0 = n
				fromCache = true
			}
		}
		state := uint64(0)
		if k0 > 0 {
			state = cs.ends[k0-1]
		}
		for k := k0; k < n; k++ {
			line, _ := d.Line(i, k)
			var toks []syntax.Token
			if cs.tok != nil {
				toks, state = cs.tok.Tokenize(line, state, nil)
			}
			cs.lines = append(cs.lines, line)
			cs.ends = append(cs.ends, state)
			cs.toks = append(cs.toks, toks)
		}
		if !fromCache && !blockOpen && cs.tok != nil && n > 0 {
			storeCachedCode(cs.lang, d.Lines(i), codeCacheValue{
				lines: cs.lines,
				ends:  cs.ends,
				toks:  cs.toks,
			})
		}
		for len(cs.chunks) < chunks {
			cs.chunks = append(cs.chunks, &codeChunk{spans: ui.NewSignalFunc[[]ui.Span](nil, nil)})
		}
		cs.chunks = cs.chunks[:chunks]
		for k := k0 / chunkLines; k < chunks; k++ {
			cs.chunks[k].ok = false
		}
		cc := st.th.CodeColors
		for k, ch := range cs.chunks {
			if ch.ok {
				continue
			}
			first := k * chunkLines
			last := min(first+chunkLines, n)
			// A span is large (its Style): made at its size, not grown.
			capSpans := chunkSpans(cs, first, last)
			spans := make([]ui.Span, 0, capSpans)
			colors := make([]Color, 0, capSpans)
			offsets := make([]int, 0, capSpans)
			for l := first; l < last; l++ {
				_, offset := d.Line(i, l)
				line := cs.lines[l]
				// A partially consumed tab can contribute synthetic leading spaces.
				// They precede the first real source byte, rather than shifting it.
				rawLength := len(d.Source()) - offset
				if end := strings.IndexAny(d.Source()[offset:], "\r\n"); end >= 0 {
					rawLength = end
				}
				offset -= max(0, len(line)-rawLength)
				if l > first {
					spans = append(spans, ui.Span{Text: "\n"})
					colors = append(colors, Color{})
					offsets = append(offsets, offset)
				}
				start := 0
				for _, t := range cs.toks[l] {
					end := min(t.End, len(line))
					if end > start {
						col := cc.color(t.Kind)
						sp := ui.Span{Text: line[start:end], Style: style.TextColor(col)}
						if s := cc.Tokens[t.Kind]; s.Bold {
							sp.Style = style.Of(sp.Style, style.FontWeight(style.Semibold))
						} else if s.Italic {
							sp.Style = style.Of(sp.Style, style.Italic(true))
						}
						spans = append(spans, sp)
						colors = append(colors, col)
						offsets = append(offsets, offset+start)
					}
					start = max(start, end)
				}
				if start < len(line) {
					spans = append(spans, ui.Span{Text: line[start:], Style: style.TextColor(cc.Text)})
					colors = append(colors, cc.Text)
					offsets = append(offsets, offset+start)
				}
			}
			if len(spans) == 0 {
				spans = append(spans, ui.Span{Text: " "})
				colors = append(colors, Color{})
				offsets = append(offsets, d.Block(i).Start)
			}
			ch.baseSpans = spans
			ch.colors = colors
			ch.offsets = offsets
			ch.faded = nil
			ch.isFaded = true // force syncCodeFade to push updated spans
			ch.ok = true
		}
		if !slices.Equal(cs.list.Peek(), cs.chunks) {
			cs.list.Set(slices.Clone(cs.chunks))
		}
	}
	st.syncCodeFade(cs)
}

// syncCodeFade applies reveal opacity after highlighting, so animation never
// retokenizes code or changes cached syntax colors. Only the newly revealed
// suffix is split; settled chunks keep their original baseSpans.
func (st *viewState) syncCodeFade(cs *codeState) {
	for _, ch := range cs.chunks {
		if len(ch.baseSpans) == 0 {
			continue
		}
		if st.fade == nil || len(ch.offsets) == 0 {
			if ch.isFaded {
				ch.spans.Set(ch.baseSpans)
				ch.faded = nil
				ch.isFaded = false
			}
			continue
		}
		last := len(ch.baseSpans) - 1
		if st.fade(ch.offsets[last]+max(0, len(ch.baseSpans[last].Text)-1)) >= 1 {
			if ch.isFaded {
				ch.spans.Set(ch.baseSpans)
				ch.faded = nil
				ch.isFaded = false
			}
			continue
		}
		faded := make([]ui.Span, 0, len(ch.baseSpans)+8)
		for k, span := range ch.baseSpans {
			start, alpha := 0, st.fade(ch.offsets[k])
			baseCol := ch.colors[k]
			emit := func(end int) {
				piece := span
				piece.Text = span.Text[start:end]
				if alpha < 1 {
					col := baseCol
					if !col.IsSet() {
						col = st.th.CodeColors.Text
					}
					piece.Style = style.Of(piece.Style, style.TextColor(col.Alpha(max(alpha, .02))))
				}
				faded = append(faded, piece)
			}
			for at := range span.Text {
				if at == 0 {
					continue
				}
				if next := st.fade(ch.offsets[k] + at); next != alpha {
					emit(at)
					start, alpha = at, next
				}
			}
			emit(len(span.Text))
		}
		if !ch.isFaded || !slices.EqualFunc(faded, ch.faded, sameSpan) {
			ch.faded = faded
			ch.isFaded = true
			ch.spans.Set(faded)
		}
	}
}

// chunkSpans returns at most how many spans lines first to last of cs
// make: the newlines between them, a span a token and one for each
// line's rest.
func chunkSpans(cs *codeState, first, last int) int {
	n := 1
	for l := first; l < last; l++ {
		n += 2 + len(cs.toks[l])
	}
	return n
}

// codeBlock makes a code block, through the hooks of the options.
func (st *viewState) codeBlock(r *blockRow) {
	b := st.doc.Block(r.i)
	cb := &CodeBlockView{Language: b.Language(), Info: b.Info(), st: st, r: r, cs: r.code}
	if f := st.o.Code[cb.Language]; f != nil {
		f(cb)
		return
	}
	if st.o.CodeBlock != nil {
		st.o.CodeBlock(cb)
		return
	}
	DefaultCodeBlock(cb)
}

// DefaultCodeBlock makes a code block as views do without hooks: a box
// with the language and a copy button above the highlighted code.
func DefaultCodeBlock(b *CodeBlockView) ui.Element {
	th := &b.st.th
	box := ui.Column().Style(style.Background(th.CodeBlockBackground), style.BorderWidth(1), style.BorderColor(th.CodeBlockBorder),
		style.Radius(th.CodeBlockRadius), style.Overflow(style.Clip)).Role(ui.RoleGroup).Label(codeLabel(b.Language))
	return box.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Padding(th.em(0.35), th.em(0.4), 0, th.em(th.CodeBlockPadding))).Children(func() {
			ui.Text(b.Language).Style(style.FontSize(th.em(0.8)), style.TextColor(th.Muted)).Unselectable()
			ui.Spacer()
			b.CopyButton()
		})
		b.Body()
	})
}

func codeLabel(lang string) string {
	if lang == "" {
		return "Code"
	}
	return "Code, " + lang
}

var (
	copyIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M10.5 3.6V3.2A1.7 1.7 0 0 0 8.8 1.5H4.2A1.7 1.7 0 0 0 2.5 3.2v4.6a1.7 1.7 0 0 0 1.7 1.7h.4"/></svg>`))
	checkIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 8.5l3 3 6-7"/></svg>`))
)

// CopyButton makes an icon-only button copying the block's code, morphing
// into a checkmark for two seconds, and waits for a streaming block to close.
func (b *CodeBlockView) CopyButton() ui.Element {
	c := ui.Current()
	th := &b.st.th
	cs := b.cs
	tx := l10n.In(c.Locale())
	copyTip, copiedTip := tx.Copy(), tx.Copied()
	btn := ui.Row().Style(style.Width(28), style.Height(28), style.Align(style.Center), style.Justify(style.Center),
		style.Radius(6), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(th.Text.Alpha(0.08))),
		style.Disabled(style.Opacity(0.5), style.Background(style.Transparent))).
		Role(ui.RoleButton).Label(tx.CopyCode()).Tooltip(func() string {
		if cs.copied.Get() {
			return copiedTip
		}
		return copyTip
	}).Focusable().Disabled(cs.open)
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	btn.OnClick(func() {
		c.WriteClipboard(cs.text.Peek())
		cs.copied.Set(true)
		if cancel != nil {
			cancel()
		}
		cancel = c.After(2*time.Second, func() { cs.copied.Set(false) })
	})
	return btn.Children(func() {
		ui.Show(cs.copied, func() {
			ui.Icon(checkIcon).Style(style.Width(15), style.Height(15), style.TextColor(style.Palette.Success))
		}, func() {
			ui.Icon(copyIcon).Style(style.Width(15), style.Height(15), style.TextColor(th.Muted))
		})
	})
}

// tabSize is the width of the block's tabs, in columns.
func (b *CodeBlockView) tabSize() float32 {
	if b.TabSize > 0 {
		return b.TabSize
	}
	return 4
}

// Body makes the block's code, highlighted, scrolling sideways unless
// Options.WrapCode: text of the view's selection, which copies it as the
// block's lines.
func (b *CodeBlockView) Body() ui.Element {
	st := b.st
	th := &st.th
	pad := th.em(th.CodeBlockPadding)
	outer := style.Of(style.Font(th.CodeFont), style.FontSize(th.em(th.CodeSize)), style.LineHeight(th.CodeLineHeight), style.TabSize(b.tabSize()))
	if !st.o.WrapCode {
		outer = style.Of(outer, style.Overflow(style.ScrollX))
	}
	return ui.Column().Style(outer).Children(func() {
		col := style.Padding(th.em(0.25), pad, pad, pad)
		if !st.o.WrapCode {
			col = style.Of(col, style.NoShrink(true))
			col = style.Of(col, style.Align(style.Start))
		}
		ui.Column().Style(col).Children(func() {
			ui.For(b.cs.list, func(ch *codeChunk) *codeChunk { return ch }, func(ch *codeChunk) {
				st.note(ui.Spans(ch.spans).Style(style.NoWrap(!st.o.WrapCode)), b.r, ch, 0)
			})
		})
	})
}
