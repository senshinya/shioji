//go:build ios || android

package main

import (
	"cmp"
	"fmt"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/mobileclient"
)

const (
	padTopBarHeight float32 = 48

	padRouteSessions = ""
	padRouteDevices  = "devices"
	padRouteSettings = "settings"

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

// padLayoutState is shared by both native windows of a wide tablet.
type padLayoutState struct {
	padRoute             string
	portraitRail         bool
	padReturnToList      bool
	padLandscape         bool
	padBarRevision       uint64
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

// In portrait the three native stacks own navigation. Remember which stack
// is visible so the landscape sidebar can reopen the same destination.
func (a *mobileApp) selectRailTab(index int) {
	switch index {
	case 0:
		a.padRoute = padRouteSessions
	case 1:
		a.enterPadDevices("")
	case 2:
		if a.padSettingsSection == "" {
			a.padSettingsSection = padSettingsAppearance
		}
		a.padRoute = padRouteSettings
	}
}

// A selected session can still be in the model after returning to the
// list. Restore the page the user left, unless a new session was opened.
func (a *mobileApp) restorePortraitPages() {
	left := a.focusDevice()
	// The initial landscape composer has no explicit owner until the
	// user chooses a workspace. Keep an unfinished first message visible.
	if a.draftOwner == nil && left.model.SessionID == "" && left.model.HasDraftContent("home") {
		a.draftOwner = left
	}
	if draft := a.draftOwner; draft != nil && draft.model.SessionID == "" {
		owner, id := a.draftReturnOwner, a.draftReturnSession
		if !a.padReturnToList && owner != nil && id != "" && owner.sessionByID(id).ID != "" {
			owner.model.SessionID = id
			owner.pushConversationPage(a.home, true, func() {
				if a.portraitRail && !a.wide && a.draftOwner == draft {
					draft.presentDraft(a.home, false)
				}
			})
		} else {
			draft.presentDraft(a.home, false)
		}
	} else if !a.padReturnToList && left.model.SessionID != "" && a.chat == nil {
		left.pushConversationPage(a.home, true, nil)
	}
}

func padBarHeight() float32 {
	return max(padTopBarHeight, mobileHeaderSize())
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
	if needsRoom && mobileclient.PadShouldAutoHideSidebar(root.padSceneWidth) {
		if root.padSidebarVisible {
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

func (a *mobileApp) landscapePad() bool {
	root := a.splitRoot()
	return root.wide && root.padLandscape
}

func (a *mobileApp) revealPadDetail() {
	if a.landscapePad() && a.detail != nil {
		a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
	}
}

func (a *mobileApp) showPadDevice() {
	root := a.splitRoot()
	id := a.endpoint.DeviceID
	if id == "" {
		id = padDeviceFocus
	}
	root.revealPadDetail()
	root.enterPadDevices(id)
	root.syncPadSidebarForDetail()
	root.refresh()
}

func (root *mobileApp) enterPadDevices(id string) {
	root.padRoute = padRouteDevices
	root.padDeviceQuery = ""
	root.padSelectedDeviceID = id
	root.ensurePadDeviceSelection()
}

func (a *mobileApp) selectPadTab(index int) {
	if index == 2 {
		a.openPadSettings("")
		return
	}
	a.revealPadDetail()
	switch index {
	case 0:
		a.padRoute = padRouteSessions
		a.syncPadSidebarForDetail()
	case 1:
		a.enterPadDevices("")
		a.syncPadSidebarForDetail()
	case 3:
		a.openDraft(a.home)
		return
	}
	a.refresh()
}

// Use the same top highlight and bottom reflection as Android's phone TabStrip.
var padDockGlass = ui.GradientFill(ui.LinearGradient{
	Angle: 180,
	Stops: []ui.GradientStop{
		{At: 0, Color: s.LightDark(s.Hex("#ffffff"), s.Hex("#303034")).Alpha(.9)},
		{At: .5, Color: s.LightDark(s.Hex("#f7f7f8"), s.Hex("#212124")).Alpha(.85)},
		{At: 1, Color: s.LightDark(s.Hex("#fbfbfc"), s.Hex("#27272a")).Alpha(.9)},
	},
})

func (a *mobileApp) padSidebarBar() {
	if a.landscapePad() {
		ui.DynamicOn(ui.Current().Zoom, func(zoom float32) { a.drawPadSidebarBar(true, zoom) })
		return
	}
	a.drawPadSidebarBar(false, ui.Current().Zoom())
}

func padRouteIndex(route string) int {
	switch route {
	case padRouteDevices:
		return 1
	case padRouteSettings:
		return 2
	default:
		return 0
	}
}

func (a *mobileApp) drawPadSidebarBar(floating bool, zoom float32) {
	p := mobilePalette
	root := a.splitRoot()
	sig := root.signals()
	selected := ui.NewMemo(func() int {
		sig.padLayoutRev.Get()
		if root.padSettingsPage != nil {
			return 2
		}
		return padRouteIndex(sig.padRoute.Get())
	})
	noDevice := func() bool {
		sig.devicesRev.Get()
		return !a.hasSavedDevices() && !a.preview
	}
	if runtime.GOOS == "ios" {
		// The glass controls live over the primary UIKit page, above the MyGo canvas.
		if !floating {
			ui.Box().Style(s.Height(78/zoom), s.NoShrink(true)).PassThrough(true)
		}
		hidden := ui.NewMemo(func() bool {
			sig.sessionsRev.Get()
			return root.searching
		})
		disabled := ui.NewMemo(noDevice)
		ui.Effect(func() {
			root.padBarRevision++
			root.callUIKit("padBar", map[string]any{
				"index": selected.Get(), "disabled": disabled.Get(), "hidden": hidden.Get(),
				"revision": root.padBarRevision,
			}, nil)
		})
		return
	}

	// Match the iPad dock in window coordinates, independent of content zoom.
	navHeight, inset, rim := 56/zoom, 4/zoom, .6/zoom
	size := navHeight - 2*inset
	iconSize, textSize, gap := 20/zoom, 14/zoom, 6/zoom
	caption := 2*textSize + gap
	surface := func(el ui.Element) {
		floatingSurface(el, navHeight/2).Style(s.Height(navHeight), s.BorderWidth(rim),
			s.BorderColor(p.ink.Alpha(0.15)), padDockGlass)
	}
	motion := ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut}
	position := ui.AnimateTo(func() float32 { return float32(selected.Get()) }, motion)
	bar := ui.Row().Key("pad-sidebar-bar").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
		s.Justify(s.Center), s.Gap(8/zoom))
	if floating {
		c := ui.Current()
		// The gesture bar is centered in the display, outside the sidebar.
		// Android already reserves tappable system buttons in the native host.
		bar.Style(s.Position(s.Absolute), s.Bottom(func() s.Length { return s.Px(16/c.Zoom() - c.SafeArea().Get().Bottom) }), s.Left(0), s.Height(navHeight), s.ZIndex(4))
	} else {
		bar.Style(s.Padding(12/zoom, 11/zoom, 10/zoom))
	}
	bar.Children(func() {
		capsule := ui.Row().Key("pad-nav-capsule").Style(s.Width(3*size+caption+2*inset), s.Padding(0, inset-rim), s.Align(s.Center))
		surface(capsule)
		capsule.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(size)).Children(func() {
				ui.Box().Key("pad-tab-selection").Style(s.Position(s.Absolute), s.Top(0),
					s.Left(func() float32 { return position.Get() * size }),
					s.Width(size+caption), s.Height(size), s.Radius(size/2), s.Background(p.ink.Alpha(0.08))).PassThrough(true)
				for index, item := range []struct {
					key, title string
					icon       *ui.SVG
				}{{"sessions", "会话", conversationsSymbol}, {"devices", "设备", deviceSymbol}, {"settings", "设置", gearSymbol}} {
					active := func() bool { return index == selected.Get() }
					weight := ui.AnimateTo(func() float32 {
						if active() {
							return 1
						}
						return 0
					}, motion)
					btn := ui.ButtonBase().Key("pad-tab-"+item.key).Style(
						s.Width(func() float32 { return size + caption*weight.Get() }), s.Height(size), s.Radius(size/2),
						s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
					).Role(ui.RoleTab).Label(item.title).AccessSelected(active).OnClick(func() {
						mygo.Haptics.Selection()
						root.selectPadTab(index)
					})
					applyButtonPress(btn)
					btn.Children(func() {
						ui.Icon(item.icon).Style(s.Width(iconSize), s.Height(iconSize), s.NoShrink(true),
							s.TextColor(p.ink)).PassThrough(true)
						ui.Row().Style(s.Width(func() float32 { return caption * weight.Get() }),
							s.Opacity(weight.Get)).PassThrough(true).AccessHidden(true).Children(func() {
							oneLine(item.title, textSize, p.ink).Style(s.Margin(0, 0, 0, gap), s.FontWeight(620), s.NoShrink(true)).PassThrough(true)
						})
					})
				}
			})
		})
		compose := iconButton("新建会话", composeSymbol, 22/zoom, func() {
			root.selectPadTab(3)
		}).Key("pad-compose").Style(s.Width(navHeight), s.MinWidth(navHeight), s.MinHeight(navHeight)).Disabled(noDevice)
		surface(compose)
	})
}

func (a *mobileApp) padHeaderButton(title string, symbol *ui.SVG, action func()) ui.Element {
	if !a.landscapePad() {
		return mobileHeaderButton(title, symbol, action)
	}
	return iconButton(title, symbol, 18, action)
}

func padTopBar(key string, content func()) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(padBarHeight()), s.NoShrink(true), s.Padding(0, 14, 0, 14), s.Gap(10), s.Align(s.Center)).
		Children(content)
}

func (a *mobileApp) padDetailView() {
	c := ui.Current()
	root := a.splitRoot()
	sig := root.signals()
	p := mobilePalette
	size := ui.NewMemo(func() ui.Size {
		visible := c.Size().Get()
		insets := c.SafeArea().Get()
		visible.Width -= insets.Left + insets.Right
		return visible
	})
	c.Root().Style(s.Background(p.canvas))

	ui.DynamicOn(sig.padRoute.Get, func(route string) {
		ui.Column().Key("pad-route:"+route).Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), mobileFeedbackFade(mobilePanelDuration)).Children(func() {
			root.padRouteContent(size, route)
		})
	})
}

func (a *mobileApp) padRouteContent(size ui.Reader[ui.Size], route string) {
	root := a.splitRoot()
	sig := root.signals()
	p := mobilePalette
	if route == padRouteSessions {
		root.watchConversationFocus()
	}
	type padDetailRouteKey struct {
		opening    string
		hasSession bool
		owner      *mobileApp
	}
	ui.DynamicOn(func() padDetailRouteKey {
		sig.detailRev.Get()
		sig.sessionsRev.Get()
		sig.padLayoutRev.Get()
		left := root.focusDevice()
		if route != padRouteSessions {
			return padDetailRouteKey{}
		}
		if left != nil {
			if sid := left.openingSessionID(); sid != "" {
				return padDetailRouteKey{opening: sid, owner: left}
			}
		}
		return padDetailRouteKey{
			hasSession: left != nil && left.model.SessionID != "",
			owner:      left,
		}
	}, func(k padDetailRouteKey) {
		left := k.owner
		if left == nil {
			left = root.focusDevice()
		}
		root.detailQueueMenu.drawQueues(left, root.detail)
		if route == padRouteSettings {
			root.padSettingsDetail(root.detail, nil)
			return
		}
		if route == padRouteDevices {
			ui.Show(func() bool { sig.padLayoutRev.Get(); return root.landscapePad() }, func() {
				padTopBar("pad-device-header", func() {
					root.padHeaderButton("切换侧栏", panelSymbol, func() { root.callUIKit("toggleSidebar", nil, nil) })
					oneLineDyn(root.padDeviceTitle, conversationTitle, p.ink).Style(s.FontWeight(650), s.Grow(1))
				})
				root.padDeviceDetail()
			}, root.padDevicesView)
			return
		}
		if k.opening != "" {
			left.openingConversation(k.opening, true)
			return
		}
		if !k.hasSession {
			root.padInlineHomeView()
			return
		}

		root.ipadEmptyShownSidebar = false

		inspectorVisible := ui.NewMemo(func() bool {
			sig.padInspectorOpen.Get()
			sig.reviewRev.Get()
			return root.padInspectorOpen || left.currentSplitReview().state != nil
		})
		hasParallel := ui.NewMemo(func() bool {
			sig.padLayoutRev.Get()
			sig.parallelSessionID.Get()
			return root.parallelDevice != nil || (left.parallel != "" && left.parallel != left.model.SessionID)
		})
		showLeft := func() bool {
			sig.reviewRev.Get()
			sig.padLayoutRev.Get()
			return !left.currentSplitReview().right
		}
		showRight := func() bool {
			sig.reviewRev.Get()
			sig.padLayoutRev.Get()
			return hasParallel.Get() && (!inspectorVisible.Get() || left.currentSplitReview().right)
		}

		ui.Watch(func() uint64 {
			return sig.findRev.Get()
		}, func(_, _ uint64) {
			if !root.takeFindShortcut(root.detail) {
				return
			}
			if showRight() && (!showLeft() || (root.parallelFindEl.Valid() && root.parallelFindEl.FocusWithin())) {
				if pane := root.parallelDevice; pane != nil {
					pane.openConversationFind(root.detail, pane.session(), true)
				} else {
					left.openConversationFind(root.detail, left.sessionByID(left.parallel), true)
				}
			} else if showLeft() {
				left.openConversationFind(root.detail, left.session(), false)
			}
		})

		targetWidth := ui.NewMemo(func() float32 {
			sig.padLayoutRev.Get()
			avail := size.Get().Width
			if !inspectorVisible.Get() {
				return 0
			}
			return mobileclient.PadInspectorWidth(avail, root.padInspectorWidth)
		})
		draggingSig := ui.NewSignal(false)
		dragWidthSig := ui.NewSignal(float32(0))
		animWidth := ui.Spring(targetWidth.Get, ui.SpringOptions{Duration: 360 * time.Millisecond})
		effectiveWidth := ui.NewMemo(func() float32 {
			if draggingSig.Get() {
				return dragWidthSig.Get()
			}
			return animWidth.Get()
		})

		var closingReview splitReview
		ui.Effect(func() {
			sig.reviewRev.Get()
			if inspectorVisible.Get() {
				if cur := left.currentSplitReview(); cur.state != nil {
					closingReview = cur
				}
			} else if effectiveWidth.Get() <= 0 {
				closingReview = splitReview{}
			}
		})

		ui.Row().Key("pad-detail-row").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
			splitColumn(showLeft, func() {
				left.conversation(root.detail, true)
			})
			ui.Show(hasParallel, func() {
				splitColumn(showRight, func() { left.parallelContent() })
			})
			panel := ui.Column().Key("pad-inspector-shell").Style(
				s.Overflow(s.Clip),
				s.NoShrink(true),
				s.Height(s.Percent(100)),
				s.Width(effectiveWidth.Get),
				ui.LiveOpacity(func() float32 {
					if sig.appearanceSig.Get().ReduceMotion {
						return 1
					}
					w := effectiveWidth.Get()
					full := mobileclient.PadInspectorWidth(size.Get().Width, root.padInspectorWidth)
					if full > 0 && w < full {
						t := min(1, max(0, w/full))
						return t * t * (3 - 2*t)
					}
					return 1
				}),
			).IgnoreInput(func() bool { return !inspectorVisible.Get() }).
				AccessHidden(func() bool { return !inspectorVisible.Get() })

			panel.Children(func() {
				ui.Show(func() bool { return effectiveWidth.Get() > 0 }, func() {
					root.padInspectorPane(left, &closingReview, size, dragWidthSig, draggingSig, animWidth)
				})
			})
		})
	})
}

func (a *mobileApp) padInlineHomeView() {
	root := a.splitRoot()
	sig := root.signals()
	p := mobilePalette
	type padHomeKey struct {
		owner     *mobileApp
		firstSub  bool
		landscape bool
	}
	ui.DynamicOn(func() padHomeKey {
		sig.detailRev.Get()
		sig.devicesRev.Get()
		sig.padLayoutRev.Get()
		owner := root.draftOwner
		if owner == nil || owner.closed {
			owner = root.focusDevice()
		}
		return padHomeKey{
			owner:     owner,
			landscape: root.landscapePad(),
			firstSub:  owner != nil && owner.firstSubmissionVisible(root.detail),
		}
	}, func(k padHomeKey) {
		owner := k.owner
		if owner == nil {
			return
		}
		if k.firstSub {
			owner.conversation(root.detail, true)
			return
		}
		ui.Column().Key("pad-inline-home").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
			padTopBar("pad-home-header", func() {
				root.padHeaderButton("切换侧栏", panelSymbol, func() { root.callUIKit("toggleSidebar", nil, nil) })
				oneLine("新建会话", conversationTitle, p.ink).Style(s.FontWeight(650), s.Grow(1))
				ui.Dynamic(func() {
					sig.devicesRev.Get()
					if name := owner.deviceName(); name != "" {
						_, glyph := mobileDeviceIcon(root.savedDevice(owner.endpoint.DeviceID).Icon)
						ui.ButtonBase().Key("pad-home-device").Style(s.MinHeight(mobileTapSize()), s.Padding(0, 8, 0, 8), s.Radius(8), s.Align(s.Center), s.Gap(5)).Role(ui.RoleButton).Label("查看设备").Value(name).
							OnClick(func() {
								owner.showPadDevice()
							}).Children(func() {
							ui.Icon(glyph).Style(s.Width(14), s.Height(14), s.TextColor(p.secondary)).PassThrough(true)
							oneLine(name, captionTextSize, p.secondary).PassThrough(true)
						})
					}
				})
			})
			ui.Column().Key("pad-inline-home-body").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				owner.newConversationView(false)
			})
		})
	})
}

func (a *mobileApp) padInspectorPane(
	left *mobileApp,
	closingReview *splitReview,
	size ui.Reader[ui.Size],
	dragWidthSig *ui.Signal[float32],
	draggingSig *ui.Signal[bool],
	animWidth *ui.Animated,
) {
	root := a.splitRoot()
	sig := root.signals()
	p := mobilePalette
	closeInspector := func() { root.closePadInspector() }

	inspectorWidthFn := func() float32 {
		sig.padLayoutRev.Get()
		if draggingSig.Get() {
			return dragWidthSig.Get()
		}
		return mobileclient.PadInspectorWidth(size.Get().Width, root.padInspectorWidth)
	}

	showAllLabelsMemo := ui.NewMemo(func() bool {
		return inspectorWidthFn() >= 440
	})

	resolveInspectorContext := func() (current splitReview, owner *mobileApp, sid string, tab string) {
		current = left.currentSplitReview()
		if !root.padInspectorOpen && current.state == nil && closingReview != nil && closingReview.state != nil {
			current = *closingReview
		}
		owner = left
		sid = left.model.SessionID
		if current.owner != nil {
			owner = current.owner
			if current.state != nil && current.state.session.ID != "" {
				sid = current.state.session.ID
			}
		}
		tab = root.padInspectorTab
		if tab == "" {
			tab = padInspectorChanges
		}
		return current, owner, sid, tab
	}

	ui.Box().Key("pad-inspector-box").Style(s.Width(inspectorWidthFn), s.Height(s.Percent(100)), s.Background(p.canvas)).Children(func() {
		ui.Column().Key("pad-inspector-content").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			type fullTakeoverKey struct {
				takeover bool
				owner    *mobileApp
				state    *reviewState
			}
			ui.DynamicOn(func() fullTakeoverKey {
				sig.padInspectorTab.Get()
				sig.reviewRev.Get()
				sig.padLayoutRev.Get()
				current, _, _, tab := resolveInspectorContext()
				if tab == padInspectorChanges && current.state != nil && (current.state.linked != nil || current.state.comment != nil) {
					return fullTakeoverKey{takeover: true, owner: current.owner, state: current.state}
				}
				return fullTakeoverKey{}
			}, func(tk fullTakeoverKey) {
				if tk.takeover && tk.owner != nil && tk.state != nil {
					tk.owner.reviewContent(tk.state, closeInspector)
					return
				}

				type inspectorHeaderMode struct {
					filePath string
				}
				ui.DynamicOn(func() inspectorHeaderMode {
					sig.padInspectorTab.Get()
					sig.reviewRev.Get()
					sig.padLayoutRev.Get()
					current, _, _, tab := resolveInspectorContext()
					if tab == padInspectorChanges && current.state != nil && current.state.path != "" {
						return inspectorHeaderMode{filePath: current.state.path}
					}
					return inspectorHeaderMode{}
				}, func(hm inspectorHeaderMode) {
					const actionWidth float32 = 36
					actionHeight := mobileTapSize()
					if hm.filePath != "" {
						ui.Dynamic(func() {
							sig.reviewRev.Get()
							sig.padLayoutRev.Get()
							current, _, _, _ := resolveInspectorContext()
							r := current.state
							if r == nil || r.path == "" {
								return
							}
							padTopBar("pad-inspector-file-header", func() {
								iconButton("返回文件列表", backSymbol, toolbarIconSize, func() {
									r.path, r.diff, r.err, r.loading = "", nil, "", false
									r.pendingRange, r.note = nil, nil
									r.request++
									root.refresh()
								}).Key("insp-back").Style(s.Width(actionWidth), s.Height(actionHeight))
								oneLine(path.Base(r.path), 15, p.ink).Style(s.FontWeight(650), s.Grow(1))
								ui.Row().Key("pad-inspector-file-actions").Style(s.NoShrink(true), s.Gap(2), s.Align(s.Center)).Children(func() {
									iconButton("选择比较范围", compareSymbol, 16, func() { current.owner.openDiffComparison(r) }).Key("insp-compare").Style(s.Width(actionWidth), s.Height(actionHeight))
									iconButton("刷新改动", refreshSymbol, 16, func() { current.owner.refreshReview(r) }).Key("insp-refresh").Style(s.Width(actionWidth), s.Height(actionHeight)).Disabled(r.loading)
									iconButton("关闭检查器", closeSymbol, 16, closeInspector).Key("insp-close").Style(s.Width(actionWidth), s.Height(actionHeight))
								})
							})
						})
						return
					}

					type inspectorTab struct {
						id    string
						title string
						a11y  string
						icon  *ui.SVG
					}
					tabs := []inspectorTab{
						{padInspectorChanges, "改动", "改动", filesSymbol},
						{padInspectorTasks, "计划", "计划", planSymbol},
						{padInspectorAgents, "Agent", "子 Agent", branchSymbol},
						{padInspectorBackground, "后台", "后台", terminalSymbol},
					}
					activeTabFn := func() string {
						sig.padInspectorTab.Get()
						sig.padLayoutRev.Get()
						_, _, _, tab := resolveInspectorContext()
						return tab
					}
					tabBadgeFn := func(id string) int {
						sig.reviewRev.Get()
						sig.padLayoutRev.Get()
						sig.requestsRev.Get()
						sig.activeSessionID.Get()
						current, owner, sid, _ := resolveInspectorContext()
						if sid != "" {
							owner.transcriptRev(sid).Get()
						}
						switch id {
						case padInspectorChanges:
							if current.state != nil {
								return len(current.state.files)
							}
						case padInspectorTasks:
							if d := owner.model.Details[sid]; d.Plan != nil {
								return len(d.Plan.Steps)
							}
						case padInspectorAgents:
							n := 0
							for _, w := range owner.model.Details[sid].Works {
								if w.Kind == "agent" {
									n++
								}
							}
							return n
						case padInspectorBackground:
							n := 0
							for _, w := range owner.model.Details[sid].Works {
								if w.Kind == "background" {
									n++
								}
							}
							return n
						}
						return 0
					}
					padTopBar("pad-inspector-header", func() {
						ui.Row().Key("pad-inspector-tabs").Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Gap(2), s.Align(s.Center)).Children(func() {
							for _, t := range tabs {
								t := t
								isActive := func() bool { return activeTabFn() == t.id }
								showLabel := func() bool { return showAllLabelsMemo.Get() || isActive() }
								inkFn := func() s.Color {
									if isActive() {
										return p.ink
									}
									return p.secondary
								}
								btn := ui.ButtonBase().Key("insp-tab-"+t.id).Style(
									s.Height(32), s.Padding(0, 7, 0, 7), s.Radius(8),
									s.Align(s.Center), s.Gap(4), s.NoShrink(true),
									s.Background(func() s.Color {
										if isActive() {
											return p.selected
										}
										return p.selected.Alpha(0)
									}),
									ui.Animate(&ui.Transition{
										Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
										Colors:    true,
										Position:  true,
										Width:     true,
									}),
								).Role(ui.RoleTab).Label(t.a11y).AccessSelected(isActive).
									OnClick(func() {
										mygo.Haptics.Selection()
										root.padInspectorTab = t.id
										if t.id == padInspectorChanges {
											root.ensurePadInspectorReview()
										}
										root.refresh()
									})
								applyButtonPress(btn)
								btn.Children(func() {
									ui.Icon(t.icon).Style(s.Width(14), s.Height(14), s.TextColor(inkFn), s.NoShrink(true)).PassThrough(true)
									ui.Show(showLabel, func() {
										ui.Text(t.title).Key("insp-lbl-"+t.id).Style(
											oneLineStyle,
											s.FontSize(12.5),
											s.TextColor(inkFn),
											s.FontWeight(func() s.Weight {
												if isActive() {
													return 620
												}
												return 500
											}),
											s.Enter(s.Collapse(true), s.Opacity(0)),
											s.Exit(s.Collapse(true), s.Opacity(0)),
											ui.Animate(&ui.Transition{
												Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
												Width:     true,
												Opacity:   true,
											}),
										).PassThrough(true)
									})
									ui.DynamicOn(func() int { return tabBadgeFn(t.id) }, func(badge int) {
										if badge > 0 {
											oneLine(fmt.Sprint(badge), 11, p.secondary).PassThrough(true)
										}
									})
								})
							}
						})
						ui.Row().Key("pad-inspector-actions").Style(s.NoShrink(true), s.Gap(2), s.Align(s.Center)).Children(func() {
							ui.Dynamic(func() {
								sig.padInspectorTab.Get()
								sig.reviewRev.Get()
								sig.padLayoutRev.Get()
								current, _, _, tab := resolveInspectorContext()
								if tab == padInspectorChanges && current.state != nil {
									r := current.state
									iconButton("选择比较范围", compareSymbol, 16, func() { current.owner.openDiffComparison(r) }).Key("insp-compare").Style(s.Width(actionWidth), s.Height(actionHeight))
									iconButton("刷新改动", refreshSymbol, 16, func() { current.owner.refreshReview(r) }).Key("insp-refresh").Style(s.Width(actionWidth), s.Height(actionHeight)).Disabled(r.loading)
								}
							})
							iconButton("关闭检查器", closeSymbol, 16, closeInspector).Key("insp-close").Style(s.Width(actionWidth), s.Height(actionHeight))
						})
					})
				})

				type inspectorBodyKey struct {
					tab         string
					owner       *mobileApp
					sid         string
					reviewOwner *mobileApp
					reviewState *reviewState
				}
				padInspectorTabIndex := func(tab string) int {
					switch tab {
					case padInspectorTasks:
						return 1
					case padInspectorAgents:
						return 2
					case padInspectorBackground:
						return 3
					default:
						return 0
					}
				}
				ui.Column().Key("pad-inspector-body").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					mobileSettingsPanel(func() (string, int) {
						sig.padInspectorTab.Get()
						sig.reviewRev.Get()
						sig.padLayoutRev.Get()
						sig.activeSessionID.Get()
						_, _, _, tab := resolveInspectorContext()
						return tab, padInspectorTabIndex(tab)
					}, func(activeTab string) {
						ui.DynamicOn(func() inspectorBodyKey {
							sig.padInspectorTab.Get()
							sig.reviewRev.Get()
							sig.padLayoutRev.Get()
							sig.activeSessionID.Get()
							current, owner, sid, _ := resolveInspectorContext()
							r := current.state
							reviewOwner := current.owner
							if activeTab == padInspectorChanges && r == nil && root.padInspectorOpen {
								ensured := root.ensurePadInspectorReview()
								r, reviewOwner = ensured.state, ensured.owner
							}
							return inspectorBodyKey{
								tab:         activeTab,
								owner:       owner,
								sid:         sid,
								reviewOwner: reviewOwner,
								reviewState: r,
							}
						}, func(bk inspectorBodyKey) {
							switch bk.tab {
							case padInspectorChanges:
								if bk.reviewState != nil && bk.reviewOwner != nil {
									bk.reviewOwner.reviewContent(bk.reviewState, nil)
								} else {
									ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										label("暂无文件改动", controlTextSize, p.secondary)
									})
								}
							case padInspectorTasks:
								ui.ScrollView().Key("pad-inspector-tasks").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(10, 16, 24)).Children(func() {
									ui.Dynamic(func() {
										sig.devicesRev.Get()
										if bk.sid != "" && bk.owner != nil {
											bk.owner.transcriptRev(bk.sid).Get()
										}
										if bk.owner == nil {
											return
										}
										d := bk.owner.model.Details[bk.sid]
										mobileSection("计划步骤")
										if d.Plan == nil {
											mobileMessage("本轮暂无计划")
										} else {
											if d.Plan.Narrative != "" {
												markdown.View(d.Plan.Narrative, &markdown.Options{Theme: mobileMarkdownTheme(markdown.Theme{})}).Key("plan-narrative").Selectable()
											}
											if d.Plan.Explanation != "" {
												mobileMessage(d.Plan.Explanation)
											}
											for _, step := range d.Plan.Steps {
												mobilePlanStep(step, bk.owner.model.Connected)
											}
											if d.Plan.Truncated {
												mobileMessage("任务内容过长，已截断显示")
											}
										}
									})
								})
							case padInspectorAgents:
								ui.ScrollView().Key("pad-inspector-agents").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(10, 16, 24)).Children(func() {
									ui.Dynamic(func() {
										sig.requestsRev.Get()
										sig.devicesRev.Get()
										if bk.sid != "" && bk.owner != nil {
											bk.owner.transcriptRev(bk.sid).Get()
										}
										if bk.owner != nil {
											bk.owner.workRows(root.detail, bk.sid, "agent")
										}
									})
								})
							case padInspectorBackground:
								ui.ScrollView().Key("pad-inspector-bg").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(10, 16, 24)).Children(func() {
									ui.Dynamic(func() {
										sig.requestsRev.Get()
										sig.devicesRev.Get()
										if bk.sid != "" && bk.owner != nil {
											bk.owner.transcriptRev(bk.sid).Get()
										}
										if bk.owner != nil {
											bk.owner.workRows(root.detail, bk.sid, "background")
										}
									})
								})
							}
						})
					})
				})
			})
		})

		// Left hairline divider + draggable resize handle
		hoveredSig := ui.NewSignal(false)
		var dragStartX, dragStartW float32
		grip := ui.Column().Key("pad-inspector-resize").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(8), s.Cursor(s.CursorResizeEW)).
			Focusable().Role(ui.RoleSplitter).Label("调整右侧检查器宽度").
			OnHover(func(in bool) { hoveredSig.Set(in) }).
			OnPointer(func(ev ui.PointerEvent) {
				avail := ui.Untrack(size.Get).Width
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					dragStartX = ev.Window.X
					dragStartW = mobileclient.PadInspectorWidth(avail, root.padInspectorWidth)
					root.padInspectorDragging = true
					dragWidthSig.Set(dragStartW)
					draggingSig.Set(true)
				case ui.PointerMove:
					if !draggingSig.Peek() {
						return
					}
					dx := ev.Window.X - dragStartX
					next := mobileclient.PadInspectorWidth(avail, dragStartW-dx)
					root.padInspectorWidth = next
					dragWidthSig.Set(next)
				case ui.PointerRelease, ui.PointerCancel:
					if !draggingSig.Peek() {
						return
					}
					finalW := dragWidthSig.Peek()
					root.padInspectorDragging = false
					draggingSig.Set(false)
					animWidth.Jump(finalW)
					root.refresh()
				}
			}).
			OnShortcut(0, ui.KeyLeft, func() {
				avail := ui.Untrack(size.Get).Width
				cur := mobileclient.PadInspectorWidth(avail, root.padInspectorWidth)
				next := mobileclient.PadInspectorWidth(avail, cur+12)
				root.padInspectorWidth = next
				animWidth.Jump(next)
				root.refresh()
			}).
			OnShortcut(0, ui.KeyRight, func() {
				avail := ui.Untrack(size.Get).Width
				cur := mobileclient.PadInspectorWidth(avail, root.padInspectorWidth)
				next := mobileclient.PadInspectorWidth(avail, cur-12)
				root.padInspectorWidth = next
				animWidth.Jump(next)
				root.refresh()
			})
		_ = grip

		lineColor := ui.AnimateColorTo(func() s.Color {
			if draggingSig.Get() || hoveredSig.Get() {
				return p.secondary.Alpha(0.65)
			}
			return p.line
		}, mobileNonMotion(120*time.Millisecond))
		ui.Box().Key("pad-inspector-border").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0),
			s.Width(func() float32 {
				if draggingSig.Get() {
					return 2
				}
				return 1
			}),
			s.Background(lineColor.Get),
		).PassThrough(true)
	})
}

var padParallelSymbol = mobileSymbol(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M12 3v18"/>`)

const padDockClearance = 84

func (root *mobileApp) landscapeSidebar() {
	sig := root.signals()
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
		for index, route := range []string{padRouteSessions, padRouteDevices, padRouteSettings} {
			target := func() float32 {
				return 100 * float32(cmp.Compare(index, padRouteIndex(sig.padRoute.Get())))
			}
			offset := ui.NewAnimated(ui.Untrack(target), ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut})
			ui.Watch(target, func(next, prev float32) {
				// Skip the middle page when jumping directly between the outer tabs.
				if next != 0 && prev != 0 {
					offset.Jump(next)
				} else {
					offset.Set(next)
				}
			})
			inactive := func() bool { return sig.padRoute.Get() != route }
			hidden := func() bool { return inactive() && offset.Settled() }
			page := ui.Column().Key("pad-sidebar:"+route).Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill),
				ui.LivePose(func() s.Transform { return s.Transform{XPercent: offset.Get()} }),
			).Hidden(hidden).IgnoreInput(inactive).AccessHidden(inactive)
			page.Children(func() {
				// Keep the list mounted to preserve the reading position.
				if route == padRouteSessions {
					root.sessionList()
					return
				}
				ui.Show(func() bool { return !hidden() }, func() {
					if route == padRouteSettings {
						root.padSettingsSidebar(true)
						return
					}
					padTopBar("pad-devices-header", func() {
						oneLine("设备", 20, mobilePalette.ink).Style(s.FontWeight(650), s.Grow(1))
					})
					root.padDeviceSidebar(true)
				})
			})
		}
	})
}

func (a *mobileApp) padDevicesView() {
	root := a.splitRoot()
	p := mobilePalette
	root.maintainSessionCatalogs()

	ui.Column().Key("pad-devices-shell").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
		padTopBar("pad-devices-header", func() {
			root.padHeaderButton("切换侧栏", panelSymbol, func() { root.callUIKit("toggleSidebar", nil, nil) })
			oneLine("设备", conversationTitle, p.ink).Style(s.FontWeight(650), s.Grow(1))
			mobileHeaderButton("添加设备", plusSymbol, func() {
				root.openPair(root.detail, mobileclient.Endpoint{})
			})
		})
		ui.Row().Key("pad-devices-split").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Key("pad-devices-master").Style(s.Width(272), s.NoShrink(true), s.Height(s.Percent(100)), s.Background(p.panel), s.BorderColor(p.line), s.BorderWidth(0, 1, 0, 0)).Children(func() {
				root.padDeviceSidebar(false)
			})

			root.padDeviceDetail()
		})
	})
}

func (root *mobileApp) padDevices() []savedMobileDevice {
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
		return []savedMobileDevice{{Endpoint: ep, Name: focus.deviceName()}}
	}

	return devices
}

func (root *mobileApp) ensurePadDeviceSelection() {
	if root.padSelectedDeviceID != "" {
		return
	}
	devices := root.padDevices()

	if len(devices) > 0 {
		root.padSelectedDeviceID = devices[0].Endpoint.DeviceID
	} else {
		root.padSelectedDeviceID = padDeviceTailnet
	}
}

func (root *mobileApp) padDeviceTitle() string {
	root.signals().padLayoutRev.Get()
	switch root.padSelectedDeviceID {
	case padDeviceTailnet:
		return "Tailnet"
	case padDeviceSchedules:
		return "定时任务"
	case padDeviceForwards:
		return "端口转发"
	default:
		return "设备详情"
	}
}

func (root *mobileApp) padDeviceSidebar(floating bool) {
	c := ui.Current()
	p := mobilePalette
	sig := root.signals()
	querySig := root.stringSignal("pad-device-query", &root.padDeviceQuery)
	management := ui.NewSignal("")
	var managementPage *mygo.Window
	top, bottom := float32(10), float32(20)
	if floating {
		top, bottom = 0, padDockClearance/c.Zoom()
	}
	ui.Column().Key("pad-devices-search-wrap").Style(s.Padding(top, 12, 6, 12), s.NoShrink(true)).Children(func() {
		drawSearch := func() {
			row := ui.Row().Key("pad-devices-search")
			if floating {
				row.Style(s.Grow(1), s.MinWidth(0))
			}
			mobileSearchField(row, querySig, "搜索设备", "搜索设备", func() {
				ui.Show(func() bool { return querySig.Get() != "" }, func() {
					iconButton("清除设备搜索", closeSymbol, 13, func() {
						root.padDeviceQuery = ""
						querySig.Set("")
						root.refresh()
					}).Key("clear-pad-device-search").KeepFocus()
				})
			})
		}
		if floating {
			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				drawSearch()
				root.padHeaderButton("添加设备", plusSymbol, func() { root.openPair(root.detail, mobileclient.Endpoint{}) })
			})
		} else {
			drawSearch()
		}
	})
	ui.ScrollView().Key("pad-devices-list").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(4, 10, bottom, 10)).Children(func() {
		selection := func() string {
			sig.devicesRev.Get()
			sig.padLayoutRev.Get()
			root.ensurePadDeviceSelection()
			if id := management.Get(); id != "" {
				return id
			}
			return root.padSelectedDeviceID
		}
		search := func() string { return strings.ToLower(strings.TrimSpace(querySig.Get())) }
		mobileSection("远程设备")
		ui.For(func() []deviceListRow {
			return root.deviceRows(root.padDevices(), c.Now(), search(), selection(), false)
		}, deviceListRow.key, func(item deviceListRow) {
			name, subtitle, status, statusInk, glyph, selected := item.name, item.subtitle, item.status, item.statusInk, item.glyph, item.selected
			bg := p.selected.Alpha(0)
			if selected {
				bg = p.selected
			}
			row := ui.ButtonBase().Key("pad-dev-"+item.id).Style(s.Width(s.Fill), s.MinHeight(50), s.Padding(8, 10), s.Radius(10), s.Align(s.Center), s.Gap(10), s.Background(bg)).
				Role(ui.RoleTab).Label(name).Value(status + "，" + subtitle).AccessSelected(selected).
				OnClick(func() {
					if floating {
						root.revealPadDetail()
					}
					root.padSelectedDeviceID = item.id
					root.setupError = ""
					if item.id != padDeviceFocus && root.poolDevice(item.id) == nil {
						if _, err := root.acquireDevice(item.id, acquirePage); err != nil {
							root.setupError = err.Error()
						}
					}
					root.refresh()
				})
			applyButtonPress(row)
			row.Children(func() {
				ui.Icon(glyph).Style(s.Width(17), s.Height(17), s.TextColor(p.secondary), s.NoShrink(true)).PassThrough(true)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).PassThrough(true).Children(func() {
					oneLine(name, controlTextSize, p.ink).Style(s.FontWeight(560)).PassThrough(true)
					if subtitle != "" {
						oneLine(subtitle, captionTextSize, p.secondary).PassThrough(true)
					}
				})
				oneLine(status, captionTextSize, statusInk).Style(s.NoShrink(true)).PassThrough(true)
			})
		})
		type navState struct{ selected, query, tailnet string }
		ui.DynamicOn(func() navState {
			selected := selection()
			status, _ := root.tailnetRowStatus(p)
			return navState{selected, search(), status}
		}, func(nav navState) {
			selectedID, query := nav.selected, nav.query
			mobileGroupHeading("网络与自动化")
			tnStatus, tnInk := root.tailnetRowStatus(p)
			for _, entry := range []struct {
				id, title, badge string
				badgeInk         s.Color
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
				selected := selectedID == entry.id
				bg := p.selected.Alpha(0)
				if selected {
					bg = p.selected
				}
				row := ui.ButtonBase().Key("pad-nav-"+entry.id).Style(s.Width(s.Fill), s.MinHeight(42), s.Padding(6, 10), s.Radius(10), s.Align(s.Center), s.Gap(10), s.Background(bg)).
					Role(ui.RoleTab).Label(entry.title).AccessSelected(selected).
					OnClick(func() {
						if floating {
							page := root.openPadManagement(entry.id)
							managementPage = page
							management.Set(entry.id)
							page.OnClosed(func() {
								if managementPage == page {
									managementPage = nil
									management.Set("")
								}
							})
							return
						}
						root.padSelectedDeviceID = entry.id
						root.refresh()
					})
				applyButtonPress(row)
				row.Children(func() {
					ui.Icon(entry.icon).Style(s.Width(16), s.Height(16), s.TextColor(p.secondary), s.NoShrink(true)).PassThrough(true)
					oneLine(entry.title, controlTextSize, p.ink).Style(s.Grow(1)).PassThrough(true)
					if entry.badge != "" {
						oneLine(entry.badge, captionTextSize, entry.badgeInk).Style(s.NoShrink(true)).PassThrough(true)
					}
				})
			}
		})
	})
}

func (root *mobileApp) openPadManagement(id string) *mygo.Window {
	root.revealPadDetail()
	switch id {
	case padDeviceTailnet:
		return root.openTailnetPage(root.detail, nil)
	case padDeviceSchedules:
		return root.openSchedules(root.detail, "")
	default:
		return root.openPortForwards(root.detail)
	}
}

func (root *mobileApp) padDeviceDetail() {
	sig := root.signals()
	p := mobilePalette
	ui.Column().Key("pad-devices-detail").Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Percent(100)), s.Background(p.canvas)).Children(func() {
		type detailPage struct {
			id, name, icon, problem string
			dev                     *mobileApp
			tailnetRev              uint64
		}
		ui.DynamicOn(func() detailPage {
			rev := sig.devicesRev.Get()
			sig.padLayoutRev.Get()
			page := detailPage{id: root.padSelectedDeviceID}
			if page.id == padDeviceTailnet {
				page.tailnetRev = rev
				return page
			}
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
			page.dev = dev
			if dev != nil {
				page.name = dev.deviceName()
				page.icon = string(root.savedDevice(dev.endpoint.DeviceID).Icon)
			} else {
				page.problem = root.setupError
			}
			return page
		}, func(page detailPage) {
			switch page.id {
			case padDeviceTailnet:
				mobilePageBody(func() {
					mobileSection("Tailnet 应用内节点")
					tnStatus, tnInk := root.tailnetRowStatus(p)
					if tnStatus == "" {
						tnStatus = "未连接"
					}
					mobileDetailRow("当前状态", "设备发现与加密隧道", "Tailnet 状态", networkSymbol, nil, func() {
						oneLine(tnStatus, 13, tnInk)
					})
					if root.tailnetStatus.Hostname != "" {
						mobileRow("本机节点", root.tailnetStatus.Hostname, root.tailnetStatus.Address, deviceSymbol, nil)
					}
					mobileRow("已发现节点", fmt.Sprintf("%d 台设备", len(root.tailnetLastPeers)), "", layersSymbol, nil)
					ui.Row().Style(s.Padding(12, 0)).Children(func() {
						primaryAction("管理 Tailnet 与节点", func() { root.openTailnet(root.detail) })
					})
				})
			case padDeviceSchedules:
				mobilePageBody(func() {
					mobileSection("定时任务")
					mobileMessage("跨设备查看和管理自动化定时任务。")
					ui.Row().Style(s.Padding(12, 0)).Children(func() {
						primaryAction("打开定时任务列表", func() { root.openSchedules(root.detail, "") })
					})
				})
			case padDeviceForwards:
				mobilePageBody(func() {
					mobileSection("端口转发")
					mobileMessage("管理远程设备的本地端口映射与隧道转发。")
					ui.Row().Style(s.Padding(12, 0)).Children(func() {
						primaryAction("管理端口转发", func() { root.openPortForwards(root.detail) })
					})
				})
			default:
				dev := page.dev
				if dev == nil {
					if acquired, err := root.acquireDevice(root.padSelectedDeviceID, acquirePage); err == nil {
						dev = acquired
						root.setupError = ""
					} else if err != nil {
						root.setupError = err.Error()
					}
				}
				if dev == nil {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
						msg := "请选择远程设备"
						if root.setupError != "" {
							msg = root.setupError
						}
						label(msg, controlTextSize, p.secondary)
					})
					return
				}
				ui.ScrollView().Key("pad-device-scroll-"+dev.endpoint.DeviceID).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					mobilePageContent(34).Children(func() {
						ui.Row().Key("pad-dev-title-row").Style(s.Width(s.Fill), s.Padding(4, 0, 8, 0), s.Align(s.Center), s.Gap(10)).Children(func() {
							_, glyph := mobileDeviceIcon(root.savedDevice(dev.endpoint.DeviceID).Icon)
							ui.Icon(glyph).Style(s.Width(20), s.Height(20), s.TextColor(p.ink), s.NoShrink(true))
							oneLine(dev.deviceName(), 19, p.ink).Style(s.FontWeight(650), s.Grow(1))
							if dev.endpoint.DeviceID != "" && root.savedDevice(dev.endpoint.DeviceID).Endpoint.DeviceID == dev.endpoint.DeviceID {
								secondaryAction("编辑设备", func() {
									dev.openDeviceAppearance(root.detail, dev.endpoint.DeviceID)
								})
							}
						})
						dev.drawDeviceDetailBody(root.detail)
					})
				})
			}
		})
	})
}

func (a *mobileApp) openPadSettings(section string) {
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
	if root.landscapePad() {
		root.revealPadDetail()
		root.padRoute = padRouteSettings
		root.syncPadSidebarForDetail()
		root.refresh()
		return
	}
	if root.padSettingsPage != nil {
		root.refresh()
		return
	}

	var w *mygo.Window

	closeSheet := func() {
		if w != nil {
			root.callUIKit("dismissForm", map[string]uintptr{"window": w.NativeHandle()}, nil)
		}
	}

	w = root.page("设置", func() {
		p := mobilePalette
		ui.Row().Key("pad-settings-sheet").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
			root.padSettingsSidebar(false)
			root.padSettingsDetail(w, closeSheet)
		})
	})

	root.padSettingsPage = w
	w.OnClosed(func() {
		if root.padSettingsPage == w {
			root.padSettingsPage = nil
			if !root.landscapePad() {
				root.padSettingsQuery = ""
			}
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

var padCategories = []struct {
	id, title string
	icon      *ui.SVG
}{
	{padSettingsAppearance, settingsAppearance, appearanceSymbol},
	{padSettingsConnections, settingsConnections, linkSymbol},
	{padSettingsNotifications, "通知偏好", infoSymbol},
	{padSettingsShortcuts, settingsShortcuts, keyboardSymbol},
	{padSettingsStorage, settingsLocalStorage, filesSymbol},
	{padSettingsAbout, settingsAbout, infoSymbol},
}

func (root *mobileApp) padSettingsSidebar(floating bool) {
	sig := root.signals()
	p := mobilePalette
	querySig := root.stringSignal("pad-settings-query", &root.padSettingsQuery)
	top, bottom := float32(14), float32(16)
	if floating {
		top, bottom = 0, padDockClearance/ui.Current().Zoom()
		padTopBar("pad-settings-title", func() { oneLine("设置", 20, p.ink).Style(s.FontWeight(650)) })
	}
	sidebar := ui.Column().Key("pad-settings-sidebar").Style(s.Height(s.Fill))
	if floating {
		sidebar.Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
	} else {
		sidebar.Style(s.Width(208), s.NoShrink(true), s.Background(p.panel), s.BorderColor(p.line), s.BorderWidth(0, 1, 0, 0))
	}
	sidebar.Children(func() {
		ui.Column().Key("pad-settings-search-box").Style(s.Padding(top, 12, 8, 12), s.Gap(10), s.NoShrink(true)).Children(func() {
			if !floating {
				oneLine("设置", 17, p.ink).Style(s.FontWeight(650), s.Padding(0, 4, 0, 4))
			}
			mobileSearchField(ui.Row().Key("pad-settings-search"), querySig, "搜索设置", "搜索设置", func() {
				ui.Show(func() bool { return querySig.Get() != "" }, func() {
					iconButton("清除设置搜索", closeSymbol, 13, func() {
						root.padSettingsQuery = ""
						querySig.Set("")
					}).Key("clear-pad-settings-search").KeepFocus()
				})
			})
		})
		ui.ScrollView().Key("pad-settings-nav").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(4, 10, bottom, 10)).Children(func() {
			for _, cat := range padCategories {
				cat := cat
				isSelected := ui.NewMemo(func() bool {
					sig.padLayoutRev.Get()
					return querySig.Get() == "" && root.padSettingsSection == cat.id
				})
				inkFn := func() s.Color {
					if isSelected.Get() {
						return p.ink
					}
					return p.secondary
				}
				row := ui.ButtonBase().Key("pad-set-cat-"+cat.id).Style(
					s.Width(s.Fill), s.MinHeight(mobileTapSize()), s.Padding(6, 10), s.Radius(8),
					s.Align(s.Center), s.Justify(s.Start), s.Gap(9),
					s.Background(func() s.Color {
						if isSelected.Get() {
							return p.selected
						}
						return p.selected.Alpha(0)
					}),
				).Role(ui.RoleTab).Label(cat.title).AccessSelected(isSelected).
					OnClick(func() {
						mygo.Haptics.Selection()
						root.padSettingsQuery = ""
						querySig.Set("")
						if floating {
							root.revealPadDetail()
						}
						root.padSettingsSection = cat.id
						root.refresh()
					})
				applyButtonPress(row)
				row.Children(func() {
					ui.Icon(cat.icon).Style(s.Width(16), s.Height(16), s.TextColor(inkFn), s.NoShrink(true)).PassThrough(true)
					oneLine(cat.title, controlTextSize, p.ink).Style(
						s.TextColor(inkFn),
						s.FontWeight(func() s.Weight {
							if isSelected.Get() {
								return 600
							}
							return 500
						}),
						s.Grow(1),
					).PassThrough(true)
				})
			}
		})
	})

}

func (root *mobileApp) padSettingsDetail(w *mygo.Window, closeSheet func()) {
	var shortcutError string
	showPreview := closeSheet == nil
	var target string
	sig := root.signals()
	p := mobilePalette
	querySig := root.stringSignal("pad-settings-query", &root.padSettingsQuery)
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }

	version := mygo.App.Version()
	if version == "" {
		version = "开发版"
	}
	ui.Column().Key("pad-settings-detail").Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Percent(100)), s.Background(p.canvas)).Children(func() {
		padTopBar("pad-settings-header", func() {
			if closeSheet == nil {
				root.padHeaderButton("切换侧栏", panelSymbol, func() { root.callUIKit("toggleSidebar", nil, nil) })
			}
			oneLineDyn(func() string {
				localRev.Get()
				sig.padLayoutRev.Get()
				if strings.TrimSpace(querySig.Get()) != "" {
					return "搜索结果"
				}
				for _, cat := range padCategories {
					if cat.id == root.padSettingsSection {
						return cat.title
					}
				}
				return settingsAppearance
			}, 16, p.ink).Style(s.FontWeight(650), s.Grow(1))
			if closeSheet != nil {
				action("完成", closeSheet).Key("pad-settings-done")
			}
		})
		ui.ScrollView().Key("pad-settings-body").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
			body := ui.Column().Style(s.Width(s.Fill), s.Padding(12, 24, 28, 24))
			if closeSheet == nil {
				body.Style(s.MaxWidth(748), s.AlignSelf(s.Center))
			}
			body.Children(func() {
				ui.Dynamic(func() {
					localRev.Get()
					sig.settingsRev.Get()
					sig.padLayoutRev.Get()
					q := querySig.Get()
					if query := strings.Fields(strings.ToLower(q)); len(query) != 0 {
						root.settingsResults(query, version, func(setting mobileSetting) {
							root.padSettingsQuery = ""
							querySig.Set("")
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
							}
							bumpLocal()
							root.refresh()
						})
						return
					}
					switch root.padSettingsSection {
					case padSettingsAppearance:
						root.drawInputSettingsBody(w, &target, &shortcutError, &showPreview)
					case padSettingsConnections:
						root.drawConnectionSettingsBody(&target)
					case padSettingsNotifications:
						prefs := root.preferences.Notifications
						commit := func() { _ = root.savePreferences(); bumpLocal(); root.refresh() }
						mobileSection("系统通知")
						if prefs != nil {
							enabledSig := ui.NewSignal(prefs.Enabled)
							formRow("允许通知", func() {
								mobileSwitch("允许通知", enabledSig, func() {
									if enabledSig.Peek() {
										root.callUIKit("authorizeNotifications", nil, func(err error) {
											if err == nil {
												prefs.Enabled = true
												commit()
											} else {
												enabledSig.Set(false)
											}
										})
									} else {
										prefs.Enabled = false
										commit()
									}
								})
							}).Key("pad-notif-enabled")
							mobileToggle("前台也通知", root.boolSignal("pad-notif-fg", &prefs.Foreground), commit).Key("pad-notif-fg").Disabled(!prefs.Enabled)
							mobileToggle("提示音", root.boolSignal("pad-notif-sound", &prefs.Sound), commit).Key("pad-notif-sound").Disabled(!prefs.Enabled)
							mobileGroupHeading("事件")
							mobileToggle("回复完成", root.boolSignal("pad-notif-done", &prefs.Completed), commit).Key("pad-notif-done").Disabled(!prefs.Enabled)
							mobileToggle("需要回答或授权", root.boolSignal("pad-notif-att", &prefs.Attention), commit).Key("pad-notif-att").Disabled(!prefs.Enabled)
							mobileToggle("执行失败", root.boolSignal("pad-notif-fail", &prefs.Failed), commit).Key("pad-notif-fail").Disabled(!prefs.Enabled)
						}
						ui.Row().Style(s.Padding(14, 0, 0)).Children(func() {
							secondaryAction("打开系统通知授权与测试", func() {
								root.openNotificationSettings(w, "")
							})
						})
					case padSettingsShortcuts:
						mobileSection("会话导航")
						for _, shortcut := range conversationShortcuts {
							mobileRow(shortcut.Title, "", shortcut.binding(), nil, nil).Key("sc-nav-" + shortcut.Title)
						}
						mobileGroupHeading("界面")
						for _, shortcut := range interfaceShortcuts {
							mobileRow(shortcut.Title, "", shortcut.binding(), nil, nil).Key("sc-ui-" + shortcut.Title)
						}
					case padSettingsStorage:
						root.localStorageView(w)
					case padSettingsAbout:
						mobileSection(settingsAbout)
						mobileRow("版本", "", version, infoSymbol, nil).Key("about-version")
						root.appUpdateRow()
						mobileRow("第三方许可", "", "", filesSymbol, func() {
							root.openThirdPartyLicenses(w)
						}).Key("about-licenses")
					}
				})
			})
		})
	})
}

// Show each theme against its own canvas, independent of the current appearance.
func padThemeChoices(selected string, choose func(string)) ui.Element {
	p := mobilePalette
	return ui.Row().Key("theme").Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		for _, theme := range []string{"system", "light", "dark"} {
			name := appearanceName(theme)
			active := name == selected
			button := mobileButton(name, func() { choose(theme) }).Style(s.Basis(0), s.Grow(1), s.MinWidth(0)).AccessSelected(active)
			button.Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).PassThrough(true).Children(func() {
					border := p.line
					if active {
						border = p.ink
					}
					ui.Row().Style(s.Width(s.Fill), s.Height(86), s.Align(s.Stretch), s.BorderWidth(1.5), s.BorderColor(border), s.Radius(12), s.Padding(3), s.Overflow(s.Clip)).PassThrough(true).Children(func() {
						light, dark := s.Hex("#f7f7fa"), s.Hex("#1c1c20")
						for _, left := range []bool{true, false} {
							bg, ink := light, dark
							if theme == "dark" || theme == "system" && !left {
								bg, ink = dark, light
							}
							sample := ui.Column().Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.Background(bg), s.Gap(7), s.Padding(12, 8)).PassThrough(true)
							if left {
								sample.Style(s.Radius(8, 0, 0, 8))
							} else {
								sample.Style(s.Radius(0, 8, 8, 0))
							}
							sample.Children(func() {
								if left {
									for _, width := range []float32{68, 48, 81} {
										ui.Box().Style(s.Height(4), s.Width(s.Percent(width)), s.Radius(2), s.Background(ink.Alpha(.32))).PassThrough(true)
									}
								} else {
									ui.Box().Style(s.Width(s.Percent(74)), s.Height(14), s.AlignSelf(s.End), s.Radius(7), s.Background(ink.Alpha(.13))).PassThrough(true)
									ui.Spacer()
									ui.Box().Style(s.Width(12), s.Height(12), s.AlignSelf(s.End), s.Radius(6), s.Background(ink)).PassThrough(true)
								}
							})
						}
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(3)).PassThrough(true).Children(func() {
						if active {
							ui.Icon(checkSymbol).Style(s.Width(13), s.Height(13), s.TextColor(p.ink)).PassThrough(true)
						}
						oneLine(name, 13, p.ink).PassThrough(true)
					})
				})
			})
		}
	})
}
