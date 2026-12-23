package interactive

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	lang "shioji/internal/intelligentui"
)

func muted(fn func() string) n.Element {
	return n.Text(fn).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
}
func button(label string, primary bool, action func()) n.Element {
	b := n.ButtonBase().Label(label).Style(s.MinHeight(30), s.Padding(5, 10), s.Radius(7), s.Background(s.Palette.Text.Alpha(.06)), s.Hover(s.Background(s.Palette.Text.Alpha(.12)))).OnClick(action)
	color := s.Palette.Text
	if primary {
		b.Style(s.Background(s.Palette.Text), s.Hover(s.Background(s.Palette.Text.Alpha(.86))))
		color = s.Palette.Background
	}
	b.Children(func() { n.Text(label).Style(s.TextColor(color), s.FontSize(13)).Unselectable() })
	return b
}
func (v *view) hit() int {
	if v.host.Mobile {
		return 48
	}
	return 30
}
func (v *view) edit(key string, x lang.Value) {
	f := v.frame.Peek()
	if f == nil {
		return
	}
	owner := f.Nodes[f.Owners[key]]
	if !owner.Accept(x) {
		return
	}
	v.interacted = true
	v.state.Values[key] = x
	v.notice.Set("")
	v.send()
}
func (v *view) node(id string, cell bool, gap float32) {
	n.DynamicOn(func() string {
		f := v.frame.Get()
		if f == nil {
			return ""
		}
		if f.Errors[id] != "" {
			return "error"
		}
		return f.Nodes[id].Op
	}, func(op string) {
		if op == "" {
			return
		}
		if op == "error" {
			label := muted(func() string { return "此项暂不可用" }).Style(s.MarginTop(gap))
			if v.live {
				appear(label, 0)
			}
			return
		}
		x := v.frame.Peek().Nodes[id]
		build := func() {
			box := n.Column().Key(id).Style(s.Gap(7), s.MinWidth(0), s.Width(s.Fill), s.MarginTop(gap))
			if v.live && id != "root" && (len(x.Layout()) == 0 || op == "Drawing" || op == "Flow" || op == "Tabs" || op == "Disclosure" || op == "Popover") {
				appear(box, 0)
			}
			box.Children(func() { v.render(x, box) })
		}
		// Include the preceding gap in the measured entrance. A late block
		// above an existing sibling must move it by the same amount as the clip.
		if !cell && v.live && (op == "Grid" || op == "Row" || op == "Flow" || op == "Chart" || op == "Table" || op == "Drawing" || op == "LineChart") {
			v.panel(nil, build)
		} else {
			build()
		}
	})
}

// Measure a whole grid row, not the sum of its parallel cells. Forward
// its actual motion so the outer streaming clip follows on the same frame.
func (v *view) panel(visible func() bool, build func()) *conversationui.ContentHeight {
	frame := n.Column().Style(s.Width(s.Fill), s.Overflow(s.Clip))
	outer := conversationui.CurrentContentHeight()
	anim := n.Animation{Duration: 340 * time.Millisecond, Ease: smooth}
	if visible != nil {
		anim.Duration = 220 * time.Millisecond
	}
	initiallyOpen := visible != nil && n.Untrack(visible)
	ch := conversationui.AnimatedContentHeightWith(frame, visible, initiallyOpen, func() *n.Animation { return &anim }, build)
	if outer == nil && v.host.reply != nil {
		ch.OnDelta(v.host.reply.AddChildDelta)
	}
	return ch
}

func (v *view) render(x lang.Node, box n.Element) {
	a := x.A
	val := func() lang.Value { return v.frame.Get().Values[x.State()] }
	switch x.Op {
	case "Column", "Stack", "Card", "Form":
		box.Style(s.Gap(0))
		if x.Op == "Card" {
			box.Style(s.Padding(12), s.Radius(10), s.Background(s.Palette.Text.Alpha(.04)))
		}
		var gap float32
		for _, ref := range x.Layout() {
			v.node(ref.S, false, gap)
			gap = 12
		}
	case "Grid", "Row":
		width := box.Size()
		n.DynamicOn(func() int {
			w := int(width.Get().Width)
			// Zero is the unmeasured first pass, not a one-column window.
			if w <= 0 {
				return 0
			}
			if x.Op == "Grid" {
				return max(1, min(a[1].Int(), (w+12)/(a[2].Int()+12)))
			}
			if w < 410 && v.host.Mobile || w < 100*len(x.Layout()) {
				return 1
			}
			return len(x.Layout())
		}, func(cols int) {
			if cols == 0 {
				return
			}
			// Columns mount in a separate pass once the box has a width.
			if !v.live && !v.interacted && v.host.OnHistoryLayout != nil {
				v.host.OnHistoryLayout()
			}
			refs := x.Layout()
			for i := 0; i < len(refs); i += cols {
				// Top alignment keeps previously rendered cells anchored when
				// a taller sibling resolves later.
				n.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start)).Children(func() {
					// Reserve every declared column even before its content arrives.
					for _, ref := range refs[i:min(len(refs), i+cols)] {
						n.Column().Style(s.MinWidth(0), s.Basis(0), s.Grow(1)).Children(func() { v.node(ref.S, true, 0) })
					}
				})
			}
		})
	case "Text", "Heading":
		t := n.Text(a[0].S).Style(s.Width(s.Fill), s.FontSize(14))
		if x.Op == "Heading" {
			t.Style(s.FontWeight(600))
		}
	case "Badge", "Format":
		changingText(n.Text(func() string { return v.frame.Get().ValuesByID[x.ID].String() }).Style(s.Width(s.Fill), s.FontSize(13)))
	case "Stat":
		muted(func() string { return a[0].S })
		stat := n.Text(func() string {
			value := v.frame.Get().ValuesByID[x.ID]
			if value.Kind != 'n' {
				return value.String()
			}
			return lang.Display(math.Round(value.N*10)/10) + " " + a[2].S
		}).Style(s.FontSize(21), s.FontWeight(600), s.FontFeatures("tnum"))
		if !n.Untrack(n.Current().Preferences).ReduceMotion {
			stat.ContentTransition(n.ContentTransition{Numeric: true, Animation: n.Animation{Duration: 150 * time.Millisecond, Ease: n.EaseOut}})
		}
	case "Slider":
		key := x.State()
		slider := n.NewSignal(val().N)
		n.Watch(func() float64 { return val().N }, func(y, _ float64) { slider.Set(y) })
		n.Text(func() string { return a[4].S + "　" + lang.Display(slider.Get()) }).Style(s.FontSize(13))
		ctx := n.Current()
		n.Themed(func() *n.Theme {
			t := ctx.Theme()
			return t.WithAccent(t.Text)
		}).Style(s.Width(s.Fill)).Children(func() {
			track := n.StepSlider(slider, a[1].N, a[2].N, 1).Label(a[4].S).Style(s.Width(s.Fill), s.MinHeight(v.hit())).OnChange(func() { v.edit(key, lang.Number(slider.Peek())) })
			// The caption crosses the reply clip first. Leave time for the
			// track itself to become visible before its entrance finishes.
			if v.live {
				appear(track, 4)
			}
		})
	case "NumberInput", "NumberField", "TextInput", "DateInput":
		key, label := a[0].S, a[1].S
		numeric := x.Op == "NumberInput" || x.Op == "NumberField"
		if x.Op == "NumberInput" {
			label = a[4].S
		} else if x.Op == "DateInput" {
			label = a[2].S
		}
		current := func() string {
			f := v.frame.Get()
			if y, ok := f.Values[key]; ok {
				return y.String()
			}
			return ""
		}
		input := n.NewSignal(current())
		bad := n.NewSignal(false)
		restore := func(y string) { input.Set(y); bad.Set(false); delete(v.invalid, x.ID) }
		n.Watch(current, func(y, _ string) { restore(y) })
		n.Watch(v.reset.Get, func(_, _ int) { restore(current()) })
		muted(func() string { return label })
		field := n.TextInput(input)
		field.Label(label).Style(s.Width(s.Fill), s.MinHeight(v.hit()))
		field.OnChange(func() {
			str := input.Peek()
			y := lang.Text(str)
			if numeric {
				k, err := strconv.ParseInt(str, 10, 32)
				if err == nil {
					y = lang.Number(float64(k))
				}
			}
			f := v.frame.Peek()
			owner := f.Nodes[f.Owners[key]]
			if !owner.Accept(y) {
				bad.Set(true)
				v.invalid[x.ID] = true
				v.confirm.Set("")
				return
			}
			bad.Set(false)
			delete(v.invalid, x.ID)
			v.edit(key, y)
		})
		v.panel(bad.Get, func() {
			muted(func() string {
				f := v.frame.Get()
				owner := f.Nodes[f.Owners[key]]
				if numeric && len(owner.A) >= 3 {
					return "请输入 " + owner.A[1].String() + "–" + owner.A[2].String() + " 的整数"
				}
				return "请检查输入内容"
			})
		})
	case "Select", "Radio", "MultiSelect", "SegmentedControl", "Tabs":
		if x.Op != "Tabs" && x.Op != "SegmentedControl" {
			muted(func() string { return a[3].S })
		}
		n.Row().Style(s.Wrap(true), s.Width(s.Fill), s.Gap(4)).Children(func() {
			for i, option := range a[1].List {
				active := func() bool {
					current := val()
					return current.S == option.S || current.Has(option.S) || x.Op == "Tabs" && current.Int() == i
				}
				b := button(option.S, false, func() {
					next := option
					switch x.Op {
					case "MultiSelect":
						next = lang.Toggle(v.state.Values[x.State()], option.S)
					case "Tabs":
						next = lang.Number(float64(i))
					}
					v.edit(x.State(), next)
				})
				b.Style(s.MinHeight(v.hit()), s.Background(func() s.Color {
					if active() {
						return s.Palette.Text.Alpha(.15)
					}
					return s.Palette.Text.Alpha(.035)
				}))
			}
		})
		if x.Op == "Tabs" {
			n.DynamicOn(func() int { return val().Int() }, func(i int) {
				if i >= 0 && i < len(x.Layout()) {
					v.node(x.Layout()[i].S, false, 0)
				}
			})
		}
	case "Toggle":
		n.DynamicOn(func() bool { return val().Truth() }, func(on bool) {
			label := "○  "
			if on {
				label = "✓  "
			}
			button(label+a[2].S, false, func() { v.edit(x.State(), lang.Bool(!on)) }).Style(s.MinHeight(v.hit()))
		})
	case "Disclosure", "Popover":
		open := n.NewSignal(x.Op == "Disclosure" && a[2].Truth())
		button(a[0].S, false, func() { open.Set(!open.Peek()) }).Style(s.MinHeight(v.hit()))
		v.panel(open.Get, func() { v.node(a[1].S, false, 0) })
	case "Divider":
		line()
	case "CheckList":
		items := func() {
			n.For(func() []lang.Node { return v.frame.Get().Children[x.ID] }, func(row lang.Node) string { return row.ID }, func(row lang.Node) {
				if row.Op != "Item" {
					return
				}
				n.Show(func() bool { group := v.frame.Get().Resolve(a[1]).S; return group == "全部" || group == row.A[2].S }, func() {
					b := n.ButtonBase().Label(row.A[1].S).Style(s.Width(s.Fill), s.MinHeight(v.hit()), s.Padding(6, 3), s.Hover(s.Background(s.Palette.Text.Alpha(.05)))).OnClick(func() { v.edit(x.State(), lang.Toggle(v.state.Values[x.State()], row.ID)) })
					if v.live || v.interacted {
						appear(b, 0)
					}
					b.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(9), s.Align(s.Center)).Children(func() {
							n.Text(func() string {
								if val().Has(row.ID) {
									return "☑"
								}
								return "☐"
							}).Style(s.FontSize(16))
							n.Column().Style(s.Grow(1), s.Basis(0)).Children(func() {
								n.Text(row.A[1].S).Style(s.FontSize(13), s.Width(s.Fill))
								muted(func() string { return row.A[3].S })
							})
							muted(func() string { return lang.Display(row.A[4].N/1000) + " s" })
						})
					})
					line()
				})
			})
		}
		if v.live {
			v.panel(nil, func() { n.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(items) })
		} else {
			items()
		}
		footer := n.Row().Style(s.Width(s.Fill), s.Align(s.Center))
		footer.Children(func() {
			muted(func() string {
				selected := val()
				group := v.frame.Get().Resolve(a[1]).S
				hidden := 0
				for _, r := range v.frame.Get().Children[x.ID] {
					if r.Op == "Item" && group != "全部" && r.A[2].S != group && selected.Has(r.ID) {
						hidden++
					}
				}
				msg := fmt.Sprintf("已选 %d 项", len(selected.List))
				if hidden != 0 {
					msg += fmt.Sprintf(" · 筛选外 %d", hidden)
				}
				return msg
			})
			n.Spacer()
			button("清空", false, func() { v.state.Cleared[x.State()] = true; v.edit(x.State(), lang.Value{Kind: '['}) })
		})
	case "Table":
		v.table(x)
	case "LineChart", "Chart", "Meter", "Drawing":
		v.plot(x)
	case "Flow":
		n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(5)).Children(func() {
			for i, edge := range a[1].List {
				chain := i > 0 && a[1].List[i-1].List[1].S == edge.List[0].S
				if i > 0 && !chain {
					muted(func() string { return "·" })
				}
				for j, id := range edge.List {
					if j == 0 && chain {
						continue
					}
					if j == 1 {
						muted(func() string { return "→" })
					}
					changingText(n.Text(func() string {
						f := v.frame.Get()
						child := f.Nodes[id.S]
						if child.Op == "Text" || child.Op == "Heading" {
							return child.A[0].S
						}
						return f.ValuesByID[id.S].String()
					}).Style(s.FontSize(13)))
				}
			}
		})
	case "Copy", "AppendDraft", "Reset", "Ask":
		v.action(x)
	default:
		muted(func() string { return "此项无法直接显示" })
	}
}
func line() { n.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border)) }
func (v *view) action(x lang.Node) {
	labels := map[string]string{"Reset": "还原", "Copy": "复制结果", "AppendDraft": "追加到草稿", "Ask": "继续追问"}
	c := n.Current()
	undo := n.NewSignal(false)
	n.DynamicOn(undo.Get, func(isUndo bool) {
		label := labels[x.Op]
		if isUndo {
			label = "撤销追加"
		}
		b := button(label, x.Op == "Ask", func() {
			f := v.frame.Peek()
			if x.Op == "Reset" {
				var reset func(lang.Node)
				reset = func(node lang.Node) {
					if node.Op == "Form" {
						for _, ref := range node.Layout() {
							reset(f.Nodes[ref.S])
						}
						return
					}
					key := node.State()
					if key == "" {
						return
					}
					v.state.Values[key] = node.Default()
					delete(v.state.Cleared, key)
					delete(v.invalid, node.ID)
					for _, r := range f.Children[node.ID] {
						delete(v.state.Seen, r.ID)
					}
				}
				for _, ref := range x.A[0].List {
					reset(f.Nodes[ref.S])
				}
				// Restore invalid editor text too, without tearing down live charts.
				v.reset.Set(v.reset.Peek() + 1)
				v.invalid = map[string]bool{}
				v.notice.Set("")
				v.send()
				return
			}
			if !v.allowed(x.Op != "Copy") {
				v.notice.Set("请检查输入与当前会话状态")
				return
			}
			if isUndo {
				if v.undo == nil || !v.undo() {
					v.notice.Set("草稿已改变，未撤销")
				}
				v.undo = nil
				undo.Set(false)
				return
			}
			msg, ok := f.Summary(x)
			if !ok {
				v.notice.Set("请检查当前选择")
				return
			}
			switch x.Op {
			case "Copy":
				c.WriteClipboardThen(msg, func(err error) {
					if err != nil {
						v.notice.Set("未能复制")
					} else {
						v.notice.Set("已复制")
					}
				})
			case "AppendDraft":
				if v.host.Append == nil {
					return
				}
				fn, err := v.host.Append(msg)
				if err != nil {
					v.notice.Set(err.Error())
					return
				}
				v.undo = fn
				undo.Set(true)
				v.notice.Set("")
			case "Ask":
				v.confirm.Set(msg)
			}
		})
		b.Style(s.MinHeight(v.hit()))
		b.Disabled(func() bool {
			f := v.frame.Get()
			if x.Op == "Reset" {
				return false
			}
			if v.pending.Get() || f == nil || !f.Ready {
				return true
			}
			_, ok := f.Summary(x)
			return !isUndo && !ok
		})
	})
}

func changingText(el n.Element) {
	if !n.Untrack(n.Current().Preferences).ReduceMotion {
		el.ContentTransition(n.ContentTransition{Animation: n.Animation{Duration: 155 * time.Millisecond, Ease: smooth}})
	}
}

// Keep a stable set of visible slots. Unrelated evaluator updates must not
// recreate all the rows (and restart their entrance) on every streamed line.
func dataRows(count func() int, build func(int)) {
	n.For(func() []int {
		indexes := make([]int, count())
		for i := range indexes {
			indexes[i] = i
		}
		return indexes
	}, func(i int) int { return i }, build)
}

func (v *view) table(x lang.Node) {
	page := n.NewSignal(0)
	table := func() (lang.Table, bool) { t, ok := v.frame.Get().Tables[x.A[0].S]; return t, ok }
	n.Watch(func() int { t, _ := table(); return max(0, (len(t.Rows)-1)/10) }, func(last, _ int) {
		if page.Peek() > last {
			page.Set(last)
		}
	})
	rows := func() []lang.Row {
		t, _ := table()
		start := min(page.Get()*10, max(0, (len(t.Rows)-1)/10*10))
		return t.Rows[start:min(start+10, len(t.Rows))]
	}
	cols := x.A[1].Strings()
	n.Show(func() bool { t, ok := table(); return ok && len(t.Rows) == 0 }, func() { muted(func() string { return "暂无数据" }) })
	n.Show(func() bool { return len(rows()) > 0 }, func() {
		title := muted(func() string { return strings.Join(cols, "　") })
		if v.live || v.interacted {
			appear(title, 0)
		}
	})
	dataRows(func() int { return len(rows()) }, func(i int) {
		slot := n.Column().Style(s.Width(s.Fill), s.Gap(7))
		if v.live || v.interacted {
			appear(slot, i+1)
		}
		slot.Children(func() {
			line()
			n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
				for _, key := range cols {
					changingText(n.Text(func() string {
						r := rows()
						if i >= len(r) {
							return ""
						}
						value := r[i][key]
						if value.Kind == 'n' {
							return lang.Display(math.Round(value.N*10) / 10)
						}
						return value.String()
					}).Style(s.FontSize(13), s.Grow(1), s.Basis(64)))
				}
			})
		})
	})
	n.Show(func() bool { t, _ := table(); return len(t.Rows) > 10 }, func() {
		n.Row().Style(s.Gap(8)).Children(func() {
			button("上一页", false, func() { page.Set(max(0, page.Peek()-1)) }).Disabled(func() bool { return page.Get() == 0 })
			button("下一页", false, func() { page.Set(page.Peek() + 1) }).Disabled(func() bool { t, _ := table(); return (page.Get()+1)*10 >= len(t.Rows) })
		})
	})
}
