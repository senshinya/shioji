package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileCommentaryRendersAsAssistantProse(t *testing.T) {
	const progress = "I’ll check the layout first."
	const answer = "The layout is correct."
	for _, width := range []int{390, 834} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := app.NewModel()
			m.Preferences.CollapseLatestTools = true
			session := domain.Session{ID: "s", WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionCompleted}
			m.SessionID, m.Connected = session.ID, true
			m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
			detail := domain.SessionDetail{
				Session: session,
				Turns:   []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}},
				Items: []domain.Item{
					{ID: "prompt", TurnID: "t", Order: 1, Kind: "user", Text: "Check the layout", Status: "sent", Final: true},
					{ID: "progress", TurnID: "t", Order: 2, Kind: "assistant", Phase: "commentary", Text: progress, Final: true},
					{ID: "check", TurnID: "t", Order: 3, Kind: "tool", Name: "Check layout", Final: true},
					{ID: "answer", TurnID: "t", Order: 4, Kind: "assistant", Phase: "final_answer", Text: answer, Final: true},
				},
			}
			m.Details[session.ID] = detail
			// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
			a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
			a.preferences.CollapseLatestTools = true
			tester := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.renderTranscript(nil, session, detail, true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, float32(width), 640)
			tester.Advance(time.Second)

			p, foundProgress := tester.Find(progress)
			r, foundAnswer := tester.Find(answer)
			if !foundProgress || !foundAnswer || tester.HasText("执行摘要") {
				t.Fatalf("expected commentary and answer in the transcript: %v", tester.Texts())
			}
			if p.X != r.X || p.H != r.H || p.Y >= r.Y {
				t.Fatalf("commentary should share the answer's alignment and line height: commentary=%+v answer=%+v", p, r)
			}
		})
	}
}

func TestMobileReasoningStreamsAndAutoCollapses(t *testing.T) {
	const chunk1 = "先核对移动端的思考摘要流式更新与高度动画衔接。"
	const chunk2 = "再验证尾部的多换行被扣住并在下一段到达时输出。"
	m := app.NewModel()
	sid := "s-reasoning"
	started := time.Now().Add(-2 * time.Second)
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
	m.SessionID = sid
	m.Connected = true
	m.Sequence = 1
	m.Details[sid] = domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 2},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "turn-1", Order: 1, Kind: "user", Text: "检查一下", Status: "sent", Final: true},
			{ID: "r1", TurnID: "turn-1", Order: 2, Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running", ActivityOrder: 1},
		},
	}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Advance(time.Second)

	if !tester.HasText("正在思考") || tester.HasText("思考摘要") {
		t.Fatalf("empty live reasoning should show only 正在思考: %v", tester.Texts())
	}

	d := m.Details[sid]
	m.Sequence++
	d.Items[1].Text = chunk1 + "\n\n\n"
	m.Details[sid] = d
	a.Sync()
	tester.Frame()
	tester.Advance(32 * time.Millisecond)
	if tester.HasText(chunk1) {
		t.Fatalf("first chunk should stream progressively rather than popping in at once")
	}
	tester.Advance(time.Second)
	heading, hasHeading := tester.Find("思考摘要")
	body, hasBody := tester.Find(chunk1)
	thinking, hasThinking := tester.Find("正在思考")
	if !hasHeading || !hasBody || !hasThinking {
		t.Fatalf("expected expanded 思考摘要 + indented body + bottom 正在思考: %v", tester.Texts())
	}
	if !(heading.Y < body.Y && body.Y+body.H <= thinking.Y+1) {
		t.Fatalf("expected vertical order 思考摘要 < body < 正在思考: heading=%.1f body=[%.1f,%.1f] thinking=%.1f", heading.Y, body.Y, body.Y+body.H, thinking.Y)
	}
	for _, txt := range tester.Texts() {
		if strings.HasPrefix(txt, chunk1) && (strings.HasSuffix(txt, "\n") || strings.HasSuffix(txt, "\r")) {
			t.Fatalf("trailing newline exposed while streaming: %q", txt)
		}
	}

	d = m.Details[sid]
	m.Sequence++
	d.Items[1].Text = chunk1 + "\n\n\n" + chunk2 + "\n\n\n"
	m.Details[sid] = d
	a.Sync()
	tester.Frame()
	tester.Advance(time.Second)
	p1, has1 := tester.Find(chunk1)
	p2, has2 := tester.Find(chunk2)
	if !has1 || !has2 || p1.Y+p1.H > p2.Y+1 {
		t.Fatalf("second chunk with intermediate newlines missing: p1=%+v p2=%+v texts=%v", p1, p2, tester.Texts())
	}

	d = m.Details[sid]
	m.Sequence++
	d.Items[1].Status = "completed"
	d.Items[1].Final = true
	m.Details[sid] = d
	a.Sync()
	tester.Frame()
	tester.Advance(time.Second)
	if !tester.HasText("思考摘要") || tester.HasText("正在思考") || tester.HasText(chunk1) || tester.HasText(chunk2) {
		t.Fatalf("completed reasoning did not auto-collapse: %v", tester.Texts())
	}
	if err := tester.Click("思考摘要"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(time.Second)
	if !tester.HasText(chunk1) || !tester.HasText(chunk2) {
		t.Fatalf("tapping settled 思考摘要 did not reopen full body: %v", tester.Texts())
	}
}

func TestMobileToolGroupRespectsCollapsePreferenceAndStreamsWhenExpanded(t *testing.T) {
	const chunk1 = "移动端工具组默认折叠时不主动展开，手动展开后流式显示思考摘要。"
	const chunk2 = "后续段落继续逐字流式追加并隐藏尾部空行。"
	m := app.NewModel()
	m.Preferences.CollapseLatestTools = true
	sid := "s-tool-reasoning"
	started := time.Now().Add(-2 * time.Second)
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
	m.SessionID = sid
	m.Connected = true
	m.Details[sid] = domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "turn-1", Order: 1, Kind: "user", Text: "检查工具组默认折叠", Status: "sent", Final: true},
		},
	}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	a.preferences.CollapseLatestTools = true
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Advance(200 * time.Millisecond)

	d := m.Details[sid]
	d.Sequence++
	d.History = &domain.HistoryWindow{First: 1, Last: 3}
	d.Items = append(d.Items,
		domain.Item{ID: "t1", TurnID: "turn-1", Order: 2, Kind: "tool", Presentation: "files", Name: "读取 tool_transcript_ios.go", Status: "completed", Final: true, ActivityOrder: 1},
		domain.Item{ID: "r1", TurnID: "turn-1", Order: 3, Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Text: chunk1 + "\n\n\n", Status: "running", ActivityOrder: 2},
	)
	m.Details[sid] = d
	a.Sync()
	tester.Frame()
	tester.Advance(200 * time.Millisecond)

	if tester.HasText(chunk1) || !tester.HasText("1 次工具调用") {
		t.Fatalf("tool group should remain collapsed under CollapseLatestTools=true: %v", tester.Texts())
	}

	if err := tester.Click("1 次工具调用"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(32 * time.Millisecond)
	if tester.HasText(chunk1) {
		t.Fatalf("live reasoning inside newly expanded mobile tool group should stream progressively")
	}
	tester.Advance(time.Second)
	if !tester.HasText(chunk1) {
		t.Fatalf("expanded mobile tool group did not finish streaming first chunk: %v", tester.Texts())
	}

	d = m.Details[sid]
	d.Sequence++
	d.Items[2].Text = chunk1 + "\n\n\n" + chunk2 + "\n\n\n"
	m.Details[sid] = d
	a.Sync()
	tester.Frame()
	tester.Advance(time.Second)
	if !tester.HasText(chunk1) || !tester.HasText(chunk2) {
		t.Fatalf("second chunk inside expanded mobile tool group missing: %v", tester.Texts())
	}
}

func TestMobileReasoningRendersMarkdown(t *testing.T) {
	const md = "### 核对步骤\n\n检查 **移动端摘要** 与 `transcript_content_ios.go`。\n\n- 段落渲染\n- 流式修复"
	m := app.NewModel()
	sid := "s-reasoning-md"
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
	m.SessionID = sid
	m.Connected = true
	m.Details[sid] = domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 2},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "turn-1", Order: 1, Kind: "user", Text: "检查 Markdown", Status: "sent", Final: true},
			{ID: "r1", TurnID: "turn-1", Order: 2, Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Text: md, Status: "completed", Final: true, ActivityOrder: 1},
		},
	}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	tester.Advance(time.Second)
	if err := tester.Click("思考摘要"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(time.Second)
	for _, want := range []string{"核对步骤", "检查 移动端摘要 与 transcript_content_ios.go。", "段落渲染", "流式修复"} {
		if !tester.HasText(want) {
			t.Errorf("expected formatted mobile markdown %q, got %v", want, tester.Texts())
		}
	}
	for _, raw := range []string{"### 核对步骤", "**移动端摘要**", "`transcript_content_ios.go`"} {
		if tester.HasText(raw) {
			t.Errorf("raw markdown syntax %q leaked in mobile reasoning: %v", raw, tester.Texts())
		}
	}
}
