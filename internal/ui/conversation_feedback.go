package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

var feedbackBell = designIcon("M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4")
var feedbackInfo = designIcon("M12 8h.01M12 12v5M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0")
var feedbackTrash = designIcon("M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7M14 10v7")

type feedbackSource struct{ connection, workspace, session string }

func feedbackKey(f app.Feedback) string {
	return fmt.Sprintf("%q/%q/%q/%q", f.ConnectionID, f.WorkspaceID, f.SessionID, f.ID)
}

func (v *View) feedbackSource() feedbackSource {
	return feedbackSource{v.Model.ConnectionID(), v.Model.WorkspaceID, v.Model.SessionID}
}

type conversationMessage struct {
	app.Feedback
	remaining                   time.Duration
	tick                        time.Time
	waiting, dismissed, details bool
	inline                      bool
}
type conversationFeedback struct {
	messages          []conversationMessage
	clearing          []conversationMessage
	clearStarted      time.Time
	open              bool
	replaying         string
	focusRecent       bool
	toastPaused       bool
	toastHovered      bool
	copiedActionKey   string
	copiedActionUntil time.Time

	revSig           *n.Signal[uint64]
	openSig          *n.Signal[bool]
	copiedCancel     func()
	submissionTimers map[string]func()
	clearCancel      func()
	toastCancel      func()
}

func (s *conversationFeedback) revSignal() *n.Signal[uint64] {
	if s.revSig == nil {
		s.revSig = n.NewSignal(uint64(0))
	}
	return s.revSig
}

func (s *conversationFeedback) bump() {
	if s.revSig != nil {
		s.revSig.Set(s.revSig.Peek() + 1)
	}
}

func (s *conversationFeedback) openSignal() *n.Signal[bool] {
	if s.openSig == nil {
		s.openSig = n.NewSignal(s.open)
	}
	return s.openSig
}

func (s *conversationFeedback) setOpen(open bool) {
	s.open = open
	if s.openSig != nil && s.openSig.Peek() != open {
		s.openSig.Set(open)
	}
	s.bump()
}

func (v *View) feedbackState() *conversationFeedback {
	root := v.splitRoot()
	if root.feedback == nil {
		root.feedback = &conversationFeedback{}
	}
	return root.feedback
}

func (v *View) bumpFeedback() {
	v.feedbackState().bump()
	v.bump(v.signals().feedbackRev)
	if v.parent != nil {
		v.splitRoot().bump(v.splitRoot().signals().feedbackRev)
	}
}

func (v *View) markActionCopied(key string, now time.Time) {
	s := v.feedbackState()
	s.copiedActionKey = key
	s.copiedActionUntil = now.Add(1800 * time.Millisecond)
	if s.copiedCancel != nil {
		s.copiedCancel()
		s.copiedCancel = nil
	}
	if c := n.TryCurrent(); c != nil {
		s.copiedCancel = c.After(1800*time.Millisecond, func() {
			s.copiedCancel = nil
			if s.copiedActionKey == key {
				s.copiedActionKey = ""
				s.copiedActionUntil = time.Time{}
			}
			v.bumpFeedback()
		})
	}
	v.bumpFeedback()
}

func (v *View) actionCopied(key string) bool {
	c := n.Current()
	s := v.feedbackState()
	if s.copiedActionKey != key || s.copiedActionUntil.IsZero() {
		return false
	}
	remaining := s.copiedActionUntil.Sub(c.Now())
	if remaining <= 0 {
		s.copiedActionKey = ""
		s.copiedActionUntil = time.Time{}
		return false
	}
	if s.copiedCancel == nil {
		s.copiedCancel = c.After(remaining, func() {
			s.copiedCancel = nil
			if s.copiedActionKey == key {
				s.copiedActionKey = ""
				s.copiedActionUntil = time.Time{}
			}
			v.bumpFeedback()
		})
	}
	return true
}

func sameFeedback(a, b app.Feedback) bool {
	return a.ID == b.ID && a.ConnectionID == b.ConnectionID && a.WorkspaceID == b.WorkspaceID && a.SessionID == b.SessionID
}
func feedbackLifetime(f app.Feedback) time.Duration {
	switch f.Kind {
	case app.FeedbackSuccess:
		return 4 * time.Second
	case app.FeedbackInformation:
		if f.Ephemeral {
			return 2 * time.Second
		}
		return 6 * time.Second
	case app.FeedbackFailure:
		if f.AutoDismiss {
			return 7 * time.Second
		}
	}
	return 0
}
func (s *conversationFeedback) put(f app.Feedback, now time.Time, waiting bool) {
	f.Details = feedbackDetails(f.Details)
	lifetime := time.Duration(0)
	if !waiting {
		lifetime = feedbackLifetime(f)
	}
	for i := range s.messages {
		if sameFeedback(s.messages[i].Feedback, f) {
			old := s.messages[i]
			if old.Feedback == f && old.waiting == waiting {
				return
			}
			s.messages[i] = conversationMessage{Feedback: f, remaining: lifetime, tick: now, waiting: waiting, dismissed: old.dismissed && old.Kind == f.Kind, details: old.details}
			s.bump()
			return
		}
	}
	s.messages = append(s.messages, conversationMessage{Feedback: f, remaining: lifetime, tick: now, waiting: waiting})
	if len(s.messages) > 30 {
		s.messages = append([]conversationMessage(nil), s.messages[len(s.messages)-30:]...)
	}
	s.bump()
}

func (s *conversationFeedback) replay(key string, now time.Time) {
	for i := range s.messages {
		entry := &s.messages[i]
		if entry.waiting || entry.Ephemeral || feedbackKey(entry.Feedback) != key {
			continue
		}
		entry.dismissed, entry.details = false, false
		entry.remaining, entry.tick = feedbackLifetime(entry.Feedback), now
		s.replaying, s.focusRecent = key, false
		s.setOpen(false)
		return
	}
}
func (v *View) reportFeedback(f app.Feedback) {
	if f.ConnectionID == "" {
		f.ConnectionID = v.Model.ConnectionID()
	}
	if f.WorkspaceID == "" {
		f.WorkspaceID = v.Model.WorkspaceID
	}
	if f.SessionID == "" {
		f.SessionID = v.Model.SessionID
	}
	if f.ID == "" {
		f.ID = domain.NewID()
	}
	v.feedbackState().put(f, v.frameTime, false)
	v.bumpFeedback()
}

// Redact diagnostics before they are used in either the visible message or
// the expandable details.
var feedbackURL = regexp.MustCompile(`https?://[^\s<>"']+`)
var feedbackAuthorization = regexp.MustCompile(`(?i)((?:"|')?authorization(?:"|')?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\r\n]+)`)
var feedbackCredential = regexp.MustCompile(`(?i)((?:"|')?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|password|(?:client[_-]?)?secret)(?:"|')?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;}]+)`)

func feedbackDetails(message string) string {
	message = feedbackURL.ReplaceAllStringFunc(message, func(raw string) string {
		u, e := url.Parse(raw)
		if e != nil {
			return "[链接已隐藏]"
		}
		u.User = nil
		u.Path = ""
		u.RawPath = ""
		u.RawQuery = ""
		u.Fragment = ""
		return u.String()
	})
	message = feedbackAuthorization.ReplaceAllString(message, "${1}[已隐藏]")
	return feedbackCredential.ReplaceAllString(message, "${1}[已隐藏]")
}

// Keep the original feedback for identity, updates and replay. Both the popup
// and recent list use the same reading order: reason, then useful guidance.
func isFeedbackTimeout(message string) bool {
	message = strings.TrimSpace(message)
	return message == context.DeadlineExceeded.Error() || strings.HasSuffix(message, ": "+context.DeadlineExceeded.Error()) ||
		message == "i/o timeout" || strings.HasSuffix(message, ": i/o timeout")
}

func feedbackCopy(f app.Feedback) (title, body, details string) {
	title, body, details = f.Title, f.Body, strings.TrimSpace(f.Details)
	if isFeedbackTimeout(body) {
		body = "等待设备响应超时。"
	}
	if isFeedbackTimeout(details) {
		if title == "" {
			title = "设备响应超时"
		} else if body == "" {
			body = "等待设备响应超时。"
		}
		return title, body, ""
	}
	if strings.Contains(details, "exec: WaitDelay expired before I/O complete") && strings.Contains(details, "Git:") {
		if title == "" {
			title = "Git 未返回完整结果"
		}
		return
	}
	if title == "" {
		line, _, _ := strings.Cut(details, "\n")
		first := []rune(line)
		title = string(first[:min(160, len(first))])
		if len(first) > 160 {
			title += "…"
		}
		if details == title {
			details = ""
		}
		return
	}
	if details == "" || f.Kind == app.FeedbackSuccess || f.Kind == app.FeedbackInformation {
		return
	}
	generic := title == "操作未完成"
	if generic && body == "操作未能完成，原有内容已保留。" {
		body = ""
	}
	if len([]rune(details)) <= 160 && strings.Count(details, "\n") < 3 {
		if generic {
			title = details
		} else if details != title && details != body {
			if body == "" {
				body = details
			} else {
				body = details + "\n" + body
			}
		}
		details = ""
	} else {
		line, _, _ := strings.Cut(details, "\n")
		preview := []rune(line)
		summary := string(preview[:min(160, len(preview))]) + "…"
		if body == "" {
			body = summary
		} else {
			body = summary + "\n" + body
		}
	}
	return
}

func (v *View) syncConversationFeedback() {
	c := n.Current()
	m := v.Model
	s := v.feedbackState()
	source := v.feedbackSource()
	now := c.Now()
	for _, f := range m.Feedbacks {
		s.put(f, now, f.Kind == app.FeedbackSubmissionUncertain)
		sameSource := f.ConnectionID == source.connection && f.WorkspaceID == source.workspace && f.SessionID == source.session
		if sameSource && f.Details != "" && f.Details == m.Error {
			v.feedbackObservedError = m.Error
		}
		if f.Kind == app.FeedbackSubmissionUncertain || sameSource && f.Kind == app.FeedbackSubmissionFailed {
			for i := range s.messages {
				if sameFeedback(s.messages[i].Feedback, f) {
					s.messages[i].inline = true
				}
			}
		}
	}
	m.Feedbacks = nil
	s.messages = slices.DeleteFunc(s.messages, func(message conversationMessage) bool {
		return message.Kind == app.FeedbackSubmissionUncertain && !m.UncertainSubmissions[message.ID]
	})
	for id := range v.submissionCheckError {
		if _, ok := m.Pending[id]; !ok {
			delete(v.submissionCheckError, id)
		}
	}
	// Existing error producers are observed once. Asynchronous jobs additionally
	// capture their actual source at dispatch, rather than the selected pane later.
	if v.feedbackObservedError != m.Error {
		v.feedbackObservedError = m.Error
		if m.Error != "" && !isFeedbackTimeout(m.Error) && m.Error != app.ModelUnavailableMessage && m.Error != v.splitRoot().draftSaveError && !v.conversationErrorHasState() {
			v.reportFeedback(app.Feedback{Details: m.Error})
		}
	}
}

func (v *View) conversationErrorHasState() bool {
	m := v.Model
	_, hasHistoryAction := m.HistoryActions[m.SessionID]
	if hasHistoryAction || !m.Connected || v.currentConnectionPhase() != app.ConnectionIdle || m.RunReadiness().State != "ready" || v.splitRoot().draftSaveError != "" || m.ArchivedContext() != "" {
		return true
	}
	for _, in := range m.Pending {
		if in.WorkspaceID == m.WorkspaceID && in.SessionID == m.SessionID {
			return true
		}
	}
	return false
}

func (v *View) feedbackErrorCovered(m *app.Model, source feedbackSource) bool {
	for id, in := range m.Pending {
		owner := m.PendingDevices[id]
		if owner == "" {
			owner = "local"
		}
		if owner == source.connection && in.SessionID == source.session && in.WorkspaceID == source.workspace {
			return true
		}
	}
	_, history := m.HistoryActions[source.session]
	if history {
		return true
	}
	for _, s := range m.Snapshot.Sessions {
		if s.ID == source.session && (s.ContextChanged || s.ExecutionGuard != "") {
			return true
		}
	}
	return false
}

type conversationStatus struct {
	id, title, body, details string
	icon                     *n.SVG
	compact                  bool
	priority                 int
	actions                  []statusAction
}
type statusAction struct {
	label              string
	accessibilityLabel string
	disabled           bool
	run                func()
}

func (v *View) showFeedbackDevice() {
	v.deviceSelected = v.Model.ConnectionID()
	v.deviceList = false
	v.devices = true
	v.Sync()
	v.bump(v.signals().devicesRev, v.signals().overlayRev)
}
func (v *View) conversationStatuses() []conversationStatus {
	c := n.Current()
	m := v.Model
	source := v.feedbackSource()
	state := v.feedbackState()
	var out []conversationStatus
	device := statusAction{label: "设备详情", run: func() { v.showFeedbackDevice() }}
	if v.splitRoot().draftSaveError != "" {
		copyLabel := "复制草稿"
		if v.actionCopied("save-draft") {
			copyLabel = "已复制"
		}
		out = append(out, conversationStatus{id: "save", title: "草稿尚未保存", body: "本次修改仍保留在当前窗口，请重试保存，或先复制草稿。", details: v.splitRoot().draftSaveError, icon: fileAttachmentIcon, priority: 0, actions: []statusAction{{label: "重试保存", disabled: v.splitRoot().Saver == nil, run: func() { root := v.splitRoot(); root.lastQueued = nil; root.queueState(); v.bumpFeedback() }}, {label: copyLabel, accessibilityLabel: "复制草稿", run: func() {
			c := n.Current()
			v.collectBindings()
			c.WriteClipboard(referencePlainText(referenceDocumentText(v.composerContent(m.DraftKey()))))
			v.markActionCopied("save-draft", c.Now())
		}}}})
	}
	ids := []string{}
	for id, in := range m.Pending {
		owner := m.PendingDevices[id]
		if owner == "" {
			owner = "local"
		}
		if owner == source.connection && in.WorkspaceID == source.workspace && in.SessionID == source.session && m.UncertainSubmissions[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		id := id
		// Fast receipts can settle during the automatic lookup. Keep the
		// warning out of the way while that first lookup catches up.
		if m.Connected && v.submissionCheckError[id] == "" {
			if remaining := v.submissionWarningDelay(c.Now(), id, source); remaining > 0 {
				if state.submissionTimers == nil {
					state.submissionTimers = map[string]func(){}
				}
				if _, armed := state.submissionTimers[id]; !armed {
					state.submissionTimers[id] = c.After(remaining, func() {
						delete(state.submissionTimers, id)
						v.bumpFeedback()
					})
				}
				continue
			}
		}
		out = append(out, conversationStatus{id: "submit:" + id, title: "消息是否送达仍待确认", body: submissionCheckMessage(m.Connected, v.submissionCheckError[id]), details: v.submissionCheckError[id], icon: feedbackInfo, priority: 1, actions: []statusAction{{label: "查看发送结果", disabled: !m.Connected || v.Controller == nil, run: func() { v.querySubmission(id, source) }}, {label: "查看原文", run: func() { v.feedbackOriginal = !v.feedbackOriginal; v.bumpFeedback() }}}})
	}
	if !m.HasPendingInput() {
		if notice := v.submissionFailure(); notice != nil {
			out = append(out, conversationStatus{id: "send-error:" + notice.ID, title: notice.Title, details: notice.Details, icon: feedbackInfo, priority: 1,
				actions: []statusAction{{label: "返回草稿", disabled: m.HasRetainedHomeDraft(notice.ID) && m.HasDraftContent("home"), run: func() {
					m.RestoreRetainedHomeDraft(notice.ID)
					v.dismissSubmissionFailure("")
					v.focusComposer = true
					v.bump(v.signals().composerRev)
					v.bumpFeedback()
				}}}})
		}
	}
	if status := v.stopConversationStatus(); status != nil {
		out = append(out, *status)
	}
	if status := v.historyConversationStatus(); status != nil {
		out = append(out, *status)
	}
	if status := v.importedConversationStatus(); status != nil {
		out = append(out, *status)
	}
	d := m.Details[m.SessionID]
	if d.Session.Status.NeedsRecovery() || d.Session.Recovery != nil && d.Session.Recovery.CanContinue && (d.Session.Status == "abandoned" || d.Session.Status == "interrupted" || d.Session.Status == "failed") {
		out = append(out, conversationStatus{id: "recovery", priority: 2})
	}
	if d.Session.ContextChanged || d.Session.ExecutionGuard != "" {
		title, body := "执行分支已改变", "请在分支选择中核对并确认当前执行上下文。"
		if d.Session.ExecutionGuard != "" {
			title = "当前操作无法继续"
			body = "执行状态需要核对，草稿与队列已保留。"
		}
		out = append(out, conversationStatus{id: "context", title: title, body: body, details: d.Session.ExecutionGuard, icon: branchIcon, priority: 3, actions: []statusAction{{label: "查看分支", disabled: !m.Connected, run: func() {
			v.branchOpen = true
			v.branchSearch = ""
			v.requestGit(true)
			v.bump(v.signals().branchRev)
		}}, device}})
	}
	for _, a := range m.Attachments[m.DraftKey()] {
		if a.Error != "" && a.Attachment.Kind != domain.PathAttachmentResource {
			out = append(out, conversationStatus{id: "attachments", title: "附件暂时无法用于发送", body: "部分附件或引用尚未完成准备，正文和其他附件已保留。", details: a.Error, icon: fileAttachmentIcon, priority: 4, actions: []statusAction{{label: "重试准备", disabled: v.Controller == nil || !m.Connected, run: func() {
				key := m.DraftKey()
				for i, a := range m.Attachments[key] {
					if a.Error != "" && a.Attachment.Kind != domain.PathAttachmentResource {
						a.Error = ""
						m.Attachments[key][i] = a
						v.uploadDraft(key, i)
					}
				}
				v.bump(v.signals().composerRev)
				v.bumpFeedback()
			}}}})
			break
		}
	}
	if title := v.connectionBlocker(); title != "" && !n.Untrack(v.loadingBlocksComposer) {
		phase := v.currentConnectionPhase()
		action := v.connectionRecoveryAction()
		body := ""
		compact := false
		var actions []statusAction
		switch phase {
		case app.ConnectionWorkerUnavailable:
			compact = true
			if key := source.connection; v.canOpenRemoteTerminal(key) {
				actions = append(actions, statusAction{label: "打开终端", run: func() {
					v.openRemoteTerminal(key, v.currentRemoteWorkdir(key))
				}})
			}
			actions = append(actions, action)
		case app.ConnectionSyncFailed:
			body = "正在重新同步。"
			actions = []statusAction{action}
		default:
			actions = []statusAction{action, device}
		}
		out = append(out, conversationStatus{id: "connection", title: title, body: body, details: m.ConnectionError, icon: recoveryIcon, compact: compact, priority: 5, actions: actions})
	}
	if title, details := v.agentBlocker(); title != "" {
		var actions []statusAction
		if m.SessionHarnessMissing(m.SessionID) && m.CanSwitchHarness() {
			actions = append(actions, statusAction{label: "切换 Agent", run: func() {
				v.runMenu = runMenuHarnesses
				v.bump(v.signals().composerRev, v.signals().overlayRev)
			}})
		}
		actions = append(actions, statusAction{label: "打开 Agent 设置", run: func() {
			v.showFeedbackDevice()
			v.deviceTab = "agents"
			v.bump(v.signals().devicesRev)
		}})
		out = append(out, conversationStatus{id: "runtime", title: title, details: details, icon: feedbackInfo, priority: 5, actions: actions})
	}
	if kind := m.ArchivedContext(); kind != "" {
		session := m.SessionID
		if kind == "工作区" {
			session = ""
		}
		pending := v.pendingArchiveChange(m.WorkspaceID, session)
		label := "恢复" + kind
		if pending != nil {
			label = pending.label()
		}
		out = append(out, conversationStatus{id: "archived", title: kind + "已归档", icon: feedbackInfo, compact: true, priority: 6, actions: []statusAction{{label: label, disabled: pending != nil || !v.canManage(source.connection), run: func() { v.restoreArchivedContext(kind) }}}})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].priority < out[j].priority })
	return out
}

func (f *conversationMessage) submissionFailureFor(source feedbackSource) bool {
	return f.Kind == app.FeedbackSubmissionFailed && !f.dismissed && f.ConnectionID == source.connection &&
		f.WorkspaceID == source.workspace && f.SessionID == source.session
}

func (v *View) submissionFailure() *conversationMessage {
	source := v.feedbackSource()
	entries := v.feedbackState().messages
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].submissionFailureFor(source) {
			return &entries[i]
		}
	}
	return nil
}

func (v *View) dismissSubmissionFailure(questionID string) {
	source := v.feedbackSource()
	entries := v.feedbackState().messages
	changed := false
	for i := range entries {
		f := &entries[i]
		if f.submissionFailureFor(source) && (questionID == "" || f.QuestionID == questionID) {
			f.dismissed = true
			changed = true
		}
	}
	if changed {
		v.bumpFeedback()
	}
}

func submissionCheckMessage(connected bool, issue string) string {
	if !connected {
		return "连接恢复后会查询发送结果。"
	}
	if issue != "" {
		return "暂时无法查询发送结果。"
	}
	return ""
}

func actionFailureTitle(method string) string {
	switch method {
	case "session.submit", "turn.steer":
		return "消息未发送"
	case "queue.add", "turn.enqueue":
		return "无法添加待发消息"
	case "queue.edit":
		return "无法保存待发消息"
	case "queue.remove":
		return "无法移除待发消息"
	case "git.checkout":
		return "无法切换分支"
	case "git.status":
		return "无法读取分支"
	case "session.fork":
		return "无法分叉会话"
	case "session.restart":
		return "无法修改已发送的消息"
	}
	return ""
}

func (v *View) submissionWarningDelay(now time.Time, id string, source feedbackSource) time.Duration {
	for _, entry := range v.feedbackState().messages {
		if entry.Kind == app.FeedbackSubmissionUncertain && entry.ID == id && entry.ConnectionID == source.connection &&
			entry.WorkspaceID == source.workspace && entry.SessionID == source.session {
			return 1200*time.Millisecond - now.Sub(entry.tick)
		}
	}
	return 0
}

func (v *View) querySubmission(id string, source feedbackSource) {
	m := v.Model
	in, ok := m.Pending[id]
	if !ok || source != v.feedbackSource() {
		return
	}
	if v.submissionCheckError == nil {
		v.submissionCheckError = make(map[string]string)
	}
	delete(v.submissionCheckError, id)
	if !v.do(app.Job{Method: "operation", Input: m.SubmissionReceiptQuery(id), Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer v.bumpFeedback()
		if _, ok := m.Pending[id]; !ok {
			return
		}
		if err != nil {
			v.submissionCheckError[id] = err.Error()
			return
		}
		var op domain.Operation
		if err := json.Unmarshal(b, &op); err != nil || op.ID != in.OperationID {
			v.submissionCheckError[id] = "设备返回了不匹配的发送结果"
			return
		}
		delete(v.submissionCheckError, id)
		m.ApplyOperation(op)
	}}) {
		v.submissionCheckError[id] = "设备操作繁忙"
	}
	v.bumpFeedback()
}
func (v *View) renderConversationStatus(t *n.Theme, s conversationStatus, count, index int) {
	source := v.feedbackSource()
	foldKey := "feedback:" + source.connection + ":" + source.workspace + ":" + source.session
	folded := v.Model.Collapsed[foldKey] && !s.compact
	top := float32(processingPanelExpandedDisclosureInset - processingPanelDisclosureShift)
	bottom := float32(processingPanelExpandedDisclosureInset + processingPanelDisclosureShift)
	if folded {
		top, bottom = processingPanelFoldedDisclosureInset, processingPanelFoldedDisclosureInset
	}
	panelStyle := []style.Attr{
		style.Width(style.Fill),
		style.Padding(top, processingPanelInset, bottom, processingPanelInset),
	}
	if s.compact {
		panelStyle = []style.Attr{
			style.Width(style.Fill),
			style.Height(44),
			style.Padding(7, processingPanelInset),
		}
	}
	panel := processingPanelSurface(n.Column().Key("status:"+s.id).Style(panelStyle...).Label("会话状态面板"), t)
	panel.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Height(processingPanelHeadingRow), style.Gap(4), style.Align(style.Center)).Children(func() {
			heading := func(disclosure bool) {
				n.Row().Style(style.Gap(processingPanelIconGap), style.Align(style.Baseline)).Children(func() {
					font := n.Font{Family: t.Font, Size: 13, Weight: 500}
					inlineSymbol(s.icon, s.title, font, processingPanelIconSize, style.Palette.TextMuted)
					n.Text(s.title).Style(style.FontSize(13), style.FixedLineHeight(processingPanelHeadingLine), style.FontWeight(500))
					if disclosure {
						angle := float32(0)
						if folded {
							angle = -90
						}
						inlineSymbol(disclosureDown, s.title, font, 11, style.Palette.TextMuted, angle)
					}
				})
			}
			if s.compact {
				heading(false)
			} else {
				label := "折叠会话状态"
				if folded {
					label = "展开会话状态"
				}
				processingPanelDisclosure().Label(label).Children(func() { heading(true) }).OnClick(func() {
					v.Model.SetCollapsed(foldKey, !folded)
					v.bumpFeedback()
				})
			}
			n.Row().Style(style.Grow(1), style.MinWidth(0))
			v.feedbackStatusPager(t, count, index)
			if s.compact {
				for _, a := range s.actions {
					a := a
					ghost(a.label).Style(style.Height(processingPanelActionHeight), style.FontSize(12)).Disabled(a.disabled).OnClick(func() {
						a.run()
						v.bumpFeedback()
					})
				}
			}
		})
		if folded || s.compact {
			return
		}
		n.Column().Style(style.Width(style.Fill), style.Padding(8, 0, 0, processingPanelTextInset), style.Gap(12)).Children(func() {
			if s.body != "" {
				n.Text(s.body).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
			}
			n.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(messageFooterGap)).Children(func() {
				for i, a := range s.actions {
					a := a
					attrs := []style.Attr{style.Height(processingPanelActionHeight), style.FontSize(12)}
					if i == 0 {
						attrs = append(attrs, style.Background(style.Palette.Border), style.Padding(0, 10))
					}
					action := ghost(a.label).Style(attrs...).Disabled(a.disabled)
					if a.accessibilityLabel != "" {
						action.Label(a.accessibilityLabel)
					}
					action.OnClick(func() {
						if source == v.feedbackSource() {
							a.run()
							v.bumpFeedback()
						}
					})
				}
				if s.details != "" {
					ghost("查看详情").Style(style.FontSize(12), style.Height(processingPanelActionHeight)).OnClick(func() {
						v.feedbackDetail = !v.feedbackDetail
						v.bumpFeedback()
					})
				}
			})
			if v.feedbackDetail && s.details != "" {
				processingPanelDivider(t)
				n.Text(feedbackDetails(s.details)).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
			}
			if v.feedbackOriginal && strings.HasPrefix(s.id, "submit:") {
				if in, ok := v.Model.Pending[strings.TrimPrefix(s.id, "submit:")]; ok {
					n.Text(in.Text).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20)).Selectable()
				}
			}
		})
	})
}
func (v *View) conversationStatusPanel(t *n.Theme) {
	sig := v.signals()
	state := v.feedbackState()

	type statusPanelState struct {
		scope    feedbackSource
		selected conversationStatus
		active   bool
		count    int
		index    int
		dockGap  float32
		gap      float32
	}

	compute := func() statusPanelState {
		v.syncConversationFeedback()
		statuses := v.conversationStatuses()
		scope := v.feedbackSource()
		if scope != v.feedbackScope {
			v.feedbackScope = scope
			v.feedbackSelection = 0
			v.feedbackPinnedID = ""
			v.feedbackDetail = false
			v.feedbackOriginal = false
		}
		v.feedbackStatuses = statuses
		if v.feedbackPinnedID != "" {
			found := false
			for i, s := range statuses {
				if s.id == v.feedbackPinnedID {
					v.feedbackSelection = i
					found = true
					break
				}
			}
			if !found {
				v.feedbackPinnedID = ""
				v.feedbackSelection = 0
			}
		}
		v.feedbackSelection = min(max(0, v.feedbackSelection), max(0, len(statuses)-1))
		var selected conversationStatus
		if len(statuses) > 0 {
			selected = statuses[v.feedbackSelection]
		}
		if selected.id != v.feedbackStatusID {
			v.feedbackDetail, v.feedbackOriginal = false, false
			if v.requestBeingEdited() {
				v.Model.SetCollapsed("feedback:"+scope.connection+":"+scope.workspace+":"+scope.session, true)
			}
			v.feedbackStatusID = selected.id
		}
		active := selected.id != "" && selected.id != "recovery"
		dockGap := float32(0)
		if scope.session != "" {
			dockGap = 8
		}
		gap := float32(0)
		if active {
			gap = 8
		}
		return statusPanelState{
			scope:    scope,
			selected: selected,
			active:   active,
			count:    len(statuses),
			index:    v.feedbackSelection,
			dockGap:  dockGap,
			gap:      gap,
		}
	}

	init := compute()
	var retained conversationStatus
	if init.active {
		retained = init.selected
	}
	activeSig := n.NewSignal(init.active)
	dockGapSig := n.NewSignal(init.dockGap)
	renderSeq := n.NewSignal(uint64(1))
	countSig := n.NewSignal(init.count)
	indexSig := n.NewSignal(init.index)
	gapAnim := n.NewAnimated(init.gap, motionAnimation(240*time.Millisecond))

	first := true
	n.WatchFunc(func() struct{} {
		_ = state.revSignal().Get()
		_ = sig.feedbackRev.Get()
		_ = sig.bannerRev.Get()
		_ = sig.composerRev.Get()
		_ = sig.requestsRev.Get()
		_ = sig.activeSessionID.Get()
		_ = sig.activeWorkspaceID.Get()
		_ = sig.activeDeviceID.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if first {
			first = false
			return
		}
		next := compute()
		if next.active {
			retained = next.selected
		}
		activeSig.Set(next.active)
		countSig.Set(next.count)
		indexSig.Set(next.index)
		dockGapSig.Set(next.dockGap)
		gapAnim.Set(next.gap)
		renderSeq.Set(renderSeq.Peek() + 1)
	}, nil)

	frame := n.Column().Key("conversation-status").Style(
		style.Width(style.Fill),
		style.MaxWidth(768),
		style.Overflow(style.Clip),
		style.MarginBottom(func() float32 { return gapAnim.Get() - dockGapSig.Get() }),
	)
	animatedContentHeight(frame, func() bool { return activeSig.Get() }, 240*time.Millisecond, func() {
		n.DynamicOn(func() uint64 { return renderSeq.Get() }, func(_ uint64) {
			if retained.id == "" {
				return
			}
			v.renderConversationStatus(t, retained, countSig.Peek(), indexSig.Peek())
		})
	})

	n.DynamicOn(func() [2]string {
		sig.activeSessionID.Get()
		sig.feedbackRev.Get()
		scope := v.feedbackSource()
		return [2]string{scope.connection, scope.session}
	}, func(scope [2]string) {
		if scope[1] == "" {
			return
		}
		d := v.Model.Details[scope[1]]
		v.recovery(t, d)
	})
}

func (v *View) feedbackScopeLabel(f app.Feedback) string {
	m := v.persistenceModel()
	parts := []string{}
	for _, w := range m.Snapshot.Workspaces {
		if w.ID == f.WorkspaceID {
			parts = append(parts, w.Name)
			break
		}
	}
	for _, s := range m.Snapshot.Sessions {
		if s.ID == f.SessionID {
			parts = append(parts, s.Title)
			break
		}
	}
	name := m.LocalName()
	for _, d := range m.Connections {
		if d.ID == f.ConnectionID {
			name = d.Name
			break
		}
	}
	return strings.Join(append(parts, name), " · ")
}
func (v *View) feedbackButton(t *n.Theme) {
	c := n.Current()
	root := v.splitRoot()
	state := root.feedbackState()
	openSig := state.openSignal()
	const clearFade = 120 * time.Millisecond

	clearAlpha := n.NewAnimated(float32(1), motionAnimation(clearFade))
	listHeight := n.NewAnimated(float32(36), motionAnimation(180*time.Millisecond))

	n.Watch(openSig.Get, func(open, _ bool) {
		state.open = open
		if !open {
			state.clearing = nil
			if state.clearCancel != nil {
				state.clearCancel()
				state.clearCancel = nil
			}
		}
		state.bump()
		root.bump(root.signals().feedbackRev)
	})
	n.OnCleanup(func() {
		if state.clearCancel != nil {
			state.clearCancel()
			state.clearCancel = nil
		}
	})

	button := iconButton(feedbackBell, "最近消息").Tooltip("最近消息")
	button.OnClick(func() {
		next := !openSig.Peek()
		state.focusRecent = next
		state.setOpen(next)
		root.bump(root.signals().feedbackRev)
	})

	popover(button, openSig, func(panel n.Element) {
		panel.Style(
			style.Width(360),
			style.MaxWidth(360),
			style.Padding(4),
			style.Radius(10),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Dynamic(func() style.Attr { return style.Background(raised(c.Theme())) }),
		).Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Height(28), style.PaddingStart(8), style.Align(style.Center)).Children(func() {
				n.Text("最近消息").Style(style.FontSize(13), style.FixedLineHeight(20), style.Grow(1))
				iconButton(feedbackTrash, "清空所有消息").Disabled(func() bool {
					_ = state.revSignal().Get()
					_ = root.signals().feedbackRev.Get()
					return !slices.ContainsFunc(state.messages, func(message conversationMessage) bool { return !message.waiting && !message.Ephemeral })
				}).OnClick(func() {
					now := n.Current().Now()
					if !n.Current().Preferences().ReduceMotion {
						state.clearing = slices.DeleteFunc(slices.Clone(state.messages), func(message conversationMessage) bool { return message.waiting || message.Ephemeral })
						state.clearStarted = now
						clearAlpha.Jump(1)
						clearAlpha.Set(0)
						if state.clearCancel != nil {
							state.clearCancel()
						}
						state.clearCancel = n.Current().After(clearFade, func() {
							state.clearCancel = nil
							state.clearing = nil
							state.bump()
							root.bump(root.signals().feedbackRev)
						})
					} else {
						state.clearing = nil
					}
					state.messages = slices.DeleteFunc(state.messages, func(message conversationMessage) bool { return !message.waiting })
					state.replaying, state.focusRecent = "", false
					state.bump()
					root.bump(root.signals().feedbackRev)
				})
			})

			countVisible := func() int {
				count := 0
				for _, message := range state.clearing {
					if !message.waiting && !message.Ephemeral {
						count++
					}
				}
				for _, message := range state.messages {
					if !message.waiting && !message.Ephemeral {
						count++
					}
				}
				return count
			}

			// Jump height immediately when popover mounts, then animate updates.
			initH := float32(min(400, max(36, countVisible()*44)))
			listHeight.Jump(initH)
			n.Effect(func() {
				_ = state.revSignal().Get()
				_ = root.signals().feedbackRev.Get()
				target := float32(min(400, max(36, countVisible()*44)))
				if c.Preferences().ReduceMotion {
					listHeight.Jump(target)
				} else {
					listHeight.Set(target)
				}
			})

			scroll := n.ScrollView().Key("recent-list").Style(style.Width(style.Fill), style.Height(listHeight.Get)).Label("最近消息列表")
			scroll.Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(0)).FocusGroup(n.Vertical).Children(func() {
					n.DynamicOn(func() uint64 {
						return state.revSignal().Get() + root.signals().feedbackRev.Get()
					}, func(_ uint64) {
						messages := state.messages
						if len(state.clearing) > 0 {
							messages = slices.Concat(state.clearing, state.messages)
						}
						empty := true
						for i := len(messages) - 1; i >= 0; i-- {
							message := messages[i]
							if message.waiting || message.Ephemeral {
								continue
							}
							key := feedbackKey(message.Feedback)
							clearing := i < len(state.clearing)
							rowKey := key
							if clearing {
								rowKey = "cleared:" + key
							}
							source := root.feedbackScopeLabel(message.Feedback)
							title, body, _ := feedbackCopy(message.Feedback)
							summary := strings.Join(strings.Fields(body), " ")
							if summary == "" {
								summary = source
							}
							rowAttrs := []style.Attr{style.Width(style.Fill), style.Height(44), style.Padding(4, 8)}
							if clearing {
								rowAttrs = append(rowAttrs, style.Opacity(clearAlpha.Get))
							}
							row := control(6).Key(rowKey).Style(rowAttrs...).Label(title).Description(source).Tooltip(source)
							row.IgnoreInput(clearing).AccessHidden(clearing)
							if empty && state.focusRecent && !clearing {
								row.AutoFocus()
								state.focusRecent = false
							}
							empty = false
							row.Children(func() {
								n.Column().Style(style.Width(style.Fill)).Children(func() {
									n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
										icon := feedbackInfo
										if message.Kind == app.FeedbackSuccess {
											icon = check
										}
										inlineSymbol(icon, title, n.Font{Family: t.Font, Size: 13, Weight: 400}, 14, style.Palette.TextMuted)
										n.Text(title).Style(style.FontSize(13), style.FixedLineHeight(18), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									})
									n.Text(summary).Style(style.Width(style.Fill), style.PaddingStart(0), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
								})
							})
							replayKey := key
							row.OnClick(func() {
								state.replay(replayKey, n.Current().Now())
								root.bump(root.signals().feedbackRev)
								button.Focus()
							})
						}
						if empty {
							n.Text("暂无消息").Key("empty").Style(
								style.Padding(8),
								style.FontSize(12),
								style.FixedLineHeight(20),
								style.TextColor(style.Palette.TextMuted),
								fadeStyle(120*time.Millisecond),
							)
						}
					})
				})
			})
		})
	})
}
func (v *View) openFeedbackSource(f app.Feedback) {
	m := v.Model
	for _, s := range m.Snapshot.Sessions {
		if s.ID == f.SessionID && s.WorkspaceID == f.WorkspaceID && m.WorkspaceConnection(s.WorkspaceID) == f.ConnectionID {
			v.navigateSession(s.ID, s.WorkspaceID)
			return
		}
	}
}
func (v *View) conversationMessageOverlay(t *n.Theme) {
	if v.parent != nil {
		return
	}
	v.renderMessageOverlay(t, v.feedbackState(), "")
}

func (v *View) renderMessageOverlay(t *n.Theme, state *conversationFeedback, windowLabel string) {
	c := n.Current()
	sig := v.signals()
	size := c.Size()

	computeTop := func() float32 {
		if v.findState().mode == findLocal {
			return 104
		}
		return 56
	}
	topAnim := n.NewAnimated(computeTop(), motionAnimation(160*time.Millisecond))

	n.Effect(func() {
		_ = sig.findRev.Get()
		target := computeTop()
		if c.Preferences().ReduceMotion {
			topAnim.Jump(target)
		} else {
			topAnim.Set(target)
		}
	})
	n.OnCleanup(func() {
		if state.toastCancel != nil {
			state.toastCancel()
			state.toastCancel = nil
		}
	})

	cancelToastTimer := func() {
		if state.toastCancel != nil {
			state.toastCancel()
			state.toastCancel = nil
		}
	}

	n.Overlay(func() {
		n.DynamicOn(func() uint64 {
			return state.revSignal().Get() + sig.feedbackRev.Get() + sig.overlayRev.Get()
		}, func(_ uint64) {
			if windowLabel == "" {
				v.syncConversationFeedback()
			}
			now := n.Current().Now()
			state.messages = slices.DeleteFunc(state.messages, func(entry conversationMessage) bool {
				return entry.Ephemeral && entry.dismissed
			})
			active := -1
			for i := len(state.messages) - 1; i >= 0; i-- {
				if !state.messages[i].dismissed && (!state.messages[i].inline || feedbackKey(state.messages[i].Feedback) == state.replaying) {
					if active < 0 {
						active = i
					}
					if feedbackKey(state.messages[i].Feedback) == state.replaying {
						active = i
						break
					}
				}
			}
			if active < 0 {
				state.replaying = ""
				state.toastPaused = false
				state.toastHovered = false
				cancelToastTimer()
				return
			}
			message := &state.messages[active]
			title, body, details := feedbackCopy(message.Feedback)
			if feedbackKey(message.Feedback) != state.replaying {
				state.replaying = ""
			}
			paused := state.open || state.toastPaused
			for i := range state.messages {
				entry := &state.messages[i]
				if !entry.waiting && !entry.dismissed && feedbackLifetime(entry.Feedback) > 0 {
					shouldTick := !state.open && (i != active || !paused)
					if shouldTick && !entry.tick.IsZero() {
						entry.remaining -= now.Sub(entry.tick)
					}
					if entry.remaining <= 0 {
						entry.dismissed = true
					}
					entry.tick = now
				}
			}
			if message.dismissed || state.open {
				state.toastPaused = false
				state.toastHovered = false
				cancelToastTimer()
				state.messages = slices.DeleteFunc(state.messages, func(entry conversationMessage) bool {
					return entry.Ephemeral && entry.dismissed
				})
				return
			}

			msgKey := feedbackKey(message.Feedback)
			var toast n.Element
			toastReady := false

			armTimer := func() {
				cancelToastTimer()
				if state.toastPaused || state.open || message.waiting || feedbackLifetime(message.Feedback) <= 0 {
					return
				}
				rem := max(time.Millisecond, message.remaining)
				state.toastCancel = n.Current().After(rem, func() {
					state.toastCancel = nil
					if toastReady && (state.toastHovered || toast.FocusWithin()) {
						state.toastPaused = true
						return
					}
					state.bump()
					v.bump(sig.feedbackRev)
				})
			}

			toastRight := func() float32 {
				_ = sig.inspectorOpen.Get()
				_ = sig.inspectorRev.Get()
				_ = sig.sidebarOpen.Get()
				_ = sig.sidebarRev.Get()
				w := size.Get().Width
				if v.floatingInspectorRailVisible(w - v.resolvedSidebarWidth(w)) {
					return floatingRailClearance
				}
				return 16
			}
			toastWidth := func() float32 {
				w := size.Get().Width
				return min(336, max(200, w-toastRight()-16))
			}

			toast = n.Column().Key("toast:"+msgKey).Style(
				style.Position(style.Absolute),
				style.Top(topAnim.Get),
				style.Right(toastRight),
				style.Width(toastWidth),
				style.Padding(8, 12),
				style.Radius(10),
				style.Background(raised(t)),
				style.BorderWidth(1),
				style.BorderColor(style.Palette.Border),
				style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: 0, Color: style.RGBA(0, 0, 0, .08)}),
				style.Gap(8),
				fadeStyle(180*time.Millisecond),
			).Label("弹出消息")
			toastReady = true

			updatePause := func() {
				now := n.Current().Now()
				wasPaused := state.toastPaused
				nowPaused := state.toastHovered || (toastReady && toast.FocusWithin())
				if wasPaused == nowPaused {
					return
				}
				if !wasPaused && !message.tick.IsZero() && !message.waiting && feedbackLifetime(message.Feedback) > 0 {
					message.remaining -= now.Sub(message.tick)
				}
				message.tick = now
				state.toastPaused = nowPaused
				if nowPaused {
					cancelToastTimer()
				} else {
					armTimer()
				}
			}
			toast.OnHover(func(in bool) {
				state.toastHovered = in
				updatePause()
			})
			toast.OnFocus(func(_ bool) { updatePause() })
			toast.OnFocusLeave(func() { updatePause() })

			armTimer()

			detailsSig := n.NewSignal(message.details)
			feedbackVal := message.Feedback
			toast.Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
					icon := feedbackInfo
					if message.Kind == app.FeedbackSuccess {
						icon = check
					}
					n.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						sourceLabel := windowLabel
						if sourceLabel == "" {
							sourceLabel = v.feedbackScopeLabel(feedbackVal)
						}
						n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
							font := n.Font{Family: t.Font, Size: 11, Weight: 400}
							inlineSymbol(icon, sourceLabel, font, statusIconSize, style.Palette.TextMuted).Label("消息来源图标")
							n.Text(sourceLabel).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill))
						})
						heading := n.Text(title).Style(style.PaddingStart(0), style.FontSize(13), style.FixedLineHeight(20), style.FontWeight(500), style.Width(style.Fill))
						if title != message.Title {
							heading.Selectable()
						}
					})
					iconButton(closeIcon, "关闭消息").Style(style.Width(24), style.Height(24)).OnClick(func() {
						message.dismissed = true
						state.toastPaused = false
						state.toastHovered = false
						cancelToastTimer()
						state.bump()
						v.bump(sig.feedbackRev)
					})
				})
				canNavigate := windowLabel == "" && feedbackVal.SessionID != "" && feedbackVal.SessionID != v.Model.SessionID
				if body != "" || details != "" || canNavigate {
					n.Column().Style(style.Width(style.Fill), style.PaddingStart(0), style.Gap(8)).Children(func() {
						if body != "" {
							n.ScrollView().Key("message-body").Style(style.Width(style.Fill), style.MaxHeight(80)).Label("消息说明").Children(func() {
								n.Text(body).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
							})
						}
						if details != "" {
							n.Show(detailsSig, func() {
								n.Column().Key("message-details").Style(style.Width(style.Fill), disclosureStyle(180*time.Millisecond)).Children(func() {
									n.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(120)).Children(func() {
										n.Text(details).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
									})
								})
							})
						}
						if canNavigate || details != "" {
							n.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
								if canNavigate {
									ghost("查看会话").Label("查看会话").Style(style.Padding(0, 0, 0, 0), style.FontSize(12), style.Height(24)).OnClick(func() {
										v.openFeedbackSource(feedbackVal)
									})
								}
								if details != "" {
									disclosure := control(4).Key("toggle-details").Style(style.Height(24), style.Padding(0)).Label("查看消息详情")
									disclosure.Children(func() {
										n.Row().Style(style.Gap(4), style.Align(style.Baseline)).Children(func() {
											n.Text(func() string {
												if detailsSig.Get() {
													return "收起详情"
												}
												return "详细信息"
											}).Style(style.FontSize(12), style.FixedLineHeight(20))
											inlineSymbolRotated(
												disclosureDown,
												"详细信息",
												n.Font{Family: t.Font, Size: 12, Weight: 400},
												12,
												style.Palette.TextMuted,
												motionAnimation(160*time.Millisecond),
												func() float32 {
													if detailsSig.Get() {
														return 180
													}
													return 0
												},
											)
										})
									})
									disclosure.OnClick(func() {
										next := !detailsSig.Peek()
										message.details = next
										detailsSig.Set(next)
									})
								}
							})
						}
					})
				}
			})
		})
	})
}

func (v *View) feedbackStatusPager(t *n.Theme, count, index int) {
	if count < 2 {
		return
	}
	n.Textf("%d / %d", index+1, count).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
	for _, step := range []int{-1, 1} {
		label, text := "上一个状态", "‹"
		if step > 0 {
			label, text = "下一个状态", "›"
		}
		next := index + step
		ghost(text).Style(style.Width(28), style.Height(28), style.Padding(0), style.Justify(style.Center)).Label(label).Tooltip(label).Disabled(next < 0 || next >= count).OnClick(func() {
			v.feedbackSelection = next
			v.feedbackPinnedID = v.feedbackStatuses[next].id
			v.bumpFeedback()
		})
	}
}
func (v *View) requestBeingEdited() bool {
	for _, r := range v.Model.Details[v.Model.SessionID].Requests {
		if !r.State.AwaitingResolution() {
			continue
		}
		if v.composerHadFocus {
			return true
		}
		prefix := r.SessionID + "/" + r.ID + "/"
		for key, answer := range v.Model.Answers {
			if strings.HasPrefix(key, prefix) && answer != "" {
				return true
			}
		}
		for key, answer := range v.secretAnswers {
			if strings.HasPrefix(key, prefix) && answer != "" {
				return true
			}
		}
	}
	return false
}
