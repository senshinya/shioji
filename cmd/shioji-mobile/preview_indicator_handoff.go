//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

// seedPreviewIndicatorHandoff sets up a deterministic offline choreography of
// all unified indicator handoffs (in-place footer -> folded tool, live expand /
// collapse / rapid reverse, expanded tool -> prose glide, standalone compaction
// -> empty reasoning -> single-packet Final reasoning -> footer glide, folded
// tool -> tall multiline prose >160pt, and settled completion) for real iOS
// Simulator video verification.
func (a *mobileApp) seedPreviewIndicatorHandoff(sid string) {
	m := a.model
	m.Connected = true
	m.ConnectionEpoch = "preview-indicator-handoff"
	m.Preferences.CollapseLatestTools = true
	a.preferences.CollapseLatestTools = true
	a.syncPreferences()

	start := time.Now().Add(-2 * time.Second)
	detail := m.Details[sid]
	detail.Session.Title = "统一双端活态指示器"
	detail.Session.Status = domain.ExecutionRunning
	detail.Session.ThreadID = "preview-indicator-thread"
	detail.HistoryLoaded = true
	detail.Queue.Items, detail.Works, detail.Plan, detail.Requests = nil, nil, nil, nil
	detail.Turns = []domain.Turn{
		{ID: "turn-ind", Order: 1, Status: domain.ExecutionRunning, StartedAt: &start},
	}
	detail.Items = []domain.Item{
		{
			ID: "u-ind", TurnID: "turn-ind", Order: 1, Kind: "user",
			Text: "核对双端活态指示器的同位交接、工具展开折叠、快速反向以及跨行连续滑移。", Status: "sent", SentAt: &start, Final: true,
		},
	}
	detail.History = &domain.HistoryWindow{First: 1, Last: 1}
	detail.Sequence = 1
	m.Details[sid] = detail
	m.Snapshot.Sessions[0] = detail.Session

	step := func(delay time.Duration, fn func(d *domain.SessionDetail)) {
		time.AfterFunc(delay, func() {
			mygo.RunOnMain(func() {
				if m != a.model || m.SessionID != sid {
					return
				}
				cur := m.Details[sid]
				cur.Items = slices.Clone(cur.Items)
				cur.Turns = slices.Clone(cur.Turns)
				fn(&cur)
				cur.Sequence++
				cur.History = &domain.HistoryWindow{First: 1, Last: int64(len(cur.Items))}
				m.Details[sid] = cur
				m.Snapshot.Sessions[0] = cur.Session
				a.refresh()
			})
		})
	}
	toggleGroup := func(delay time.Duration, open bool) {
		time.AfterFunc(delay, func() {
			mygo.RunOnMain(func() {
				if m != a.model || m.SessionID != sid {
					return
				}
				tl := a.toolTimeline(a.sessionByID(sid))
				if tl == nil || tl.runningGroup == "" {
					return
				}
				key := tl.runningGroup
				if open == tl.lastOpen[key] {
					return
				}
				tl.Toggle(key)
				if tl.motions == nil {
					tl.motions = make(map[string]*mobileToolDisclosure)
				}
				target := float32(0)
				if open {
					target = 1
				}
				from := 1 - target
				if prev := tl.motions[key]; prev != nil {
					from, _ = prev.position(time.Now())
				}
				dist := max(target-from, from-target)
				tl.motions[key] = &mobileToolDisclosure{
					from:     from,
					to:       target,
					start:    time.Now(),
					duration: time.Duration(float32(mobileToolDisclosureDuration) * dist),
					ease:     ui.EaseOut,
				}
				a.refresh()
			})
		})
	}

	// 1.2s: Running footer -> folded tool group (in-place handoff, stationary dot, gliding clock)
	step(1200*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items = append(d.Items, domain.Item{
			ID: "tool-1", TurnID: "turn-ind", Order: 2, ActivityOrder: 2, Kind: "tool",
			Presentation: "files", Name: "读取 internal/ui/indicator_motion.go", Status: "running",
		})
	})

	// 2.5s: 2 more tools arrive -> folded heading counts 1 -> 3 次工具调用
	step(2500*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items[1].Status = "completed"
		d.Items[1].Final = true
		d.Items = append(d.Items,
			domain.Item{
				ID: "tool-2", TurnID: "turn-ind", Order: 3, ActivityOrder: 3, Kind: "tool",
				Presentation: "files", Name: "读取 cmd/shioji-mobile/views_ios.go", Status: "completed", Final: true,
			},
			domain.Item{
				ID: "tool-3", TurnID: "turn-ind", Order: 4, ActivityOrder: 4, Kind: "tool",
				Presentation: "command", Name: "go test ./internal/conversationui/...", Status: "running",
			},
		)
	})

	// 3.5s: Expand live tool group -> single green dot glides down continuously (no 0.25 dead-zone)
	toggleGroup(3500*time.Millisecond, true)

	// 4.7s: Collapse live tool group -> glides smoothly back into heading
	toggleGroup(4700*time.Millisecond, false)

	// 5.6s -> 5.69s: Rapid mid-flight reverse (expand then immediately collapse, then re-expand at 6.3s)
	toggleGroup(5600*time.Millisecond, true)
	toggleGroup(5690*time.Millisecond, false)
	toggleGroup(6300*time.Millisecond, true)

	// 7.3s: Expanded tool group -> first prose arrival (continuous downward glide, single dot)
	step(7300*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items[3].Status = "completed"
		d.Items[3].Final = true
		d.Items = append(d.Items, domain.Item{
			ID: "a-1", TurnID: "turn-ind", Order: 5, ActivityOrder: 5, Kind: "assistant",
			Text: "已核对工具组展开与收折路径，继续检查上下文压缩与思考摘要交接。",
		})
	})

	// 8.7s: Standalone live compaction starts
	step(8700*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items[4].Final = true
		d.Items = append(d.Items, domain.Item{
			ID: "cmp-1", TurnID: "turn-ind", Order: 6, ActivityOrder: 6, Kind: "activity",
			Presentation: "compaction", Name: "正在压缩上下文", Status: "running",
		})
	})

	// 10.1s: Compaction settles + empty live reasoning starts below -> smooth downward glide
	step(10100*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items[5].Final = true
		d.Items[5].Status = "completed"
		d.Items[5].Name = "上下文已压缩"
		d.Items = append(d.Items, domain.Item{
			ID: "r-1", TurnID: "turn-ind", Order: 7, ActivityOrder: 7, Kind: "activity",
			Presentation: "reasoning", Name: "思考摘要", Status: "running",
		})
	})

	// 11.5s: Single-packet Final=true reasoning summary -> downward glide to footer (zero dual dots)
	step(11500*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items[6].Text = "单包直达的完整思考结论：两端共享归属状态机与布局后坐标，保证零双点、零空窗。"
		d.Items[6].Status = "completed"
		d.Items[6].Final = true
	})

	// 12.6s: Second folded tool group arrives
	step(12600*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items = append(d.Items, domain.Item{
			ID: "tool-4", TurnID: "turn-ind", Order: 8, ActivityOrder: 8, Kind: "tool",
			Presentation: "command", Name: "go test ./cmd/shioji-mobile", Status: "completed", Final: true,
		})
	})

	// 13.7s: Tall multiline prose (>160pt) arrives -> exact Frame 0 post-layout glide + "已完成" crossfade
	step(13700*time.Millisecond, func(d *domain.SessionDetail) {
		d.Items = append(d.Items, domain.Item{
			ID: "a-2", TurnID: "turn-ind", Order: 9, ActivityOrder: 9, Kind: "assistant",
			Text: strings.Repeat("多行最终回复说明：双端已统一使用共享状态机与 post-layout 坐标计算，在长正文下同样保持零跳变连续滑移。\n\n", 4),
		})
	})

	// 15.2s: Turn completes cleanly
	step(15200*time.Millisecond, func(d *domain.SessionDetail) {
		doneAt := time.Now()
		dur := doneAt.Sub(start).Milliseconds()
		d.Items[8].Final = true
		d.Turns[0].Status = domain.ExecutionCompleted
		d.Turns[0].CompletedAt = &doneAt
		d.Turns[0].DurationMS = &dur
		inTok, outTok, cacheTok := int64(3420), int64(810), int64(1920)
		d.Turns[0].InputTokens = &inTok
		d.Turns[0].OutputTokens = &outTok
		d.Turns[0].CachedInputTokens = &cacheTok
		d.Session.Status = domain.ExecutionCompleted
	})
}
