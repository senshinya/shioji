package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func mobileDelegatedStateColor(p colors, state string) ui.Color {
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
func (a *mobileApp) mobileDelegationReportRow(c *ui.Context, parent *mygo.Window, sid string, item domain.Item, wakesParent bool, list *ui.ListState, rowIndex int) {
	rep := item.DelegationReport
	if rep == nil || len(rep.Events) == 0 {
		if wakesParent {
			workContinuation(c, item.Name)
		}
		return
	}
	p := palette(c)
	key := "delegation-report:" + sid + "/" + item.ID
	collapsed := true
	if v, ok := a.model.Collapsed[key]; ok {
		collapsed = v
	}
	summary := conversationui.FormatDelegationReportSummary(rep, wakesParent, item.Name)
	fullText := summary.FullText()
	font := mobileStatusFont(c, captionTextSize)
	lineHeight := mobileStatusLineHeight(font)
	issueInk := p.secondary
	switch summary.IssueTone {
	case "danger":
		issueInk = p.danger
	case "warning":
		issueInk = p.warning
	}

	ui.Column(c.Key("delegation-report:" + item.ID)).FillWidth().Gap(0).Children(func() {
		targetAngle := float32(-90)
		if !collapsed {
			targetAngle = 0
		}
		var toggle ui.Element
		toggle = mobileButton(c.Key("toggle"), fullText, func() {
			if list != nil && !list.FollowingEnd() && toggle.Valid() {
				list.KeepRowWithinContent(rowIndex, toggle.Bounds().Y-list.Bounds(c).Y)
			}
			a.model.Collapsed[key] = !collapsed
		}).FillWidth().MinHeight(transcriptMetadataHeight).Justify(ui.Start).AlignItems(ui.Baseline).Gap(6)
		angle := toggle.AnimateTo("chevron-angle", targetAngle, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
		ink := p.secondary
		if !collapsed {
			ink = p.ink
		}
		toggle.Children(func() {
			transcriptSymbol(c, toolAgentsSymbol, fullText, font, 14, ink)
			if summary.Issue == "" {
				oneLine(c, summary.Prefix, captionTextSize, ink).Font(font.Family).FixedLineHeight(lineHeight).Shrink(1).PassThrough()
			} else {
				ui.RichText(c,
					ui.Span{Text: summary.Prefix, Color: ink},
					ui.Span{Text: summary.Issue, Color: issueInk},
					ui.Span{Text: summary.Suffix, Color: ink},
				).Font(font.Family).FontSize(font.Size).FixedLineHeight(lineHeight).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).PassThrough()
			}
			transcriptSymbol(c.Key("chev"), downSymbol, fullText, font, 12, p.secondary).Transform(ui.Rotation(angle))
		})

		bodyFrame := ui.Column(c.Key("body")).FillWidth().Clip()
		conversationui.AnimatedContentHeight(c, bodyFrame, !collapsed, !collapsed, mobilePanelTransition.Duration, func() float32 {
			rowFont := mobileStatusFont(c, controlTextSize)
			rowLineHeight := mobileStatusLineHeight(rowFont)
			ui.Column(c.Key("rail")).FillWidth().Padding(4, 0, 2, 22).Gap(2).Draw(func(painter *ui.Painter, r ui.Rect) {
				if r.H > 6 {
					painter.Fill(ui.Rect{X: r.X + 7, Y: r.Y + 4, W: 1, H: r.H - 6}, p.line, 0)
				}
			}).Children(func() {
				for i, ev := range rep.Events {
					ev := ev
					stateColor := mobileDelegatedStateColor(p, ev.State)
					mobileButton(c.Key(fmt.Sprintf("ev-%d-%s", i, ev.ChildSessionID)), "查看受管子会话："+ev.Title, func() {
						if ch, ok := a.mobileResolveDelegatedChild(sid, ev); ok {
							a.openDelegatedChildDetail(parent, ch)
						} else {
							a.openActivity(parent, sid)
						}
					}).FillWidth().MinHeight(36).Padding(4, 6).Radius(7).AlignItems(ui.Baseline).Gap(7).Children(func() {
						m := inlineGlyphReference(ev.Title, rowFont)
						conversationui.IndicatorDot(
							c,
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
						).PassThrough()
						oneLine(c, ev.Title, controlTextSize, p.ink).FontWeight(500).FixedLineHeight(rowLineHeight).Grow(1).MinWidth(0).PassThrough()
						oneLine(c, mobileDelegatedStateText(ev.State), captionTextSize, stateColor).FixedLineHeight(rowLineHeight).Shrink(0).PassThrough()
						transcriptSymbol(c, rightSymbol, ev.Title, rowFont, 11, p.secondary)
					})
				}
			})
			return 0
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
}

const mobileOrchExitDuration = 180 * time.Millisecond

func (a *mobileApp) delegatedChildRows(c *ui.Context, parent *mygo.Window, sid string) bool {
	children := a.model.DelegatedChildren(sid)
	host := ui.Column(c.Key("orch-section-host:" + sid)).FillWidth()
	motion := ui.Local(host, "orch-exit-motion", func() mobileOrchListMotion { return mobileOrchListMotion{} })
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
		ui.Column(c.Key("orch-section:" + sid)).FillWidth().Children(func() {
			p := palette(c)
			headerWrap := ui.Column(c.Key("orch-header-wrap")).FillWidth().Clip()
			if !motion.headerExit.IsZero() && !reduced {
				prog := ui.EaseOut(min(1, max(0, float32(now.Sub(motion.headerExit))/float32(mobileOrchExitDuration))))
				remain := 1 - prog
				if remain > 0 {
					c.AnimationFrame()
				}
				headerWrap.Height(34 * remain).Opacity(remain).IgnoreInput(true)
			}
			headerWrap.Children(func() {
				ui.Row(c.Key("orch-header")).FillWidth().MinHeight(34).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					label(c, fmt.Sprintf("受管编排子会话（%d）", len(children)), 13, p.secondary).FontWeight(600).Grow(1).MinWidth(0)
					if finished > 0 && (a.controller != nil || a.preview) {
						title := fmt.Sprintf("清理已完成 (%d)", finished)
						if motion.clearing {
							title = "正在清理…"
						}
						action(c.Key("clear-finished"), title, func() {
							if a.controller != nil && !motion.clearing {
								motion.clearing = true
								a.controller.Do(a.model.ClearFinishedDelegatedChildrenJob(a.model.ConnectionID(), sid, func(_ domain.OrchestrationClearFinishedResult, _ error) {
									motion.clearing = false
								}))
							}
						}).Label(title).PaddingX(2).Disabled(motion.clearing)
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
					prog := ui.EaseOut(min(1, max(0, float32(now.Sub(ex.started))/float32(mobileOrchExitDuration))))
					remain := 1 - prog
					if remain > 0 {
						c.AnimationFrame()
					}
					ui.Column(c.Key("orch-exit:"+ch.ID)).FillWidth().Height(ex.height * remain).Clip().Opacity(remain).Transform(ui.Translation(0, -4*prog)).IgnoreInput(true).Children(func() {
						mobileRow(c.Key("orch-child:"+ch.ID), ch.Title, mobileDelegatedStateText(ch.State), subtitle, branchSymbol, func() {})
					})
					continue
				}
				wrap := ui.Column(c.Key("orch-live:" + ch.ID)).FillWidth()
				wrap.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					if r.H > 0 {
						motion.heights[ch.ID] = r.H
					}
				})
				wrap.Children(func() {
					mobileRow(c.Key("orch-child:"+ch.ID), ch.Title, mobileDelegatedStateText(ch.State), subtitle, branchSymbol, func() {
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
		w = a.page(ch.Title, func(c *ui.Context) {
			p := palette(c)
			c.Root().Background(p.canvas)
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

			ui.Column(c).Fill().Background(p.canvas).Children(func() {
				rowDivider(ui.Row(c.Key("orch-parent-bar")).FillWidth().MinHeight(40).Padding(0, pageInset).AlignItems(ui.Center).Gap(8), p.line).Children(func() {
					mobileButton(c.Key("back-parent"), "返回父会话："+parentTitle, func() {
						if ch.ParentSessionID != "" {
							a.selectConversation(ch.ParentSessionID, transcriptJump{})
							if a.detail != nil {
								a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
							}
						}
					}).MinHeight(40).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Icon(c, backSymbol).Size(12, 12).TextColor(p.secondary).Shrink(0).PassThrough()
						oneLine(c, "父会话 · "+parentTitle, captionTextSize, p.secondary).Grow(1).MinWidth(0).PassThrough()
					})
					if scopeText != "" {
						oneLine(c, scopeText, captionTextSize, p.secondary).Shrink(0).MaxWidthPercent(44)
					}
				})
				var draft *mobileDraftEditor
				if !cur.Archived && !a.workspace(cur.WorkspaceID).Archived {
					draft = a.bindDraftEditor(c, mobileDraftTarget{
						key:       "session:" + cur.ID,
						session:   cur.ID,
						workspace: cur.WorkspaceID,
						device:    a.model.Snapshot.DeviceID,
						harness:   a.model.SessionHarnessID(cur),
						queueEdit: a.model.ActiveQueueEdit(cur.ID).Token,
					})
				}
				ui.Box(c.Key("orch-child-stage")).FillWidth().Grow(1).MinHeight(0).Children(func() {
					a.conversationBody(c, w, cur, detail, nil, draft, false, firstSubmissionView{})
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
	w = a.page(ch.Title, func(c *ui.Context) {
		mobilePageBody(c, func() {
			_, connected := a.model.DirectConnectionForDevice(ch.DeviceID)
			mobileSection(c, "归属与隔离")
			deviceLabel := "本机"
			if ch.Remote && ch.DeviceName != "" {
				deviceLabel = ch.DeviceName
			}
			mobileMessage(c, fmt.Sprintf("设备：%s · Agent：%s · 权限上限：%s", deviceLabel, a.mobileDelegatedHarnessLabel(ch), ch.Permission))
			if ch.Branch != "" {
				mobileMessage(c, fmt.Sprintf("分支 / 隔离：%s（%s）", ch.Branch, ch.Isolation))
			}
			if ch.Phase != "" {
				mobileMessage(c, "当前状态："+ch.Phase)
			}
			if ch.Remote && !connected {
				mobileMessage(c, "本客户端尚未连接并验证目标设备，仅展示只读摘要。请先连接目标设备以查看完整对话并执行审批、Steer 或提升独立会话。")
				return
			}
			p := palette(c)
			immediate := func(key, title string, symbol *ui.SVG, run func()) {
				row := c.Key(key)
				mobileRowContent(row, rowDivider(mobileButton(row, title, run), p.line), title, "", symbol, false, nil)
			}
			mobileGroupHeading(c, "操作")
			if ch.ParentSessionID != "" {
				immediate("back-parent", "返回父会话", backSymbol, func() {
					a.selectConversation(ch.ParentSessionID, transcriptJump{})
					if a.detail != nil {
						a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
					}
				})
			}
			if ch.CircuitBroken && (a.controller != nil || a.preview) {
				immediate("reset-breaker", "重置熔断并重试", moreSymbol, func() {
					if a.controller != nil {
						a.controller.Do(a.model.ResetDelegatedBreakerJob(a.model.ConnectionID(), ch.ParentSessionID, ch.SessionID, false, nil))
					}
				})
			}
			if ch.Active() && (a.controller != nil || a.preview) {
				immediate("stop-child", "停止此子会话", closeSymbol, func() {
					if a.controller != nil {
						a.controller.Do(a.model.StopDelegatedChildJob(a.model.ConnectionID(), ch.ParentSessionID, ch.SessionID, false, nil))
					}
				})
			}
			if !ch.Detached && (a.controller != nil || a.preview) {
				immediate("detach-child", "提升为独立会话", branchSymbol, func() {
					if a.controller != nil {
						if job, err := a.model.DetachDelegatedSessionJob(ch, 0, nil); err == nil {
							a.controller.Do(job)
						}
					}
				})
			}
		})
	})
	a.pushNative(parent, w)
}
