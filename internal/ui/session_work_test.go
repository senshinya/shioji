package ui

import (
	"errors"
	"fmt"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
	"testing"
	"time"
)

func sessionWorkFixture(t *testing.T) (*View, *n.Tester) {
	t.Helper()
	m := layoutModel()
	m.Inspectors["s"] = true
	m.InspectorWidth = 380
	m.Drafts["session:s"] = "keep draft"
	d := m.Details["s"]
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	d.Plan = &domain.Plan{TurnID: "t", Steps: []domain.PlanStep{{Text: "保留结构化计划", Status: "running"}}}
	d.Works = []domain.WorkActivity{{ID: "agent-a", Kind: "agent", Title: "检查边界条件", Brief: "检查根节点与空子树", TurnID: "t", State: "running", Latest: "读取 rotate.go", Revision: 1}, {ID: "command-a", Kind: "background", Title: "运行回归测试", Brief: "go test -race ./...", TurnID: "t", State: "running", Latest: "TestRotateLeft", Revision: 2}}
	d.Items[0].Text = "旋转实现已检查，子任务仍在独立验证边界与测试。"
	d.Session.Title = "检查红黑树旋转"
	for i := range m.Snapshot.Sessions {
		if m.Snapshot.Sessions[i].ID == "s" {
			m.Snapshot.Sessions[i].Title = d.Session.Title
		}
	}
	for i := range m.Snapshot.Workspaces {
		m.Snapshot.Workspaces[i].Name = "红黑树"
	}
	m.Details["s"] = d
	m.MergeWorkDetail(domain.WorkDetail{SessionID: "s", Work: d.Works[0], Sequence: 2, Items: []domain.WorkItem{{Item: domain.Item{ID: "child-reply", Kind: "assistant", Text: "子 Agent 正在检查父节点引用", Final: true}, Revision: 2}}})
	m.MergeWorkDetail(domain.WorkDetail{SessionID: "s", Work: d.Works[1], Sequence: 2, Items: []domain.WorkItem{{Item: domain.Item{ID: "output", Kind: "tool", Presentation: "command", Text: "first\nlast", Status: "running"}, Revision: 2}}})
	v := New(m, nil, "")
	v.changesFor("s").load = changesLoaded
	v.changesFor("s").Files = []domain.ChangedFile{{Path: "rotate.go"}}
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)
	return v, ui
}
func TestSessionWorkViewsKeepIndependentDetailsAndComposer(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("子 Agent 正在检查父节点引用") {
		t.Fatal("subagent detail missing", ui.Texts())
	}
	if err := ui.Click("后台任务"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if err := ui.Click("查看后台任务：运行回归测试"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("first\nlast") {
		t.Fatal("background detail missing", ui.Texts())
	}
	ui.Click("Todo")
	ui.Advance(time.Second)
	ui.Click("子 Agent")
	ui.Advance(time.Second)
	if !ui.HasText("子 Agent 正在检查父节点引用") {
		t.Fatal("tab change lost independent subagent detail", ui.Texts())
	}
	ui.Click("后台任务")
	ui.Advance(time.Second)
	if !ui.HasText("first\nlast") || v.Model.Drafts["session:s"] != "keep draft" || len(v.Model.Details["s"].Items) != 1 {
		t.Fatal("tab switch changed other view, composer or transcript")
	}
}

func TestSessionWorkNativeAppearance(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			d := v.Model.Details["s"]
			duration := int64(12300)
			d.Works = append(d.Works, domain.WorkActivity{ID: "complete-agent", Kind: "agent", TurnID: "t", Title: "检查红黑树不变量", Latest: "节点颜色与黑高保持一致", State: "completed", DurationMS: &duration}, domain.WorkActivity{ID: "complete-background", Kind: "background", TurnID: "t", Title: "go test ./...", Latest: "ok  tree/rotation", State: "completed", DurationMS: &duration})
			v.Model.Details["s"] = d
			v.Sync()
			ui.SetDark(dark)
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, "work-"+name+"-lists.png")
			ui.Click("查看子 Agent：检查边界条件")
			ui.Advance(time.Second)
			ui.Click("查看后台任务：运行回归测试")
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, "work-"+name+"-details.png")
			ui.Resize(1050, 720)
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, "work-"+name+"-narrow.png")
			ui.Resize(1440, 900)
			ui.Advance(time.Second)
			v.Model.Connected = false
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			if ui.HasText("进行中") {
				t.Fatal("offline details claim live work", ui.Texts())
			}
			saveNativeSkillImage(t, ui, "work-"+name+"-offline.png")
		})
	}
}

func TestBackgroundOutputAppearsOnlyInDetails(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			d := v.Model.Details["s"]
			work := &d.Works[1]
			duration := int64(1000)
			work.Title, work.State, work.DurationMS = `/bin/zsh -lc "cat task-result.json"`, "completed", &duration
			work.Latest = "processed 12 records"
			v.Model.Details["s"] = d
			key := v.Model.WorkKey("s", work.ID)
			detail := v.Model.WorkDetails[key]
			output := "loading records\nprocessed 12 records"
			detail.Work = *work
			detail.Items[0].Item.Text = output
			v.Model.WorkDetails[key] = detail
			v.Sync()
			ui.SetDark(theme == "dark")
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, "background-"+theme+".png")
			if !ui.HasText("读取 rotate.go") {
				t.Fatal("subagent activity preview disappeared")
			}
			if err := ui.Click("后台任务"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(300 * time.Millisecond)
			label := "查看后台任务：" + work.Title
			for _, state := range []string{"completed", "running", "failed"} {
				work.State = state
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
				if row, ok := ui.Find(label); !ok || row.H != 36 || ui.HasText(work.Latest) {
					t.Fatalf("%s task showed output in the list: bounds=%v", state, row)
				}
			}
			if err := ui.Click(label); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			if !ui.HasText(output) {
				t.Fatal("task detail lost its original output")
			}
		})
	}
}

func TestSessionWorkDockingAndArrivalKeepSelections(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	ui.Click("查看子 Agent：检查边界条件")
	ui.Advance(time.Second)
	// Unified single-group inspector has no upper/lower split divider, while
	// preserving tab drag-to-reorder and independent selection across arrivals.
	if _, ok := ui.Find("调整侧栏分区高度"); ok {
		t.Fatal("unified inspector should not have an upper/lower split divider")
	}
	tab, ok := ui.Find("后台任务")
	if !ok {
		t.Fatal("missing tab 后台任务")
	}
	panel, _ := ui.Find("更改侧栏")
	ui.Press(n.Point{X: tab.X + 14, Y: tab.Y + 14}, 0)
	ui.MoveTo(n.Point{X: panel.X + 14, Y: tab.Y + 14})
	ui.Release(n.Point{X: panel.X + 14, Y: tab.Y + 14})
	ui.Advance(time.Second)
	ui.Click("子 Agent")
	ui.Advance(time.Second)
	if !ui.HasText("子 Agent 正在检查父节点引用") {
		t.Fatal("reordering tabs lost selected detail")
	}
	d := v.Model.Details["s"]
	d.Works = append(d.Works, domain.WorkActivity{ID: "new", Kind: "agent", TurnID: "t", Title: "后到任务", State: "running", Revision: 3})
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if v.workPanel("agents").selected != "agent-a" || !ui.HasText("子 Agent 正在检查父节点引用") {
		t.Fatal("arrival stole selection")
	}
}

func TestBackgroundDetailFollowsAppendsAndPausesWhileReading(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	key := v.Model.WorkKey("s", "command-a")
	d := v.Model.WorkDetails[key]
	d.Items[0].Item.Text = strings.Repeat("stable output line\n", 80)
	v.Model.WorkDetails[key] = d
	v.Sync()
	ui.Click("后台任务")
	ui.Advance(300 * time.Millisecond)
	ui.Click("查看后台任务：运行回归测试")
	ui.Advance(time.Second)
	state := v.workPanel("background").detail("command-a")
	if state.scroll.MaxY() <= 0 || state.scroll.MaxY()-state.scroll.Y() > 1 {
		t.Fatal("initial output not at end", state.scroll)
	}
	port, _ := ui.Find("后台任务内容")
	ui.Scroll(n.Point{X: port.X + 100, Y: port.Y + 100}, 0, -180)
	ui.Advance(time.Second)
	before := state.scroll.Y()
	if state.following {
		t.Fatal("user read did not pause follow")
	}
	d.Items[0].Item.Text += "new final line\n"
	v.Model.WorkDetails[key] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if state.scroll.Y() != before {
		t.Fatal("append moved a reader", before, state.scroll.Y())
	}
	if err := ui.Click("跟随最新输出"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if state.scroll.MaxY()-state.scroll.Y() > 1 {
		t.Fatal("resume did not reach last line", state.scroll)
	}
	d.Items[0].Item.Text += strings.Repeat("batch append\n", 20)
	v.Model.WorkDetails[key] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if state.scroll.MaxY()-state.scroll.Y() > 1 {
		t.Fatal("multi-line append lost follow", state.scroll)
	}
}

func TestWorkReadFailureWaitsForRetryAndEvictionReloads(t *testing.T) {
	v, _ := sessionWorkFixture(t)
	v.Controller = app.NewController("")
	w := v.Model.Details["s"].Works[0]
	u := v.workPanel("agents").detail(w.ID)
	v.readSessionWork(w, u, false)
	job := <-v.Controller.Jobs
	job.Apply(v.Model, nil, errors.New("temporarily unavailable"))
	v.readSessionWork(w, u, false)
	select {
	case <-v.Controller.Jobs:
		t.Error("failed read retried without user action")
	default:
	}
	if u.phase != workReadFailed || u.error == "" {
		t.Error("failed state cleared")
	}
	u.phase = workRead
	delete(v.Model.WorkDetails, v.Model.WorkKey("s", w.ID))
	v.readSessionWork(w, u, false)
	select {
	case <-v.Controller.Jobs:
	default:
		t.Error("evicted detail not reloaded")
	}
}

func TestChildToolResourcesRenderNativeFile(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	key := v.Model.WorkKey("s", "agent-a")
	d := v.Model.WorkDetails[key]
	d.Items = append(d.Items, domain.WorkItem{Item: domain.Item{ID: "resource", Kind: "tool", Presentation: "files", Name: "生成审阅文件", Final: true, Parts: []domain.ContentPart{{Kind: "file", Attachment: &domain.Attachment{ID: "report", Name: "review.txt", MIME: "text/plain", Size: 42}}}}})
	v.Model.WorkDetails[key] = d
	v.Sync()
	ui.Frame()
	ui.Click("查看子 Agent：检查边界条件")
	ui.Advance(time.Second)
	if err := ui.Click("1 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	ui.Click("生成审阅文件")
	ui.Advance(time.Second)
	if !ui.HasText("review.txt") {
		t.Fatal("child native file result was lost", ui.Texts())
	}

}

func TestChildReasoningUsesExistingSummary(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	key := v.Model.WorkKey("s", "agent-a")
	d := v.Model.WorkDetails[key]
	const thinking = "先核对父节点的两个分支。"
	d.Items = append(d.Items, domain.WorkItem{Item: domain.Item{
		ID: "thinking", Kind: "reasoning", Text: thinking, Status: "completed", Final: true,
	}})
	v.Model.WorkDetails[key] = d
	v.Sync()
	ui.Frame()
	if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("思考摘要") || ui.HasText(thinking) {
		t.Fatalf("expected a collapsed thinking summary in child details: %v", ui.Texts())
	}
	if err := ui.Click("思考摘要"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if !ui.HasText(thinking) || !ui.HasText("子 Agent 正在检查父节点引用") {
		t.Fatalf("child thinking and reply did not remain distinct: %v", ui.Texts())
	}
}

func TestParallelWorkReadsShareBoundedClientCache(t *testing.T) {
	m := layoutModel()
	m.SecondarySessionID = "secondary"
	d := m.Details["s"]
	d.Session.ID = "secondary"
	m.Details["secondary"] = d
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, d.Session)
	root := New(m, app.NewController(""), "")
	for i := 0; i < 40; i++ {
		clone := *m
		clone.SessionID = "secondary"
		child := New(&clone, root.Controller, "")
		child.parent = root
		child.readSessionWork(domain.WorkActivity{ID: fmt.Sprint(i), Revision: 1}, &workDetailUI{}, false)
		select {
		case <-root.Controller.Jobs:
		default:
			t.Fatal("detail read not sent")
		}
	}
	if len(m.WorkDetails) > 32 {
		t.Fatal("secondary projections bypassed detail cache limit", len(m.WorkDetails))
	}
}

func TestEmptyWorkRosterKeepsExistingInspectorViews(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	d := v.Model.Details["s"]
	d.Works = nil
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("子 Agent") || !ui.HasText("后台任务") {
		t.Fatal("history replacement unexpectedly removed work views", ui.Texts())
	}
	if err := ui.Click("子 Agent"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("暂无子 Agent") {
		t.Fatal("empty subagent view missing", ui.Texts())
	}
	if err := ui.Click("后台任务"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("暂无后台任务") {
		t.Fatal("empty background view missing", ui.Texts())
	}
}
