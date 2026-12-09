package markdown

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTableActionsAlignToTableTopRightUnclipped(t *testing.T) {
	t.Run("narrow table", func(t *testing.T) {
		src := "如果生态目标确实是优质，到期后还有这几种情况会卡住：\n\n" +
			"| 情况 | 到期后的结果 |\n" +
			"| --- | --- |\n" +
			"| 异动审批中 | 保留原截止时间，扫描跳过。审批撤回或终止后，继续处理。 |\n"

		var contentRect ui.Rect
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().PaddingX(18).AlignItems(ui.Center).Children(func() {
				content := ui.Column(c).FillWidth().MinWidth(0).MaxWidth(768).ClipX()
				content.Children(func() {
					View(c, src, nil)
				})
				contentRect = content.Bounds()
			})
		}, 900, 500)
		tester.Frame()

		tableInfo, ok := tester.AccessByRole(ui.RoleTable, "")
		if !ok {
			t.Fatal("expected table accessibility node")
		}
		copyInfo, ok := tester.Access("复制表格")
		if !ok {
			t.Fatal("expected copy table button")
		}
		exportInfo, ok := tester.Access("导出 CSV")
		if !ok {
			t.Fatal("expected export CSV button")
		}

		tableRight := tableInfo.Bounds.X + tableInfo.Bounds.W
		exportRight := exportInfo.Bounds.X + exportInfo.Bounds.W
		contentRight := contentRect.X + contentRect.W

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
	})

	t.Run("wide scrolling table", func(t *testing.T) {
		src := "| Column One | Column Two | Column Three | Column Four | Column Five | Column Six | Column Seven | Column Eight |\n" +
			"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
			"| alpha value long text | beta value long text | gamma value long text | delta value long text | epsilon value long text | zeta value long text | eta value long text | theta value long text |\n"

		var contentRect ui.Rect
		var lastState *viewState
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().PaddingX(18).AlignItems(ui.Center).Children(func() {
				content := ui.Column(c).FillWidth().MinWidth(0).MaxWidth(768).ClipX()
				content.Children(func() {
					el := View(c, src, nil)
					if st := ui.Local(el, stateKey{}, func() *viewState { return nil }); st != nil {
						lastState = *st
					}
				})
				contentRect = content.Bounds()
			})
		}, 900, 500)
		tester.Frame()

		tableInfo, ok := tester.AccessByRole(ui.RoleTable, "")
		if !ok {
			t.Fatal("expected table accessibility node")
		}
		exportInfo, ok := tester.Access("导出 CSV")
		if !ok {
			t.Fatal("expected export CSV button")
		}

		contentRight := contentRect.X + contentRect.W
		tableRight := tableInfo.Bounds.X + tableInfo.Bounds.W
		exportRight := exportInfo.Bounds.X + exportInfo.Bounds.W

		if math.Abs(float64(exportRight-contentRight)) > 1 {
			t.Fatalf("expected wide table export button right (%.1f) flush with visible right edge (%.1f)",
				exportRight, contentRight)
		}
		if math.Abs(float64(exportRight-tableRight)) > 1 {
			t.Fatalf("expected export button right (%.1f) flush with clipped table right (%.1f)",
				exportRight, tableRight)
		}
		if math.Abs(float64(exportInfo.Bounds.W-28)) > 0.5 || math.Abs(float64(exportInfo.Bounds.H-28)) > 0.5 {
			t.Fatalf("expected unclipped 28x28 export button at container right edge, got %+v", exportInfo.Bounds)
		}
		var maxX float32
		if lastState != nil {
			for _, ts := range lastState.tables {
				maxX = max(maxX, ts.scroll.MaxX)
			}
		}
		if maxX <= 0 {
			t.Fatalf("expected wide table to remain horizontally scrollable, got MaxX=%.1f", maxX)
		}
	})

	t.Run("streaming table hides actions until finished", func(t *testing.T) {
		src := "| 情况 | 结果 |\n| --- | --- |\n| A | B |"
		streaming := true
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().PaddingX(18).AlignItems(ui.Center).Children(func() {
				ui.Column(c).FillWidth().MinWidth(0).MaxWidth(768).ClipX().Children(func() {
					if streaming {
						Stream(c, src, &Options{Reveal: &Reveal{Unit: AtOnce}})
					} else {
						View(c, src, nil)
					}
				})
			})
		}, 900, 300)
		tester.Frame()
		if _, ok := tester.Access("导出 CSV"); ok {
			t.Fatal("expected table actions hidden while table is still streaming open")
		}
		streaming = false
		tester.Frame()
		if _, ok := tester.Access("导出 CSV"); !ok {
			t.Fatal("expected table actions visible once streaming ends even at EOF")
		}
	})

	t.Run("tiny single column table", func(t *testing.T) {
		src := "| A |\n| - |\n| 1 |\n"

		var contentRect ui.Rect
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().PaddingX(18).AlignItems(ui.Center).Children(func() {
				content := ui.Column(c).FillWidth().MinWidth(0).MaxWidth(768).ClipX()
				content.Children(func() {
					View(c, src, nil)
				})
				contentRect = content.Bounds()
			})
		}, 900, 500)
		tester.Frame()

		copyInfo, ok := tester.Access("复制表格")
		if !ok {
			t.Fatal("expected copy table button")
		}
		exportInfo, ok := tester.Access("导出 CSV")
		if !ok {
			t.Fatal("expected export CSV button")
		}
		if copyInfo.Bounds.X < contentRect.X-0.5 {
			t.Fatalf("expected copy button inside left edge: copy=%+v content=%+v", copyInfo.Bounds, contentRect)
		}
		if math.Abs(float64(copyInfo.Bounds.W-28)) > 0.5 || math.Abs(float64(exportInfo.Bounds.W-28)) > 0.5 {
			t.Fatalf("expected unclipped 28x28 buttons for tiny table: copy=%+v export=%+v", copyInfo.Bounds, exportInfo.Bounds)
		}
	})
}
