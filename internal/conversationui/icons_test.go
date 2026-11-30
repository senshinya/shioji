package conversationui

import (
	"math"
	"testing"

	"shioji/internal/domain"
)

func TestOpticalNormalizeConvergesAroundCommandBaseline(t *testing.T) {
	cmdW, cmdH, cmdD, cmdStroke := OpticalMetrics(CommandIconPath, TranscriptIconSpec)
	if math.Abs(float64(cmdW-11.40)) > 0.25 || math.Abs(float64(cmdH-11.40)) > 0.25 {
		t.Fatalf("command baseline drifted: got %.2f×%.2f DIP", cmdW, cmdH)
	}
	if math.Abs(float64(cmdD-TranscriptIconSpec.TargetD)) > 0.05 || cmdStroke != TranscriptIconSpec.Stroke {
		t.Fatalf("command baseline optical diameter/stroke unexpected: D=%.2f stroke=%.2f", cmdD, cmdStroke)
	}

	transcriptPaths := map[string]string{
		"tool-group": ToolGroupIconPath,
		"command":    CommandIconPath,
		"git":        GitCommandIconPath,
		"file-read":  FileReadIconPath,
		"file-edit":  FileEditIconPath,
		"search":     SearchIconPath,
		"web":        WebIconPath,
		"mcp":        MCPIconPath,
		"image":      ImageIconPath,
		"wait":       WaitIconPath,
		"agents":     AgentsIconPath,
		"review":     ReviewIconPath,
		"reasoning":  ThinkingIconPath,
		"result":     ToolWrenchIconPath,
		"skill":      SkillIconPath,
		"tasks":      TasksIconPath,
		"context":    ContextIconPath,
		"compaction": CompactIconPath,
		"goal":       GoalIconPath,
		"check":      CheckIconPath,
		"question":   QuestionIconPath,
		"shield":     ShieldIconPath,
	}
	for name, p := range transcriptPaths {
		t.Run("transcript/"+name, func(t *testing.T) {
			if svg := OpticalNormalize(p, TranscriptIconSpec); svg == nil {
				t.Fatalf("nil svg for %s", name)
			}
			w, h, d, stroke := OpticalMetrics(p, TranscriptIconSpec)
			if w > TranscriptIconSpec.MaxW+0.05 || h > TranscriptIconSpec.MaxH+0.05 {
				t.Fatalf("%s exceeded safety clamp: %.2f×%.2f (max %.2f×%.2f)", name, w, h, TranscriptIconSpec.MaxW, TranscriptIconSpec.MaxH)
			}
			delta := math.Abs(float64(d-TranscriptIconSpec.TargetD)) / float64(TranscriptIconSpec.TargetD)
			if delta > 0.08 {
				t.Fatalf("%s optical diameter D=%.2f deviated %.1f%% from target %.2f (box %.2f×%.2f)", name, d, delta*100, TranscriptIconSpec.TargetD, w, h)
			}
			if stroke != TranscriptIconSpec.Stroke {
				t.Fatalf("%s stroke=%g, want %g", name, stroke, TranscriptIconSpec.Stroke)
			}
		})
		t.Run("mobile-transcript/"+name, func(t *testing.T) {
			if svg := OpticalNormalize(p, MobileTranscriptIconSpec); svg == nil {
				t.Fatalf("nil svg for %s", name)
			}
			w, h, d, stroke := OpticalMetrics(p, MobileTranscriptIconSpec)
			if w > MobileTranscriptIconSpec.MaxW+0.05 || h > MobileTranscriptIconSpec.MaxH+0.05 {
				t.Fatalf("mobile %s exceeded safety clamp: %.2f×%.2f (max %.2f×%.2f)", name, w, h, MobileTranscriptIconSpec.MaxW, MobileTranscriptIconSpec.MaxH)
			}
			if w > MobileTranscriptIconSpec.Slot || h > MobileTranscriptIconSpec.Slot {
				t.Fatalf("mobile %s overflows %g DIP slot: %.2f×%.2f", name, MobileTranscriptIconSpec.Slot, w, h)
			}
			delta := math.Abs(float64(d-MobileTranscriptIconSpec.TargetD)) / float64(MobileTranscriptIconSpec.TargetD)
			if delta > 0.08 {
				t.Fatalf("mobile %s optical diameter D=%.2f deviated %.1f%% from target %.2f (box %.2f×%.2f)", name, d, delta*100, MobileTranscriptIconSpec.TargetD, w, h)
			}
			if stroke != MobileTranscriptIconSpec.Stroke {
				t.Fatalf("mobile %s stroke=%g, want %g", name, stroke, MobileTranscriptIconSpec.Stroke)
			}
		})
	}

	footerPaths := map[string]string{
		"copy":  CopyIconPath,
		"check": CheckIconPath,
		"edit":  EditIconPath,
		"fork":  ForkIconPath,
	}
	for name, p := range footerPaths {
		t.Run("footer/"+name, func(t *testing.T) {
			if svg := OpticalNormalize(p, FooterIconSpec); svg == nil {
				t.Fatalf("nil svg for %s", name)
			}
			w, h, d, _ := OpticalMetrics(p, FooterIconSpec)
			if w > FooterIconSpec.MaxW+0.05 || h > FooterIconSpec.MaxH+0.05 {
				t.Fatalf("footer %s exceeded clamp: %.2f×%.2f", name, w, h)
			}
			if math.Abs(float64(d-FooterIconSpec.TargetD))/float64(FooterIconSpec.TargetD) > 0.025 {
				t.Fatalf("footer %s D=%.2f deviated from %.2f", name, d, FooterIconSpec.TargetD)
			}
		})
	}

	inlineTagPaths := map[string]string{
		"file":        FileReadIconPath,
		"skill":       SkillIconPath,
		"diffComment": DiffCommentIconPath,
		"goal":        GoalIconPath,
		"compact":     CompactIconPath,
	}
	for name, p := range inlineTagPaths {
		t.Run("inline-tag/"+name, func(t *testing.T) {
			if svg := OpticalNormalize(p, InlineTagIconSpec); svg == nil {
				t.Fatalf("nil svg for %s", name)
			}
			w, h, d, _ := OpticalMetrics(p, InlineTagIconSpec)
			if w > InlineTagIconSpec.MaxW+0.05 || h > InlineTagIconSpec.MaxH+0.05 {
				t.Fatalf("inline-tag %s exceeded clamp: %.2f×%.2f", name, w, h)
			}
			if math.Abs(float64(d-InlineTagIconSpec.TargetD))/float64(InlineTagIconSpec.TargetD) > 0.025 {
				t.Fatalf("inline-tag %s D=%.2f deviated from %.2f", name, d, InlineTagIconSpec.TargetD)
			}
		})
	}
}

func TestTightPathBoundsIgnoresBezierControlHull(t *testing.T) {
	// Diagonal wrench arcs and brain cubic lobes have control points outside
	// the visible curve; tightPathBounds must measure the curve itself so
	// curved icons are not shrunk below straight-line icons like >_.
	_, _, ww, wh := tightPathBounds(ToolWrenchIconPath)
	if math.Abs(ww-12.87) > 0.1 || math.Abs(wh-12.87) > 0.1 {
		t.Fatalf("wrench tight bounds unexpected: %.2f×%.2f, want ~12.87×12.87", ww, wh)
	}
	_, _, bw, bh := tightPathBounds(ThinkingIconPath)
	if math.Abs(bw-13.94) > 0.1 || math.Abs(bh-12.10) > 0.1 {
		t.Fatalf("thinking brain tight bounds unexpected: %.2f×%.2f, want ~13.94×12.10", bw, bh)
	}
}

func TestActivityIconPathSemantics(t *testing.T) {
	cases := map[string]string{
		"command":                            CommandIconPath,
		"file-read":                          FileReadIconPath,
		"files":                              FileReadIconPath,
		"file-edit":                          FileEditIconPath,
		"search":                             SearchIconPath,
		"web":                                WebIconPath,
		"mcp":                                MCPIconPath,
		"image":                              ImageIconPath,
		"wait":                               WaitIconPath,
		"agents":                             AgentsIconPath,
		"review":                             ReviewIconPath,
		"reasoning":                          ThinkingIconPath,
		"skill":                              SkillIconPath,
		"tasks":                              TasksIconPath,
		"context":                            ContextIconPath,
		"compaction":                         CompactIconPath,
		"result":                             ToolWrenchIconPath,
		"":                                   ToolWrenchIconPath,
		domain.GoalContinuationPresentation:  GoalIconPath,
		domain.WorkContinuationPresentation:  AgentsIconPath,
		domain.AutomaticApprovalPresentation: ShieldIconPath,
	}
	for presentation, want := range cases {
		if got := ActivityIconPath(presentation); got != want {
			t.Errorf("ActivityIconPath(%q) = %q, want %q", presentation, got, want)
		}
	}
}

func TestToolTitleSupportsFileEditAndFileRead(t *testing.T) {
	for _, presentation := range []string{"files", "file-edit", "file-read"} {
		title, inline := ToolTitle(domain.Item{
			Kind:         "tool",
			Presentation: presentation,
			Name:         "Edit",
			Files:        []domain.FileChange{{Path: "/repo/internal/ui/typography.go", Kind: "update"}},
		})
		if title != "编辑 typography.go" || inline != "/repo/internal/ui/typography.go" {
			t.Fatalf("presentation=%q: got (%q, %q)", presentation, title, inline)
		}
	}
}
