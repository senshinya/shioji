package markdown

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var exportCSVIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.5v7.5m0 0-2.8-2.8M8 10l2.8-2.8M2.8 13h10.4"/></svg>`))

// tableState keeps a table's column widths, which only grow while the
// table is being written, so that its columns do not jump as its cells
// fill, and the widths of its cells' text, by the cells' rows.
type tableState struct {
	widths *ui.Signal[[]float32]
	aligns []parser.Align
	cells  map[*blockRow]cellWidth
	// buf is where a sync measures the widths.
	buf []float32
	// chromeAlpha fades the table chrome (borders, header background, actions)
	// when a paragraph turns into a table without dipping already-visible text.
	chromeAlpha *ui.Signal[float32]
	// open hides the action toolbar while the table is still streaming open.
	open     *ui.Signal[bool]
	copied   *ui.Signal[bool]
	exported *ui.Signal[bool]
	scroll   *ui.ScrollState
}

// cellWidth is the width of a cell's text as it was at a revision.
type cellWidth struct {
	doc   *parser.Document
	rev   uint32
	end   int
	width float32
}

func tableMatrix(r *blockRow) [][]string {
	rowList := r.kids.Peek()
	rows := make([][]string, 0, len(rowList))
	for _, row := range rowList {
		cellList := row.kids.Peek()
		vals := make([]string, 0, len(cellList))
		for _, cell := range cellList {
			text := ""
			if cell.plain != nil {
				text = strings.TrimSpace(cell.plain.Peek())
			}
			vals = append(vals, text)
		}
		rows = append(rows, vals)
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

// syncTable makes a table's rows and cells follow it, and its columns'
// widths their cells': as wide as their widest, up to
// Theme.TableMaxColumn, beyond which they wrap.
func (st *viewState) syncTable(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	ts := r.tab
	if ts == nil {
		ts = &tableState{
			widths:      ui.NewSignalFunc[[]float32](nil, slices.Equal),
			cells:       map[*blockRow]cellWidth{},
			chromeAlpha: ui.NewSignal(float32(1)),
			open:        ui.NewSignal(false),
			copied:      ui.NewSignal(false),
			exported:    ui.NewSignal(false),
			scroll:      ui.NewScrollState(),
		}
		r.tab = ts
	}
	chromeAlpha := st.blockEntrance(r, b)
	ts.chromeAlpha.Set(chromeAlpha)
	ts.open.Set(b.Open && d.Streaming())
	ts.aligns = b.Align
	cols := len(b.Align)
	padX := th.em(th.TableCellPadding[0])
	maxW := th.em(th.TableMaxColumn)
	// The widths are measured in the table's buffer, and become the
	// columns' only as they change.
	widths := slices.Grow(ts.buf[:0], cols)[:cols]
	clear(widths)
	if b.Open {
		copy(widths, ts.widths.Peek())
	}
	ts.buf = widths
	rows := st.kidsOf(r)
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		row := st.rowOf(r, k)
		if row.number == nil {
			row.number = ui.NewSignal(0)
		}
		row.number.Set(rows.n)
		rb := d.Block(k)
		rowChrome := chromeAlpha
		if !rb.Header && st.fade != nil {
			if a := st.fade(rb.Start); a < 1 {
				rowChrome *= a
			}
		}
		row.alpha.Set(rowChrome)
		s := base
		if rb.Header {
			s.weight = th.StrongWeight
		}
		cells := st.kidsOf(row)
		for cell := k + 1; cell < rb.Next && cells.n < cols; cell = d.Block(cell).Next {
			cr := st.rowOf(row, cell)
			if cr.number == nil {
				cr.number, cr.plain = ui.NewSignal(0), ui.NewSignal("")
			}
			cr.number.Set(cells.n)
			built := st.syncPara(cr, cell, s)
			cb := d.Block(cell)
			cw, ok := ts.cells[cr]
			if !ok || cw.doc != d || built && (cw.rev != cb.Revision() || cw.end != cb.End || cb.Healed() || !cr.para.fading) {
				// As wide as what the cell shows: its spans, code in its
				// own font, and its objects.
				cw = cellWidth{d, cb.Revision(), cb.End, st.measure(&cr.para, s)}
				ts.cells[cr] = cw
			}
			k := cells.n
			widths[k] = max(widths[k], min(cw.width, maxW)+2*padX+1)
			cells.add(cr)
		}
		st.setKids(row, &cells)
		rows.add(row)
	}
	st.setKids(r, &rows)
	for cr := range ts.cells {
		if cr.pass != st.pass {
			delete(ts.cells, cr)
		}
	}
	if !slices.Equal(widths, ts.widths.Peek()) {
		ts.widths.Set(slices.Clone(widths))
	}
}

// measure returns the width of paragraph p in base style s, on one line.
func (st *viewState) measure(p *para, s spanStyle) float32 {
	th := &st.th
	spans := p.spans
	if len(p.objects) > 0 {
		// An object is as wide as it draws.
		spans = slices.Clone(spans)
		for _, pc := range p.pieces {
			if pc.obj > 0 {
				spans[pc.end-1].ObjectWidth = p.objects[pc.obj-1].w
			}
		}
	}
	l := st.c.ShapeRichText(spans, style.Of(style.Font(th.Font), style.FontSize(th.FontSize), style.FontWeight(s.weight)), 0)
	return l.Width
}

// table makes a table: action toolbar above completed tables, rows of cells as
// wide as their columns, scrolling sideways when wider than the view.
func (st *viewState) table(r *blockRow) {
	c := st.c
	th := &st.th
	ts := r.tab
	padX, padY := th.em(th.TableCellPadding[0]), th.em(th.TableCellPadding[1])
	border := th.TableBorder

	var cancelCopy, cancelExport func()
	ui.OnCleanup(func() {
		if cancelCopy != nil {
			cancelCopy()
		}
		if cancelExport != nil {
			cancelExport()
		}
	})

	wrapper := ui.Column().Style(style.AlignSelf(style.Start), style.MaxWidth(style.Percent(100)), style.Gap(3))
	wrapper.Children(func() {
		ui.Show(func() bool { return !ts.open.Get() }, func() {
			ui.Row().Style(style.Dynamic(func() style.Attr {
				s := style.Of(style.Justify(style.End), style.Align(style.Center), style.Gap(2))
				if a := ts.chromeAlpha.Get(); a < 1 {
					s = style.Of(s, style.Opacity(a))
				}
				return s
			})).Children(func() {
				copyBtn := ui.Row().Style(style.Width(28), style.Height(28), style.Align(style.Center), style.Justify(style.Center),
					style.Radius(6), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(th.Text.Alpha(0.08)))).
					Role(ui.RoleButton).Label("复制表格").Tooltip(func() string {
					if ts.copied.Get() {
						return "已复制表格"
					}
					return "复制表格"
				}).Focusable()
				copyBtn.OnClick(func() {
					c.WriteClipboard(formatTableTSV(tableMatrix(r)))
					ts.copied.Set(true)
					if cancelCopy != nil {
						cancelCopy()
					}
					cancelCopy = c.After(1500*time.Millisecond, func() { ts.copied.Set(false) })
				})
				copyBtn.Children(func() {
					ui.Show(ts.copied, func() {
						ui.Icon(checkIcon).Style(style.Width(15), style.Height(15), style.TextColor(style.Palette.Success))
					}, func() {
						ui.Icon(copyIcon).Style(style.Width(15), style.Height(15), style.TextColor(th.Muted))
					})
				})

				exportBtn := ui.Row().Style(style.Width(28), style.Height(28), style.Align(style.Center), style.Justify(style.Center),
					style.Radius(6), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(th.Text.Alpha(0.08)))).
					Role(ui.RoleButton).Label("导出 CSV").Tooltip(func() string {
					if ts.exported.Get() {
						return "已导出 CSV"
					}
					return "导出 CSV"
				}).Focusable()
				exportBtn.OnClick(func() {
					csvText := formatTableCSV(tableMatrix(r))
					if st.o.TableExportCSV != nil {
						st.o.TableExportCSV(csvText)
					} else {
						c.WriteClipboard(csvText)
					}
					ts.exported.Set(true)
					if cancelExport != nil {
						cancelExport()
					}
					cancelExport = c.After(1500*time.Millisecond, func() { ts.exported.Set(false) })
				})
				exportBtn.Children(func() {
					ui.Show(ts.exported, func() {
						ui.Icon(checkIcon).Style(style.Width(15), style.Height(15), style.TextColor(style.Palette.Success))
					}, func() {
						ui.Icon(exportCSVIcon).Style(style.Width(15), style.Height(15), style.TextColor(th.Muted))
					})
				})
			})
		})

		scroll := ui.Column().Style(style.Overflow(style.ScrollX), style.Align(style.Start), style.AlignSelf(style.Stretch), style.MinWidth(0)).TrackScroll(ts.scroll)
		scroll.Children(func() {
			grid := ui.Column().Style(style.Dynamic(func() style.Attr {
				return style.Of(style.BorderWidth(1), style.BorderColor(border.Alpha(ts.chromeAlpha.Get())),
					style.Radius(th.em(0.3)), style.Overflow(style.Clip), style.NoShrink(true))
			})).Role(ui.RoleTable)
			grid.Children(func() {
				ui.For(r.kids, rowKey, func(row *blockRow) {
					header := row.key.header
					el := ui.Row().Role(ui.RoleRow).Style(style.Dynamic(func() style.Attr {
						a := row.alpha.Get()
						s := style.Align(style.Stretch)
						if header {
							s = style.Of(s, style.Background(th.TableHeader.Alpha(ts.chromeAlpha.Get())))
						} else if row.number.Get()%2 == 1 && th.TableStripe.IsSet() {
							// Every other row after the header.
							s = style.Of(s, style.Background(th.TableStripe.Alpha(a)))
						}
						return s
					}))
					el.Draw(func(p *ui.Painter, b ui.Rect) {
						if row.number.Peek() > 0 {
							p.Fill(ui.Rect{X: b.X, Y: b.Y, W: b.W, H: 1}, border.Alpha(row.alpha.Peek()), 0)
						}
					})
					ui.Watch(row.alpha.Get, func(float32, float32) { el.Repaint() })
					el.Children(func() {
						ui.For(row.kids, rowKey, func(cell *blockRow) {
							role := ui.RoleCell
							if header {
								role = ui.RoleColumnHeader
							}
							box := ui.Column().Role(role).Style(style.Dynamic(func() style.Attr {
								k := cell.number.Get()
								s := style.Of(style.Padding(padY, padX), style.NoShrink(true))
								if w := ts.widths.Get(); k < len(w) {
									s = style.Of(s, style.Width(w[k]))
								}
								return s
							}))
							box.Label(cell.plain)
							box.Draw(func(p *ui.Painter, b ui.Rect) {
								if cell.number.Peek() > 0 {
									p.Fill(ui.Rect{X: b.X, Y: b.Y, W: 1, H: b.H}, border.Alpha(row.alpha.Peek()), 0)
								}
							})
							ui.Watch(row.alpha.Get, func(float32, float32) { box.Repaint() })
							box.Children(func() {
								align := style.Start
								if k := cell.number.Peek(); k < len(ts.aligns) {
									switch ts.aligns[k] {
									case parser.AlignCenter:
										align = style.Center
									case parser.AlignRight:
										align = style.End
									}
								}
								s := style.TextAlign(align)
								if header {
									s = style.Of(s, style.FontWeight(th.StrongWeight))
								}
								st.text(cell, s)
							})
						})
					})
				})
			})
		})
	})
}

// spansText returns the text of spans.
func spansText(spans []ui.Span) string {
	n := 0
	for _, s := range spans {
		n += len(s.Text)
	}
	b := make([]byte, 0, n)
	for _, s := range spans {
		b = append(b, s.Text...)
	}
	return string(b)
}
