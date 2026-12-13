//go:build ios || android

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	mobileScheduleSplitMin       = 760
	mobileScheduleInspectorWidth = 296
	mobileScheduleFourColumnMin  = 436
)

var (
	schedulePlaySymbol  = mobileSymbol(`<path d="m8 5 11 7-11 7z"/>`)
	schedulePauseSymbol = mobileSymbol(`<path d="M9 6v12m6-12v12"/>`)
	scheduleTrashSymbol = mobileSymbol(`<path d="M5 7h14M9 7V4h6v3m2 0-1 13H8L7 7m3 4v5m4-5v5"/>`)
	scheduleMinusSymbol = mobileSymbol(`<path d="M6 12h12"/>`)
)

type mobileScheduleTableRow struct {
	mobileclient.ScheduleRow
	device   string
	checking bool
}

func mobileScheduleKey(task domain.Schedule) [2]string {
	return [2]string{task.DeviceID, task.ID}
}

// The header and the body use identical column weights at both sizes.
func mobileScheduleColumns(withWorkspace bool, task, owner, next, result func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).PassThrough(true).Children(func() {
		column := func(key string, weight float32, draw func()) {
			ui.Column().Key(key).Style(s.Basis(0), s.Grow(weight), s.MinWidth(0), s.Gap(4)).PassThrough(true).Children(func() {
				draw()
			})
		}
		column("task", 1.64, task)
		if withWorkspace {
			column("workspace", 1.15, owner)
		}
		column("next", 1.02, next)
		column("result", .88, result)
	})
}

func mobileScheduleTableHeader(withWorkspace bool) {
	heading := func(title string, alignRight bool) func() {
		return func() {
			text := oneLine(title, captionTextSize, mobilePalette.secondary)
			if alignRight {
				text.Style(s.AlignSelf(s.End))
			}
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.BorderColor(mobilePalette.line), s.BorderWidth(0, 0, .5, 0), s.Margin(12, 0, 4, 0), s.Padding(6, 6, 5, 6)).Children(func() {
		mobileScheduleColumns(withWorkspace, heading("任务", false), heading("工作区", false),
			heading("下一次", false), heading("最近一次", true))
	})
}

func drawMobileScheduleRow(row mobileScheduleTableRow, withWorkspace, selected, disabled bool, open func()) {
	task := row.Task
	next, cadence := mobileScheduleTiming(row)
	result, glyph, ink := mobileScheduleOutcome(task.Latest)
	bg := s.Transparent
	if selected {
		bg = mobilePalette.selected
	}
	button := mobileButton(task.Name, open).Key(mobileScheduleKey(task)).Style(
		s.Width(s.Fill), s.MinHeight(max(64, mobileTapSize())), s.Padding(9, 6), s.Radius(6), s.Align(s.Center), s.Background(bg),
	).Disabled(disabled).
		Value(strings.Join([]string{row.Workspace.Name, row.device, next, cadence, result}, "，"))
	if !withWorkspace {
		rowDivider(button, mobilePalette.line).Children(func() {
			ui.Column().Key("card").Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).PassThrough(true).Children(func() {
				ui.Row().Key("top").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).PassThrough(true).Children(func() {
					oneLine(task.Name, bodyTextSize, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0))
					ui.Row().Key("outcome").Style(s.NoShrink(true), s.Gap(4), s.Align(s.Baseline)).PassThrough(true).Children(func() {
						alignedSymbol(glyph, result, mobileStatusFont(captionTextSize), 11, ink)
						oneLine(result, captionTextSize, ink).Style(s.NoShrink(true))
					})
				})
				ui.Row().Key("meta").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).PassThrough(true).Children(func() {
					oneLine(row.Workspace.Name+" · "+row.device, captionTextSize, mobilePalette.secondary).Style(s.Grow(1), s.MinWidth(0))
					timing := next
					if cadence != "" && cadence != "—" {
						timing += " · " + cadence
					}
					oneLine(timing, captionTextSize, mobilePalette.secondary).Style(s.NoShrink(true))
				})
			})
		})
		return
	}
	button.Children(func() {
		text := func(title, subtitle string) {
			oneLine(title, controlTextSize, mobilePalette.ink).Style(s.MinWidth(0))
			if subtitle != "" {
				oneLine(subtitle, captionTextSize, mobilePalette.secondary).Style(s.MinWidth(0))
			}
		}
		mobileScheduleColumns(withWorkspace, func() {
			ownership := ""
			if !withWorkspace {
				ownership = row.Workspace.Name + " · " + row.device
			}
			text(task.Name, ownership)
		}, func() {
			text(row.Workspace.Name, row.device)
		}, func() {
			text(next, cadence)
		}, func() {
			ui.Row().Style(s.AlignSelf(s.End), s.MinWidth(0), s.Gap(4), s.Align(s.Baseline)).PassThrough(true).Children(func() {
				alignedSymbol(glyph, result, mobileStatusFont(captionTextSize), 11, ink)
				oneLine(result, captionTextSize, ink).Style(s.MinWidth(0))
			})
		})
	})
}

func mobileScheduleTiming(row mobileScheduleTableRow) (next, cadence string) {
	task := row.Task
	cadence = mobileScheduleCadence(task.Rule)
	switch {
	case row.checking:
		return "正在核对", cadence
	case row.Status == mobileclient.ScheduleOffline:
		if !task.NextAt.IsZero() {
			cadence = "原定 " + mobileScheduleListDate(task.NextAt, task.Zone)
		}
		return "设备离线", cadence
	case row.Status == mobileclient.ScheduleArchived:
		return "工作区已归档", cadence
	case row.Status == mobileclient.SchedulePaused:
		return "已暂停", cadence
	case task.NextAt.IsZero():
		return "无下一次", cadence
	default:
		return mobileScheduleListDate(task.NextAt, task.Zone), cadence
	}
}

func mobileScheduleListDate(at time.Time, zone string) string {
	if location := mobileScheduleLocation(zone); location != nil {
		return at.In(location).Format("01/02 15:04")
	}
	return at.UTC().Format("01/02 15:04") + " UTC"
}

func mobileScheduleCadence(rule domain.ScheduleRule) string {
	switch rule.Kind {
	case "once":
		return "一次"
	case "daily":
		return "每天"
	case "weekly":
		if slices.Equal(rule.Days, []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}) {
			return "每个工作日"
		}
		days := []string{"日", "一", "二", "三", "四", "五", "六"}
		result := "每周"
		for _, day := range rule.Days {
			if day >= time.Sunday && day <= time.Saturday {
				result += days[day]
			}
		}
		return result
	case "interval":
		if rule.Minutes >= 60 && rule.Minutes%60 == 0 {
			return fmt.Sprintf("每 %d 小时", rule.Minutes/60)
		}
		return fmt.Sprintf("每 %d 分钟", rule.Minutes)
	}
	return "—"
}

func mobileScheduleOutcome(run *domain.ScheduleRun) (string, *ui.SVG, s.Color) {
	if run == nil {
		return "未运行", scheduleMinusSymbol, mobilePalette.secondary
	}
	switch run.State {
	case domain.ScheduleCompleted:
		return "已完成", checkSymbol, mobilePalette.secondary
	case domain.ScheduleApproval:
		return "待审批", infoSymbol, mobilePalette.warning
	case domain.ScheduleFailed:
		return "已失败", infoSymbol, mobilePalette.diffRemoved
	case domain.ScheduleMissed:
		return "已错过", scheduleMinusSymbol, mobilePalette.secondary
	default:
		if label := scheduleRunLabel(run.State); label != "" {
			return label, clockSymbol, mobilePalette.secondary
		}
		return "待核对", infoSymbol, mobilePalette.secondary
	}
}
