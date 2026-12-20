package ui

import (
	"fmt"
	"os"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// Replays worker-shaped snapshots through the native virtual list.
func TestProcessNativeRecording(t *testing.T) {
	dir := os.Getenv("SHIOJI_PROCESS_RECORDING")
	if dir == "" {
		t.Skip("opt-in process recording")
	}
	t.Setenv("SHIOJI_SKILL_SNAPSHOTS", dir)
	for _, scene := range []struct {
		name  string
		mode  app.ProcessMode
		count int
		dark  bool
	}{
		{"fold", app.ProcessFold, 5, false}, {"focus", app.ProcessFocus, 5, true}, {"long", app.ProcessFold, 10000, false},
	} {
		t.Run(scene.name, func(t *testing.T) {
			v, ui := processFixture(scene.mode, scene.count)
			defer ui.Close()
			ui.SetDark(scene.dark)
			ui.Advance(time.Second)
			m := v.Model
			d := m.Details["s"]
			update := func() {
				d.Sequence++
				m.Sequence++
				m.Details["s"] = d
				m.Snapshot.Sessions[0] = d.Session
				v.Sync()
				ui.Frame()
			}
			capture := func(first, last int) {
				for i := first; i <= last; i++ {
					saveNativeSkillImage(t, ui, fmt.Sprintf("%s-%03d.png", scene.name, i))
					ui.Frame()
				}
			}
			long := scene.name == "long"
			if long {
				v.lists["s"].ScrollTo(9, s.Start)
				ui.Frame()
				ui.Advance(time.Second)
			} else {
				d.Items[1].Text = "我先查最近的提交，再核对会话里的文案。"
				d.Items[3].Name = "git show 6fd1de9c"
				d.Items[4].Name = "git log --oneline -10"
				d.Items[5].Name = "go test ./internal/ui"
				d.Items[5].Status = "running"
				d.Items[5].Final = false
				update()
				ui.Advance(time.Second)
			}
			capture(0, 0)
			if !long {
				d.Items[5].Status = "completed"
				d.Items[5].Final = true
			}
			d.Items = append(d.Items, domain.Item{ID: "answer", Kind: "assistant", TurnID: "t", Phase: "final_answer", Text: "提示来自 6fd1de9c。"})
			update()
			capture(1, 1)
			if long {
				v.lists["s"].ScrollToEnd()
				ui.Frame()
			}
			capture(2, 22)
			d.Items[len(d.Items)-1].Text += "服务启动与回复重叠时，会话里就会出现「已就绪」。"
			update()
			capture(23, 28)
			ms := int64(12500)
			d.Session.Status = domain.ExecutionCompleted
			d.Turns[0].Status = domain.ExecutionCompleted
			d.Turns[0].DurationMS = &ms
			d.Items[len(d.Items)-1].Final = true
			update()
			capture(29, 52)
			click := func(label string) {
				t.Helper()
				if err := ui.Click(label); err != nil {
					t.Fatal(err, ui.Texts())
				}
			}
			click("展开过程")
			capture(53, 56)
			click("收起过程")
			capture(57, 72)
			click("展开过程")
			capture(73, 92)
			click("收起过程")
			capture(93, 110)
		})
	}
}
