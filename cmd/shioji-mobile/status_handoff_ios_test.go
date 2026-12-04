package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestMobileRunningStatusHandoffToOpenToolGroupIsContinuous(t *testing.T) {
	sid := "s-handoff-open"
	started := time.Now().Add(-2 * time.Second)
	detail := domain.SessionDetail{
		Session:  domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning},
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{{
			ID: "u-1", TurnID: "turn-1", Order: 1, Kind: "user",
			Text: "检查状态交接", Status: "sent", SentAt: &started, Final: true,
		}},
	}
	a, editor := newAuditMobileApp(sid, detail)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			s := a.session()
			a.renderTranscript(c, nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	beforeStatus, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected running footer caption 进行中 before tool arrives, got %v", tester.Texts())
	}

	// Tool call arrives on the same active turn in an expanded group.
	detail.Sequence = 2
	detail.History.Last = 2
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool-1", TurnID: "turn-1", Order: 2, Kind: "tool",
		Presentation: "files", Name: "读取配置", Status: "running", ActivityOrder: 1,
	})
	a.model.Details[sid] = detail
	tester.Frame()

	// Frame 0 of arrival: status row holds "进行中" motionless with identical
	// height (no 12pt->11pt font/height jump) while tool heading/items reveal above.
	atArrival, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected status row to hold 进行中 across handoff arrival, got %v", tester.Texts())
	}
	if math.Abs(float64(atArrival.H-beforeStatus.H)) > 0.5 {
		t.Fatalf("status caption height jumped on handoff: before=%g after=%g", beforeStatus.H, atArrival.H)
	}
	if math.Abs(float64(atArrival.Y-beforeStatus.Y)) > 0.5 {
		t.Fatalf("status caption jumped vertically on frame 0 of handoff: beforeY=%g arrivalY=%g", beforeStatus.Y, atArrival.Y)
	}

	// Advance past the 180ms caption debounce + width transition.
	tester.Advance(100 * time.Millisecond)
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "…") && strings.Contains(txt, "正在") {
			t.Fatalf("unexpected mid-animation ellipsis truncation: %q", txt)
		}
	}
	tester.Advance(250 * time.Millisecond)
	tester.Advance(300 * time.Millisecond)

	afterStatus, ok := tester.Find("正在执行工具")
	if !ok {
		t.Fatalf("expected debounced caption 正在执行工具 after arrival settles, got %v", tester.Texts())
	}
	if math.Abs(float64(afterStatus.H-beforeStatus.H)) > 0.5 {
		t.Fatalf("status caption height changed after settling to 正在执行工具: before=%g after=%g", beforeStatus.H, afterStatus.H)
	}
}

func TestMobileRunningStatusHandoffToFoldedToolGroupCollapsesInLockstep(t *testing.T) {
	sid := "s-handoff-folded"
	started := time.Now().Add(-2 * time.Second)
	detail := domain.SessionDetail{
		Session:  domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning},
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{{
			ID: "u-1", TurnID: "turn-1", Order: 1, Kind: "user",
			Text: "检查折叠工具组交接", Status: "sent", SentAt: &started, Final: true,
		}},
	}
	a, editor := newAuditMobileApp(sid, detail)
	a.model.Preferences.CollapseLatestTools = true

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			s := a.session()
			a.renderTranscript(c, nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	beforeStatus, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected running footer 进行中 before tool arrives, got %v", tester.Texts())
	}

	// Tool arrives into a folded group: outgoing footer must stay mounted and
	// collapse in lockstep with the folded tool heading reveal.
	detail.Sequence = 2
	detail.History.Last = 2
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool-1", TurnID: "turn-1", Order: 2, Kind: "tool",
		Presentation: "files", Name: "读取文件", Status: "running", ActivityOrder: 1,
	})
	a.model.Details[sid] = detail
	tester.Frame()

	atZero, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected outgoing footer to remain mounted at p=0 during folded handoff, got %v", tester.Texts())
	}
	if math.Abs(float64(atZero.Y-beforeStatus.Y)) > 1.0 {
		t.Fatalf("outgoing footer jumped at p=0 of folded handoff: beforeY=%g atZeroY=%g", beforeStatus.Y, atZero.Y)
	}

	// Advance past arrival reveal and caption debounce: folded handoff completes cleanly.
	tester.Advance(100 * time.Millisecond)
	tester.Advance(300 * time.Millisecond)
	tester.Advance(250 * time.Millisecond)

	if !tester.HasText("正在执行工具") {
		t.Fatalf("expected folded tool group heading to display 正在执行工具 after handoff, got %v", tester.Texts())
	}
}

func TestMobileActivityCaptionResetsKeepUntilOnOwnerChange(t *testing.T) {
	var capState mobileActivityCaption
	owner := ""
	label := "进行中"
	var out string
	tester := ui.NewTester(func(c *ui.Context) {
		out = capState.update(c, owner, label)
		ui.Box(c).Height(10)
	}, 200, 100)

	tester.Frame()
	if out != "进行中" {
		t.Fatalf("initial caption=%q, want 进行中", out)
	}
	// Switch to a tool group owner with a transient caption: must debounce for 180ms.
	owner = "group:tool-1"
	label = "正在执行工具"
	tester.Frame()
	if out != "进行中" {
		t.Fatalf("expected debounce to hold 进行中 immediately on handoff, got %q", out)
	}
	tester.Advance(100 * time.Millisecond)
	if out != "进行中" {
		t.Fatalf("expected debounce to still hold 进行中 at 100ms, got %q", out)
	}
	tester.Advance(100 * time.Millisecond)
	if out != "正在执行工具" {
		t.Fatalf("expected caption to update to 正在执行工具 after 180ms debounce, got %q", out)
	}
	// Switching to a new owner clears keepUntil so the new owner's immediate non-transient
	// caption isn't trapped by the old owner's minimum hold window.
	owner = "compaction:c1"
	label = "正在压缩上下文"
	tester.Frame()
	if out != "正在压缩上下文" {
		t.Fatalf("expected owner switch to clear prior keepUntil and apply new non-transient caption immediately, got %q", out)
	}
}
