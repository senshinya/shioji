package markdown

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func findAccessNode(tt *ui.Tester, role ui.AccessRole, label string) (platform.AccessNode, bool) {
	tree := tt.Access()
	if tree == nil {
		return platform.AccessNode{}, false
	}
	for _, n := range tree.Nodes {
		if role != 0 && n.Role != role {
			continue
		}
		if label != "" && n.Label != label {
			continue
		}
		return n, true
	}
	return platform.AccessNode{}, false
}

func TestTableParagraphSpacing(t *testing.T) {
	const before, after = "表格前的正文。", "表格后的正文。"
	const src = before + "\n\n| 设备 | 连接 |\n| --- | --- |\n| MBP | SSH |\n\n" + after
	for _, width := range []int{96, 600} {
		tt := ui.NewTester(func() {
			View(src, &Options{Theme: &Theme{FontSize: 14, BlockSpacing: 8.0 / 14}})
		}, float32(width), 400)
		tt.Frame()
		top, ok1 := tt.Find(before)
		bottom, ok2 := tt.Find(after)
		table, ok3 := findAccessNode(tt, ui.RoleTable, "")
		if !ok1 || !ok2 || !ok3 {
			t.Fatalf("missing prose or table at width %d: %v", width, tt.Texts())
		}
		above := table.Bounds.Y - float64(top.Y+top.H)
		below := float64(bottom.Y) - (table.Bounds.Y + table.Bounds.H)
		if math.Abs(above-8) > 0.5 || math.Abs(below-8) > 0.5 {
			t.Errorf("width %d: gaps above and below table = %.2f, %.2f, want 8 DIP each", width, above, below)
		}
		if tt.HasText("复制表格") || tt.HasText("导出 CSV") {
			t.Error("unexpected table toolbar")
		}
		assertCleanReactive(t, tt)
		tt.Close()
	}
}

func TestStreamingTableKeepsBoundsAndScrollLimit(t *testing.T) {
	const src = "| 情况 | 结果 |\n| --- | --- |\n| A | B |\n| C | D |\n| E | F |"
	done := ui.NewSignal(false)
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Height(100), style.Overflow(style.Scroll)).TrackScroll(scroll).Children(func() {
			Stream(src, done, &Options{Reveal: &Reveal{Unit: AtOnce}})
		})
	}, 360, 300)
	defer tt.Close()
	tt.Frame()
	before, ok := findAccessNode(tt, ui.RoleTable, "")
	limit := scroll.MaxY()
	if !ok || limit <= 0 {
		t.Fatal("expected a streaming table taller than the viewport")
	}
	if _, ok := findAccessNode(tt, ui.RoleButton, ""); ok {
		t.Error("unexpected button above streaming table")
	}
	done.Set(true)
	tt.Frame()
	after, ok := findAccessNode(tt, ui.RoleTable, "")
	if !ok || before.Bounds != after.Bounds || scroll.MaxY() != limit {
		t.Fatalf("finishing table changed bounds %v -> %v, scroll limit %.2f -> %.2f", before.Bounds, after.Bounds, limit, scroll.MaxY())
	}
	assertCleanReactive(t, tt)
}
