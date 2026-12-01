package terminalvt

import "fmt"

type SpecialKey uint8

const (
	KeyEsc SpecialKey = iota + 1
	KeyTab
	KeyBackTab
	KeyEnter
	KeyBackspace
	KeyDelete
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// EncodeSpecialKey produces the standard xterm/VT100 escape sequence for a
// special key with optional Ctrl/Alt/Shift modifiers and application cursor mode.
func EncodeSpecialKey(key SpecialKey, ctrl, alt, shift, appCursor bool) []byte {
	mod := xtermModifierCode(shift, alt, ctrl)
	switch key {
	case KeyEsc:
		return []byte{0x1b}
	case KeyTab:
		if shift {
			return []byte("\x1b[Z")
		}
		if alt {
			return []byte("\x1b\t")
		}
		return []byte{'\t'}
	case KeyBackTab:
		return []byte("\x1b[Z")
	case KeyEnter:
		if alt {
			return []byte("\x1b\r")
		}
		return []byte{'\r'}
	case KeyBackspace:
		if alt {
			return []byte{0x1b, 0x7f}
		}
		if ctrl {
			return []byte{0x08}
		}
		return []byte{0x7f}
	case KeyDelete:
		return csiTilde(3, mod)
	case KeyUp:
		return csiCursor('A', mod, appCursor)
	case KeyDown:
		return csiCursor('B', mod, appCursor)
	case KeyRight:
		return csiCursor('C', mod, appCursor)
	case KeyLeft:
		return csiCursor('D', mod, appCursor)
	case KeyHome:
		return csiCursor('H', mod, appCursor)
	case KeyEnd:
		return csiCursor('F', mod, appCursor)
	case KeyPageUp:
		return csiTilde(5, mod)
	case KeyPageDown:
		return csiTilde(6, mod)
	case KeyF1:
		return csiSS3('P', mod)
	case KeyF2:
		return csiSS3('Q', mod)
	case KeyF3:
		return csiSS3('R', mod)
	case KeyF4:
		return csiSS3('S', mod)
	case KeyF5:
		return csiTilde(15, mod)
	case KeyF6:
		return csiTilde(17, mod)
	case KeyF7:
		return csiTilde(18, mod)
	case KeyF8:
		return csiTilde(19, mod)
	case KeyF9:
		return csiTilde(20, mod)
	case KeyF10:
		return csiTilde(21, mod)
	case KeyF11:
		return csiTilde(23, mod)
	case KeyF12:
		return csiTilde(24, mod)
	}
	return nil
}

func xtermModifierCode(shift, alt, ctrl bool) int {
	code := 1
	if shift {
		code += 1
	}
	if alt {
		code += 2
	}
	if ctrl {
		code += 4
	}
	return code
}

func csiCursor(final byte, mod int, appCursor bool) []byte {
	if mod > 1 {
		return []byte(fmt.Sprintf("\x1b[1;%d%c", mod, final))
	}
	if appCursor {
		return []byte{'\x1b', 'O', final}
	}
	return []byte{'\x1b', '[', final}
}

func csiSS3(final byte, mod int) []byte {
	if mod > 1 {
		return []byte(fmt.Sprintf("\x1b[1;%d%c", mod, final))
	}
	return []byte{'\x1b', 'O', final}
}

func csiTilde(code, mod int) []byte {
	if mod > 1 {
		return []byte(fmt.Sprintf("\x1b[%d;%d~", code, mod))
	}
	return []byte(fmt.Sprintf("\x1b[%d~", code))
}

// EncodeTextWithModifiers transforms typed text (including multi-byte IME text
// such as Chinese) with optional latched Ctrl/Alt modifiers from mobile bars.
func EncodeTextWithModifiers(text string, ctrl, alt bool) []byte {
	if text == "" {
		return nil
	}
	if !ctrl && !alt {
		return []byte(text)
	}
	// When Ctrl or Alt is latched on mobile, apply it to the first ASCII rune
	// (e.g. Ctrl+c -> 0x03, Alt+b -> \x1bb) and pass any remaining bytes verbatim.
	b0 := text[0]
	rest := text[1:]
	var out []byte
	if ctrl {
		if c, ok := ctrlByte(b0); ok {
			if alt {
				out = append(out, 0x1b)
			}
			out = append(out, c)
			out = append(out, rest...)
			return out
		}
	}
	if alt {
		out = append(out, 0x1b)
		out = append(out, text...)
		return out
	}
	return []byte(text)
}

func ctrlByte(b byte) (byte, bool) {
	switch {
	case b >= 'a' && b <= 'z':
		return b - 'a' + 1, true
	case b >= 'A' && b <= 'Z':
		return b - 'A' + 1, true
	case b == '@' || b == ' ':
		return 0x00, true
	case b == '[':
		return 0x1b, true
	case b == '\\':
		return 0x1c, true
	case b == ']':
		return 0x1d, true
	case b == '^':
		return 0x1e, true
	case b == '_' || b == '/':
		return 0x1f, true
	case b == '?':
		return 0x7f, true
	default:
		return 0, false
	}
}

// EncodePaste wraps pasted text in bracketed paste markers when enabled.
func EncodePaste(text string, bracketed bool) []byte {
	if !bracketed {
		return []byte(text)
	}
	out := make([]byte, 0, len(text)+12)
	out = append(out, "\x1b[200~"...)
	out = append(out, text...)
	out = append(out, "\x1b[201~"...)
	return out
}
