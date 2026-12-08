package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func mobileDelegatedStateText(state string) string {
	switch state {
	case domain.DelegatedStateStarting:
		return "启动中"
	case domain.DelegatedStateRunning:
		return "运行中"
	case domain.DelegatedStateWaiting:
		return "等待中"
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

func (a *mobileApp) delegatedChildRows(c *ui.Context, parent *mygo.Window, sid string) bool {
	children := a.model.DelegatedChildren(sid)
	if len(children) == 0 {
		return false
	}
	finished := 0
	for _, ch := range children {
		if !ch.Detached && !ch.Active() && !ch.CircuitBroken &&
			(ch.State == domain.DelegatedStateCompleted || ch.State == domain.DelegatedStateStopped) {
			finished++
		}
	}
	ui.Column(c.Key("orch-section:" + sid)).FillWidth().Transition(mobilePanelTransition).Children(func() {
		p := palette(c)
		ui.Row(c.Key("orch-header")).FillWidth().MinHeight(34).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			label(c, fmt.Sprintf("受管编排子会话（%d）", len(children)), 13, p.secondary).FontWeight(600).Grow(1).MinWidth(0)
			if finished > 0 && (a.controller != nil || a.preview) {
				action(c.Key("clear-finished"), fmt.Sprintf("清理已完成 (%d)", finished), func() {
					if a.controller != nil {
						a.controller.Do(a.model.ClearFinishedDelegatedChildrenJob(a.model.ConnectionID(), sid, nil))
					}
				}).Label(fmt.Sprintf("清理已完成 (%d)", finished)).PaddingX(2)
			}
		})
		for _, ch := range children {
			ch := ch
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
			mobileRow(c.Key("orch-child:"+ch.ID), ch.Title, mobileDelegatedStateText(ch.State), subtitle, branchSymbol, func() {
				a.openDelegatedChildDetail(parent, ch)
			})
		}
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
