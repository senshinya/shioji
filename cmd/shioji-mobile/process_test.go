//go:build ios || android

package main

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func TestMobileProcess(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprint(mode, dark), func(t *testing.T) {
				a, sid, _ := newMobileIndicatorTestApp(true)
				a.model.Preferences.ProcessMode = mode
				d := a.model.Details[sid]
				d.Items[0].Text = "检查 MCP 提示的来源。"
				d.Items = append(d.Items, domain.Item{ID: "check", Kind: "assistant", TurnID: "t1", Order: 2, Phase: "commentary", Text: "我先检查最近的提交。", Final: true}, domain.Item{ID: "tool", TurnID: "t1", Order: 3, ActivityOrder: 3, Kind: "tool", Presentation: "command", Name: "git log -S mcp_startup", Status: "running"})
				d.History.Last = 3
				a.model.Details[sid] = d
				width := float32(390)
				if os.Getenv("SHIOJI_TEST_PAD") != "" {
					width = 820
				}
				tt := ui.NewTester(func() {
					a.capturePost()
					bg := style.Hex("#ffffff")
					if dark {
						bg = style.Hex("#111113")
					}
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(bg)).Children(func() {
						a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
					})
				}, width, 640)
				defer tt.Close()
				tt.SetDark(dark)
				tt.SetScale(2)
				tt.Frame()
				tt.Advance(500 * time.Millisecond)
				if _, ok := tt.Find("我先检查最近的提交。"); ok != (mode == app.ProcessFold) {
					t.Fatal(tt.Texts())
				}
				if dots := detectMobileGreenDots2D(tt.Image(), 0, width, 0, 640, 2); len(dots) != 1 {
					t.Fatal(dots, tt.Texts())
				}
				if mode == app.ProcessFocus && (!tt.HasText("1 条命令") || tt.HasText(d.Items[2].Name)) {
					t.Fatal(tt.Texts())
				}
				folder := os.Getenv("SHIOJI_PROCESS_RECORDING")
				capture := func(i int) {
					if folder == "" {
						return
					}
					f, err := os.Create(filepath.Join(folder, fmt.Sprintf("%s-%t-%03d.png", mode, dark, i)))
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(f, tt.Image()); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
				capture(0)
				d.Items[2].Final = true
				d.Items[2].Status = "failed"
				if mode == app.ProcessFocus {
					clockX := func() float32 {
						label := "本轮计时，开始于 " + d.Turns[0].StartedAt.Local().Format("15:04:05")
						clock, ok := tt.Find(label)
						if !ok {
							t.Fatal(tt.Texts())
						}
						return clock.X
					}
					start := clockX()
					d.Sequence++
					a.model.Details[sid] = d
					a.Sync()
					var positions []float32
					for i := 0; i < 60; i++ {
						tt.Frame()
						positions = append(positions, clockX())
					}
					end := clockX()
					moved := false
					for _, x := range positions {
						if x < start-1 && x > end+1 {
							moved = true
						}
					}
					if !moved || !tt.HasText("1 条命令") || !tt.HasText("进行中") {
						t.Fatalf("expected animated clock and updated summary, x=%.1f -> %.1f, %v", start, end, tt.Texts())
					}
				}
				d.Items = append(d.Items, domain.Item{ID: "answer", Kind: "assistant", TurnID: "t1", Order: 4, Phase: "final_answer", Text: "提示来自 6fd1de9c。"})
				d.History.Last = 4
				d.Sequence++
				a.model.Details[sid] = d
				a.Sync()
				tt.Frame()
				for i := 1; i <= 18; i++ {
					if dots := detectMobileGreenDots2D(tt.Image(), 0, width, 0, 640, 2); len(dots) != 1 {
						t.Fatal("indicator count during answer handoff", i, dots, tt.Texts())
					}
					if i == 3 && mode == app.ProcessFold {
						if _, ok := tt.Find("提示来自 6fd1de9c。"); ok {
							t.Fatal("answer visible during fold")
						}
					}
					capture(i)
					tt.Frame()
				}
				tt.Advance(500 * time.Millisecond)
				if !tt.HasText("提示来自 6fd1de9c。") || !tt.HasText("1 条命令") || tt.HasText("1 项未成功") || tt.HasText(d.Items[2].Name) {
					t.Fatal(tt.Texts())
				}
				ms := int64(4500)
				d.Turns[0].DurationMS = &ms
				d.Turns[0].Status = domain.ExecutionCompleted
				d.Session.Status = domain.ExecutionCompleted
				d.Items[3].Final = true
				d.Sequence++
				a.model.Details[sid] = d
				a.Sync()
				tt.Frame()
				tt.Advance(time.Second)
				capture(19)
				// The right-pointing chevron is taller than it is wide. The
				// down-pointing chevron is wider, even in the Android test
				// runner where the Java text painter is unavailable.
				checkChevron := func(label string, open bool) {
					t.Helper()
					r, ok := tt.Find(label)
					if !ok {
						t.Fatal(label, tt.Texts())
					}
					img := tt.Image()
					right, top := int((r.X+r.W)*2), int(r.Y*2)
					left, bottom := right-2*conversationui.ActivityChevronSize, top+int(r.H*2)
					bg := int(img.RGBAAt(left, top).R)
					x0, x1, y0, y1 := right, left, bottom, top
					for y := top; y < bottom; y++ {
						for x := left; x < right; x++ {
							delta := int(img.RGBAAt(x, y).R) - bg
							if delta > 45 || delta < -45 {
								x0, x1 = min(x0, x), max(x1, x)
								y0, y1 = min(y0, y), max(y1, y)
							}
						}
					}
					w, h := x1-x0+1, y1-y0+1
					if w <= 0 || h <= 0 || open && w <= h || !open && h <= w {
						t.Fatalf("%s chevron ink %dx%d in %v", label, w, h, r)
					}
				}
				checkChevron("展开过程", false)
				if !tt.HasText("1 条命令") || !tt.HasText("用时 4 秒") || tt.HasText("1 项未成功") {
					t.Fatal(tt.Texts())
				}
				if err := tt.Click("展开过程"); err != nil {
					t.Fatal(err)
				}
				for i := 20; i <= 37; i++ {
					capture(i)
					tt.Frame()
				}
				tt.Advance(500 * time.Millisecond)
				if _, ok := tt.Find("我先检查最近的提交。"); !ok {
					t.Fatal(tt.Texts())
				}
				checkChevron("收起过程", true)
				if err := tt.Click("收起过程"); err != nil {
					t.Fatal(err)
				}
				for i := 38; i <= 56; i++ {
					capture(i)
					tt.Frame()
				}
				checkChevron("展开过程", false)
				if tt.HasText("我先检查最近的提交。") || !tt.HasText("1 条命令") {
					t.Fatal(tt.Texts())
				}
			})
		}
	}
}

func TestMobileProcessSummaryMotion(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			a.model.Preferences.ProcessMode = mode
			d := a.model.Details[sid]
			d.Items = append(d.Items, domain.Item{ID: "note", TurnID: "t1", Kind: "assistant", Order: 2, Phase: "commentary", Text: "核对中", Final: true})
			d.History.Last = 2
			a.model.Details[sid] = d
			tt := ui.NewTester(func() {
				a.capturePost()
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 360, 640)
			defer tt.Close()
			tt.Advance(time.Second)
			if mode == app.ProcessFold {
				if err := tt.Click("收起过程"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(500 * time.Millisecond)
			}
			width := func() float32 {
				r, ok := tt.Find("展开过程")
				if !ok {
					t.Fatal(tt.Texts())
				}
				return r.W
			}
			sync := func() {
				d.Sequence++
				d.History.Last = int64(len(d.Items))
				a.model.Details[sid] = d
				a.Sync()
				tt.Frame()
			}
			for _, add := range []bool{true, false} {
				start := width()
				if add {
					d.Items = append(d.Items, domain.Item{ID: "run", TurnID: "t1", Kind: "tool", Order: 3, Presentation: "command", Name: "git status", Final: true, Status: "completed"})
				} else {
					d.Items = d.Items[:2]
				}
				sync()
				tt.Advance(90 * time.Millisecond)
				mid := width()
				tt.Advance(200 * time.Millisecond)
				end := width()
				if mid <= min(start, end)+1 || mid >= max(start, end)-1 || tt.HasText("git status") || tt.HasText("1 条命令") != add {
					t.Fatalf("summary add=%v width %g -> %g -> %g, %v", add, start, mid, end, tt.Texts())
				}
			}
		})
	}
}

func TestMobileProcessAnswerBottomAndReceipt(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		t.Run(string(mode), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			m := a.model
			m.Preferences.ProcessMode = mode
			d := m.Details[sid]
			d.Items = append(d.Items, domain.Item{ID: "progress", TurnID: "t1", Kind: "assistant", Order: 2, Text: "检查中。", Phase: "commentary", Final: true})
			d.History.Last = 2
			m.Details[sid] = d
			editor := &mobileDraftEditor{model: m, target: mobileDraftTarget{key: m.DraftKey(), workspace: "w1", session: sid}}
			editor.Sync(m, editor.target.key, nil)
			width := float32(390)
			if os.Getenv("SHIOJI_TEST_PAD") != "" {
				width = 820
			}
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.conversationBody(nil, a.session(), m.Details[sid], nil, editor, false, firstSubmissionView{})
				})
			}, width, 640)
			defer tt.Close()
			tt.SetScale(2)
			tt.Advance(time.Second)
			d.Items = append(d.Items, domain.Item{ID: "body", TurnID: "t1", Kind: "assistant", Order: 3, Text: strings.Repeat("测试正文。\n\n", 30) + "最后一行。", Phase: "final_answer", Status: "running"})
			d.History.Last = 3
			d.Sequence++
			m.Details[sid] = d
			a.Sync()
			tt.Frame()
			tt.Advance(3 * time.Second)
			list := a.history[sid]
			gap := func() float32 {
				t.Helper()
				r, ok := tt.Find("最后一行。")
				if !ok || !list.FollowingEnd() {
					t.Fatal("not following answer")
				}
				return editor.sendScroll.composerBounds.Y - r.Y - r.H
			}
			prev := gap()
			// Same clearance as the running status in TestFullTranscriptCompletion.
			if prev < 13 || prev > 15 {
				t.Fatal("gap above composer", prev)
			}
			now := tt.Now()
			d.Items[2].Final = true
			d.Items[2].Status = "completed"
			d.Turns[0].CompletedAt = &now
			d.Turns[0].Status, d.Session.Status = domain.ExecutionCompleted, domain.ExecutionCompleted
			d.Sequence++
			m.Snapshot.Sessions[0] = d.Session
			m.Details[sid] = d
			a.Sync()
			for frame := range 24 {
				tt.Frame()
				cur := gap()
				if cur < prev-1 || cur > prev+8 || frame == 0 && cur > prev+1 {
					t.Fatalf("frame %d: gap %.1f -> %.1f", frame, prev, cur)
				}
				prev = cur
			}
			if _, ok := tt.Find("复制回复"); !ok || prev < 34 {
				t.Fatal("receipt did not open", prev)
			}
		})
	}
}

func TestMobileProcessOpenFollowsLatest(t *testing.T) {
	t.Run("running", func(t *testing.T) { checkMobileProcessFollow(t, app.ProcessFocus, false) })
	for _, mode := range []app.ProcessMode{app.ProcessFocus, app.ProcessFold} {
		t.Run(string(mode)+"/completed", func(t *testing.T) { checkMobileProcessFollow(t, mode, true) })
	}
}

func checkMobileProcessFollow(t *testing.T, mode app.ProcessMode, completed bool) {
	a, sid, _ := newMobileIndicatorTestApp(true)
	a.model.Preferences.ProcessMode = mode
	d := a.model.Details[sid]
	if mode == app.ProcessFocus {
		d.Items[0].Text = strings.Repeat("历史问题。\n", 50)
	}
	for i := range 60 {
		d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("step-", i), TurnID: "t1", Kind: "assistant", Order: int64(i + 2), Text: "检查中。", Phase: "commentary", Final: true})
	}
	if completed {
		now := time.Now()
		d.Turns[0].Status, d.Session.Status = domain.ExecutionCompleted, domain.ExecutionCompleted
		d.Turns[0].CompletedAt = &now
		d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t1", Order: int64(len(d.Items) + 1), Kind: "assistant", Phase: "final_answer", Text: "检查完成。", Final: true})
		a.model.Snapshot.Sessions[0] = d.Session
	}
	d.History.Last = int64(len(d.Items))
	a.model.Details[sid] = d
	width := float32(390)
	if os.Getenv("SHIOJI_TEST_PAD") != "" {
		width = 820
	}
	tt := ui.NewTester(func() {
		a.capturePost()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			dock := ui.Row().Style(style.Position(style.Absolute), style.Bottom(0), style.Width(style.Fill), style.Height(40))
			latest := a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, dock, firstSubmissionView{})
			latest()
		})
	}, width, 480)
	defer tt.Close()
	tt.Advance(time.Second)
	list := a.history[sid]
	if err := tt.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	for frame := range 20 {
		tt.Frame()
		if !list.FollowingEnd() {
			t.Fatal("lost follow", frame)
		}
	}
	if before, after := list.ScrollEdges(); before <= 0 || after > 1 {
		t.Fatal("not at end", before, after)
	}
	// Read back to the heading of the expanded process before collapsing.
	list.ScrollTo(2, style.Center)
	tt.Advance(time.Second)
	if list.FollowingEnd() || !tt.HasText("回到最新消息") {
		t.Fatal("expected to be reading the expanded process")
	}
	if err := tt.Click("收起过程"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !list.AtEnd() || !list.FollowingEnd() || tt.HasText("回到最新消息") {
		before, after := list.ScrollEdges()
		t.Fatalf("scroll=(%.1f,%.1f) end=%v follow=%v latest=%v", before, after, list.AtEnd(), list.FollowingEnd(), tt.HasText("回到最新消息"))
	}
}

func TestMobileFocusCloseLatestSettlesWithReveal(t *testing.T) {
	for _, tool := range []bool{false, true} {
		t.Run(fmt.Sprintf("tool=%v", tool), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			a.model.Preferences.ProcessMode = app.ProcessFocus
			d := a.model.Details[sid]
			d.Items[0].Text = strings.Repeat("历史问题。\n", 40)
			d.Items = append(d.Items, domain.Item{ID: "comment", TurnID: "t1", Order: 2, Kind: "assistant", Phase: "commentary", Text: "核对中。", Final: true})
			if tool {
				d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "t1", Kind: "tool", Order: 3, ActivityOrder: 3, Presentation: "command", Name: "git status", Status: "running"})
			}
			d.History.Last = int64(len(d.Items))
			a.model.Details[sid] = d
			tt := ui.NewTester(func() {
				a.capturePost()
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#111113"))).Children(func() {
					a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 480)
			defer tt.Close()
			tt.SetDark(true)
			tt.SetScale(2)
			tt.Advance(time.Second)
			target, ok := tt.Find("展开过程")
			if !ok {
				t.Fatal(tt.Texts())
			}
			// Changing ownership must not restart the pulse, teleport the dot,
			// or fade the whole line while an unrelated title disappears.
			var lastY float32
			var prevGreen int
			checkDot := func(frame int) {
				t.Helper()
				dots := detectMobileGreenDots2D(tt.Image(), 0, 360, 300, 480, 2)
				if len(dots) != 1 || prevGreen-dots[0].peakGreen > 15 {
					t.Fatalf("frame %d: expected one opaque live dot, got %v", frame, dots)
				}
				y := dots[0].yCenter
				if lastY != 0 && (y < lastY-12 || y > lastY+12) {
					t.Fatalf("frame %d: dot jumped %.1f -> %.1f", frame, lastY, y)
				}
				lastY, prevGreen = y, dots[0].peakGreen
			}
			checkDot(-1)
			if err := tt.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			for frame := range 15 {
				tt.Frame()
				checkDot(frame)
			}
			tt.Advance(time.Second)
			prevGreen = 0
			checkDot(-1)
			start, _ := tt.Find("收起过程")
			if err := tt.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
			prev := start.Y
			for frame := range 18 {
				tt.Frame()
				r, ok := tt.Find("展开过程")
				if !ok || !a.history[sid].FollowingEnd() || tt.HasText("查看过程") {
					t.Fatal(frame, tt.Texts())
				}
				if r.Y < prev-1 || r.Y > target.Y+1 || frame >= 9 && r.Y < target.Y-1 || frame == 0 && r.Y-start.Y > (target.Y-start.Y)/2 {
					t.Fatalf("frame %d: heading %.2f -> %.2f, target %.2f", frame, prev, r.Y, target.Y)
				}
				checkDot(frame)
				prev = r.Y
			}
		})
	}
}

func TestMobileProcessDelegationHandoff(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			a.model.Preferences.ProcessMode = mode
			d := a.model.Details[sid]
			d.Items = []domain.Item{
				{ID: "report", Kind: "delegation_batch_report", Order: 1, Final: true, DelegationReport: &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "child", Title: "审查", State: domain.DelegatedStateCompleted}}}},
				{ID: "wake", Kind: "activity", TurnID: "t1", Order: 2, Presentation: domain.WorkContinuationPresentation, Status: "sent", Final: true},
				{ID: "answer", Kind: "assistant", Phase: "final_answer", TurnID: "t1", Order: 3, Text: "汇总完成", Final: true},
			}
			d.History.Last = 3
			d.Turns[0].Status = domain.ExecutionCompleted
			d.Session.Status = domain.ExecutionCompleted
			a.model.Snapshot.Sessions[0] = d.Session
			a.model.Details[sid] = d
			width := float32(390)
			if os.Getenv("SHIOJI_TEST_PAD") != "" {
				width = 820
			}
			tt := ui.NewTester(func() {
				a.capturePost()
				a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			}, width, 640)
			defer tt.Close()
			tt.Frame()
			tt.Advance(time.Second)
			const caption = "受管子会话已完成，自动继续 · 审查"
			if tt.HasText(caption) || !tt.HasText("汇总完成") {
				t.Fatal(tt.Texts())
			}
			if err := tt.Click("展开过程"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			header, ok := tt.Find("收起过程")
			marker, shown := tt.Find(caption)
			answer, visible := tt.Find("汇总完成")
			if !ok || !shown || !visible || header.Y >= marker.Y || marker.Y >= answer.Y {
				t.Fatalf("header=%v marker=%v answer=%v texts=%v", header, marker, answer, tt.Texts())
			}
			if err := tt.Click("收起过程"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if tt.HasText(caption) || !tt.HasText("汇总完成") {
				t.Fatal(tt.Texts())
			}
		})
	}
}

func TestMobileProcessMaintenance(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		t.Run(string(mode), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			a.model.Preferences.ProcessMode = mode
			d := a.model.Details[sid]
			d.Items = []domain.Item{
				{ID: "context-command:op", TurnID: "t1", Kind: "command", Presentation: "compact", Order: 1, Final: true},
				{ID: "result", TurnID: "t1", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Order: 2, ActivityOrder: 1, Status: "running"},
			}
			d.History.Last = 2
			d.Turns[0].Presentation = "compaction"
			d.Session.ContextAction = &domain.ContextAction{OperationID: "op", SourceRef: d.Session.ThreadID, TurnID: "t1", State: d.Session.Status}
			a.model.Snapshot.Sessions[0] = d.Session
			a.model.Details[sid] = d
			tt := ui.NewTester(func() {
				a.capturePost()
				a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			}, 390, 640)
			defer tt.Close()
			tt.Frame()
			tt.Advance(time.Second)
			if !tt.HasText("正在压缩上下文") {
				t.Fatal(tt.Texts())
			}
			d.Sequence++
			d.Session.Status = domain.ExecutionCompleted
			d.Turns[0].Status = d.Session.Status
			d.Session.ContextAction = &domain.ContextAction{OperationID: "op", SourceRef: d.Session.ThreadID, TurnID: "t1", State: d.Session.Status}
			d.Items[1].Status = "completed"
			d.Items[1].Final = true
			d.Items[1].Name = "上下文已压缩"
			a.model.Snapshot.Sessions[0] = d.Session
			a.model.Details[sid] = d
			a.Sync()
			tt.Frame()
			tt.Advance(time.Second)
			if tt.HasText("上下文已压缩") || tt.HasText("正在压缩上下文") {
				t.Fatal(tt.Texts())
			}
			if err := tt.Click("展开过程"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if !tt.HasText("上下文已压缩") {
				t.Fatal(tt.Texts())
			}
		})
	}
}

func TestMobileProcessNoEmptyActivityDisclosure(t *testing.T) {
	for _, mode := range []app.ProcessMode{app.ProcessFold, app.ProcessFocus} {
		a, sid, _ := newMobileIndicatorTestApp(true)
		a.model.Preferences.ProcessMode = mode
		d := a.model.Details[sid]
		d.Items = append(d.Items, domain.Item{Kind: "activity", Presentation: "agents", ID: "agent", TurnID: "t1", Order: 2, Final: true}, domain.Item{Kind: "assistant", TurnID: "t1", Text: "已完成检查", ID: "a", Order: 3, Phase: "final_answer", Final: true})
		d.History.Last = 3
		a.model.Details[sid] = d
		tt := ui.NewTester(func() {
			a.capturePost()
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		}, 390, 640)
		tt.Frame()
		tt.Advance(time.Second)
		if _, ok := tt.Find("展开过程"); ok || !tt.HasText("已完成检查") {
			t.Fatal(mode, tt.Texts())
		}
		tt.Close()
	}
}

func TestMobileFocusOpenShowsExistingProseAndStreamsOnlyAdditions(t *testing.T) {
	a, sid, _ := newMobileIndicatorTestApp(true)
	a.model.Preferences.ProcessMode = app.ProcessFocus
	tt := ui.NewTester(func() {
		a.capturePost()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	defer tt.Close()
	tt.Advance(time.Second)
	d := a.model.Details[sid]
	d.Items = append(d.Items,
		domain.Item{ID: "first", TurnID: "t1", Kind: "assistant", Order: 2, Phase: "commentary", Text: "第一段已在折叠期间完成。", Final: true},
		domain.Item{ID: "live", TurnID: "t1", Kind: "assistant", Order: 3, Phase: "commentary", Text: "第二段还有后续内容。"})
	d.History.Last = 3
	sync := func() {
		d.Sequence++
		a.model.Details[sid] = d
		a.Sync()
		tt.Frame()
	}
	sync()
	tt.Advance(time.Second)
	open := func() {
		t.Helper()
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(65 * time.Millisecond)
		tail := &a.transcriptRuntimeFor(sid).tail
		for _, item := range d.Items[1:] {
			entry := tail.streams[item.ID]
			if entry == nil || entry.revealing || !tail.arrivals[item.ID].IsZero() || !tt.HasText(item.Text) {
				t.Fatalf("replayed %s on expand: %v", item.ID, tt.Texts())
			}
		}
	}
	open()
	prefix := d.Items[2].Text
	d.Items[2].Text += strings.Repeat("继续输出。", 12) + "新增结尾。"
	sync()
	if !tt.HasText(prefix) || tt.HasText("新增结尾。") {
		t.Fatal("new suffix did not stream separately", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	if !tt.HasText("新增结尾。") {
		t.Fatal("missing new suffix", tt.Texts())
	}
	if err := tt.Click("收起过程"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	d.Items[2].Text += "折叠时新增的内容。"
	sync()
	tt.Advance(time.Second)
	open()
}

func TestMobileProcessAnswerEntranceFollowsMeasuredHeight(t *testing.T) {
	a, sid, _ := newMobileIndicatorTestApp(true)
	m := a.model
	m.Preferences.ProcessMode = app.ProcessFocus
	d := m.Details[sid]
	d.Items[0].Text = strings.Repeat("历史问题。\n", 40)
	d.Items = append(d.Items, domain.Item{ID: "progress", TurnID: "t1", Kind: "assistant", Order: 2, Text: "检查中。", Phase: "commentary", Final: true})
	d.History.Last = 2
	m.Details[sid] = d
	tt := ui.NewTester(func() {
		a.capturePost()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.renderTranscript(nil, a.session(), m.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 480)
	defer tt.Close()
	tt.Advance(time.Second)
	list := a.history[sid]
	header, ok := tt.Find("展开过程")
	start, _ := list.ScrollEdges()
	if !ok || start <= 0 {
		t.Fatal("missing process at the end of a long conversation")
	}
	d.Items = append(d.Items, domain.Item{ID: "answer", TurnID: "t1", Order: 3, Kind: "assistant", Phase: "final_answer", Text: strings.Repeat("这是一段连续文字。", 12)})
	d.History.Last = 3
	d.Sequence++
	m.Details[sid] = d
	a.Sync()
	prev := start
	for frame := range 40 {
		tt.Frame()
		cur, gap := list.ScrollEdges()
		r, ok := tt.Find("展开过程")
		if !ok || !list.FollowingEnd() || gap > 1 || math.Abs(float64(r.Y-header.Y+cur-start)) > 1 {
			t.Fatalf("frame %d: indicator and scroll diverged, y=%g scroll=%g gap=%g", frame, r.Y, cur, gap)
		}
		if cur < prev-.5 || cur > prev+15 || frame == 0 && cur > start+3 {
			t.Fatalf("frame %d: scroll jumped %g -> %g", frame, prev, cur)
		}
		prev = cur
	}
	if prev-start < 60 {
		t.Fatal("answer failed to open")
	}
}
