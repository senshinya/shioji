package markdown

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var exportCSVIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.5v7.5m0 0-2.8-2.8M8 10l2.8-2.8M2.8 13h10.4"/></svg>`))

// tableState keeps a table's column widths, which only grow while the
// table is being written, so that its columns do not jump as its cells
// fill.
type tableState struct {
	widths     []float32
	seen       bool
	copiedAt   time.Time
	exportedAt time.Time
	scroll     ui.ScrollState
	scrollKey  [2]int
}

func (st *viewState) tableMatrix(i int, base spanStyle, cols int) [][]string {
	d := st.doc
	var rows [][]string
	for r := i + 1; r < d.Block(i).Next; r = d.Block(r).Next {
		row := make([]string, 0, cols)
		k := 0
		for cell := r + 1; cell < d.Block(r).Next; cell = d.Block(cell).Next {
			if k >= cols {
				break
			}
			p := st.para(cell, base)
			var sb strings.Builder
			for _, pc := range p.pieces {
				for _, sp := range pc.spans {
					sb.WriteString(sp.Text)
				}
			}
			row = append(row, strings.TrimSpace(sb.String()))
			k++
		}
		rows = append(rows, row)
	}
	return rows
}

func formatTableTSV(rows [][]string) string {
	var sb strings.Builder
	for r, row := range rows {
		if r > 0 {
			sb.WriteByte('\n')
		}
		for c, cell := range row {
			if c > 0 {
				sb.WriteByte('\t')
			}
			clean := strings.ReplaceAll(strings.ReplaceAll(cell, "\r\n", " "), "\n", " ")
			sb.WriteString(strings.ReplaceAll(clean, "\t", " "))
		}
	}
	return sb.String()
}

func formatTableCSV(rows [][]string) string {
	var sb strings.Builder
	for r, row := range rows {
		if r > 0 {
			sb.WriteByte('\n')
		}
		for c, cell := range row {
			if c > 0 {
				sb.WriteByte(',')
			}
			if strings.ContainsAny(cell, ",\"\n\r") {
				sb.WriteByte('"')
				sb.WriteString(strings.ReplaceAll(cell, "\"", "\"\""))
				sb.WriteByte('"')
			} else {
				sb.WriteString(cell)
			}
		}
	}
	return sb.String()
}

// table builds a table: rows of cells as wide as their column's widest,
// up to Theme.TableMaxColumn, which wrap beyond, scrolling sideways when
// wider than the view.
func (st *viewState) table(c *ui.Context, i int, base spanStyle) ui.Element {
	d := st.doc
	th := &st.th
	b := d.Block(i)
	if st.tables == nil {
		st.tables = map[int]*tableState{}
	}
	ts := st.tables[b.Start]
	if ts == nil {
		ts = &tableState{}
		st.tables[b.Start] = ts
	}
	ts.seen = true
	cols := len(b.Align)
	padX, padY := th.em(th.TableCellPadding[0]), th.em(th.TableCellPadding[1])
	maxW := th.em(th.TableMaxColumn)
	// The widths of the columns, from their cells' text.
	widths := make([]float32, cols)
	if b.Open {
		copy(widths, ts.widths)
	}
	for r := i + 1; r < d.Block(i).Next; r = d.Block(r).Next {
		row := d.Block(r)
		k := 0
		for cell := r + 1; cell < d.Block(r).Next; cell = d.Block(cell).Next {
			if k >= cols {
				break
			}
			s := base
			if row.Header {
				s.weight = th.StrongWeight
			}
			p := st.para(cell, s)
			if !p.measured {
				p.width, p.measured = 0, true
				for _, pc := range p.pieces {
					pw, _ := c.MeasureText(0, pc.spans...)
					p.width += pw
				}
			}
			widths[k] = max(widths[k], min(p.width, maxW)+2*padX+1)
			k++
		}
	}
	ts.widths = append(ts.widths[:0], widths...)
	chromeAlpha := st.blockEntrance(b)
	tableBorder := th.TableBorder.Alpha(chromeAlpha)
	tableHeader := th.TableHeader.Alpha(chromeAlpha)

	wrapper := ui.Column(c).AlignSelf(ui.Stretch).Gap(3)
	return wrapper.Children(func() {
		if !b.Open {
			copied := !ts.copiedAt.IsZero() && c.Now().Sub(ts.copiedAt) < 1500*time.Millisecond
			exported := !ts.exportedAt.IsZero() && c.Now().Sub(ts.exportedAt) < 1500*time.Millisecond
			// Align the rightmost action icon's visible stroke flush with the 768-DIP column right edge.
			ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(2).Transform(ui.Translation(8, 0)).Opacity(chromeAlpha).Children(func() {
				copyTip := "复制表格"
				if copied {
					copyTip = "已复制表格"
				}
				copyBtn := ui.ButtonBase(c.Key("table-copy")).Size(28, 28).Radius(6).Label("复制表格").Tooltip(copyTip)
				if copyBtn.Hovered() {
					copyBtn.Background(th.Text.Alpha(0.08))
				}
				copyBtn.Children(func() {
					icon, ink := copyIcon, th.Muted
					if copied {
						icon, ink = checkIcon, c.Theme().Success
					}
					ui.Icon(c, icon).Size(15, 15).TextColor(ink)
				})
				if copyBtn.Clicked() {
					c.WriteClipboard(formatTableTSV(st.tableMatrix(i, base, cols)))
					ts.copiedAt = c.Now()
					c.After(1500 * time.Millisecond)
				}

				exportTip := "导出 CSV"
				if exported {
					exportTip = "已导出 CSV"
				}
				exportBtn := ui.ButtonBase(c.Key("table-export")).Size(28, 28).Radius(6).Label("导出 CSV").Tooltip(exportTip)
				if exportBtn.Hovered() {
					exportBtn.Background(th.Text.Alpha(0.08))
				}
				exportBtn.Children(func() {
					icon, ink := exportCSVIcon, th.Muted
					if exported {
						icon, ink = checkIcon, c.Theme().Success
					}
					ui.Icon(c, icon).Size(15, 15).TextColor(ink)
				})
				if exportBtn.Clicked() {
					csvText := formatTableCSV(st.tableMatrix(i, base, cols))
					if st.o.TableExportCSV != nil {
						st.o.TableExportCSV(csvText)
					} else {
						c.WriteClipboard(csvText)
					}
					ts.exportedAt = c.Now()
					c.After(1500 * time.Millisecond)
				}
			})
		}
		scroll := ui.ScrollHorizontal(c).TrackScroll(&ts.scroll).AlignSelf(ui.Stretch)
		firstDec := len(st.decorated)
		scroll.Children(func() {
			grid := ui.Column(c).Border(1, tableBorder).Radius(th.em(0.3)).Clip().Shrink(0).Role(ui.RoleTable)
			grid.Children(func() {
				n := 0
				for r := i + 1; r < d.Block(i).Next; r = d.Block(r).Next {
					row := d.Block(r)
					rowEl := ui.Row(c).Role(ui.RoleRow).AlignItems(ui.Stretch)
					rowChrome := chromeAlpha
					if !row.Header && st.fade != nil {
						if a := st.fade(row.Start); a < 1 {
							rowChrome *= a
						}
					}
					rowBorder := th.TableBorder.Alpha(rowChrome)
					if row.Header {
						rowEl.Background(tableHeader)
					} else if n%2 == 1 && th.TableStripe.A > 0 {
						rowEl.Background(th.TableStripe.Alpha(rowChrome))
					}
					if n > 0 {
						rowEl.BorderWidth(1, 0, 0, 0).BorderColor(rowBorder)
					}
					header := row.Header
					rowEl.Children(func() {
						k := 0
						for cell := r + 1; cell < d.Block(r).Next; cell = d.Block(cell).Next {
							if k >= cols {
								break
							}
							s := base
							role := ui.RoleCell
							if header {
								s.weight = th.StrongWeight
								role = ui.RoleColumnHeader
							}
							box := ui.Column(c).Width(widths[k]).Padding(padY, padX).Role(role)
							if k > 0 {
								box.BorderWidth(0, 0, 0, 1).BorderColor(rowBorder)
							}
							align := ui.Start
							switch b.Align[k] {
							case parser.AlignCenter:
								align = ui.Center
							case parser.AlignRight:
								align = ui.End
							}
							box.Children(func() { st.paragraph(c, cell, s).TextAlign(align) })
							k++
						}
					})
					n++
				}
			})
		})
		if st.o.DecorateRange == nil {
			ts.scrollKey = [2]int{}
		} else if len(st.decorated) > firstDec {
			key := [2]int{st.o.DecorateRange.Start, st.o.DecorateRange.End}
			if ts.scrollKey != key {
				decs := slices.Clone(st.decorated[firstDec:])
				scroll.DrawOver(func(p *ui.Painter, _ ui.Rect) {
					if ts.scrollKey == key {
						return
					}
					viewport := ts.scroll.Bounds(c)
					if viewport.W <= 0 {
						return
					}
					for _, dr := range decs {
						if rects := c.Resolve(*dr.handle).TextRangeRects(dr.start, dr.end); len(rects) > 0 {
							r := rects[0]
							ts.scrollKey = key
							delta := float32(0)
							if r.X < viewport.X+8 {
								delta = r.X - viewport.X - 8
							} else if r.X+r.W > viewport.X+viewport.W-8 {
								delta = r.X + r.W - viewport.X - viewport.W + 8
							}
							if delta != 0 {
								ts.scroll.X = max(0, min(ts.scroll.MaxX, ts.scroll.X+delta))
								p.AnimationFrame()
							}
							return
						}
					}
				})
			}
		}
	})
}
