//go:build ios || android

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func mobileDelegatedStateColor(p colors, state string) s.Color {
	switch state {
	case domain.DelegatedStateRunning, domain.DelegatedStateStarting, domain.DelegatedStateCompleted, "interim", "progress":
		return p.active
	case domain.DelegatedStateApproval, domain.DelegatedStateWaiting, "blocked":
		return p.warning
	case domain.DelegatedStateFailed, domain.DelegatedStateCircuitBroken:
		return p.danger
	default:
		return p.secondary
	}
}

func (a *mobileApp) mobileResolveDelegatedChild(sid string, ev domain.DelegationReportEntry) (domain.DelegatedChild, bool) {
	for _, ch := range a.model.DelegatedChildren(sid) {
		if ch.SessionID == ev.ChildSessionID && (ev.DeviceID == "" || ch.DeviceID == ev.DeviceID) {
			return ch, true
		}
	}
	return domain.DelegatedChild{}, false
}

// mobileDelegationReportRow renders a coalesced delegation report (either merged
// with its auto-continue marker or standalone for an interim milestone) as one
// compact collapsible disclosure row, never flattening raw multi-line summaries
// into the main mobile transcript.
func (a *mobileApp) mobileDelegationReportRow(parent *mygo.Window, sid string, item domain.Item, wakesParent bool, list *mobileTranscriptList, rowIndex int) {
	rep := item.DelegationReport
	if rep == nil || len(rep.Events) == 0 {
		if wakesParent {
			workContinuation(item.Name)
		}
		return
	}
	key := "delegation-report:" + sid + "/" + item.ID
	collapsed := true
	if v, ok := a.model.Collapsed[key]; ok {
		collapsed = v
	}
	expandedSig := ui.NewSignal(!collapsed)
	summary := conversationui.FormatDelegationReportSummary(rep, wakesParent, item.Name)
	fullText := summary.FullText()
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	issueInk := mobilePalette.secondary
	switch summary.IssueTone {
	case "danger":
		issueInk = mobilePalette.danger
	case "warning":
		issueInk = mobilePalette.warning
	}

	ui.Column().Key("delegation-report:"+item.ID).Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
		var toggle ui.Element
		toggle = transcriptDisclosure(mobileButton(fullText, func() {
			nextExpanded := !expandedSig.Peek()
			if list != nil && !list.FollowingEnd() && toggle.Valid() {
				list.KeepRowWithinContent(rowIndex, toggle.Bounds().Y-mobileTranscriptListBounds(list).Y)
			}
			a.model.Collapsed[key] = !nextExpanded
			expandedSig.Set(nextExpanded)
		})).Style(s.MinHeight(lineHeight), s.Align(s.Baseline), s.Gap(mobileToolSummaryGap)).Expanded(expandedSig.Get)
		inkFn := func() s.Color {
			if expandedSig.Get() {
				return mobilePalette.ink
			}
			return mobilePalette.secondary
		}
		toggle.Children(func() {
			ui.Dynamic(func() {
				ink := inkFn()
				transcriptSymbol(toolAgentsSymbol, fullText, font, mobileToolIconSlot, ink)
				if summary.Issue == "" {
					oneLine(summary.Prefix, mobileToolTextSize, ink).Style(s.Font(font.Family), s.FixedLineHeight(lineHeight), s.Shrink(1)).PassThrough(true)
				} else {
					ui.RichText(func() {
						ui.Text(summary.Prefix).Style(s.TextColor(ink))
						ui.Text(summary.Issue).Style(s.TextColor(issueInk))
						ui.Text(summary.Suffix).Style(s.TextColor(ink))
					}).Style(s.Font(font.Family), s.FontSize(font.Size), s.FixedLineHeight(lineHeight), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0)).PassThrough(true)
				}
			})
			angle := ui.AnimateTo(func() float32 {
				if expandedSig.Get() {
					return 0
				}
				return -90
			}, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
			ui.Dynamic(func() { paintMobileToolChevron(fullText, font, angle.Get(), nil) })
		})

		bodyFrame := ui.Column().Key("body").Style(s.Width(s.Fill), s.Overflow(s.Clip))
		conversationui.AnimatedContentHeight(bodyFrame, expandedSig.Get, !collapsed, mobilePanelDuration, func() {
			rowFont := mobileStatusFont(captionTextSize)
			rowFont.Weight = 500
			rowLineHeight := mobileStatusLineHeight(rowFont)
			ui.Column().Key("rail").Style(s.Width(s.Fill), s.Padding(4, 0, 2, transcriptGlyphSlot+mobileToolSummaryGap), s.Gap(2)).Draw(func(painter *ui.Painter, r ui.Rect) {
				if r.H > 6 {
					painter.Fill(ui.Rect{X: r.X + transcriptGlyphSlot/2 - 0.5, Y: r.Y + 4, W: 1, H: r.H - 6}, mobilePalette.line, 0)
				}
			}).Children(func() {
				for i, ev := range rep.Events {
					ev := ev
					stateColor := mobileDelegatedStateColor(mobilePalette, ev.State)
					mobileButton("查看受管子会话："+ev.Title, func() {
						if ch, ok := a.mobileResolveDelegatedChild(sid, ev); ok {
							a.openDelegatedChildDetail(parent, ch)
						} else {
							a.openActivity(parent, sid)
						}
					}).Key(i).Style(s.Width(s.Fill), s.MinHeight(36), s.Padding(8, mobileToolSummaryGap), s.Radius(7), s.Align(s.Baseline), s.Gap(mobileToolSummaryGap)).Children(func() {
						m := inlineGlyphReference(ev.Title, rowFont)
						conversationui.IndicatorDot(
							rowFont,
							conversationui.IndicatorMetrics{Ascent: m.ascent, Descent: m.descent, LineHeight: rowLineHeight},
							6,
							6,
							m.center,
							stateColor,
							false,
							time.Time{},
							nil,
							nil,
						).PassThrough(true)
						oneLine(ev.Title, captionTextSize, mobilePalette.ink).Style(s.FontWeight(500), s.FixedLineHeight(rowLineHeight), s.Grow(1), s.MinWidth(0)).PassThrough(true)
						oneLine(mobileDelegatedStateText(ev.State), mobileToolTextSize, stateColor).Style(s.FixedLineHeight(rowLineHeight), s.NoShrink(true)).PassThrough(true)
						transcriptSymbol(rightSymbol, ev.Title, rowFont, 11, mobilePalette.secondary)
					})
				}
			})
		})
	})
}

func mobileDelegatedStateText(state string) string {
	switch state {
	case domain.DelegatedStateStarting:
		return "启动中"
	case domain.DelegatedStateRunning:
		return "运行中"
	case "interim", "progress":
		return "进行中"
	case domain.DelegatedStateWaiting:
		return "等待中"
	case "blocked":
		return "已阻塞"
	case domain.DelegatedStateApproval:
		return "待审批"
	case domain.DelegatedStateCompleted:
		return "已完成"
	case domain.DelegatedStateFailed:
		return "失败"
	case domain.DelegatedStateStopped:
		return "已停止"
	case domain.DelegatedStateCircuitBroken:
		return "已熔断"
	default:
		return "未知"
	}
}

func (a *mobileApp) mobileDelegatedHarnessLabel(ch domain.DelegatedChild) string {
	id := strings.TrimSpace(ch.ProfileID)
	if id == "" {
		id = strings.TrimSpace(ch.HarnessID)
	}
	if id != "" {
		for _, info := range a.model.Readiness.Harnesses {
			if info.ID == id && strings.TrimSpace(info.Name) != "" {
				return strings.TrimSpace(info.Name)
			}
		}
	}
	if strings.TrimSpace(ch.Model) != "" {
		return strings.TrimSpace(ch.Model)
	}
	return strings.TrimSpace(ch.HarnessID)
}

type mobileOrchExitingChild struct {
	child   domain.DelegatedChild
	started time.Time
	height  float32
}

type mobileOrchListMotion struct {
	session    string
	prev       []domain.DelegatedChild
	heights    map[string]float32
	exiting    map[string]*mobileOrchExitingChild
	headerExit time.Time
	clearing   bool
	revSig     *ui.Signal[uint64]
}

var mobileOrchMotions = map[string]*mobileOrchListMotion{}

func mobileOrchMotionFor(sid string) *mobileOrchListMotion {
	m := mobileOrchMotions[sid]
	if m == nil {
		m = &mobileOrchListMotion{revSig: ui.NewSignal(uint64(0))}
		mobileOrchMotions[sid] = m
	}
	return m
}

func (m *mobileOrchListMotion) bump() {
	if m != nil && m.revSig != nil {
		m.revSig.Set(m.revSig.Peek() + 1)
	}
}

const mobileOrchExitDuration = 180 * time.Millisecond

func (a *mobileApp) delegatedChildRows(parent *mygo.Window, sid string) bool {
	c := ui.Current()
	motion := mobileOrchMotionFor(sid)
	motion.revSig.Get()
	children := a.model.DelegatedChildren(sid)
	host := ui.Column().Key("orch-section-host:" + sid).Style(s.Width(s.Fill))
	now := c.Now()
	reduced := c.Preferences().ReduceMotion

	if motion.session != sid || motion.heights == nil {
		motion.session = sid
		motion.heights = make(map[string]float32, len(children))
		motion.exiting = make(map[string]*mobileOrchExitingChild)
		motion.headerExit = time.Time{}
		motion.clearing = false
	} else {
		present := make(map[string]bool, len(children))
		for _, ch := range children {
			present[ch.ID] = true
			delete(motion.exiting, ch.ID)
		}
		if !reduced {
			for _, prev := range motion.prev {
				if !present[prev.ID] {
					if _, already := motion.exiting[prev.ID]; !already {
						h := motion.heights[prev.ID]
						if h <= 0 {
							h = 60
						}
						motion.exiting[prev.ID] = &mobileOrchExitingChild{child: prev, started: now, height: h}
					}
				}
			}
			if len(motion.prev) > 0 && len(children) == 0 && motion.headerExit.IsZero() {
				motion.headerExit = now
			}
		} else {
			clear(motion.exiting)
			motion.headerExit = time.Time{}
		}
		if len(children) > 0 {
			motion.headerExit = time.Time{}
		}
	}

	for id, ex := range motion.exiting {
		if reduced || now.Sub(ex.started) >= mobileOrchExitDuration {
			delete(motion.exiting, id)
			delete(motion.heights, id)
		}
	}
	if !motion.headerExit.IsZero() && (reduced || now.Sub(motion.headerExit) >= mobileOrchExitDuration) {
		motion.headerExit = time.Time{}
	}

	if len(children) == 0 && len(motion.exiting) == 0 && motion.headerExit.IsZero() {
		motion.prev = nil
		return false
	}

	type displayRow struct {
		child   domain.DelegatedChild
		exiting *mobileOrchExitingChild
	}
	rows := make([]displayRow, 0, len(children)+len(motion.exiting))
	seen := make(map[string]bool, len(children)+len(motion.exiting))
	byID := make(map[string]domain.DelegatedChild, len(children))
	for _, ch := range children {
		byID[ch.ID] = ch
	}
	if len(motion.exiting) > 0 {
		for _, prev := range motion.prev {
			if cur, ok := byID[prev.ID]; ok {
				rows = append(rows, displayRow{child: cur})
				seen[prev.ID] = true
			} else if ex, ok := motion.exiting[prev.ID]; ok {
				rows = append(rows, displayRow{child: ex.child, exiting: ex})
				seen[prev.ID] = true
			}
		}
		for _, ch := range children {
			if !seen[ch.ID] {
				rows = append(rows, displayRow{child: ch})
				seen[ch.ID] = true
			}
		}
		for id, ex := range motion.exiting {
			if !seen[id] {
				rows = append(rows, displayRow{child: ex.child, exiting: ex})
				seen[id] = true
			}
		}
	} else {
		for _, ch := range children {
			rows = append(rows, displayRow{child: ch})
		}
	}
	motion.prev = append(motion.prev[:0], children...)

	finished := 0
	for _, ch := range children {
		if !ch.Detached && !ch.Active() && !ch.CircuitBroken &&
			(ch.State == domain.DelegatedStateCompleted || ch.State == domain.DelegatedStateStopped) {
			finished++
		}
	}
	host.Children(func() {
		ui.Column().Key("orch-section:" + sid).Style(s.Width(s.Fill)).Children(func() {
			headerWrap := ui.Column().Key("orch-header-wrap").Style(s.Width(s.Fill), s.Overflow(s.Clip))
			if !motion.headerExit.IsZero() && !reduced {
				started := motion.headerExit
				progSig := ui.NewSignal(ui.EaseOut(min(1, max(0, float32(now.Sub(started))/float32(mobileOrchExitDuration)))))
				ui.OnFrame(func(f ui.Frame) bool {
					p := ui.EaseOut(min(1, max(0, float32(f.Now.Sub(started))/float32(mobileOrchExitDuration))))
					progSig.Set(p)
					if p >= 1 {
						motion.headerExit = time.Time{}
						motion.bump()
						return false
					}
					return true
				})
				headerWrap.Style(
					s.Height(func() s.Length { return s.Px(34 * (1 - progSig.Get())) }),
					s.Opacity(func() float32 { return 1 - progSig.Get() }),
				).IgnoreInput(true)
			}
			headerWrap.Children(func() {
				ui.Row().Key("orch-header").Style(s.Width(s.Fill), s.MinHeight(34), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					label(fmt.Sprintf("受管编排子会话（%d）", len(children)), 13, mobilePalette.secondary).Style(s.FontWeight(600), s.Grow(1), s.MinWidth(0))
					if finished > 0 && (a.controller != nil || a.preview) {
						title := fmt.Sprintf("清理已完成 (%d)", finished)
						if motion.clearing {
							title = "正在清理…"
						}
						action(title, func() {
							if a.controller != nil && !motion.clearing {
								motion.clearing = true
								motion.bump()
								a.controller.Do(a.model.ClearFinishedDelegatedChildrenJob(a.model.ConnectionID(), sid, func(_ domain.OrchestrationClearFinishedResult, _ error) {
									motion.clearing = false
									motion.bump()
								}))
							}
						}).Label(title).Style(s.Padding(0, 2, 0, 2)).Disabled(motion.clearing)
					}
				})
			})
			for _, item := range rows {
				ch := item.child
				subtitle := a.mobileDelegatedHarnessLabel(ch)
				if ch.Remote && ch.DeviceName != "" {
					if subtitle != "" {
						subtitle += " · " + ch.DeviceName
					} else {
						subtitle = ch.DeviceName
					}
				}
				if ch.Branch != "" {
					if subtitle != "" {
						subtitle += " · " + ch.Branch
					} else {
						subtitle = ch.Branch
					}
				}
				if ex := item.exiting; ex != nil {
					started := ex.started
					exH := ex.height
					exID := ch.ID
					progSig := ui.NewSignal(ui.EaseOut(min(1, max(0, float32(now.Sub(started))/float32(mobileOrchExitDuration)))))
					ui.OnFrame(func(f ui.Frame) bool {
						p := ui.EaseOut(min(1, max(0, float32(f.Now.Sub(started))/float32(mobileOrchExitDuration))))
						progSig.Set(p)
						if p >= 1 {
							delete(motion.exiting, exID)
							delete(motion.heights, exID)
							motion.bump()
							return false
						}
						return true
					})
					ui.Column().Key("orch-exit:"+ch.ID).Style(
						s.Width(s.Fill),
						s.Overflow(s.Clip),
						s.Height(func() s.Length { return s.Px(exH * (1 - progSig.Get())) }),
						s.Opacity(func() float32 { return 1 - progSig.Get() }),
						s.Y(func() float32 { return -4 * progSig.Get() }),
					).IgnoreInput(true).Children(func() {
						mobileRow(ch.Title, mobileDelegatedStateText(ch.State), subtitle, branchSymbol, func() {})
					})
					continue
				}
				wrap := ui.Column().Key("orch-live:" + ch.ID).Style(s.Width(s.Fill))
				wrap.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					if r.H > 0 {
						motion.heights[ch.ID] = r.H
					}
				})
				wrap.Children(func() {
					mobileRow(ch.Title, mobileDelegatedStateText(ch.State), subtitle, branchSymbol, func() {
						a.openDelegatedChildDetail(parent, ch)
					})
				})
			}
		})
	})
	return true
}

func (a *mobileApp) openDelegatedChildDetail(parent *mygo.Window, ch domain.DelegatedChild) {
	_, connected := a.model.DirectConnectionForDevice(ch.DeviceID)
	session := a.sessionByID(ch.SessionID)
	if (!ch.Remote || connected) && session.ID != "" {
		if !a.preview && a.controller != nil && !a.model.Details[session.ID].HistoryLoaded {
			a.controller.Select(session.ID)
		}
		var w *mygo.Window
		sig := a.signals()
		w = a.page(ch.Title, func() {
			c := ui.Current()
			c.Root().Style(s.Background(mobilePalette.canvas))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
				ui.Dynamic(func() {
					sig.sessionsRev.Get()
					sig.detailRev.Get()
					sig.devicesRev.Get()
					cur := a.sessionByID(ch.SessionID)
					if cur.ID == "" {
						cur = session
					}
					detail := a.model.Details[cur.ID]
					parentTitle := "父会话"
					if ps := a.sessionByID(ch.ParentSessionID); ps.Title != "" {
						parentTitle = ps.Title
					}
					scopeParts := []string{}
					if hLabel := a.mobileDelegatedHarnessLabel(ch); hLabel != "" {
						scopeParts = append(scopeParts, hLabel)
					}
					if ch.Branch != "" {
						scopeParts = append(scopeParts, ch.Branch)
					}
					scopeText := strings.Join(scopeParts, " · ")

					rowDivider(ui.Row().Key("orch-parent-bar").Style(s.Width(s.Fill), s.MinHeight(40), s.Padding(0, pageInset), s.Align(s.Center), s.Gap(8)), mobilePalette.line).Children(func() {
						mobileButton("返回父会话："+parentTitle, func() {
							if ch.ParentSessionID != "" {
								a.selectConversation(ch.ParentSessionID, transcriptJump{})
								if a.detail != nil {
									a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
								}
							}
						}).Style(s.MinHeight(40), s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(5)).Children(func() {
							ui.Icon(backSymbol).Style(s.Width(12), s.Height(12), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
							oneLine("父会话 · "+parentTitle, captionTextSize, mobilePalette.secondary).Style(s.Grow(1), s.MinWidth(0)).PassThrough(true)
						})
						if scopeText != "" {
							oneLine(scopeText, captionTextSize, mobilePalette.secondary).Style(s.NoShrink(true), s.MaxWidth(s.Percent(44)))
						}
					})
					var draft *mobileDraftEditor
					if !cur.Archived && !a.workspace(cur.WorkspaceID).Archived {
						draft = a.bindDraftEditor(mobileDraftTarget{
							key:       "session:" + cur.ID,
							session:   cur.ID,
							workspace: cur.WorkspaceID,
							device:    a.model.Snapshot.DeviceID,
							harness:   a.model.SessionHarnessID(cur),
							queueEdit: a.model.ActiveQueueEdit(cur.ID).Token,
						})
					}
					ui.Box().Key("orch-child-stage").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
						a.conversationBody(w, cur, detail, nil, draft, false, firstSubmissionView{})
					})
				})
			})
		})
		mygo.SetBarItems(w, mygo.BarItem{Title: "操作", OnClick: func() {
			a.openDelegatedChildActions(w, ch)
		}})
		a.pushNative(parent, w)
		return
	}
	a.openDelegatedChildActions(parent, ch)
}

func (a *mobileApp) openDelegatedChildActions(parent *mygo.Window, ch domain.DelegatedChild) {
	var w *mygo.Window
	sig := a.signals()
	var req mobileRequest
	var result domain.OrchestrationWorktreeActionResult
	w = a.page(ch.Title, func() {
		mobilePageBody(func() {
			ui.Dynamic(func() {
				sig.sessionsRev.Get()
				sig.devicesRev.Get()
				sig.detailRev.Get()
				req.signal().Get()
				a.transcriptRev(ch.ParentSessionID).Get()
				for _, current := range a.model.DelegatedChildren(ch.ParentSessionID) {
					if current.ID == ch.ID && current.SessionID == ch.SessionID {
						ch = current
						break
					}
				}
				_, connected := a.model.DirectConnectionForDevice(ch.DeviceID)
				mobileSection("子会话")
				deviceLabel := a.deviceName()
				if ch.Remote && ch.DeviceName != "" {
					deviceLabel = ch.DeviceName
				}
				state := ch.Phase
				if state == "" {
					state = mobileDelegatedStateText(ch.State)
				}
				mobileMetadataField("状态", state, "")
				mobileMetadataField("设备", deviceLabel, "")
				mobileMetadataField("Agent", a.mobileDelegatedHarnessLabel(ch), "")
				mobileMetadataField("权限上限", ch.Permission, "")
				canManageTree := mobileWorktreeEligible(ch) && a.model.WorkerMinor >= protocol.OrchestrationMinor
				if !canManageTree && ch.Branch != "" {
					isolation := ch.Isolation
					switch isolation {
					case domain.IsolationShared:
						isolation = "共享目录"
					case domain.IsolationWorktree:
						isolation = "独立工作树"
					}
					mobileMetadataField("隔离方式", isolation, "")
					mobileMetadataField("分支", ch.Branch, "")
				}
				if ch.Remote && !connected {
					mobileMessage("本客户端尚未连接并验证目标设备，仅展示只读摘要。请先连接目标设备以查看完整对话并执行审批、Steer 或提升独立会话。")
					return
				}
				if canManageTree {
					a.delegatedWorktreeActions(w, ch, &req, &result)
				}
				mobileGroupHeading("会话操作")
				if ch.ParentSessionID != "" {
					delegatedActionRow(req.busy, "back-parent", "返回父会话", backSymbol, func() {
						a.selectConversation(ch.ParentSessionID, transcriptJump{})
						if a.detail != nil {
							a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
						}
					})
				}
				if ch.CircuitBroken && (a.controller != nil || a.preview) {
					delegatedActionRow(req.busy, "reset-breaker", "重置熔断并重试", moreSymbol, func() {
						if a.controller != nil {
							a.controller.Do(a.model.ResetDelegatedBreakerJob(a.model.ConnectionID(), ch.ParentSessionID, ch.SessionID, false, nil))
						}
					})
				}
				if ch.Active() && (a.controller != nil || a.preview) {
					delegatedActionRow(req.busy, "stop-child", "停止此子会话", closeSymbol, func() {
						if a.controller != nil {
							a.controller.Do(a.model.StopDelegatedChildJob(a.model.ConnectionID(), ch.ParentSessionID, ch.SessionID, false, nil))
						}
					})
				}
				if !ch.Detached && (a.controller != nil || a.preview) {
					delegatedActionRow(req.busy, "detach-child", "提升为独立会话", branchSymbol, func() {
						if a.controller != nil {
							if job, err := a.model.DetachDelegatedSessionJob(ch, 0, nil); err == nil {
								a.controller.Do(job)
							}
						}
					})
				}
			})
		})
	})
	a.pushNative(parent, w)
}

func mobileWorktreeEligible(ch domain.DelegatedChild) bool {
	return !ch.Remote && !ch.Detached && !ch.CancelRequested && ch.State == domain.DelegatedStateCompleted && ch.Isolation == domain.IsolationWorktree && ch.Branch != "" && ch.WorktreePath != "" && ch.ParentSessionID != "" && ch.SessionID != ""
}

func delegatedActionRow(disabled bool, key, title string, icon *ui.SVG, run func()) {
	row := mobileButton(title, run).Key(key).Disabled(disabled)
	mobileRowContent(rowDivider(row, mobilePalette.line), title, "", icon, false, nil)
}

func (a *mobileApp) delegatedWorktreeActions(w *mygo.Window, ch domain.DelegatedChild, req *mobileRequest, result *domain.OrchestrationWorktreeActionResult) {
	branch := a.sessionByID(ch.ParentSessionID).GitBranch
	mobileGroupHeading("独立工作树")
	mobileMetadataField("子会话分支", ch.Branch, "")
	mobileMetadataField("父会话分支", branch, "")
	if !result.Cleaned {
		mobileMetadataField("工作目录", ch.WorktreePath, "复制工作树路径")
	}
	if result.Message != "" {
		mobileMessage(result.Message)
	}
	if result.Cleaned {
		return
	}
	disabled := req.busy || a.controller == nil || !a.model.Connected
	run := func(discard bool) {
		title, detail, verb, method := "合并到父会话", ch.Branch+" → "+branch+"\n合并后保留子会话工作树。", "合并", "orchestration.worktree.merge"
		input := domain.OrchestrationWorktreeActionInput{ParentSessionID: ch.ParentSessionID, ChildSessionID: ch.SessionID, TargetBranch: branch, Strategy: "merge"}
		if discard {
			title, detail, verb, method = "丢弃工作树？", ch.WorktreePath+"\n仅移除独立工作树，保留分支 "+ch.Branch+" 和会话历史。", "丢弃", "orchestration.worktree.discard"
			input.Strategy, input.TargetBranch = "", ""
		}
		a.confirmDeviceAction(w, req, title, detail, verb, discard, func() {
			for _, current := range a.model.DelegatedChildren(ch.ParentSessionID) {
				if current.ID == ch.ID && current.SessionID == ch.SessionID && current.Revision == ch.Revision && mobileWorktreeEligible(current) {
					a.pageJob(w, req, method, input, decodePage(func(out domain.OrchestrationWorktreeActionResult) error {
						if out.ChildSessionID != ch.SessionID || out.Branch != ch.Branch || out.Cleaned != discard || !discard && (out.TargetBranch != branch || out.Commit == "") {
							return fmt.Errorf("操作结果待核对，请检查仓库")
						}
						*result = out
						return nil
					}))
					return
				}
			}
			req.err = "子会话已变化，请重新核对"
		})
	}
	delegatedActionRow(disabled || branch == "" || result.Commit != "", "merge-worktree", "合并到父会话", mergeSymbol, func() { run(false) })
	delegatedActionRow(disabled, "discard-worktree", "丢弃工作树", trashSymbol, func() { run(true) })
	req.status()
}
