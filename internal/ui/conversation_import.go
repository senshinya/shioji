package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type conversationImportPhase uint8

const (
	conversationLoading conversationImportPhase = iota
	conversationReady
	conversationFailed
	conversationPreviewLoading
	conversationPreviewReady
	conversationImporting
	conversationPartial
	conversationFinished
	conversationClosing
)

type conversationImportUI struct {
	key, device, epoch, harness    string
	workspace                      domain.Workspace
	welcome                        bool
	phase                          conversationImportPhase
	query, filter, cursor, message string
	unindexedScan                  bool
	items                          []domain.ConversationCandidate
	arrived                        map[string]time.Time
	selected                       map[string]bool
	failures                       map[string]string
	previewSource                  string
	preview                        *domain.ConversationPreview
	previewScroll                  *n.ScrollState
	markdown                       markdown.Options
	listRequest, previewRequest    uint64
	seenCursors                    map[string]bool
	queue                          []domain.ConversationCandidate
	total, done, imported          int
	closed                         time.Time

	rev         *n.Signal[uint64]
	querySig    *n.Signal[string]
	filterSig   *n.Signal[string]
	closeCancel func()
}

func (u *conversationImportUI) revSignal() *n.Signal[uint64] {
	if u.rev == nil {
		u.rev = n.NewSignal(uint64(0))
	}
	return u.rev
}

func (u *conversationImportUI) bump() {
	if u.rev != nil {
		u.rev.Set(u.rev.Peek() + 1)
	}
}

func (u *conversationImportUI) querySignal() *n.Signal[string] {
	if u.querySig == nil {
		u.querySig = n.NewSignal(u.query)
	}
	return u.querySig
}

func (u *conversationImportUI) filterSignal() *n.Signal[string] {
	if u.filterSig == nil {
		if u.filter == "" {
			u.filter = "all"
		}
		u.filterSig = n.NewSignal(u.filter)
	}
	return u.filterSig
}

func (u *conversationImportUI) previewScrollState() *n.ScrollState {
	if u.previewScroll == nil {
		u.previewScroll = n.NewScrollState()
	}
	return u.previewScroll
}

var conversationImportIcon = svg("M10 2v10m-4-4 4 4 4-4M3 13v5h14v-5")
var conversationBackIcon = svg("m12 5-5 5 5 5")

func (v *View) bumpImport(u *conversationImportUI) {
	if u != nil {
		u.bump()
	}
	sig := v.signals()
	v.bump(sig.importRev, sig.overlayRev)
	if u != nil && u.welcome {
		v.bump(sig.welcomeRev)
	}
}

func (v *View) importHarnesses(key string) []domain.HarnessInfo {
	state := v.deviceState(key)
	if state == nil || state.WorkerMinor < 32 {
		return nil
	}
	var out []domain.HarnessInfo
	for _, h := range state.Readiness.Harnesses {
		if h.Capabilities.ConversationImport {
			out = append(out, h)
		}
	}
	return out
}
func (v *View) canImportConversations(key string) bool {
	return v.Controller != nil && v.deviceState(key).Connected && len(v.importHarnesses(key)) > 0
}
func (v *View) openConversationImport(key string, w domain.Workspace, welcome bool) {
	if v.conversationImport != nil && v.conversationImport.phase == conversationImporting {
		return
	}
	state := v.deviceState(key)
	u := &conversationImportUI{
		key:           key,
		device:        v.Model.ConnectionDeviceID(key),
		epoch:         state.ConnectionEpoch,
		workspace:     w,
		welcome:       welcome,
		phase:         conversationReady,
		filter:        "all",
		selected:      map[string]bool{},
		failures:      map[string]string{},
		seenCursors:   map[string]bool{},
		arrived:       map[string]time.Time{},
		previewScroll: n.NewScrollState(),
	}
	for _, h := range v.importHarnesses(key) {
		if u.harness == "" || h.ID == v.Model.HarnessID() {
			u.harness = h.ID
		}
	}
	v.conversationImport = u
	if u.harness == "" {
		u.phase = conversationFailed
		u.message = "当前 Agent 不支持导入历史"
		v.bumpImport(u)
		return
	}
	v.readConversations(u, false)
	v.bumpImport(u)
}
func (v *View) conversationImportCurrent(u *conversationImportUI) bool {
	if v.conversationImport != u || u.phase == conversationClosing || !v.deviceState(u.key).Connected || v.Model.ConnectionDeviceID(u.key) != u.device || v.deviceState(u.key).ConnectionEpoch != u.epoch {
		return false
	}
	for _, w := range v.deviceState(u.key).Snapshot.Workspaces {
		if w.ID == u.workspace.ID {
			return !w.Archived && w.Revision == u.workspace.Revision
		}
	}
	return false
}
func (u *conversationImportUI) queryFor(c domain.ConversationCandidate) protocol.ConversationQuery {
	return protocol.ConversationQuery{WorkspaceID: u.workspace.ID, Revision: u.workspace.Revision, HarnessID: u.harness, SourceRef: c.SourceRef, Directory: c.Directory}
}
func (v *View) readConversations(u *conversationImportUI, more bool) {
	if !v.conversationImportCurrent(u) || u.phase == conversationImporting || u.harness == "" {
		return
	}
	if !more {
		u.items = nil
		u.cursor = ""
		u.unindexedScan = false
		u.seenCursors = map[string]bool{}
	}
	u.phase = conversationLoading
	u.message = ""
	u.listRequest++
	request := u.listRequest
	q := u.queryFor(domain.ConversationCandidate{})
	q.Cursor = u.cursor
	if !v.do(app.Job{ConnectionID: u.key, Method: "conversation.list", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if !v.conversationImportCurrent(u) || request != u.listRequest {
			return
		}
		defer v.bumpImport(u)
		if err != nil {
			u.phase = conversationFailed
			u.message = err.Error()
			return
		}
		var page domain.ConversationCatalog
		if json.Unmarshal(b, &page) != nil || len(page.Items) > 50 || len(page.Cursor) > 4096 {
			u.phase = conversationFailed
			u.message = "历史目录无效"
			return
		}
		for _, item := range page.Items {
			if item.HarnessID != u.harness || !slices.Contains(u.workspace.Folders, item.Directory) || item.SourceRef == "" {
				u.phase = conversationFailed
				u.message = "历史来源不属于此工作区"
				return
			}
			index := slices.IndexFunc(u.items, func(c domain.ConversationCandidate) bool { return c.SourceRef == item.SourceRef })
			if index < 0 {
				u.items = append(u.items, item)
				if _, seen := u.arrived[item.SourceRef]; !seen {
					u.arrived[item.SourceRef] = v.frameTime
				}
			} else {
				u.items[index] = item
			}
			if item.ImportedSessionID != "" {
				delete(u.selected, item.SourceRef)
			}
		}
		u.phase = conversationReady
		u.cursor = page.Cursor
		u.unindexedScan = page.UnindexedScan
		if page.Cursor != "" {
			if u.seenCursors[page.Cursor] {
				u.phase = conversationFailed
				u.message = "历史分页未前进"
				u.cursor = ""
				return
			}
			u.seenCursors[page.Cursor] = true
		}
		if len(u.items) >= 1000 {
			u.items = u.items[:1000]
			u.cursor = ""
			u.message = "仅展示最近的 1000 个会话"
		}
	}}) {
		u.phase = conversationFailed
		u.message = "设备操作繁忙，请重试"
	}
	v.bumpImport(u)
}
func (v *View) previewConversation(u *conversationImportUI, candidate domain.ConversationCandidate) {
	if !v.conversationImportCurrent(u) || u.phase == conversationImporting {
		return
	}
	u.previewSource = candidate.SourceRef
	u.preview = nil
	u.previewScroll = n.NewScrollState()
	u.previewRequest++
	request := u.previewRequest
	u.phase = conversationPreviewLoading
	u.message = ""
	if !v.do(app.Job{ConnectionID: u.key, Method: "conversation.preview", Input: u.queryFor(candidate), Apply: func(_ *app.Model, b json.RawMessage, err error) {
		if !v.conversationImportCurrent(u) || request != u.previewRequest || u.previewSource != candidate.SourceRef {
			return
		}
		defer v.bumpImport(u)
		u.phase = conversationPreviewReady
		if err != nil {
			u.message = err.Error()
			return
		}
		var p domain.ConversationPreview
		if json.Unmarshal(b, &p) != nil || p.Candidate.SourceRef != candidate.SourceRef || p.Candidate.HarnessID != u.harness || p.Candidate.Directory != candidate.Directory || len(p.Items) > 200 {
			u.message = "会话预览无效"
			return
		}
		u.preview = &p
	}}) {
		u.phase = conversationPreviewReady
		u.message = "设备操作繁忙，请重试"
	}
	v.bumpImport(u)
}
func (v *View) importConfiguration(u *conversationImportUI) domain.RunConfig {
	ready, _ := v.deviceState(u.key).Readiness.ForHarness(u.harness)
	var cfg domain.RunConfig
	for _, m := range ready.Models {
		if cfg.Model == "" || m.Default {
			cfg.Model = m.ID
			cfg.Effort = m.DefaultEffort
		}
	}
	if slices.Contains(ready.Permissions, "default") {
		cfg.Permission = "default"
	} else if len(ready.Permissions) > 0 {
		cfg.Permission = ready.Permissions[0]
	}
	return cfg
}
func (v *View) beginConversationImport(u *conversationImportUI) {
	if !v.conversationImportCurrent(u) || u.phase == conversationImporting {
		return
	}
	u.queue = nil
	for _, c := range u.items {
		if u.selected[c.SourceRef] && c.ImportedSessionID == "" {
			u.queue = append(u.queue, c)
		}
	}
	if len(u.queue) == 0 {
		return
	}
	u.total = len(u.queue)
	u.done = 0
	// A pending catalog page is unrelated to this immutable selection. Its
	// eventual reply must not unlock or replace the running batch's state.
	u.listRequest++
	u.failures = map[string]string{}
	u.phase = conversationImporting
	u.message = ""
	v.importNextConversation(u)
	v.bumpImport(u)
}
func (v *View) importNextConversation(u *conversationImportUI) {
	if !v.conversationImportCurrent(u) {
		return
	}
	if len(u.queue) == 0 {
		if len(u.failures) > 0 {
			u.phase = conversationPartial
			u.message = fmt.Sprintf("已导入 %d 个，%d 个未能完成", u.imported, len(u.failures))
		} else {
			u.phase = conversationFinished
			u.message = fmt.Sprintf("已导入 %d 个会话", u.imported)
			if u.welcome {
				v.closeConversationImport(u, true)
				return
			}
		}
		v.bumpImport(u)
		return
	}
	candidate := u.queue[0]
	u.queue = u.queue[1:]
	input := protocol.ConversationImportInput{ConversationQuery: u.queryFor(candidate), Config: v.importConfiguration(u)}
	if !v.do(app.Job{ConnectionID: u.key, Method: "conversation.import", Input: input, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if !v.conversationImportCurrent(u) {
			return
		}
		var s domain.Session
		if err == nil && (json.Unmarshal(b, &s) != nil || s.ID == "" || s.WorkspaceID != u.workspace.ID || s.HarnessID != u.harness) {
			err = fmt.Errorf("导入结果无效")
		}
		u.done++
		if err != nil {
			u.failures[candidate.SourceRef] = err.Error()
		} else {
			u.imported++
			delete(u.selected, candidate.SourceRef)
			for i := range u.items {
				if u.items[i].SourceRef == candidate.SourceRef {
					u.items[i].ImportedSessionID = s.ID
				}
			}
			// The reply is authoritative, but never advances a journal cursor. The
			// ordinary event stream and detail loader still own hydration.
			state := v.deviceState(u.key)
			index := slices.IndexFunc(state.Snapshot.Sessions, func(old domain.Session) bool { return old.ID == s.ID })
			if index < 0 {
				state.Snapshot.Sessions = append(state.Snapshot.Sessions, s)
			} else if state.Snapshot.Sessions[index].Revision <= s.Revision {
				state.Snapshot.Sessions[index] = s
			}
			m.RefreshDevices()
			v.bump(v.signals().sidebarRev)
		}
		v.importNextConversation(u)
	}}) {
		u.failures[candidate.SourceRef] = "设备操作繁忙，请重试"
		u.done++
		v.importNextConversation(u)
	}
	v.bumpImport(u)
}
func (v *View) closeConversationImport(u *conversationImportUI, finish bool) {
	if v.conversationImport != u || u.phase == conversationImporting {
		return
	}
	u.listRequest++
	u.previewRequest++
	if u.closeCancel != nil {
		u.closeCancel()
		u.closeCancel = nil
	}
	if u.welcome {
		v.conversationImport = nil
		if finish {
			v.finishWelcome()
		} else {
			v.welcomeStep(welcomeWorkspace, -1)
		}
		v.bumpImport(u)
		return
	}
	c := n.Current()
	if c != nil && c.Preferences().ReduceMotion {
		v.conversationImport = nil
		v.bumpImport(u)
		return
	}
	u.phase = conversationClosing
	u.closed = v.frameTime
	if c != nil {
		u.closeCancel = c.After(180*time.Millisecond, func() {
			u.closeCancel = nil
			if v.conversationImport == u {
				v.conversationImport = nil
				v.bumpImport(u)
			}
		})
	} else {
		v.conversationImport = nil
	}
	v.bumpImport(u)
}
func (u *conversationImportUI) shown() []domain.ConversationCandidate {
	var out []domain.ConversationCandidate
	for _, c := range u.items {
		if (u.filter == "all" || u.filter == "imported" && c.ImportedSessionID != "" || u.filter == "available" && c.ImportedSessionID == "") && strings.Contains(strings.ToLower(c.Title), strings.ToLower(strings.TrimSpace(u.query))) {
			out = append(out, c)
		}
	}
	return out
}

func (v *View) conversationImportDialog(t *n.Theme) {
	sig := v.signals()
	n.DynamicOn(func() *conversationImportUI {
		_ = sig.importRev.Get()
		_ = sig.overlayRev.Get()
		u := v.conversationImport
		if u == nil || u.welcome {
			return nil
		}
		return u
	}, func(u *conversationImportUI) {
		if u == nil {
			return
		}
		c := n.Current()
		size := c.Size()
		openSig := n.NewSignal(true)
		visibleAnim := n.NewAnimated(float32(0), motionAnimation(180*time.Millisecond))

		updateVisible := func() {
			target := float32(1)
			if u.phase == conversationClosing {
				target = 0
			}
			if c.Preferences().ReduceMotion {
				visibleAnim.Jump(target)
			} else {
				visibleAnim.Set(target)
			}
		}
		updateVisible()

		n.Effect(func() {
			_ = u.revSignal().Get()
			_ = sig.importRev.Get()
			updateVisible()
		})
		n.Watch(openSig.Get, func(open, _ bool) {
			if !open {
				if u.phase == conversationImporting {
					openSig.Set(true)
					return
				}
				v.closeConversationImport(u, false)
			}
		})
		n.OnCleanup(func() {
			if u.closeCancel != nil {
				u.closeCancel()
				u.closeCancel = nil
			}
		})

		isClosing := func() bool {
			_ = u.revSignal().Get()
			return u.phase == conversationClosing
		}

		n.DialogBase(openSig, func(backdrop, panel n.Element) {
			backdrop.Style(
				style.Background(style.RGBA(0, 0, 0, dialogBackdropOpacity)),
				style.Opacity(visibleAnim.Get),
			)
			dialogSurface(panel, t).Style(
				style.Width(func() float32 { return min(624, size.Get().Width-48) }),
				style.Height(func() float32 { return min(690, size.Get().Height-72) }),
				style.Padding(configurationDialogInset),
				style.Overflow(style.Clip),
				style.Opacity(visibleAnim.Get),
				popupMotionStyle(),
			).Label("导入已有会话")
			panel.IgnoreInput(isClosing).AccessHidden(isClosing)
			panel.Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(8), style.Align(style.Baseline), style.Margin(0, 0, 20, 0)).Children(func() {
					n.Text("导入会话").Style(style.FontSize(18), style.FontWeight(400), style.FixedLineHeight(28), style.Grow(1))
					inlineIconText(monitor, v.welcomeDeviceName(u.key), n.Font{Family: t.Font, Size: 12}, 14, 8, style.Palette.TextMuted)
					iconButton(closeIcon, "关闭会话导入").Style(style.AlignSelf(style.Center), style.MarginEnd(-8)).Disabled(func() bool {
						_ = u.revSignal().Get()
						return u.phase == conversationImporting
					}).OnClick(func() {
						v.closeConversationImport(u, false)
					})
				})
				v.conversationImportBody(t, u)
			})
		})
	})
}

func (v *View) conversationImportValid(u *conversationImportUI) bool {
	valid := v.conversationImportCurrent(u) && v.deviceState(u.key).Connected
	if !valid && u.phase != conversationClosing {
		u.message = "设备或工作区已变化，请重新打开导入"
		u.phase = conversationFailed
		u.queue = nil
	}
	return valid
}

func (v *View) conversationImportBody(t *n.Theme, u *conversationImportUI) {
	sig := v.signals()
	valid := func() bool {
		_ = u.revSignal().Get()
		_ = sig.importRev.Get()
		_ = sig.devicesRev.Get()
		return v.conversationImportValid(u)
	}

	n.Column().Key("conversation-import-module").Style(style.Width(style.Fill), style.MinHeight(0), style.Grow(1)).Children(func() {
		n.Row().Key("scope").Style(style.Width(style.Fill), style.Height(28), style.Gap(8), style.Align(style.Baseline), style.Margin(0, 0, 16, 0)).Children(func() {
			inlineIconText(workspaceIcon, u.workspace.Name, n.Font{Family: t.Font, Size: 13}, 16, 8, style.Palette.Text).Style(style.Grow(1), style.MinWidth(0))
			n.DynamicOn(func() string {
				_ = u.revSignal().Get()
				_ = sig.devicesRev.Get()
				return fmt.Sprintf("%s:%d", u.harness, len(v.importHarnesses(u.key)))
			}, func(_ string) {
				harnesses := v.importHarnesses(u.key)
				label := u.harness
				for _, h := range harnesses {
					if h.ID == u.harness {
						label = h.Name
					}
				}
				if len(harnesses) > 1 {
					trigger := configurationAction(label).Style(style.MarginEnd(-8), style.TextColor(style.Palette.TextMuted)).Label("导入来源 Agent").Disabled(func() bool {
						return !valid() || u.phase == conversationImporting
					})
					v.choiceMenuDyn(t, "import-harness", trigger, func() []menuChoice {
						var choices []menuChoice
						for _, h := range v.importHarnesses(u.key) {
							h := h
							choices = append(choices, menuChoice{id: h.ID, name: h.Name, checked: h.ID == u.harness, choose: func() {
								u.harness = h.ID
								u.selected = map[string]bool{}
								u.previewSource = ""
								u.previewRequest++
								u.failures = map[string]string{}
								v.readConversations(u, false)
							}})
						}
						return choices
					})
				} else {
					n.Text(label).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				}
			})
		})
		configurationTabPanel(func() (string, int) {
			_ = u.revSignal().Get()
			_ = sig.importRev.Get()
			if u.previewSource != "" {
				return "preview:" + u.previewSource, 1
			}
			return "list", 0
		}, configurationPanelFill, func(page string) {
			if strings.HasPrefix(page, "preview:") {
				v.conversationPreviewView(t, u)
			} else {
				v.conversationImportList(t, u)
			}
		}, false).Key("import-pages")
		n.Row().Key("import-feedback").Style(style.Width(style.Fill), style.Height(28), style.Align(style.Baseline)).Children(func() {
			n.Show(func() bool {
				_ = u.revSignal().Get()
				_ = sig.importRev.Get()
				_ = valid()
				return u.message != ""
			}, func() {
				n.Text(func() string {
					_ = u.revSignal().Get()
					_ = sig.importRev.Get()
					return u.message
				}).Key("message").Style(
					style.FontSize(12),
					style.FixedLineHeight(20),
					style.TextColor(style.Palette.TextMuted),
					style.SingleLine(true),
					style.Grow(1),
				).TooltipTruncated().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			})
		})
		v.conversationImportFooter(t, u)
	})
}
func (v *View) conversationImportList(t *n.Theme, u *conversationImportUI) {
	sig := v.signals()
	querySig := u.querySignal()
	filterSig := u.filterSignal()
	n.Watch(func() [2]string {
		_ = u.revSignal().Get()
		return [2]string{u.query, u.filter}
	}, func(vals, _ [2]string) {
		if querySig.Peek() != vals[0] {
			querySig.Set(vals[0])
		}
		if filterSig.Peek() != vals[1] {
			filterSig.Set(vals[1])
		}
	})
	n.Watch(filterSig.Get, func(next, _ string) {
		if u.filter != next {
			u.filter = next
			v.bumpImport(u)
		}
	})

	isBusy := func() bool {
		_ = u.revSignal().Get()
		return u.phase == conversationImporting
	}
	isLoading := func() bool {
		_ = u.revSignal().Get()
		return u.phase == conversationLoading
	}
	isValid := func() bool {
		_ = u.revSignal().Get()
		_ = sig.importRev.Get()
		_ = sig.devicesRev.Get()
		return v.conversationImportValid(u)
	}

	n.Row().Style(style.Width(style.Fill), style.Height(28), style.Gap(8), style.Align(style.Center), style.Margin(0, 0, 16, 0)).Children(func() {
		search := textField(querySig).Placeholder("搜索会话")
		search.Key("import-search").Style(style.Height(28), style.MinWidth(0), style.Grow(1), style.FontSize(12), style.Background(style.Palette.Background)).Label("搜索导入会话").Disabled(isBusy).AutoFocus()
		search.OnChange(func() {
			u.query = querySig.Peek()
			v.bumpImport(u)
		})
		refresh := control(5).Key("import-refresh").Style(style.Width(28), style.Height(28), style.MarginEnd(-6)).Label("重新扫描会话").Disabled(func() bool {
			return isBusy() || !isValid() || isLoading()
		}).Children(func() {
			n.DynamicOn(isLoading, func(loading bool) {
				if loading {
					serviceSpinner("重新扫描", n.Font{Family: t.Font, Size: 12}, style.Palette.TextMuted)
				} else {
					n.Icon(refreshIcon).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize), style.TextColor(style.Palette.TextMuted))
				}
			})
		})
		refresh.OnClick(func() {
			v.readConversations(u, false)
		})
	})

	n.DynamicOn(isBusy, func(busy bool) {
		configurationTabs(filterSig, []configurationTabItem{
			{ID: "all", Label: "全部"},
			{ID: "available", Label: "可导入"},
			{ID: "imported", Label: "已导入"},
		}, configurationUnderline, busy).Key("import-filter-tabs")
	})

	configurationTabPanel(func() (string, int) {
		f := filterSig.Get()
		return f, max(0, slices.Index([]string{"all", "available", "imported"}, f))
	}, configurationPanelFill, func(_ string) {
		v.conversationImportFilteredList(t, u)
	}, false).Key("import-filter-panel")
}
func (v *View) conversationImportFilteredList(t *n.Theme, u *conversationImportUI) {
	sig := v.signals()
	computeSelectAll := func() (all bool, available int) {
		shown := u.shown()
		all = true
		for _, s := range shown {
			if s.ImportedSessionID == "" {
				available++
				all = all && u.selected[s.SourceRef]
			}
		}
		all = all && available > 0
		return all, available
	}

	initAll, _ := computeSelectAll()
	selectAllSig := n.NewSignal(initAll)
	n.Watch(func() bool {
		_ = u.revSignal().Get()
		_ = sig.importRev.Get()
		all, _ := computeSelectAll()
		return all
	}, func(all, _ bool) {
		if selectAllSig.Peek() != all {
			selectAllSig.Set(all)
		}
	})

	n.Row().Style(style.Width(style.Fill), style.Height(36), style.Gap(8), style.Align(style.Center)).Children(func() {
		selectAll := configurationCheckbox(selectAllSig, "选择当前显示", n.Font{Family: t.Font, Size: 12}).Disabled(func() bool {
			_ = u.revSignal().Get()
			_ = sig.importRev.Get()
			_ = sig.devicesRev.Get()
			_, available := computeSelectAll()
			return u.phase == conversationImporting || !v.conversationImportValid(u) || available == 0
		})
		selectAll.OnChange(func() {
			want := selectAllSig.Peek()
			for _, s := range u.shown() {
				if s.ImportedSessionID == "" {
					if want {
						u.selected[s.SourceRef] = true
					} else {
						delete(u.selected, s.SourceRef)
					}
				}
			}
			v.bumpImport(u)
		})
		n.Spacer().Style(style.Grow(1))
		n.Text(func() string {
			_ = u.revSignal().Get()
			if len(u.selected) > 0 {
				return fmt.Sprintf("已选 %d 个", len(u.selected))
			}
			return ""
		}).Key("selected-count").Style(
			style.FontSize(12),
			style.FixedLineHeight(20),
			style.TextColor(style.Palette.TextMuted),
		).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})

	hasItems := func() bool {
		_ = u.revSignal().Get()
		_ = sig.importRev.Get()
		return len(u.shown()) > 0
	}

	n.DynamicOn(hasItems, func(nonEmpty bool) {
		if !nonEmpty {
			n.Column().Key("empty").Style(
				style.Width(style.Fill),
				style.Grow(1),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Gap(12),
				fadeStyle(160*time.Millisecond),
			).Children(func() {
				n.DynamicOn(func() bool {
					_ = u.revSignal().Get()
					return u.phase == conversationLoading
				}, func(loading bool) {
					if loading {
						serviceSpinner("正在查找会话", n.Font{Family: t.Font, Size: 13}, style.Palette.TextMuted)
					} else {
						n.Icon(searchIcon).Style(style.Width(20), style.Height(20), style.TextColor(style.Palette.TextMuted))
					}
				})
				n.Text(func() string {
					_ = u.revSignal().Get()
					if u.query != "" {
						return "没有匹配的会话"
					}
					if u.phase == conversationLoading {
						return "正在查找会话"
					}
					if u.phase == conversationFailed {
						return "暂时无法读取会话"
					}
					if u.cursor != "" {
						return "暂未找到已有会话"
					}
					return "没有找到已有会话"
				}).Key("empty-caption").Style(
					style.FontSize(13),
					style.FixedLineHeight(20),
					style.TextColor(style.Palette.TextMuted),
				).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			})
			return
		}
		n.List(func() []domain.ConversationCandidate {
			_ = u.revSignal().Get()
			_ = sig.importRev.Get()
			return u.shown()
		}, func(it domain.ConversationCandidate) string {
			return it.SourceRef
		}, func(it domain.ConversationCandidate, _ n.ListRow) {
			v.conversationImportRow(t, u, it)
		}).Key("source-list:"+u.filter).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label("可导入的会话列表")
	})

	n.Show(func() bool {
		_ = u.revSignal().Get()
		return u.cursor != ""
	}, func() {
		n.DynamicOn(func() bool {
			_ = u.revSignal().Get()
			return u.unindexedScan
		}, func(unindexed bool) {
			label := "继续扫描"
			if unindexed {
				label = "扫描未索引历史"
			}
			configurationAction(label).Label(label).Style(style.AlignSelf(style.Center)).Disabled(func() bool {
				_ = u.revSignal().Get()
				_ = sig.devicesRev.Get()
				return u.phase == conversationImporting || u.phase == conversationLoading || !v.conversationImportValid(u) || len(u.items) >= 1000
			}).OnClick(func() {
				v.readConversations(u, true)
			})
		})
	})
}
func (v *View) conversationImportRow(t *n.Theme, u *conversationImportUI, initial domain.ConversationCandidate) {
	sig := v.signals()
	sourceRef := initial.SourceRef

	currentItem := func() domain.ConversationCandidate {
		for _, item := range u.items {
			if item.SourceRef == sourceRef {
				return item
			}
		}
		return initial
	}
	rowDisabled := func() bool {
		_ = u.revSignal().Get()
		_ = sig.devicesRev.Get()
		return u.phase == conversationImporting || !v.conversationImportValid(u)
	}

	checkedSig := n.NewSignal(u.selected[sourceRef] || initial.ImportedSessionID != "")
	n.Watch(func() bool {
		_ = u.revSignal().Get()
		cur := currentItem()
		return u.selected[sourceRef] || cur.ImportedSessionID != ""
	}, func(want, _ bool) {
		if checkedSig.Peek() != want {
			checkedSig.Set(want)
		}
	})

	n.Row().Key(sourceRef).Style(
		style.Width(style.Fill),
		style.Height(60),
		style.Padding(8, 0, 8, 0),
		style.Gap(12),
		style.BorderColor(style.Palette.Border),
		style.Align(style.Start),
		style.BorderWidth(0, 0, .5, 0),
		fadeStyle(180*time.Millisecond),
	).Children(func() {
		cb := configurationCheckbox(checkedSig, "", n.Font{Family: t.Font, Size: 13}, initial.Title).Label("选择会话：" + initial.Title).Disabled(func() bool {
			return rowDisabled() || currentItem().ImportedSessionID != ""
		})
		cb.OnChange(func() {
			if checkedSig.Peek() {
				u.selected[sourceRef] = true
			} else {
				delete(u.selected, sourceRef)
			}
			v.bumpImport(u)
		})
		trigger := control(4).Key("preview:"+sourceRef).Style(style.Grow(1), style.MinWidth(0), style.Height(44), style.Margin(0, -8, 0, -8), style.Padding(0, 8), style.Align(style.Start)).Label("预览会话：" + initial.Title).Disabled(rowDisabled).Children(func() {
			n.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				n.Text(initial.Title).Style(style.Width(style.Fill), style.SingleLine(true), style.FontSize(13), style.FixedLineHeight(20)).TooltipTruncated()
				date := "时间未知"
				if !initial.UpdatedAt.IsZero() {
					date = initial.UpdatedAt.Local().Format("1 月 2 日 15:04")
				}
				n.Text(date).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
			})
		})
		trigger.OnClick(func() {
			v.previewConversation(u, currentItem())
		})

		type rowStatus struct {
			text     string
			imported bool
			failure  string
		}
		n.DynamicOn(func() rowStatus {
			_ = u.revSignal().Get()
			cur := currentItem()
			if cur.ImportedSessionID != "" {
				return rowStatus{text: "已导入", imported: true}
			}
			if cur.Active {
				return rowStatus{text: "外部运行中"}
			}
			if fail := u.failures[sourceRef]; fail != "" {
				return rowStatus{text: "导入失败", failure: fail}
			}
			return rowStatus{}
		}, func(st rowStatus) {
			if st.text == "" {
				return
			}
			n.Row().Key("source-status").Style(style.Gap(5), style.Align(style.Baseline), fadeStyle(160*time.Millisecond)).Children(func() {
				if st.imported {
					inlineSymbol(check, st.text, n.Font{Family: t.Font, Size: 11}, statusIconSize, style.Palette.TextMuted)
				}
				n.Text(st.text).Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Tooltip(st.failure).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			})
		})
		iconButton(disclosureRight, "查看会话："+initial.Title).Style(style.Margin(-4, 0, 0, 0), style.TextColor(style.Palette.TextMuted)).Disabled(rowDisabled).OnClick(func() {
			v.previewConversation(u, currentItem())
		})
	})
}
func (v *View) conversationPreviewView(t *n.Theme, u *conversationImportUI) {
	var candidate domain.ConversationCandidate
	for _, s := range u.items {
		if s.SourceRef == u.previewSource {
			candidate = s
		}
	}
	n.Row().Style(style.Width(style.Fill), style.MinHeight(28), style.Gap(6), style.Align(style.Baseline), style.Margin(0, 0, 16, 0)).Children(func() {
		iconButton(conversationBackIcon, "返回列表").Style(style.AlignSelf(style.Center), style.MarginStart(-7)).OnClick(func() {
			u.previewSource = ""
			u.previewRequest++
			u.preview = nil
			u.phase = conversationReady
			u.message = ""
			v.bumpImport(u)
		})
		n.Text(candidate.Title).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontSize(14), style.FixedLineHeight(20))
	})

	type previewState struct {
		loaded  bool
		loading bool
		count   int
	}
	n.DynamicOn(func() previewState {
		_ = u.revSignal().Get()
		count := 0
		if u.preview != nil {
			count = len(u.preview.Items)
		}
		return previewState{
			loaded:  u.preview != nil,
			loading: u.phase == conversationPreviewLoading,
			count:   count,
		}
	}, func(ps previewState) {
		if !ps.loaded {
			n.Column().Key("preview-placeholder").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				if ps.loading {
					n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
						serviceSpinner("正在读取历史", n.Font{Family: t.Font, Size: 13}, style.Palette.TextMuted)
						n.Text("正在读取历史").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
					})
				}
			})
			n.Spacer().Style(style.Height(32))
			return
		}
		preview := u.preview
		u.markdown.Theme = &markdown.Theme{Font: t.Font, FontSize: 13, LineHeight: 22.0 / 13, BlockSpacing: 8.0 / 13, Link: style.Palette.Text, LinkWeight: 500, LinkUnderline: true}
		u.markdown.WrapCode = true
		n.ScrollView().Key("preview-scroll").TrackScroll(u.previewScrollState()).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label("会话历史预览").Children(func() {
			n.Column().Style(style.Width(style.Fill), style.Gap(20), style.Padding(4, 0, 4, 0)).Children(func() {
				for _, item := range preview.Items {
					if domain.HookNotice(item) {
						continue
					}
					item := item
					n.Column().Key(item.ID).Style(style.Width(style.Fill)).Children(func() {
						if item.Kind == "user" {
							n.Column().Style(style.MaxWidth(480), style.AlignSelf(style.End), style.Padding(10, 14), style.Radius(14), style.Background(style.Palette.Surface)).Children(func() {
								n.Text(item.Text).Style(style.FontSize(13), style.FixedLineHeight(22)).Selectable()
							})
						} else if item.Kind == "assistant" {
							markdown.View(item.Text, &u.markdown).Style(style.Width(style.Fill), style.FontSize(13))
						} else {
							n.Text(strings.TrimSpace(item.Name+"\n"+item.Text)).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
						}
					})
				}
			})
		})
		caption := "可接续"
		reason := preview.Reason
		if preview.ResumeRef == "" {
			caption = "仅查看"
		}
		if preview.Truncated && v.deviceState(u.key).WorkerMinor >= 42 {
			caption = "导入时完整读取"
			reason = "当前预览仅显示部分历史；导入时完整读取，并核对来源是否可接续。"
		}
		n.Row().Style(style.Width(style.Fill), style.Height(32), style.BorderColor(style.Palette.Border), style.Align(style.Baseline), style.BorderWidth(.5, 0, 0, 0)).Children(func() {
			n.Text(caption).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Tooltip(reason)
			n.Spacer().Style(style.Grow(1))
			if preview.Truncated {
				n.Text("部分历史").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
		})
	})
}
func (v *View) conversationImportFooter(t *n.Theme, u *conversationImportUI) {
	sig := v.signals()
	n.Row().Key("import-footer").Style(style.Width(style.Fill), style.Height(52), style.Gap(12), style.Align(style.Center), style.Padding(20, 0, 0, 0)).Children(func() {
		n.DynamicOn(func() uint64 {
			return u.revSignal().Get() + sig.importRev.Get() + sig.devicesRev.Get()
		}, func(_ uint64) {
			valid := v.conversationImportValid(u)
			busy := u.phase == conversationImporting
			if u.previewSource != "" {
				configurationAction("返回列表").Style(style.MarginStart(-8)).OnClick(func() {
					u.previewSource = ""
					u.previewRequest++
					u.preview = nil
					u.phase = conversationReady
					u.message = ""
					v.bumpImport(u)
				})
				n.Spacer().Style(style.Grow(1))
				var candidate domain.ConversationCandidate
				for _, s := range u.items {
					if s.SourceRef == u.previewSource {
						candidate = s
					}
				}
				if candidate.ImportedSessionID != "" {
					importedID := candidate.ImportedSessionID
					n.PrimaryButton("打开已导入会话").Style(style.Height(32), style.Padding(0, 14, 0, 14), style.Radius(6), style.FontSize(13)).Disabled(!valid).OnClick(func() {
						v.closeConversationImport(u, true)
						v.navigateSession(importedID, u.workspace.ID)
					})
				} else {
					label := "选择此会话"
					if u.selected[u.previewSource] {
						label = "取消选择"
					}
					n.PrimaryButton(label).Style(style.Height(32), style.Padding(0, 14, 0, 14), style.Radius(6), style.FontSize(13)).Disabled(u.preview == nil || !valid).OnClick(func() {
						if u.selected[u.previewSource] {
							delete(u.selected, u.previewSource)
						} else {
							u.selected[u.previewSource] = true
						}
						u.previewSource = ""
						u.previewRequest++
						u.preview = nil
						u.phase = conversationReady
						u.message = ""
						v.bumpImport(u)
					})
				}
				return
			}
			back := "取消"
			if u.welcome {
				back = "返回"
			}
			configurationAction(back).Label("取消导入").Style(style.MarginStart(-8)).Disabled(busy).OnClick(func() {
				v.closeConversationImport(u, false)
			})
			n.Spacer().Style(style.Grow(1))
			if u.welcome {
				configurationAction("跳过").Label("跳过导入").Style(style.TextColor(style.Palette.TextMuted)).Disabled(busy).OnClick(func() {
					v.closeConversationImport(u, true)
				})
			}
			label := "导入"
			if u.welcome {
				label = "导入并开始"
			}
			if len(u.selected) > 0 {
				label = fmt.Sprintf("导入 %d 个", len(u.selected))
				if u.welcome {
					label += "并开始"
				}
			}
			if u.phase == conversationPartial {
				label = fmt.Sprintf("重试 %d 个会话", len(u.selected))
			}
			if u.phase == conversationFinished {
				label = "完成"
			}
			if busy {
				label = fmt.Sprintf("正在导入 %d/%d", u.done, u.total)
			}
			button := n.PrimaryButton("").Style(
				style.Height(32),
				style.Padding(0, 14, 0, 14),
				style.Radius(6),
				n.Animate(&n.Transition{Position: true, Size: true, Animation: motionAnimation(160 * time.Millisecond)}),
			).Label("导入所选会话").Disabled(busy || !valid || len(u.selected) == 0 && u.phase != conversationFinished).Children(func() {
				n.Row().Style(style.Gap(7), style.Align(style.Baseline)).Children(func() {
					if busy {
						serviceSpinner(label, n.Font{Family: t.Font, Size: 13}, style.Palette.AccentText).Style(fadeStyle(160 * time.Millisecond))
					}
					n.Text(label).Key("import-caption").Style(style.FontSize(13), style.FixedLineHeight(20), style.SingleLine(true)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				})
			})
			button.OnClick(func() {
				if u.phase == conversationFinished {
					v.closeConversationImport(u, true)
				} else {
					v.beginConversationImport(u)
				}
			})
		})
	})
}
