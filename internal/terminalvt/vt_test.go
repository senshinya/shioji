package terminalvt

import (
	"bytes"
	"strings"
	"testing"
)

func TestFindTextPreservesScrollbackAndLiveRowPositions(t *testing.T) {
	screen := New(20, 3)
	_, _ = screen.Write([]byte("Ready alpha\r\nline 1\r\nline 2\r\nline 3\r\nready beta"))
	matches := screen.FindText("READY")
	if len(matches) != 2 {
		t.Fatalf("expected a history and a live match, got %+v", matches)
	}
	for i, match := range matches {
		view := screen.Snapshot(match.ScrollOffset)
		row := match.Row - view.ScrollbackLen + match.ScrollOffset
		if row < 0 || row >= len(view.VisibleRows) || !strings.Contains(strings.ToLower(view.VisibleRows[row].Spans[0].Text), "ready") {
			t.Fatalf("match %d points outside the matching row: %+v", i, match)
		}
	}
	_, _ = screen.Write([]byte("\x1b[?1049h"))
	if matches = screen.FindText("ready"); len(matches) != 0 {
		t.Fatalf("alternate screen leaked hidden scrollback: %+v", matches)
	}
}

func TestScreenHandlesColorsWideCharsScrollbackAndTitle(t *testing.T) {
	s := New(20, 4)
	var gotTitle string
	s.OnTitle = func(title string) { gotTitle = title }

	// Split a UTF-8 Chinese rune across Write calls to verify streaming decode.
	zh := []byte("你好")
	_, _ = s.Write([]byte("\x1b]0;dev@mac: ~/shioji\x07"))
	_, _ = s.Write([]byte("\x1b[1;32mOK\x1b[0m "))
	_, _ = s.Write(zh[:2])
	_, _ = s.Write(zh[2:])
	_, _ = s.Write([]byte("\r\n\x1b[38;2;10;20;30mRGB\x1b[0m\r\nL3\r\nL4\r\nL5"))

	if gotTitle != "dev@mac: ~/shioji" {
		t.Fatalf("expected OSC title, got %q", gotTitle)
	}
	snap := s.Snapshot(0)
	if snap.ScrollbackLen != 1 {
		t.Fatalf("expected 1 scrollback line, got %d", snap.ScrollbackLen)
	}
	if snap.VisibleRows[0].Spans[0].Text != "RGB" {
		t.Fatalf("expected RGB line at top of live viewport, got %+v", snap.VisibleRows[0])
	}
	rgb := snap.VisibleRows[0].Spans[0].Style.FG
	if rgb.Kind != ColorRGB || rgb.R != 10 || rgb.G != 20 || rgb.B != 30 {
		t.Fatalf("unexpected RGB color: %+v", rgb)
	}

	// Scroll up by 1 line to inspect scrollback line with CJK wide chars.
	scrolled := s.Snapshot(1)
	if scrolled.CursorVisible {
		t.Fatal("cursor should hide while scrolled back")
	}
	if len(scrolled.VisibleRows[0].Spans) < 2 {
		t.Fatalf("expected styled spans on scrollback line, got %+v", scrolled.VisibleRows[0])
	}
	if scrolled.VisibleRows[0].Spans[0].Text != "OK" || !scrolled.VisibleRows[0].Spans[0].Style.Bold {
		t.Fatalf("expected bold green OK span, got %+v", scrolled.VisibleRows[0].Spans[0])
	}
	if scrolled.VisibleRows[0].Spans[1].Text != " 你好" || scrolled.VisibleRows[0].Spans[1].Cols != 5 {
		t.Fatalf("expected wide CJK span with 5 cols (' ' + 2 + 2), got %+v", scrolled.VisibleRows[0].Spans[1])
	}
	cells := scrolled.VisibleRows[0].Cells
	if len(cells) != 7 || cells[0].Rune != 'O' || cells[2].Rune != ' ' || cells[3].Rune != '你' || cells[3].Width != 2 || cells[4].Width != 0 || cells[5].Rune != '好' || cells[6].Width != 0 {
		t.Fatalf("expected exact cell grid with space and wide CJK continuation, got %+v", cells)
	}
}

func TestScreenAlternateScreenAndScrollRegion(t *testing.T) {
	s := New(20, 4)
	_, _ = s.Write([]byte("primary-line\r\n"))

	// Enter alt screen (like vim/htop), write content, then exit.
	_, _ = s.Write([]byte("\x1b[?1049h\x1b[2J\x1b[Hvim-buffer"))
	if !s.Snapshot(0).AltScreen {
		t.Fatal("expected alt screen active")
	}
	if !strings.Contains(s.PlainText(), "vim-buffer") {
		t.Fatalf("expected vim-buffer on alt screen, got %q", s.PlainText())
	}
	_, _ = s.Write([]byte("\x1b[?1049l"))
	if s.Snapshot(0).AltScreen {
		t.Fatal("expected alt screen exited")
	}
	if !strings.Contains(s.PlainText(), "primary-line") {
		t.Fatalf("expected primary buffer restored, got %q", s.PlainText())
	}
}

func TestScreenCursorReportDSRAndKeyEncoding(t *testing.T) {
	s := New(40, 10)
	var reply []byte
	s.OnReply = func(b []byte) { reply = append(reply, b...) }
	_, _ = s.Write([]byte("\x1b[3;7H\x1b[6n"))
	if string(reply) != "\x1b[3;7R" {
		t.Fatalf("expected DSR reply \\x1b[3;7R, got %q", string(reply))
	}

	if !bytes.Equal(EncodeTextWithModifiers("c", true, false), []byte{0x03}) {
		t.Fatal("Ctrl+c must encode to 0x03")
	}
	if !bytes.Equal(EncodeTextWithModifiers("b", false, true), []byte("\x1bb")) {
		t.Fatal("Alt+b must encode to ESC b")
	}
	if !bytes.Equal(EncodeTextWithModifiers("你好世界", false, false), []byte("你好世界")) {
		t.Fatal("unmodified IME UTF-8 text must pass through verbatim")
	}
	if !bytes.Equal(EncodeSpecialKey(KeyUp, false, false, false, true), []byte("\x1bOA")) {
		t.Fatal("appCursor Up must encode to ESC O A")
	}
	if !bytes.Equal(EncodeSpecialKey(KeyLeft, true, false, false, false), []byte("\x1b[1;5D")) {
		t.Fatal("Ctrl+Left must encode to CSI 1;5D")
	}
	if !bytes.Equal(EncodePaste("ls\n", true), []byte("\x1b[200~ls\n\x1b[201~")) {
		t.Fatal("bracketed paste framing mismatch")
	}
}
