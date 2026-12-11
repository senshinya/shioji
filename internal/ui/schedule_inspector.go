package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var scheduleEditIcon = designIcon("m4 13 9-9 3 3-9 9-4 1 1-4Zm8-8 3 3")

const scheduleActionInset = 6
const schedulePlayGlyphInset = 2.5     // Left ink edge in the 14 DIP slot.
const scheduleTrailingIconOverhang = 5 // Match the history arrow's visible right edge.

func (v *View) runScheduleNow(g *schedulePageState, task domain.Schedule, source scheduleConnection, q protocol.ScheduleCommand) {
	if g.unconfirmedRuns == nil {
		g.unconfirmedRuns = make(map[scheduleKey]string)
	}
	key := scheduleIdentity(task)
	q.RunID = g.unconfirmedRuns[key]
	if q.RunID == "" {
		q.RunID = domain.NewID()
		g.unconfirmedRuns[key] = q.RunID
	}
	v.scheduleCommand(g, source, "schedule.run", q, func(_ json.RawMessage) { v.loadScheduleDetail(g, task, source) })
}

func (v *View) scheduleInspector(t *n.Theme, g *schedulePageState, inset float32, compact bool) {
	panelAttrs := []style.Attr{style.Height(style.Fill), style.MinWidth(0)}
	if compact {
		panelAttrs = append(panelAttrs, style.Width(style.Fill), style.Grow(1), style.Align(style.Center))
	} else {
		panelAttrs = append(panelAttrs, style.Width(scheduleInspectorWidth), style.NoShrink(true), style.BorderWidth(0, 0, 0, 1), style.BorderColor(style.Palette.Border))
	}
	n.Column().Key("schedule-inspector").Style(panelAttrs...).Children(func() {
		n.DynamicOn(func() [2]uint64 {
			return [2]uint64{v.signals().schedulesRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ [2]uint64) {
			task, ok := g.task(g.selected)
			if !ok {
				return
			}
			historyScroll, _ := g.scrollStates()
			n.Column().Style(style.Width(style.Fill), style.MaxWidth(912), style.Grow(1), style.MinHeight(0), style.Padding(0, inset, 24, inset)).Children(func() {
				source := scheduleRoute(v.Model, task.DeviceID)
				workspace, exists := scheduleWorkspace(v.Model, task.WorkspaceID)
				change := exists && !workspace.Archived && source.online && !g.busy
				context := workspace.Name + " · " + v.Model.DeviceName(task.DeviceID)
				if compact {
					n.Row().Key("schedule-compact-detail-title").Style(style.Width(style.Fill), style.Height(mainPageHeaderHeight), style.Padding(mainPageTopInset, 0, mainToolbarBottomInset, 0), style.Gap(8), style.Align(style.Center)).DragWindow().Children(func() {
						iconButton(conversationBackIcon, "返回任务列表").Style(style.MarginStart(-5)).OnClick(func() {
							g.pick(scheduleKey{})
							v.bump(v.signals().schedulesRev)
						})
						n.Text(task.Name).Style(style.MinWidth(0), style.FontSize(20), style.FontWeight(500), style.FixedLineHeight(28), style.SingleLine(true), style.Ellipsis("…"))
						n.Text(context).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.FixedLineHeight(18), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted))
					})
				} else {
					n.Row().Key("schedule-detail-title").Style(style.Width(style.Fill), style.Height(mainPageHeaderHeight), style.Padding(mainPageTopInset, 0, 0, 0), style.Gap(4), style.Align(style.Start)).DragWindow().Children(func() {
						n.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							n.Text(task.Name).Style(style.FontSize(14), style.FontWeight(500), style.FixedLineHeight(20), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
							n.Text(context).Style(style.MinWidth(0), style.FontSize(12), style.FixedLineHeight(18), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted))
						})
						iconButton(closeIcon, "关闭任务详情").Style(style.MarginEnd(-scheduleTrailingIconOverhang)).OnClick(func() {
							g.pick(scheduleKey{})
							v.bump(v.signals().schedulesRev)
						})
					})
				}
				n.Row().Key("schedule-actions").Style(style.Width(style.Fill), style.Height(44), style.Align(style.Center), style.Gap(6)).Children(func() {
					q := protocol.ScheduleCommand{ID: task.ID, Revision: task.Revision}
					scheduleAction(t, "立即运行", schedulePlayIcon).Style(style.MarginStart(-scheduleActionInset - schedulePlayGlyphInset)).Disabled(!change).OnClick(func() {
						v.runScheduleNow(g, task, source, q)
					})
					label, glyph := "暂停", schedulePauseIcon
					if !task.Enabled {
						label, glyph = "恢复", schedulePlayIcon
					}
					loaded := g.detail.Schedule.ID == task.ID && g.detail.Schedule.Revision == task.Revision
					scheduleAction(t, label, glyph).Disabled(!change || !loaded).OnClick(func() {
						input := g.detail.Schedule
						input.Enabled = !task.Enabled
						v.saveSchedule(g, source, input, false)
					})
					n.Spacer().Style(style.Grow(1))
					iconButton(scheduleEditIcon, "编辑任务").Disabled(!change || !loaded).OnClick(func() {
						v.editSchedule(g, g.detail.Schedule)
					})
					iconButton(archiveDeleteIcon, "删除任务").Style(style.MarginEnd(-scheduleTrailingIconOverhang)).Disabled(!source.online || g.busy).OnClick(func() {
						g.confirmDelete, g.deleteTarget = true, task
						v.bump(v.signals().schedulesRev)
					})
				})
				if g.message != "" {
					n.Text(g.message).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
				}
				n.ScrollView().Key("schedule-detail-scroll").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).TrackScroll(historyScroll).Label("任务详情与运行历史").Children(func() {
					n.Column().Style(style.Width(style.Fill)).Children(func() {
						n.Column().Style(style.Width(style.Fill), style.Padding(5, 0, 5, 0), style.BorderColor(style.Palette.Border), style.BorderWidth(1, 0, 1, 0)).Children(func() {
							scheduleInfo(t, "下一次", scheduleNext(task, source.online, workspace.Archived))
							rule := scheduleRuleLabel(task.Rule)
							if task.Rule.Kind != "interval" && task.Rule.Time != "" {
								rule += " · " + task.Rule.Time
							}
							scheduleInfo(t, "重复规则", rule)
							scheduleInfo(t, "运行配置", scheduleConfigLabel(task, v.scheduleReadiness(task)))
							scheduleInfo(t, "会话", "每次新开会话")
						})
						n.Text("运行历史").Style(style.FontWeight(500), style.FontSize(13), style.FixedLineHeight(20), style.Margin(12, 0, 4, 0))
						if len(g.detail.Runs) == 0 {
							label := "暂无运行记录"
							if g.detail.Schedule.ID == "" {
								label = "正在载入运行历史…"
								if !source.online {
									label = "设备离线，运行历史暂不可用"
								}
							}
							n.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						}
						for _, run := range g.detail.Runs {
							v.scheduleHistoryRow(t, g, task, run)
						}
					})
				})
			})
		})
	})
}

func scheduleAction(t *n.Theme, label string, icon *n.SVG) n.Element {
	return control().Style(style.Height(28), style.Padding(0, scheduleActionInset, 0, scheduleActionInset), style.Radius(6)).Label(label).Children(func() {
		inlineIconText(icon, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 14, 5, style.Palette.TextMuted)
	})
}

func scheduleInfo(_ *n.Theme, label, value string) {
	n.Row().Key(label).Style(style.Width(style.Fill), style.MinHeight(28), style.Padding(4, 0, 4, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
		n.Text(label).Style(style.Width(64), style.NoShrink(true), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		n.Text(value).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.FixedLineHeight(18))
	})
}

func scheduleConfigLabel(task domain.Schedule, ready domain.Readiness) string {
	model := task.Config.Model
	for _, item := range ready.Models {
		if item.ID == model && item.Name != "" {
			model = item.Name
			break
		}
	}
	if model == "" {
		model = "默认模型"
	}
	return model + " · " + schedulePermission(task.Config.Permission, ready)
}

func (v *View) scheduleHistoryRow(t *n.Theme, g *schedulePageState, task domain.Schedule, run domain.ScheduleRun) {
	stamp := scheduleDate(run.At, task.Zone, "01 月 02 日 15:04")
	if run.Manual {
		stamp += " · 手动运行"
	}
	meta := run.Error
	liveDuration := false
	if !run.StartedAt.IsZero() && run.FinishedAt.After(run.StartedAt) && meta == "" {
		meta = fmt.Sprintf("持续 %s", run.FinishedAt.Sub(run.StartedAt).Round(time.Second))
	} else if !run.StartedAt.IsZero() && run.FinishedAt.IsZero() && meta == "" &&
		(run.State == domain.ScheduleRunning || run.State == domain.ScheduleStarting) {
		liveDuration = true
	}
	switch run.SessionLink {
	case "archived":
		meta = joinScheduleMetadata("会话已归档", meta)
	case "deleted":
		meta = joinScheduleMetadata("会话已删除", meta)
	}
	draw := func() {
		n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			n.Text(stamp).Style(style.FontSize(12), style.FixedLineHeight(18), style.SingleLine(true), style.Ellipsis("…"))
			if liveDuration {
				started := run.StartedAt
				metaFont := n.Font{Family: t.Font, Size: 11, Weight: 400, Features: "tnum"}
				n.Row().Key("run-live-meta").Style(style.Width(style.Fill), style.Align(style.Baseline)).Children(func() {
					if meta != "" {
						n.Text(meta+" · ").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
					}
					liveClockText(metaFont, 16, style.Palette.TextMuted, false, "秒", func(now time.Time) (string, time.Duration) {
						d := max(time.Duration(0), now.Sub(started))
						return fmt.Sprintf("持续 %s", d.Truncate(time.Second)), nextSecondTick(d)
					}).Key("run-live-clock:" + run.ID)
				})
			} else if meta != "" {
				n.Text(meta).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
			}
		})
		n.Row().Style(style.Width(68), style.NoShrink(true)).Children(func() { scheduleStatus(t, run.State) })
		if run.SessionLink == "open" || run.SessionLink == "archived" {
			n.Icon(disclosureRight).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted))
		} else {
			n.Spacer().Style(style.Width(12), style.Grow(0), style.NoShrink(true))
		}
	}
	if run.SessionLink == "open" || run.SessionLink == "archived" {
		row := control(0).Key("schedule-run:"+run.ID).Style(style.Width(style.Fill), style.Height(44), style.Radius(0), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, .5, 0)).Label("打开会话 · " + stamp).
			Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Height(44), style.Align(style.Center), style.Gap(6)).Children(draw)
			})
		row.OnClick(func() {
			if slices.ContainsFunc(v.Model.Snapshot.Sessions, func(s domain.Session) bool {
				return s.ID == run.SessionID && s.WorkspaceID == task.WorkspaceID
			}) {
				v.navigateSession(run.SessionID, task.WorkspaceID)
				g.session = run.SessionID
				v.Sync()
			} else {
				g.message, g.refreshAt = "会话暂不可用，请核对最新记录", time.Time{}
				v.bump(v.signals().schedulesRev)
			}
		})
		return
	}
	n.Row().Key("schedule-run:"+run.ID).Style(style.Width(style.Fill), style.Height(44), style.Align(style.Center), style.Gap(6), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, .5, 0)).Children(draw)
}

func joinScheduleMetadata(primary, extra string) string {
	if extra == "" {
		return primary
	}
	return primary + " · " + extra
}
