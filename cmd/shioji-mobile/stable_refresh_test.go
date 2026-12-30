//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileStablePermissionPopover(t *testing.T) {
	const sid = "permission"
	detail := makeFilledAuditDetail(sid, 2, true)
	detail.Session.AutoApprovalID = "grant"
	a, draft := newAuditMobileApp(sid, detail)
	tester := stableComposer(t, a, draft)
	if err := tester.Click("权限"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Advance(time.Second)
	const revoke = "恢复逐次询问"
	if !tester.HasText(revoke) {
		t.Fatalf("popover missing: %v", tester.Texts())
	}
	refresh := func() {
		a.bump(a.transcriptRev(sid), a.signals().composerRev, a.signals().overlayRev)
		tester.Frame()
		tester.Advance(time.Second)
	}
	refresh()
	if !tester.HasText(revoke) {
		t.Fatal("streaming dismissed the open popover")
	}
	detail.Session.AutoApprovalID = ""
	a.model.Snapshot.Sessions[0] = detail.Session
	a.model.Details[sid] = detail
	refresh()
	if tester.HasText(revoke) {
		t.Fatal("obsolete grant action survived revocation")
	}
}

func TestMobileStableSideChat(t *testing.T) {
	const sid = "side"
	a, _ := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 2, true))
	a.preview = true
	st := a.sideChatFor(sid)
	st.open = true
	st.messages = []protocol.SideChatMessage{{Role: "user", Text: "原始问题"}}
	a.Sync()
	tester := ui.NewTester(func() { a.mobileSideChatPanel(sid) }, 390, 780)
	defer tester.Close()
	tester.Advance(time.Second)
	before := stableNodeID(t, tester, "原始问题")
	a.bump(a.signals().overlayRev)
	tester.Frame()
	tester.Advance(time.Second)
	if stableNodeID(t, tester, "原始问题") != before {
		t.Error("unrelated overlay remounted previous question")
	}
	st.setDraft("新增问题")
	a.sendSideChat(sid)
	tester.Frame()
	tester.Advance(time.Second)
	if !tester.HasText("新增问题") {
		t.Errorf("missing question after send: %v", tester.Texts())
	}
	if stableNodeID(t, tester, "原始问题") != before {
		t.Error("append remounted previous question")
	}
}

func TestMobileStableQuoteTray(t *testing.T) {
	const sid = "quote"
	a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 2, true))
	key := draft.target.key
	for _, id := range []string{"first", "second"} {
		a.model.Attachments[key] = append(a.model.Attachments[key], app.DraftAttachment{Ready: true, Attachment: domain.Attachment{ID: id, Name: id, Kind: domain.QuotedExcerptResource, SourcePath: "item:" + id}})
	}
	tester := ui.NewTester(func() { a.mobileQuoteTray(&mygo.Window{}, draft) }, 390, 780)
	defer tester.Close()
	tester.Advance(time.Second)
	before := stableNodeID(t, tester, "清空")
	tester.Click("展开")
	tester.Advance(time.Second)
	if !tester.HasText("first") {
		t.Fatalf("did not expand: %v", tester.Texts())
	}
	a.model.Drafts[key] = "typing"
	a.bump(a.signals().composerRev)
	tester.Frame()
	tester.Advance(time.Second)
	if stableNodeID(t, tester, "清空") != before {
		t.Fatal("tray rebuilt on toggle or typing")
	}
}

func TestMobileStableHistoryNotice(t *testing.T) {
	const sid = "history"
	detail := makeFilledAuditDetail(sid, 2, true)
	detail.HistoryLoaded = true
	detail.History = &domain.HistoryWindow{First: 1, Last: 1, Invalidated: true}
	a, _ := newAuditMobileApp(sid, detail)
	a.preview = true
	a.model.HistoryReads[sid] = &app.HistoryRead{Error: "context deadline exceeded"}
	tester := ui.NewTester(func() { a.conversationTopOverlay(&mygo.Window{}, detail.Session, detail, nil, false, false, true) }, 390, 780)
	defer tester.Close()
	tester.Advance(time.Second)
	before := stableNodeID(t, tester, "重试")
	a.bump(a.transcriptRev(sid), a.signals().overlayRev)
	tester.Frame()
	tester.Advance(time.Second)
	if stableNodeID(t, tester, "重试") != before {
		t.Fatal("history notice remounted on transcript refresh")
	}
	a.model.HistoryReads[sid].Pending = true
	a.bump(a.transcriptRev(sid))
	tester.Frame()
	tester.Advance(time.Second)
	if tester.HasText("重试") {
		t.Fatal("retry button survived pending read")
	}
}

func stableNodeID(t *testing.T, tester *ui.Tester, label string) uint64 {
	t.Helper()
	for _, node := range tester.Access().Nodes {
		if node.Label == label {
			return node.ID
		}
	}
	t.Fatalf("missing %q: %v", label, tester.Texts())
	return 0
}

func stableComposer(t *testing.T, a *mobileApp, draft *mobileDraftEditor) *ui.Tester {
	page := &mygo.Window{}
	a.windows = map[*mygo.Window]bool{page: true}
	draft.target = a.draftTarget()
	a.model.Drafts[draft.target.key] = "test"
	draft.Sync(a.model, draft.target.key, nil)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.End)).Children(func() { a.drawComposer(page, a.session(), draft, false, false) })
	}, 390, 780)
	t.Cleanup(tester.Close)
	tester.Advance(time.Second)
	return tester
}

func TestMobileStableComposerNotices(t *testing.T) {
	const sid = "notices"
	a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 2, true))
	draft.attachmentError = "附件错误"
	stop := &mobileSessionStop{generation: a.model.ConversationGeneration(), err: "停止失败"}
	a.sessionStops = map[app.WorkKey]*mobileSessionStop{a.model.WorkKey(sid, ""): stop}
	compact := a.compaction(a.session())
	compact.message = "压缩待确认"
	compact.phase = mobileCompactionUnknown
	tester := stableComposer(t, a, draft)
	before := map[string]uint64{}
	for _, label := range []string{"关闭附件提示", "重试停止", "核对压缩结果"} {
		before[label] = stableNodeID(t, tester, label)
	}
	refresh := func() {
		a.bump(a.signals().composerRev, a.transcriptRev(sid))
		tester.Frame()
		tester.Advance(time.Second)
	}
	refresh()
	for label, id := range before {
		if stableNodeID(t, tester, label) != id {
			t.Errorf("remounted %q", label)
		}
	}
	stop.problem = "停止结果待确认"
	draft.attachmentError = "新错误"
	compact.message = ""
	refresh()
	if tester.HasText("重试停止") || tester.HasText("核对压缩结果") || !tester.HasText("新错误") {
		t.Fatalf("stale notices: %v", tester.Texts())
	}
}

func TestMobileStableComposerActions(t *testing.T) {
	const sid = "actions"
	a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 2, true))
	tester := stableComposer(t, a, draft)
	for _, label := range []string{"停止", "添加附件", "运行配置"} {
		before := stableNodeID(t, tester, label)
		a.bump(a.signals().composerRev, a.transcriptRev(sid), a.signals().overlayRev)
		tester.Frame()
		tester.Advance(time.Second)
		if stableNodeID(t, tester, label) != before {
			t.Errorf("remounted %q", label)
		}
	}
}

func TestMobileStableSearchResults(t *testing.T) {
	const sid = "find"
	detail := makeFilledAuditDetail(sid, 2, false)
	detail.Items[0].Text = "保留此行"
	detail.Items[1].Text = "目标一"
	detail.Items[2].Text = "目标二"
	detail.Items[3].Text = "简短回复"
	a, _ := newAuditMobileApp(sid, detail)
	a.preview = true
	page := &mygo.Window{}
	a.windows = map[*mygo.Window]bool{page: true}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.renderTranscript(page, detail.Session, detail, true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			a.conversationTopOverlay(page, detail.Session, detail, nil, false, false, true)
		})
	}, 390, 780)
	defer tester.Close()
	tester.Advance(time.Second)
	a.openConversationFind(page, detail.Session, false)
	tester.Frame()
	tester.Advance(time.Second)
	r := a.find.run
	r.readError = "查找失败"
	r.item = detail.Items[1].ID
	a.bump(a.signals().findRev)
	tester.Frame()
	tester.Advance(time.Second)
	retry := stableNodeID(t, tester, "重试查找")
	a.bump(a.transcriptRev(sid))
	tester.Frame()
	tester.Advance(time.Second)
	if stableNodeID(t, tester, "重试查找") != retry {
		t.Error("find status remounted while streaming")
	}
	old := stableNodeID(t, tester, "保留此行")
	if err := tester.Focus(inConversationFind); err != nil {
		t.Fatal(err)
	}
	tester.Type("目标")
	tester.Frame()
	for range 5 {
		a.bump(a.transcriptRev(sid))
		tester.Frame()
	}
	for i := 0; i < 2; i++ {
		tester.Key(0, ui.KeyEnter)
		tester.Frame()
		tester.Advance(time.Second)
		r := a.find.run
		if r.total != 2 || r.current != i || r.mark == nil || r.cancelDelay != nil {
			t.Fatalf("match %d: got %d of %d, mark=%v", i, r.current, r.total, r.mark)
		}
		if stableNodeID(t, tester, "保留此行") != old {
			t.Error("moving highlight replaced an unrelated message")
		}
	}
	tester.Type("三")
	tester.Frame()
	pending := a.find.run
	if pending.cancelDelay == nil {
		t.Fatal("missing delayed search")
	}
	a.closeConversationFind()
	a.refresh()
	tester.Frame()
	tester.Advance(time.Second)
	if pending.cancelDelay != nil || tester.HasText(inConversationFind) {
		t.Fatal("search survived closing")
	}
}
