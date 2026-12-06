// Package terminalvt provides a self-contained, zero-dependency pure-Go
// VT100/xterm-256color/truecolor terminal emulator for platforms where
// libghostty-vt is not bundled (such as iOS).
package terminalvt

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultMaxScrollback = 2000
	maxCSIParams         = 16
	maxOSCLength         = 4096
)

type ColorKind uint8

const (
	ColorDefault ColorKind = iota
	ColorIndexed
	ColorRGB
)

type Color struct {
	Kind    ColorKind
	Index   uint8
	R, G, B uint8
}

type Style struct {
	FG        Color
	BG        Color
	Bold      bool
	Dim       bool
	Italic    bool
	Underline bool
	Inverse   bool
	Strike    bool
}

type Cell struct {
	Rune  rune
	Width uint8 // 1 normal, 2 wide lead cell, 0 wide continuation
	Style Style
}

type Span struct {
	Text  string
	Style Style
	Cols  int
}

type RowSnapshot struct {
	Spans []Span
	Cells []Cell
}

type Snapshot struct {
	Cols           int
	Rows           int
	VisibleRows    []RowSnapshot
	CursorRow      int
	CursorCol      int
	CursorVisible  bool
	Title          string
	ScrollbackLen  int
	AltScreen      bool
	AppCursor      bool
	BracketedPaste bool
	Version        uint64
}

type parseState uint8

const (
	stateGround parseState = iota
	stateEscape
	stateEscapeCharset
	stateCSI
	stateOSC
	stateOSCEsc
)

type savedCursor struct {
	row, col int
	style    Style
	wrapNext bool
}

type Screen struct {
	mu sync.Mutex

	cols, rows    int
	maxScrollback int

	grid       [][]Cell
	scrollback [][]Cell
	row, col   int
	wrapNext   bool
	style      Style
	scrollTop  int
	scrollBot  int

	altActive bool
	savedGrid [][]Cell
	savedRow  int
	savedCol  int
	savedWrap bool
	savedTop  int
	savedBot  int

	decSaved    savedCursor
	altDecSaved savedCursor

	cursorVisible  bool
	appCursor      bool
	bracketedPaste bool
	title          string
	version        uint64

	state       parseState
	csiPrivate  byte
	csiParams   []int
	csiCur      int
	csiHasParam bool
	oscBuf      []byte
	utf8Buf     [4]byte
	utf8Len     int

	OnReply func([]byte)
	OnTitle func(string)
}

func New(cols, rows int) *Screen {
	cols = clampInt(cols, 1, 500)
	rows = clampInt(rows, 1, 200)
	s := &Screen{
		cols:          cols,
		rows:          rows,
		maxScrollback: DefaultMaxScrollback,
		scrollTop:     0,
		scrollBot:     rows - 1,
		cursorVisible: true,
		grid:          makeGrid(rows, cols),
	}
	return s
}

func makeRow(cols int) []Cell {
	row := make([]Cell, cols)
	for i := range row {
		row[i] = Cell{Rune: ' ', Width: 1}
	}
	return row
}

func makeGrid(rows, cols int) [][]Cell {
	g := make([][]Cell, rows)
	for i := range g {
		g[i] = makeRow(cols)
	}
	return g
}

func cloneRow(r []Cell) []Cell {
	out := make([]Cell, len(r))
	copy(out, r)
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (s *Screen) Resize(cols, rows int) {
	cols = clampInt(cols, 1, 500)
	rows = clampInt(rows, 1, 200)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cols == cols && s.rows == rows {
		return
	}
	s.grid = resizeGrid(s.grid, rows, cols)
	if s.savedGrid != nil {
		s.savedGrid = resizeGrid(s.savedGrid, rows, cols)
	}
	s.cols, s.rows = cols, rows
	s.scrollTop = 0
	s.scrollBot = rows - 1
	s.row = clampInt(s.row, 0, rows-1)
	s.col = clampInt(s.col, 0, cols-1)
	s.wrapNext = false
	s.version++
}

func resizeGrid(old [][]Cell, rows, cols int) [][]Cell {
	next := makeGrid(rows, cols)
	copyRows := min(len(old), rows)
	for r := range copyRows {
		copyCols := min(len(old[r]), cols)
		copy(next[r][:copyCols], old[r][:copyCols])
		// Avoid leaving a dangling lead half of a wide rune at the right border.
		if copyCols > 0 && next[r][copyCols-1].Width == 2 && copyCols == cols {
			next[r][copyCols-1] = Cell{Rune: ' ', Width: 1, Style: next[r][copyCols-1].Style}
		}
	}
	return next
}

func (s *Screen) ClearScrollbackAndScreen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scrollback = nil
	s.grid = makeGrid(s.rows, s.cols)
	s.row, s.col = 0, 0
	s.wrapNext = false
	s.version++
}

func (s *Screen) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var replies [][]byte
	var titleUpdates []string

	s.mu.Lock()
	for _, b := range p {
		s.feedByte(b, &replies, &titleUpdates)
	}
	s.version++
	onReply := s.OnReply
	onTitle := s.OnTitle
	s.mu.Unlock()

	if onReply != nil {
		for _, rep := range replies {
			onReply(rep)
		}
	}
	if onTitle != nil {
		for _, t := range titleUpdates {
			onTitle(t)
		}
	}
	return len(p), nil
}

func (s *Screen) feedByte(b byte, replies *[][]byte, titles *[]string) {
	switch s.state {
	case stateEscape:
		s.handleEscape(b)
		return
	case stateEscapeCharset:
		s.state = stateGround
		return
	case stateCSI:
		s.handleCSI(b, replies)
		return
	case stateOSC:
		if b == 0x07 { // BEL terminates OSC
			s.finishOSC(titles)
			s.state = stateGround
			return
		}
		if b == 0x1b {
			s.state = stateOSCEsc
			return
		}
		if len(s.oscBuf) < maxOSCLength {
			s.oscBuf = append(s.oscBuf, b)
		}
		return
	case stateOSCEsc:
		if b == '\\' {
			s.finishOSC(titles)
			s.state = stateGround
			return
		}
		s.state = stateGround
		s.handleEscape(b)
		return
	}

	// Ground state: control characters first (always flush partial UTF-8).
	if b < 0x20 || b == 0x7f {
		s.utf8Len = 0
		s.handleControl(b)
		return
	}
	if b < 0x80 {
		s.utf8Len = 0
		s.putRune(rune(b))
		return
	}

	// Multi-byte UTF-8 streaming decode.
	if s.utf8Len == 0 {
		if b&0xC0 == 0x80 {
			// Unexpected continuation byte.
			return
		}
		s.utf8Buf[0] = b
		s.utf8Len = 1
		return
	}
	if s.utf8Len < len(s.utf8Buf) {
		s.utf8Buf[s.utf8Len] = b
		s.utf8Len++
	}
	if utf8.FullRune(s.utf8Buf[:s.utf8Len]) {
		r, _ := utf8.DecodeRune(s.utf8Buf[:s.utf8Len])
		s.utf8Len = 0
		if r != utf8.RuneError {
			s.putRune(r)
		}
	} else if s.utf8Len == len(s.utf8Buf) {
		s.utf8Len = 0
	}
}

func (s *Screen) handleControl(b byte) {
	switch b {
	case 0x1b: // ESC
		s.state = stateEscape
	case '\r':
		s.col = 0
		s.wrapNext = false
	case '\n', '\v', '\f':
		s.lineFeed()
	case '\b':
		if s.wrapNext {
			s.wrapNext = false
		} else if s.col > 0 {
			s.col--
		}
	case '\t':
		next := ((s.col / 8) + 1) * 8
		if next >= s.cols {
			next = s.cols - 1
		}
		s.col = next
		s.wrapNext = false
	}
}

func (s *Screen) handleEscape(b byte) {
	s.state = stateGround
	switch b {
	case '[':
		s.state = stateCSI
		s.csiPrivate = 0
		s.csiParams = s.csiParams[:0]
		s.csiCur = 0
		s.csiHasParam = false
	case ']':
		s.state = stateOSC
		s.oscBuf = s.oscBuf[:0]
	case '(', ')', '*', '+':
		s.state = stateEscapeCharset
	case '7': // DECSC
		s.saveCursorState()
	case '8': // DECRC
		s.restoreCursorState()
	case 'D': // IND
		s.lineFeed()
	case 'E': // NEL
		s.col = 0
		s.lineFeed()
	case 'M': // RI (reverse index)
		s.wrapNext = false
		if s.row == s.scrollTop {
			s.scrollDown(s.scrollTop, s.scrollBot, 1)
		} else if s.row > 0 {
			s.row--
		}
	case 'c': // RIS (full reset)
		s.reset()
	}
}

func (s *Screen) reset() {
	s.altActive = false
	s.savedGrid = nil
	s.grid = makeGrid(s.rows, s.cols)
	s.row, s.col = 0, 0
	s.wrapNext = false
	s.style = Style{}
	s.scrollTop, s.scrollBot = 0, s.rows-1
	s.cursorVisible = true
	s.appCursor = false
	s.bracketedPaste = false
}

func (s *Screen) saveCursorState() {
	sc := savedCursor{row: s.row, col: s.col, style: s.style, wrapNext: s.wrapNext}
	if s.altActive {
		s.altDecSaved = sc
	} else {
		s.decSaved = sc
	}
}

func (s *Screen) restoreCursorState() {
	sc := s.decSaved
	if s.altActive {
		sc = s.altDecSaved
	}
	s.row = clampInt(sc.row, 0, s.rows-1)
	s.col = clampInt(sc.col, 0, s.cols-1)
	s.style = sc.style
	s.wrapNext = sc.wrapNext
}

func (s *Screen) handleCSI(b byte, replies *[][]byte) {
	if b >= '0' && b <= '9' {
		s.csiCur = s.csiCur*10 + int(b-'0')
		s.csiHasParam = true
		return
	}
	if b == ';' || b == ':' {
		if len(s.csiParams) < maxCSIParams {
			s.csiParams = append(s.csiParams, s.csiCur)
		}
		s.csiCur = 0
		s.csiHasParam = false
		return
	}
	if b == '?' || b == '>' || b == '=' || b == '!' {
		if len(s.csiParams) == 0 && !s.csiHasParam {
			s.csiPrivate = b
		}
		return
	}
	if b >= 0x20 && b <= 0x2f {
		// Intermediate bytes (e.g. DECSCUSR space); ignore gracefully.
		return
	}

	if s.csiHasParam || len(s.csiParams) > 0 {
		if len(s.csiParams) < maxCSIParams {
			s.csiParams = append(s.csiParams, s.csiCur)
		}
	}
	s.state = stateGround
	s.dispatchCSI(b, replies)
}

func (s *Screen) param(idx, def int) int {
	if idx >= len(s.csiParams) || s.csiParams[idx] == 0 {
		return def
	}
	return s.csiParams[idx]
}

func (s *Screen) paramZero(idx int) int {
	if idx >= len(s.csiParams) {
		return 0
	}
	return s.csiParams[idx]
}

func (s *Screen) dispatchCSI(final byte, replies *[][]byte) {
	if s.csiPrivate == '?' {
		switch final {
		case 'h':
			for _, p := range s.csiParams {
				s.setPrivateMode(p, true)
			}
		case 'l':
			for _, p := range s.csiParams {
				s.setPrivateMode(p, false)
			}
		}
		return
	}
	if s.csiPrivate != 0 {
		return
	}

	switch final {
	case 'A': // CUU
		s.wrapNext = false
		s.row = max(s.scrollTop, s.row-s.param(0, 1))
	case 'B': // CUD
		s.wrapNext = false
		s.row = min(s.scrollBot, s.row+s.param(0, 1))
	case 'C': // CUF
		s.wrapNext = false
		s.col = min(s.cols-1, s.col+s.param(0, 1))
	case 'D': // CUB
		s.wrapNext = false
		s.col = max(0, s.col-s.param(0, 1))
	case 'E': // CNL
		s.wrapNext = false
		s.row = min(s.scrollBot, s.row+s.param(0, 1))
		s.col = 0
	case 'F': // CPL
		s.wrapNext = false
		s.row = max(s.scrollTop, s.row-s.param(0, 1))
		s.col = 0
	case 'G', '`': // CHA
		s.wrapNext = false
		s.col = clampInt(s.param(0, 1)-1, 0, s.cols-1)
	case 'd': // VPA
		s.wrapNext = false
		s.row = clampInt(s.param(0, 1)-1, 0, s.rows-1)
	case 'H', 'f': // CUP / HVP
		s.wrapNext = false
		s.row = clampInt(s.param(0, 1)-1, 0, s.rows-1)
		s.col = clampInt(s.param(1, 1)-1, 0, s.cols-1)
	case 'J': // ED
		s.eraseDisplay(s.paramZero(0))
	case 'K': // EL
		s.eraseLine(s.paramZero(0))
	case 'X': // ECH
		n := s.param(0, 1)
		blank := Cell{Rune: ' ', Width: 1, Style: s.style}
		for c := s.col; c < min(s.cols, s.col+n); c++ {
			s.grid[s.row][c] = blank
		}
	case 'L': // IL (insert lines)
		if s.row >= s.scrollTop && s.row <= s.scrollBot {
			s.scrollDown(s.row, s.scrollBot, s.param(0, 1))
		}
	case 'M': // DL (delete lines)
		if s.row >= s.scrollTop && s.row <= s.scrollBot {
			s.scrollUp(s.row, s.scrollBot, s.param(0, 1), false)
		}
	case '@': // ICH (insert blank chars)
		n := clampInt(s.param(0, 1), 1, s.cols-s.col)
		row := s.grid[s.row]
		copy(row[s.col+n:], row[s.col:s.cols-n])
		blank := Cell{Rune: ' ', Width: 1, Style: s.style}
		for c := s.col; c < s.col+n; c++ {
			row[c] = blank
		}
	case 'P': // DCH (delete chars)
		n := clampInt(s.param(0, 1), 1, s.cols-s.col)
		row := s.grid[s.row]
		copy(row[s.col:], row[s.col+n:])
		blank := Cell{Rune: ' ', Width: 1, Style: s.style}
		for c := s.cols - n; c < s.cols; c++ {
			row[c] = blank
		}
	case 'S': // SU (scroll up)
		s.scrollUp(s.scrollTop, s.scrollBot, s.param(0, 1), false)
	case 'T': // SD (scroll down)
		s.scrollDown(s.scrollTop, s.scrollBot, s.param(0, 1))
	case 'r': // DECSTBM
		top := clampInt(s.param(0, 1)-1, 0, s.rows-1)
		bot := clampInt(s.param(1, s.rows)-1, 0, s.rows-1)
		if top < bot {
			s.scrollTop, s.scrollBot = top, bot
		} else {
			s.scrollTop, s.scrollBot = 0, s.rows-1
		}
		s.row, s.col = 0, 0
		s.wrapNext = false
	case 's':
		s.saveCursorState()
	case 'u':
		s.restoreCursorState()
	case 'm': // SGR
		s.applySGR()
	case 'n': // DSR
		if s.paramZero(0) == 6 {
			*replies = append(*replies, []byte(fmt.Sprintf("\x1b[%d;%dR", s.row+1, s.col+1)))
		}
	}
}

func (s *Screen) setPrivateMode(mode int, enabled bool) {
	switch mode {
	case 1:
		s.appCursor = enabled
	case 25:
		s.cursorVisible = enabled
	case 2004:
		s.bracketedPaste = enabled
	case 47, 1047, 1049:
		if enabled && !s.altActive {
			if mode == 1049 {
				s.saveCursorState()
			}
			s.savedGrid = s.grid
			s.savedRow, s.savedCol, s.savedWrap = s.row, s.col, s.wrapNext
			s.savedTop, s.savedBot = s.scrollTop, s.scrollBot
			s.grid = makeGrid(s.rows, s.cols)
			s.row, s.col = 0, 0
			s.wrapNext = false
			s.scrollTop, s.scrollBot = 0, s.rows-1
			s.altActive = true
		} else if !enabled && s.altActive {
			if s.savedGrid != nil {
				s.grid = s.savedGrid
				s.savedGrid = nil
			} else {
				s.grid = makeGrid(s.rows, s.cols)
			}
			s.row = clampInt(s.savedRow, 0, s.rows-1)
			s.col = clampInt(s.savedCol, 0, s.cols-1)
			s.wrapNext = s.savedWrap
			s.scrollTop = clampInt(s.savedTop, 0, s.rows-1)
			s.scrollBot = clampInt(s.savedBot, s.scrollTop, s.rows-1)
			s.altActive = false
			if mode == 1049 {
				s.restoreCursorState()
			}
		}
	}
}

func (s *Screen) applySGR() {
	params := s.csiParams
	if len(params) == 0 {
		s.style = Style{}
		return
	}
	for i := 0; i < len(params); i++ {
		code := params[i]
		switch {
		case code == 0:
			s.style = Style{}
		case code == 1:
			s.style.Bold = true
		case code == 2:
			s.style.Dim = true
		case code == 3:
			s.style.Italic = true
		case code == 4:
			s.style.Underline = true
		case code == 7:
			s.style.Inverse = true
		case code == 9:
			s.style.Strike = true
		case code == 22:
			s.style.Bold = false
			s.style.Dim = false
		case code == 23:
			s.style.Italic = false
		case code == 24:
			s.style.Underline = false
		case code == 27:
			s.style.Inverse = false
		case code == 29:
			s.style.Strike = false
		case code >= 30 && code <= 37:
			s.style.FG = Color{Kind: ColorIndexed, Index: uint8(code - 30)}
		case code == 39:
			s.style.FG = Color{Kind: ColorDefault}
		case code >= 40 && code <= 47:
			s.style.BG = Color{Kind: ColorIndexed, Index: uint8(code - 40)}
		case code == 49:
			s.style.BG = Color{Kind: ColorDefault}
		case code >= 90 && code <= 97:
			s.style.FG = Color{Kind: ColorIndexed, Index: uint8(code - 90 + 8)}
		case code >= 100 && code <= 107:
			s.style.BG = Color{Kind: ColorIndexed, Index: uint8(code - 100 + 8)}
		case code == 38 || code == 48:
			isFG := code == 38
			if i+2 < len(params) && params[i+1] == 5 {
				c := Color{Kind: ColorIndexed, Index: uint8(clampInt(params[i+2], 0, 255))}
				if isFG {
					s.style.FG = c
				} else {
					s.style.BG = c
				}
				i += 2
			} else if i+4 < len(params) && params[i+1] == 2 {
				c := Color{
					Kind: ColorRGB,
					R:    uint8(clampInt(params[i+2], 0, 255)),
					G:    uint8(clampInt(params[i+3], 0, 255)),
					B:    uint8(clampInt(params[i+4], 0, 255)),
				}
				if isFG {
					s.style.FG = c
				} else {
					s.style.BG = c
				}
				i += 4
			}
		}
	}
}

func (s *Screen) finishOSC(titles *[]string) {
	raw := string(s.oscBuf)
	s.oscBuf = s.oscBuf[:0]
	sep := strings.IndexByte(raw, ';')
	if sep < 0 {
		return
	}
	code, err := strconv.Atoi(raw[:sep])
	if err != nil {
		return
	}
	if code == 0 || code == 2 {
		title := strings.TrimSpace(raw[sep+1:])
		if title != s.title {
			s.title = title
			*titles = append(*titles, title)
		}
	}
}

func (s *Screen) eraseDisplay(mode int) {
	blank := Cell{Rune: ' ', Width: 1, Style: s.style}
	switch mode {
	case 0: // cursor to end
		s.eraseLine(0)
		for r := s.row + 1; r < s.rows; r++ {
			for c := range s.cols {
				s.grid[r][c] = blank
			}
		}
	case 1: // start to cursor
		for r := 0; r < s.row; r++ {
			for c := range s.cols {
				s.grid[r][c] = blank
			}
		}
		s.eraseLine(1)
	case 2: // entire screen
		for r := range s.rows {
			for c := range s.cols {
				s.grid[r][c] = blank
			}
		}
	case 3: // screen + scrollback
		s.scrollback = nil
		for r := range s.rows {
			for c := range s.cols {
				s.grid[r][c] = blank
			}
		}
	}
}

func (s *Screen) eraseLine(mode int) {
	blank := Cell{Rune: ' ', Width: 1, Style: s.style}
	row := s.grid[s.row]
	switch mode {
	case 0:
		for c := s.col; c < s.cols; c++ {
			row[c] = blank
		}
	case 1:
		for c := 0; c <= s.col && c < s.cols; c++ {
			row[c] = blank
		}
	case 2:
		for c := range s.cols {
			row[c] = blank
		}
	}
}

func (s *Screen) lineFeed() {
	s.wrapNext = false
	if s.row == s.scrollBot {
		s.scrollUp(s.scrollTop, s.scrollBot, 1, !s.altActive && s.scrollTop == 0 && s.scrollBot == s.rows-1)
	} else if s.row < s.rows-1 {
		s.row++
	}
}

func (s *Screen) scrollUp(top, bot, n int, recordScrollback bool) {
	if top < 0 || bot >= s.rows || top > bot || n <= 0 {
		return
	}
	height := bot - top + 1
	if n > height {
		n = height
	}
	if recordScrollback && s.maxScrollback > 0 {
		for i := range n {
			s.scrollback = append(s.scrollback, cloneRow(s.grid[top+i]))
		}
		if len(s.scrollback) > s.maxScrollback {
			s.scrollback = s.scrollback[len(s.scrollback)-s.maxScrollback:]
		}
	}
	copy(s.grid[top:bot+1-n], s.grid[top+n:bot+1])
	for r := bot + 1 - n; r <= bot; r++ {
		s.grid[r] = makeRow(s.cols)
	}
}

func (s *Screen) scrollDown(top, bot, n int) {
	if top < 0 || bot >= s.rows || top > bot || n <= 0 {
		return
	}
	height := bot - top + 1
	if n > height {
		n = height
	}
	copy(s.grid[top+n:bot+1], s.grid[top:bot+1-n])
	for r := top; r < top+n; r++ {
		s.grid[r] = makeRow(s.cols)
	}
}

func (s *Screen) putRune(r rune) {
	w := runeCellWidth(r)
	if w == 0 {
		return
	}
	if s.wrapNext {
		s.col = 0
		s.lineFeed()
	}
	if w == 2 && s.col == s.cols-1 {
		s.grid[s.row][s.col] = Cell{Rune: ' ', Width: 1, Style: s.style}
		s.col = 0
		s.lineFeed()
	}
	row := s.grid[s.row]
	// Clean broken halves if overwriting part of an existing wide cell.
	if row[s.col].Width == 0 && s.col > 0 {
		row[s.col-1] = Cell{Rune: ' ', Width: 1, Style: row[s.col-1].Style}
	}
	if row[s.col].Width == 2 && s.col+1 < s.cols {
		row[s.col+1] = Cell{Rune: ' ', Width: 1, Style: row[s.col+1].Style}
	}
	row[s.col] = Cell{Rune: r, Width: uint8(w), Style: s.style}
	if w == 2 && s.col+1 < s.cols {
		if row[s.col+1].Width == 2 && s.col+2 < s.cols {
			row[s.col+2] = Cell{Rune: ' ', Width: 1, Style: row[s.col+2].Style}
		}
		row[s.col+1] = Cell{Rune: 0, Width: 0, Style: s.style}
	}
	if s.col+w >= s.cols {
		s.col = s.cols - 1
		s.wrapNext = true
	} else {
		s.col += w
	}
}

func runeCellWidth(r rune) int {
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115f) ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd)
}

// Snapshot returns an immutable view of visible rows at scrollOffset lines
// above the live bottom (0 = live bottom).
func (s *Screen) Snapshot(scrollOffset int) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	scrollLen := len(s.scrollback)
	if s.altActive {
		scrollLen = 0
		scrollOffset = 0
	}
	scrollOffset = clampInt(scrollOffset, 0, scrollLen)

	visible := make([]RowSnapshot, s.rows)
	for i := range s.rows {
		var row []Cell
		totalIdx := scrollLen - scrollOffset + i
		if totalIdx < scrollLen {
			row = s.scrollback[totalIdx]
		} else {
			gridRow := totalIdx - scrollLen
			if gridRow >= 0 && gridRow < len(s.grid) {
				row = s.grid[gridRow]
			}
		}
		visible[i] = buildRowSnapshot(row)
	}

	curRow := s.row + scrollOffset
	curVisible := s.cursorVisible && scrollOffset == 0 && curRow >= 0 && curRow < s.rows

	return Snapshot{
		Cols:           s.cols,
		Rows:           s.rows,
		VisibleRows:    visible,
		CursorRow:      curRow,
		CursorCol:      s.col,
		CursorVisible:  curVisible,
		Title:          s.title,
		ScrollbackLen:  scrollLen,
		AltScreen:      s.altActive,
		AppCursor:      s.appCursor,
		BracketedPaste: s.bracketedPaste,
		Version:        s.version,
	}
}

func buildRowSnapshot(cells []Cell) RowSnapshot {
	if len(cells) == 0 {
		return RowSnapshot{}
	}
	// Trim trailing default-background spaces to avoid rendering unnecessary cells.
	end := len(cells)
	for end > 0 {
		c := cells[end-1]
		if c.Rune == ' ' && c.Width == 1 && !c.Style.Inverse && !c.Style.Underline && !c.Style.Strike && c.Style.BG.Kind == ColorDefault {
			end--
			continue
		}
		break
	}
	if end == 0 {
		return RowSnapshot{}
	}
	var spans []Span
	var b strings.Builder
	curStyle := cells[0].Style
	curCols := 0
	flush := func() {
		if b.Len() > 0 {
			spans = append(spans, Span{Text: b.String(), Style: curStyle, Cols: curCols})
			b.Reset()
			curCols = 0
		}
	}
	for i := range end {
		c := cells[i]
		if c.Width == 0 {
			continue
		}
		if c.Style != curStyle {
			flush()
			curStyle = c.Style
		}
		r := c.Rune
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
		curCols += int(c.Width)
	}
	flush()
	rowCells := make([]Cell, end)
	copy(rowCells, cells[:end])
	return RowSnapshot{Spans: spans, Cells: rowCells}
}

// PlainText returns all scrollback + current screen text joined with newlines.
func (s *Screen) PlainText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lines []string
	if !s.altActive {
		for _, row := range s.scrollback {
			lines = append(lines, rowPlainText(row))
		}
	}
	for _, row := range s.grid {
		lines = append(lines, rowPlainText(row))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

type SearchMatch struct {
	ScrollOffset int
	Row          int
}

// FindText returns matching rows in reading order and a viewport position for each.
func (s *Screen) FindText(query string) []SearchMatch {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var matches []SearchMatch
	if !s.altActive {
		for i, row := range s.scrollback {
			line := rowPlainText(row)
			if strings.Contains(strings.ToLower(line), query) {
				offset := min(len(s.scrollback), len(s.scrollback)-i+s.rows/2)
				matches = append(matches, SearchMatch{ScrollOffset: offset, Row: i})
			}
		}
	}
	scrollLen := len(s.scrollback)
	if s.altActive {
		scrollLen = 0
	}
	for i, row := range s.grid {
		line := rowPlainText(row)
		if strings.Contains(strings.ToLower(line), query) {
			matches = append(matches, SearchMatch{Row: scrollLen + i})
		}
	}
	return matches
}

func rowPlainText(row []Cell) string {
	var b strings.Builder
	for _, c := range row {
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.Rune)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// ResolveRGB maps a Color (default, 16 ANSI, 256-color, or truecolor) to sRGB.
func (c Color) ResolveRGB(dark, isFG bool) (r, g, b uint8, isDefault bool) {
	switch c.Kind {
	case ColorDefault:
		if dark {
			if isFG {
				return 0xde, 0xde, 0xde, true
			}
			return 0x15, 0x15, 0x15, true
		}
		if isFG {
			return 0x25, 0x25, 0x25, true
		}
		return 0xf5, 0xf5, 0xf5, true
	case ColorRGB:
		return c.R, c.G, c.B, false
	case ColorIndexed:
		idx := int(c.Index)
		if idx < 16 {
			pal := ansiLightPalette
			if dark {
				pal = ansiDarkPalette
			}
			rgb := pal[idx]
			return rgb[0], rgb[1], rgb[2], false
		}
		if idx < 232 {
			n := idx - 16
			levels := [6]uint8{0, 95, 135, 175, 215, 255}
			return levels[n/36], levels[(n/6)%6], levels[n%6], false
		}
		v := uint8(8 + (idx-232)*10)
		return v, v, v, false
	}
	return 0xde, 0xde, 0xde, true
}

var ansiDarkPalette = [16][3]uint8{
	{0x2b, 0x2b, 0x2b}, {0xe0, 0x6c, 0x75}, {0x98, 0xc3, 0x79}, {0xe5, 0xc0, 0x7b},
	{0x61, 0xaf, 0xef}, {0xc6, 0x78, 0xdd}, {0x56, 0xb6, 0xc2}, {0xd8, 0xd8, 0xd8},
	{0x66, 0x66, 0x66}, {0xf0, 0x71, 0x78}, {0xb5, 0xe8, 0x90}, {0xff, 0xcb, 0x6b},
	{0x82, 0xaa, 0xff}, {0xd8, 0x95, 0xf0}, {0x89, 0xdd, 0xff}, {0xf5, 0xf5, 0xf5},
}

var ansiLightPalette = [16][3]uint8{
	{0x25, 0x25, 0x25}, {0xc7, 0x3b, 0x47}, {0x2f, 0x7d, 0x32}, {0x9a, 0x67, 0x00},
	{0x1f, 0x6f, 0xeb}, {0x82, 0x50, 0xdf}, {0x0b, 0x72, 0x85}, {0x57, 0x60, 0x6a},
	{0x6e, 0x77, 0x81}, {0xd1, 0x24, 0x2f}, {0x1a, 0x7f, 0x37}, {0xbf, 0x87, 0x00},
	{0x09, 0x69, 0xda}, {0x89, 0x57, 0xe5}, {0x1b, 0x7c, 0x83}, {0x24, 0x29, 0x2f},
}
