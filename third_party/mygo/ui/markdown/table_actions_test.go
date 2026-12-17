package markdown

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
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

func TestTableActionsAlignToTableTopRightUnclipped(t *testing.T) {
	t.Run("narrow table", func(t *testing.T) {
		src := "如果生态目标确实是优质，到期后还有这几种情况会卡住：\n\n" +
			"| 情况 | 到期后的结果 |\n" +
			"| --- | --- |\n" +
			"| 异动审批中 | 保留原截止时间，扫描跳过。审批撤回或终止后，继续处理。 |\n"

		var content ui.Element
		tester := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(0, 18), style.Align(style.Center)).Children(func() {
				content = ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.MaxWidth(768), style.Overflow(style.Clip))
				content.Children(func() {
					View(src, nil)
				})
			})
		}, 900, 500)
		defer tester.Close()
		tester.Frame()
		contentRect := content.Bounds()

		tableInfo, ok := findAccessNode(tester, ui.RoleTable, "")
		if !ok {
			t.Fatal("expected table accessibility node")
		}
		copyInfo, ok := findAccessNode(tester, 0, "复制表格")
		if !ok {
			t.Fatal("expected copy table button")
		}
		exportInfo, ok := findAccessNode(tester, 0, "导出 CSV")
		if !ok {
			t.Fatal("expected export CSV button")
		}

		tableRight := tableInfo.Bounds.X + tableInfo.Bounds.W
		exportRight := exportInfo.Bounds.X + exportInfo.Bounds.W
		contentRight := float64(contentRect.X + contentRect.W)

		if tableRight >= contentRight-40 {
			t.Fatalf("expected narrow table (< content width): tableRight=%.1f contentRight=%.1f", tableRight, contentRight)
		}
		if math.Abs(float64(exportRight-tableRight)) > 1 {
			t.Fatalf("expected export button right (%.1f) flush with table right (%.1f), not content right (%.1f)",
				exportRight, tableRight, contentRight)
		}
		if math.Abs(float64(exportInfo.Bounds.W-28)) > 0.5 || math.Abs(float64(exportInfo.Bounds.H-28)) > 0.5 {
			t.Fatalf("expected unclipped 28x28 export button, got %+v", exportInfo.Bounds)
		}
		if math.Abs(float64(copyInfo.Bounds.W-28)) > 0.5 || math.Abs(float64(copyInfo.Bounds.H-28)) > 0.5 {
			t.Fatalf("expected unclipped 28x28 copy button, got %+v", copyInfo.Bounds)
		}
		if math.Abs(float64((copyInfo.Bounds.X+copyInfo.Bounds.W+2)-exportInfo.Bounds.X)) > 0.5 {
			t.Fatalf("expected copy button 2 DIP left of export button: copy=%+v export=%+v", copyInfo.Bounds, exportInfo.Bounds)
		}
		if exportInfo.Bounds.Y+exportInfo.Bounds.H > tableInfo.Bounds.Y+0.5 {
			t.Fatalf("expected action row above table: export=%+v table=%+v", exportInfo.Bounds, tableInfo.Bounds)
		}
		assertCleanReactive(t, tester)
	})

	t.Run("wide scrolling table", func(t *testing.T) {
		src := "| Column One | Column Two | Column Three | Column Four | Column Five | Column Six | Column Seven | Column Eight |\n" +
			"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
			"| alpha value long text | beta value long text | gamma value long text | delta value long text | epsilon value long text | zeta value long text | eta value long text | theta value long text |\n"

		var content ui.Element
		var md *ViewElement
		tester := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(0, 18), style.Align(style.Center)).Children(func() {
				content = ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.MaxWidth(768), style.Overflow(style.Clip))
				content.Children(func() {
					md = View(src, nil)
				})
			})
		}, 900, 500)
		defer tester.Close()
		tester.Frame()
		contentRect := content.Bounds()

		tableInfo, ok := findAccessNode(tester, ui.RoleTable, "")
		if !ok {
			t.Fatal("expected table accessibility node")
		}
		exportInfo, ok := findAccessNode(tester, 0, "导出 CSV")
		if !ok {
			t.Fatal("expected export CSV button")
		}

		contentRight := float64(contentRect.X + contentRect.W)
		tableRight := tableInfo.Bounds.X + tableInfo.Bounds.W
		clippedTableRight := min(tableRight, contentRight)
		exportRight := exportInfo.Bounds.X + exportInfo.Bounds.W

		if tableRight <= contentRight+10 {
			t.Fatalf("expected wide table to overflow container: tableRight=%.1f contentRight=%.1f", tableRight, contentRight)
		}
		if math.Abs(float64(exportRight-contentRight)) > 1 {
			t.Fatalf("expected wide table export button right (%.1f) flush with visible right edge (%.1f)",
				exportRight, contentRight)
		}
		if math.Abs(float64(exportRight-clippedTableRight)) > 1 {
			t.Fatalf("expected export button right (%.1f) flush with clipped table right (%.1f)",
				exportRight, clippedTableRight)
		}
		if math.Abs(float64(exportInfo.Bounds.W-28)) > 0.5 || math.Abs(float64(exportInfo.Bounds.H-28)) > 0.5 {
			t.Fatalf("expected unclipped 28x28 export button at container right edge, got %+v", exportInfo.Bounds)
		}
		var maxX float32
		if md != nil && md.st != nil {
			for _, row := range md.st.root.kids.Peek() {
				if row.key.kind == parser.Table && row.tab != nil && row.tab.scroll != nil {
					maxX = max(maxX, row.tab.scroll.MaxX())
				}
			}
		}
		if maxX <= 0 {
			t.Fatalf("expected wide table to remain horizontally scrollable, got MaxX=%.1f", maxX)
		}
		assertCleanReactive(t, tester)
	})

	t.Run("streaming table enables actions without moving the table or scroll limit", func(t *testing.T) {
		src := "| 情况 | 结果 |\n| --- | --- |\n| A | B |\n| C | D |\n| E | F |"
		done := ui.NewSignal(false)
		scroll := ui.NewScrollState()
		tester := ui.NewTester(func() {
			ui.Column().Style(style.Height(100), style.Overflow(style.Scroll)).TrackScroll(scroll).Children(func() {
				Stream(src, done, &Options{Reveal: &Reveal{Unit: AtOnce}})
			})
		}, 360, 300)
		defer tester.Close()
		checkActions := func(disabled bool) {
			t.Helper()
			for _, label := range []string{"复制表格", "导出 CSV"} {
				btn, ok := findAccessNode(tester, ui.RoleButton, label)
				if !ok || (btn.States&platform.AccessDisabled != 0) != disabled {
					t.Errorf("%s visible=%v states=%v, want visible and disabled=%v", label, ok, btn.States, disabled)
				}
			}
		}
		tester.Frame()
		before, ok := findAccessNode(tester, ui.RoleTable, "")
		limit := scroll.MaxY()
		if !ok || limit <= 0 {
			t.Fatal("expected a streaming table taller than the viewport")
		}
		checkActions(true)
		done.Set(true)
		tester.Frame()
		checkActions(false)
		after, ok := findAccessNode(tester, ui.RoleTable, "")
		if !ok || before.Bounds != after.Bounds || scroll.MaxY() != limit {
			t.Fatalf("finishing table changed bounds %v -> %v, scroll limit %.2f -> %.2f", before.Bounds, after.Bounds, limit, scroll.MaxY())
		}
		assertCleanReactive(t, tester)
	})

	t.Run("tiny single column table", func(t *testing.T) {
		src := "| A |\n| - |\n| 1 |\n"

		var content ui.Element
		tester := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(0, 18), style.Align(style.Center)).Children(func() {
				content = ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.MaxWidth(768), style.Overflow(style.Clip))
				content.Children(func() {
					View(src, nil)
				})
			})
		}, 900, 500)
		defer tester.Close()
		tester.Frame()
		contentRect := content.Bounds()

		copyInfo, ok := findAccessNode(tester, 0, "复制表格")
		if !ok {
			t.Fatal("expected copy table button")
		}
		exportInfo, ok := findAccessNode(tester, 0, "导出 CSV")
		if !ok {
			t.Fatal("expected export CSV button")
		}
		if copyInfo.Bounds.X < float64(contentRect.X)-0.5 {
			t.Fatalf("expected copy button inside left edge: copy=%+v content=%+v", copyInfo.Bounds, contentRect)
		}
		if math.Abs(float64(copyInfo.Bounds.W-28)) > 0.5 || math.Abs(float64(exportInfo.Bounds.W-28)) > 0.5 {
			t.Fatalf("expected unclipped 28x28 buttons for tiny table: copy=%+v export=%+v", copyInfo.Bounds, exportInfo.Bounds)
		}
		assertCleanReactive(t, tester)
	})

	t.Run("copy TSV and export CSV callbacks", func(t *testing.T) {
		src := "| Name | Note |\n| --- | --- |\n| Alpha | \"hello, world\" |\n"
		var exportedCSV string
		tester := ui.NewTester(func() {
			View(src, &Options{
				TableExportCSV: func(csv string) { exportedCSV = csv },
			})
		}, 600, 300)
		defer tester.Close()
		tester.Frame()

		if err := tester.Click("导出 CSV"); err != nil {
			t.Fatalf("click export CSV: %v", err)
		}
		wantCSV := "Name,Note\nAlpha,\"\"\"hello, world\"\"\""
		if exportedCSV != wantCSV {
			t.Fatalf("exported CSV = %q, want %q", exportedCSV, wantCSV)
		}
		if err := tester.Click("复制表格"); err != nil {
			t.Fatalf("click copy table: %v", err)
		}
		assertCleanReactive(t, tester)
	})
}
