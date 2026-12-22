package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

// This fixture records native frames at the tester's real 60 Hz clock. Both
// sides of a comparison use the same turn, bursts and input gestures.
func TestInteractiveMotionCapture(t *testing.T) {
	dir := os.Getenv("SHIOJI_MOTION_FRAMES")
	if dir == "" {
		t.Skip("set SHIOJI_MOTION_FRAMES to record the native stream")
	}
	t.Setenv("SHIOJI_SKILL_SNAPSHOTS", dir)
	for theme, dark := range []bool{false, true} {
		for scene, name := range []string{"comparison", "checklist", "budget"} {
			raw, err := os.ReadFile("../../docs/intelligent-ui-v1/" + name + ".ui")
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.SplitAfter(string(raw), "\n")
			m := layoutModel()
			m.Snapshot.DeviceID = "mac"
			m.Snapshot.Workspaces[0].DeviceID = "mac"
			d := m.Details["s"]
			d.Session.Title = []string{"接口延迟", "失败用例", "并发预算"}[scene]
			d.Session.Status = domain.ExecutionRunning
			m.Snapshot.Sessions[0] = d.Session
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}
			intro := []string{"优化后，P95 峰值从 240 ms 降至 148 ms。", "重连组 3 项失败，队列组 2 项失败。", "总内存 32 GB，预留 8 GB，每个任务约占 3 GB。"}[scene] + "\n\n```shioji-ui v1\n"
			question := []string{"对比缓存调整前后的请求延迟。", "帮我看看哪些测试需要重跑。", "这台机器可以并发几个任务？"}[scene]
			d.Items = []domain.Item{{ID: "q", Kind: "user", Text: question, TurnID: "t", Final: true, Order: 1}, {ID: "answer", Kind: "assistant", TurnID: "t", Order: 2, Text: intro + strings.Join(lines[:[]int{5, 5, 3}[scene]], "")}}
			m.Details["s"] = d
			v := New(m, nil, "")
			u := n.NewTester(v.View, 1180, 896)
			u.SetDark(dark)
			v.Sync()
			interactiveWait(t, u, []string{"等待采样", "已选 0 项", "并发任务"}[scene])
			frames := []int{270, 210, 180}[scene]
			schedule := []map[int]int{
				{10: 6, 35: 7, 59: 8, 69: 10, 125: 11, 138: 12, 145: 15, 166: 17, 188: 18},
				{8: 6, 32: 7, 85: 8, 111: 10, 140: 11},
				{10: 5, 44: 8, 68: 10},
			}[scene]
			click := func(label string) {
				if err := u.Click(label); err != nil {
					t.Fatal(name, err)
				}
			}
			for k := 0; k < frames; k++ {
				length, update := schedule[k]
				final := k == frames-44
				if update || final {
					d.Items = append([]domain.Item(nil), d.Items...)
					if final {
						d.Items[1].Text = intro + string(raw) + "```\n"
						d.Items[1].Final = true
						d.Session.Status = domain.ExecutionCompleted
						m.Snapshot.Sessions[0] = d.Session
						d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
					} else {
						d.Items[1].Text = intro + strings.Join(lines[:length], "")
					}
					m.Details["s"] = d
					v.Sync()
				}
				switch scene {
				case 0:
					if k == 89 {
						click("P99")
					}
					if k == 108 {
						for _, label := range u.Texts() {
							if strings.HasPrefix(label, "P99 · 第 4 分钟") {
								rect, _ := u.Find(label)
								u.ClickAt(n.Point{X: rect.X + 5 + (rect.W-10)*3/11, Y: rect.Center().Y})
								break
							}
						}
					}
				case 1:
					if k == 68 {
						click("清空")
					}
					if k == 156 {
						click("TestQueueOrder")
					}
				case 2:
					if k == 29 || k == 97 || k == 106 || k == 117 {
						r, ok := u.Find("并发任务")
						if !ok {
							t.Fatal("missing slider")
						}
						frac := map[int]float32{29: .997, 97: .33, 106: .89, 117: .55}[k]
						u.ClickAt(n.Point{X: r.X + frac*r.W, Y: r.Center().Y})
					}
				}
				u.Advance(time.Second/60 - 16*time.Millisecond) // Advance includes one 16 ms refresh.
				saveNativeSkillImage(t, u, fmt.Sprintf("%d-%d-%03d.png", theme, scene, k))
			}
			for _, expected := range [][]string{{"调整后 140 ms"}, {"已选 1 项"}, {"剩余 6 GB"}}[scene] {
				if !u.HasText(expected) {
					t.Fatalf("%s expected %s: %v", name, expected, u.Texts())
				}
			}
			u.Close()
		}
	}
}
