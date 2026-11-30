package ui

import (
	"math"
	"testing"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestActivityIconSemanticMapping(t *testing.T) {
	cases := map[string]*n.SVG{
		"command":                            transcriptCommandIcon,
		"file-read":                          transcriptFileReadIcon,
		"files":                              transcriptFileReadIcon,
		"file-edit":                          transcriptFileEditIcon,
		"search":                             transcriptSearchIcon,
		"web":                                transcriptWebIcon,
		"mcp":                                transcriptMCPIcon,
		"image":                              transcriptImageIcon,
		"wait":                               transcriptWaitIcon,
		"agents":                             transcriptAgentIcon,
		"review":                             transcriptReviewIcon,
		"reasoning":                          transcriptThinkingIcon,
		"skill":                              transcriptSkillIcon,
		"tasks":                              transcriptTasksIcon,
		"context":                            transcriptContextIcon,
		"compaction":                         transcriptCompactIcon,
		"result":                             transcriptWrenchIcon,
		"":                                   transcriptWrenchIcon,
		domain.GoalContinuationPresentation:  transcriptGoalIcon,
		domain.WorkContinuationPresentation:  transcriptAgentIcon,
		domain.AutomaticApprovalPresentation: transcriptShieldIcon,
	}
	for presentation, want := range cases {
		if got := activityIcon(presentation); got != want {
			t.Errorf("activityIcon(%q) returned unexpected icon", presentation)
		}
	}
	if activityIcon("reasoning") == transcriptQuestionIcon {
		t.Fatal("reasoning icon must use thinking brain instead of question speech bubble")
	}
	if activityIcon("result") == transcriptCommandIcon {
		t.Fatal("generic tool result must not fall back to terminal prompt")
	}
}

func measureRenderedIconOpticalDiameter(t *testing.T, icon *n.SVG, slot float32) (w, h, d float64) {
	t.Helper()
	const scale = float32(2)
	ui := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Padding(16).Background(c.Theme().Background).Children(func() {
			n.Icon(c, icon).Size(slot, slot).TextColor(c.Theme().Text).Label("icon")
		})
	}, 80, 80)
	ui.SetDark(false)
	ui.SetScale(scale)
	box, ok := ui.Find("icon")
	if !ok {
		t.Fatal("icon element missing")
	}
	im := ui.Image()
	bg := im.RGBAAt(0, 0)
	minX, minY := im.Bounds().Max.X, im.Bounds().Max.Y
	maxX, maxY := -1, -1
	for y := int(box.Y * scale); y < int((box.Y+box.H)*scale); y++ {
		for x := int(box.X * scale); x < int((box.X+box.W)*scale); x++ {
			p := im.RGBAAt(x, y)
			if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
				minX, minY = min(minX, x), min(minY, y)
				maxX, maxY = max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX < 0 || maxY < 0 {
		t.Fatal("icon rendered no visible ink")
	}
	w = float64(maxX-minX+1) / float64(scale)
	h = float64(maxY-minY+1) / float64(scale)
	return w, h, math.Sqrt(w * h)
}

func TestConversationIconsRenderUniformOpticalFootprint(t *testing.T) {
	t.Run("transcript", func(t *testing.T) {
		_, _, baseD := measureRenderedIconOpticalDiameter(t, transcriptCommandIcon, transcriptGlyphSlot)
		icons := map[string]*n.SVG{
			"git":        gitCommandIcon,
			"file-read":  transcriptFileReadIcon,
			"file-edit":  transcriptFileEditIcon,
			"search":     transcriptSearchIcon,
			"web":        transcriptWebIcon,
			"mcp":        transcriptMCPIcon,
			"image":      transcriptImageIcon,
			"wait":       transcriptWaitIcon,
			"agents":     transcriptAgentIcon,
			"review":     transcriptReviewIcon,
			"reasoning":  transcriptThinkingIcon,
			"result":     transcriptWrenchIcon,
			"skill":      transcriptSkillIcon,
			"tasks":      transcriptTasksIcon,
			"context":    transcriptContextIcon,
			"compaction": transcriptCompactIcon,
			"shield":     transcriptShieldIcon,
			"goal":       transcriptGoalIcon,
			"check":      transcriptCheckIcon,
			"question":   transcriptQuestionIcon,
		}
		for name, icon := range icons {
			w, h, d := measureRenderedIconOpticalDiameter(t, icon, transcriptGlyphSlot)
			rel := math.Abs(d-baseD) / baseD
			if rel > 0.16 {
				t.Errorf("transcript icon %s rendered %.1f×%.1f (D=%.2f, %.1f%% vs command D=%.2f)", name, w, h, d, rel*100, baseD)
			}
		}
	})

	t.Run("footer", func(t *testing.T) {
		_, _, baseD := measureRenderedIconOpticalDiameter(t, footerCopyIcon, 14)
		for name, icon := range map[string]*n.SVG{
			"check": footerCheckIcon,
			"edit":  footerEditIcon,
			"fork":  footerForkIcon,
		} {
			w, h, d := measureRenderedIconOpticalDiameter(t, icon, 14)
			rel := math.Abs(d-baseD) / baseD
			if rel > 0.16 {
				t.Errorf("footer icon %s rendered %.1f×%.1f (D=%.2f, %.1f%% vs copy D=%.2f)", name, w, h, d, rel*100, baseD)
			}
		}
	})

	t.Run("inline-tag", func(t *testing.T) {
		_, _, baseD := measureRenderedIconOpticalDiameter(t, inlineTagFileIcon, 14)
		for name, icon := range map[string]*n.SVG{
			"skill":       inlineTagSkillIcon,
			"diffComment": inlineTagDiffCommentIcon,
			"goal":        inlineTagGoalIcon,
			"compact":     inlineTagCompactIcon,
		} {
			w, h, d := measureRenderedIconOpticalDiameter(t, icon, 14)
			rel := math.Abs(d-baseD) / baseD
			if rel > 0.16 {
				t.Errorf("inline tag icon %s rendered %.1f×%.1f (D=%.2f, %.1f%% vs file D=%.2f)", name, w, h, d, rel*100, baseD)
			}
		}
	})
}
