package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func (v *View) persistenceModel() *app.Model {
	if v.parent != nil {
		return v.parent.Model
	}
	return v.Model
}

func (v *View) splitRoot() *View {
	if v.parent != nil {
		return v.parent
	}
	return v
}

func (v *View) focusedView() *View {
	if v.Model.FocusSecondary && v.secondary != nil && v.Model.SecondarySessionID != "" && v.secondary.Model.SessionID == v.Model.SecondarySessionID {
		return v.secondary
	}
	return v
}

func (v *View) openParallel(id string) {
	root := v.splitRoot()
	root.closeSchedulePage()
	if root.archive != nil {
		root.archive.open = false
		root.archive.viewing = ""
	}
	m := root.Model
	if id == m.SessionID {
		m.FocusSecondary = false
		root.Sync()
		return
	}
	if id != m.SecondarySessionID && root.secondary != nil {
		if state := root.secondary.lists[id]; state != nil {
			state.ScrollToEnd()
		}
	}
	m.SecondarySessionID = id
	m.SecondaryWorkspaceID = ""
	for _, s := range m.Snapshot.Sessions {
		if s.ID == id {
			m.SecondaryWorkspaceID = s.WorkspaceID
			break
		}
	}
	root.setSecondaryFocus(true)
	root.prepareSecondary()
	if root.secondary != nil && root.secondary.Model.SessionID == id {
		root.secondary.focusComposer = true
	}
	m.FoldToolHistory[id] = true
	root.readCompletedReply(id)
	root.syncNavHistory()
	root.Sync()
}

func (v *View) closeParallel() {
	root := v.splitRoot()
	if root.secondary != nil {
		root.secondary.closeConversationFindFor(root.Model.SecondarySessionID)
		root.secondary.sessionLoad = nil
	}
	root.Model.SecondarySessionID = ""
	root.setSecondaryFocus(false)
	root.focusComposer = true
	root.Sync()
}

func (v *View) navigateSession(id, workspace string) {
	root := v.splitRoot()
	root.closeSchedulePage()
	if root.archive != nil {
		root.archive.open = false
		root.archive.viewing = ""
	}
	m := root.Model
	current, currentWorkspace := m.SessionID, m.WorkspaceID
	if m.FocusSecondary && m.SecondarySessionID != "" {
		current, currentWorkspace = m.SecondarySessionID, m.SecondaryWorkspaceID
	}
	if current != "" && current != id {
		root.focusedView().closeConversationFindFor(current)
		root.focusedView().cancelPagedHistory()
		root.previousSession, root.previousWorkspace = current, currentWorkspace
	}
	root.workspaceEditor = nil
	root.skillReturn = nil
	root.devices = false
	if id == m.SessionID {
		m.FocusSecondary = false
	} else if id == m.SecondarySessionID {
		m.FocusSecondary = true
	} else if m.FocusSecondary && m.SecondarySessionID != "" {
		m.SecondarySessionID = id
		m.SecondaryWorkspaceID = workspace
		if r := m.HistoryReads[id]; r != nil && !r.Pending && r.Error != "" {
			delete(m.HistoryReads, id)
		}
		root.prepareSecondary()
	} else {
		m.SessionID = id
		m.WorkspaceID = workspace
		m.RefreshDevices()
		if r := m.HistoryReads[id]; r != nil && !r.Pending && r.Error != "" {
			delete(m.HistoryReads, id)
		}
	}
	m.FoldToolHistory[id] = true
	root.readCompletedReply(id)
	root.syncNavHistory()
	root.Sync()
}

func (v *View) prepareSecondary() {
	m := v.Model
	if v.secondary != nil && v.secondary.Model.SessionID != m.SecondarySessionID {
		v.secondary.closeConversationFindFor(v.secondary.Model.SessionID)
		v.secondary.cancelFileLink()
		v.secondary.closeMarkdownImages()
		v.secondary.cancelPagedHistory()
	}
	if m.SecondarySessionID == m.SessionID {
		m.SecondarySessionID = ""
		m.FocusSecondary = false
	}
	if m.SessionID == "" || v.devices || v.workspaceEditor != nil || m.SecondarySessionID == "" {
		return
	}
	var session domain.Session
	for _, s := range m.Snapshot.Sessions {
		if s.ID == m.SecondarySessionID {
			session = s
			break
		}
	}
	if session.ID == "" {
		return
	}
	m.SecondaryWorkspaceID = session.WorkspaceID // A disconnected device may not have supplied its catalog yet.
	if v.secondary == nil {
		clone := *m
		clone.Error = "" // Operation errors belong to the pane that produced them.
		v.secondary = New(&clone, v.Controller, "")
		v.secondary.parent = v
		v.secondary.historyBusy = v.historyBusy
		v.secondary.historyInFlight = v.historyInFlight
		v.secondary.historyChecked = v.historyChecked
		v.secondary.historyForked = v.historyForked
		v.secondary.StatePath = v.StatePath
		v.secondary.Saver = v.Saver
		v.secondary.attachmentStore = v.staging()
	}
	pane := v.secondary
	if pane.Model.SessionID != session.ID {
		if state := pane.lists[session.ID]; state != nil {
			state.ScrollToEnd()
		}
	}
	previousError := pane.Model.Error
	*pane.Model = *m
	pane.Model.SessionID = session.ID
	pane.Model.WorkspaceID = session.WorkspaceID
	pane.Model.RefreshDevices()
	pane.Model.Error = previousError
	pane.frameTime, pane.reduceMotion = v.frameTime, v.reduceMotion
	pane.md.Theme = v.md.Theme
	pane.syncQueuedMotions()
	pane.syncHomeSend()
	pane.syncSendMotion()
	pane.syncSessionEntry()
	pane.syncReplyStreams(m.Details[session.ID])
	pane.requestGit(false)
	pane.Sync()
}

func (v *View) parallelConversation(t *n.Theme, availableWidth func() float32) {
	c := n.Current()
	sig := v.signals()
	size := c.Size()

	isWide := func() bool {
		return size.Get().Width >= 1180 && availableWidth() >= 2*inspectorMinConversationWidth
	}

	layout := n.Row().Key("conversation-layout").Style(style.Width(style.Fill), style.Height(style.Fill))
	layout.Children(func() {
		showPrimary := func() bool {
			return isWide() || !sig.focusSecondary.Get() || sig.secondarySessionID.Get() == ""
		}
		showSecondary := func() bool {
			return sig.secondarySessionID.Get() != "" && (isWide() || sig.focusSecondary.Get())
		}

		n.Show(showPrimary, func() {
			left := n.Column().Key("primary-conversation").
				Style(
					style.Height(style.Fill),
					style.Grow(1),
					style.MinWidth(0),
					style.Overflow(style.Clip),
					fadeStyle(200*time.Millisecond),
				).
				Label("左侧会话")

			focusPrimary := func() {
				if v.Model.FocusSecondary {
					v.Model.FocusSecondary = false
					v.Sync()
				}
			}
			left.OnPressInside(focusPrimary)
			n.Watch(left.FocusWithin, func(in, _ bool) {
				if in {
					focusPrimary()
				}
			})

			left.Children(func() {
				v.conversation(t, func() bool {
					return !isWide() && sig.secondarySessionID.Get() != ""
				})
			})
		})

		n.Show(showSecondary, func() {
			wideNow := n.Untrack(isWide)
			motionAttr := fadeStyle(200 * time.Millisecond)
			if wideNow {
				w := layout.Bounds().W / 2
				if w <= 0 {
					w = max(320, n.Untrack(availableWidth)/2)
				}
				motionAttr = columnMotionStyle(w)
			}
			col := n.Column().Key("secondary-conversation").
				Style(
					style.Height(style.Fill),
					style.Grow(1),
					style.MinWidth(0),
					style.Overflow(style.Clip),
					style.Dynamic(func() style.Attr {
						if isWide() {
							return style.BorderWidth(style.Pad(0, 0, 0, 1))
						}
						return style.BorderWidth(0)
					}),
					style.BorderColor(style.Palette.Border),
					motionAttr,
				).
				Label("右侧会话")

			focusSecondary := func() {
				if v.Model.SecondarySessionID != "" && !v.Model.FocusSecondary {
					v.Model.FocusSecondary = true
					v.Sync()
				}
			}
			col.OnPressInside(focusSecondary)
			n.Watch(col.FocusWithin, func(in, _ bool) {
				if in {
					focusSecondary()
				}
			})

			col.Children(func() {
				n.DynamicOn(func() bool {
					secID := sig.secondarySessionID.Get()
					if secID == "" {
						return false
					}
					v.prepareSecondary()
					return v.secondary != nil && v.secondary.Model.SessionID == secID
				}, func(available bool) {
					if available && v.secondary != nil {
						pane := v.secondary
						pane.bindMarkdownLinks(&pane.md)
						pane.conversation(t, func() bool { return !isWide() })
						n.DynamicOn(c.Theme, func(th *n.Theme) {
							pane.managementDialogs(th)
							pane.fileLinkDialog(th)
							pane.attachmentDialog(th)
							pane.selectionQuoteOverlay(th)
						})
						n.Watch(func() [2]uint64 {
							return [2]uint64{pane.signals().overlayRev.Get(), pane.signals().devicesRev.Get()}
						}, func(_, _ [2]uint64) {
							if pane.devices {
								v.deviceSelected = pane.deviceSelected
								v.deviceList = pane.deviceList
								v.devices = true
								pane.devices = false
								v.Sync()
							}
							if pane.workspaceEditor != nil {
								v.workspaceEditor = pane.workspaceEditor
								pane.workspaceEditor = nil
								v.Sync()
							}
						})
					} else {
						v.secondaryPlaceholder(t, func() bool { return !isWide() })
					}
				})
			})
		})
	})
}

func (v *View) updateVisibleSessions() {
	if v.Controller == nil {
		return
	}
	byDevice := map[string][]string{"local": {}}
	for _, connection := range v.Model.Connections {
		byDevice[connection.ID] = nil
	}
	showConversations := !v.devices && v.workspaceEditor == nil && v.Model.SessionID != "" &&
		!v.schedulePageOpen() && (v.archive == nil || !v.archive.open)
	for _, id := range []string{v.Model.SessionID, v.Model.SecondarySessionID} {
		if id == "" || !showConversations {
			continue
		}
		for _, s := range v.Model.Snapshot.Sessions {
			if s.ID == id {
				key := v.Model.WorkspaceConnection(s.WorkspaceID)
				if key != "" {
					byDevice[key] = append(byDevice[key], id)
				}
			}
		}
	}
	if v.Model.SecondarySessionID != "" && showConversations {
		found := false
		for _, ids := range byDevice {
			for _, id := range ids {
				found = found || id == v.Model.SecondarySessionID
			}
		}
		if !found {
			if key := v.Model.WorkspaceConnection(v.Model.SecondaryWorkspaceID); key != "" {
				byDevice[key] = append(byDevice[key], v.Model.SecondarySessionID)
			}
		}
	}
	if v.visibleSessions == nil {
		v.visibleSessions = map[string]string{}
	}
	for key, ids := range byDevice {
		signature := strings.Join(ids, "/")
		if state := v.Model.DeviceStates[key]; state != nil {
			signature += "@" + state.ConnectionEpoch
		}
		if old, ok := v.visibleSessions[key]; ok && old == signature {
			continue
		}
		if v.Controller.Do(app.Job{ConnectionID: key, Method: "$visible", Input: ids}) {
			v.visibleSessions[key] = signature
		}
	}
}

func (v *View) composerLabel() string {
	if v.parent != nil {
		return "右侧会话输入"
	}
	return "消息输入"
}

func (v *View) focusedSessionID() string {
	if v.Model.FocusSecondary && v.Model.SecondarySessionID != "" {
		return v.Model.SecondarySessionID
	}
	return v.Model.SessionID
}

func (v *View) sessionOutputAnimating(id string) bool {
	if v.Model.SessionID == id && v.visibleOutputAnimating() {
		return true
	}
	return v.secondary != nil && v.Model.SecondarySessionID == id && v.secondary.visibleOutputAnimating()
}

func (v *View) pruneHistoryCaches() {
	m := v.Model
	m.PruneHistoryCache(m.SessionID, m.SecondarySessionID)
	for _, pane := range []*View{v, v.secondary} {
		if pane == nil {
			continue
		}
		for id := range pane.lists {
			if d, ok := m.Details[id]; (!ok || len(d.Items) == 0) && id != m.SessionID && id != m.SecondarySessionID {
				delete(pane.lists, id)
			}
		}
		for id := range pane.changes {
			if _, ok := m.Details[id]; !ok {
				delete(pane.changes, id)
			}
		}
	}
}

func (v *View) secondaryPlaceholder(_ *n.Theme, switchPane func() bool) {
	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Height(mainToolbarHeight), style.Padding(mainWindowTopInset, 18, mainToolbarBottomInset, 18), style.Align(style.Center)).Children(func() {
			n.Text("正在打开会话").Style(style.FontSize(13), style.Grow(1))
			n.Show(switchPane, func() {
				v.parallelSwitch(false)
			})
			iconButton(queueRemoveIcon, "关闭并排会话").OnClick(func() {
				v.closeParallel()
			})
		})
		n.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
			n.Text("等待所属设备的会话信息").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			key := v.Model.WorkspaceConnection(v.Model.SecondaryWorkspaceID)
			ghost("重试").Disabled(v.Controller == nil || key == "").OnClick(func() {
				v.Controller.Do(app.Job{ConnectionID: key, Method: "$reconnect"})
				v.Sync()
			})
		})
	})
}

func (v *View) parallelSwitch(toRight bool) {
	label := "切换到左侧会话"
	if toRight {
		label = "切换到右侧会话"
	}
	iconButton(diffSwapIcon, label).OnClick(func() {
		v.setSecondaryFocus(toRight)
	})
}

func (v *View) setSecondaryFocus(secondary bool) {
	root := v.splitRoot()
	root.Model.FocusSecondary = secondary
	root.paneFocusVersion++
	root.Sync()
}
