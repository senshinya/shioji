package ui

import (
	_ "embed"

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
func renderColoredHarnessIcon(c *n.Context, t *n.Theme, token string, slotSize float32) n.Element {
	iconW, iconH := slotSize*0.84, slotSize*0.84
	switch token {
	case "deepseek":
		iconW, iconH = slotSize*0.94, slotSize*0.70
	case "antigravity":
		iconW, iconH = slotSize*0.84, slotSize*0.80
	}
	left := (slotSize - iconW) / 2
	top := (slotSize - iconH) / 2
	box := n.Box(c).Size(slotSize, slotSize).Shrink(0).Role(n.RoleNone)
	box.Children(func() {
		if token == "antigravity" {
			n.Image(c, assets.AntigravityColor).Absolute().Left(left).Top(top).Size(iconW, iconH).Role(n.RoleNone)
			return
		}
		icon := harnessIcon(domain.HarnessDescriptor{Icon: token})
		ink := t.TextMuted
		if brand, ok := assets.HarnessBrandColor(token, t.Dark); ok {
			ink = brand
		}
		n.Icon(c, icon).Absolute().Left(left).Top(top).Size(iconW, iconH).TextColor(ink).Role(n.RoleNone)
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

func systemProfileBadge(c *n.Context, info domain.HarnessInfo) {
	if isSystemAgentProfile(info) {
		t := c.Theme()
		n.Text(c, systemProfileLabel).FontSize(11).FixedLineHeight(16).PaddingX(4).Radius(4).
			TextColor(t.TextMuted).Background(t.Text.Alpha(.065)).Shrink(0).
			Description(systemProfileHelp).Tooltip(systemProfileHelp)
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
