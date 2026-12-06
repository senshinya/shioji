package main

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	padTopBarHeight float32 = 48

	padRouteSessions = ""
	padRouteDevices  = "devices"

	padInspectorChanges    = "changes"
	padInspectorTasks      = "tasks"
	padInspectorAgents     = "agents"
	padInspectorBackground = "background"

	padDeviceFocus     = "__focus__"
	padDeviceTailnet   = "__tailnet__"
	padDeviceSchedules = "__schedules__"
	padDeviceForwards  = "__forwards__"

	padSettingsAppearance    = "appearance"
	padSettingsConnections   = "connections"
	padSettingsNotifications = "notifications"
	padSettingsShortcuts     = "shortcuts"
	padSettingsStorage       = "storage"
	padSettingsAbout         = "about"
)

// padLayoutState holds iPadOS Regular-width (Scheme A) layout state.
// Compact-width iPad and iPhone never read or mutate these fields.
type padLayoutState struct {
	padRoute             string
	padSettingsPage      *mygo.Window
	padSettingsSection   string
	padSettingsQuery     string
	padSelectedDeviceID  string
	padDeviceQuery       string
	padInspectorOpen     bool
	padInspectorTab      string
	padInspectorWidth    float32
	padInspectorDragging bool
	padSceneWidth        float32
	padSidebarVisible    bool
	padSidebarAutoHidden bool
}

func padBarHeight(c *ui.Context) float32 {
	return max(padTopBarHeight, mobileHeaderSize(c))
}

func (a *mobileApp) activeDraftWindow() *mygo.Window {
	if a.draftPage != nil {
		return a.draftPage
	}
	if a.wide && a.padRoute == padRouteSessions && a.focusDevice().model.SessionID == "" {
		return a.detail
	}
	return nil
}

func (a *mobileApp) padHasSecondaryPane() bool {
	root := a.splitRoot()
	left := root.focusDevice()
	hasParallel := root.parallelDevice != nil || (left.parallel != "" && left.parallel != left.model.SessionID)
	hasInspector := root.padInspectorOpen || left.currentSplitReview().state != nil
	return hasParallel || hasInspector
}

func (a *mobileApp) syncPadSidebarForDetail() {
	root := a.splitRoot()
	if !root.wide {
		return
	}
	needsRoom := root.padRoute == padRouteSessions && root.padHasSecondaryPane()
	if needsRoom {
		if mobileclient.PadShouldAutoHideSidebar(root.padSceneWidth) && root.padSidebarVisible {
			root.padSidebarAutoHidden = true
			root.callUIKit("hideSidebar", nil, nil)
		}
		return
	}
	if root.padSidebarAutoHidden {
		root.padSidebarAutoHidden = false
		root.callUIKit("showSidebar", nil, nil)
	}
}

func (a *mobileApp) ensurePadInspectorReview() splitReview {
	root := a.splitRoot()
	left := root.focusDevice()
	if current := left.currentSplitReview(); current.state != nil {
		return current
	}
	if session := left.session(); session.ID != "" && root.detail != nil {
		r := left.openReview(root.detail, session, root.detail, left.conversationEditor)
		return splitReview{owner: left, state: r, right: false}
	}
	return splitReview{}
}

func (a *mobileApp) openPadInspector(tab string) {
	root := a.splitRoot()
	if !root.wide {
		return
	}
	if tab == "" {
		tab = padInspectorChanges
	}
	root.padRoute = padRouteSessions
	root.padInspectorOpen = true
	root.padInspectorTab = tab
	if tab == padInspectorChanges {
		root.ensurePadInspectorReview()
	}
	root.syncPadSidebarForDetail()
	root.refresh()
}

func (a *mobileApp) togglePadInspector() {
	root := a.splitRoot()
	if !root.wide {
		return
	}
	if root.padInspectorOpen || root.focusDevice().currentSplitReview().state != nil {
		root.closePadInspector()
		return
	}
	tab := root.padInspectorTab
	if tab == "" {
		tab = padInspectorChanges
	}
	root.openPadInspector(tab)
}

func (a *mobileApp) closePadInspector() {
	root := a.splitRoot()
	root.padInspectorOpen = false
	if current := root.focusDevice().currentSplitReview(); current.state != nil {
		current.owner.replaceReview(nil)
	}
	root.syncPadSidebarForDetail()
	root.refresh()
}

func (a *mobileApp) enterPadInlineDraft() {
	root := a.splitRoot()
	current := a.workspace(a.model.WorkspaceID)
	if current.ID == "" || current.Archived {
		a.model.WorkspaceID = ""
		for _, ws := range a.model.Snapshot.Workspaces {
			if !ws.Archived {
				a.model.WorkspaceID = ws.ID
				break
			}
		}
	}
	root.padRoute = padRouteSessions
	root.padInspectorOpen = false
	if review := root.focusDevice().currentSplitReview(); review.state != nil {
		review.owner.replaceReview(nil)
	}
	root.draftOwner = a
	root.draftReturnOwner = a
	root.draftReturnSession = a.model.SessionID
	a.setFocusedDevice(a)
	a.closeConversationFind()
	a.model.SessionID = ""
	a.rebindHomeDraftAttachments()
	a.gitSendWait = ""
	if ws := a.model.WorkspaceID; ws != "" && !a.model.HasDraftContent("home") && !a.model.HasPendingInputForSession("") {
		key := "workspace:" + ws
		delete(a.model.GitEpochs, key)
		if state := a.gitLoads[key]; state != nil {
			state.tag = ""
		}
	}
	a.loadGit(a.model.WorkspaceID)
	root.syncPadSidebarForDetail()
	root.refresh()
}

// padSidebarBar draws Scheme A's bottom PadBar docked beneath the session list
// on Regular-width iPad: one leading floating capsule with [会话 | 设备 | 设置]
// and one trailing circular [+] compose button, with zero overlap over list rows.
func (a *mobileApp) padSidebarBar(c *ui.Context) {
	p := palette(c)
	root := a.splitRoot()
	size := mobileTapSize(c)
	ui.Row(c.Key("pad-sidebar-bar")).FillWidth().Shrink(0).Padding(10, 14, 12, 14).Gap(10).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(p.line).Children(func() {
		capsule := floatingSurface(c, ui.Row(c.Key("pad-nav-capsule")).Grow(1).MinWidth(0).Height(size).
			Padding(3).Gap(2).AlignItems(ui.Center), size/2)
		capsule.Children(func() {
			type navItem struct {
				key    string
				title  string
				icon   *ui.SVG
				active bool
				click  func()
			}
			settingsOpen := root.padSettingsPage != nil
			items := []navItem{
				{
					key:    "sessions",
					title:  "会话",
					icon:   conversationsSymbol,
					active: !settingsOpen && root.padRoute == padRouteSessions,
					click: func() {
						root.padRoute = padRouteSessions
						root.syncPadSidebarForDetail()
						root.refresh()
					},
				},
				{
					key:    "devices",
					title:  "设备",
					icon:   deviceSymbol,
					active: !settingsOpen && root.padRoute == padRouteDevices,
					click: func() {
						root.padRoute = padRouteDevices
						root.refresh()
					},
				},
				{
					key:    "settings",
					title:  "设置",
					icon:   gearSymbol,
					active: settingsOpen,
					click: func() {
						root.openPadSettingsSheet("")
					},
				},
			}
			for _, item := range items {
				item := item
				ink, weight := p.secondary, 500
				if item.active {
					ink, weight = p.ink, 620
				}
				btn := ui.ButtonBase(c.Key("pad-tab-" + item.key)).Grow(1).Basis(0).MinWidth(0).Height(size - 6).
					Radius((size - 6) / 2).AlignItems(ui.Center).Justify(ui.Center).Gap(5).
					Role(ui.RoleTab).Label(item.title).AccessSelected(item.active).
					OnClick(func() {
						mygo.Haptics.Selection()
						item.click()
					})
				if item.active {
					btn.Background(p.selected)
				}
				applyButtonPress(btn)
				btn.Children(func() {
					ui.Icon(c, item.icon).Size(15, 15).TextColor(ink).Shrink(0).PassThrough()
					oneLine(c, item.title, 12.5, ink).FontWeight(weight).PassThrough()
				})
			}
		})

		noDevice := !a.hasSavedDevices() && !a.preview
		compose := iconButton(c.Key("pad-home-compose"), "新建会话", plusSymbol, toolbarIconSize, func() {
			if noDevice {
				a.openPair(a.home, mobileclient.Endpoint{})
				return
			}
			a.openDraft(a.home)
		}).Size(size, size).Disabled(noDevice)
		floatingSurface(c, compose, size/2)
	})
}

func padTopBar(c *ui.Context, key string, content func()) {
	ui.Row(c.Key(key)).FillWidth().Height(padBarHeight(c)).Shrink(0).PaddingX(14).Gap(10).AlignItems(ui.Center).
		Children(content)
}

func (a *mobileApp) padDetailView(c *ui.Context) {
	root := a.splitRoot()
	left := root.focusDevice()
	root.detailQueueMenu.drawQueues(c, left, root.detail)
	p := palette(c)
	c.Root().Background(p.canvas)

	if root.padRoute == padRouteDevices {
		root.padDevicesView(c)
		return
	}
	if root.openingConversation(c, true) {
		return
	}
	findShortcut := root.takeFindShortcut(root.detail)
	if left.model.SessionID == "" {
		root.padInlineHomeView(c)
		return
	}

	root.ipadEmptyShownSidebar = false
	availWidth, _ := c.Size()
	current := left.currentSplitReview()
	inspectorVisible := root.padInspectorOpen || current.state != nil
	if inspectorVisible && root.padInspectorTab == "" {
		root.padInspectorTab = padInspectorChanges
	}
	inspectorWidth := mobileclient.PadInspectorWidth(availWidth, root.padInspectorWidth)

	showLeft := !current.right
	hasParallel := root.parallelDevice != nil || (left.parallel != "" && left.parallel != left.model.SessionID)
	showRight := hasParallel && (!inspectorVisible || current.right)
	if findShortcut {
		if showRight && (!showLeft || root.parallelFindHandle.FocusWithin(c)) {
			if pane := root.parallelDevice; pane != nil {
				pane.openConversationFind(root.detail, pane.session(), true)
			} else {
				left.openConversationFind(root.detail, left.sessionByID(left.parallel), true)
			}
		} else if showLeft {
			left.openConversationFind(root.detail, left.session(), false)
		}
	}

	ui.Row(c.Key("pad-detail-row")).Fill().Background(p.canvas).Children(func() {
		splitColumn(c.Key("primary-transcript"), showLeft, func() {
			left.conversation(c, root.detail, true)
		})
		if hasParallel {
			splitColumn(c.Key("parallel-transcript"), showRight, func() { left.parallelContent(c) })
		}
		target := float32(0)
		if inspectorVisible {
			target = inspectorWidth
		}
		panel := ui.Column(c.Key("pad-inspector-shell")).Clip().Shrink(0).HeightPercent(100)
		closingReview := ui.Local(panel, "closing-review", func() splitReview { return splitReview{} })
		wasDragging := ui.Local(panel, "was-dragging", func() bool { return false })
		if inspectorVisible && current.state != nil {
			*closingReview = current
		}
		displayCurrent := current
		if !inspectorVisible && displayCurrent.state == nil && closingReview.state != nil {
			displayCurrent = *closingReview
		}
		reduced := c.Preferences().ReduceMotion
		var animatedWidth float32
		if reduced || (inspectorVisible && (root.padInspectorDragging || *wasDragging)) {
			// Follow live drag immediately without spring lag or release rebound, and snap under ReduceMotion.
			animatedWidth = target
			panel.Jump("pad-inspector-width", target)
		} else {
			inspectorSpring := ui.Animation{Spring: ui.SpringOptions{Duration: 360 * time.Millisecond}}
			animatedWidth = panel.AnimateTo("pad-inspector-width", target, inspectorSpring)
		}
		*wasDragging = root.padInspectorDragging
		panel.Width(animatedWidth)
		if animatedWidth > 0 {
			reveal := float32(1)
			if !reduced && inspectorWidth > 0 && animatedWidth < inspectorWidth {
				t := min(1, max(0, animatedWidth/inspectorWidth))
				reveal = t * t * (3 - 2*t)
			}
			if reveal < 0.999 {
				panel.Opacity(reveal)
			}
			panel.IgnoreInput(!inspectorVisible).AccessHidden(!inspectorVisible).Children(func() {
				root.padInspectorPane(c, left, displayCurrent, availWidth, inspectorWidth)
			})
		} else {
			root.padInspectorDragging = false
			*wasDragging = false
			if !inspectorVisible {
				*closingReview = splitReview{}
			}
		}
	})
}

func (a *mobileApp) padInlineHomeView(c *ui.Context) {
	root := a.splitRoot()
	p := palette(c)
	owner := root.draftOwner
	if owner == nil || owner.closed {
		owner = root.focusDevice()
	}
	if owner.firstSubmissionVisible(root.detail) {
		owner.conversation(c, root.detail, true)
		return
	}
	ui.Column(c.Key("pad-inline-home")).Fill().Background(p.canvas).Children(func() {
		padTopBar(c, "pad-home-header", func() {
			mobileHeaderButton(c, "切换侧栏", panelSymbol, func() { root.callUIKit("toggleSidebar", nil, nil) })
			oneLine(c, "新建会话", conversationTitle, p.ink).FontWeight(650).Grow(1)
			if name := owner.deviceName(); name != "" {
				_, glyph := mobileDeviceIcon(root.savedDevice(owner.endpoint.DeviceID).Icon)
				ui.ButtonBase(c.Key("pad-home-device")).MinHeight(mobileTapSize(c)).PaddingX(8).Radius(8).
					AlignItems(ui.Center).Gap(5).Role(ui.RoleButton).Label("查看设备").Value(name).
					OnClick(func() {
						root.padSelectedDeviceID = owner.endpoint.DeviceID
						root.padRoute = padRouteDevices
						root.refresh()
					}).Children(func() {
					ui.Icon(c, glyph).Size(14, 14).TextColor(p.secondary).PassThrough()
					oneLine(c, name, captionTextSize, p.secondary).PassThrough()
				})
			}
		})
		ui.Column(c.Key("pad-inline-home-body")).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
			owner.newConversationView(c, false)
		})
	})
}

func (a *mobileApp) padInspectorPane(c *ui.Context, left *mobileApp, current splitReview, availWidth, inspectorWidth float32) {
	root := a.splitRoot()
	p := palette(c)
	owner := left
	sid := left.model.SessionID
	if current.owner != nil {
		owner = current.owner
		if current.state != nil && current.state.session.ID != "" {
			sid = current.state.session.ID
		}
	}
	tab := root.padInspectorTab
	if tab == "" {
		tab = padInspectorChanges
	}
	closeInspector := func() { root.closePadInspector() }

	ui.Box(c.Key("pad-inspector-box")).Width(inspectorWidth).HeightPercent(100).Background(p.canvas).Children(func() {
		ui.Column(c.Key("pad-inspector-content")).Fill().Children(func() {
			// Linked file preview or saved diff comment takes over the inspector with its own back/close bar.
			if tab == padInspectorChanges && current.state != nil && (current.state.linked != nil || current.state.comment != nil) {
				current.owner.reviewContent(c, current.state, closeInspector)
				return
			}

			// Unified 48pt Inspector Header
			padTopBar(c, "pad-inspector-header", func() {
				const actionWidth float32 = 36
				actionHeight := mobileTapSize(c)
				if tab == padInspectorChanges && current.state != nil && current.state.path != "" {
					r := current.state
					iconButton(c.Key("inspector-back"), "返回文件列表", backSymbol, toolbarIconSize, func() {
						r.path, r.diff, r.err, r.loading = "", nil, "", false
						r.pendingRange, r.note = nil, nil
						r.request++
					}).Size(actionWidth, actionHeight)
					oneLine(c, path.Base(r.path), 15, p.ink).FontWeight(650).Grow(1)
					ui.Row(c.Key("pad-inspector-file-actions")).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
						iconButton(c.Key("inspector-compare"), "选择比较范围", compareSymbol, 16, func() { current.owner.openDiffComparison(r) }).Size(actionWidth, actionHeight)
						iconButton(c.Key("inspector-refresh"), "刷新改动", refreshSymbol, 16, func() { current.owner.refreshReview(r) }).Size(actionWidth, actionHeight).Disabled(r.loading)
						iconButton(c.Key("inspector-close"), "关闭检查器", closeSymbol, 16, closeInspector).Size(actionWidth, actionHeight)
					})
					return
				}

				type inspectorTab struct {
					id    string
					title string
					a11y  string
					icon  *ui.SVG
					badge int
				}
				detail := owner.model.Details[sid]
				changeCount := 0
				if current.state != nil {
					changeCount = len(current.state.files)
				}
				planCount := 0
				if detail.Plan != nil {
					planCount = len(detail.Plan.Steps)
				}
				agentCount, bgCount := 0, 0
				for _, w := range detail.Works {
					if w.Kind == "agent" {
						agentCount++
					} else if w.Kind == "background" {
						bgCount++
					}
				}
				hasChangeActions := tab == padInspectorChanges && current.state != nil
				showAllLabels := inspectorWidth >= 440
				tabs := []inspectorTab{
					{padInspectorChanges, "改动", "改动", filesSymbol, changeCount},
					{padInspectorTasks, "计划", "计划", planSymbol, planCount},
					{padInspectorAgents, "Agent", "子 Agent", branchSymbol, agentCount},
					{padInspectorBackground, "后台", "后台", terminalSymbol, bgCount},
				}
				ui.Row(c.Key("pad-inspector-tabs")).Grow(1).MinWidth(0).Clip().Gap(2).AlignItems(ui.Center).Children(func() {
					for _, t := range tabs {
						t := t
						active := tab == t.id
						showLabel := showAllLabels || active
						ink, weight := p.secondary, 500
						if active {
							ink, weight = p.ink, 620
						}
						btn := ui.ButtonBase(c.Key("insp-tab-" + t.id)).Height(32).PaddingX(7).Radius(8).
							AlignItems(ui.Center).Gap(4).Shrink(0).Role(ui.RoleTab).Label(t.a11y).AccessSelected(active).
							OnClick(func() {
								mygo.Haptics.Selection()
								root.padInspectorTab = t.id
								if t.id == padInspectorChanges {
									root.ensurePadInspectorReview()
								}
								root.refresh()
							})
						targetBg := p.selected.Alpha(0)
						if active {
							targetBg = p.selected
						}
						btn.Background(btn.AnimateColor("insp-tab-bg", targetBg, mobileNonMotion(140*time.Millisecond)))
						tabInk := btn.AnimateColor("insp-tab-ink", ink, mobileNonMotion(140*time.Millisecond))
						applyButtonPress(btn)
						btn.Children(func() {
							ui.Icon(c, t.icon).Size(14, 14).TextColor(tabInk).Shrink(0).PassThrough()
							if showLabel {
								oneLine(c, t.title, 12.5, tabInk).FontWeight(weight).PassThrough()
							}
							if t.badge > 0 {
								oneLine(c, fmt.Sprint(t.badge), 11, p.secondary).PassThrough()
							}
						})
					}
				})
				ui.Row(c.Key("pad-inspector-actions")).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
					if hasChangeActions {
						r := current.state
						iconButton(c.Key("inspector-compare"), "选择比较范围", compareSymbol, 16, func() { current.owner.openDiffComparison(r) }).Size(actionWidth, actionHeight)
						iconButton(c.Key("inspector-refresh"), "刷新改动", refreshSymbol, 16, func() { current.owner.refreshReview(r) }).Size(actionWidth, actionHeight).Disabled(r.loading)
					}
					iconButton(c.Key("inspector-close"), "关闭检查器", closeSymbol, 16, closeInspector).Size(actionWidth, actionHeight)
				})
			})

			// Tab body
			ui.Column(c.Key("pad-inspector-body")).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
				switch tab {
				case padInspectorChanges:
					r := current.state
					reviewOwner := current.owner
					if r == nil && root.padInspectorOpen {
						ensured := root.ensurePadInspectorReview()
						r, reviewOwner = ensured.state, ensured.owner
					}
					if r != nil && reviewOwner != nil {
						reviewOwner.reviewContent(c, r, nil)
					} else {
						ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							label(c, "暂无文件改动", controlTextSize, p.secondary)
						})
					}
				case padInspectorTasks:
					ui.Scroll(c.Key("pad-inspector-tasks")).Fill().Padding(10, 16, 24).Children(func() {
						d := owner.model.Details[sid]
						mobileSection(c, "计划步骤")
						if d.Plan == nil {
							mobileMessage(c, "本轮暂无计划")
						} else {
							if d.Plan.Narrative != "" {
								markdown.View(c.Key("plan-narrative"), d.Plan.Narrative, nil).Selectable()
							}
							if d.Plan.Explanation != "" {
								mobileMessage(c, d.Plan.Explanation)
							}
							for i, step := range d.Plan.Steps {
								mobilePlanStep(c.Key(i), step, owner.model.Connected)
							}
							if d.Plan.Truncated {
								mobileMessage(c, "任务内容过长，已截断显示")
							}
						}
					})
				case padInspectorAgents:
					ui.Scroll(c.Key("pad-inspector-agents")).Fill().Padding(10, 16, 24).Children(func() {
						owner.workRows(c.Key("pad-agent-rows"), root.detail, sid, "agent")
					})
				case padInspectorBackground:
					ui.Scroll(c.Key("pad-inspector-bg")).Fill().Padding(10, 16, 24).Children(func() {
						owner.workRows(c.Key("pad-bg-rows"), root.detail, sid, "background")
					})
				}
			})
		})

		// Left hairline divider + draggable resize handle
		grip := ui.Column(c.Key("pad-inspector-resize")).Absolute().Left(0).Top(0).Bottom(0).Width(8).
			Cursor(ui.CursorResizeEW).Focusable().Role(ui.RoleSplitter).Label("调整右侧检查器宽度")
		dx, _, held := grip.Dragged()
		root.padInspectorDragging = held
		lineTarget := p.line
		lineWidth := float32(1)
		if held || grip.Hovered() {
			lineTarget = p.secondary.Alpha(0.65)
			if held {
				lineWidth = 2
			}
		}
		border := ui.Box(c.Key("pad-inspector-border")).Absolute().Left(0).Top(0).Bottom(0).Width(lineWidth).PassThrough()
		border.Background(border.AnimateColor("resize-line", lineTarget, mobileNonMotion(120*time.Millisecond)))
		change := float32(0)
		if held {
			change = -dx
		}
		if grip.Shortcut(0, ui.KeyLeft) {
			change = 12
		}
		if grip.Shortcut(0, ui.KeyRight) {
			change = -12
		}
		if change != 0 {
			root.padInspectorWidth = mobileclient.PadInspectorWidth(availWidth, inspectorWidth+change)
			c.AnimationFrame()
		}
	})
}

func (a *mobileApp) padDevicesView(c *ui.Context) {
	root := a.splitRoot()
	root.maintainSessionCatalogs(c)
	p := palette(c)
	devices := root.savedDevices.Devices
	if len(devices) == 0 && root.focusDevice().deviceName() != "" {
		focus := root.focusDevice()
		ep := focus.endpoint
		if ep.DeviceID == "" {
			ep.DeviceID = focus.model.Snapshot.DeviceID
		}
		if ep.DeviceID == "" {
			ep.DeviceID = padDeviceFocus
		}
		devices = append([]savedMobileDevice{{Endpoint: ep, Name: focus.deviceName()}}, devices...)
	}
	if root.padSelectedDeviceID == "" {
		if len(devices) > 0 {
			root.padSelectedDeviceID = devices[0].Endpoint.DeviceID
		} else {
			root.padSelectedDeviceID = padDeviceTailnet
		}
	}

	ui.Column(c.Key("pad-devices-shell")).Fill().Background(p.canvas).Children(func() {
		padTopBar(c, "pad-devices-header", func() {
			mobileHeaderButton(c, "切换侧栏", panelSymbol, func() { root.callUIKit("toggleSidebar", nil, nil) })
			oneLine(c, "设备", conversationTitle, p.ink).FontWeight(650).Grow(1)
			mobileHeaderButton(c, "添加设备", plusSymbol, func() {
				root.openPair(root.detail, mobileclient.Endpoint{})
			})
		})
		ui.Row(c.Key("pad-devices-split")).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
			// Left master column (~272pt)
			ui.Column(c.Key("pad-devices-master")).Width(272).Shrink(0).HeightPercent(100).
				Background(p.panel).BorderWidth(0, 1, 0, 0).BorderColor(p.line).Children(func() {
				ui.Column(c.Key("pad-devices-search-wrap")).Padding(10, 12, 6, 12).Shrink(0).Children(func() {
					key := c.Key("pad-devices-search")
					mobileSearchField(key, ui.Row(key), &root.padDeviceQuery, "搜索设备", "搜索设备", func() {
						if root.padDeviceQuery != "" {
							iconButton(c.Key("clear-dev-search"), "清除设备搜索", closeSymbol, 13, func() {
								root.padDeviceQuery = ""
								root.refresh()
							}).KeepFocus()
						}
					})
				})
				query := strings.ToLower(strings.TrimSpace(root.padDeviceQuery))
				ui.Scroll(c.Key("pad-devices-list")).Grow(1).Basis(0).MinHeight(0).Padding(4, 10, 20, 10).Children(func() {
					mobileSection(c, "远程设备")
					for _, saved := range devices {
						saved := saved
						ep := saved.Endpoint
						name, subtitle, status, statusInk := root.deviceRowPresentation(saved, p, c.Now())
						if query != "" && !strings.Contains(strings.ToLower(name+" "+subtitle+" "+ep.Address), query) {
							continue
						}
						selected := root.padSelectedDeviceID == ep.DeviceID
						_, glyph := mobileDeviceIcon(saved.Icon)
						row := ui.ButtonBase(c.Key("pad-dev-"+ep.DeviceID)).FillWidth().MinHeight(50).
							Padding(8, 10).Radius(10).AlignItems(ui.Center).Gap(10).
							Role(ui.RoleTab).Label(name).Value(status + "，" + subtitle).AccessSelected(selected).
							OnClick(func() {
								root.padSelectedDeviceID = ep.DeviceID
								root.setupError = ""
								if ep.DeviceID != padDeviceFocus && root.poolDevice(ep.DeviceID) == nil {
									if _, err := root.acquireDevice(ep.DeviceID, acquirePage); err != nil {
										root.setupError = err.Error()
									}
								}
								root.refresh()
							})
						if selected {
							row.Background(p.selected)
						}
						applyButtonPress(row)
						row.Children(func() {
							ui.Icon(c, glyph).Size(17, 17).TextColor(p.secondary).Shrink(0).PassThrough()
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).PassThrough().Children(func() {
								oneLine(c, name, controlTextSize, p.ink).FontWeight(560).PassThrough()
								if subtitle != "" {
									oneLine(c, subtitle, captionTextSize, p.secondary).PassThrough()
								}
							})
							oneLine(c, status, captionTextSize, statusInk).Shrink(0).PassThrough()
						})
					}
					mobileGroupHeading(c, "网络与自动化")
					tnStatus, tnInk := root.tailnetRowStatus(p)
					for _, entry := range []struct {
						id, title, badge string
						badgeInk         ui.Color
						icon             *ui.SVG
					}{
						{padDeviceTailnet, "Tailnet", tnStatus, tnInk, networkSymbol},
						{padDeviceSchedules, "定时任务", "", p.secondary, clockSymbol},
						{padDeviceForwards, "端口转发", "", p.secondary, linkSymbol},
					} {
						entry := entry
						if query != "" && !strings.Contains(strings.ToLower(entry.title), query) {
							continue
						}
						selected := root.padSelectedDeviceID == entry.id
						row := ui.ButtonBase(c.Key("pad-nav-"+entry.id)).FillWidth().MinHeight(42).
							Padding(6, 10).Radius(10).AlignItems(ui.Center).Gap(10).
							Role(ui.RoleTab).Label(entry.title).AccessSelected(selected).
							OnClick(func() {
								root.padSelectedDeviceID = entry.id
								root.refresh()
							})
						if selected {
							row.Background(p.selected)
						}
						applyButtonPress(row)
						row.Children(func() {
							ui.Icon(c, entry.icon).Size(16, 16).TextColor(p.secondary).Shrink(0).PassThrough()
							oneLine(c, entry.title, controlTextSize, p.ink).Grow(1).PassThrough()
							if entry.badge != "" {
								oneLine(c, entry.badge, captionTextSize, entry.badgeInk).Shrink(0).PassThrough()
							}
						})
					}
				})
			})

			// Right detail pane
			ui.Column(c.Key("pad-devices-detail")).Grow(1).Basis(0).MinWidth(0).HeightPercent(100).Background(p.canvas).Children(func() {
				switch root.padSelectedDeviceID {
				case padDeviceTailnet:
					mobilePageBody(c.Key("pad-tailnet-summary"), func() {
						mobileSection(c, "Tailnet 应用内节点")
						tnStatus, tnInk := root.tailnetRowStatus(p)
						if tnStatus == "" {
							tnStatus = "未连接"
						}
						mobileDetailRow(c, "当前状态", "设备发现与加密隧道", "Tailnet 状态", networkSymbol, nil, func() {
							oneLine(c, tnStatus, 13, tnInk)
						})
						if root.tailnetStatus.Hostname != "" {
							mobileRow(c, "本机节点", root.tailnetStatus.Hostname, root.tailnetStatus.Address, deviceSymbol, nil)
						}
						mobileRow(c, "已发现节点", fmt.Sprintf("%d 台设备", len(root.tailnetLastPeers)), "", layersSymbol, nil)
						ui.Row(c).Padding(12, 0).Children(func() {
							primaryAction(c, "管理 Tailnet 与节点", func() { root.openTailnet(root.detail) })
						})
					})
				case padDeviceSchedules:
					mobilePageBody(c.Key("pad-schedules-summary"), func() {
						mobileSection(c, "定时任务")
						mobileMessage(c, "跨设备查看和管理自动化定时任务。")
						ui.Row(c).Padding(12, 0).Children(func() {
							primaryAction(c, "打开定时任务列表", func() { root.openSchedules(root.detail, "") })
						})
					})
				case padDeviceForwards:
					mobilePageBody(c.Key("pad-forwards-summary"), func() {
						mobileSection(c, "端口转发")
						mobileMessage(c, "管理远程设备的本地端口映射与隧道转发。")
						ui.Row(c).Padding(12, 0).Children(func() {
							primaryAction(c, "管理端口转发", func() { root.openPortForwards(root.detail) })
						})
					})
				default:
					var dev *mobileApp
					focus := root.focusDevice()
					if root.padSelectedDeviceID == padDeviceFocus ||
						(focus != nil && root.padSelectedDeviceID != "" &&
							(root.padSelectedDeviceID == focus.endpoint.DeviceID ||
								root.padSelectedDeviceID == focus.model.Snapshot.DeviceID)) {
						dev = focus
					}
					if dev == nil {
						dev = root.poolDevice(root.padSelectedDeviceID)
					}
					if dev == nil {
						if acquired, err := root.acquireDevice(root.padSelectedDeviceID, acquirePage); err == nil {
							dev = acquired
							root.setupError = ""
						} else if err != nil {
							root.setupError = err.Error()
						}
					}
					if dev == nil {
						ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
							msg := "请选择远程设备"
							if root.setupError != "" {
								msg = root.setupError
							}
							label(c, msg, controlTextSize, p.secondary)
						})
						return
					}
					ui.Scroll(c.Key("pad-device-scroll-" + dev.endpoint.DeviceID)).Fill().Children(func() {
						mobilePageContent(c, 34).Children(func() {
							ui.Row(c.Key("pad-dev-title-row")).FillWidth().Padding(4, 0, 8, 0).AlignItems(ui.Center).Gap(10).Children(func() {
								_, glyph := mobileDeviceIcon(root.savedDevice(dev.endpoint.DeviceID).Icon)
								ui.Icon(c, glyph).Size(20, 20).TextColor(p.ink).Shrink(0)
								oneLine(c, dev.deviceName(), 19, p.ink).FontWeight(650).Grow(1)
								if dev.endpoint.DeviceID != "" && root.savedDevice(dev.endpoint.DeviceID).Endpoint.DeviceID == dev.endpoint.DeviceID {
									secondaryAction(c, "编辑设备", func() {
										dev.openDeviceAppearance(root.detail, dev.endpoint.DeviceID)
									})
								}
							})
							dev.drawDeviceDetailBody(c, root.detail)
						})
					})
				}
			})
		})
	})
}

// openPadSettingsSheet opens Scheme A's centered 780x560 dual-pane Settings Sheet
// over the live Regular-width iPad split workspace without disrupting sessions.
func (a *mobileApp) openPadSettingsSheet(section string) {
	root := a.splitRoot()
	if !root.wide {
		root.callUIKit("selectTab", map[string]int{"index": 2}, nil)
		return
	}
	if section != "" {
		root.padSettingsSection = section
	} else if root.padSettingsSection == "" {
		root.padSettingsSection = padSettingsAppearance
	}
	if root.padSettingsPage != nil {
		root.padSettingsPage.Invalidate()
		return
	}

	var shortcutError string
	var showPreview bool
	var target string
	var w *mygo.Window

	closeSheet := func() {
		if w != nil {
			root.callUIKit("dismissForm", map[string]uintptr{"window": w.NativeHandle()}, nil)
		}
	}

	w = root.page("设置", func(c *ui.Context) {
		p := palette(c)
		version := mygo.App.Version()
		if version == "" {
			version = "开发版"
		}
		type category struct {
			id, title string
			icon      *ui.SVG
		}
		categories := []category{
			{padSettingsAppearance, settingsAppearance, appearanceSymbol},
			{padSettingsConnections, settingsConnections, linkSymbol},
			{padSettingsNotifications, "通知偏好", infoSymbol},
			{padSettingsShortcuts, settingsShortcuts, keyboardSymbol},
			{padSettingsStorage, settingsLocalStorage, filesSymbol},
			{padSettingsAbout, settingsAbout, infoSymbol},
		}
		activeTitle := settingsAppearance
		for _, cat := range categories {
			if cat.id == root.padSettingsSection {
				activeTitle = cat.title
				break
			}
		}

		ui.Row(c.Key("pad-settings-sheet")).Fill().Background(p.canvas).Children(func() {
			// Left flat category sidebar (~208pt, instant switch without slide animation)
			ui.Column(c.Key("pad-settings-sidebar")).Width(208).Shrink(0).HeightPercent(100).
				Background(p.panel).BorderWidth(0, 1, 0, 0).BorderColor(p.line).Children(func() {
				ui.Column(c.Key("pad-settings-search-box")).Padding(14, 12, 8, 12).Gap(10).Shrink(0).Children(func() {
					oneLine(c, "设置", 17, p.ink).FontWeight(650).PaddingX(4)
					key := c.Key("pad-settings-search")
					mobileSearchField(key, ui.Row(key), &root.padSettingsQuery, "搜索设置", "搜索设置", func() {
						if root.padSettingsQuery != "" {
							iconButton(c.Key("clear-pad-settings-search"), "清除设置搜索", closeSymbol, 13, func() {
								root.padSettingsQuery = ""
								w.Invalidate()
							}).KeepFocus()
						}
					})
				})
				ui.Scroll(c.Key("pad-settings-nav")).Grow(1).Basis(0).MinHeight(0).Padding(4, 10, 16, 10).Children(func() {
					for _, cat := range categories {
						cat := cat
						selected := root.padSettingsQuery == "" && root.padSettingsSection == cat.id
						ink, weight := p.secondary, 500
						if selected {
							ink, weight = p.ink, 600
						}
						row := ui.ButtonBase(c.Key("pad-set-cat-"+cat.id)).FillWidth().MinHeight(mobileTapSize(c)).
							Padding(6, 10).Radius(8).AlignItems(ui.Center).Justify(ui.Start).Gap(9).
							Role(ui.RoleTab).Label(cat.title).AccessSelected(selected).
							OnClick(func() {
								mygo.Haptics.Selection()
								root.padSettingsQuery = ""
								root.padSettingsSection = cat.id
								w.Invalidate()
							})
						if selected {
							row.Background(p.selected)
						}
						applyButtonPress(row)
						row.Children(func() {
							ui.Icon(c, cat.icon).Size(16, 16).TextColor(ink).Shrink(0).PassThrough()
							oneLine(c, cat.title, controlTextSize, ink).FontWeight(weight).Grow(1).PassThrough()
						})
					}
				})
			})

			// Right settings detail pane
			ui.Column(c.Key("pad-settings-detail")).Grow(1).Basis(0).MinWidth(0).HeightPercent(100).Background(p.canvas).Children(func() {
				padTopBar(c, "pad-settings-header", func() {
					title := activeTitle
					if strings.TrimSpace(root.padSettingsQuery) != "" {
						title = "搜索结果"
					}
					oneLine(c, title, 16, p.ink).FontWeight(650).Grow(1)
					action(c.Key("pad-settings-done"), "完成", closeSheet)
				})
				ui.Scroll(c.Key("pad-settings-body")).Grow(1).Basis(0).MinHeight(0).Children(func() {
					ui.Column(c).FillWidth().Padding(12, 24, 28, 24).Children(func() {
						if query := strings.Fields(strings.ToLower(root.padSettingsQuery)); len(query) != 0 {
							root.settingsResults(c, query, version, func(setting mobileSetting) {
								root.padSettingsQuery = ""
								target = setting.key
								switch setting.group {
								case settingsAppearance:
									root.padSettingsSection = padSettingsAppearance
								case settingsConnections:
									root.padSettingsSection = padSettingsConnections
								case settingsNotices:
									root.padSettingsSection = padSettingsNotifications
								case settingsShortcuts:
									root.padSettingsSection = padSettingsShortcuts
								case settingsLocalStorage:
									root.padSettingsSection = padSettingsStorage
								case settingsAbout:
									root.padSettingsSection = padSettingsAbout
								case settingsArchive:
									root.openArchivePage(w, true)
								}
								w.Invalidate()
							})
							return
						}
						switch root.padSettingsSection {
						case padSettingsAppearance:
							root.drawInputSettingsBody(c, w, &target, &shortcutError, &showPreview)
						case padSettingsConnections:
							root.drawConnectionSettingsBody(c, &target)
						case padSettingsNotifications:
							prefs := root.preferences.Notifications
							commit := func() { _ = root.savePreferences(); root.refresh() }
							mobileSection(c, "系统通知")
							if prefs != nil {
								enabled := prefs.Enabled
								formRow(c.Key("pad-notify-enabled"), "允许通知", func() {
									mobileSwitch(c, "允许通知", &enabled, func() {
										if enabled {
											root.callUIKit("authorizeNotifications", nil, func(err error) {
												if err == nil {
													prefs.Enabled = true
													commit()
												}
											})
										} else {
											prefs.Enabled = false
											commit()
										}
									})
								})
								mobileToggle(c.Key("pad-notify-fg"), "前台也通知", &prefs.Foreground, commit).Disabled(!prefs.Enabled)
								mobileToggle(c.Key("pad-notify-sound"), "提示音", &prefs.Sound, commit).Disabled(!prefs.Enabled)
								mobileGroupHeading(c, "事件")
								mobileToggle(c.Key("pad-notify-completed"), "回复完成", &prefs.Completed, commit).Disabled(!prefs.Enabled)
								mobileToggle(c.Key("pad-notify-attention"), "需要回答或授权", &prefs.Attention, commit).Disabled(!prefs.Enabled)
								mobileToggle(c.Key("pad-notify-failed"), "执行失败", &prefs.Failed, commit).Disabled(!prefs.Enabled)
							}
							ui.Row(c).Padding(14, 0, 0).Children(func() {
								secondaryAction(c, "打开系统通知授权与测试", func() {
									root.openNotificationSettings(w, "")
								})
							})
						case padSettingsShortcuts:
							mobileSection(c, "会话导航")
							for _, shortcut := range conversationShortcuts {
								mobileRow(c.Key("pad-sc-"+shortcut.Action), shortcut.Title, "", shortcut.binding(), nil, nil)
							}
							mobileGroupHeading(c, "界面")
							for _, shortcut := range interfaceShortcuts {
								mobileRow(c.Key("pad-sc-"+shortcut.Action), shortcut.Title, "", shortcut.binding(), nil, nil)
							}
						case padSettingsStorage:
							storage := root.deviceStorage()
							local := func(clean bool) {
								if !root.pageCurrent(w) || storage.local.busy {
									return
								}
								if root.preview {
									storage.local.preview(clean)
									w.Invalidate()
									return
								}
								targets := root.displayStorageTargets()
								storage.local.run(w, clean, func() bool { return root.pageCurrent(w) }, func() (domain.StorageReport, error) {
									return readMobileDisplayStorage(targets, clean)
								})
							}
							if !root.preview && !storage.localStarted {
								storage.localStarted = true
								local(false)
							}
							storage.local.heading(c, "本机显示缓存", true, false, func() { local(false) })
							storage.local.usageRow(c, "预览与缩略图", func(u domain.StorageUsage) int64 { return u.PreviewBytes })
							storage.local.cleanupRow(c, "清理本机显示缓存", "", local)
							mobileMessage(c, "清理本机缓存不会删除远程设备上的会话或文件，需要时会重新加载。")
						case padSettingsAbout:
							mobileSection(c, settingsAbout)
							mobileRow(c.Key("pad-version"), "版本", "", version, infoSymbol, nil)
							mobileRow(c.Key("pad-licenses"), "第三方许可", "", "", filesSymbol, func() {
								root.openThirdPartyLicenses(w)
							})
						}
					})
				})
			})
		})
	})

	root.padSettingsPage = w
	w.OnClosed(func() {
		if root.padSettingsPage == w {
			root.padSettingsPage = nil
			root.padSettingsQuery = ""
			root.refresh()
		}
	})
	root.callUIKit("presentForm", map[string]any{
		"window":            w.NativeHandle(),
		"width":             780,
		"height":            560,
		"presentationStyle": "pageSheet",
		"hideBar":           true,
	}, func(err error) {
		if err != nil {
			w.Close()
		}
	})
	root.refresh()
}
