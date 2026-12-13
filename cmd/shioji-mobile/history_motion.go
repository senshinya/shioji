//go:build ios || android

package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const mobileHistoryRestartWait = 15 * time.Second

type mobileHistoryVisual struct {
	input                      domain.HistoryChange
	epoch                      string
	started                    time.Time
	confirmedAt                time.Time
	suffix                     map[string]bool
	originalTurns              map[string]bool
	preview                    domain.Item
	y                          float32
	placed, bound, bounded     bool
	sent, confirmed, handedOff bool
	dispatch                   func()
}

func (a *mobileApp) animateHistoryExit(parent *mygo.Window, session domain.Session, req *mobileHistoryRequest, in domain.HistoryChange, send func()) {
	if req.visual != nil && !req.visual.sent {
		return
	}
	detail := a.model.Details[session.ID]
	originalTurns := make(map[string]bool, len(detail.Turns))
	for _, turn := range detail.Turns {
		if turn.ID != "" {
			originalTurns[turn.ID] = true
		}
	}
	visual := &mobileHistoryVisual{
		input:         in,
		epoch:         a.model.ConnectionEpoch,
		suffix:        make(map[string]bool),
		originalTurns: originalTurns,
	}
	target := in.TurnID
	if in.Restart {
		for _, item := range detail.Items {
			if item.ID != in.ItemID {
				continue
			}
			target = item.TurnID
			item.Text, item.Status = in.Text, "dispatching"
			if refs := in.References; refs != nil {
				item.Attachments, item.Skills, item.ReferencePositions = refs.Attachments, refs.Skills, refs.ReferencePositions
			}
			visual.preview = item
			break
		}
	}
	order := int64(-1)
	for _, turn := range detail.Turns {
		if turn.ID == target || target == "" && !in.Restart && turn.Status == domain.ExecutionCompleted {
			order = max(order, turn.Order)
		}
	}
	for _, turn := range detail.Turns {
		visual.suffix[turn.ID] = order >= 0 && (turn.Order > order || in.Restart && turn.Order == order)
	}
	visual.y, visual.placed = req.anchorY, req.hasAnchor
	req.visual, req.err = visual, ""
	model, epoch := a.model, a.model.ConnectionEpoch
	delay := conversationui.HistoryForkFadeDuration
	if in.Restart {
		delay = conversationui.HistoryShatterDuration + conversationui.HistoryCollapseDuration
	}
	if a.reduceConversationMotion {
		delay = 0
	}
	dispatch := func() {
		visual.dispatch = nil
		if req.visual != visual || a.model != model || model.ConnectionEpoch != epoch || !a.visibleLinkSource(parent, session) ||
			!a.historyActionAvailable(a.sessionByID(session.ID)) || a.sessionByID(session.ID).Revision != in.Revision ||
			in.Restart && model.HistoryEdits[session.ID].ItemID != in.ItemID {
			if req.visual == visual {
				req.visual = nil
			}
			a.refresh()
			return
		}
		visual.sent = true
		send()
	}
	if delay == 0 {
		dispatch()
	} else {
		visual.dispatch = dispatch
		a.refresh()
	}
}

func (a *mobileApp) activeHistoryVisual(sid string) *mobileHistoryVisual {
	req := a.historyRequests[a.model.WorkKey(sid, "")]
	if req == nil {
		return nil
	}
	return req.visual
}

func (a *mobileApp) historyVisualDetail(detail domain.SessionDetail, sid string) (domain.SessionDetail, *mobileHistoryVisual) {
	req := a.historyRequests[a.model.WorkKey(sid, "")]
	if req == nil || req.visual == nil {
		return detail, nil
	}
	visual := req.visual
	if req.err != "" || (visual.epoch != "" && a.model.ConnectionEpoch != visual.epoch) ||
		(visual.sent && !visual.input.Restart && !req.busy && a.model.HistoryActions[sid].OperationID == "") ||
		(visual.sent && visual.input.Restart && !req.busy && !visual.confirmed && a.model.HistoryActions[sid].OperationID == "") {
		req.visual = nil
		return detail, nil
	}
	if !visual.input.Restart || visual.preview.ID == "" {
		return detail, visual
	}
	for i, item := range detail.Items {
		if item.ID == "input:"+visual.input.OperationID {
			if item.Status == "failed" {
				req.visual = nil
				return detail, nil
			}
			return detail, visual
		}
		if item.ID == visual.preview.ID {
			detail.Items = slices.Clone(detail.Items)
			detail.Items[i] = visual.preview
			return detail, visual
		}
	}
	detail.Items = append(slices.Clone(detail.Items), visual.preview)
	return detail, visual
}

func (m *mobileHistoryVisual) hasNewTurn(detail domain.SessionDetail) bool {
	if m == nil || !m.input.Restart || !m.sent || m.originalTurns == nil {
		return false
	}
	for _, turn := range detail.Turns {
		if turn.ID == "" || m.originalTurns[turn.ID] {
			continue
		}
		for _, item := range detail.Items {
			if item.TurnID == turn.ID && !domain.HistorySpacer(item) {
				return true
			}
		}
	}
	return false
}

func (m *mobileHistoryVisual) showRunning(now time.Time, reduced bool) bool {
	if m == nil || !m.input.Restart {
		return false
	}
	if reduced || m.sent {
		return true
	}
	return !m.started.IsZero() && now.Sub(m.started) >= conversationui.HistoryShatterDuration
}

func (m *mobileHistoryVisual) rowExits(row mobileclient.TranscriptRow, items []domain.Item) bool {
	if row.Footer != "" {
		return m.suffix[row.Footer]
	}
	item := items[row.First]
	return item.ID != m.input.ItemID && item.ID != "input:"+m.input.OperationID && m.suffix[item.TurnID]
}

func (m *mobileHistoryVisual) paint(e ui.Element, key string, frame conversationui.HistoryExitFrame) {
	c := ui.Current()
	e.IgnoreInput(true).AccessHidden(true)
	e.Style(s.Opacity(frame.Opacity))
	if frame.Shatter > 0 {
		scale := max(float32(1), ui.Untrack(c.Zoom))
		if bounds := e.Bounds(); bounds.W > 0 && bounds.H > 0 && !conversationui.HistoryShatterFits(bounds.W, bounds.H, scale) {
			e.Style(s.Opacity(frame.Opacity * (1 - ui.EaseOut(max(0, min(1, frame.Shatter))))))
			return
		}
		e.Effect(conversationui.HistoryShatter(frame.Shatter, key))
	}
}

type mobileForkPosition struct {
	session, thread, turn string
	y                     float32
}

var mobileHistoryBubbleMotion = ui.Animate(&ui.Transition{
	Animation: ui.Animation{Duration: 280 * time.Millisecond, Ease: mobileComposerMotionEase},
	Size:      true,
	Colors:    true,
	Position:  true,
})

func mobileHistoryMessageHeight(editing, restarting bool, render func(bool), list ...*mobileTranscriptList) {
	mobileHistoryMessageHeightReactive(
		func() bool { return editing },
		func() bool { return restarting },
		render,
		list...,
	)
}

func mobileHistoryMessageHeightReactive(editing, restarting func() bool, render func(bool), list ...*mobileTranscriptList) {
	active := ui.NewMemo(func() bool {
		return (editing != nil && editing()) || (restarting != nil && restarting())
	})
	animating := ui.NewSignal(active.Peek())
	ui.Watch(active.Get, func(next, _ bool) {
		if next {
			animating.Set(true)
		}
	})
	wrapper := ui.Column().Key("history-message-height").Style(
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			if animating.Get() {
				// Keep the ordinary send's lifted text free of an editor clip when inactive,
				// while preserving the exact same natural-content parent tree across toggles.
				return s.Overflow(s.Clip)
			}
			return s.Of()
		}),
	)
	anim := ui.Animation{Duration: 280 * time.Millisecond, Ease: ui.EaseOut}
	h := conversationui.AnimatedContentHeightWith(wrapper, func() bool { return true }, true, func() *ui.Animation {
		if animating.Get() {
			return &anim
		}
		return nil
	}, func() {
		ui.DynamicOn(active.Get, render)
	})
	ui.Watch(func() bool {
		return !active.Get() && !h.Pending()
	}, func(settled, _ bool) {
		if settled && animating.Peek() {
			animating.Set(false)
		}
	})
	h.OnDelta(func(delta float32) {
		if delta != 0 && len(list) > 0 && list[0] != nil {
			list[0].ClearFollowAnimation()
		}
	})
}
