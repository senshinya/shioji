package ui

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"os"
	native "shioji/internal/conversationui/interactive"
	"shioji/internal/domain"
	lang "shioji/internal/intelligentui"
	"strings"
	"testing"
	"time"
)

func interactiveWait(t *testing.T, ui *n.Tester, match string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ui.Frame()
		if ui.HasText(match) {
			ui.Advance(340 * time.Millisecond)
			if !ui.HasText(match) {
				continue
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("missing %q in %v", match, ui.Texts())
}
func TestInteractiveAssistantReply(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := layoutModel()
		m.Snapshot.DeviceID = "mac"
		m.Snapshot.Workspaces[0].DeviceID = "mac"
		d := m.Details["s"]
		d.Session.Title = "接口延迟对比"
		d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
		raw, err := os.ReadFile("../../docs/intelligent-ui-v1/comparison.ui")
		if err != nil {
			t.Fatal(err)
		}
		intro := "缓存调整后，P95 峰值从 240 ms 降至 148 ms。\n\n```shioji-ui v1\n"
		d.Items = []domain.Item{{ID: "question", Kind: "user", Text: "比较优化前后的接口延迟。", TurnID: "t", Final: true, Order: 1}, {ID: "answer", Kind: "assistant", TurnID: "t", Order: 2, Text: intro + string(raw) + "```", Final: true}}
		m.Details["s"] = d
		m.Drafts[m.DraftKey()] = "保留原草稿"
		v := New(m, nil, "")
		u := n.NewTester(v.View, 1180, 830)
		u.SetDark(dark)
		defer u.Close()
		v.Sync()
		interactiveWait(t, u, "调整后 148 ms")
		if err := u.Click("P99"); err != nil {
			t.Fatal(err)
		}
		interactiveWait(t, u, "258 ms")
		saveNativeSkillImage(t, u, fmt.Sprintf("comparison-%t.png", dark))
		if err := u.Click("追加到草稿"); err != nil {
			t.Fatal(err)
		}
		interactiveWait(t, u, "撤销追加")
		if !strings.Contains(m.Drafts[m.DraftKey()], "P99") {
			t.Fatal(m.Drafts)
		}
		if err := u.Click("撤销追加"); err != nil {
			t.Fatal(err)
		}
		if m.Drafts[m.DraftKey()] != "保留原草稿" {
			t.Fatal(m.Drafts)
		}
	}
}

// Exercise the normal transcript, including the live -> historical handoff.
// SHIOJI_INTERACTIVE_FRAMES captures deterministic, native review frames.
func TestInteractiveStreaming(t *testing.T) {
	for theme, dark := range []bool{false, true} {
		m := layoutModel()
		m.Snapshot.DeviceID = "mac"
		m.Snapshot.Workspaces[0].DeviceID = "mac"
		d := m.Details["s"]
		d.Session.Title = "接口延迟对比"
		d.Session.Status = domain.ExecutionRunning
		m.Snapshot.Sessions[0] = d.Session
		d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}
		raw, err := os.ReadFile("../../docs/intelligent-ui-v1/comparison.ui")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.SplitAfter(string(raw), "\n")
		intro := "缓存调整后，P95 峰值从 240 ms 降至 148 ms。\n\n```shioji-ui v1\n"
		d.Items = []domain.Item{{ID: "question", Kind: "user", Text: "比较优化前后的接口延迟。", TurnID: "t", Final: true, Order: 1}, {ID: "answer", Kind: "assistant", TurnID: "t", Order: 2, Text: intro + strings.Join(lines[:5], "")}}
		m.Details["s"] = d
		m.Drafts[m.DraftKey()] = "保留原草稿"
		v := New(m, nil, "")
		u := n.NewTester(v.View, 1180, 1000)
		u.SetDark(dark)
		defer u.Close()
		v.Sync()
		frame := 0
		capture := func(count int) {
			if dir := os.Getenv("SHIOJI_INTERACTIVE_FRAMES"); dir != "" {
				t.Setenv("SHIOJI_SKILL_SNAPSHOTS", dir)
				for range count {
					u.Advance(100 * time.Millisecond)
					saveNativeSkillImage(t, u, fmt.Sprintf("%d-0-%03d.png", theme, frame))
					frame++
				}
			}
		}
		push := func(text string, final bool) {
			d.Items = append([]domain.Item(nil), d.Items...)
			d.Items[1].Text = intro + text
			d.Items[1].Final = final
			if final {
				d.Session.Status = domain.ExecutionCompleted
				d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
				m.Snapshot.Sessions[0] = d.Session
			}
			m.Details["s"] = d
			v.Sync()
		}
		interactiveWait(t, u, "等待采样")
		capture(6)
		for i := 0; i < 12; i++ {
			push(strings.Join(lines[:6+i], ""), false)
			if i <= 4 {
				interactiveWait(t, u, fmt.Sprintf("第 %d 分钟", i))
			} else {
				u.Advance(250 * time.Millisecond)
			}
			capture(4)
			if i == 4 {
				if err := u.Click("P99"); err != nil {
					t.Fatal(err)
				}
				interactiveWait(t, u, "调整后 164 ms")
				capture(6)
				var chart n.Rect
				for _, label := range u.Texts() {
					if strings.HasPrefix(label, "P99 · 第 4 分钟") {
						chart, _ = u.Find(label)
						break
					}
				}
				if chart.H < 100 {
					t.Fatal("chart not found", chart)
				}

				u.ClickAt(n.Point{X: chart.X + 5 + (chart.W-10)*3/11, Y: chart.Center().Y})
				interactiveWait(t, u, "调整后 140 ms")
				capture(6)
			}
		}
		push(string(raw)+"```\n", false)
		interactiveWait(t, u, "追加到草稿")
		_ = u.Click("追加到草稿")
		if m.Drafts[m.DraftKey()] != "保留原草稿" {
			t.Fatal("premature export")
		}
		capture(4)
		push(string(raw)+"```\n", true)
		interactiveWait(t, u, "调整后 140 ms")
		capture(8)
		for range 60 {
			u.Frame()
			if err := u.Click("追加到草稿"); err == nil && strings.Contains(m.Drafts[m.DraftKey()], "P99") {
				break
			}
			time.Sleep(time.Millisecond)
		}
		interactiveWait(t, u, "撤销追加")
		if !strings.Contains(m.Drafts[m.DraftKey()], "140 ms") {
			t.Fatal("wrong point exported")
		}
		capture(11)
		if err := u.Click("撤销追加"); err != nil {
			t.Fatal(err)
		}
		if m.Drafts[m.DraftKey()] != "保留原草稿" {
			t.Fatal("undo lost draft")
		}
		capture(8)
	}
}

func TestInteractiveControls(t *testing.T) {
	for theme, dark := range []bool{false, true} {
		for index, name := range []string{"checklist", "budget", "review"} {
			m := layoutModel()
			m.Snapshot.DeviceID = "mac"
			m.Snapshot.Workspaces[0].DeviceID = "mac"
			d := m.Details["s"]
			d.Session.Title = []string{"排查失败用例", "估算内存", "重试策略"}[index]
			m.Snapshot.Sessions[0] = d.Session
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
			raw, err := os.ReadFile("../../docs/intelligent-ui-v1/" + name + ".ui")
			if err != nil {
				t.Fatal(err)
			}
			intro := []string{"重连组有 3 项超时，队列组有 2 项失败。", "每个任务约占 3 GB。预留 8 GB 后，最多同时运行 8 个任务。", "按当前设置，三次重试累计等待 30 秒。"}[index] + "\n\n```shioji-ui v1\n"
			d.Items = []domain.Item{{ID: "question", Kind: "user", Text: []string{"看看失败的测试。", "32 GB 内存可以同时跑几个任务？", "我想调整测试重试策略。"}[index], TurnID: "t", Final: true, Order: 1}, {ID: "answer", Kind: "assistant", TurnID: "t", Order: 2, Text: intro + string(raw) + "```", Final: true}}
			m.Details["s"] = d
			m.Drafts[m.DraftKey()] = "保留原草稿"
			v := New(m, nil, "")
			u := n.NewTester(v.View, 1180, 1000)
			u.SetDark(dark)
			v.Sync()
			frame := 0
			wait := func(text string) {
				interactiveWait(t, u, text)
				if dir := os.Getenv("SHIOJI_INTERACTIVE_FRAMES"); dir != "" {
					t.Setenv("SHIOJI_SKILL_SNAPSHOTS", dir)
					for range 8 {
						u.Advance(100 * time.Millisecond)
						saveNativeSkillImage(t, u, fmt.Sprintf("%d-%d-%03d.png", theme, index+1, frame))
						frame++
					}
				}
			}
			click := func(label string) {
				t.Helper()
				if err := u.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "checklist":
				wait("已选 3 项")
				click("队列")
				wait("筛选外 3")
				click("清空")
				wait("已选 0 项")
				click("TestQueueOrder")
				wait("已选 1 项")
				click("全部")
				wait("TestResumeSession")
			case "budget":
				wait("剩余 3 GB")
				r, ok := u.Find("并发任务")
				if !ok {
					t.Fatal("slider missing")
				}
				u.ClickAt(n.Point{X: r.X + r.W - 5, Y: r.Center().Y})
				wait("超出预算 6 GB")
				u.ClickAt(n.Point{X: r.X + r.W/3, Y: r.Center().Y})
				wait("剩余 12 GB")
			case "review":
				wait("累计等待")
				click("构建")
				wait("继续追问")
				for i := 0; i < 100 && !u.HasText("确认追问"); i++ {
					click("继续追问")
					time.Sleep(time.Millisecond)
					u.Frame()
				}
				wait("确认追问")
				click("取消")
				wait("还原")
				click("还原")
				wait("最多重试 3 次")
			}
			if m.Drafts[m.DraftKey()] != "保留原草稿" || m.HasPendingInput() {
				t.Fatal("unexpected submission or draft change")
			}
			u.Close()
		}
	}
}

func TestInteractiveSnapshotDashboard(t *testing.T) {
	var snapshot struct {
		Columns []string
		Rows    [][]any
	}
	raw, err := os.ReadFile("../../docs/intelligent-ui-v1/build.snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	var records []map[string]any
	for _, row := range snapshot.Rows {
		record := map[string]any{}
		for j, k := range snapshot.Columns {
			record[k] = row[j]
		}
		records = append(records, record)
	}
	encoded, _ := json.Marshal(records)
	table, err := lang.DecodeTable(encoded, false)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile("../../docs/intelligent-ui-v1/build.ui")
	if err != nil {
		t.Fatal(err)
	}
	text := "```shioji-ui v1\n" + string(body) + "```"
	for theme, dark := range []bool{false, true} {
		h := native.Host{Key: "dashboard", Source: func() (string, bool) { return text, true }, Load: func(alias string) (lang.Table, bool) { return table, alias == "build" }, Allowed: func(string, bool) bool { return true }, Target: "构建分析 · 本机"}
		u := n.NewTester(func() {
			opts := markdown.Options{}
			native.Bind(&opts, h)
			n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background), style.Padding(70, 152), style.Gap(18)).Children(func() {
				n.Text("构建记录 #184").Style(style.FontSize(18), style.FontWeight(600))
				n.Text("假设可并行任务的耗时随并发数成反比，其他步骤耗时不变。")
				markdown.View(text, &opts)
			})
		}, 1180, 1000)
		u.SetDark(dark)
		frame := 0
		for _, step := range [][2]string{{"", "78 秒"}, {"客户端", "40 秒"}, {"通信层", "13 秒"}, {"还原", "78 秒"}} {
			if step[0] != "" {
				if err := u.Click(step[0]); err != nil {
					t.Fatal(err)
				}
			}
			interactiveWait(t, u, step[1])
			if dir := os.Getenv("SHIOJI_INTERACTIVE_FRAMES"); dir != "" {
				t.Setenv("SHIOJI_SKILL_SNAPSHOTS", dir)
				for range 9 {
					u.Advance(100 * time.Millisecond)
					saveNativeSkillImage(t, u, fmt.Sprintf("%d-4-%03d.png", theme, frame))
					frame++
				}
			}
		}
		u.Close()
	}
}

// The same live Markdown node receives partial UTF-8, late data and a
// replacement prefix. It must never export an unfinished or failed reply.
func TestInteractivePrefixReplacement(t *testing.T) {
	source := n.NewSignal("")
	final := n.NewSignal(false)
	h := native.Host{Memory: &native.Memory{}, Key: "live", Source: func() (string, bool) { return source.Get(), final.Get() }, Allowed: func(string, bool) bool { return true }, Append: func(string) (func() bool, error) { t.Fatal("invalid export"); return nil, nil }}
	u := n.NewTester(func() {
		opts := markdown.Options{}
		native.Bind(&opts, h)
		markdown.Stream(source, final.Get, &opts)
	}, 740, 800)
	defer u.Close()
	set := func(src string) { source.Set("```shioji-ui v1\n" + src); u.Frame() }
	read := func(name string) string {
		data, err := os.ReadFile("../../docs/intelligent-ui-v1/" + name + ".ui")
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	list := read("checklist")
	set(list[:strings.Index(list, "t2 =")])
	interactiveWait(t, u, "已选 2 项")
	if err := u.Click("清空"); err != nil {
		t.Fatal(err)
	}
	interactiveWait(t, u, "已选 0 项")
	set(list)
	interactiveWait(t, u, "TestQueuePause")
	if !u.HasText("已选 0 项") {
		t.Fatal("late rows restored defaults")
	}
	budget := read("budget")
	set(budget[:strings.Index(budget, "used =")])
	interactiveWait(t, u, "并发任务")
	r, ok := u.Find("并发任务")
	if !ok {
		t.Fatal("missing control before formulas")
	}
	u.ClickAt(n.Point{X: r.X + r.W - 5, Y: r.Center().Y})
	interactiveWait(t, u, "并发任务　10")
	set(budget)
	interactiveWait(t, u, "超出预算 6 GB")
	final.Set(true)
	interactiveWait(t, u, "交互内容不完整")
	_ = u.Click("追加到草稿")
}
