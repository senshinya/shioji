package main

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func inkCenterY(img *image.RGBA, x0, y0, x1, y1 int) (float64, bool) {
	b := img.Bounds()
	x0, y0 = max(x0, b.Min.X), max(y0, b.Min.Y)
	x1, y1 = min(x1, b.Max.X), min(y1, b.Max.Y)
	top, bottom := y1, y0-1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R < 225 || c.G < 225 || c.B < 225 {
				if y < top {
					top = y
				}
				if y > bottom {
					bottom = y
				}
			}
		}
	}
	if bottom < top {
		return 0, false
	}
	return float64(top+bottom) / 2.0, true
}

func hasInk(img *image.RGBA, x0, y0, x1, y1 int) bool {
	b := img.Bounds()
	x0, y0 = max(x0, b.Min.X), max(y0, b.Min.Y)
	x1, y1 = min(x1, b.Max.X), min(y1, b.Max.Y)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R < 248 || c.G < 248 || c.B < 248 {
				return true
			}
		}
	}
	return false
}

func TestMobileToolGroupHeadingShowsSettledOutcomeMatchingMac(t *testing.T) {
	exit127 := 127
	cases := []struct {
		name    string
		items   []domain.Item
		count   string
		outcome string
	}{
		{
			name:    "completed",
			count:   "2 次工具调用",
			outcome: "已完成",
			items: []domain.Item{
				{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "检查连接", Status: "sent", Final: true},
				{ID: "c1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "ssh -V", Text: "OpenSSH_9.9", Status: "completed", Final: true},
				{ID: "c2", TurnID: "t1", Order: 3, Kind: "tool", Presentation: "command", Name: "uname -a", Text: "Darwin", Status: "completed", Final: true},
				{ID: "a1", TurnID: "t1", Order: 4, Kind: "assistant", Text: "检查完毕。", Final: true},
			},
		},
		{
			name:    "ended-with-failure",
			count:   "2 次工具调用",
			outcome: "调用结束",
			items: []domain.Item{
				{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "排查 SSH", Status: "sent", Final: true},
				{ID: "c1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "ssh mbpatwork true", Text: "command not found", Status: "failed", ExitCode: &exit127, Final: true},
				{ID: "c2", TurnID: "t1", Order: 3, Kind: "tool", Presentation: "mcp", Name: "cua_repl / js", Text: "error", Status: "failed", Final: true},
				{ID: "a1", TurnID: "t1", Order: 4, Kind: "assistant", Text: "已定位原因。", Final: true},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := app.NewModel()
			m.Connected = true
			ws := domain.Workspace{ID: "w1", Name: "Shioji"}
			sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Tool heading"}
			m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
			m.SessionID = "s1"
			m.Details["s1"] = domain.SessionDetail{
				Session:  sess,
				Sequence: 1,
				Turns:    []domain.Turn{{ID: "t1", Status: domain.ExecutionCompleted}},
				Items:    tc.items,
				History:  &domain.HistoryWindow{First: 1, Last: int64(len(tc.items))},
			}
			// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
			a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
			tester := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
					s := a.session()
					a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 640)
			tester.Advance(time.Second)

			if !tester.HasText(tc.count) {
				t.Fatalf("expected heading %q, got texts %v", tc.count, tester.Texts())
			}
			if !tester.HasText(tc.outcome) {
				t.Fatalf("expected settled outcome %q on tool heading matching macOS, got texts %v", tc.outcome, tester.Texts())
			}
			info, ok := tester.AccessByRole(ui.RoleButton, tc.count)
			if !ok {
				t.Fatalf("expected heading button %q in accessibility tree", tc.count)
			}
			if !strings.Contains(info.Value, tc.outcome) {
				t.Fatalf("heading button accessibility value should include settled outcome %q, got %q", tc.outcome, info.Value)
			}
		})
	}
}

func TestMobileToolGroupMacAlignedPitchAndAlignment(t *testing.T) {
	exit127 := 127
	longCmd := `/bin/zsh -lc "/usr/bin/ssh -T -o 'ProxyCommand=/usr/bin/nc -X connect %h %p' mbpatwork true"`
	m := app.NewModel()
	m.Connected = true
	ws := domain.Workspace{ID: "w1", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Alignment"}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 1,
		Turns:    []domain.Turn{{ID: "t1", Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "排查本机无法连接 MBPatWork", Status: "sent", Final: true},
			{ID: "c1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "ssh -G mbpatwork", Text: "hostname mbpatwork", Status: "completed", Final: true},
			{ID: "c2", TurnID: "t1", Order: 3, Kind: "tool", Presentation: "mcp", Name: "cua_repl / js", Text: "timeout", Status: "failed", Final: true},
			{ID: "c3", TurnID: "t1", Order: 4, Kind: "tool", Presentation: "command", Name: longCmd, Text: "zsh:1: command not found", Status: "failed", ExitCode: &exit127, Final: true},
			{ID: "c4", TurnID: "t1", Order: 5, Kind: "tool", Presentation: "command", Name: "pwd", Status: "completed", Final: true},
		},
		History: &domain.HistoryWindow{First: 1, Last: 5},
	}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 844)
	tester.SetScale(2)
	tester.Advance(time.Second)

	// Open the settled tool group.
	if err := tester.Click("4 次工具调用"); err != nil {
		t.Fatalf("failed to open tool group: %v", err)
	}
	tester.Advance(time.Second)

	heading, ok := tester.AccessByRole(ui.RoleButton, "4 次工具调用")
	if !ok {
		t.Fatalf("heading button not found")
	}
	if math.Abs(float64(heading.Bounds.H-20)) > 0.5 {
		t.Fatalf("heading height = %.2f, want 20pt (Mac parity, not 44pt)", heading.Bounds.H)
	}

	row1, ok := tester.AccessByRole(ui.RoleButton, "ssh -G mbpatwork")
	if !ok {
		t.Fatalf("first tool button not found; texts=%v", tester.Texts())
	}
	row2, ok := tester.AccessByRole(ui.RoleButton, "cua_repl / js")
	if !ok {
		t.Fatalf("second tool button not found; texts=%v", tester.Texts())
	}
	row3, ok := tester.AccessByRole(ui.RoleButton, longCmd)
	if !ok {
		t.Fatalf("third (2-line) tool button not found; texts=%v", tester.Texts())
	}
	row4Rect, ok := tester.Find("pwd")
	if !ok {
		t.Fatalf("fourth (static) tool not found; texts=%v", tester.Texts())
	}

	// 1. Compact heights & Mac 8pt gaps (28pt single-line pitch).
	if gap := row1.Bounds.Y - (heading.Bounds.Y + heading.Bounds.H); math.Abs(float64(gap-mobileToolRowGap)) > 0.5 {
		t.Fatalf("heading-to-first-item gap = %.2f, want %.2f", gap, float32(mobileToolRowGap))
	}
	if math.Abs(float64(row1.Bounds.H-20)) > 0.5 {
		t.Fatalf("single-line command row height = %.2f, want 20pt (not 44pt)", row1.Bounds.H)
	}
	if math.Abs(float64(row2.Bounds.H-20)) > 0.5 {
		t.Fatalf("single-line mcp row height = %.2f, want 20pt (not 44pt)", row2.Bounds.H)
	}
	if pitch := row2.Bounds.Y - row1.Bounds.Y; math.Abs(float64(pitch-28)) > 0.5 {
		t.Fatalf("single-line row pitch = %.2f, want 28pt (20+8)", pitch)
	}
	if pitch := row3.Bounds.Y - row2.Bounds.Y; math.Abs(float64(pitch-28)) > 0.5 {
		t.Fatalf("second-to-third row pitch = %.2f, want 28pt (20+8)", pitch)
	}
	if math.Abs(float64(row3.Bounds.H-40)) > 0.5 {
		t.Fatalf("2-line command row height = %.2f, want 40pt (2*20pt)", row3.Bounds.H)
	}
	if gap := row4Rect.Y - (row3.Bounds.Y + row3.Bounds.H); math.Abs(float64(gap-mobileToolRowGap)) > 0.5 {
		t.Fatalf("2-line-to-next-row gap = %.2f, want %.2f", gap, float32(mobileToolRowGap))
	}

	// 2. Text column inset stays at 34pt (10 + 16 + 8).
	if dx := row1.Bounds.X - heading.Bounds.X; math.Abs(float64(dx-mobileToolTextColumn)) > 0.5 {
		t.Fatalf("tool text column inset = %.2f, want %.2f", dx, float32(mobileToolTextColumn))
	}

	// 3. Failure status ("调用失败" & "退出码 127") anchors to line 1 (not centered across 2 lines).
	failMCP, ok := tester.Find("调用失败")
	if !ok {
		t.Fatalf("expected MCP failure status 调用失败")
	}
	if math.Abs(float64(failMCP.Y-row2.Bounds.Y)) > 0.5 {
		t.Fatalf("single-line status Y = %.2f, want row2.Y = %.2f", failMCP.Y, row2.Bounds.Y)
	}
	exitStatus, ok := tester.Find("退出码 127")
	if !ok {
		t.Fatalf("expected command failure status 退出码 127")
	}
	if math.Abs(float64(exitStatus.Y-row3.Bounds.Y)) > 0.5 {
		t.Fatalf("2-line command status Y = %.2f, want first-line row3.Y = %.2f (not centered)", exitStatus.Y, row3.Bounds.Y)
	}

	// 4. Pixel-level optical alignment between timeline icon and line-1 text ink + Mac continuous rail.
	img := tester.Image()
	const scale = 2
	for _, check := range []struct {
		name string
		rowY float32
	}{
		{"single-line command", row1.Bounds.Y},
		{"single-line mcp", row2.Bounds.Y},
		{"two-line command first line", row3.Bounds.Y},
	} {
		iconX0 := int(math.Round(float64((heading.Bounds.X + mobileToolTimelineInset) * scale)))
		iconX1 := int(math.Round(float64((heading.Bounds.X + mobileToolTimelineInset + mobileToolGlyphSlot) * scale)))
		textX0 := int(math.Round(float64(row1.Bounds.X * scale)))
		textX1 := int(math.Round(float64((row1.Bounds.X + 120) * scale)))
		y0 := int(math.Round(float64(check.rowY * scale)))
		y1 := int(math.Round(float64((check.rowY + 20) * scale)))

		iconCy, okIcon := inkCenterY(img, iconX0, y0, iconX1, y1)
		textCy, okText := inkCenterY(img, textX0, y0, textX1, y1)
		if !okIcon || !okText {
			t.Fatalf("%s: missing rendered pixels (icon=%v, text=%v)", check.name, okIcon, okText)
		}
		deltaPt := math.Abs(iconCy-textCy) / scale
		if deltaPt > 1.0 {
			t.Fatalf("%s: icon ink center (%.2fpt) vs line-1 text ink center (%.2fpt) delta = %.2fpt > 1.0pt",
				check.name, iconCy/scale, textCy/scale, deltaPt)
		}
	}

	// Rail paints in the 8pt gap between row 1 and row 2, and stops cleanly after row 4 (last call).
	railX0 := int(math.Floor(float64((heading.Bounds.X + mobileToolTimelineInset + mobileToolGlyphSlot/2 - 1) * scale)))
	railX1 := int(math.Ceil(float64((heading.Bounds.X + mobileToolTimelineInset + mobileToolGlyphSlot/2 + 1) * scale)))
	gapY0 := int(math.Round(float64((row1.Bounds.Y + 21) * scale)))
	gapY1 := int(math.Round(float64((row2.Bounds.Y - 1) * scale)))
	if !hasInk(img, railX0, gapY0, railX1, gapY1) {
		t.Fatalf("expected continuous timeline rail between row 1 and row 2")
	}
	afterLastY0 := int(math.Round(float64((row4Rect.Y + 21) * scale)))
	afterLastY1 := int(math.Round(float64((row4Rect.Y + 28) * scale)))
	if hasInk(img, railX0, afterLastY0, railX1, afterLastY1) {
		t.Fatalf("timeline rail must stop at the last tool call")
	}

	// 5. Clicking a compact tool row still expands its output aligned to the 34pt text column.
	if err := tester.Click(longCmd); err != nil {
		t.Fatalf("failed to open 2-line command output: %v", err)
	}
	tester.Advance(time.Second)
	out, ok := tester.Find("zsh:1: command not found")
	if !ok {
		t.Fatalf("expected expanded command output after click")
	}
	if out.X < row3.Bounds.X-1 {
		t.Fatalf("expanded output X=%.2f should align within text column >= %.2f", out.X, row3.Bounds.X)
	}
}
