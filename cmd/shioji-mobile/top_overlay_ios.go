package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) reconnectHysteresisFor(deviceID string) *mobileclient.ReconnectHysteresis {
	root := a.splitRoot()
	if root.reconnectHysteresis == nil {
		root.reconnectHysteresis = map[string]*mobileclient.ReconnectHysteresis{}
	}
	h := root.reconnectHysteresis[deviceID]
	if h == nil {
		h = &mobileclient.ReconnectHysteresis{}
		root.reconnectHysteresis[deviceID] = h
	}
	return h
}

func mobileOverlayCardStyle(el ui.Element, p colors) ui.Element {
	return el.Style(
		style.Radius(cardRadius),
		style.Background(p.floating),
		style.BorderWidth(1),
		style.BorderColor(p.floatingEdge),
		style.Shadow(
			style.BoxShadow{X: 0, Y: 3, Blur: 13, Spread: 0, Color: p.floatingShadow},
			style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: p.floatingContactShadow},
		),
		mobilePanelStyle,
	)
}

// conversationTopOverlay hosts ALL top-of-conversation banners/bars
// (connectionNotice, historyRefreshNotice and conversationFind) as a
// single floating frosted-glass overlay anchored
// at the top of the conversation pane, eliminating vertical layout shift on
// the underlying transcript.
func (a *mobileApp) conversationTopOverlay(

	parent *mygo.Window,
	s domain.Session,
	detail domain.SessionDetail,
	find *mobileConversationFind,
	right bool,
	showConnection bool,
	interactiveHistory bool,
) {
	// Absolute container covers only the top edge and passes through empty hits
	// so scrolling and tapping the transcript remain completely unobstructed.
	overlay := ui.Column().Key("conversation-top-overlay").
		Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.ZIndex(2), style.Padding(4, 0, 0, 0), style.Gap(4)).PassThrough(true)
	overlay.Children(func() {
		if showConnection {
			a.connectionNotice(parent)
		}
		if s.ID != "" {
			a.historyRefreshNotice(s, detail, interactiveHistory)
			if find != nil {
				a.renderConversationFindBar(parent, s, detail, right, find)
			}
		}
	})
}

func (a *mobileApp) anyPoolDeviceDisconnected() bool {
	for _, dev := range a.splitRoot().allPoolDevices() {
		if dev != nil && !dev.model.Connected {
			return true
		}
	}
	return false
}

// handleNetworkPathChanged reacts to iOS NWPathMonitor changes surfaced via
// mygo.Network.OnChanged (Wi-Fi <-> 5G switches, offline -> online recovery).
func (a *mobileApp) handleNetworkPathChanged(status mygo.NetworkStatus) {
	root := a.splitRoot()
	prevInitialized := root.networkStatusKnown
	prevOnline := root.networkOnline
	prevMetered := root.networkMetered
	root.networkStatusKnown = true
	root.networkOnline = status.Online
	root.networkMetered = status.Metered
	if !prevInitialized {
		return
	}
	// Mark path dirty if network connectivity or transport class (Wi-Fi/Cellular) changed.
	if prevOnline != status.Online || prevMetered != status.Metered {
		root.networkPathChangedAt = time.Now().Round(0)
		if !root.backgroundedAt.IsZero() {
			root.networkPathDirty = true
			return
		}
		if status.Online && !root.preview {
			root.backgroundResyncAt = time.Now().Round(0)
			if root.tailnetNeedsBackgroundReset() {
				root.resetTailnetForForeground()
			} else {
				root.wakePoolRoutes()
			}
			root.resyncPoolDevicesAfterBackground()
			root.refresh()
		}
	}
}
