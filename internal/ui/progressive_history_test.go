package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestProgressiveHistoryStable(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, mode := range []string{"bottom", "reading", "short"} {
			name := fmt.Sprintf("%s-dark-%v", mode, dark)
			t.Run(name, func(t *testing.T) {
				v, ui := switchToLoadingSession(dark, false)
				m := v.Model
				session := domain.Session{ID: "s", WorkspaceID: "w", ThreadID: "opening-thread", Title: "会话加载优化", Status: domain.ExecutionCompleted}
				m.Snapshot.Sessions[0] = session
				m.Snapshot.Workspaces[0].Name = "Shioji"
				m.Drafts["session:s"] = "再检查一次切换会话的表现"
				dir := os.Getenv("SHIOJI_PROGRESSIVE_CAPTURE")
				if dir != "" {
					t.Setenv("SHIOJI_SKILL_SNAPSHOTS", filepath.Join(dir, name))
				}
				v.navigateSession("cached", "w")
				ui.Frame()
				ui.Advance(time.Second)
				if !ui.HasText("之前会话的正文") || ui.HasText("正在读取会话") || v.loadingHistoryOpacity() != 1 {
					t.Fatal("recording must start on the previous loaded conversation")
				}
				var items []domain.Item
				for i := 1; i <= 60; i++ {
					items = append(items, domain.Item{ID: fmt.Sprintf("user%d", i), Order: int64(i*2 - 1), Kind: "user", Text: fmt.Sprintf("查看第 %d 次构建的结果", i), Final: true}, domain.Item{ID: fmt.Sprintf("answer%d", i), Order: int64(i * 2), Kind: "assistant", Text: fmt.Sprintf("第 %d 次构建通过，测试结果已保存。", i), Final: true})
				}
				messages := []string{
					"先看看会话打开时都做了什么。", "我会分开测连接、历史读取和界面绘制，先确认最长的等待发生在哪一步。",
					"查一下长会话。", "已把历史读取拆成几个阶段。长会话的主要等待发生在读取旧消息时。",
					"能先显示最新回复吗？", "可以先显示最近的内容，再在后台补齐你设置的轮数。整个过程沿用同一份历史快照。",
					"如果我已经向上滚动了呢？", "会保留你正在看的那条消息。历史补齐时，不会强制滚到底部。",
					"最后一轮只有一句话也要稳。", "首批内容只占半屏时，会先测量高度，让最新一条回复贴近输入框。",
					"再看一下深色模式。", "亮色和深色都会检查，重点观察最后一条回复和输入框的位置。",
				}
				for i, text := range messages {
					items[len(items)-len(messages)+i].Text = text
				}
				var r *app.HistoryRead
				apply := func(start int) {
					d := domain.SessionDetail{Session: session, Items: items[start:], History: &domain.HistoryWindow{First: int64(start + 1), Last: 120, Older: start > 0, WindowFirst: 1, WindowLast: 120}}
					q := domain.HistoryQuery{SessionID: "s", TailFirst: true, Rounds: 60}
					if start > 0 {
						m.MergeHistoryPreview(d, r, q)
					} else if err := m.MergeHistoryPage(d, r, true, q); err != nil {
						t.Fatal(err)
					}
					v.Sync()
				}
				var anchor, editor n.Rect
				var label string
				var drift float64
				var heights []float32
				started := ui.Now()
				for frame := 0; frame < 180; frame++ {
					switch frame {
					case 20:
						v.navigateSession("s", "w")
						m.Details["s"] = domain.SessionDetail{Session: session, History: &domain.HistoryWindow{Invalidated: true}}
						r = m.BeginHistoryRead("s")
						v.Sync()
					case 38:
						if mode == "short" {
							apply(118)
						} else {
							apply(96)
						}
					case 115:
						apply(0)
					}
					if mode == "reading" && frame >= 75 && frame < 95 {
						v.lists["s"].el.ScrollBy(-15)
					}
					ui.Render()
					if frame >= 20 && ui.HasText("正在读取会话") {
						t.Fatal("brief preview flashed progress at frame", frame)
					}
					if frame >= 114 && frame <= 138 {
						rail, ok := ui.Find("对话导航")
						if ok && rail.H > 0 && math.Abs(float64(rail.Y+rail.H/2-410)) > 1 {
							t.Fatal("off-center rail", frame, rail)
						}
						heights = append(heights, rail.H)
					}
					if dir != "" {
						saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
					}
					if frame == 70 && (v.loadingBlocksComposer() || v.loadingHistoryOpacity() < 1) {
						t.Fatal("preview did not unblock interaction")
					}
					if label == "" && (mode == "reading" && frame == 105 || mode != "reading" && frame >= 38 && v.loadingHistoryOpacity() > 0) {
						editor, _ = ui.Find("消息编辑器")
						for i := 60; i >= 49; i-- {
							l := items[i*2-1].Text
							if b, ok := ui.Find(l); ok && b.Y > 60 && b.Y < editor.Y-20 {
								label = l
								anchor = b
								break
							}
						}
						t.Log("height", v.lists["s"].el.ContentHeight(), v.lists["s"].el.Bounds(), "inset", v.lists["s"].previewInset)
						if label == "" {
							t.Fatal("preview not visible", editor)
						}
					}
					if label != "" {
						pos, ok := ui.Find("消息编辑器")
						if !ok || pos != editor {
							t.Fatal("editor moved", frame, editor, pos)
						}
						b, ok := ui.Find(label)
						if !ok {
							t.Fatal("anchor disappeared", frame, label)
						}
						drift = max(drift, math.Abs(float64(b.Y-anchor.Y)))
					}
					// Advance ends with an extra native refresh. Keep one output
					// frame per 1/60 s without advancing twice for rendering.
					next := started.Add(time.Duration(frame+1) * time.Second / 60)
					ui.Advance(next.Sub(ui.Now()) - 16*time.Millisecond)
				}
				t.Log("outline heights", heights)
				if heights[0] >= heights[len(heights)-1] || heights[len(heights)-1] < 500 {
					t.Fatal("missing outline growth")
				}
				distinct := 0
				for i, h := range heights[1:] {
					if h < heights[i] || h-heights[i] > 125 {
						t.Fatal("outline jumped", i, heights[i], h)
					}
					if h > heights[i] {
						distinct++
					}
				}
				if distinct < 8 {
					t.Fatal("outline expansion has no intermediate frames")
				}
				t.Log("anchor", label, anchor, "composer", editor, "max drift DIP", drift)
				if label == "" || drift > 1 || v.loadingBlocksComposer() || len(m.Details["s"].Items) != 120 {
					t.Fatal("unstable history", drift)
				}
			})
		}
	}
}

// Local workers can win the race against the very first window layout.
func TestProgressiveHistoryBeforeFirstFrame(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		m := layoutModel()
		m.WorkerMinor = 37
		m.ConnectionEpoch = "local"
		d := m.Details["s"]
		d.Items = nil
		d.HistoryLoaded = false
		d.History = &domain.HistoryWindow{Invalidated: true}
		m.Details["s"] = d
		r := m.BeginHistoryRead("s")
		q := domain.HistoryQuery{SessionID: "s", Rounds: 20, TailFirst: true}
		d.Items = []domain.Item{{ID: "last", Text: "最后一行", Kind: "assistant", Order: 22, Final: true}}
		d.History = &domain.HistoryWindow{First: 22, Last: 22, Older: true, WindowFirst: 1, WindowLast: 22}
		m.MergeHistoryPreview(d, r, q)
		v := New(m, app.NewController(""), "")
		ui := n.NewTester(v.View, 1240, 820)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		ui.Advance(time.Second)
		before, ok := ui.Find("最后一行")
		if !ok || v.loadingHistoryOpacity() < 1 {
			t.Fatal("no preview")
		}
		var prefix []domain.Item
		for i := 1; i <= 21; i++ {
			prefix = append(prefix, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Text: fmt.Sprintf("历史 %d", i), Kind: "user", Final: true})
		}
		d.Items = append(prefix, d.Items...)
		d.History = &domain.HistoryWindow{First: 1, Last: 22}
		if err := m.MergeHistoryPage(d, r, true, q); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		for range 24 {
			ui.Advance(time.Second / 60)
			after, ok := ui.Find("最后一行")
			if !ok || math.Abs(float64(after.Y-before.Y)) > 1 {
				t.Fatal("jump on local open", before, after)
			}
		}
	}
}

func TestOutlineRetargetsDuringHistoryLoad(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		v, ui := outlineHitUI(8)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		before, _ := ui.Find("对话导航")
		extend := func(count int) {
			d := v.Model.Details["s"]
			for i := 0; i < count; i++ {
				d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("added", len(d.Items)), Kind: "user", Text: "追加消息"})
			}
			v.Model.Details["s"] = d
			v.Sync()
			ui.Render()
		}
		extend(20)
		ui.Advance(90 * time.Millisecond)
		middle, _ := ui.Find("对话导航")
		if reduced {
			if middle.H != before.H+200 {
				t.Fatal("reduced motion delayed rail", before, middle)
			}
		} else if middle.H <= before.H || middle.H >= before.H+200 {
			t.Fatal("missing growth", before, middle)
		}
		extend(10)
		ui.Render()
		next, _ := ui.Find("对话导航")
		if reduced && next.H != before.H+300 || !reduced && math.Abs(float64(next.H-middle.H)) > 1 {
			t.Fatal("retarget jumped", reduced, middle, next)
		}
		ui.Advance(350 * time.Millisecond)
		end, _ := ui.Find("对话导航")
		if end.H != before.H+300 {
			t.Fatal("incorrect end height", before, end)
		}
	}
}
