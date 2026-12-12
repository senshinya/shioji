package ui

import (
	"fmt"
	"os"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestTurnUsageLayeredDisclosureHoverPopover(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			v := New(layoutModel(), nil, "")
			ended := time.Date(2026, 12, 3, 16, 50, 0, 0, time.Local)
			duration := int64(193000)
			input, output, cached, reasoning, cacheWrite := int64(6124361), int64(81924), int64(5756300), int64(12929), int64(194371)
			cost := 8.6495
			turn := domain.Turn{
				ID:                    "t",
				Status:                domain.ExecutionCompleted,
				CompletedAt:           &ended,
				DurationMS:            &duration,
				InputTokens:           &input,
				OutputTokens:          &output,
				CachedInputTokens:     &cached,
				ReasoningOutputTokens: &reasoning,
				CacheWriteTokens:      &cacheWrite,
				CostUSD:               &cost,
				Model:                 "claude-opus-4-6",
			}
			ui := n.NewTester(func() {
				theme := applyAppearance(v.Model.Preferences)
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Background(s.Palette.Background)).Children(func() {
					n.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
						n.Text("已核对会话索引与草稿归属，恢复链路未发现跨设备串写。").Style(s.FontSize(13), s.FixedLineHeight(21))
						v.turnFooter(theme, turn)
						n.Spacer().Style(s.Height(340), s.NoShrink(true))
					})
				})
			}, 640, 340)
			ui.SetDark(dark)
			ui.Advance(time.Second)

			const layer1 = "输入 6.1M · 输出 81.9k · $8.65"
			trigger, ok := ui.Find(layer1)
			if !ok {
				t.Fatalf("layer-1 usage summary missing: %v", ui.Texts())
			}
			if ui.HasText("缓存读取") || ui.HasText("6,124,361") || ui.HasText("$8.6495") {
				t.Fatal("layer-2 details should stay hidden at rest")
			}
			saveNativeSkillImage(t, ui, fmt.Sprintf("usage-claude-%v-rest.png", dark))

			x, y := trigger.X+trigger.W/2, trigger.Y+trigger.H/2
			ui.MoveTo(n.Point{X: x, Y: y})
			ui.Advance(250 * time.Millisecond)
			if ui.HasText("本轮用量详情") {
				t.Fatal("brief pointer hover opened the usage popover")
			}
			ui.MoveTo(n.Point{X: 10, Y: 10})
			ui.Advance(time.Second)
			if ui.HasText("本轮用量详情") {
				t.Fatal("leaving the trigger did not cancel the pending popover")
			}
			ui.MoveTo(n.Point{X: x, Y: y})
			ui.Advance(250 * time.Millisecond)
			ui.Scroll(n.Point{X: x, Y: y}, 0, 5)
			ui.Advance(200 * time.Millisecond)
			moved, ok := ui.Find(layer1)
			if !ok || moved.Y == trigger.Y || y < moved.Y || y > moved.Y+moved.H {
				t.Fatalf("scroll should move the usage row while keeping it under the pointer: was %+v, now %+v", trigger, moved)
			}
			if ui.HasText("本轮用量详情") {
				t.Fatal("usage popover opened before the pointer settled over the scrolled row")
			}
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, fmt.Sprintf("usage-claude-%v-hover.png", dark))

			for _, want := range []string{
				"本轮用量详情", "$8.6495",
				"6,124,361", "缓存读取", "5,756,300", "94%", "缓存写入", "194,371", "常规输入", "173,690",
				"81,924", "思考", "12,929", "16%", "正文与工具", "68,995", "84%",
				"总计 6,206,285", "claude-opus-4-6",
			} {
				if !ui.HasText(want) {
					t.Errorf("layer-2 popover missing %q (texts: %v)", want, ui.Texts())
				}
			}
		})
	}
}

func TestTurnUsageCodexOmitsAbsentSubsetsAndMissingUsageHasNoPopover(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			v := New(layoutModel(), nil, "")
			ended := time.Date(2026, 12, 3, 16, 42, 0, 0, time.Local)
			duration := int64(48000)
			input, output, cached := int64(882383), int64(3932), int64(847616)
			codexTurn := domain.Turn{
				ID:                "codex",
				Status:            domain.ExecutionCompleted,
				CompletedAt:       &ended,
				DurationMS:        &duration,
				InputTokens:       &input,
				OutputTokens:      &output,
				CachedInputTokens: &cached,
				Model:             "gpt-5.4",
			}
			ui := n.NewTester(func() {
				theme := applyAppearance(v.Model.Preferences)
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Background(s.Palette.Background)).Children(func() {
					n.Text("已补齐回归检查，迟到用量补报不再触发消息跳动。").Style(s.FontSize(13), s.FixedLineHeight(21))
					v.turnFooter(theme, codexTurn)
				})
			}, 640, 300)
			ui.SetDark(dark)
			ui.Advance(time.Second)

			trigger, ok := ui.Find("输入 882.4k · 输出 3.9k")
			if !ok {
				t.Fatalf("codex layer-1 usage summary missing: %v", ui.Texts())
			}
			ui.MoveTo(n.Point{X: trigger.X + trigger.W/2, Y: trigger.Y + trigger.H/2})
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, fmt.Sprintf("usage-codex-%v-hover.png", dark))
			for _, want := range []string{"882,383", "缓存读取", "847,616", "96%", "常规输入", "34,767", "3,932", "总计 886,315", "gpt-5.4"} {
				if !ui.HasText(want) {
					t.Errorf("codex popover missing %q", want)
				}
			}
			for _, absent := range []string{"缓存写入", "思考", "正文与工具", "$"} {
				if ui.HasText(absent) {
					t.Errorf("codex popover should omit %q", absent)
				}
			}
		})
	}

	// Missing usage stays static without a hover popover.
	v := New(layoutModel(), nil, "")
	missing := domain.Turn{ID: "missing", Status: domain.ExecutionCompleted}
	ui := n.NewTester(func() {
		theme := applyAppearance(v.Model.Preferences)
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Background(s.Palette.Background)).Children(func() { v.turnFooter(theme, missing) })
	}, 640, 200)
	ui.Advance(time.Second)
	usage, ok := ui.Find("输入 — · 输出 —")
	if !ok {
		t.Fatalf("missing usage summary not found: %v", ui.Texts())
	}
	before := copyFrame(ui)
	ui.MoveTo(n.Point{X: usage.X + usage.W/2, Y: usage.Y + usage.H/2})
	ui.Advance(time.Second)
	after := ui.Image()
	for y := 0; y < 200; y++ {
		for x := 0; x < 640; x++ {
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				t.Fatal("hovering unknown usage must not change pixels or open a popover")
			}
		}
	}
}

func TestTurnUsageAntigravityShowsFiveTokenCountersWithoutCost(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			v := New(layoutModel(), nil, "")
			ended := time.Date(2026, 12, 3, 16, 48, 0, 0, time.Local)
			duration := int64(94000)
			input, output, cached, cacheWrite, reasoning := int64(366700), int64(7300), int64(273800), int64(41200), int64(2180)
			agyTurn := domain.Turn{
				ID:                    "agy",
				Status:                domain.ExecutionCompleted,
				CompletedAt:           &ended,
				DurationMS:            &duration,
				InputTokens:           &input,
				OutputTokens:          &output,
				CachedInputTokens:     &cached,
				CacheWriteTokens:      &cacheWrite,
				ReasoningOutputTokens: &reasoning,
				Model:                 "gemini-3.1-pro",
			}
			ui := n.NewTester(func() {
				theme := applyAppearance(v.Model.Preferences)
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Background(s.Palette.Background)).Children(func() {
					n.Text("已完成 Antigravity 用量归一化，包含缓存读写与思考计数。").Style(s.FontSize(13), s.FixedLineHeight(21))
					v.turnFooter(theme, agyTurn)
				})
			}, 640, 340)
			ui.SetDark(dark)
			ui.Advance(time.Second)

			trigger, ok := ui.Find("输入 366.7k · 输出 7.3k")
			if !ok {
				t.Fatalf("antigravity layer-1 usage summary missing: %v", ui.Texts())
			}
			ui.MoveTo(n.Point{X: trigger.X + trigger.W/2, Y: trigger.Y + trigger.H/2})
			ui.Advance(time.Second)
			saveNativeSkillImage(t, ui, fmt.Sprintf("usage-agy-%v-hover.png", dark))
			for _, want := range []string{
				"366,700", "缓存读取", "273,800", "75%", "缓存写入", "41,200", "11%", "常规输入", "51,700", "14%",
				"7,300", "思考", "2,180", "30%", "正文与工具", "5,120", "70%",
				"总计 374,000", "gemini-3.1-pro",
			} {
				if !ui.HasText(want) {
					t.Errorf("antigravity popover missing %q", want)
				}
			}
			if ui.HasText("$") {
				t.Errorf("antigravity popover should omit cost when unreported: %v", ui.Texts())
			}
		})
	}
}

func TestLateTurnUsageKeepsNextMessageInPlace(t *testing.T) {
	for _, width := range []int{850, 1440} {
		for _, dark := range []bool{false, true} {
			name := fmt.Sprintf("%d-dark-%v", width, dark)
			t.Run(name, func(t *testing.T) {
				record := os.Getenv("SHIOJI_SKILL_SNAPSHOTS") != ""
				m := layoutModel()
				d := m.Details["s"]
				ended := time.Date(2026, 12, 3, 16, 50, 0, 0, time.Local)
				duration := int64(193000)
				d.Items = []domain.Item{
					{ID: "reply", TurnID: "t1", Kind: "assistant", Text: "已检查会话索引。", Final: true},
					{ID: "next", TurnID: "t2", Kind: "user", Text: "继续检查工作区草稿。", Status: "sent", Final: true},
					{ID: "tail", TurnID: "t2", Kind: "assistant", Text: "草稿已保留。", Final: true},
				}
				d.Turns = []domain.Turn{
					{ID: "t1", Status: domain.ExecutionCompleted, CompletedAt: &ended, DurationMS: &duration},
					{ID: "t2", Status: domain.ExecutionCompleted},
				}
				m.Details["s"] = d
				v := New(m, nil, "")
				ui := n.NewTester(v.View, float32(width), 700)
				ui.SetDark(dark)
				v.Sync()
				ui.Advance(time.Second)
				before := v.historyRowBounds["next"]
				footer := v.historyRowBounds["turn-footer:t1"]
				if before.H == 0 || footer.H == 0 {
					t.Fatal("missing next message or completed reply footer")
				}
				if record {
					saveNativeSkillImage(t, ui, name+"-frame-00.png")
				}
				input, output, cache, reasoning, writeCache := int64(6124361), int64(81924), int64(5756300), int64(12929), int64(194371)
				cost := 8.6495
				turn := d.Turns[0]
				turn.InputTokens, turn.OutputTokens, turn.CachedInputTokens = &input, &output, &cache
				turn.ReasoningOutputTokens, turn.CacheWriteTokens, turn.CostUSD = &reasoning, &writeCache, &cost
				if err := m.ApplyEvent(domain.Event{Sequence: 1, SessionID: "s", Type: "turn", Turn: &turn}); err != nil {
					t.Fatal(err)
				}
				v.Sync()
				ui.Frame()
				var maximumShift float32
				for frame := 1; frame <= 16; frame++ {
					ui.Advance(time.Second / 60)
					maximumShift = max(maximumShift, v.historyRowBounds["next"].Y-before.Y, before.Y-v.historyRowBounds["next"].Y)
					if record && frame%2 == 0 {
						saveNativeSkillImage(t, ui, fmt.Sprintf("%s-frame-%02d.png", name, frame/2))
					}
				}
				saveNativeSkillImage(t, ui, name+"-reported.png")
				t.Logf("next message Y %.1f → %.1f DIP (max %.1f), footer H %.1f → %.1f DIP", before.Y, v.historyRowBounds["next"].Y, maximumShift, footer.H, v.historyRowBounds["turn-footer:t1"].H)
				if maximumShift > .5 || v.historyRowBounds["turn-footer:t1"].H != footer.H {
					t.Error("late turn usage moved an established transcript row")
				}
				const summary = "输入 6.1M · 输出 81.9k · $8.65"
				if !ui.HasText(summary) {
					t.Fatalf("missing compact layer-1 summary %q: %v", summary, ui.Texts())
				}
				trigger, ok := ui.Find(summary)
				if !ok {
					t.Fatal("unable to locate compact usage trigger")
				}
				ui.MoveTo(n.Point{X: trigger.X + trigger.W/2, Y: trigger.Y + trigger.H/2})
				ui.Advance(time.Second)
				if !ui.HasText("本轮用量详情") || !ui.HasText("6,124,361") || !ui.HasText("$8.6495") {
					t.Errorf("layer-2 details popover did not open on hover: %v", ui.Texts())
				}
				if record {
					saveNativeSkillImage(t, ui, name+"-usage-details.png")
				}
			})
		}
	}
}

func TestInterleavedLateOutputHasOneFooterPerTurn(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Items = []domain.Item{{ID: "first", Kind: "assistant", TurnID: "old", Text: "旧轮正文", Final: true}, {ID: "second", Kind: "assistant", TurnID: "t", Text: "当前正文", Final: true}, {ID: "late", Kind: "assistant", TurnID: "old", Text: "旧轮迟到输出", Final: true}, {ID: "tool", Kind: "tool", TurnID: "t", Name: "当前轮工具", Final: true}}
	turns := map[string]domain.Turn{"old": {ID: "old", Status: "completed"}, "t": {ID: "t", Status: "running"}}
	v.Model.Details["s"] = d
	rows := withTurnFooters(v.transcriptRows(d.Items), turns)
	count := map[string]int{}
	for _, row := range rows {
		if row.footer != "" {
			count[row.footer]++
		}
	}
	if count["old"] != 1 || count["t"] != 1 {
		t.Fatal("interleaved turns create duplicate native footer identities", count)
	}
}

func TestCompletedFooterShowsCopyEndTimeDurationAndUsageInOrder(t *testing.T) {
	m := layoutModel()
	ended := time.Date(2026, 11, 5, 23, 34, 56, 0, time.Local)
	duration, input, output, cached := int64(125900), int64(1800), int64(320), int64(640)
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "reply", TurnID: "t", Kind: "assistant", Text: "Reply.", Final: true}}
	d.Turns = []domain.Turn{{ID: "t", Status: "completed", CompletedAt: &ended, DurationMS: &duration, InputTokens: &input, OutputTokens: &output, CachedInputTokens: &cached}}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	var right float32
	for _, label := range []string{"复制回复", "从这里分叉", "结束时间：23:34", "用时 2分5秒", "本轮用量"} {
		r, ok := ui.Find(label)
		if !ok || right > 0 && r.X-right < 7.5 {
			t.Fatalf("footer field missing or out of order: %s %+v", label, r)
		}
		right = r.X + r.W
	}
	if ui.HasText("本轮完成") || !ui.HasText("输入 1.8k · 输出 320") {
		t.Fatal("completed footer still uses completion label or loses usage")
	}
}

func TestCopyReplyPreservesMarkdownAndExcludesOtherTurnAndTools(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{ID: "old", TurnID: "old", Kind: "assistant", Text: "Earlier reply.", Final: true},
		{ID: "user", TurnID: "t", Kind: "user", Text: "Do the work.", Final: true},
		{ID: "a", TurnID: "t", Kind: "assistant", Text: "First paragraph.", Final: true},
		{ID: "progress", TurnID: "t", Kind: "assistant", Phase: "commentary", Text: "Checking now.", Final: true},
		{ID: "tool", TurnID: "t", Kind: "tool", Name: "command", Text: "private tool output", Final: true},
		{ID: "b", TurnID: "t", Kind: "assistant", Text: "**Result**\n\n```go\nreturn 1\n```", Final: true},
	}
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	m.Details["s"] = d
	m.Drafts["session:s"] = "ordinary draft"
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	ui.SetClipboard("previous clipboard")
	if err := ui.Click("复制回复"); err != nil {
		t.Fatal(err)
	}
	want := "First paragraph.\n\n**Result**\n\n```go\nreturn 1\n```"
	if got := ui.Clipboard(); got != want {
		t.Fatalf("wrong reply copied: %q", got)
	}
	if m.Drafts["session:s"] != "ordinary draft" {
		t.Fatal("copy changes composer draft")
	}
}

func TestInsertedInputKeepsNativeReplyFooterOnEachSide(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			m := layoutModel()
			if dark {
				m.Preferences.Appearance = "dark"
			}
			m.WorkerMinor = 9
			m.Readiness.Capabilities.Fork = true
			d := m.Details["s"]
			d.Session.ThreadID = "thread"
			start := time.Date(2026, 11, 22, 12, 0, 0, 0, time.Local)
			inserted, ended := start.Add(80*time.Second), start.Add(3*time.Minute)
			duration, input := ended.Sub(start).Milliseconds(), int64(100)
			items := []domain.Item{
				{ID: "prompt", TurnID: "t", Kind: "user", Text: "Original question", Status: "sent", SentAt: &start},
				{ID: "a", TurnID: "t", Kind: "assistant", Text: "**First part**", Final: true},
				{ID: "tool", TurnID: "t", Kind: "tool", Name: "command", Text: "Tool output", Final: true},
				{ID: "b", TurnID: "t", Kind: "assistant", Text: "More before insertion", Final: true},
				{ID: "steer", TurnID: "t", Kind: "user", Text: "Inserted question", Status: "dispatching", SentAt: &inserted},
				{ID: "c", TurnID: "t", Kind: "assistant", Text: "Reply after insertion", Final: true},
			}
			d.Items = items[:4]
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &start}}
			d.Session.Status = domain.ExecutionRunning
			m.Details["s"], m.Snapshot.Sessions[0] = d, d.Session
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1080, 900)
			ui.SetDark(dark)
			record := os.Getenv("SHIOJI_REPLY_FOOTER_RECORDING") != ""
			frame := 0
			pause := func(frames int) {
				t.Helper()
				if !record {
					ui.Advance(time.Duration(frames) * (time.Second / 30))
					return
				}
				for range frames {
					ui.Advance(time.Second / 30)
					saveNativeSkillImage(t, ui, fmt.Sprintf("inserted-reply-%v-%04d.png", dark, frame))
					frame++
				}
			}
			pause(24)
			d.Items = items[:5]
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			pause(21)
			if ui.HasText("轮次中途无法分叉") {
				t.Fatal("an unconfirmed insertion created a reply footer")
			}

			d.Items[4].Status = "sent"
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			pause(30)
			saveNativeSkillImage(t, ui, fmt.Sprintf("inserted-reply-live-%v.png", dark))
			if !ui.HasText("轮次中途无法分叉") || !ui.HasText("进行中") {
				t.Fatal("the reply footer and running status must coexist after an accepted insertion", ui.Texts())
			}
			d.Items = items
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			pause(24)

			d.Turns[0] = domain.Turn{ID: "t", Status: domain.ExecutionCompleted, StartedAt: &start, CompletedAt: &ended, DurationMS: &duration, InputTokens: &input}
			d.Session.Status = domain.ExecutionCompleted
			m.Details["s"], m.Snapshot.Sessions[0] = d, d.Session
			v.Sync()
			ui.Frame()
			pause(30)
			saveNativeSkillImage(t, ui, fmt.Sprintf("inserted-reply-completed-%v.png", dark))

			first := v.historyRowBounds["reply-before:steer"]
			last := v.historyRowBounds["turn-footer:t"]
			if first.H <= 0 || first.Y <= v.historyRowBounds["b"].Y || first.Y >= v.historyRowBounds["steer"].Y || last.Y <= v.historyRowBounds["c"].Y {
				t.Fatal("reply footers must follow the replies on each side of the inserted message", first, last)
			}
			cutoff, cutoffOK := ui.Find("结束时间：12:01")
			fork, forkOK := ui.Find("轮次中途无法分叉")
			terminalFork, terminalForkOK := ui.Find("从这里分叉")
			if !cutoffOK || !forkOK || !terminalForkOK || fork.X >= cutoff.X || terminalFork.Y <= fork.Y || !ui.HasText("用时 1分20秒") || !ui.HasText("用时 3分0秒") {
				t.Fatal("missing segment metrics or fork affordance", ui.Texts())
			}
			var usageCount int
			for _, text := range ui.Texts() {
				if text == "本轮用量" {
					usageCount++
				}
			}
			if usageCount != 1 || !ui.HasText("输入 100 · 输出 —") {
				t.Fatal("turn usage must appear only after the terminal reply", ui.Texts())
			}
			ui.MoveTo(n.Point{X: fork.X + fork.W/2, Y: fork.Y + fork.H/2})
			pause(36)
			if !ui.HasText("只支持在轮次边界分叉") {
				t.Fatal("disabled fork has no explanation")
			}
			if err := ui.Click("复制回复"); err != nil {
				t.Fatal(err)
			}
			if got := ui.Clipboard(); got != "**First part**\n\nMore before insertion" {
				t.Fatal("copy crossed the insertion boundary", got)
			}
			pause(24)
			copy, _ := ui.Find("复制回复")
			ui.ClickAt(n.Point{X: copy.X + copy.W/2, Y: terminalFork.Y + terminalFork.H/2})
			if got := ui.Clipboard(); got != "Reply after insertion" {
				t.Fatal("copy after the insertion included earlier text", got)
			}
			pause(30)
		})
	}
}

func TestCompletedFooterLeavesMissingMetricsUnknown(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "reply", TurnID: "t", Kind: "assistant", Text: "Saved reply", Final: true}}
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	if !ui.HasText("用时 —") || !ui.HasText("输入 — · 输出 —") {
		t.Fatal("unknown metrics were hidden or fabricated")
	}
	if _, ok := ui.Find("结束时间：—"); !ok {
		t.Fatal("missing end-time placeholder")
	}
}

func TestCopyWithoutAssistantTextKeepsClipboard(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "tool", TurnID: "t", Kind: "tool", Name: "command", Text: "tool output", Final: true}}
	d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1440, 900)
	ui.SetClipboard("keep clipboard")
	if err := ui.Click("复制回复"); err != nil {
		t.Fatal(err)
	}
	if ui.HasText("已复制") {
		t.Fatal("empty reply reports a successful copy")
	}
	if got := ui.Clipboard(); got != "keep clipboard" {
		t.Fatal("empty reply erased clipboard", got)
	}
}

func TestFooterCopyIconAlignsWithReplyInk(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := layoutModel()
		d := m.Details["s"]
		d.Items = []domain.Item{{ID: "reply", TurnID: "t", Kind: "assistant", Text: "Reply.", Final: true}}
		ended := time.Date(2026, 11, 5, 23, 34, 0, 0, time.Local)
		d.Turns = []domain.Turn{{ID: "t", Status: "completed", CompletedAt: &ended}}
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, 1440, 900)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		inkLeft := func(r n.Rect) int {
			im := ui.Image()
			bg := im.RGBAAt(int(r.X)-2, int(r.Y+r.H/2))
			for x := int(r.X); x < int(r.X+r.W); x++ {
				for y := int(r.Y); y < int(r.Y+r.H); y++ {
					p := im.RGBAAt(x, y)
					delta := int(p.R) - int(bg.R)
					if delta > 20 || delta < -20 {
						return x
					}
				}
			}
			t.Fatal("missing rendered ink", r)
			return 0
		}
		reply, _ := ui.Find("Reply.")
		copy, _ := ui.Find("复制回复")
		inkCenterY := func(r n.Rect) float32 {
			im := ui.Image()
			bg := im.RGBAAt(int(r.X)-2, int(r.Y+r.H/2))
			top, bottom := im.Bounds().Max.Y, -1
			for y := int(r.Y); y < int(r.Y+r.H); y++ {
				for x := int(r.X); x < int(r.X+r.W); x++ {
					p := im.RGBAAt(x, y)
					delta := int(p.R) - int(bg.R)
					if delta > 20 || delta < -20 {
						top = min(top, y)
						bottom = max(bottom, y)
					}
				}
			}
			if bottom < 0 {
				t.Fatal("missing footer ink", r)
			}
			return float32(top+bottom) / 2
		}
		endedText, _ := ui.Find("结束时间：23:34")
		vertical := inkCenterY(copy) - inkCenterY(endedText)
		if vertical > 1 || vertical < -1 {
			t.Fatal("copy icon is not vertically centered with end time", dark, vertical)
		}
		delta := inkLeft(copy) - inkLeft(reply)
		if delta > 2 || delta < -2 {
			t.Fatal("copy glyph is inset from message text", dark, delta, reply, copy)
		}
	}
}

func TestCopyReplyShowsTemporaryCheckAndRestartsItsTimer(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		m := layoutModel()
		d := m.Details["s"]
		d.Items = []domain.Item{{ID: "reply", TurnID: "t", Kind: "assistant", Text: "Copy this reply.", Final: true}}
		d.Turns = []domain.Turn{{ID: "t", Status: "completed"}}
		m.Details["s"] = d
		ui := n.NewTester(New(m, nil, "").View, 1440, 900)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		before, _ := ui.Find("复制回复")
		if err := ui.Click("复制回复"); err != nil {
			t.Fatal(err)
		}
		if !ui.HasText("已复制") || ui.Clipboard() != "Copy this reply." {
			t.Fatal("copy gives no success feedback")
		}
		ui.Advance(1500 * time.Millisecond)
		if !ui.HasText("已复制") {
			t.Fatal("copy feedback disappears too early")
		}
		ui.Click("复制回复")
		ui.Advance(time.Second)
		if !ui.HasText("已复制") {
			t.Fatal("repeated copy does not extend feedback")
		}
		during, _ := ui.Find("复制回复")
		ui.Advance(1200 * time.Millisecond)
		after, _ := ui.Find("复制回复")
		if ui.HasText("已复制") {
			t.Fatal("copy icon does not restore after the delay")
		}
		if before != during || during != after {
			t.Fatal("copy feedback changes footer geometry", before, during, after)
		}
	}
}
