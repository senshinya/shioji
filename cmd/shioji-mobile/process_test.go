//go:build ios || android

package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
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
				d.Items[2].Status = "completed"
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
				if _, ok := tt.Find("提示来自 6fd1de9c。"); !ok {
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
				if err := tt.Click("收起过程"); err != nil {
					t.Fatal(err)
				}
				for i := 38; i <= 56; i++ {
					capture(i)
					tt.Frame()
				}
				if _, ok := tt.Find("我先检查最近的提交。"); ok {
					t.Fatal(tt.Texts())
				}
			})
		}
	}
}
