package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/tailnet"
)

func TestMobileEmptyLiveReasoningMergesIntoToolGroupWithoutRowSwapOrHeightJump(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Morph", Status: domain.ExecutionRunning}
	started := time.Now().Add(-2 * time.Second)
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 1,
		Turns:    []domain.Turn{{ID: "t1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "检查仓库", Status: "sent", Final: true},
			{ID: "r1", TurnID: "t1", Order: 2, Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running", ActivityOrder: 1},
		},
		History: &domain.HistoryWindow{First: 1, Last: 2},
	}

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	beforeBounds, ok := tester.Find("正在思考")
	if !ok {
		t.Fatalf("expected live empty reasoning caption 正在思考, got %v", tester.Texts())
	}

	// Tool call arrives right after the empty live reasoning item.
	detail := m.Details["s1"]
	detail.Sequence = 2
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool1", TurnID: "t1", Order: 3, Kind: "tool", Presentation: "command",
		Name: "ls -la", Status: "running", ActivityOrder: 2,
	})
	detail.History = &domain.HistoryWindow{First: 1, Last: 3}
	m.Details["s1"] = detail
	a.Sync()

	tester.Frame()
	tl := a.toolTimeline(sess)
	if len(tl.groupKeys) == 0 {
		t.Fatal("empty live reasoning was not adopted as the tool group's row key")
	}
	var groupKey string
	for k, v := range tl.groupKeys {
		if v == "r1" {
			groupKey = k
		}
	}
	if groupKey == "" {
		t.Fatalf("expected tool group to inherit row key r1, got groupKeys=%v", tl.groupKeys)
	}
	if morph := tl.morphs[groupKey]; morph == nil || !morph.origin.wasLive {
		t.Fatalf("expected live reasoning morph for group %q, got %+v", groupKey, morph)
	}

	// Sample mid-morph: no ellipsis should be inserted and heading Y/H must stay aligned.
	tester.Advance(100 * time.Millisecond)
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "…") {
			t.Fatalf("mid-morph title inserted unexpected ellipsis: %v", tester.Texts())
		}
	}
	heading, ok := tester.AccessByRole(ui.RoleButton, "1 次工具调用")
	if !ok {
		t.Fatalf("tool group heading missing mid-morph: %v", tester.Texts())
	}
	if math.Abs(float64(heading.Bounds.H-20)) > 0.5 {
		t.Fatalf("mid-morph heading height = %.2f, want 20pt", heading.Bounds.H)
	}
	if math.Abs(float64(heading.Bounds.Y-beforeBounds.Y)) > 4 {
		t.Fatalf("heading jumped vertically during morph: beforeY=%.2f midY=%.2f", beforeBounds.Y, heading.Bounds.Y)
	}

	tester.Advance(time.Second)
	settled, ok := tester.AccessByRole(ui.RoleButton, "1 次工具调用")
	if !ok {
		t.Fatalf("settled tool group heading missing: %v", tester.Texts())
	}
	if math.Abs(float64(settled.Bounds.H-20)) > 0.5 {
		t.Fatalf("settled heading height = %.2f, want 20pt", settled.Bounds.H)
	}
}

func TestMobileExpandedReasoningMergesIntoToolGroupWithoutGeometryJump(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "BodyMorph", Status: domain.ExecutionRunning}
	started := time.Now().Add(-3 * time.Second)
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 1,
		Turns:    []domain.Turn{{ID: "t1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "分析问题", Status: "sent", Final: true},
			{ID: "r1", TurnID: "t1", Order: 2, Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Text: "正在核对工具调用状态。", Status: "running", ActivityOrder: 1},
		},
		History: &domain.HistoryWindow{First: 1, Last: 2},
	}

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	beforeHeading, ok := tester.AccessByRole(ui.RoleButton, "思考摘要")
	if !ok {
		t.Fatalf("expected standalone reasoning heading button, got %v", tester.Texts())
	}
	if math.Abs(float64(beforeHeading.Bounds.H-20)) > 0.5 {
		t.Fatalf("standalone reasoning heading height = %.2f, want 20pt to match toolGroupHeading", beforeHeading.Bounds.H)
	}

	// First tool arrives and absorbs r1 into a live tool group.
	detail := m.Details["s1"]
	detail.Sequence = 2
	detail.Items[1].Final = true
	detail.Items[1].Status = "completed"
	detail.Items = append(detail.Items, domain.Item{
		ID: "tool1", TurnID: "t1", Order: 3, Kind: "tool", Presentation: "command",
		Name: "go test ./...", Status: "running", ActivityOrder: 2,
	})
	detail.History = &domain.HistoryWindow{First: 1, Last: 3}
	m.Details["s1"] = detail
	a.Sync()

	tester.Frame()
	afterHeading, ok := tester.AccessByRole(ui.RoleButton, "1 次工具调用")
	if !ok {
		t.Fatalf("expected tool group heading button after merge, got %v", tester.Texts())
	}
	if math.Abs(float64(afterHeading.Bounds.H-beforeHeading.Bounds.H)) > 0.5 {
		t.Fatalf("heading height jumped on merge: before=%.2f after=%.2f", beforeHeading.Bounds.H, afterHeading.Bounds.H)
	}
	if math.Abs(float64(afterHeading.Bounds.Y-beforeHeading.Bounds.Y)) > 1 {
		t.Fatalf("heading Y jumped on merge: before=%.2f after=%.2f", beforeHeading.Bounds.Y, afterHeading.Bounds.Y)
	}
}

func TestMobileStaleCachedSessionDisplaysWhileRevalidatingAndWaitsOnThreadChange(t *testing.T) {
	sess := domain.Session{
		ID: "s-stale", WorkspaceID: "w1", ThreadID: "th1",
		Revision: 5, Status: domain.ExecutionCompleted,
	}
	freshDetail := domain.SessionDetail{
		Session:  sess,
		Sequence: 10,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Items:    []domain.Item{{ID: "new-1", Order: 1, Kind: "assistant", Text: "最新记录", Final: true}},
	}
	if !hasFreshLatestSessionHistory(freshDetail, sess) {
		t.Fatal("fresh cached detail should pass hasFreshLatestSessionHistory")
	}
	if !hasDisplayableLatestSessionHistory(freshDetail, sess) {
		t.Fatal("fresh cached detail should pass hasDisplayableLatestSessionHistory")
	}

	invalidatedDetail := freshDetail
	invalidatedDetail.HistoryLoaded = true
	invalidatedDetail.History = &domain.HistoryWindow{First: 1, Last: 1, Invalidated: true}
	if hasFreshLatestSessionHistory(invalidatedDetail, sess) {
		t.Fatal("invalidated cached detail must not pass hasFreshLatestSessionHistory")
	}
	if !hasDisplayableLatestSessionHistory(invalidatedDetail, sess) {
		t.Fatal("invalidated same-thread cached detail should remain displayable while revalidating")
	}

	olderRevDetail := freshDetail
	olderRevDetail.Session.Revision = 3
	if hasFreshLatestSessionHistory(olderRevDetail, sess) {
		t.Fatal("cached detail with older revision must not pass hasFreshLatestSessionHistory")
	}
	if !hasDisplayableLatestSessionHistory(olderRevDetail, sess) {
		t.Fatal("same-thread cached detail with older revision should remain displayable while revalidating")
	}

	olderThreadDetail := freshDetail
	olderThreadDetail.Session.ThreadID = "th0"
	if hasFreshLatestSessionHistory(olderThreadDetail, sess) {
		t.Fatal("cached detail with older thread must not pass hasFreshLatestSessionHistory")
	}
	if hasDisplayableLatestSessionHistory(olderThreadDetail, sess) {
		t.Fatal("cached detail from a different thread must not be displayed")
	}

	olderStatusDetail := freshDetail
	olderStatusDetail.Session.Status = domain.ExecutionRunning
	if hasFreshLatestSessionHistory(olderStatusDetail, sess) {
		t.Fatal("cached detail with stale status must not pass hasFreshLatestSessionHistory")
	}
	if !hasDisplayableLatestSessionHistory(olderStatusDetail, sess) {
		t.Fatal("same-thread cached detail with stale status should remain displayable while revalidating")
	}

	// End-to-end (same thread, invalidated cache): mirrors desktop by rendering cached
	// messages immediately on Frame 0 while fresh history reloads in the background.
	m := app.NewModel()
	m.Connected = true
	m.WorkerMinor = 38
	m.Snapshot = domain.Snapshot{
		DeviceID: "dev", Generation: "gen-1", Sequence: 20,
		Workspaces: []domain.Workspace{{ID: "w1", Name: "Shioji"}},
		Sessions:   []domain.Session{sess},
	}
	m.Details[sess.ID] = domain.SessionDetail{
		Session:       sess,
		Sequence:      10,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 1, Invalidated: true},
		Items:         []domain.Item{{ID: "old-1", Order: 1, Kind: "assistant", Text: "旧缓存记录", Final: true}},
	}
	a := &mobileApp{
		mobileShared:       newMobileShared(),
		model:              m,
		history:            make(map[string]*mobileTranscriptList),
		latestSessionEntry: sess.ID,
	}
	m.SessionID = sess.ID

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)

	tester.Frame()
	if !tester.HasText("旧缓存记录") {
		t.Fatalf("same-thread cached history should render immediately while revalidating, got %v", tester.Texts())
	}
	if a.latestSessionEntry != "" {
		t.Fatal("latestSessionEntry should clear once displayable cached history is rendered")
	}

	// Fresh history arrives from worker and replaces the stale tail smoothly.
	m.Details[sess.ID] = freshDetail
	a.Sync()
	tester.Frame()
	if !tester.HasText("最新记录") || tester.HasText("旧缓存记录") {
		t.Fatalf("expected latest history only after refresh, got %v", tester.Texts())
	}

	// End-to-end (thread changed): cached detail from an unrelated thread must NOT flash.
	m.Details[sess.ID] = domain.SessionDetail{
		Session:       olderThreadDetail.Session,
		Sequence:      10,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 1},
		Items:         []domain.Item{{ID: "th0-1", Order: 1, Kind: "assistant", Text: "旧线程记录", Final: true}},
	}
	a.latestSessionEntry = sess.ID
	a.Sync()
	tester.Frame()
	if tester.HasText("旧线程记录") {
		t.Fatal("different-thread cache flashed before current thread history arrived")
	}
	if a.latestSessionEntry != sess.ID {
		t.Fatal("latestSessionEntry cleared prematurely for a mismatched thread")
	}
	m.Details[sess.ID] = freshDetail
	a.Sync()
	tester.Frame()
	if a.latestSessionEntry != "" || !tester.HasText("最新记录") {
		t.Fatalf("expected current thread history after reload, got %v", tester.Texts())
	}

	// Switching to a fresh cached session synchronously marks FoldToolHistory so
	// Frame 0 already renders folded without waiting for the async Select roundtrip.
	other := domain.Session{ID: "s-other", WorkspaceID: "w1", ThreadID: "th2", Status: domain.ExecutionCompleted}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, other)
	m.Details[other.ID] = domain.SessionDetail{
		Session:  other,
		Sequence: 20,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Items:    []domain.Item{{ID: "other-1", Order: 1, Kind: "assistant", Text: "另一会话", Final: true}},
	}
	a.selectSession(other.ID)
	if !m.FoldToolHistory[other.ID] {
		t.Fatal("selectSession did not synchronously mark FoldToolHistory for cached reopen")
	}
}

func TestEvictedDeviceDetailsRetainedAcrossEvictionAndReopen(t *testing.T) {
	root := &mobileApp{mobileShared: newMobileShared()}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Revision: 3, Status: domain.ExecutionCompleted}
	evictedModel := app.NewModel()
	evictedModel.SessionID = sess.ID
	evictedModel.Snapshot = domain.Snapshot{
		DeviceID: "dev-1",
		Sessions: []domain.Session{sess},
	}
	evictedModel.Details[sess.ID] = domain.SessionDetail{
		Session:       sess,
		Sequence:      12,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Items:         []domain.Item{{ID: "i1", Order: 1, Kind: "assistant", Text: "已缓存历史", Final: true}},
	}

	root.saveEvictedDeviceDetails("dev-1", evictedModel)

	reopenedModel := app.NewModel()
	root.restoreEvictedDeviceDetails("dev-1", reopenedModel)

	got, ok := reopenedModel.Details[sess.ID]
	if !ok {
		t.Fatal("evicted device detail was not restored on reopen")
	}
	if !hasDisplayableLatestSessionHistory(got, sess) {
		t.Fatal("restored detail should be immediately displayable while device reconnects")
	}
	if hasFreshLatestSessionHistory(got, sess) {
		t.Fatal("restored detail must be invalidated so background refresh runs after reconnect")
	}
}

func TestOpenConversationShowsHistoryRefreshErrorBannerWhenInvalidated(t *testing.T) {
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
		ThreadID:    "th1",
		Title:       "已打开会话",
		Revision:    5,
		Status:      domain.ExecutionCompleted,
	}
	m := app.NewModel()
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	m.WorkerMinor = 38
	m.SessionID = sess.ID
	m.Snapshot = domain.Snapshot{
		DeviceID: "dev", Generation: "gen-1", Sequence: 20,
		Workspaces: []domain.Workspace{{ID: "w1", DeviceID: "dev", Name: "Shioji"}},
		Sessions:   []domain.Session{sess},
	}
	m.Details[sess.ID] = domain.SessionDetail{
		Session:       sess,
		Sequence:      10,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 1, Invalidated: true},
		Items:         []domain.Item{{ID: "old-1", Order: 1, Kind: "assistant", Text: "旧消息", Final: true}},
	}
	m.HistoryReads[sess.ID] = &app.HistoryRead{Error: "context deadline exceeded"}

	ctrl := app.NewController(t.TempDir())
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		controller:   ctrl,
		history:      make(map[string]*mobileTranscriptList),
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			// TODO(mygo 1.0): historyRefreshNotice no longer takes a context: give the key to the element it makes with .Key
			a.historyRefreshNotice(s, a.model.Details[s.ID], true)
		})
	}, 390, 640)
	tester.Frame()

	if !tester.HasText("会话历史同步失败") || !tester.HasText("重试") {
		t.Fatalf("expected inline history refresh failure banner with retry action, got %v", tester.Texts())
	}
}

func TestDisconnectedSessionEntryShowsRetryWhenUnavailableOrTimedOut(t *testing.T) {
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
		ThreadID:    "th1",
		Title:       "缓存会话",
		Revision:    3,
		Status:      domain.ExecutionCompleted,
	}
	m := app.NewModel()
	m.Connected = false
	m.ConnectionPhase = app.ConnectionOpening
	m.SessionID = sess.ID
	m.Snapshot = domain.Snapshot{
		DeviceID: "dev", Generation: "gen-1", Sequence: 10,
		Workspaces: []domain.Workspace{{ID: "w1", DeviceID: "dev", Name: "Shioji"}},
		Sessions:   []domain.Session{sess},
	}

	ctrl := app.NewController(t.TempDir())
	a := &mobileApp{
		mobileShared:       newMobileShared(),
		model:              m,
		controller:         ctrl,
		history:            make(map[string]*mobileTranscriptList),
		latestSessionEntry: sess.ID,
	}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)

	// Initially connecting -> shows waiting caption without error.
	tester.Advance(250 * time.Millisecond)
	if !tester.HasText("等待设备连接后读取会话") || tester.HasText("暂时连不上所属设备") {
		t.Fatalf("expected waiting caption while connecting, got %v", tester.Texts())
	}

	// Once connection transitions to unavailable -> shows problem + retry action.
	m.ConnectionPhase = app.ConnectionUnavailable
	a.Sync()
	tester.Frame()
	if !tester.HasText("暂时连不上所属设备") || !tester.HasText("重试") {
		t.Fatalf("expected unavailable problem with retry action, got %v", tester.Texts())
	}
}

func TestMobileResumeDoesNotFlashConnectionAgentOrLiveTurnErrors(t *testing.T) {
	started := time.Now().Add(-4 * time.Second)
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
		ThreadID:    "th1",
		Title:       "后台恢复测试",
		HarnessID:   "codex",
		Status:      domain.ExecutionRunning,
	}
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	m.ConnectionPhase = app.ConnectionIdle
	m.WorkerMinor = 38
	m.WorkspaceID = ws.ID
	m.SessionID = sess.ID
	m.Readiness = domain.Readiness{
		State:     domain.RuntimeReady,
		HarnessID: "codex",
		Harnesses: []domain.HarnessInfo{{ID: "codex", Name: "Codex", State: domain.RuntimeReady}},
	}
	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev",
		Generation: "gen-1",
		Sequence:   10,
		Workspaces: []domain.Workspace{ws},
		Sessions:   []domain.Session{sess},
	}
	m.Details[sess.ID] = domain.SessionDetail{
		Session:       sess,
		Sequence:      10,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Turns:         []domain.Turn{{ID: "t1", Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "检查状态", Status: "sent", Final: true},
			{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "正在处理中", Status: "running"},
		},
	}

	ctrl := app.NewController(t.TempDir())
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		controller:   ctrl,
		endpoint:     mobileclient.Endpoint{DeviceID: "dev", Address: "100.64.0.1:22", TailnetPeerID: "peer-1"},
		history:      make(map[string]*mobileTranscriptList),
	}
	var editor mobileDraftEditor
	editor.Doc = richtext.NewDocument(richtext.NewText(""))

	var frameNow time.Time
	tester := ui.NewTester(func() {
		c := ui.Current()
		frameNow = c.Now()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			// TODO(mygo 1.0): connectionNotice no longer takes a context: give the key to the element it makes with .Key
			a.connectionNotice(nil)
			s := a.session()
			editor.model = a.model
			editor.target = a.draftTarget()
			// TODO(mygo 1.0): conversationBody no longer takes a context: give the key to the element it makes with .Key
			a.conversationBody(nil, s, a.model.Details[s.ID], nil, &editor, false, firstSubmissionView{})
		})
	}, 390, 740)

	// Baseline connected active session.
	tester.Frame()
	if !tester.HasText("正在回复") {
		t.Fatalf("expected live reply caption before resume, got %v", tester.Texts())
	}

	// Step 1: Foreground resume starts reconnect within backgroundCatalogGrace.
	a.backgroundResyncAt = tester.Now()
	m.Connected = false
	m.ConnectionEpoch = ""
	m.ConnectionPhase = app.ConnectionReconnecting
	a.Sync()
	tester.Frame()
	tester.Advance(1500 * time.Millisecond)
	for _, forbidden := range []string{"连接不可用", "正在重连", "正在连接 Tailnet", "执行状态待核对", "状态待确认", "暂时无法查看回复进度", "当前 Agent 尚未就绪", "下一轮 Agent 尚未就绪"} {
		if tester.HasText(forbidden) {
			t.Fatalf("unexpected transient notice %q during resume reconnect: %v", forbidden, tester.Texts())
		}
	}
	if !tester.HasText("正在回复") {
		t.Fatalf("expected live reply caption to remain steady during transient resume, got %v", tester.Texts())
	}

	// Step 2: Dial succeeds, ConnectionSyncing clears Readiness before catalog returns.
	m.Connected = true
	m.ConnectionPhase = app.ConnectionSyncing
	m.Readiness = domain.Readiness{}
	a.Sync()
	tester.Frame()
	for _, forbidden := range []string{"正在同步会话", "当前 Agent 尚未就绪", "下一轮 Agent 尚未就绪", "执行状态待核对"} {
		if tester.HasText(forbidden) {
			t.Fatalf("unexpected transient notice %q during ConnectionSyncing: %v", forbidden, tester.Texts())
		}
	}

	// Step 3: Catalog arrives and settles cleanly.
	m.ConnectionEpoch = "epoch-2"
	m.ConnectionPhase = app.ConnectionIdle
	m.Readiness = domain.Readiness{
		State:     domain.RuntimeReady,
		HarnessID: "codex",
		Harnesses: []domain.HarnessInfo{{ID: "codex", Name: "Codex", State: domain.RuntimeReady}},
	}
	a.Sync()
	tester.Frame()
	if !tester.HasText("正在回复") || tester.HasText("当前 Agent 尚未就绪") || tester.HasText("下一轮 Agent 尚未就绪") {
		t.Fatalf("unexpected post-resume state: %v", tester.Texts())
	}

	// A failed connection is reported in the header, even if the cached turn was active.
	a.backgroundResyncAt = tester.Now()
	m.Connected = false
	m.ConnectionEpoch = ""
	m.ConnectionPhase = app.ConnectionUnavailable
	a.Sync()
	tester.Frame()
	if !tester.HasText("连接不可用") || tester.HasText("执行状态待核对") {
		t.Fatalf("expected the unavailable banner alone, got %v", tester.Texts())
	}

	// After resume grace, Tailnet startup owns the connection status.
	m.Connected = true
	m.ConnectionEpoch = "epoch-3"
	m.ConnectionPhase = app.ConnectionIdle
	a.Sync()
	tester.Frame()
	a.backgroundResyncAt = tester.Now()
	a.savedDevices.Devices = []savedMobileDevice{{Slot: "dev", Endpoint: a.endpoint}}
	a.tailnetStatus.State = "Starting"
	m.Connected = false
	m.ConnectionEpoch = ""
	m.ConnectionPhase = app.ConnectionReconnecting
	a.Sync()
	tester.Frame()
	tester.Advance(backgroundCatalogGrace + 100*time.Millisecond)
	if !tester.HasText("正在连接 Tailnet") || tester.HasText("执行状态待核对") || tester.HasText("暂时无法查看回复进度") || tester.HasText("正在回复") {
		t.Fatalf("expected the Tailnet banner alone after resume grace, got %v", tester.Texts())
	}
	// The last device dial can fail while the Tailnet node is still starting.
	m.ConnectionPhase = app.ConnectionUnavailable
	a.Sync()
	tester.Frame()
	if !tester.HasText("正在连接 Tailnet") || tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("expected Tailnet startup to own the notice after a failed dial, got %v", tester.Texts())
	}

	m.Connected = true
	m.ConnectionPhase = app.ConnectionSyncing
	a.Sync()
	tester.Frame()
	tester.Advance(backgroundCatalogGrace + 100*time.Millisecond)
	count := 0
	for _, message := range tester.Texts() {
		if message == "正在同步会话" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one sync notice, got %d: %v", count, tester.Texts())
	}
	if !tester.HasText("正在回复") || tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("the active reply should remain visible while the connected worker synchronizes: %v", tester.Texts())
	}

	// Agent readiness and live turn status return after the connection settles.
	m.Connected = true
	m.ConnectionEpoch = "epoch-4"
	m.ConnectionPhase = app.ConnectionIdle
	m.Readiness = domain.Readiness{
		State:     domain.RuntimeUnavailable,
		HarnessID: "codex",
		Harnesses: []domain.HarnessInfo{{ID: "codex", Name: "Codex", State: domain.RuntimeUnavailable}},
	}
	a.Sync()
	tester.Frame()
	if !tester.HasText("下一轮 Agent 尚未就绪") || !tester.HasText("正在回复") {
		t.Fatalf("expected real RuntimeUnavailable banner when idle, got %v", tester.Texts())
	}
	m.Readiness.State = domain.RuntimeRefreshing
	m.Readiness.Harnesses[0].State = domain.RuntimeRefreshing
	a.Sync()
	tester.Frame()
	_ = frameNow
	if !tester.HasText("正在刷新运行配置…") {
		t.Fatalf("expected RuntimeRefreshing banner to remain visible, got %v", tester.Texts())
	}
}

func TestMobileResumeUpdatesTranscriptWithoutFading(t *testing.T) {
	const retained = "Previously visible reply"
	const appended = "Reply received while away"
	const replaced = "Latest reply after a long suspension"
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionCompleted}
	m := app.NewModel()
	m.Connected = true
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Generation: "gen-1", Sequence: 2, Sessions: []domain.Session{session}}
	m.SessionID = session.ID
	cached := domain.SessionDetail{
		Session: session, Sequence: 2, HistoryLoaded: true,
		History: &domain.HistoryWindow{First: 1, Last: 2},
		Items: []domain.Item{
			{ID: "u1", Order: 1, Kind: "user", Text: "Check the connection", Final: true},
			{ID: "a1", Order: 2, Kind: "assistant", Text: retained, Final: true},
		},
	}
	m.Details[session.ID] = cached
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, session, m.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	ink := func(text string) uint8 {
		t.Helper()
		bounds, ok := tester.Find(text)
		if !ok {
			t.Fatalf("reply %q is missing: %v", text, tester.Texts())
		}
		frame := tester.Image()
		darkest := uint8(255)
		for y := int(bounds.Y); y < int(bounds.Y+bounds.H); y++ {
			for x := int(bounds.X); x < int(bounds.X+bounds.W); x++ {
				darkest = min(darkest, frame.RGBAAt(x, y).R)
			}
		}
		return darkest
	}
	syncHistory := func(first, last int64, items []domain.Item) {
		t.Helper()
		// A resume snapshot ahead of the cached history invalidates the old page.
		snapshot := m.Snapshot
		snapshot.Sequence = last
		m.ApplySnapshot(snapshot)
		a.Sync()
		tester.Frame()

		fresh := cached
		fresh.Sequence = last
		fresh.History = &domain.HistoryWindow{First: first, Last: last}
		fresh.Items = items
		read := m.BeginHistoryRead(session.ID)
		if err := m.MergeHistoryPage(fresh, read, true, domain.HistoryQuery{SessionID: session.ID}); err != nil {
			t.Fatal(err)
		}
		a.Sync()
		tester.Frame()
	}
	assertSteady := func(text string) {
		t.Helper()
		immediate := ink(text)
		tester.Advance(60 * time.Millisecond)
		mid := ink(text)
		tester.Advance(time.Second)
		settled := ink(text)
		if settled > 100 || immediate != settled || mid != settled {
			t.Fatalf("reply %q flashed on resume: red channel first=%d mid=%d settled=%d", text, immediate, mid, settled)
		}
	}
	tester.Frame()
	before := ink(retained)
	syncHistory(1, 3, append(cached.Items, domain.Item{ID: "a2", Order: 3, Kind: "assistant", Text: appended, Final: true}))
	if !tester.HasText(appended) {
		t.Fatalf("recovered reply did not appear: %v", tester.Texts())
	}
	assertSteady(retained)
	if ink(retained) != before {
		t.Fatal("the retained reply changed brightness after the refresh")
	}

	syncHistory(20, 20, []domain.Item{{ID: "a20", Order: 20, Kind: "assistant", Text: replaced, Final: true}})
	if tester.HasText(retained) {
		t.Fatal("the replaced history page is still visible")
	}
	assertSteady(replaced)
}

func TestMobileReconnectHistoryRefreshKeepsVisibleTailPosition(t *testing.T) {
	const marker = "Last reply before suspension"
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionCompleted}
	var items []domain.Item
	for i := int64(1); i <= 24; i++ {
		items = append(items, domain.Item{
			ID: fmt.Sprintf("reply-%d", i), Order: i, Kind: "assistant",
			Text: fmt.Sprintf("Reply %d", i), Final: true,
		})
	}
	items[11].Text = marker
	cached := domain.SessionDetail{
		Session: session, Sequence: 12, HistoryLoaded: true,
		History: &domain.HistoryWindow{First: 1, Last: 12},
		Items:   items[:12],
	}
	a := newAlignmentTestApp(session, cached)
	m := a.model
	a.endpoint = mobileclient.Endpoint{DeviceID: m.Snapshot.DeviceID, Address: "fixture.local"}
	tester := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			detail := m.Details[session.ID]
			// TODO(mygo 1.0): renderTranscript no longer takes a context: give the key to the element it makes with .Key
			a.renderTranscript(nil, session, detail, true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			a.conversationTopOverlay(nil, session, detail, nil, false, true, true)
		})
	}, 390, 420)
	tester.Advance(time.Second)
	before, ok := tester.Find(marker)
	if !ok || !a.history[session.ID].FollowingEnd() {
		t.Fatalf("expected to start at the cached tail: %v", tester.Texts())
	}

	m.Connected, m.ConnectionEpoch, m.ConnectionPhase = false, "", app.ConnectionUnavailable
	a.Sync()
	tester.Frame()
	tester.Advance(time.Second)
	if !tester.HasText("连接不可用") {
		t.Fatal("connection notice never appeared")
	}

	m.Connected, m.ConnectionEpoch, m.ConnectionPhase = true, "epoch-2", app.ConnectionIdle
	snapshot := m.Snapshot
	snapshot.Sequence = 24
	m.ApplySnapshot(snapshot)
	read := m.BeginHistoryRead(session.ID)
	// A fast worker can deliver both updates before the next UI frame.
	fresh := cached
	fresh.Sequence, fresh.Items = 24, items
	fresh.History = &domain.HistoryWindow{First: 1, Last: 24}
	if err := m.MergeHistoryPage(fresh, read, true, domain.HistoryQuery{SessionID: session.ID}); err != nil {
		t.Fatal(err)
	}
	a.Sync()
	tester.Frame()
	for _, step := range []time.Duration{0, 16 * time.Millisecond, 80 * time.Millisecond, time.Second} {
		tester.Advance(step)
		got, ok := tester.Find(marker)
		if !ok || math.Abs(float64(got.Y-before.Y)) > 1 {
			t.Fatalf("reading position shifted on reconnect: before=%v after=%v rows=%v", before, got, tester.Texts())
		}
	}
	if tester.HasText("连接不可用") {
		t.Fatal("old connection notice remained after recovery")
	}
	a.history[session.ID].ScrollToEnd()
	tester.Frame()
	if !tester.HasText("Reply 24") {
		t.Fatalf("caught-up history is unreachable: %v", tester.Texts())
	}
}

func TestMobileInvalidatedTranscriptCompletesItsBackgroundRead(t *testing.T) {
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionCompleted}
	m := app.NewModel()
	m.Connected, m.ConnectionEpoch, m.WorkerMinor = true, "connected", 37
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Generation: "gen-1", Sessions: []domain.Session{session}}
	m.SessionID = session.ID
	detail := domain.SessionDetail{
		Session: session, HistoryLoaded: true, Sequence: 1,
		History: &domain.HistoryWindow{First: 1, Last: 1, Invalidated: true},
		Items:   []domain.Item{{ID: "a1", Order: 1, Kind: "assistant", Text: "Cached reply", Final: true}},
	}
	m.Details[session.ID] = detail
	controller := app.NewController(t.TempDir())
	page := &mygo.Window{}
	a := &mobileApp{
		mobileShared: newMobileShared(), model: m, controller: controller,
		history: make(map[string]*mobileTranscriptList),
	}
	a.chat = page
	a.windows[page] = true
	mounted := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Show(mounted.Get, func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				a.renderTranscript(page, session, m.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			})
		})
	}, 390, 640)
	tester.SetWindowActive(false)
	mounted.Set(true)
	tester.Frame()
	var read app.Job
	select {
	case read = <-controller.Jobs:
	default:
		t.Fatal("no background history read was queued")
	}
	if read.Method != "session.history" {
		t.Fatalf("unexpected job: %s", read.Method)
	}
	if err := read.Context.Err(); err != nil {
		t.Fatalf("scroll prefetch canceled the background history read: %v", err)
	}
	tester.Frame()
	if !tester.HasText("Cached reply") || len(controller.Jobs) != 0 {
		t.Fatalf("background read did not keep the cached page steady: %v", tester.Texts())
	}
	fresh := detail
	fresh.Sequence = 2
	fresh.History = &domain.HistoryWindow{First: 1, Last: 2}
	fresh.Items = append(fresh.Items, domain.Item{ID: "a2", Order: 2, Kind: "assistant", Text: "Recovered reply", Final: true})
	data, err := json.Marshal(fresh)
	if err != nil {
		t.Fatal(err)
	}
	read.Apply(m, data, nil)
	a.Sync()
	tester.Frame()
	if !tester.HasText("Cached reply") || !tester.HasText("Recovered reply") {
		t.Fatalf("background read did not update the visible history: %v", tester.Texts())
	}
}

func TestNonPooledDeviceRowDoesNotFlashOfflineDuringResumeRefresh(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	p := lightColors
	root := &mobileApp{mobileShared: newMobileShared()}
	saved := savedMobileDevice{
		Slot: "builder",
		Name: "构建机",
		Endpoint: mobileclient.Endpoint{
			DeviceID:      "builder",
			Address:       "100.64.0.20:22",
			User:          "alice",
			TailnetPeerID: "peer-builder",
		},
	}
	root.savedDevices.Devices = []savedMobileDevice{saved}
	root.tailnetStatus = tailnet.Snapshot{
		State: "Running",
		Peers: []tailnet.Peer{{ID: "peer-builder", Address: "100.64.0.20", Online: true}},
	}
	// Stale catalog from before background suspend (> 2*sessionCatalogInterval).
	root.sessionCatalogs = map[string]mobileclient.DeviceCatalog{
		"builder": {
			RequestedAt: now.Add(-10 * time.Minute),
			CheckedAt:   now.Add(-10 * time.Minute),
		},
	}

	// While a catalog refresh is in flight, row must not flash 离线.
	root.sessionCatalogCancels = map[string]context.CancelFunc{"builder": func() {}}
	if _, _, status, _ := root.deviceRowPresentation(saved, p, now); status != "正在连接" {
		t.Fatalf("in-flight refresh status = %q, want 正在连接", status)
	}

	// Without in-flight cancel but still inside backgroundResyncAt grace, still not 离线.
	delete(root.sessionCatalogCancels, "builder")
	root.backgroundResyncAt = now.Add(-1 * time.Second)
	if _, _, status, _ := root.deviceRowPresentation(saved, p, now); status != "正在连接" {
		t.Fatalf("resync grace status = %q, want 正在连接", status)
	}

	// Once grace expires and no fresh catalog arrived, row becomes 离线.
	if _, _, status, _ := root.deviceRowPresentation(saved, p, now.Add(backgroundCatalogGrace)); status != "离线" {
		t.Fatalf("post-grace stale status = %q, want 离线", status)
	}

	// Explicit Tailnet peer offline overrides refresh/grace immediately.
	root.sessionCatalogCancels["builder"] = func() {}
	root.tailnetStatus.Peers[0].Online = false
	if _, _, status, _ := root.deviceRowPresentation(saved, p, now); status != "离线" {
		t.Fatalf("peer-offline status = %q, want 离线", status)
	}
}

func TestMobileTransientPresentationConnectedMatchesGrace(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	m.Snapshot = domain.Snapshot{DeviceID: "dev-1"}
	a := &mobileApp{
		mobileShared: newMobileShared(),
		controller:   app.NewController(""),
		endpoint:     mobileclient.Endpoint{DeviceID: "dev-1", Address: "10.0.0.1:22"},
		model:        m,
	}
	var connected bool
	tester := ui.NewTester(func() {
		a.capturePost()
		sig := a.signals()
		ui.Effect(func() {
			sig.devicesRev.Get()
			sig.detailRev.Get()
			connected = a.presentationConnected()
		})
	}, 390, 200)
	tester.Frame()
	if !connected {
		t.Fatal("expected connected=true when model.Connected is true")
	}

	m.Connected = false
	m.ConnectionPhase = app.ConnectionReconnecting
	a.Sync()
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	if !connected {
		t.Fatal("expected presentationConnected=true inside transient reconnect grace")
	}

	tester.Advance(connectionNoticeBusyDelay)
	if connected {
		t.Fatal("expected presentationConnected=false after grace expires")
	}

	// Hard ConnectionUnavailable drops presentationConnected immediately.
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	a.Sync()
	tester.Frame()
	m.Connected = false
	m.ConnectionPhase = app.ConnectionUnavailable
	a.Sync()
	tester.Frame()
	if connected {
		t.Fatal("expected presentationConnected=false immediately on ConnectionUnavailable")
	}
}

func TestMobileResumeReconnectDelegatedTailDoesNotShiftTranscript(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name          string
		tailKind      string
		collapseTools bool
	}{
		{name: "folded_tool_group", tailKind: "tool", collapseTools: true},
		{name: "expanded_tool_group", tailKind: "tool", collapseTools: false},
		{name: "standalone_compaction", tailKind: "compaction", collapseTools: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := domain.Session{
				ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Reconnect Tail",
				HarnessID: "codex", Status: domain.ExecutionRunning,
			}
			var items []domain.Item
			var turns []domain.Turn
			for i := 1; i <= 15; i++ {
				tid := fmt.Sprintf("t%d", i)
				tStart := now.Add(time.Duration(i*10) * time.Second)
				tEnd := tStart.Add(2 * time.Second)
				dur := int64(2000)
				st := domain.ExecutionCompleted
				if i == 15 {
					st = domain.ExecutionRunning
					tEnd = time.Time{}
				}
				turn := domain.Turn{ID: tid, Order: int64(i), Status: st, StartedAt: &tStart}
				if !tEnd.IsZero() {
					turn.CompletedAt = &tEnd
					turn.DurationMS = &dur
				}
				turns = append(turns, turn)
				order := int64(i * 4)
				items = append(items, domain.Item{
					ID: fmt.Sprintf("u%d", i), TurnID: tid, Order: order, Kind: "user",
					Text: fmt.Sprintf("User prompt %d with enough text to wrap nicely", i), SentAt: &tStart, Final: true,
				})
				if i < 15 {
					items = append(items, domain.Item{
						ID: fmt.Sprintf("a%d", i), TurnID: tid, Order: order + 1, Kind: "assistant",
						Text: fmt.Sprintf("Assistant reply %d with several words of explanation.", i), Final: true,
					})
					continue
				}
				if tc.tailKind == "tool" {
					items = append(items, domain.Item{
						ID: "tool-15", TurnID: tid, Order: order + 1, ActivityOrder: order + 1, Kind: "tool",
						Presentation: "command", Name: "go test ./...", Status: "running",
					})
				} else {
					items = append(items, domain.Item{
						ID: "comp-15", TurnID: tid, Order: order + 1, ActivityOrder: order + 1, Kind: "activity",
						Presentation: "compaction", Status: "running",
					})
				}
			}
			detail := domain.SessionDetail{
				Session: session, Sequence: 100, HistoryLoaded: true,
				History: &domain.HistoryWindow{First: 4, Last: 62, Older: true, LiveSequence: 100},
				Turns:   turns,
				Items:   items,
			}
			a := newAlignmentTestApp(session, detail)
			a.controller = app.NewController("")
			a.endpoint = mobileclient.Endpoint{DeviceID: a.model.Snapshot.DeviceID, Address: "mac.local"}
			a.model.Snapshot.Workspaces = []domain.Workspace{{ID: "w1", DeviceID: a.model.Snapshot.DeviceID, Name: "shioji"}}
			a.model.Snapshot.Sequence = 100
			a.model.Snapshot.Generation = "gen-1"
			a.model.WorkspaceID = "w1"
			a.model.Preferences.CollapseLatestTools = tc.collapseTools
			a.model.WorkerMinor = 45
			a.model.Readiness = domain.Readiness{
				State: domain.RuntimeReady, HarnessID: "codex",
				Models: []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
				Harnesses: []domain.HarnessInfo{{
					ID: "codex", Name: "Codex", State: domain.RuntimeReady,
					Models:      []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
					Permissions: []string{"default"},
				}},
			}

			const marker = "User prompt 15 with enough text to wrap nicely"
			tester := ui.NewTester(func() {
				a.conversation(nil, false)
			}, 390, 760)
			tester.Advance(time.Second)
			base, ok := tester.Find(marker)
			if !ok {
				t.Fatalf("expected marker visible at bottom: %v", tester.Texts())
			}
			list := a.history[session.ID]
			if !list.FollowingEnd() {
				t.Fatal("expected transcript to follow end initially")
			}

			assertSteady := func(stage string) {
				t.Helper()
				pos, ok := tester.Find(marker)
				if !ok || math.Abs(float64(pos.Y-base.Y)) > 0.5 {
					t.Fatalf("%s shifted transcript: base.Y=%.2f got.Y=%.2f ok=%t texts=%v", stage, base.Y, pos.Y, ok, tester.Texts())
				}
				if !list.FollowingEnd() {
					t.Fatalf("%s lost end following", stage)
				}
			}

			// Resume reconnect extends past grace window so presentationConnected drops while recovering.
			m := a.model
			prev := m.ConnectionPhase
			m.Connected = false
			m.ConnectionEpoch = ""
			m.ConnectionPhase = app.ConnectionReconnecting
			a.connectionPhaseChanged(prev)
			a.replyActivation++
			a.Sync()
			tester.Frame()
			assertSteady("reconnecting_f0")
			for step := 1; step <= 15; step++ {
				tester.Advance(100 * time.Millisecond)
				assertSteady(fmt.Sprintf("reconnecting_%dms", step*100))
			}
			if tester.HasText("暂时无法查看回复进度") || tester.HasText("正在执行命令") || tester.HasText("正在压缩上下文") {
				t.Fatalf("unexpected status copy during recovery: %v", tester.Texts())
			}

			// Reconnect completes through syncing, snapshot invalidation, and history refresh.
			prev = m.ConnectionPhase
			m.Connected = true
			m.ConnectionPhase = app.ConnectionSyncing
			a.connectionPhaseChanged(prev)
			a.Sync()
			tester.Frame()
			assertSteady("syncing_f0")
			tester.Advance(100 * time.Millisecond)
			assertSteady("syncing_100ms")

			prev = m.ConnectionPhase
			m.Connected = true
			m.ConnectionEpoch = "epoch-2"
			m.ConnectionPhase = app.ConnectionIdle
			snap := m.Snapshot
			snap.Sequence = 105
			m.ApplySnapshot(snap)
			a.connectionPhaseChanged(prev)
			read := m.BeginHistoryRead(session.ID)
			a.Sync()
			tester.Frame()
			assertSteady("snapshot_f0")
			tester.Advance(100 * time.Millisecond)
			assertSteady("snapshot_100ms")

			fresh := detail
			fresh.Sequence = 105
			fresh.History = &domain.HistoryWindow{First: 4, Last: 62, Older: true, LiveSequence: 105}
			if err := m.MergeHistoryPage(fresh, read, true, domain.HistoryQuery{SessionID: session.ID}); err != nil {
				t.Fatal(err)
			}
			a.Sync()
			tester.Frame()
			assertSteady("merged_f0")
			tester.Advance(500 * time.Millisecond)
			assertSteady("merged_500ms")

			// Hard disconnect (not recovering) must still expose the explicit disconnected progress notice.
			prev = m.ConnectionPhase
			m.Connected = false
			m.ConnectionEpoch = ""
			m.ConnectionPhase = app.ConnectionUnavailable
			a.connectionPhaseChanged(prev)
			a.Sync()
			tester.Frame()
			tester.Advance(500 * time.Millisecond)
			if !tester.HasText("暂时无法查看回复进度") {
				t.Fatalf("expected explicit disconnected progress notice on ConnectionUnavailable, got %v", tester.Texts())
			}
		})
	}
}

func TestMobileResumeReconnectAllContentTypesKeepPosition(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
	}{
		{name: "streaming_reasoning"},
		{name: "pending_plan_proposal"},
		{name: "markdown_image"},
		{name: "expanded_session_goal"},
		{name: "usage_limit_notice"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := domain.ExecutionCompleted
			if tc.name == "streaming_reasoning" {
				status = domain.ExecutionRunning
			} else if tc.name == "usage_limit_notice" {
				status = domain.ExecutionFailed
			}
			session := domain.Session{
				ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Resume All",
				HarnessID: "codex", Status: status,
				Context: domain.LaunchContext{CWD: "/repo"},
			}
			if tc.name == "expanded_session_goal" {
				session.Goal = &domain.Goal{
					Objective: "Complete the full mobile reconnect audit across every transcript and dock surface",
					State:     domain.GoalActive,
					CreatedAt: now.Unix(),
				}
			}
			var items []domain.Item
			var turns []domain.Turn
			for i := 1; i <= 15; i++ {
				tid := fmt.Sprintf("t%d", i)
				tStart := now.Add(time.Duration(i*10) * time.Second)
				tEnd := tStart.Add(2 * time.Second)
				dur := int64(2000)
				st := domain.ExecutionCompleted
				if i == 15 {
					st = status
					if st.Active() {
						tEnd = time.Time{}
					}
				}
				turn := domain.Turn{ID: tid, Order: int64(i), Status: st, StartedAt: &tStart}
				if !tEnd.IsZero() {
					turn.CompletedAt = &tEnd
					turn.DurationMS = &dur
				}
				if i == 15 && tc.name == "usage_limit_notice" {
					reset := now.Add(time.Hour)
					turn.UsageLimit = &domain.UsageLimit{ResetAt: &reset}
				}
				turns = append(turns, turn)
				order := int64(i * 4)
				items = append(items, domain.Item{
					ID: fmt.Sprintf("u%d", i), TurnID: tid, Order: order, Kind: "user",
					Text: fmt.Sprintf("User prompt %d with enough text to wrap nicely", i), SentAt: &tStart, Final: true,
				})
				if i < 15 {
					items = append(items, domain.Item{
						ID: fmt.Sprintf("a%d", i), TurnID: tid, Order: order + 1, Kind: "assistant",
						Text: fmt.Sprintf("Assistant reply %d with several words of explanation.", i), Final: true,
					})
					continue
				}
				switch tc.name {
				case "streaming_reasoning":
					items = append(items, domain.Item{
						ID: "reas-15", TurnID: tid, Order: order + 1, ActivityOrder: order + 1,
						Kind: "reasoning", Presentation: "reasoning", Name: "正在分析",
						Text: "First paragraph of live reasoning.\n\nSecond paragraph of live reasoning with extra detail.",
					})
				case "pending_plan_proposal":
					items = append(items, domain.Item{
						ID: "plan-15", TurnID: tid, Order: order + 1, Kind: "assistant", Final: true,
						PlanProposal: &domain.PlanProposal{
							Title:  "Implementation Plan",
							Status: "pending",
							Steps:  []string{"Inspect reconnect layout"},
						},
					})
				case "markdown_image":
					items = append(items, domain.Item{
						ID: "img-15", TurnID: tid, Order: order + 1, Kind: "assistant", Final: true,
						Text: "Captured screenshot:\n\n![chart](docs/chart.png)",
					})
				default:
					items = append(items, domain.Item{
						ID: "a15", TurnID: tid, Order: order + 1, Kind: "assistant", Final: true,
						Text: "Assistant reply 15 with several words of explanation.",
					})
				}
			}
			detail := domain.SessionDetail{
				Session: session, Sequence: 100, HistoryLoaded: true,
				History: &domain.HistoryWindow{First: 4, Last: 62, Older: true, LiveSequence: 100},
				Turns:   turns,
				Items:   items,
			}
			a := newAlignmentTestApp(session, detail)
			a.directory = t.TempDir()
			a.controller = app.NewController("")
			a.endpoint = mobileclient.Endpoint{DeviceID: a.model.Snapshot.DeviceID, Address: "mac.local"}
			a.model.Snapshot.Workspaces = []domain.Workspace{{ID: "w1", DeviceID: a.model.Snapshot.DeviceID, Name: "shioji"}}
			a.model.Snapshot.Sequence = 100
			a.model.Snapshot.Generation = "gen-1"
			a.model.WorkspaceID = "w1"
			a.model.WorkerMinor = 45
			a.model.Readiness = domain.Readiness{
				State: domain.RuntimeReady, HarnessID: "codex",
				Models: []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
				Harnesses: []domain.HarnessInfo{{
					ID: "codex", Name: "Codex", State: domain.RuntimeReady,
					Models:      []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
					Permissions: []string{"default"},
				}},
			}
			if tc.name == "markdown_image" {
				bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 120, 80)))
				cache := a.imageCache()
				key := mobileImageKey{workspace: "w1", session: "s1", target: "docs/chart.png", scope: "/repo\x00"}
				cache.entries[key] = &mobileImageEntry{image: bmp, epoch: a.model.ConnectionEpoch}
			}

			const marker = "User prompt 15 with enough text to wrap nicely"
			tester := ui.NewTester(func() {
				a.conversation(nil, false)
			}, 390, 760)
			tester.Advance(time.Second)
			if tc.name == "expanded_session_goal" {
				if err := tester.Click("目标摘要"); err != nil {
					t.Fatalf("expected goal summary chip: %v (%v)", err, tester.Texts())
				}
				tester.Advance(time.Second)
			}
			base, ok := tester.Find(marker)
			if !ok {
				t.Fatalf("expected marker visible at bottom: %v", tester.Texts())
			}
			list := a.history[session.ID]
			if !list.FollowingEnd() {
				t.Fatal("expected transcript to follow end initially")
			}

			assertSteady := func(stage string) {
				t.Helper()
				pos, ok := tester.Find(marker)
				if !ok || math.Abs(float64(pos.Y-base.Y)) > 0.5 {
					t.Fatalf("%s shifted transcript: base.Y=%.2f got.Y=%.2f ok=%t texts=%v", stage, base.Y, pos.Y, ok, tester.Texts())
				}
				if !list.FollowingEnd() {
					t.Fatalf("%s lost end following", stage)
				}
			}

			// Step 1: Disconnect & reconnect past grace window.
			m := a.model
			prev := m.ConnectionPhase
			m.Connected = false
			m.ConnectionEpoch = ""
			m.ConnectionPhase = app.ConnectionReconnecting
			a.resetMarkdownImageFetches()
			a.connectionPhaseChanged(prev)
			a.replyActivation++
			tester.Frame()
			assertSteady("reconnecting_f0")
			for step := 1; step <= 15; step++ {
				tester.Advance(100 * time.Millisecond)
				assertSteady(fmt.Sprintf("reconnecting_%dms", step*100))
			}

			// Step 2: Syncing -> snapshot invalidation -> history merge.
			prev = m.ConnectionPhase
			m.Connected = true
			m.ConnectionPhase = app.ConnectionSyncing
			a.connectionPhaseChanged(prev)
			tester.Frame()
			assertSteady("syncing_f0")
			tester.Advance(100 * time.Millisecond)
			assertSteady("syncing_100ms")

			prev = m.ConnectionPhase
			m.Connected = true
			m.ConnectionEpoch = "epoch-2"
			m.ConnectionPhase = app.ConnectionIdle
			a.resetMarkdownImageFetches()
			snap := m.Snapshot
			snap.Sequence = 105
			m.ApplySnapshot(snap)
			a.connectionPhaseChanged(prev)
			read := m.BeginHistoryRead(session.ID)
			tester.Frame()
			assertSteady("snapshot_f0")
			tester.Advance(100 * time.Millisecond)
			assertSteady("snapshot_100ms")

			fresh := detail
			fresh.Sequence = 105
			fresh.History = &domain.HistoryWindow{First: 4, Last: 62, Older: true, LiveSequence: 105}
			if err := m.MergeHistoryPage(fresh, read, true, domain.HistoryQuery{SessionID: session.ID}); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			assertSteady("merged_f0")
			tester.Advance(500 * time.Millisecond)
			assertSteady("merged_500ms")
		})
	}
}
