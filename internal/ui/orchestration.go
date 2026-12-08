package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func (v *View) delegatedHarnessLabel(ch domain.DelegatedChild) string {
	id := strings.TrimSpace(ch.ProfileID)
	if id == "" {
		id = strings.TrimSpace(ch.HarnessID)
	}
	if id != "" {
		for _, info := range v.Model.Readiness.Harnesses {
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

func delegatedStatusColor(t *n.Theme, state string) n.Color {
	switch state {
	case domain.DelegatedStateRunning, domain.DelegatedStateStarting:
		return t.Success
	case domain.DelegatedStateApproval, domain.DelegatedStateWaiting:
		return t.Warning
	case domain.DelegatedStateFailed, domain.DelegatedStateCircuitBroken:
		return t.Danger
	default:
		return t.TextMuted
	}
}

func delegatedStateLabel(state string) string {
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

func delegatedPriorityRank(ch domain.DelegatedChild) int {
	switch ch.State {
	case domain.DelegatedStateApproval:
		return 0
	case domain.DelegatedStateCircuitBroken, domain.DelegatedStateFailed:
		return 1
	case domain.DelegatedStateRunning, domain.DelegatedStateStarting, domain.DelegatedStateWaiting:
		return 2
	default:
		return 3
	}
}

func delegatedIsRunning(state string) bool {
	return state == domain.DelegatedStateRunning || state == domain.DelegatedStateStarting
}

// orchActionButton renders one uniform compact button for inspector child rows
// (consistent 24px height, 11px label, 5px radius, 120ms hover transition).
func orchActionButton(c *n.Context, t *n.Theme, label string, primary, danger bool) n.Element {
	btn := control(c, 5).Height(24).PaddingX(8).Radius(5).Label(label)
	fg := t.Text
	bg := t.Background
	border := t.Border
	if primary {
		fg = t.AccentText
		bg = t.Accent
		border = t.Accent
	} else if danger {
		fg = t.Danger
	}
	if btn.Hovered() && !primary {
		bg = t.SurfaceHover
	}
	btn.Background(btn.AnimateColor("orch-btn-bg", bg, motionAnimation(c, 120*time.Millisecond))).Border(1, border)
	btn.Children(func() {
		n.Text(c, label).FontSize(11).FixedLineHeight(16).TextColor(fg).SingleLine()
	})
	return btn
}

// orderDelegatedChildren sorts children by urgency unless frozen (hover/focus
// gesture hold, inspired by Orca's useWorkerDockGestureHeld), preventing rows
// from jumping under the user's cursor while still updating row contents live.
func orderDelegatedChildren(children []domain.DelegatedChild, heldIDs []string, frozen bool) ([]domain.DelegatedChild, []string) {
	if len(children) == 0 {
		return nil, nil
	}
	if frozen && len(heldIDs) > 0 {
		byID := make(map[string]domain.DelegatedChild, len(children))
		for _, ch := range children {
			byID[ch.ID] = ch
		}
		out := make([]domain.DelegatedChild, 0, len(children))
		seen := make(map[string]bool, len(children))
		for _, id := range heldIDs {
			if ch, ok := byID[id]; ok {
				out = append(out, ch)
				seen[id] = true
			}
		}
		for _, ch := range children {
			if !seen[ch.ID] {
				out = append(out, ch)
			}
		}
		ids := make([]string, len(out))
		for i, ch := range out {
			ids[i] = ch.ID
		}
		return out, ids
	}
	sorted := append([]domain.DelegatedChild(nil), children...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, rj := delegatedPriorityRank(sorted[i]), delegatedPriorityRank(sorted[j])
		if ri != rj {
			return ri < rj
		}
		return sorted[i].StartedAt.Before(sorted[j].StartedAt)
	})
	ids := make([]string, len(sorted))
	for i, ch := range sorted {
		ids[i] = ch.ID
	}
	return sorted, ids
}

// delegatedParentInfo resolves the parent session metadata for a delegated
// child session so the conversation toolbar can render a breadcrumb back-link.
func (v *View) delegatedParentInfo(t *n.Theme, sess domain.Session) (parentID, parentTitle string, dot n.Color, running bool, ok bool) {
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() {
		return "", "", n.Color{}, false, false
	}
	parentID = sess.Lineage.ParentSessionID
	parentTitle = "父会话"
	dot = t.TextMuted
	for _, s := range v.Model.Snapshot.Sessions {
		if s.ID == parentID {
			if strings.TrimSpace(s.Title) != "" {
				parentTitle = s.Title
			}
			switch s.Status {
			case domain.ExecutionRunning, domain.ExecutionStarting:
				dot = t.Success
				running = true
			case domain.ExecutionFailed:
				dot = t.Danger
			}
			break
		}
	}
	return parentID, parentTitle, dot, running, true
}

// delegatedToolbarDetach renders the quiet "提升独立" action inside the
// conversation toolbar for an active delegated child session.
func (v *View) delegatedToolbarDetach(c *n.Context, t *n.Theme, sess domain.Session) {
	if sess.Lineage == nil || !sess.Lineage.IsDelegated() || v.Controller == nil {
		return
	}
	if ghost(c.Key("toolbar-detach"), "提升独立").Height(26).FontSize(12).Clicked() {
		ch := domain.DelegatedChild{
			DeviceID:        v.Model.Snapshot.DeviceID,
			SessionID:       sess.ID,
			ParentSessionID: sess.Lineage.ParentSessionID,
		}
		if job, err := v.Model.DetachDelegatedSessionJob(ch, sess.Revision, nil); err == nil {
			v.do(job)
		}
	}
	n.Column(c).Size(1, 14).Background(t.Border).MarginX(2)
}

// delegationGroupCard renders a compact, monochrome structured delegation group
// card inside the parent transcript. Uses AlignItems(n.Start) on multi-line
// rows so statusDot aligns optically with the first line (AGENTS.md).
func (v *View) delegationGroupCard(c *n.Context, t *n.Theme, item domain.Item) {
	group := item.DelegationGroup
	if group == nil || len(group.Children) == 0 {
		return
	}
	titleFont := n.Font{Family: t.Font, Size: 12, Weight: 600}
	n.Column(c.Key("delegation-group:"+item.ID)).FillWidth().Radius(requestRadius).Background(raised(t)).Border(1, t.Border).Padding(10, 12).Gap(8).
		Children(func() {
		n.Row(c.Key("head")).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
			n.Text(c, fmt.Sprintf("已委派 %d 个受管子会话", len(group.Children))).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text)
			n.Text(c, "点击在右侧检查器查看").FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
		})
		for _, ch := range group.Children {
			ch := ch
			row := n.Row(c.Key("child:"+ch.ID)).FillWidth().Radius(6).Padding(7, 9).Gap(8).AlignItems(n.Start).Border(1, t.Border).Cursor(n.CursorPointer)
			bg := t.Surface
			if row.Hovered() {
				bg = t.SurfaceHover
			}
			row.Background(row.AnimateColor("row-hover", bg, motionAnimation(c, 120*time.Millisecond)))
			row.Children(func() {
				statusDot(c, ch.Title, titleFont, delegatedStatusColor(t, ch.State), delegatedIsRunning(ch.State))
				n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Row(c).Gap(6).AlignItems(n.Baseline).Children(func() {
						n.Text(c, ch.Title).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…")
						if hLabel := v.delegatedHarnessLabel(ch); hLabel != "" {
							n.Text(c, hLabel).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
						}
						if ch.Remote && ch.DeviceName != "" {
							n.Text(c, ch.DeviceName).FontSize(11).FixedLineHeight(18).FontWeight(500).TextColor(t.Text)
						}
					})
					sub := strings.TrimSpace(ch.Phase)
					if ch.Branch != "" {
						if sub != "" {
							sub += " · " + ch.Branch
						} else {
							sub = ch.Branch
						}
					}
					if sub != "" {
						n.Text(c, sub).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
					}
				})
				n.Text(c, delegatedStateLabel(ch.State)).FontSize(11).FixedLineHeight(18).TextColor(delegatedStatusColor(t, ch.State)).Shrink(0).
					ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
			})
			if row.Clicked() {
				v.Model.Inspectors[v.Model.SessionID] = true
			}
		}
	})
}

// delegationBatchReportCard renders a 2s/8s coalesced DelegationBatchReport
// structured item with unified transcript card geometry and first-line dot alignment.
func (v *View) delegationBatchReportCard(c *n.Context, t *n.Theme, item domain.Item) {
	rep := item.DelegationReport
	if rep == nil || len(rep.Events) == 0 {
		return
	}
	bodyFont := n.Font{Family: t.Font, Size: 12}
	n.Column(c.Key("delegation-report:"+item.ID)).FillWidth().Radius(requestRadius).Background(raised(t)).Border(1, t.Border).Padding(10, 12).Gap(8).
		Children(func() {
		n.Row(c.Key("head")).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
			n.Text(c, fmt.Sprintf("已合批接收 %d 个子会话汇报", len(rep.Events))).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text)
			n.Text(c, fmt.Sprintf("%dms 合批窗口", rep.CoalesceWindowMS)).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
		})
		for i, ev := range rep.Events {
			n.Row(c.Key(fmt.Sprintf("ev-%d-%s", i, ev.ChildSessionID))).FillWidth().Gap(8).AlignItems(n.Start).Children(func() {
				statusDot(c, ev.Title, bodyFont, delegatedStatusColor(t, ev.State), false)
				label := ev.Title
				if ev.Summary != "" {
					label += " — " + ev.Summary
				}
				n.Text(c, label).FontSize(12).FixedLineHeight(18).TextColor(t.Text).Grow(1).MinWidth(0)
				n.Text(c, delegatedStateLabel(ev.State)).FontSize(11).FixedLineHeight(18).TextColor(delegatedStatusColor(t, ev.State)).Shrink(0)
			})
		}
	})
}

type orchArrivalTracker struct {
	session  string
	arrivals map[string]time.Time
}

// orchestratedChildrenSection renders orchestrated child sessions inside the
// existing right inspector's "子 Agent" tab, cleanly above native subagents.
func (v *View) orchestratedChildrenSection(c *n.Context, t *n.Theme, children []domain.DelegatedChild) {
	if len(children) == 0 {
		return
	}
	container := n.Column(c.Key("orchestrated-children")).FillWidth().Padding(8, 12).Gap(8)
	heldIDs := n.Local(container, "held-order", func() []string { return nil })
	tracker := n.Local(container, "arrivals", func() orchArrivalTracker { return orchArrivalTracker{} })
	if tracker.session != v.Model.SessionID || tracker.arrivals == nil {
		tracker.session = v.Model.SessionID
		tracker.arrivals = make(map[string]time.Time, len(children))
		for _, ch := range children {
			tracker.arrivals[ch.ID] = time.Time{} // Baseline: no entrance replay.
		}
	} else {
		for _, ch := range children {
			if _, seen := tracker.arrivals[ch.ID]; !seen {
				tracker.arrivals[ch.ID] = c.Now()
			}
		}
	}

	frozen := container.Hovered()
	ordered, nextIDs := orderDelegatedChildren(children, *heldIDs, frozen)
	*heldIDs = nextIDs

	finishedCount := 0
	for _, ch := range ordered {
		if !ch.Detached && !ch.Active() && !ch.CircuitBroken &&
			(ch.State == domain.DelegatedStateCompleted || ch.State == domain.DelegatedStateStopped) {
			finishedCount++
		}
	}

	titleFont := n.Font{Family: t.Font, Size: 12, Weight: 600}
	container.Children(func() {
		connID := v.Model.ConnectionID()
		n.Row(c.Key("orch-header")).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
			n.Text(c, fmt.Sprintf("受管编排子会话（%d）", len(ordered))).FontSize(11).FontWeight(500).FixedLineHeight(18).TextColor(t.TextMuted)
			if finishedCount > 0 && v.Controller != nil {
				if ghost(c.Key("clear-finished"), fmt.Sprintf("清理已完成 (%d)", finishedCount)).Height(22).FontSize(11).Transition(fadeMotion(c, 180*time.Millisecond)).Clicked() {
					v.do(v.Model.ClearFinishedDelegatedChildrenJob(connID, v.Model.SessionID, func(res domain.OrchestrationClearFinishedResult, err error) {
						if err != nil {
							v.reportFeedback(app.Feedback{Title: "清理已完成子会话失败", Details: err.Error(), Kind: app.FeedbackFailure})
						} else if res.Message != "" {
							v.reportFeedback(app.Feedback{Title: res.Message, Kind: app.FeedbackInformation})
						}
					}))
				}
			}
		})
		for _, ch := range ordered {
			ch := ch
			_, connected := v.Model.DirectConnectionForDevice(ch.DeviceID)
			progress := float32(1)
			if at := tracker.arrivals[ch.ID]; !at.IsZero() && !c.Preferences().ReduceMotion {
				progress = n.EaseOut(min(1, float32(c.Now().Sub(at))/float32(180*time.Millisecond)))
				if progress < 1 {
					c.AnimationFrame()
				}
			}
			card := n.Column(c.Key("orch-row:"+ch.ID)).FillWidth().Radius(7).Background(t.Surface).Border(1, t.Border).Padding(8, 10).Gap(5).
				Opacity(progress).Transition(disclosureMotion(c, 180*time.Millisecond))
			card.Children(func() {
				n.Row(c).FillWidth().AlignItems(n.Start).Justify(n.SpaceBetween).Gap(6).Children(func() {
					n.Row(c).Gap(6).AlignItems(n.Start).Grow(1).MinWidth(0).Children(func() {
						statusDot(c, ch.Title, titleFont, delegatedStatusColor(t, ch.State), delegatedIsRunning(ch.State))
						n.Text(c, ch.Title).FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine().Ellipsis("…")
					})
					n.Text(c, delegatedStateLabel(ch.State)).FontSize(11).FixedLineHeight(18).TextColor(delegatedStatusColor(t, ch.State)).Shrink(0).
						ContentTransition(n.ContentTransition{Animation: animationPointer(c, 180*time.Millisecond)})
				})
				meta := v.delegatedHarnessLabel(ch)
				if ch.Remote && ch.DeviceName != "" {
					meta += " · " + ch.DeviceName
				}
				if ch.Branch != "" {
					meta += " · " + ch.Branch
				}
				if meta != "" {
					n.Text(c, meta).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
				}
				if ch.Remote && !connected {
					n.Text(c, "未连接目标设备 · 仅展示只读摘要（零越权代理）").FontSize(11).FixedLineHeight(16).TextColor(t.Warning)
				}
				n.Row(c).Wrap().Gap(6).AlignItems(n.Center).Children(func() {
					if !ch.Remote {
						if orchActionButton(c.Key("open:"+ch.ID), t, "进入会话", false, false).Clicked() {
							v.Model.SessionID = ch.SessionID
						}
					}
					if ch.CircuitBroken && v.Controller != nil {
						if orchActionButton(c.Key("reset:"+ch.ID), t, "重试", true, false).Clicked() {
							v.do(v.Model.ResetDelegatedBreakerJob(connID, ch.ParentSessionID, ch.SessionID, false, func(_ domain.DelegatedChild, err error) {
								if err != nil {
									v.reportFeedback(app.Feedback{Title: "重置熔断失败", Details: err.Error(), Kind: app.FeedbackFailure})
								}
							}))
						}
						if orchActionButton(c.Key("abandon:"+ch.ID), t, "放弃", false, true).Clicked() {
							v.do(v.Model.ResetDelegatedBreakerJob(connID, ch.ParentSessionID, ch.SessionID, true, func(_ domain.DelegatedChild, err error) {
								if err != nil {
									v.reportFeedback(app.Feedback{Title: "放弃子会话失败", Details: err.Error(), Kind: app.FeedbackFailure})
								}
							}))
						}
					}
					if ch.Active() && v.Controller != nil {
						if orchActionButton(c.Key("stop:"+ch.ID), t, "停止", false, true).Clicked() {
							v.do(v.Model.StopDelegatedChildJob(connID, ch.ParentSessionID, ch.SessionID, false, func(err error) {
								if err != nil {
									v.reportFeedback(app.Feedback{Title: "停止子会话失败", Details: err.Error(), Kind: app.FeedbackFailure})
								}
							}))
						}
					}
					if !ch.Detached && connected && v.Controller != nil {
						if orchActionButton(c.Key("detach:"+ch.ID), t, "提升独立", false, false).Clicked() {
							if job, err := v.Model.DetachDelegatedSessionJob(ch, 0, func(_ domain.Session, err error) {
								if err != nil {
									v.reportFeedback(app.Feedback{Title: "提升为独立会话失败", Details: err.Error(), Kind: app.FeedbackFailure})
								} else {
									v.reportFeedback(app.Feedback{Title: "已提升为独立会话", Kind: app.FeedbackInformation})
								}
							}); err == nil {
								v.do(job)
							}
						}
					}
					if !ch.Remote && ch.State == domain.DelegatedStateCompleted && ch.Isolation == domain.IsolationWorktree && ch.Branch != "" && v.Controller != nil {
						if orchActionButton(c.Key("merge:"+ch.ID), t, "合并", true, false).Clicked() {
							v.do(v.Model.MergeDelegatedWorktreeJob(connID, ch.ParentSessionID, ch.SessionID, "merge", func(res domain.OrchestrationWorktreeActionResult, err error) {
								if err != nil {
									v.reportFeedback(app.Feedback{Title: "合并分支失败", Details: err.Error(), Kind: app.FeedbackFailure})
								} else if res.Message != "" {
									v.reportFeedback(app.Feedback{Title: res.Message, Kind: app.FeedbackInformation})
								}
							}))
						}
						if orchActionButton(c.Key("discard:"+ch.ID), t, "丢弃", false, false).Clicked() {
							v.do(v.Model.DiscardDelegatedWorktreeJob(connID, ch.ParentSessionID, ch.SessionID, func(res domain.OrchestrationWorktreeActionResult, err error) {
								if err != nil {
									v.reportFeedback(app.Feedback{Title: "丢弃 Worktree 失败", Details: err.Error(), Kind: app.FeedbackFailure})
								} else if res.Message != "" {
									v.reportFeedback(app.Feedback{Title: res.Message, Kind: app.FeedbackInformation})
								}
							}))
						}
					}
				})
			})
		}
	})
}
