package ui

import (
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"slices"
	"strings"
	"time"
)

type requestActionState struct {
	epoch    string
	revision int64
	busy     bool
	decision string
	err      string
	retireAt time.Time
}

func (v *View) requestAction(r domain.PendingRequest) *requestActionState {
	if v.requestActionsState == nil {
		v.requestActionsState = map[app.WorkKey]*requestActionState{}
	}
	key := v.Model.WorkKey(r.SessionID, r.ID)
	s := v.requestActionsState[key]
	if s == nil || s.epoch != v.Model.ConnectionEpoch || s.revision != r.Revision {
		s = &requestActionState{epoch: v.Model.ConnectionEpoch, revision: r.Revision}
		v.requestActionsState[key] = s
	}
	return s
}
func (v *View) requestWork(id string) domain.WorkActivity {
	for _, w := range v.Model.Details[v.Model.SessionID].Works {
		if w.ID == id {
			return w
		}
	}
	if cached, ok := v.Model.WorkDetails[v.Model.WorkKey(v.Model.SessionID, id)]; ok && cached.Work.ID == id {
		return cached.Work
	}
	return domain.WorkActivity{ID: id, Kind: "agent", Title: "子 Agent", State: "unknown"}
}
func (v *View) pendingWorkRequest(w domain.WorkActivity) *domain.PendingRequest {
	if !v.Model.Connected || w.State == "unknown" || w.State == "stopped" || w.State == "failed" {
		return nil
	}
	for _, r := range v.Model.Details[v.Model.SessionID].Requests {
		if !r.AutoApproving && r.WorkID == w.ID && r.State.AwaitingResolution() {
			return &r
		}
	}
	return nil
}
func (v *View) workLabel(w domain.WorkActivity) string {
	if r := v.pendingWorkRequest(w); r != nil {
		if r.Kind == "approval" || r.Kind == "permissions" {
			return "等待授权"
		}
		return "等待回答"
	}
	return workStateLabel(w)
}
func (v *View) openRequestWork(r domain.PendingRequest) {
	if r.WorkID == "" {
		return
	}
	m := v.Model
	m.Inspectors[m.SessionID] = true
	state := v.changesFor(m.SessionID)
	groups := m.InspectorLayout.Groups
	if len(groups) == 0 {
		groups = state.WorkGroups
	}
	if len(groups) == 0 {
		groups = workDockGroups(m.InspectorLayout, false, m.Details[m.SessionID].Plan != nil)
	}
	groups = app.CloneInspectorGroups(groups)
	for i := range groups {
		if slices.Contains(groups[i].Views, "agents") {
			groups[i].Selected = "agents"
		}
	}
	m.InspectorLayout.Groups = groups
	state.WorkGroups = app.CloneInspectorGroups(groups)
	p := v.workPanel("agents")
	p.selected = r.WorkID
	p.requested = r.WorkID
	v.readSessionWork(v.requestWork(r.WorkID), p.detail(r.WorkID), true)
	v.bump(v.signals().inspectorRev, v.signals().requestsRev)
}
func (v *View) requestOrigin(t *n.Theme, r domain.PendingRequest) {
	v.requestOriginDyn(t, func() domain.PendingRequest { return r })
}
func (v *View) requestOriginDyn(t *n.Theme, reqFn func() domain.PendingRequest) {
	initReq := reqFn()
	savedReq := initReq
	const iconSize float32 = 12
	measureWidth := func(r domain.PendingRequest) (string, float32) {
		if r.WorkID == "" {
			return "", 0
		}
		title := v.requestWork(r.WorkID).Title
		textWidth := n.ShapeText(title, style.Of(style.Font(t.Font), style.FontSize(11), style.FontWeight(400)), 0).Width
		return title, min(float32(180), textWidth+8+5+iconSize)
	}
	initTitle, initContentWidth := measureWidth(initReq)
	initTarget := float32(0)
	if initReq.WorkID != "" {
		initTarget = initContentWidth
	}
	widthAnim := n.NewAnimated(initTarget, motionAnimation(180*time.Millisecond))
	titleSig := n.NewSignal(initTitle)
	contentWidthSig := n.NewSignal(initContentWidth)
	hasWorkSig := n.NewSignal(initReq.WorkID != "")

	n.Watch(func() string { return reqFn().WorkID }, func(workID, _ string) {
		r := reqFn()
		if workID != "" {
			savedReq = r
			title, cw := measureWidth(r)
			titleSig.Set(title)
			contentWidthSig.Set(cw)
			hasWorkSig.Set(true)
			widthAnim.Animate(cw, motionAnimation(180*time.Millisecond))
		} else {
			hasWorkSig.Set(false)
			widthAnim.Animate(0, motionAnimation(180*time.Millisecond))
		}
	})

	slot := n.Column().Key("request-origin-slot").Style(
		style.MinWidth(0),
		style.MaxWidth(180),
		style.Shrink(1),
		style.Height(24),
		style.Width(func() style.Length { return style.Px(widthAnim.Get()) }),
		style.Overflow(style.Clip),
	).Label("请求来源区域")
	slot.Children(func() {
		n.Show(func() bool { return titleSig.Get() != "" }, func() {
			inactive := func() bool { return !hasWorkSig.Get() }
			button := n.ButtonBase().Key("request-origin").
				IgnoreInput(inactive).
				AccessHidden(inactive).
				Style(
					style.Width(func() style.Length { return style.Px(contentWidthSig.Get()) }),
					style.Height(24),
					style.MinWidth(0),
					style.NoShrink(true),
					style.Padding(0, 4, 0, 4),
					textHoverStyle(style.Palette.TextMuted),
				).
				Label(func() string { return "查看来源：" + titleSig.Get() }).
				OnClick(func() {
					if hasWorkSig.Peek() && savedReq.WorkID != "" {
						v.openRequestWork(savedReq)
					}
				})
			button.Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Gap(5), style.MinWidth(0), style.Align(style.Baseline)).Children(func() {
					n.Text(titleSig.Get).Style(
						style.SingleLine(true),
						style.MinWidth(0),
						style.Grow(1),
						style.FontSize(11),
						style.FontWeight(400),
						style.FixedLineHeight(20),
					).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)}).TooltipTruncated()
					inlineSymbol(referenceExternalIcon, titleSig.Peek(), n.Font{Family: t.Font, Size: 11, Weight: 400}, iconSize, t.TextMuted)
				})
			})
		})
	})
}
func (v *View) requestSource(t *n.Theme, item domain.Item, child bool, stream *replyStream) {
	sig := v.signals()
	row := n.Column().Key("request-source").Style(style.Width(style.Fill), style.MinWidth(0))
	statusKey := v.Model.DraftKey() + "/" + item.ID
	if child {
		statusKey += "/child"
	}
	if item.Status == "answered" && item.Presentation == "questions" && len(item.Parts) > 0 {
		progress := v.requestStatusProgress(statusKey, func() string { return "answered-question" })
		row.Children(func() { v.answeredQuestion(t, item, child, progress) })
		return
	}
	label := item.Text
	if !child && item.WorkID != "" {
		label = v.requestWork(item.WorkID).Title + " · " + label
	}
	icon := transcriptQuestionIcon
	if item.Presentation == "approval" || item.Presentation == "permissions" {
		icon = transcriptShieldIcon
	}
	checking := false
	status := item.Status
	for _, r := range v.Model.Details[v.Model.SessionID].Requests {
		if item.ID != "request:"+r.ID {
			continue
		}
		if r.Kind == "approval" || r.Kind == "permissions" {
			icon = transcriptShieldIcon
		}
		if status == "pending" || status == "submitting" {
			busy := v.requestAction(r).busy
			if busy && status == "pending" {
				status = "submitting"
			}
			checking = r.Kind == "questions" && status == "submitting" && (!v.Model.Connected || !busy)
		}
		break
	}
	var suffix string
	var details []domain.ContentPart
	switch status {
	case "answered":
		suffix = "· 已处理"
		if (item.Presentation == "approval" || item.Presentation == "permissions") && len(item.Parts) > 0 {
			if decision := strings.TrimSpace(item.Parts[0].Text); decision != "" {
				suffix = "· " + decision
			}
			details = item.Parts[1:]
		}
	case "resolved":
		suffix = "· 已结束"
	case "invalidated":
		suffix = "· 已失效"
	case "submitting":
		if checking {
			suffix = "· 待核对"
		} else {
			suffix = "· 提交中"
		}
	}
	active := status == "pending" || status == "submitting"
	detailKey := "request-decision:" + v.Model.DraftKey() + "/" + item.ID
	if child {
		detailKey += "/child"
	}
	showDetails := len(details) > 0
	expandedSig := n.NewSignal(showDetails && v.Model.Collapsed[detailKey])
	name := label
	if suffix != "" {
		name += " " + suffix
	}
	if child {
		name = "子 Agent 请求来源：" + name
	}
	progress := v.requestStatusProgress(statusKey, func() string { return suffix })
	row.Children(func() {
		var source n.Element
		if active {
			source = control().Style(style.AlignSelf(style.Start), style.MinHeight(20), style.Justify(style.Start)).Label(name)
		} else if showDetails {
			source = control().Style(style.AlignSelf(style.Start), style.MinHeight(20), style.Justify(style.Start)).Label(name).Expanded(expandedSig.Get)
		} else {
			source = n.Row().Key("source-record").Style(style.Width(style.Fill), style.MinHeight(20)).Label(name)
		}
		source.Children(func() {
			n.Row().Style(style.Gap(toolSummaryGap), style.Align(style.Baseline)).Children(func() {
				font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
				transcriptSymbol(icon, label, font, subtle(t))
				n.Row().Key("source-title").Style(style.MinWidth(0), style.Gap(3), style.Align(style.Baseline)).Children(func() {
					v.requestSourceLabel(t, label, stream)
					if suffix != "" {
						text := n.Text(suffix).Key("status").Style(style.SingleLine(true), style.NoShrink(true), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
						requestStatusText(text, progress)
					}
				})
				if active {
					inlineSymbol(transcriptChevron, label, font, 14, subtle(t), -90).Style(fadeStyle(180 * time.Millisecond))
				} else if showDetails {
					inlineSymbolRotated(transcriptChevron, label, font, 14, subtle(t), motionAnimation(180*time.Millisecond), func() float32 {
						if expandedSig.Get() {
							return 0
						}
						return -90
					})
				}
			})
		})
		source.OnClick(func() {
			if active {
				v.openSourceRequest(item)
			} else if showDetails {
				next := !expandedSig.Peek()
				if next {
					v.Model.SetCollapsed(detailKey, true)
				} else {
					v.Model.ForgetCollapsed(detailKey)
				}
				expandedSig.Set(next)
				v.bump(sig.requestsRev)
			}
		})
		n.Show(expandedSig.Get, func() {
			requestReceiptDetails(t, details)
		})
	})
}
func (v *View) workRequestLink(t *n.Theme, w domain.WorkActivity) {
	r := v.pendingWorkRequest(w)
	if r == nil {
		return
	}
	label := v.workLabel(w)
	button := n.ButtonBase().Key("work-request:"+r.ID).Style(
		style.Height(20),
		style.NoShrink(true),
		textHoverStyle(style.Palette.TextMuted),
		liftFadeStyle(180*time.Millisecond, 140*time.Millisecond, 4, 4),
	).Label("处理子 Agent 请求：" + w.Title)
	button.Children(func() {
		n.Text(label).Style(style.FontSize(transcriptCaptionSize), style.FontWeight(400), style.FixedLineHeight(20)).ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
	})
	button.OnClick(func() {
		v.openSourceRequest(domain.Item{ID: "request:" + r.ID})
	})
}
func (v *View) pruneRequestActions(detail domain.SessionDetail) {
	for key := range v.requestActionsState {
		if key.DeviceID != v.Model.Snapshot.DeviceID || key.SessionID != detail.Session.ID {
			continue
		}
		live := false
		for _, r := range detail.Requests {
			if r.ID == key.ID && r.State.AwaitingResolution() {
				live = true
				break
			}
		}
		state := v.requestActionsState[key]
		if live {
			state.retireAt = time.Time{}
		} else if state.retireAt.IsZero() {
			// The card and its last page may still be moving out.
			state.retireAt = v.frameTime.Add(400 * time.Millisecond)
		} else if !v.frameTime.Before(state.retireAt) {
			delete(v.requestActionsState, key)
		}
	}
}

// Each open child detail owns a bounded presentation clock. Historical reads
// seed it settled; a live receipt gates only its own later output.
func (u *workDetailUI) syncStreams(d domain.WorkDetail, epoch string) {
	c := n.Current()
	reset := u.streams == nil || u.streamEpoch != epoch
	if reset {
		u.streams = map[string]*replyStream{}
		u.streamEpoch = epoch
		u.latestOrder = 0
	}
	known := map[string]bool{}
	var receiptUntil time.Time
	for _, entry := range d.Items {
		item := entry.Item
		known[item.ID] = true
		stream := u.streams[item.ID]
		if stream == nil {
			live := !reset && (item.Order == 0 || item.Order > u.latestOrder) || reset && u.phase == workReading && !u.hydrated && entry.Revision > u.readSequence
			stream = &replyStream{text: item.Text, phase: replyPhaseFor(live, live), changedAt: c.Now()}
			if live && item.Kind == "assistant" {
				stream.revealAfter = receiptUntil
			}
			u.streams[item.ID] = stream
		} else if stream.text != item.Text {
			stream.replace(strings.HasPrefix(item.Text, stream.text))
			stream.text = item.Text
			stream.changedAt = c.Now()
		}
		if item.Kind == "request_result" && stream.live() {
			receiptUntil = stream.changedAt.Add(receiptEntranceDuration)
		}
	}
	for _, entry := range d.Items {
		u.latestOrder = max(u.latestOrder, entry.Item.Order)
	}
	for id := range u.streams {
		if !known[id] {
			delete(u.streams, id)
		}
	}
}

// Source links use the same baseline metrics as the existing file-reference UI.
var referenceExternalIcon = svg("M10.5 3.5h6v6M16.5 3.5l-8 8M7.5 4.5h-4v12h12v-4")

// Snapshot hydration is history. Keep only increments actually observed on the
// client after this read started live, including those merged across the read.
func (u *workDetailUI) seedHistory(d domain.WorkDetail, observed map[string]bool, epoch string) {
	if u.streams == nil {
		u.streams = map[string]*replyStream{}
	}
	u.streamEpoch = epoch
	u.latestOrder = 0
	for _, entry := range d.Items {
		item := entry.Item
		if observed[item.ID] {
			continue
		}
		u.streams[item.ID] = &replyStream{text: item.Text, phase: replyHistorical}
		u.latestOrder = max(u.latestOrder, item.Order)
	}
}
