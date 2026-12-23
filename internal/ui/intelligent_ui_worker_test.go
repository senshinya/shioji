package ui

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/codex"
	"shioji/internal/protocol"
	"shioji/internal/testutil"
	"shioji/internal/worker"
)

// The only simulated peer is the model endpoint. No direct mutation of
// transcript items, submission receipts or reply signals in this fixture.
func TestInteractiveWorkerTurn(t *testing.T) {
	runInteractiveTurn(t, turnCase{"comparison", "接口延迟对比", "比较缓存优化前后的接口延迟，看看 P95 和 P99 的变化。", "", ""})
}

type turnCase struct{ name, title, prompt, reply, ready string }

func TestInteractiveAcceptance(t *testing.T) {
	cases := []turnCase{
		{"checklist", "失败用例", "列出失败的测试，我想挑几项重跑。", "有 5 项失败。重连组有 3 项超时，队列组有 2 项断言失败。", "TestQueuePause"},
		{"budget", "并发预算", "32 GB 内存，预留 8 GB，每个任务占 3 GB，能跑几个？", "同时跑 8 个任务刚好用完预算。建议先试 7 个，给临时开销留出空间。", "超出预算 6 GB"},
		{"review", "重试策略", "帮我算一下构建失败后要等多久再重试。", "按每次间隔 10 秒、最多重试 3 次计算，累计等待 30 秒。可以修改下方参数。", "最多重试 3 次"},
		{"build", "构建耗时", "读一下构建记录，调整并发数能节省多少时间？", "记录中的 12 项任务共耗时 120 秒。假设可并行部分按并发数反比缩短，其余步骤不变。", "78 秒"},
		{"charts", "请求量分布", "从趋势和占比两个角度对比这六天的请求量。", "第 4 天达到峰值 650 次。切换图形可以比较每天的变化和占比。", "查看汇总"},
		{"drawing", "镜头视场", "画个俯视图，看看拍摄距离如何影响镜头覆盖宽度。", "这里采用固定视角的几何模型。向右移动拍摄对象，覆盖宽度会随距离同比增加。", "1.5 米"},
		{"release", "发布范围", "做一份发布检查清单，平台可多选，两天后复核。", "默认先做内部检查。选择平台和开始日期后，复核日期会自动更新。", "2026-12-24"},
		{"fallback", "容量核对", "每个分片占 2 GB，帮我核对总容量和缓存命中率。", "3 个分片合计 6 GB。当前记录缺少命中率数据，只能计算容量。", "查看原文"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runInteractiveTurn(t, tc) })
	}
}

func runInteractiveTurn(t *testing.T, tc turnCase) {
	dir, err := os.MkdirTemp("", "sh-ui-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	provider := testutil.NewProvider(t)
	stream := make(chan string, 1)
	provider.StreamMessage(stream, tc.title)
	defer func() {
		if stream != nil {
			close(stream)
		}
	}()
	server, err := worker.New(ctx, worker.Config{Directory: dir, Harnesses: []harness.Adapter{codex.Adapter{Home: provider.Home}}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go server.Serve()
	client, err := protocol.Dial(ctx, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "worker.sock"))
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var w domain.Workspace
	if err := client.Call(ctx, "workspace.create", protocol.WorkspaceInput{Name: tc.title, Folders: []string{t.TempDir()}}, &w); err != nil {
		t.Fatal(err)
	}
	m := app.NewModel()
	m.FirstRun = false
	m.LocalDeviceID = client.DeviceID
	m.WorkspaceID = w.ID
	c := app.NewController(dir)
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	v := New(m, c, filepath.Join(t.TempDir(), "client.json"))
	defer v.Saver.Close()
	defer v.CloseTransient()
	u := n.NewTester(v.View, 1180, 1000)
	defer u.Close()
	u.SetDark(os.Getenv("SHIOJI_TURN_DARK") == "1")
	waitNative(t, u, func() bool { return m.Connected && len(m.Snapshot.Workspaces) == 1 && len(m.Readiness.Models) > 0 })
	u.Advance(time.Second)
	out := os.Getenv("SHIOJI_TURN_FRAMES")
	if out != "" {
		t.Setenv("SHIOJI_SKILL_SNAPSHOTS", filepath.Join(out, tc.name))
	}
	k := 0
	mark := func(event string) { t.Logf("frame %d %s", k, event) }
	var followAnchor n.Rect
	tick := func(count int) {
		for range count {
			u.Advance(time.Second/60 - 16*time.Millisecond)
			if followAnchor.W > 0 {
				// The old card should scroll up to make room for the follow-up.
				// Animating its preview height twice makes it reverse mid-flight.
				next, ok := u.Find("继续追问")
				if !ok || next.Y > followAnchor.Y+1 {
					t.Fatalf("follow-up scroll reversed or lost anchor at frame %d: %+v -> %+v", k, followAnchor, next)
				}
				followAnchor = next
			}
			if out != "" {
				saveNativeSkillImage(t, u, fmt.Sprintf("%04d.png", k))
			} else {
				time.Sleep(2 * time.Millisecond)
			}
			k++
		}
	}
	until := func(label string, fn func() bool) {
		deadline := time.Now().Add(12 * time.Second)
		for !fn() {
			if time.Now().After(deadline) {
				t.Fatalf("timeout %s, requests %d, UI %v", label, len(provider.Inputs()), u.Texts())
			}
			tick(1)
		}
		mark(label)
	}
	click := func(label string) {
		if err := u.Click(label); err != nil {
			t.Fatal(err, u.Texts())
		}
	}
	tick(20)
	click("消息输入")
	prompt := tc.prompt
	for _, ch := range prompt {
		u.Type(string(ch))
		tick(3)
	}
	if tc.name == "build" {
		mark("添加构建记录")
		v.addAttachmentFiles(m.DraftKey(), []string{buildCSV(t)})
		until("附件就绪", func() bool { items := m.Attachments[m.DraftKey()]; return len(items) == 1 && items[0].Ready })
		tick(20)
	}
	tick(16)
	mark("发送")
	click("发送")
	until("worker 接纳", func() bool { return m.SessionID != "" })
	until("模型收到请求", func() bool { return len(provider.Inputs()) > 0 })
	tick(22)
	send := func(delta string) {
		select {
		case stream <- delta:
		case <-time.After(5 * time.Second):
			t.Fatal("stream closed early")
		}
	}
	program, err := os.ReadFile("../../docs/intelligent-ui-v1/" + tc.name + ".ui")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(program), "\n")
	slider := func(label string, fraction float32) {
		r, ok := u.Find(label)
		if !ok {
			t.Fatal(label)
		}
		u.ClickAt(n.Point{X: r.X + fraction*r.W, Y: r.Center().Y})
	}
	see := func(label string) { until(label, func() bool { return u.HasText(label) }) }
	if tc.name == "comparison" {
		for _, s := range []string{"缓存优化后，", "P95 峰值从 ", "240 ms 降至 148 ms，", "降幅约 38%。", "P99 也有改善，", "但在第 6 分钟仍达到 258 ms。\n\n"} {
			send(s)
			tick(10)
		}
		until("首句", func() bool { return u.HasText("缓存优化后") })

		send("```shioji-ui")
		tick(4)
		send(" v1\n" + strings.Join(lines[:3], ""))
		tick(10)
		send(strings.Join(lines[3:5], ""))
		until("图表", func() bool { return u.HasText("等待采样") })
		tick(15)
		for i := 0; i < 12; i++ {
			send(lines[5+i])
			tick([]int{19, 18, 9, 7, 18, 17, 15, 8, 8, 9, 16, 18}[i])
			if i == 4 {
				until("第五点", func() bool { return u.HasText("调整后 112 ms") })
				click("P99")
				until("P99", func() bool { return u.HasText("调整后 164 ms") })
				tick(25)
				for _, label := range u.Texts() {
					if strings.HasPrefix(label, "P99 · 第 4 分钟") {
						r, _ := u.Find(label)
						u.ClickAt(n.Point{X: r.X + 5 + (r.W-10)*3/11, Y: r.Center().Y})
						break
					}
				}
				until("锁定第 3 分钟", func() bool { return u.HasText("调整后 140 ms") })
				tick(18)
			}
		}
		send(lines[17] + "```\n")
		until("围栏结束", func() bool { return u.HasText("追加到草稿") })
	} else {
		mark("正文")
		prose := []rune(tc.reply)
		for len(prose) > 0 {
			n := min(7, len(prose))
			send(string(prose[:n]))
			prose = prose[n:]
			tick(9)
		}
		send("\n\n```shioji-ui")
		tick(5)
		send(" v1\n")
		mark("渐进生成")
		for j, line := range lines {
			if line == "" {
				continue
			}
			send(line)
			if tc.name == "build" && strings.HasPrefix(line, "stages = ") {
				see("base / estimate · 秒")
				mark("柱状图入场")
			}
			tick(6)
			if tc.name == "budget" && j == 2 {
				see("并发任务")
				tick(22)
				mark("公式到达前改成 10")
				slider("并发任务", .997)
				see("并发任务　10")
				tick(23)
			}
			if tc.name == "checklist" && j == 6 {
				see("已选 2 项")
				tick(26)
				click("清空")
				see("已选 0 项")
				tick(20)
			}
			if tc.name == "checklist" && j >= 5 {
				tick(10)
			}
		}
		send("```\n")
		see(tc.ready)
	}

	if m.Details[m.SessionID].Session.Status == domain.ExecutionCompleted {
		t.Fatal("premature completion")
	}
	tick(20)
	close(stream)
	stream = nil
	until("回复完成", func() bool {
		return m.Details[m.SessionID].Session.Status == domain.ExecutionCompleted && (tc.name != "comparison" || u.HasText("调整后 140 ms"))
	})
	tick(38)
	if tc.name == "comparison" {
		until("预测到达", func() bool {
			_, visible := u.Find("按 Tab 采纳建议")
			return visible && m.PromptSuggestions[m.SessionID] == "再跑一次测试"
		})
		tick(72)
		click("消息输入")
		u.Key(0, n.KeyTab)
		mark("Tab 采纳")
		tick(48)
		if m.Drafts[m.DraftKey()] != "再跑一次测试" || m.HasPendingInput() || len(provider.SuggestionInputs()) != 1 {
			t.Fatal("prediction should only populate the draft once")
		}
	} else {
		runTurnActions(t, tc, v, u, click, see, slider, tick, mark)
	}
	tick(30)
	var d domain.SessionDetail
	if err := client.Call(ctx, "session", worker.SessionQuery{ID: m.SessionID}, &d); err != nil {
		t.Fatal(err)
	}
	var user, assistant int
	for _, item := range d.Items {
		if item.Kind == "user" && item.Text == prompt {
			user++
		}
		if item.Kind == "assistant" && item.Final && strings.Contains(item.Text, string(program)) {
			assistant++
		}
	}
	if user != 1 || assistant != 1 || len(d.Turns) != 1 || len(provider.Inputs()) != 1 {
		t.Fatalf("turns=%d user=%d answer=%d requests=%d", len(d.Turns), user, assistant, len(provider.Inputs()))
	}
	if tc.name == "build" {
		found := false
		for _, i := range d.Items {
			if i.Kind == "user" && len(i.Attachments) == 1 && i.Attachments[0].Name == "build.csv" {
				found = true
			}
		}
		if !found {
			t.Fatal("missing uploaded CSV")
		}
	}
	if tc.name == "review" {
		mark("明确确认追问")
		stream = make(chan string, 1)
		provider.StreamMessage(stream, tc.title)
		followAnchor, _ = u.Find("继续追问")
		if followAnchor.W == 0 {
			t.Fatal("missing follow-up anchor")
		}
		click("确认发送")
		until("第二轮接纳", func() bool { return len(provider.Inputs()) == 2 })
		send("按这次选择，构建最多重试 4 次，每次间隔 10 秒。")
		tick(28)
		send("累计等待上限是 40 秒，不含构建本身的时间。")
		tick(20)
		close(stream)
		stream = nil
		until("追问完成", func() bool {
			return m.Details[m.SessionID].Session.Status == domain.ExecutionCompleted && u.HasText("累计等待上限")
		})
		followAnchor = n.Rect{}
		tick(58)
		var second domain.SessionDetail
		if err := client.Call(ctx, "session", worker.SessionQuery{ID: m.SessionID}, &second); err != nil {
			t.Fatal(err)
		}
		var follow int
		for _, i := range second.Items {
			if i.Kind == "user" && strings.Contains(i.Text, "重试次数 4") && strings.Contains(i.Text, "构建") && !strings.Contains(i.Text, "原草稿") {
				follow++
			}
		}
		if follow != 1 || len(second.Turns) != 2 || len(provider.Inputs()) != 2 || m.Drafts[m.DraftKey()] != "原草稿保留" {
			t.Fatal("follow-up or draft mismatch", follow, len(second.Turns), m.Drafts)
		}
	}
	if tc.name == "fallback" {
		next, err := m.BeginFollowup(m.SessionID, "请根据以下选择继续分析：\n分片数 3")
		if err != nil || next.PresentationFeedback == nil || next.PresentationFeedback.Issue != domain.PresentationSyntax {
			t.Fatalf("settled fallback diagnostic: %+v, %v", next.PresentationFeedback, err)
		}
	}
	mark("最终状态")
}

func buildCSV(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../docs/intelligent-ui-v1/build.snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Columns []string
		Rows    [][]any
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Write(data.Columns)
	for _, row := range data.Rows {
		var cells []string
		for _, cell := range row {
			cells = append(cells, fmt.Sprint(cell))
		}
		w.Write(cells)
	}
	w.Flush()
	if err = w.Error(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "build.csv")
	if err = os.WriteFile(name, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func runTurnActions(t *testing.T, tc turnCase, v *View, u *n.Tester, click, see func(string), slider func(string, float32), tick func(int), mark func(string)) {
	t.Helper()
	m := v.Model
	field := func(label, value string) {
		text, ok := u.AccessByRole(n.RoleTextField, label)
		if !ok || text.Bounds.W == 0 {
			t.Fatal("missing text field", label, text)
		}
		u.ClickAt(text.Bounds.Center())
		u.Key(n.Cmd, n.KeyA)
		u.Type(value)
		if actual, _ := u.AccessByRole(n.RoleTextField, label); actual.Value != value {
			t.Fatal("input mismatch", label, actual, u.TextInputState())
		}
		tick(12)
	}
	choose := func(name string) { mark(name); click(name); tick(32) }
	switch tc.name {
	case "checklist":
		if !u.HasText("已选 0 项") {
			t.Fatal("late defaults reapplied")
		}
		choose("队列")
		choose("TestQueueOrder")
		see("已选 1 项")
		choose("重连")
		see("筛选外 1")
		choose("全部")
		choose("追加到草稿")
		see("撤销追加")
		if !strings.Contains(m.Drafts[m.DraftKey()], "TestQueueOrder") {
			t.Fatal("selection lost")
		}
		choose("撤销追加")
		if m.Drafts[m.DraftKey()] != "" {
			t.Fatal("undo failed")
		}
	case "budget":
		mark("调回 4 个任务")
		slider("并发任务", .33)
		see("剩余 12 GB")
		tick(42)
		id := m.SessionID
		choose("新建会话")
		if m.SessionID != "" {
			t.Fatal("did not leave session")
		}
		tick(18)
		mark("返回原会话")
		v.navigateSession(id, m.WorkspaceID)
		v.Sync()
		see("剩余 12 GB")
		if m.SessionID != id {
			t.Fatal("wrong session")
		}
		tick(25)
	case "review":
		click("消息输入")
		u.Type("原草稿保留")
		tick(24)
		choose("构建")
		mark("越界校验")
		field("重试次数", "8")
		see("请输入 1–5")
		tick(32)
		mark("修正为 4 次")
		field("重试次数", "4")
		see("40 秒")
		tick(32)
		choose("继续追问")
		see("确认追问")
		tick(20)
		choose("取消")
		choose("继续追问")
		see("确认追问")
	case "build":
		choose("客户端")
		see("40 秒")
		mark("提高并发数")
		slider("并发数", .998)
		see("33.3 秒")
		tick(44)
		choose("通信层")
		see("10.7 秒")
		choose("还原")
		see("78 秒")
	case "charts":
		for _, tab := range []string{"面积", "柱形", "散点", "占比", "圆环"} {
			choose(tab)
			if tab == "柱形" {
				tick(22)
			}
		}
		choose("查看汇总")
		see("2520 次")
		see("400 次")
	case "drawing":
		mark("增加拍摄距离")
		slider("拍摄距离（米）", .997)
		see("3.8 米")
		tick(35)
		// With a 10 m distance the two rays pass through (310,58)
		// and (310,158). The axis-only Painter.Line misses both.
		r, ok := u.Find("固定视角，移动被摄物观察可覆盖的宽度")
		if !ok || r.H != 220 {
			t.Fatal("missing drawing", r)
		}
		img := u.Image()
		x := int(r.X) + 310
		for _, offset := range []int{58, 158} {
			y := int(r.Y) + offset
			base := int(img.RGBAAt(x, y-8).R)
			contrast := 0
			for dy := -2; dy <= 2; dy++ {
				c := int(img.RGBAAt(x, y+dy).R)
				contrast = max(contrast, c-base, base-c)
			}
			if contrast < 60 {
				t.Fatalf("missing diagonal at %d,%d", x, y)
			}
		}
		mark("缩短拍摄距离")
		slider("拍摄距离（米）", .22)
		see("1.2 米")
		tick(38)
		choose("计算依据")
		see("按示意比例计算")
	case "release":
		choose("公开")
		choose("iOS")
		choose("Android")
		see("macOS、iOS、Android")
		choose("✓  保留冒烟测试")
		see("略过冒烟测试")
		mark("跨年复核")
		field("开始日期", "2026-12-31")
		see("2027-01-02")
		tick(36)
		choose("还原")
		see("2026-12-24")
		see("内部发布")
	case "fallback":
		mark("可用区域继续试算")
		slider("分片数", .997)
		see("16 GB")
		tick(25)
		action, ok := u.AccessByRole(n.RoleButton, "追加到草稿")
		if !ok || !action.Disabled {
			t.Fatal("incomplete UI must disable append", action)
		}
		u.ClickAt(action.Bounds.Center())
		tick(16)
		if m.Drafts[m.DraftKey()] != "" {
			t.Fatal("broken program exported data")
		}
		choose("交互内容不完整 · 查看原文")
		see("UnsupportedChart")
		tick(28)
		choose("交互内容不完整 · 查看原文")
	}
}
