package ui

import (
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestSavedACPPlanShowsRunningStep(t *testing.T) {
	m := layoutModel()
	m.Inspectors["s"] = true
	m.InspectorLayout.Selected = "tasks"
	d := m.Details["s"]
	d.Plan = &domain.Plan{TurnID: "t", Steps: []domain.PlanStep{{Text: "检查旧记录", Status: "in_progress"}}}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	ui.Advance(300 * time.Millisecond)
	if _, ok := ui.Find("进行中：检查旧记录"); !ok {
		t.Fatal("saved ACP running step appeared as pending")
	}
}

func TestTaskTabRetainsWidthDuringFileAndTabNavigation(t *testing.T) {
	m := layoutModel()
	m.Inspectors["s"] = true
	m.InspectorWidth = 500
	d := m.Details["s"]
	d.Plan = &domain.Plan{TurnID: "t", Steps: []domain.PlanStep{{Text: "接入任务事件", Status: "running"}}}
	m.Details["s"] = d
	v := New(m, nil, "")
	v.changesFor("s").selectFile("main.go")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(300 * time.Millisecond)
	panel, ok := ui.Find("更改侧栏")
	if !ok || panel.W != 500 {
		t.Fatal("inspector width mismatch", panel)
	}
	if _, ok := ui.Find("返回更改列表"); !ok {
		t.Fatal("file diff back control missing")
	}
	if err := ui.Click("Todo"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("接入任务事件") || ui.HasText("1 / 1") {
		t.Fatal("todo view missing step or retained ratio")
	}
	if err := ui.Click("更改"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if after, _ := ui.Find("更改侧栏"); after != panel {
		t.Fatal("tab switching changed sidebar width", panel, after)
	}
}

func TestTaskTabAppearsAndClearsWithoutLosingComposer(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		m := layoutModel()
		m.Inspectors["s"] = true
		m.Drafts["session:s"] = "keep draft"
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1440, 900)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		v.Sync()
		ui.Advance(300 * time.Millisecond)
		if _, ok := ui.Find("Todo"); ok {
			t.Fatal("Todo tab exists without structured plan")
		}
		d := m.Details["s"]
		d.Plan = &domain.Plan{TurnID: "t", Steps: []domain.PlanStep{{Text: "task", Status: "pending"}}}
		m.Details["s"] = d
		v.Sync()
		ui.Frame()
		ui.Advance(300 * time.Millisecond)
		if _, ok := ui.Find("Todo"); !ok {
			t.Fatal("Todo tab missing when structured plan arrives")
		}
		d.Plan = &domain.Plan{TurnID: "next", Steps: []domain.PlanStep{}}
		m.Details["s"] = d
		v.Sync()
		ui.Frame()
		ui.Advance(300 * time.Millisecond)
		if _, ok := ui.Find("Todo"); ok {
			t.Fatal("empty plan did not remove Todo tab")
		}
		if m.Drafts["session:s"] != "keep draft" {
			t.Fatal("plan changes modified composer draft")
		}
	}
}

func TestTaskListRemainsScrollableWithLongExplanationAndNarrowWidth(t *testing.T) {
	for _, width := range []int{900, 1440} {
		m := layoutModel()
		m.Inspectors["s"] = true
		m.InspectorLayout.Selected = "tasks"

		d := m.Details["s"]
		d.Plan = &domain.Plan{TurnID: "t", Explanation: strings.Repeat("先验证上下文。", 180)}
		for i := 0; i < 40; i++ {
			d.Plan.Steps = append(d.Plan.Steps, domain.PlanStep{Text: strings.Repeat("检查任务布局与状态更新", 5), Status: "pending"})
		}
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, float32(width), 650)
		ui.Advance(300 * time.Millisecond)
		list, ok := ui.Find("Todo 列表")
		if !ok || list.H < 100 || list.Y+list.H > 650 {
			t.Fatal("explanation steals task scrollport", width, list)
		}
		if _, ok := ui.Find("消息输入"); !ok {
			t.Fatal("task view hides ordinary composer")
		}
	}
}

func TestTaskStatusUsesGreenActivityDotAndGrayPendingDot(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := layoutModel()
		m.Inspectors["s"] = true
		m.InspectorLayout.Selected = "tasks"

		d := m.Details["s"]
		d.Plan = &domain.Plan{TurnID: "t", Steps: []domain.PlanStep{{Text: "active", Status: "running"}, {Text: "pending", Status: "pending"}}}
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, 1440, 900)
		ui.SetDark(dark)
		ui.Advance(300 * time.Millisecond)
		active, _ := ui.Find("进行中：active")
		im := ui.Image()
		green := im.RGBAAt(int(active.X+19), int(active.Y+18))
		if int(green.G)-int(green.R) < 25 || int(green.G)-int(green.B) < 20 {
			t.Fatal("active task is not a green dot", dark, green)
		}
		pending, ok := ui.Find("任务待处理")
		if !ok || pending.W != 6 || pending.H != 20 {
			t.Fatal("pending task is not a compact dot", pending)
		}
		y := int(pending.Y + pending.H/2)
		gray := im.RGBAAt(int(pending.X+pending.W/2), y)
		background := im.RGBAAt(int(pending.X-2), y)
		if gray == background || max(gray.R, gray.G, gray.B)-min(gray.R, gray.G, gray.B) > 16 {
			t.Fatal("pending task dot is not visible in neutral gray", gray)
		}
	}
}

func TestTaskLongUnbrokenTokenWrapsWithinSidebar(t *testing.T) {
	completedText := "修改并发布 3.2 PPE 审批流 douyin_admin_author_quality_op_change_ppe"
	runningText := "douyin_admin_author_quality_op_change_ppe_running_step_identifier"
	narrative := "prefix_douyin_admin_author_quality_op_change_ppe_narrative_token"
	explanation := "prefix_douyin_admin_author_quality_op_change_ppe_explanation_token"

	m := layoutModel()
	m.Inspectors["s"] = true
	m.InspectorLayout.Selected = "tasks"
	m.InspectorWidth = inspectorMinWidth
	d := m.Details["s"]
	d.Plan = &domain.Plan{
		TurnID:      "t",
		Narrative:   narrative,
		Explanation: explanation,
		Steps: []domain.PlanStep{
			{Text: completedText, Status: "completed"},
			{Text: runningText, Status: "in_progress"},
		},
	}
	m.Details["s"] = d

	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	ui.Advance(300 * time.Millisecond)

	list, ok := ui.Find("Todo 列表")
	if !ok {
		t.Fatal("missing todo list")
	}
	maxRight := list.X + list.W - 12

	for _, label := range []string{completedText, runningText, narrative, explanation} {
		rect, ok := ui.Find(label)
		if !ok {
			t.Fatalf("missing todo text %q", label)
		}
		if rect.X+rect.W > maxRight+0.5 {
			t.Fatalf("todo text %q overflows right inset: text=%+v list=%+v maxRight=%.1f", label, rect, list, maxRight)
		}
		if rect.H <= 20 {
			t.Fatalf("todo text %q did not wrap inside narrow sidebar: %+v", label, rect)
		}
	}
}
