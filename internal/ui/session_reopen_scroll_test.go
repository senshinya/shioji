package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// Opening cached history must position the first frame, even when the worker's
// latest-window response is delayed. Completion of that read is too late.
func TestSessionReopenPositionsCachedHistoryBeforeHydration(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, entry := range []string{"sidebar", "home", "selection"} {
			t.Run(fmt.Sprintf("dark=%t/%s", dark, entry), func(t *testing.T) {
				v, ui := progressFollowFixture()
				m := v.Model
				m.WorkerMinor = 37
				v.Controller = app.NewController("")
				d := m.Details["s"]
				d.Session.Status = domain.ExecutionCompleted
				d.Turns[0].Status = domain.ExecutionCompleted
				d.History = &domain.HistoryWindow{First: 1, Last: 36}
				m.Details["s"] = d
				m.Snapshot.Sessions[0] = d.Session
				ui.SetDark(dark)
				v.Sync()
				ui.Frame()
				v.lists["s"].ScrollTo(8, s.Start)
				ui.Frame()
				ui.Advance(time.Second)
				if v.lists["s"].AtEnd() {
					t.Fatal("fixture did not leave the latest position")
				}
				if entry == "sidebar" {
					other := d.Session
					other.ID, other.Title = "other", "另一会话"
					m.Snapshot.Sessions = append(m.Snapshot.Sessions, other)
					m.Details[other.ID] = domain.SessionDetail{Session: other}
					v.navigateSession(other.ID, "w")
				} else {
					v.home()
				}
				ui.Frame()
				ui.Advance(time.Second)
				m.HistoryReads["s"] = &app.HistoryRead{Pending: true}
				if entry == "selection" {
					m.SessionID = "s"
				} else {
					v.navigateSession("s", "w")
				}
				v.Sync()
				ui.Frame()
				firstAtEnd := v.lists["s"].AtEnd()
				latest, present := ui.Find("进度 35")
				dock, _ := ui.Find("会话底部面板")
				firstHasLatest := present && latest.Y >= 48 && latest.Y+latest.H <= dock.Y
				if dir := os.Getenv("SHIOJI_REOPEN_RECORDING"); dir != "" {
					t.Setenv("SHIOJI_SKILL_SNAPSHOTS", filepath.Join(dir, fmt.Sprint(dark), entry))
					for frame := 0; frame < 60; frame++ {
						if frame == 30 {
							delete(m.HistoryReads, "s")
							m.HistoryOpenings["s"] = true
							v.Sync()
							ui.Frame()
						}
						ui.Advance(time.Second / 30)
						saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
					}
				}
				if !firstAtEnd || !firstHasLatest {
					t.Fatalf("cached session first shows an old reading position while hydration is pending: atEnd=%t latestVisible=%t", firstAtEnd, firstHasLatest)
				}
			})
		}
	}
}

func TestParallelReopenPositionsCachedHistoryBeforeHydration(t *testing.T) {
	v, ui := progressFollowFixture()
	m := v.Model
	other := m.Details["s"].Session
	other.ID, other.Title = "other", "另一会话"
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, other)
	m.Details[other.ID] = domain.SessionDetail{Session: other}
	v.navigateSession(other.ID, "w")
	v.Sync()
	ui.Frame()
	v.openParallel("s")
	ui.Frame()
	ui.Advance(time.Second)
	v.secondary.lists["s"].ScrollTo(8, s.Start)
	ui.Frame()
	ui.Advance(time.Second)
	if v.secondary.lists["s"].AtEnd() {
		t.Fatal("fixture did not leave the latest position")
	}
	v.closeParallel()
	ui.Frame()
	v.openParallel("s")
	ui.Frame()
	if !v.secondary.lists["s"].AtEnd() {
		t.Fatal("reopened secondary pane restored its old reading position")
	}
	v.secondary.lists["s"].ScrollTo(8, s.Start)
	ui.Frame()
	ui.Advance(time.Second)
	before, _ := v.secondary.lists["s"].Visible()
	v.setSecondaryFocus(false)
	v.navigateSession("s", "w")
	ui.Frame()
	after, _ := v.secondary.lists["s"].Visible()
	if before != after || v.secondary.lists["s"].AtEnd() {
		t.Fatal("focusing an already visible secondary session reset its reading position")
	}
}

func TestCurrentSessionRefreshKeepsReadingPosition(t *testing.T) {
	v, ui := progressFollowFixture()
	v.lists["s"].ScrollTo(8, s.Start)
	ui.Frame()
	ui.Advance(time.Second)
	before := v.historyRowBounds["progress-9"]
	v.navigateSession("s", "w")
	ui.Frame()
	v.Model.ConnectionEpoch = "reconnected"
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	after := v.historyRowBounds["progress-9"]
	if v.lists["s"].AtEnd() || before.H == 0 || after != before {
		t.Fatal("refreshing the visible session moved the reader", before, after)
	}
}

// Restoring an interactive block and laying out its responsive columns both
// change the height of a completed reply above the visible tail.
func TestSessionReopenInteractiveReplyKeepsTailStill(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			m := layoutModel()
			m.Preferences.ProcessMode = app.ProcessFocus
			m.Snapshot.DeviceID = "mac"
			m.Snapshot.Workspaces[0].DeviceID = "mac"
			d := m.Details["s"]
			d.Session.Title = "更新 README 和全部截图"
			d.Session.Status = domain.ExecutionCompleted
			other := d.Session
			other.ID, other.Title = "other", "检查发布记录"
			m.Snapshot.Sessions[0] = d.Session
			m.Snapshot.Sessions = append(m.Snapshot.Sessions, other)
			m.Details[other.ID] = domain.SessionDetail{Session: other}
			const card = "```shioji-ui v1\n" + `root = Column([choose, result])
choose = SegmentedControl($section, ["安装","预览"], "安装")
result = Grid([before, after], 2, 130)
before = Stat("重组前", 4250, "px")
after = Stat("重组后", 1515, "px")
` + "```\n\n"
			const tail = "已完成所有截图的检查。"
			body := "## 章节位置\n\n" + card + "## 截图检查\n\n"
			for i := 1; i <= 32; i++ {
				body += fmt.Sprintf("第 %d 张截图已核对尺寸和显示顺序。\n\n", i)
			}
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
			d.Items = []domain.Item{{ID: "answer", Kind: "assistant", TurnID: "t", Phase: "final_answer", Order: 1, Final: true, Text: body + tail}}
			m.Details["s"] = d
			v := New(m, nil, "")
			ui := n.NewTesterWith(v.View, 1180, 830, n.TesterOptions{Dark: dark})
			defer ui.Close()
			v.Sync()
			dir := os.Getenv("SHIOJI_CARD_REOPEN_CAPTURE")
			if dir != "" {
				t.Setenv("SHIOJI_SKILL_SNAPSHOTS", filepath.Join(dir, fmt.Sprint(dark)))
			}
			frame := 0
			step := func() {
				ui.Frame()
				if dir != "" {
					saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
				}
				frame++
			}
			checkEntry := func(stage string) {
				t.Helper()
				var peak float32
				// The decoder runs on wall time, independently of the tester's
				// frame clock. Sample every frame while waiting for its result.
				deadline := time.Now().Add(3 * time.Second)
				for i := 0; i < 65 || !ui.HasText("重组前"); i++ {
					step()
					_, gap := v.lists["s"].ScrollEdges()
					peak = max(peak, gap)
					if !ui.HasText("重组前") {
						if time.Now().After(deadline) {
							t.Fatal(stage, "grid did not load")
						}
						time.Sleep(time.Millisecond)
					}
				}
				if !ui.HasText(tail) || !v.lists["s"].FollowingEnd() {
					t.Fatal(stage, "lost reply tail")
				}
				t.Logf("%s peak bottom gap %.3f DIP", stage, peak)
				if peak > 1 {
					t.Errorf("%s moved the tail by %g DIP", stage, peak)
				}
			}
			checkEntry("open")
			ui.Scroll(n.Point{X: 800, Y: 350}, 0, -900)
			for range 20 {
				step()
			}
			if v.lists["s"].FollowingEnd() {
				t.Fatal("did not leave the end")
			}
			if err := ui.Click("预览"); err != nil {
				t.Fatal(err)
			}
			for range 25 {
				step()
			}
			v.navigateSession(other.ID, "w")
			for range 30 {
				step()
			}
			v.navigateSession("s", "w")
			v.Sync()
			checkEntry("reopen")
		})
	}
}
