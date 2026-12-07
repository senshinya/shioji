package mobileclient

import (
	"bytes"
	"testing"

	"shioji/internal/terminalvt"
)

func TestTerminalInputStateModifiersModesAndIME(t *testing.T) {
	st := NewTerminalInputState()
	if st.Mode != TerminalInputSystem || st.FontSize != DefaultMobileTerminalFontSize {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	// Unmodified UTF-8 IME text passes through untouched.
	if got := st.EncodeText("查看日志"); string(got) != "查看日志" {
		t.Fatalf("unexpected IME text bytes: %q", string(got))
	}

	// Latched Ctrl applies to the next character and auto-releases.
	st.ToggleCtrl()
	if got := st.EncodeText("c"); !bytes.Equal(got, []byte{0x03}) {
		t.Fatalf("expected Ctrl+c -> 0x03, got %x", got)
	}
	if st.CtrlLatched {
		t.Fatal("expected Ctrl latch to auto-release after sending key")
	}

	// Latched Shift also auto-releases after sending text so it cannot stick.
	st.ToggleShift()
	if got := st.EncodeText("A"); string(got) != "A" {
		t.Fatalf("unexpected text with Shift latched: %q", string(got))
	}
	if st.ShiftLatched {
		t.Fatal("expected Shift latch to auto-release after EncodeText")
	}

	// Latched Shift + key rune selects shifted symbol in Keys mode.
	st.ToggleMode()
	if st.Mode != TerminalInputKeys {
		t.Fatal("expected Keys mode")
	}
	st.ToggleShift()
	if got := st.EncodeKeyRune("1", "!"); string(got) != "!" {
		t.Fatalf("expected shifted key '!', got %q", string(got))
	}
	if st.ShiftLatched {
		t.Fatal("expected Shift latch to auto-release")
	}

	// Latched Alt + Left arrow emits xterm modifier sequence and auto-releases.
	st.ToggleAlt()
	if got := st.EncodeSpecial(terminalvt.KeyLeft, false); !bytes.Equal(got, []byte("\x1b[1;3D")) {
		t.Fatalf("expected Alt+Left CSI 1;3D, got %q", string(got))
	}
	if st.AltLatched {
		t.Fatal("expected Alt latch to auto-release")
	}

	// Zoom bounds stay clamped.
	for range 20 {
		st.ZoomIn()
	}
	if st.FontSize != MaxMobileTerminalFontSize {
		t.Fatalf("expected max font size %v, got %v", MaxMobileTerminalFontSize, st.FontSize)
	}
	for range 20 {
		st.ZoomOut()
	}
	if st.FontSize != MinMobileTerminalFontSize {
		t.Fatalf("expected min font size %v, got %v", MinMobileTerminalFontSize, st.FontSize)
	}
	st.ResetZoom()
	if st.FontSize != DefaultMobileTerminalFontSize {
		t.Fatalf("expected reset font size %v, got %v", DefaultMobileTerminalFontSize, st.FontSize)
	}
}

func TestDirectSSHShellCommand(t *testing.T) {
	cmd, err := directSSHShellCommand("")
	if err != nil || cmd != "" {
		t.Fatalf("empty workdir: got (%q, %v), want (\"\", nil)", cmd, err)
	}

	cmd, err = directSSHShellCommand("  /srv/it's a repo  ")
	if err != nil {
		t.Fatalf("quoted workdir error = %v", err)
	}
	want := `cd -- '/srv/it'\''s a repo' || cd ~; exec "${SHELL:-/bin/sh}" -l`
	if cmd != want {
		t.Fatalf("cmd = %q, want %q", cmd, want)
	}

	for _, bad := range []string{"/srv/a\nb", "/srv/a\rb", "/srv/a\x00b"} {
		if _, err := directSSHShellCommand(bad); err == nil {
			t.Fatalf("expected error for invalid workdir %q", bad)
		}
	}
}
