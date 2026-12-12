package ui

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"os"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestChildDetailUserMessageIsRightAlignedAndReplyIsCompact(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			v.Model.Preferences.ReplySize = 18
			ui.SetDark(dark)
			key := v.Model.WorkKey("s", "agent-a")
			d := v.Model.WorkDetails[key]
			d.Items[0].Item.Text = "HHH"
			v.Model.WorkDetails[key] = d
			v.Sync()
			ui.Frame()
			ui.Click("查看子 Agent：检查边界条件")
			ui.Advance(time.Second)
			port, _ := ui.Find("子 Agent内容")
			bubble, ok := ui.Find("检查根节点与空子树")
			if !ok {
				t.Fatal("no child user message")
			}
			if math.Abs(float64((port.X+port.W-12)-(bubble.X+bubble.W))) > 1 {
				t.Error("child user bubble is not aligned to the conversation right edge", port, bubble)
			}
			reply, ok := ui.Find("HHH")
			if !ok || reply.H > 21 {
				t.Fatal("child reply inherits oversized main Markdown typography", reply)
			}
		})
	}
}

func TestChildDetailShowsListTaskWhenRuntimeOmitsInitialBody(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			d := v.Model.Details["s"]
			d.Works[0].Brief = ""
			v.Model.Details["s"] = d
			key := v.Model.WorkKey("s", "agent-a")
			child := v.Model.WorkDetails[key]
			child.Work.Brief = ""
			v.Model.WorkDetails[key] = child
			ui.SetDark(dark)
			v.Sync()
			ui.Frame()
			if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			count := 0
			for _, text := range ui.Texts() {
				if text == "检查边界条件" {
					count++
				}
			}
			// One occurrence is the navigation title; the other is the task bubble.
			if count != 2 {
				t.Fatal("child conversation omits the task displayed in its list", ui.Texts())
			}
		})
	}
}
func TestWorkListsKeepTheirTrailingArrowInsideTheReadingInset(t *testing.T) {
	_, ui := sessionWorkFixture(t)
	for _, tc := range []struct{ tab, name string }{
		{"子 Agent", "查看子 Agent：检查边界条件"},
		{"后台任务", "查看后台任务：运行回归测试"},
	} {
		_ = ui.Click(tc.tab)
		ui.Advance(300 * time.Millisecond)
		row, ok := ui.Find(tc.name)
		if !ok {
			t.Fatal("missing work row", tc.name)
		}
		panel, _ := ui.Find("更改侧栏")
		if row.X+row.W > panel.X+panel.W-6+.5 {
			t.Fatal("full-width row plus margin escapes its right inset", tc.name, row, panel)
		}
	}
}
func TestChildBackAndTitleUseOneBaselineAndCompactGap(t *testing.T) {
	_, ui := childRequestsFixture(t)
	ui.Click("查看来源：检查边界条件")
	ui.Advance(time.Second)
	button, ok := ui.Find("返回子 Agent列表")
	if !ok {
		t.Fatal("no back control")
	}
	// The title belongs to the same back control, avoiding the extra empty half
	// of an independent square icon button before the title.
	if button.W < 60 {
		t.Fatal("title is detached from its back control", button)
	}
}

func TestRequestOriginJumpGlyphMatchesNameInk(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, name := range []string{"HHH", "国国国", "国 H 国"} {
			t.Run(fmt.Sprintf("%v/%s", dark, name), func(t *testing.T) {
				v, _ := childRequestsFixture(t)
				d := v.Model.Details["s"]
				d.Works[0].Title = name
				v.Model.Details["s"] = d
				ui := n.NewTester(func() {
					c := n.Current()
					n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(20)).Children(func() { v.requestOrigin(c.Theme(), d.Requests[0]) })
				}, 300, 90)
				ui.SetDark(dark)
				ui.SetScale(2)
				v.Sync()
				ui.Advance(time.Second)
				b, _ := ui.Find("查看来源：" + name)
				// Find the actual text and icon runs from a shared row, separating them at
				// their whitespace rather than assuming a matching SVG slot means matching ink.
				im := ui.Image()
				bg := im.RGBAAt(0, 0)
				var groups [][4]int
				for x := int((b.X + 4) * 2); x < int((b.X+b.W-4)*2); x++ {
					top, bottom := im.Bounds().Max.Y, -1
					for y := int(b.Y * 2); y < int((b.Y+b.H)*2); y++ {
						p := im.RGBAAt(x, y)
						if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
							top = min(top, y)
							bottom = max(bottom, y)
						}
					}
					if bottom >= 0 {
						if len(groups) == 0 || x-groups[len(groups)-1][1] > 3 {
							groups = append(groups, [4]int{x, x, top, bottom})
						} else {
							g := &groups[len(groups)-1]
							g[1] = x
							g[2] = min(g[2], top)
							g[3] = max(g[3], bottom)
						}
					}
				}
				if len(groups) < 2 {
					t.Fatal("missing separated name/jump glyph ink", groups)
				}
				icon := groups[len(groups)-1]
				top, bottom := im.Bounds().Max.Y, -1
				for _, g := range groups[:len(groups)-1] {
					top = min(top, g[2])
					bottom = max(bottom, g[3])
				}
				if math.Abs(float64((icon[2]+icon[3])-(top+bottom))/4) > 1 || math.Abs(float64((icon[3]-icon[2])-(bottom-top))/2) > 1 {
					t.Fatal("jump glyph differs from name in center/visible height", groups)
				}
			})
		}
	}
}

func TestRequestJumpIconInkIsCenteredInItsGlyphSlot(t *testing.T) {
	ui := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(s.Palette.Background)).Children(func() {
			n.Icon(referenceExternalIcon).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.Text)).Label("跳转图标")
		})
	}, 80, 80)
	ui.SetScale(2)
	box, _ := ui.Find("跳转图标")
	im := ui.Image()
	bg := im.RGBAAt(0, 0)
	left, right, top, bottom := im.Bounds().Max.X, -1, im.Bounds().Max.Y, -1
	for y := int(box.Y * 2); y < int((box.Y+box.H)*2); y++ {
		for x := int(box.X * 2); x < int((box.X+box.W)*2); x++ {
			p := im.RGBAAt(x, y)
			if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
				left = min(left, x)
				right = max(right, x)
				top = min(top, y)
				bottom = max(bottom, y)
			}
		}
	}
	if math.Abs(float64(left+right+1)/4-float64(box.X+box.W/2)) > .25 || math.Abs(float64(top+bottom+1)/4-float64(box.Y+box.H/2)) > .25 {
		t.Fatal("jump icon path is not centered within its viewBox", left, right, top, bottom, box)
	}
}

func TestLongChildTitleKeepsTheStatusInsideNarrowSidebar(t *testing.T) {
	v, ui := childRequestsFixture(t)
	d := v.Model.Details["s"]
	name := strings.Repeat("边界检查", 12)
	d.Works[0].Title = name
	v.Model.Details["s"] = d
	v.Model.InspectorWidth = 280
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if err := ui.Click("查看子 Agent：" + name); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	caption, ok := ui.Find("等待回答")
	panel, _ := ui.Find("更改侧栏")
	if !ok || caption.W < 40 || caption.X+caption.W > panel.X+panel.W-11 {
		t.Fatal("long title squeezes its status caption", caption, panel)
	}
}

func TestChildDetailAlignsToolGroupsFootersAndComposerWithSession(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			ui.SetDark(dark)
			ui.SetScale(2)
			duration := int64(14200)
			sent := time.Date(2026, 12, 7, 15, 20, 0, 0, time.Local)
			d := v.Model.Details["s"]
			d.Works[0].State = "completed"
			d.Works[0].CanContinue = true
			d.Works[0].Model = "gpt-5.4"
			d.Works[0].Effort = "medium"
			d.Works[0].DurationMS = &duration
			v.Model.Details["s"] = d
			key := v.Model.WorkKey("s", "agent-a")
			child := v.Model.WorkDetails[key]
			child.Work = d.Works[0]
			child.Items = []domain.WorkItem{
				{Item: domain.Item{ID: "t1", Kind: "tool", Presentation: "file-read", Name: "读取 rotate.go", Text: "func rotateLeft()", Status: "completed", Final: true}},
				{Item: domain.Item{ID: "t2", Kind: "tool", Presentation: "command", Name: "go test ./...", Text: "ok  tree/rotation\t0.14s", Status: "completed", Final: true}},
				{Item: domain.Item{ID: "a1", Kind: "assistant", Text: "已完成边界条件检查，**旋转不变量**全部通过。", Final: true}},
				{Item: domain.Item{ID: "u2", Kind: "user", Text: "再核对一下空子树场景", Status: "sent", SentAt: &sent, Final: true}},
				{Item: domain.Item{ID: "a2", Kind: "assistant", Text: "空子树路径已补充断言并验证通过。", Final: true}},
			}
			v.Model.WorkDetails[key] = child
			v.Sync()
			ui.Frame()
			if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)

			// Consecutive tool calls are grouped and folded before prose, matching main sessions.
			if _, ok := ui.Find("2 次工具调用"); !ok {
				t.Fatalf("missing grouped tool heading in child detail: %v", ui.Texts())
			}
			if ui.HasText("ok  tree/rotation") {
				t.Fatal("folded child tool group should not display command output")
			}

			// Expanding the group reveals both tools and clicking the command opens its codeSurface output.
			if err := ui.Click("2 次工具调用"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if err := ui.Click("go test ./..."); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if !ui.HasText("ok  tree/rotation") {
				t.Fatal("expanding child command did not show output")
			}

			// User message footer shows timestamp; completed reply footer shows copy action.
			if !ui.HasText("15:20") {
				t.Fatalf("child user message footer missing sent time: %v", ui.Texts())
			}
			if _, ok := ui.Find("复制回复"); !ok {
				t.Fatalf("child reply footer missing copy control: %v", ui.Texts())
			}

			// Child composer frame shares main composer surface color (white in light, Surface in dark).
			if err := ui.Click("继续执行"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			// Floating return-to-latest capsule is centered horizontally inside the detail column.
			if latest, ok := ui.Find("跟随最新输出"); ok {
				port, _ := ui.Find("子 Agent内容")
				centerDelta := math.Abs(float64((latest.X + latest.W/2) - (port.X + port.W/2)))
				if centerDelta > 1.5 {
					t.Fatalf("floating return-to-latest capsule is off center by %.2f DIP: latest=%v port=%v", centerDelta, latest, port)
				}
			}
			saveNativeSkillImage(t, ui, "child-aligned-"+name+".png")

			mainComp, okMain := ui.Find("消息编辑器")
			childComp, okChild := ui.Find("子 Agent 输入区")
			if !okMain || !okChild {
				t.Fatalf("missing composer bounds: main=%v child=%v", okMain, okChild)
			}
			im := ui.Image()
			mainBg := im.RGBAAt(int((mainComp.X+mainComp.W-16)*2), int((mainComp.Y+12)*2))
			childBg := im.RGBAAt(int((childComp.X+childComp.W-16)*2), int((childComp.Y+12)*2))
			if max(absChannel(mainBg.R, childBg.R), absChannel(mainBg.G, childBg.G), absChannel(mainBg.B, childBg.B)) > 4 {
				t.Fatalf("child composer surface %v does not match main composer %v", childBg, mainBg)
			}
		})
	}
}

func TestSubagentDetailParitySnapshots(t *testing.T) {
	if os.Getenv("SHIOJI_SKILL_SNAPSHOTS") == "" {
		t.Skip("set SHIOJI_SKILL_SNAPSHOTS to capture macOS verification screenshots")
	}
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run("completed-"+theme, func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			ui.SetDark(dark)
			ui.SetScale(2)
			sent := time.Date(2026, 12, 7, 15, 18, 0, 0, time.Local)
			sent2 := time.Date(2026, 12, 7, 15, 20, 0, 0, time.Local)
			ended := time.Date(2026, 12, 7, 15, 19, 0, 0, time.Local)
			parentDur := int64(22400)
			childDur := int64(14200)
			tools := 2
			tokens := int64(1840)

			d := v.Model.Details["s"]
			d.Turns = []domain.Turn{{ID: "t", Status: "completed", CompletedAt: &ended, DurationMS: &parentDur}}
			d.Items = []domain.Item{
				{ID: "u-main", TurnID: "t", Kind: "user", Text: "检查红黑树左旋边界条件并运行回归测试", Status: "sent", SentAt: &sent, Final: true},
				{ID: "t-main-1", TurnID: "t", Kind: "tool", Presentation: "file-read", Name: "读取 rotate.go", Text: "func rotateLeft(n *node)", Status: "completed", Final: true},
				{ID: "t-main-2", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test ./...", Text: "ok  tree/rotation\t0.14s", Status: "completed", Final: true},
				{ID: "a-main", TurnID: "t", Kind: "assistant", Text: "旋转实现已核对，**父节点引用与根切换**均符合红黑树不变量。", Final: true},
			}
			d.Works[0].State = "completed"
			d.Works[0].CanContinue = true
			d.Works[0].Model = "gpt-5.4"
			d.Works[0].Effort = "medium"
			d.Works[0].DurationMS = &childDur
			d.Works[0].ToolUses = &tools
			d.Works[0].TotalTokens = &tokens
			d.Works[0].Brief = "检查根节点与空子树边界条件"
			v.Model.Details["s"] = d
			v.Model.InspectorWidth = 440

			key := v.Model.WorkKey("s", "agent-a")
			child := v.Model.WorkDetails[key]
			child.Work = d.Works[0]
			child.Items = []domain.WorkItem{
				{Item: domain.Item{ID: "t1", Kind: "tool", Presentation: "file-read", Name: "读取 rotate.go", Text: "func rotateLeft(n *node)", Status: "completed", Final: true}},
				{Item: domain.Item{ID: "t2", Kind: "tool", Presentation: "command", Name: "go test ./...", Text: "ok  tree/rotation\t0.14s", Status: "completed", Final: true}},
				{Item: domain.Item{ID: "a1", Kind: "assistant", Text: "已完成边界条件检查，**旋转不变量**全部通过。", Final: true}},
				{Item: domain.Item{ID: "u2", Kind: "user", Text: "再核对一下空子树场景", Status: "sent", SentAt: &sent2, Final: true}},
				{Item: domain.Item{ID: "a2", Kind: "assistant", Text: "空子树路径已补充断言并验证通过。", Final: true}},
			}
			v.Model.WorkDetails[key] = child
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)

			// Expand main session's tool group & command output for direct visual parity comparison.
			if err := ui.Click("2 次工具调用"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if err := ui.Click("go test ./..."); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)

			// Open subagent detail and expand its tool group + command output + composer.
			if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			// Click the subagent's 2 次工具调用 (right side of window).
			childKey := "tool-group:s/agent-a/t1"
			v.Model.SetToolDisclosure(childKey, v.Model.ToolDisclosure(childKey).Toggle())
			v.Model.Collapsed[v.commandOutputKey("t2", "agent-a")] = false
			v.workPanel("agents").detail("agent-a").input.open = true
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, "mac-completed-"+theme+".png")
		})

		t.Run("running-"+theme, func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			ui.SetDark(dark)
			ui.SetScale(2)
			started := time.Now().Add(-16 * time.Second)
			sent := time.Date(2026, 12, 7, 15, 22, 0, 0, time.Local)
			tools := 2

			d := v.Model.Details["s"]
			d.Turns = []domain.Turn{{ID: "t", Status: "running", StartedAt: &started}}
			d.Items = []domain.Item{
				{ID: "u-main", TurnID: "t", Kind: "user", Text: "排查并发重连竞态并执行 race 回归", Status: "sent", SentAt: &sent, Final: true},
				{ID: "t-main-1", TurnID: "t", Kind: "tool", Presentation: "file-read", Name: "读取 ssh_pool.go", Text: "func (p *SSHPool) Acquire()", Status: "completed", Final: true},
				{ID: "t-main-2", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test -race ./internal/mobileclient/...", Text: "=== RUN TestSSHPoolReconnect", Status: "running", Final: false},
			}
			d.Works[0].Title = "排查并发重连竞态"
			d.Works[0].Brief = "运行 mobileclient 竞态测试并检查锁顺序"
			d.Works[0].State = "running"
			d.Works[0].Phase = "正在执行命令"
			d.Works[0].Model = "gpt-5.4"
			d.Works[0].Effort = "high"
			d.Works[0].StartedAt = &started
			d.Works[0].ToolUses = &tools
			d.Works[0].CanSteer = true
			d.Works[0].CanStop = true
			d.Works[0].SourceItemID = "t-main-1"
			v.Model.Details["s"] = d
			v.Model.InspectorWidth = 440

			key := v.Model.WorkKey("s", "agent-a")
			child := v.Model.WorkDetails[key]
			child.Work = d.Works[0]
			child.Items = []domain.WorkItem{
				{Item: domain.Item{ID: "r1", Kind: "reasoning", Presentation: "reasoning", Text: "先检查连接池读写锁顺序，再运行竞态测试。", Final: true}},
				{Item: domain.Item{ID: "t1", Kind: "tool", Presentation: "file-read", Name: "读取 ssh_pool.go", Text: "func (p *SSHPool) Acquire()", Status: "completed", Final: true}},
				{Item: domain.Item{ID: "t2", Kind: "tool", Presentation: "command", Name: "go test -race ./internal/mobileclient/...", Text: "=== RUN TestSSHPoolReconnect\n--- PASS: TestSSHPoolReconnect (0.12s)", Status: "running", Final: false}},
			}
			v.Model.WorkDetails[key] = child
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)

			if err := ui.Click("查看子 Agent：排查并发重连竞态"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			v.Model.Collapsed[v.commandOutputKey("t2", "agent-a")] = false
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, "mac-running-"+theme+".png")
		})
	}
}
