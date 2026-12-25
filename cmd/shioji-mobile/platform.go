//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"shioji/internal/mobileclient"
)

var uikit = mygo.Native("shiojiUIKit")

func (a *mobileApp) openNativeFilePreview(parent *mygo.Window, path, name, mime string) {
	a.tryNativeFilePreview(parent, path, name, mime, func(shown *bool, err error) {
		if err == nil && shown != nil && !*shown {
			a.linkError(errors.New("此文件不支持系统预览"))
		}
	})
}

func (a *mobileApp) tryNativeFilePreview(parent *mygo.Window, path, name, mime string, done func(*bool, error)) {
	if a.pageCurrent(parent) && path != "" {
		var shown *bool
		a.callUIKitResult("quickLook", mobilePreviewArgs(parent, path, name, mime), &shown, func(err error) {
			done(shown, err)
		})
	}
}

var pendingPreviewSourceRect ui.Rect

func setPendingPreviewSourceRect(r ui.Rect) {
	pendingPreviewSourceRect = r
}

func takePendingPreviewSourceRect() ui.Rect {
	r := pendingPreviewSourceRect
	pendingPreviewSourceRect = ui.Rect{}
	return r
}

func mobilePreviewArgs(parent *mygo.Window, path, name, mime string) map[string]any {
	var win uintptr
	if parent != nil {
		win = parent.NativeHandle()
	}
	args := map[string]any{"window": win, "path": path, "name": name, "mime": mime}
	if r := takePendingPreviewSourceRect(); r.W > 0 && r.H > 0 {
		args["sourceRect"] = map[string]float32{"x": r.X, "y": r.Y, "w": r.W, "h": r.H}
	}
	return args
}

func (a *mobileApp) callUIKit(method string, args any, done func(error)) {
	a.callUIKitResult(method, args, nil, done)
}

func (a *mobileApp) callUIKitResult(method string, args, result any, done func(error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := uikit.Call(ctx, method, args, result)
		if err != nil || done != nil {
			mygo.RunOnMain(func() {
				if err != nil {
					a.model.Error = err.Error()
					a.refresh()
				}
				if done != nil {
					done(err)
				}
			})
		}
	}()
}

func (a *mobileApp) configureUIKit() {
	args := map[string]any{"home": a.home.NativeHandle(), "devices": a.devices.NativeHandle(),
		"settings": a.settings.NativeHandle(), "minimumWidth": mobileclient.SidebarMinWidth,
		"composeIcon": tabIconImage(composeSymbol), "appearance": nativeAppearance(),
		"reduceMotion": a.preferences.ReduceMotion,
		"shortcuts":    slices.Concat(conversationShortcuts, interfaceShortcuts)}
	addPlatformIcons(args)
	if supportsSplit() {
		detail := a.page("", a.detailView)
		args["detail"] = detail.NativeHandle()
		a.detail = detail
		a.detailQueueMenu.listen(a, detail)
	}
	uikit.On("searchActive", func(raw []byte) {
		var active bool
		if json.Unmarshal(raw, &active) == nil {
			a.inlineSearch.cancel()
			if active {
				a.inlineSearch = mobileContentSearch{}
				a.sessionListMenu.publish(a, a.home, contextMenuFrame{}, ui.Rect{})
			}
			a.searching = active
			a.refresh()
		}
	})
	uikit.On("composerKeyboardDismissed", func(raw []byte) {
		var window uintptr
		if json.Unmarshal(raw, &window) == nil {
			a.composerKeyboardDismissed = window
			a.bump(a.signals().keyboardRev)
		}
	})
	uikit.On("keyboardMotion", func(raw []byte) {
		if json.Unmarshal(raw, &a.keyboardMotion) == nil {
			a.bump(a.signals().keyboardRev)
		}
	})
	uikit.On("searchQuery", func(raw []byte) {
		var query string
		if a.searching && json.Unmarshal(raw, &query) == nil {
			a.inlineSearch.change(query)
			if strings.TrimSpace(query) != "" {
				a.sessionListMenu.publish(a, a.home, contextMenuFrame{}, ui.Rect{})
			}
			a.refresh()
		}
	})
	uikit.On("searchSubmit", func(_ []byte) {
		if a.searching && strings.TrimSpace(a.inlineSearch.query) != "" {
			a.inlineSearch.submit(a, a.home)
		}
	})
	uikit.On("searchMove", func(raw []byte) {
		var direction int
		if a.searching && json.Unmarshal(raw, &direction) == nil && a.inlineSearch.move(direction, a.inlineSearch.hits()) {
			a.refresh()
		}
	})
	uikit.On("prominentCompose", func(raw []byte) {
		var enabled bool
		if json.Unmarshal(raw, &enabled) == nil && a.prominentCompose != enabled {
			a.prominentCompose = enabled
			a.refresh()
		}
	})
	uikit.On("compose", func(_ []byte) { a.openDraft(a.home) })
	uikit.On("navigationShortcut", a.navigationShortcut)
	uikit.On("linkExportCanceled", func(raw []byte) {
		var id string
		if current := a.linkExport; current != nil && json.Unmarshal(raw, &id) == nil && current.id == id {
			current.cancel()
		}
	})
	uikit.On("padTab", func(raw []byte) {
		var index int
		if a.wide && json.Unmarshal(raw, &index) == nil {
			a.selectPadTab(index)
		}
	})
	uikit.On("portraitRail", func(raw []byte) {
		var visible bool
		if json.Unmarshal(raw, &visible) == nil {
			if a.portraitRail && !visible {
				a.padReturnToList = a.chat == nil
			}
			a.portraitRail = visible
			if visible && !a.wide && a.draftPage != nil && a.draftIsForm && a.draftOwner != nil {
				// A narrow landscape window can still have the old form open.
				form := a.draftPage
				a.draftPage = nil
				a.callUIKit("dismissForm", map[string]uintptr{"window": form.NativeHandle()}, nil)
				a.draftOwner.presentDraft(a.home, false)
			}
		}
	})
	uikit.On("railTab", func(raw []byte) {
		var index int
		if a.portraitRail && !a.wide && json.Unmarshal(raw, &index) == nil {
			a.selectRailTab(index)
		}
	})
	uikit.On("wideChanged", func(raw []byte) {
		var wide bool
		if json.Unmarshal(raw, &wide) != nil {
			return
		}
		wasWide := a.wide
		if wasWide && !wide {
			a.focusDevice().suspendRightPaneFind()
			if sheet := a.padSettingsPage; sheet != nil {
				a.callUIKit("dismissForm", map[string]uintptr{"window": sheet.NativeHandle()}, nil)
			}
			a.padSidebarAutoHidden = false
			if a.portraitRail {
				a.callUIKit("selectTab", map[string]int{"index": padRouteIndex(a.padRoute)}, nil)
			} else {
				a.padRoute = padRouteSessions
			}
		}
		a.wide, a.widthReported = wide, true
		if wide && !wasWide && a.draftPage != nil && a.draftFromRail {
			// Move the same draft to the inline host without running its
			// normal back action, which restores the previous session.
			draft := a.draftPage
			a.draftPage = nil
			if a.chat == nil {
				a.callUIKit("popPage", map[string]uintptr{"window": draft.NativeHandle()}, nil)
			}
		}
		if a.draftPage == nil {
			left := a.focusDevice()
			if wide && a.chat != nil {
				left.expandReview()
				a.callUIKit("popPage", map[string]uintptr{"window": a.chat.NativeHandle()}, nil)
			} else if wasWide && !wide && a.portraitRail {
				a.restorePortraitPages()
			} else if wasWide && !wide && left.model.SessionID != "" && a.chat == nil {
				left.pushConversationPage(a.home, true, nil)
			}
		}
		a.openPreviewRoute()
		a.openQueuedNotification()
		a.refresh()
	})
	uikit.On("splitMetrics", func(raw []byte) {
		var metrics struct {
			Width          float32 `json:"width"`
			Landscape      bool    `json:"landscape"`
			SidebarVisible bool    `json:"sidebarVisible"`
		}
		if json.Unmarshal(raw, &metrics) != nil {
			return
		}
		widthChanged := a.padSceneWidth != metrics.Width || a.padLandscape != metrics.Landscape
		if a.padLandscape != metrics.Landscape {
			a.padLandscape = metrics.Landscape
			if !a.padLandscape && !a.portraitRail && a.padRoute == padRouteSettings {
				a.padRoute = padRouteSessions
			}
			if sheet := a.padSettingsPage; a.padLandscape && sheet != nil {
				a.padRoute = padRouteSettings
				a.callUIKit("dismissForm", map[string]uintptr{"window": sheet.NativeHandle()}, nil)
			}
		}
		a.padSceneWidth = metrics.Width
		a.padSidebarVisible = metrics.SidebarVisible
		if metrics.SidebarVisible && a.padSidebarAutoHidden {
			a.padSidebarAutoHidden = false
		}
		if widthChanged && a.wide {
			a.syncPadSidebarForDetail()
		}
		a.refresh()
	})
	uikit.On("formDismissed", func(raw []byte) {
		var id uintptr
		if json.Unmarshal(raw, &id) != nil {
			return
		}
		for w := range a.windows {
			if w.NativeHandle() == id {
				w.Close()
				return
			}
		}
	})
	uikit.On("terminalTitleTapped", func(raw []byte) {
		var id uintptr
		if json.Unmarshal(raw, &id) != nil {
			return
		}
		if s := a.terminalSession; s != nil && s.window != nil && s.window.NativeHandle() == id {
			s.toggleTitleDetail()
		}
	})
	uikit.On("terminalMenuAction", func(raw []byte) {
		var ev struct {
			Window uintptr `json:"window"`
			Action string  `json:"action"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		if s := a.terminalSession; s != nil && s.window != nil && s.window.NativeHandle() == ev.Window {
			s.handleMenuAction(ev.Action)
		}
	})
	a.callUIKit("configureHome", args, func(err error) {
		a.uiConfigured = err == nil
		a.openPreviewRoute()
		a.openQueuedNotification()
	})
}

func (a *mobileApp) isOtherPhoneTab(page *mygo.Window) bool {
	return runtime.GOOS == "ios" && page != nil && (page == a.devices || page == a.settings) && !isTablet()
}

func (a *mobileApp) navigationShortcut(raw []byte) {
	var event struct {
		Action string
		Window uintptr
	}
	if json.Unmarshal(raw, &event) != nil {
		return
	}
	if a.handleZoomShortcut(event.Action, event.Window) {
		return
	}
	if draft := a.draftPage; draft != nil {
		if event.Action == "attention" && event.Window == draft.NativeHandle() && a.pageCurrent(draft) {
			a.openNextAttention(draft)
		}
		return
	}
	if archive := a.archivePages[event.Window]; event.Action == "previous" && a.pageCurrent(archive) {
		archive.Pop()
		return
	}
	var source *mygo.Window
	for _, page := range []*mygo.Window{a.home, a.detail, a.chat, a.devices, a.settings} {
		if page != nil && page.NativeHandle() == event.Window && a.pageCurrent(page) {
			source = page
			break
		}
	}
	if source == nil {
		return
	}
	switch event.Action {
	case "search":
		a.toggleSessionSearch(source == a.home || source == a.detail)
	case "conversation-find":
		if source == a.chat || source == a.detail && a.wide {
			a.findShortcutPage = source
			a.bump(a.signals().findRev)
			a.refresh()
		}
	case "compose":
		if source == a.chat || a.isOtherPhoneTab(source) {
			a.openDraft(source)
			return
		}
		if a.wide {
			a.openDraft(a.home)
			return
		}
		a.callUIKit("selectTab", map[string]int{"index": 0}, func(err error) {
			if err == nil {
				a.openDraft(a.home)
			}
		})
	case "previous":
		location := a.previousConversation
		if location.SessionID == "" || a.sessionListOpening != nil {
			return
		}
		a.cancelAttentionShortcut()
		catalog := a.sessionCatalog(location.DeviceID).Snapshot
		archived := false
		for _, session := range catalog.Sessions {
			if session.ID == location.SessionID && session.WorkspaceID == location.WorkspaceID {
				archived = session.Archived
				break
			}
		}
		for _, workspace := range catalog.Workspaces {
			if workspace.ID == location.WorkspaceID {
				archived = archived || workspace.Archived
				break
			}
		}
		a.callUIKit("selectTab", map[string]int{"index": 0}, func(err error) {
			if err == nil && a.draftPage == nil {
				a.openSessionListTarget(sessionListTarget{location: location, archived: archived})
			}
		})
	case "attention":
		a.openNextAttention(source)
	case "settings":
		a.cancelAttentionShortcut()
		if a.wide {
			a.openPadSettings("")
			return
		}
		a.callUIKit("selectTab", map[string]int{"index": 2}, nil)
	}
}

func (a *mobileApp) toggleSessionSearch(fromSplit bool) {
	a.cancelAttentionShortcut()
	if fromSplit && a.wide && a.detail != nil && !a.searching {
		// Sidebar search leaves the detail surface mounted. Move the Go
		// focus off its editor before UIKit activates the search field.
		a.searchAfterDetailBlur = true
		a.bump(a.signals().detailRev)
		return
	}
	a.showSessionSearch()
}

func (a *mobileApp) showSessionSearch() {
	anchor := a.searchAnchor
	a.callUIKit("search", map[string]any{"home": a.home.NativeHandle(), "toggle": true,
		"anchor": [4]float32{anchor.X, anchor.Y, anchor.W, anchor.H}, "reduceMotion": a.preferences.ReduceMotion}, nil)
}

func (a *mobileApp) openPreviewRoute() {
	if !a.preview || !a.uiConfigured || supportsSplit() && !a.widthReported {
		return
	}
	route := a.previewRoute
	a.previewRoute = ""
	if board, ok := strings.CutPrefix(route, "board-"); ok {
		a.openPreviewBoard(board)
		return
	}
	switch route {
	case "session", "batch2-chat":
		if len(a.model.Snapshot.Sessions) != 0 {
			a.openSession(a.model.Snapshot.Sessions[0].ID)
		}
	case "compose":
		a.openDraft(a.home)
	}
}

type nativePageOptions struct {
	Window              uintptr `json:"window"`
	Title               string  `json:"title,omitempty"`
	Subtitle            string  `json:"subtitle,omitempty"`
	InlineScope         bool    `json:"inlineScope,omitempty"`
	Commit              bool    `json:"commit,omitempty"`
	ReduceMotion        bool    `json:"reduceMotion,omitempty"`
	SlideTabBarWithRoot bool    `json:"slideTabBarWithRoot,omitempty"`
}

func (a *mobileApp) configureNativePage(page *mygo.Window, options nativePageOptions, done func(error)) {
	options.Window = page.NativeHandle()
	options.ReduceMotion = a.preferences.ReduceMotion
	a.callUIKit("configurePage", options, done)
}

func (a *mobileApp) pushNative(parent, page *mygo.Window) {
	a.pushNativePage(parent, page, nativePageOptions{})
}

func (a *mobileApp) pushWithCommit(parent, page *mygo.Window, title string, commit func()) {
	mygo.SetBarItems(page, mygo.BarItem{Title: title, Icon: toolbarImage(checkSymbol), OnClick: commit})
	a.pushNativePage(parent, page, nativePageOptions{Commit: true})
}

func (a *mobileApp) pushNativePage(parent, page *mygo.Window, options nativePageOptions) {
	a.configureNativePage(page, options, func(err error) {
		if err == nil && a.pageCurrent(parent) && a.pageCurrent(page) {
			parent.Push(page)
		} else {
			page.Close()
		}
	})
}
