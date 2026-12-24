package interactive

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	lang "shioji/internal/intelligentui"
)

func (v *view) barLabels(x lang.Node, size n.Reader[n.Size]) {
	a := x.A
	rows := func() []lang.Row { return v.frame.Get().Tables[a[1].S].Rows }
	category, series, unit := a[2].S, a[3].Strings(), a[4].S
	const limit = 6
	ctx := n.Current()
	// Keep the bounded list for dense plots. A partial set of labels spread
	// across the axis would point at the wrong bars.
	stacked := func() bool {
		list := rows()
		if len(list) > limit {
			return true
		}
		w := size.Get().Width
		if w <= 0 || len(list) == 0 {
			return false
		}
		group := (w - 2*barInset) / float32(len(list))
		slot := group * barGroupWidth / float32(len(series))
		font := s.Of(s.Font(ctx.Theme().Font), s.FontSize(12), s.FontFeatures("tnum"))
		for _, row := range list {
			if n.ShapeText(row[category].String(), font, 0).Width+8 > group {
				return true
			}
			for _, key := range series {
				if n.ShapeText(row[key].String(), font, 0).Width+6 > slot {
					return true
				}
			}
		}
		return false
	}
	buildGroup := func(i int, vertical bool) {
		cell := func(key string) n.Element {
			label := n.Text(func() string {
				list := rows()
				if i >= len(list) {
					return ""
				}
				return list[i][key].String()
			}).Style(s.MinWidth(0), s.FontSize(12), s.FontFeatures("tnum"), s.FixedLineHeight(18))
			changingText(label)
			return label
		}

		var group n.Element
		if vertical {
			group = n.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6))
		} else {
			group = n.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(2))
		}
		if v.live || v.interacted {
			appear(group, i)
		}
		group.Children(func() {
			if vertical {
				cell(category).Style(s.Grow(2), s.Basis(74), s.TextColor(s.Palette.TextMuted))
				for _, key := range series {
					cell(key).Style(s.Grow(1), s.Basis(52), s.TextAlign(s.End))
				}
				return
			}
			n.Row().Style(s.Width(s.Percent(100 * barGroupWidth))).Children(func() {
				for _, key := range series {
					cell(key).Style(s.Grow(1), s.Basis(0), s.TextAlign(s.Center))
				}
			})
			cell(category).Style(s.Width(s.Fill), s.TextAlign(s.Center), s.TextColor(s.Palette.TextMuted))
		})
	}

	n.DynamicOn(func() bool { return len(rows()) > 0 }, func(hasData bool) {
		if !hasData {
			muted(func() string { return "暂无数据" })
			return
		}
		n.DynamicOn(stacked, func(vertical bool) {
			var groups n.Element
			if vertical {
				groups = n.Column().Style(s.Width(s.Fill), s.Gap(5))
			} else {
				groups = n.Row().Style(s.Width(s.Fill), s.Padding(0, barInset))
			}
			groups.Children(func() {
				dataRows(func() int { return min(limit, len(rows())) }, func(i int) {
					buildGroup(i, vertical)
				})
			})
		})

		n.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center), s.Wrap(true), s.Gap(14)).Children(func() {
			for j, key := range series {
				n.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
					n.Box().Style(s.Width(9), s.Height(9), s.Radius(2), s.Background(s.Palette.Text.Alpha(barShade(j, len(series)))))
					muted(func() string { return key })
				})
			}
			if unit != "" {
				muted(func() string { return "· " + unit })
			}
		})
	})
}
