package ui

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/conversationui"
	native "shioji/internal/conversationui/interactive"
)

// The chart and its neighbour resolve after the control below them. Measure
// the clipped accessibility bounds as well as the bar in the rendered image.
// A long label keeps this fixture in the multi-row layout during the reveal.
func TestInteractiveLateBarChart(t *testing.T) {
	const start = "```shioji-ui v1\n" + `root = Column([panels,control])
panels = Grid([chart,table],2,200)
chart = Chart("bar", events,"stage",["base"],"秒")
table = Table(events,["stage","base"],"stage")
control = NumberInput($jobs,1,12,8,"并发数")
`
	const data = `events = Data(["stage","base"],"stage",4)
a = Record(events,["准备",12])
b = Record(events,["编译",60])
c = Record(events,["测试",24])
d = Record(events,["链接全部构建产物并验证",24])
`
	for _, reduce := range []bool{false, true} {
		source := n.NewSignal(start)
		u := n.NewTester(func() {
			outer := n.Column().Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Background(s.Palette.Background))
			conversationui.StreamingReplyHeight(outer, func() bool { return true }, false, func() {
				opts := markdown.Options{Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}}
				native.Bind(&opts, native.Host{Key: "late-chart", Source: func() (string, bool) { return source.Get(), false }})
				markdown.Stream(source, false, &opts)
			})
		}, 790, 880)
		defer u.Close()
		u.SetDark(false)
		u.SetReduceMotion(reduce)
		interactiveWait(t, u, "并发数")
		for range 45 {
			u.Frame()
		}
		field := func() n.Rect {
			input, ok := u.AccessByRole(n.RoleTextField, "并发数")
			if !ok || input.Bounds.H < 29 {
				t.Fatal("hidden input", input)
			}
			return input.Bounds
		}
		before := field()
		last := before.Y
		source.Set(start + data)
		var partial, filled, travel int
		for i := 0; i < 70; i++ {
			u.Frame()
			if !u.HasText("base · 秒") {
				time.Sleep(time.Millisecond)
				continue
			}
			r := field()
			if !reduce && (r.Y < last-1 || r.Y > last+11) {
				t.Fatalf("jump at frame %d: %.1f -> %.1f", i, last, r.Y)
			}
			if r.Y > last {
				travel++
			}
			last = r.Y
			box, ok := u.Find("base · 秒")
			if !ok || box.H != 150 {
				t.Fatal("missing chart", box)
			}
			x := int(box.X + 5 + (box.W-10)*.375)
			ink := 0
			img := u.Image()
			for y := int(box.Y) + 6; y < int(box.Y)+144; y++ {
				if img.RGBAAt(x, y).R < 100 {
					ink++
				}
			}
			if ink > 2 && ink < 135 {
				partial++
			}
			if ink >= 135 {
				filled++
			}
			if reduce && ink < 135 {
				t.Fatalf("reduced motion drew %d pixels", ink)
			}
		}
		if filled == 0 || last-before.Y < 85 || !reduce && (partial < 10 || travel < 12) {
			t.Fatalf("reduce=%v movement=%.1f steps=%d intermediate=%d filled=%d", reduce, last-before.Y, travel, partial, filled)
		}
	}
}

// Inspect the ink of late table cells, independent of the clipping animation.
// A later declaration must not remount or replay a row already on screen.
func TestInteractiveTableEntrance(t *testing.T) {
	const start = "```shioji-ui v1\n" + `root = Column([table,note])
table = Table(events,["stage","base"],"stage")
`
	const rows = `events = Data(["stage","base"],"stage",4)
a = Record(events,["准备",12])
b = Record(events,["编译",60])
c = Record(events,["测试",24])
d = Record(events,["链接",24])
`
	source := n.NewSignal(start)
	u := n.NewTester(func() {
		opts := markdown.Options{Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}}
		native.Bind(&opts, native.Host{Key: "stream-table", Source: func() (string, bool) { return source.Get(), false }})
		n.Column().Style(s.Width(s.Fill), s.Background(s.Palette.Background)).Children(func() { markdown.Stream(source, false, &opts) })
	}, 790, 600)
	defer u.Close()
	u.SetDark(false)
	source.Set(start + rows)
	ink := func(label string) int {
		r, ok := u.Find(label)
		if !ok {
			return 0
		}
		img := u.Image()
		peak := 0
		for y := int(r.Y) + 1; y < int(r.Y+r.H)-1; y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				peak = max(peak, 255-int(img.RGBAAt(x, y).R))
			}
		}
		return peak
	}
	mid := 0
	for i := 0; i < 60; i++ {
		u.Frame()
		if !u.HasText("准备") {
			time.Sleep(time.Millisecond)
			continue
		}
		first := ink("准备")
		if first > 35 && first < 190 {
			mid++
		}
	}
	if mid < 3 || ink("链接") < 180 {
		t.Fatal("no table entrance", mid, ink("链接"))
	}
	source.Set(start + rows + "note = Text(\"数据已加载\")\n")
	for range 24 {
		u.Frame()
		if ink("准备") < 180 {
			t.Fatal("existing cell flashed")
		}
		time.Sleep(time.Millisecond)
	}
	if !u.HasText("数据已加载") {
		t.Fatal("missing streamed note")
	}
}

// Exercise declaration order separately from visual order. A grid with a
// not-yet-measured width must not reserve gaps for fictitious extra rows.
func TestInteractiveStreamingLayout(t *testing.T) {
	for _, width := range []float32{800, 360} {
		t.Run(fmt.Sprintf("width-%g", width), func(t *testing.T) {
			source := n.NewSignal("```shioji-ui v1\nroot = Column([title,grid,flow,result])\ntitle = Heading(\"构建\")\nresult = Stat(\"预计耗时\",78,\"秒\")\n")
			done := n.NewSignal(false)
			u := n.NewTester(func() {
				outer := n.Column().Label("外层回复").Style(s.Width(s.Fill), s.Overflow(s.Clip))
				conversationui.StreamingReplyHeight(outer, func() bool { return !done.Get() }, false, func() {
					opts := markdown.Options{Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}}
					native.Bind(&opts, native.Host{Key: "layout", Source: func() (string, bool) { return source.Get(), done.Get() }})
					markdown.Stream(source, done.Get, &opts)
				})
			}, width, 940)
			defer u.Close()
			u.SetDark(false)
			interactiveWait(t, u, "预计耗时")
			for range 40 {
				u.Frame()
			}
			bounds := func(label string) n.Rect {
				r, ok := u.Find(label)
				if !ok {
					t.Fatal("lost anchor", label)
				}
				return r
			}
			last, reply := bounds("预计耗时"), bounds("外层回复")
			var cell n.Rect
			for _, step := range []struct{ add, visible string }{
				{"grid = Grid([first,second,third],3,200)\n", ""},
				{"first = Heading(\"第一列\")\n", "第一列"},
				{"second = Heading(\"第二列\")\nthird = Heading(\"第三列\")\n", "第三列"},
				{"flow = Flow([start,end],[[start,end]])\nstart = Text(\"开始\")\nend = Text(\"完成\")\n", "完成"},
				{"```\n", "完成"},
			} {
				source.Set(source.Peek() + step.add)
				if step.add == "```\n" {
					done.Set(true)
				}
				for i := 0; i < 45; i++ {
					u.Frame()
					next, clip := bounds("预计耗时"), bounds("外层回复")
					if dy := next.Y - last.Y; dy < -.5 || dy > 8 || clip.H < reply.H-.5 || clip.H < next.Y+next.H-clip.Y-1 {
						t.Fatalf("%q frame %d: anchor %.2f -> %.2f, clip %.2f -> %.2f", step.add, i, last.Y, next.Y, reply.H, clip.H)
					}
					if cell.W > 0 && bounds("第一列") != cell {
						t.Fatalf("first cell moved: %+v -> %+v", cell, bounds("第一列"))
					}
					last, reply = next, clip
					if i < 8 || step.visible != "" && !u.HasText(step.visible) {
						time.Sleep(time.Millisecond)
					}
				}
				if step.visible != "" {
					bounds(step.visible)
				}
				if step.visible == "第一列" {
					cell = bounds("第一列")
				}
			}
			if (bounds("第三列").Y > cell.Y+1) != (width < 600) {
				t.Fatal("wrong grid layout", cell, bounds("第三列"))
			}
		})
	}
}

// Hold each prefix long enough to settle. Mounting a normal code box before
// the version line arrives would make the reply expand, then collapse.
func TestInteractiveFenceHeight(t *testing.T) {
	for _, lang := range []string{"shioji-ui v1", "sh", "shioji-ui v2", ""} {
		t.Run("prefix-"+lang, func(t *testing.T) {
			source := n.NewSignal("回复\n\n")
			final := n.NewSignal(false)
			u := n.NewTester(func() {
				outer := n.Column().Label("回复高度").Style(s.Width(s.Fill), s.Overflow(s.Clip))
				conversationui.StreamingReplyHeight(outer, func() bool { return !final.Get() }, false, func() {
					opts := markdown.Options{Reveal: &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}}
					native.Bind(&opts, native.Host{Key: "partial-fence", Source: func() (string, bool) { return source.Get(), final.Get() }})
					markdown.Stream(source, final.Get, &opts)
				})
			}, 790, 640)
			defer u.Close()
			u.SetDark(false)
			interactiveWait(t, u, "回复")
			for range 45 {
				u.Frame()
			}
			initial, _ := u.Find("回复高度")
			prefix := "回复\n\n```"
			for i := 0; i <= len(lang); i++ {
				source.Set(prefix + lang[:i])
				for range 32 {
					u.Frame()
				}
				if box, _ := u.Find("回复高度"); box.H > initial.H+10 {
					t.Fatalf("partial %q showed a code block: %.1f -> %.1f", lang[:i], initial.H, box.H)
				}
			}
			if lang == "shioji-ui v1" {
				source.Set(prefix + lang + "\nroot = Column([card])\ncard = Text(\"卡片\")\n```\n")
				final.Set(true)
				interactiveWait(t, u, "卡片")
			} else {
				source.Set(prefix + lang + "\necho normal\n```\n")
				final.Set(true)
				for range 30 {
					u.Frame()
				}
				if box, _ := u.Find("回复高度"); box.H <= initial.H+25 {
					t.Fatal("lost regular code block", box, u.Texts())
				}
			}
		})
	}
}

func TestInteractiveBarLabels(t *testing.T) {
	const chart = "```shioji-ui v1\n" + `root = Column([bars])
bars = Chart("bar", times, "操作", ["当前","优化实验"], "ms")
times = Data(["操作","当前","优化实验"], "操作", 3)
history = Record(times, ["历史翻页",26.90,1.44])
session = Record(times, ["读取一条记录",23.96,0.118])
search = Record(times, ["会话内查找",32.12,8.98])
` + "```\n"
	for _, dark := range []bool{false, true} {
		source := n.NewSignal(chart)
		u := n.NewTester(func() {
			opts := markdown.Options{}
			native.Bind(&opts, native.Host{Key: "bar-labels", Source: func() (string, bool) { return source.Get(), true }})
			n.Column().Style(s.Width(s.Fill), s.Background(s.Palette.Background)).Children(func() { markdown.Stream(source, true, &opts) })
		}, 760, 520)
		defer u.Close()
		u.SetDark(dark)
		interactiveWait(t, u, "当前 / 优化实验 · ms")
		find := func(label string) n.Rect {
			t.Helper()
			r, ok := u.Find(label)
			if !ok || r.W <= 0 || r.H <= 0 {
				t.Fatalf("missing %q in %v", label, u.Texts())
			}
			return r
		}
		for _, width := range []float32{760, 255, 640} {
			u.Resize(width, 520)
			u.Advance(500 * time.Millisecond)
			plot := find("当前 / 优化实验 · ms")
			category, left, right := find("读取一条记录"), find("23.96"), find("0.118")
			if left.X+left.W > right.X+1 || left.Y != right.Y || right.X+right.W > width+1 || left.Y < plot.Y+plot.H {
				t.Fatal("overlapping or clipped values", plot, left, right)
			}
			if width == 255 {
				if category.Y != left.Y || category.X+category.W > left.X+1 {
					t.Fatal("narrow chart must keep each category next to its values", category, left)
				}
				continue
			}
			// Measure the two painted bars in the last group, independent
			// of the layout formula. Both cross this scanline.
			img := u.Image()
			y := int(plot.Y + plot.H - 12)
			center := func(r n.Rect) float32 { return r.X + r.W/2 }
			for _, name := range []string{"32.12", "8.98"} {
				r := find(name)
				ink := func(x int) bool {
					red := img.RGBAAt(x, y).R
					return dark && red > 100 || !dark && red < 180
				}
				l, h := int(center(r)), int(center(r))
				for l > 0 && ink(l-1) {
					l--
				}
				for h < int(width) && ink(h) {
					h++
				}
				delta := center(r) - float32(l+h)/2
				if h-l < 10 || delta < -1 || delta > 1 {
					t.Fatalf("%s center %.1f, painted bar [%d,%d)", name, center(r), l, h)
				}
			}
			if delta := center(category) - (center(left)+center(right))/2; delta < -1 || delta > 1 {
				t.Fatal("category off center", category, left, right)
			}
		}
	}
}
