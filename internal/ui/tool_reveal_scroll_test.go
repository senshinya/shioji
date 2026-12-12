package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func completedTailToolFixture(toolCount int) *View {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = nil
	for i := 0; i < 24; i++ {
		d.Items = append(d.Items, domain.Item{
			ID:     fmt.Sprint("earlier-", i),
			TurnID: "old",
			Kind:   "assistant",
			Text:   "Earlier conversation paragraph that keeps the transcript scrolled to the bottom.",
			Final:  true,
		})
	}
	d.Items = append(d.Items, domain.Item{
		ID:     "u-tail",
		TurnID: "t",
		Kind:   "user",
		Text:   "检查最近的改动并运行测试",
		Final:  true,
	})
	for i := 0; i < toolCount; i++ {
		d.Items = append(d.Items, domain.Item{
			ID:           fmt.Sprintf("tail-call-%d", i),
			TurnID:       "t",
			Kind:         "tool",
			Presentation: "command",
			Name:         fmt.Sprintf("go test ./internal/ui -run Step%d", i),
			Text:         "ok   shioji/internal/ui",
			Status:       "completed",
			Final:        true,
		})
	}
	d.Turns = []domain.Turn{
		{ID: "old", Status: "completed"},
		{ID: "t", Status: "completed"},
	}
	m.Details["s"] = d
	return New(m, nil, "")
}

func TestToolDisclosureShortTailClampedReveal(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, reduced := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/reduced=%v", dark, reduced), func(t *testing.T) {
				v := completedTailToolFixture(4)
				ui := n.NewTester(v.View, 1240, 700)
				ui.SetDark(dark)
				ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
				ui.Advance(time.Second)

				before, ok := ui.Find("4 次工具调用")
				if !ok {
					t.Fatal("missing collapsed tail tool heading")
				}
				dock, dockOK := ui.Find("会话底部面板")
				if !dockOK {
					t.Fatal("missing conversation dock")
				}

				if err := ui.Click("4 次工具调用"); err != nil {
					t.Fatal(err)
				}
				if !reduced {
					frame0, _ := ui.Find("4 次工具调用")
					if math.Abs(float64(frame0.Y-before.Y)) > .5 {
						t.Fatalf("clamped reveal snapped on click frame: before=%+v frame0=%+v", before, frame0)
					}
					for frame := 0; frame < 4; frame++ {
						if _, latest := ui.Find("回到最新"); latest {
							t.Fatalf("short tail expand frame %d flashed return-to-latest (atEnd=%t following=%t)",
								frame, v.lists["s"].AtEnd(), v.lists["s"].FollowingEnd())
						}
						ui.Advance(15 * time.Millisecond)
					}
					mid, midOK := ui.Find("4 次工具调用")
					if !midOK || !(mid.Y < before.Y-5) {
						t.Fatalf("short tail heading did not glide upward mid-reveal: before=%+v mid=%+v", before, mid)
					}
				}
				for frame := 0; frame < 16; frame++ {
					if _, latest := ui.Find("回到最新"); latest {
						t.Fatalf("short tail expand settle frame %d flashed return-to-latest (atEnd=%t following=%t)",
							frame, v.lists["s"].AtEnd(), v.lists["s"].FollowingEnd())
					}
					ui.Advance(15 * time.Millisecond)
				}

				after, ok := ui.Find("4 次工具调用")
				lastCall, lastOK := ui.Find("go test ./internal/ui -run Step3")
				if !ok || !lastOK {
					t.Fatalf("short tail group not exposed after reveal: heading=%v last=%v", ok, lastOK)
				}
				if after.Y < transcriptStartInset-1 || after.Y >= before.Y-20 {
					t.Fatalf("heading did not lift cleanly within viewport: before=%+v after=%+v", before, after)
				}
				if lastCall.Y+lastCall.H > dock.Y+1 {
					t.Fatalf("last tool call remains clipped behind dock: last=%+v dock=%+v", lastCall, dock)
				}
				if _, latest := ui.Find("回到最新"); latest {
					t.Fatal("short tail reveal left trailing footer clipped and flashed return-to-latest")
				}

				if err := ui.Click("4 次工具调用"); err != nil {
					t.Fatal(err)
				}
				for frame := 0; frame < 16; frame++ {
					if _, latest := ui.Find("回到最新"); latest {
						t.Fatalf("short tail collapse frame %d flashed return-to-latest (atEnd=%t following=%t)",
							frame, v.lists["s"].AtEnd(), v.lists["s"].FollowingEnd())
					}
					ui.Advance(15 * time.Millisecond)
				}
			})
		}
	}
}

func TestToolDisclosureLongTailClampsAtTopSafeInsetAndScrollCancels(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%v", reduced), func(t *testing.T) {
			v := completedTailToolFixture(28)
			ui := n.NewTester(v.View, 1240, 700)
			ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
			ui.Advance(time.Second)

			before, ok := ui.Find("28 次工具调用")
			if !ok {
				t.Fatal("missing long tail heading")
			}
			if err := ui.Click("28 次工具调用"); err != nil {
				t.Fatal(err)
			}
			prevY := before.Y
			for i := 0; i < 16; i++ {
				ui.Advance(time.Second / 60)
				cur, ok := ui.Find("28 次工具调用")
				if !ok || cur.Y < transcriptStartInset-1 || cur.Y > prevY+.5 {
					t.Fatalf("frame %d heading violated clamped monotonic reveal: before=%+v prev=%v cur=%+v", i, before, prevY, cur)
				}
				prevY = cur.Y
			}
			settled, ok := ui.Find("28 次工具调用")
			if !ok || math.Abs(float64(settled.Y-transcriptStartInset)) > 1 {
				t.Fatalf("long tail heading did not clamp to top safe inset=%v: %+v", transcriptStartInset, settled)
			}
			if !ui.HasText("go test ./internal/ui -run Step0") || !ui.HasText("go test ./internal/ui -run Step10") {
				t.Fatal("long tail reveal did not expose the top of the expanded group")
			}

			// Collapsing strictly holds the heading anchor at top safe inset.
			if err := ui.Click("28 次工具调用"); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 12; i++ {
				ui.Advance(time.Second / 60)
				cur, ok := ui.Find("28 次工具调用")
				if !ok {
					t.Fatalf("collapse hid heading at frame %d", i)
				}
				if cur.Y < transcriptStartInset-1 {
					t.Fatalf("collapse lifted heading above top inset: %+v", cur)
				}
			}
		})
	}

	t.Run("manual-scroll-cancels-glide", func(t *testing.T) {
		v := completedTailToolFixture(28)
		ui := n.NewTester(v.View, 1240, 700)
		ui.Advance(time.Second)
		if err := ui.Click("28 次工具调用"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(40 * time.Millisecond)
		ui.Frame()
		ui.Scroll(n.Point{X: 1000, Y: 300}, 0, -40)
		ui.Frame()
		afterScroll, ok := ui.Find("28 次工具调用")
		if !ok {
			t.Fatal("heading missing right after manual scroll")
		}
		ui.Advance(240 * time.Millisecond)
		ui.Frame()
		settled, ok := ui.Find("28 次工具调用")
		if !ok || math.Abs(float64(settled.Y-afterScroll.Y)) > 1 {
			t.Fatalf("manual scroll did not release reveal glide: afterScroll=%+v settled=%+v", afterScroll, settled)
		}
	})
}

func TestToolDisclosureLiveRunningPreservesFollowEndOnlyWhenFollowing(t *testing.T) {
	t.Run("following-end-stays-pinned-and-streams-new-calls", func(t *testing.T) {
		v := toolTailFixture(4)
		d := v.Model.Details["s"]
		var prefix []domain.Item
		for i := 0; i < 24; i++ {
			prefix = append(prefix, domain.Item{ID: fmt.Sprint("old-", i), TurnID: "old", Kind: "assistant", Text: "更早的对话历史内容。", Final: true})
		}
		d.Items = append(prefix, d.Items...)
		d.Turns = append([]domain.Turn{{ID: "old", Status: "completed"}}, d.Turns...)
		v.Model.Details["s"] = d
		v.Model.Preferences.CollapseLatestTools = true

		ui := n.NewTester(v.View, 1240, 700)
		v.Sync()
		ui.Advance(time.Second)
		if !v.lists["s"].FollowingEnd() {
			t.Fatal("fixture did not start following end")
		}
		if err := ui.Click("4 次工具调用"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(240 * time.Millisecond)
		if !v.lists["s"].FollowingEnd() {
			t.Fatal("expanding a live running tool group paused FollowEnd")
		}
		dock, _ := ui.Find("会话底部面板")
		status, ok := ui.Find("工具组运行状态")
		if !ok || status.Y+status.H > dock.Y+1 {
			t.Fatalf("live trailing status not visible above dock: status=%+v dock=%+v", status, dock)
		}

		// Appending another streaming tool call keeps FollowEnd active.
		d = v.Model.Details["s"]
		d.Items[len(d.Items)-1].Final = true
		d.Items[len(d.Items)-1].Status = "completed"
		d.Items = append(d.Items, domain.Item{
			ID:           "call-stream-new",
			TurnID:       "t",
			Kind:         "tool",
			Presentation: "command",
			Name:         "go test ./internal/ui -run StreamNext",
			Status:       "running",
		})
		v.Model.Details["s"] = d
		v.Sync()
		ui.Frame()
		ui.Advance(240 * time.Millisecond)
		if !v.lists["s"].FollowingEnd() || !ui.HasText("go test ./internal/ui -run StreamNext") {
			t.Fatal("live expanded group did not keep following newly streamed calls")
		}

		// Collapsing and re-expanding the live bottom tool group while pinned to
		// the bottom must keep FollowingEnd active and never flash return-to-latest.
		for _, phase := range []string{"collapse", "re-expand"} {
			if err := ui.Click("5 次工具调用"); err != nil {
				t.Fatalf("%s click: %v", phase, err)
			}
			for frame := 0; frame < 20; frame++ {
				if _, latest := ui.Find("回到最新"); latest {
					t.Fatalf("%s frame %d flashed return-to-latest (atEnd=%t following=%t)",
						phase, frame, v.lists["s"].AtEnd(), v.lists["s"].FollowingEnd())
				}
				if !v.lists["s"].FollowingEnd() {
					t.Fatalf("%s frame %d lost FollowingEnd (atEnd=%t)",
						phase, frame, v.lists["s"].AtEnd())
				}
				ui.Advance(time.Second / 60)
			}
		}
	})

	t.Run("scrolled-up-live-group-uses-clamped-reveal-without-hijacking-follow", func(t *testing.T) {
		v := toolTailFixture(28)
		d := v.Model.Details["s"]
		var prefix []domain.Item
		for i := 0; i < 24; i++ {
			prefix = append(prefix, domain.Item{ID: fmt.Sprint("old-", i), TurnID: "old", Kind: "assistant", Text: "更早的对话历史内容。", Final: true})
		}
		d.Items = append(prefix, d.Items...)
		d.Turns = append([]domain.Turn{{ID: "old", Status: "completed"}}, d.Turns...)
		v.Model.Details["s"] = d
		v.Model.Preferences.CollapseLatestTools = true

		ui := n.NewTester(v.View, 1240, 700)
		v.Sync()
		ui.Advance(time.Second)
		// Scroll up slightly so the user is reading history (FollowingEnd == false),
		// while the collapsed live heading remains visible above the composer dock.
		ui.Scroll(n.Point{X: 1000, Y: 300}, 0, -12)
		ui.Frame()
		ui.Advance(200 * time.Millisecond)
		if v.lists["s"].FollowingEnd() {
			t.Fatal("manual scroll up did not leave FollowEnd")
		}
		if err := ui.Click("28 次工具调用"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(240 * time.Millisecond)
		if v.lists["s"].FollowingEnd() {
			t.Fatal("expanding a live group while reading history hijacked FollowEnd")
		}
		heading, ok := ui.Find("28 次工具调用")
		if !ok || math.Abs(float64(heading.Y-transcriptStartInset)) > 1 {
			t.Fatalf("scrolled-up live group did not clamp heading at top safe inset: %+v", heading)
		}
	})
}

// Records native 60fps acceptance clips for Strategy D + Option 1 tool disclosure
// scrolling across short tail, long tail + top-inset clamp + manual-scroll cancel,
// mid-history zero-shift, and live-running follow vs. reading-history branches.
func TestToolRevealScrollNativeRecording(t *testing.T) {
	root := os.Getenv("SHIOJI_TOOL_REVEAL_RECORDING")
	if root == "" {
		t.Skip("set SHIOJI_TOOL_REVEAL_RECORDING to capture native tool reveal acceptance clips")
	}

	makeFixture := func(title string, toolCount int, live bool, trailingProse bool) *View {
		var v *View
		if live {
			v = toolTailFixture(toolCount)
			d := v.Model.Details["s"]
			var prefix []domain.Item
			for i := 0; i < 20; i++ {
				prefix = append(prefix, domain.Item{
					ID:     fmt.Sprint("hist-", i),
					TurnID: "old",
					Kind:   "assistant",
					Text:   fmt.Sprintf("历史上下文段落 #%d：保持列表处于可滚动状态，用于验证展开工具组时的视口定位。", i+1),
					Final:  true,
				})
			}
			d.Items = append(prefix, d.Items...)
			d.Turns = append([]domain.Turn{{ID: "old", Status: "completed"}}, d.Turns...)
			d.Session.Title = title
			v.Model.Details["s"] = d
			v.Model.Snapshot.Sessions[0] = d.Session
			v.Model.Preferences.CollapseLatestTools = true
			return v
		}
		v = completedTailToolFixture(toolCount)
		d := v.Model.Details["s"]
		d.Session.Title = title
		if trailingProse {
			for i := 0; i < 16; i++ {
				d.Items = append(d.Items, domain.Item{
					ID:     fmt.Sprint("after-", i),
					TurnID: "t",
					Kind:   "assistant",
					Text:   fmt.Sprintf("后续分析段落 #%d：用于提供下方充足可见空间，验证底部已能放下时标题严格静止。", i+1),
					Final:  true,
				})
			}
		}
		v.Model.Details["s"] = d
		v.Model.Snapshot.Sessions[0] = d.Session
		return v
	}

	hover := func(ui *n.Tester, label string) {
		if r, ok := ui.Find(label); ok {
			ui.MoveTo(n.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		}
	}
	park := func(ui *n.Tester) { ui.MoveTo(n.Point{X: 1210, Y: 720}) }

	type clipSpec struct {
		name   string
		frames int
		setup  func(dark bool) (*View, *n.Tester)
		step   func(t *testing.T, v *View, ui *n.Tester, frame int)
	}

	clips := []clipSpec{
		{
			name:   "01-short-tail-clamped-reveal",
			frames: 240, // 4.0s @ 60fps
			setup: func(dark bool) (*View, *n.Tester) {
				v := makeFixture("策略 D · 短尾组展开露出与收起原位", 4, false, false)
				ui := n.NewTester(v.View, 1240, 760)
				ui.SetDark(dark)
				ui.SetScale(2)
				ui.Advance(time.Second)
				park(ui)
				return v, ui
			},
			step: func(t *testing.T, v *View, ui *n.Tester, frame int) {
				switch frame {
				case 30:
					hover(ui, "4 次工具调用")
				case 45:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 135:
					hover(ui, "4 次工具调用")
				case 150:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 185:
					park(ui)
				}
			},
		},
		{
			name:   "02-long-tail-top-clamp-and-scroll-cancel",
			frames: 390, // 6.5s @ 60fps
			setup: func(dark bool) (*View, *n.Tester) {
				v := makeFixture("策略 D · 长尾组顶栏限幅与滚轮打断", 28, false, false)
				ui := n.NewTester(v.View, 1240, 760)
				ui.SetDark(dark)
				ui.SetScale(2)
				ui.Advance(time.Second)
				park(ui)
				return v, ui
			},
			step: func(t *testing.T, v *View, ui *n.Tester, frame int) {
				switch frame {
				case 30:
					hover(ui, "28 次工具调用")
				case 45:
					if err := ui.Click("28 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 145:
					hover(ui, "28 次工具调用")
				case 160:
					if err := ui.Click("28 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 235:
					v.lists["s"].ScrollToEnd(n.Animation{Duration: 120 * time.Millisecond})
					ui.Frame()
				case 265:
					hover(ui, "28 次工具调用")
				case 280:
					if err := ui.Click("28 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 283:
					// 50ms into the 160ms glide, user manually scrolls up -> immediate cancel.
					ui.Scroll(n.Point{X: 900, Y: 320}, 0, -45)
					ui.Frame()
				case 320:
					park(ui)
				}
			},
		},
		{
			name:   "03-mid-history-zero-shift",
			frames: 210, // 3.5s @ 60fps
			setup: func(dark bool) (*View, *n.Tester) {
				v := makeFixture("策略 D · 历史中段充足空间零位移", 4, false, true)
				ui := n.NewTester(v.View, 1240, 760)
				ui.SetDark(dark)
				ui.SetScale(2)
				ui.Advance(time.Second)
				for i, row := range v.transcriptRows(v.Model.Details["s"].Items) {
					if row.group != "" {
						v.lists["s"].ScrollToRow(i+1, 210, n.Animation{Duration: 80 * time.Millisecond})
						break
					}
				}
				ui.Frame()
				ui.Advance(time.Second)
				park(ui)
				return v, ui
			},
			step: func(t *testing.T, v *View, ui *n.Tester, frame int) {
				switch frame {
				case 30:
					hover(ui, "4 次工具调用")
				case 45:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 120:
					hover(ui, "4 次工具调用")
				case 135:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 170:
					park(ui)
				}
			},
		},
		{
			name:   "04-live-running-follow-end",
			frames: 330, // 5.5s @ 60fps
			setup: func(dark bool) (*View, *n.Tester) {
				v := makeFixture("策略 D · 运行中贴底续流", 4, true, false)
				ui := n.NewTester(v.View, 1240, 760)
				ui.SetDark(dark)
				ui.SetScale(2)
				ui.Advance(time.Second)
				park(ui)
				return v, ui
			},
			step: func(t *testing.T, v *View, ui *n.Tester, frame int) {
				appendLiveCall := func(idx int, cmd string) {
					d := v.Model.Details["s"]
					d.Items[len(d.Items)-1].Final = true
					d.Items[len(d.Items)-1].Status = "completed"
					d.Items = append(d.Items, domain.Item{
						ID:           fmt.Sprintf("live-stream-%d", idx),
						TurnID:       "t",
						Kind:         "tool",
						Presentation: "command",
						Name:         cmd,
						Text:         "ok   shioji/internal/ui",
						Status:       "running",
					})
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
				}
				switch frame {
				case 30:
					hover(ui, "4 次工具调用")
				case 45:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 115:
					appendLiveCall(1, "go test ./third_party/mygo/ui -run KeepRowReveal")
				case 175:
					appendLiveCall(2, "go test ./internal/ui -run ToolDisclosure")
				case 235:
					hover(ui, "6 次工具调用")
				case 250:
					if err := ui.Click("6 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 285:
					park(ui)
				}
			},
		},
		{
			name:   "05-live-scrolled-up-clamped",
			frames: 240, // 4.0s @ 60fps
			setup: func(dark bool) (*View, *n.Tester) {
				v := makeFixture("策略 D · 运行中历史态不抢贴底", 28, true, false)
				ui := n.NewTester(v.View, 1240, 760)
				ui.SetDark(dark)
				ui.SetScale(2)
				ui.Advance(time.Second)
				park(ui)
				return v, ui
			},
			step: func(t *testing.T, v *View, ui *n.Tester, frame int) {
				switch frame {
				case 25:
					// Slight upward scroll leaves FollowEnd while keeping heading clickable.
					ui.Scroll(n.Point{X: 900, Y: 320}, 0, -12)
					ui.Frame()
				case 55:
					hover(ui, "28 次工具调用")
				case 70:
					if err := ui.Click("28 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 155:
					hover(ui, "28 次工具调用")
				case 170:
					if err := ui.Click("28 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 200:
					park(ui)
				}
			},
		},
	}

	for _, dark := range []bool{true, false} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		for _, clip := range clips {
			t.Run(clip.name+"/"+theme, func(t *testing.T) {
				outDir := filepath.Join(root, fmt.Sprintf("%s-%s", clip.name, theme))
				t.Setenv("SHIOJI_SKILL_SNAPSHOTS", outDir)
				v, ui := clip.setup(dark)
				for frame := 0; frame < clip.frames; frame++ {
					clip.step(t, v, ui, frame)
					saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
					v.Sync()
					ui.Advance(time.Second / 60)
				}
			})
		}
	}
}
