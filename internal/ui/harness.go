package ui

import (
	_ "embed"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/ui/assets"
)

// Google Antigravity monochrome brand asset: https://antigravity.google/press
//
//go:embed assets/antigravity-monochrome.svg
var antigravityMarkSVG []byte

var antigravityMark = n.MustParseSVG(antigravityMarkSVG)
var genericAgentIcon = svg("M3 4h14v12H3zM6 8l2 2-2 2M11 12h3")

// Icon tokens are presentation catalog data. Execution selection never depends
// on an icon or display name; unrecognized artwork uses the neutral fallback.
func harnessIcon(d domain.HarnessDescriptor) *n.SVG {
	icons := map[string]*n.SVG{
		"antigravity": assets.AntigravityMonoTight,
		"deepseek":    assets.DeepSeekTight,
		"claude":      assets.Claude,
		"openai":      assets.OpenAITight,
	}
	if icon := icons[d.Icon]; icon != nil {
		return icon
	}
	if icon := assets.ProfileSymbol(d.Icon); icon != nil {
		return icon
	}
	return genericAgentIcon
}

// renderColoredHarnessIcon draws a harness icon in its official native brand
// color, optically scaled and centered inside a slotSize×slotSize box so
// Claude, OpenAI, DeepSeek and Antigravity share identical visual weight.
func renderColoredHarnessIcon(t *n.Theme, token string, slotSize float32) n.Element {
	iconW, iconH := slotSize*0.84, slotSize*0.84
	switch token {
	case "deepseek":
		iconW, iconH = slotSize*0.94, slotSize*0.70
	case "antigravity":
		iconW, iconH = slotSize*0.84, slotSize*0.80
	}
	left := (slotSize - iconW) / 2
	top := (slotSize - iconH) / 2
	box := n.Box().Style(style.Width(slotSize), style.Height(slotSize), style.NoShrink(true)).Role(n.RoleNone)
	box.Children(func() {
		if token == "antigravity" {
			n.Image(assets.AntigravityColor).Style(style.Position(style.Absolute), style.Left(left), style.Top(top), style.Width(iconW), style.Height(iconH)).Role(n.RoleNone)
			return
		}
		icon := harnessIcon(domain.HarnessDescriptor{Icon: token})
		ink := style.Palette.TextMuted
		if t != nil {
			if brand, ok := assets.HarnessBrandColor(token, t.Dark); ok {
				ink = brand
			}
		} else if brand, ok := assets.HarnessBrandColor(token, false); ok {
			ink = brand
		}
		n.Icon(icon).Style(style.Position(style.Absolute), style.Left(left), style.Top(top), style.Width(iconW), style.Height(iconH), style.TextColor(ink)).Role(n.RoleNone)
	})
	return box
}

func sessionHarnessIconToken(m *app.Model, s domain.Session) string {
	if m != nil {
		if icon := m.SessionReadiness(s).Descriptor().Icon; icon != "" {
			return icon
		}
	}
	switch s.HarnessID {
	case "claude", "claudecode", "anthropic":
		return "claude"
	case "codex", "openai":
		return "openai"
	case "deepseek":
		return "deepseek"
	case "antigravity":
		return "antigravity"
	}
	return ""
}

const systemProfileLabel = "系统"
const systemProfileHelp = "跟随所属设备上的 Agent 原生配置，包括账号或 API 接入"

func isSystemAgentProfile(info domain.HarnessInfo) bool {
	// The catalog only attaches a Profile to isolated configurations.
	// ProfileModes advertises creation options and can be absent on native entries.
	return info.ID != "" && info.Profile == nil
}

func systemProfileBadge(info domain.HarnessInfo) {
	if isSystemAgentProfile(info) {
		n.Text(systemProfileLabel).Style(
			style.FontSize(11),
			style.FixedLineHeight(16),
			style.Padding(0, 4, 0, 4),
			style.Radius(4),
			style.TextColor(style.Palette.TextMuted),
			style.Background(style.Palette.Text.Alpha(.065)),
			style.NoShrink(true),
		).Description(systemProfileHelp).Tooltip(systemProfileHelp)
	}
}

func runAgentCaption(ready domain.Readiness) string {
	name := ready.Descriptor().Name
	for _, info := range ready.Harnesses {
		if info.ID == ready.HarnessID && isSystemAgentProfile(info) {
			return name + " · " + systemProfileLabel
		}
	}
	return name
}
