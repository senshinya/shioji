package ui

import (
	"fmt"
	"math"
	"shioji/internal/domain"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func TestMainToolbarContentAlignsWithSidebarFrame(t *testing.T) {
	for _, width := range []int{1440, 850} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := layoutModel()
			v := New(m, nil, "")
			ui := n.NewTester(v.View, float32(width), 820)
			ui.SetDark(width < 900)
			ui.Advance(time.Second)
			check := func(center float32, labels ...string) {
				t.Helper()
				for _, label := range labels {
					r, ok := ui.Find(label)
					if !ok || math.Abs(float64(r.Y+r.H/2-center)) > .5 {
						t.Errorf("%s does not center at y=%g: %+v", label, center, r)
					}
				}
			}
			const toolbarCenter = 22 // A 28 DIP control starting at the 8 DIP top inset (shared with traffic lights at Y=16).
			check(toolbarCenter, "搜索", "收起侧栏", "新建会话", "会话名称", "当前设备")
			m.Inspectors["s"] = true
			v.Sync()
			ui.Frame()
			ui.MoveTo(n.Point{X: 0, Y: 0})
			ui.Advance(time.Second)
			check(toolbarCenter, "更改", "刷新更改", "关闭更改侧栏")
			saveNativeSkillImage(t, ui, fmt.Sprintf("window-toolbar-%d.png", width))

			detail := m.Details["s"]
			detail.Plan = &domain.Plan{Narrative: "核对目录"}
			m.Details["s"] = detail
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			check(toolbarCenter, "更改", "Todo", "刷新更改", "关闭更改侧栏")
			if err := ui.Click("新建会话"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			check(toolbarCenter, "搜索", "当前设备")
		})
	}
}
