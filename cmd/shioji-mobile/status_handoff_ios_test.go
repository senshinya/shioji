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

func TestMobileSteerKeepsTheProgressLineContinuous(t *testing.T) {
	t.Run("queued", func(t *testing.T) { testMobileSteerProgress(t, true) })
	t.Run("composer", func(t *testing.T) { testMobileSteerProgress(t, false) })
}

func testMobileSteerProgress(t *testing.T, queued bool) {
	const sid = "steer-progress"
	detail := makeFilledAuditDetail(sid, 2, true)
	detail.Items = detail.Items[:len(detail.Items)-1]
	detail.History.Last = detail.Items[len(detail.Items)-1].Order
	entry := domain.QueueItem{ID: "queued", Input: domain.Submission{OperationID: "send", Text: "插入待发消息"}}
	if queued {
		detail.Queue = domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{entry}}
	}
	a, draft := newAuditMobileApp(sid, detail)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			a.conversationBody(c, nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 720)
	tester.Advance(time.Second)
	running, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("missing the outgoing progress caption: %v", tester.Texts())
	}
	before := tester.Image()

	turn := detail.Turns[len(detail.Turns)-1]
	var pending domain.Item
	generation := a.model.ConversationGeneration()
	if queued {
		send := draft.queueMotion.beginManual(entry, detail.Queue.Revision, turn.ID, generation, &draft.sendScroll)
		pending = send.item
	} else {
		in := entry.Input
		in.SessionID = sid
		a.model.Pending[in.OperationID] = in
		draft.sendScroll.begin(in.OperationID, generation, draft.inputBounds, true, false)
		pending = domain.Item{ID: "input:" + in.OperationID, TurnID: turn.ID, Kind: "user", Text: in.Text, Status: "dispatching"}
		draft.sendScroll.setProvisional(&pending, generation)
	}
	tester.Frame()

	sending, ok := tester.Find("正在发送")
	if !ok || math.Abs(float64(sending.Y-running.Y)) > 1 || math.Abs(float64(sending.X-running.X)) > 1 {
		t.Fatalf("first sending frame moved the existing progress slot: before=%+v after=%+v", running, sending)
	}
	after := tester.Image()
	changed, ink := 0, 0
	for y := int(running.Y); y < int(running.Y+running.H); y++ {
		for x := int(running.X); x < int(running.X+running.W); x++ {
			pixel := before.RGBAAt(x, y)
			if pixel.R < 200 && pixel.G < 200 && pixel.B < 200 {
				ink++
				next := after.RGBAAt(x, y)
				if next.R > 220 || next.G > 220 || next.B > 220 {
					changed++
				}
			}
		}
	}
	if ink < 10 || changed > ink/4 {
		t.Fatalf("the outgoing caption vanished on the first frame: %d of %d ink pixels lost", changed, ink)
	}

	lastY, moving := sending.Y, 0
	for range 40 {
		tester.Advance(time.Second / 60)
		status, visible := tester.Find("正在发送")
		if !visible {
			t.Fatal("the progress caption disappeared while the message was moving")
		}
		step := math.Abs(float64(status.Y - lastY))
		if step > 14 {
			t.Fatalf("status jumped by %.1f DIP in a frame", step)
		}
		if step > .3 {
			moving++
		}
		lastY = status.Y
	}
	if moving < 5 || lastY-running.Y < 28 {
		t.Fatalf("expected gradual movement into the footer below the message, movement frames=%d travel=%.1f", moving, lastY-running.Y)
	}

	user := pending
	user.Status, user.Order = "sent", detail.Items[len(detail.Items)-1].Order+1
	user.Final = true
	delete(a.model.Pending, entry.Input.OperationID)
	a.model.Resolved[entry.Input.OperationID] = true
	detail.Items = append(detail.Items, user)
	detail.History.Last = user.Order
	detail.Queue.Items, detail.Queue.Revision = nil, detail.Queue.Revision+1
	a.model.Details[sid] = detail
	tester.Frame()
	running, ok = tester.Find("进行中")
	if !ok || math.Abs(float64(running.Y-lastY)) > 1 {
		t.Fatalf("worker receipt moved the same progress line: before=%.1f after=%+v", lastY, running)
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
