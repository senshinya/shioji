package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
)

func replyTheme(p app.ClientPreferences) *markdown.Theme {
	size := float32(p.ReplySize)
	if size <= 0 {
		size = 14
	}
	codeSize := max(float32(11), size*0.86) / size
	lineHeight := float32(24.0 / 14)
	if size > 14 {
		// Smoothly tighten leading at larger reply sizes while preserving 14px/24px
		// default and comfortable line spacing at 18-20px.
		t := min(float32(1), (size-14)/6)
		lineHeight = float32(24.0/14) - t*(float32(24.0/14)-1.6)
	}
	blockSpacing := float32(8) / size
	if size > 14 {
		blockSpacing = max(float32(8), size*0.62) / size
	}
	return &markdown.Theme{
		Font:          p.InterfaceFont,
		FontSize:      size,
		CodeFont:      p.CodeFont,
		CodeSize:      codeSize,
		LineHeight:    lineHeight,
		BlockSpacing:  blockSpacing,
		Link:          s.Palette.Text,
		LinkWeight:    500,
		LinkUnderline: true,
	}
}

func composerBinding(mods n.Modifiers) string {
	switch mods {
	case 0:
		return "Enter"
	case n.Shift:
		return "Shift+Enter"
	case n.Cmd:
		return "Cmd+Enter"
	case n.Cmd | n.Shift:
		return "Cmd+Shift+Enter"
	case n.Ctrl:
		return "Ctrl+Enter"
	case n.Alt:
		return "Alt+Enter"
	}
	return ""
}
