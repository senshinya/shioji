package ui

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestSidebarPendingSessionShowsDotWithoutCount(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		t.Run(fmt.Sprintf("pinned=%v", pinned), func(t *testing.T) {
			m := navigationFixture()
			s := m.Snapshot.Sessions[0]
			s.Title = "修复文件夹会话的目录切换"
			detail := m.Details[s.ID]
			detail.Requests = []domain.PendingRequest{{ID: "approval", SessionID: s.ID, State: "pending"}}
			m.Details[s.ID] = detail
			v := New(m, nil, "")
			r := navigationRow{session: s, presence: 1, pinned: pinned}
			ui := n.NewTester(func() {
				c := n.Current()
				n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Background(style.Palette.Background)).Children(func() {
					v.navigationSessionRow(c.Theme(), r)
				})
			}, 252, 70)
			ui.SetScale(2)
			ui.MoveTo(n.Point{X: 220, Y: 34})
			v.Sync()
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, fmt.Sprintf("pending-session-pinned-%v.png", pinned))
			if !ui.HasText("会话等待状态："+s.ID) || ui.HasText("1") {
				t.Fatalf("pending session should show the waiting indicator without a count: %v", ui.Texts())
			}
		})
	}
}

func TestSidebarRunningIndicatorPulsesWithoutRebuilding(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, reduce := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/reduce=%v", dark, reduce), func(t *testing.T) {
				m := navigationFixture()
				v := New(m, nil, "")
				// Background sessions have snapshot state without loaded history.
				s := m.Snapshot.Sessions[2]
				r := navigationRow{session: s, workspace: m.Snapshot.Workspaces[1], presence: 1}
				builds := 0
				ui := n.NewTester(func() {
					builds++
					theme := applyAppearance(m.Preferences)
					// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Background(theme.Background)).Children(func() { v.navigationSessionRow(theme, r) })
				}, 300, 90)
				ui.SetDark(dark)
				ui.SetPreferences(n.Preferences{ReduceMotion: reduce})
				ui.Advance(1400 * time.Millisecond)
				dot, ok := ui.Find("会话运行状态：" + s.ID)
				if !ok {
					t.Fatal("background running indicator is missing")
				}
				before := contextPixels(ui, dot)
				count := builds
				ui.Advance(700 * time.Millisecond)
				if same := bytes.Equal(before, contextPixels(ui, dot)); same != reduce {
					t.Error("sidebar indicator does not honor active/reduced-motion animation", reduce, same)
				}
				if after, _ := ui.Find("会话运行状态：" + s.ID); after != dot || builds != count {
					t.Error("indicator animation moves the row or rebuilds the view", dot, after, count, builds)
				}
				m.Details[s.ID] = domain.SessionDetail{Requests: []domain.PendingRequest{{ID: "question", State: "pending"}}}
				v.Sync()
				ui.Frame()
				ui.Advance(300 * time.Millisecond)
				waiting, ok := ui.Find("会话等待状态：" + s.ID)
				before = contextPixels(ui, waiting)
				ui.Advance(700 * time.Millisecond)
				if !ok || !bytes.Equal(before, contextPixels(ui, waiting)) || ui.FrameRequested() {
					t.Error("waiting indicator still pulses")
				}
				delete(m.Details, s.ID)
				r.session.Status = "completed"
				m.Snapshot.Sessions[2].Status = "completed"
				v.Sync()
				ui.Frame()
				ui.Advance(700 * time.Millisecond)
				if _, ok := ui.Find("会话运行状态：" + s.ID); ok || ui.FrameRequested() {
					t.Error("completed session keeps its running animation")
				}
			})
		}
	}
}
