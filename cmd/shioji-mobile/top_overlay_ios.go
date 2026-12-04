package main

import (
	"time"

	"github.com/egoist/mygo"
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
	return el.Radius(cardRadius).
		Background(p.floating).
		Border(1, p.floatingEdge).
		Shadow(0, 3, 13, 0, p.floatingShadow).
		Shadow(0, 1, 2, 0, p.floatingContactShadow).
		Transition(mobilePanelTransition)
}

// conversationTopOverlay hosts ALL top-of-conversation banners/bars
// (connectionNotice, Tailnet starting/paused, Worker unavailable,
// ConnectionSyncFailed, historyRefreshNotice, parallel pane loading/error,
// and conversationFind) as a single floating frosted-glass overlay anchored
// at the top of the conversation pane, eliminating vertical layout shift on
// the underlying transcript.
func (a *mobileApp) conversationTopOverlay(
	c *ui.Context,
	parent *mygo.Window,
	s domain.Session,
	detail domain.SessionDetail,
	find *mobileConversationFind,
	right bool,
	showConnection bool,
	interactiveHistory bool,
) {
	p := palette(c)
	// Absolute container covers only the top edge and passes through empty hits
	// so scrolling and tapping the transcript remain completely unobstructed.
	overlay := ui.Column(c.Key("conversation-top-overlay")).
		Absolute().Top(0).Left(0).Right(0).ZIndex(2).
		Padding(4, 0, 0, 0).Gap(4).PassThrough()
	overlay.Children(func() {
		if showConnection {
			a.connectionNotice(c.Key("connection"), parent)
		}
		if s.ID != "" {
			a.historyRefreshNotice(c.Key("history-refresh"), s, detail, interactiveHistory)
			if right {
				if read := a.model.HistoryReads[s.ID]; !detail.HasLoadedHistory() && read != nil {
					if read.Pending {
						mobileOverlayCardStyle(
							ui.Row(c.Key("parallel-history-loading")).Margin(3, pageInset).Padding(8, 12).Gap(7).AlignItems(ui.Center),
							p,
						).Children(func() {
							ui.Spinner(c).Size(14, 14).TextColor(p.secondary).PassThrough()
							oneLine(c, "正在读取历史…", captionTextSize, p.secondary)
						})
					} else if read.Error != "" {
						mobileOverlayCardStyle(
							ui.Row(c.Key("parallel-history-error")).Margin(3, pageInset).Padding(8, 12).Gap(7).AlignItems(ui.Center),
							p,
						).Children(func() {
							ui.Icon(c, wifiOffSymbol).Size(15, 15).TextColor(p.warning).PassThrough()
							label(c, read.Error, captionTextSize, p.warning).Grow(1).MinWidth(0)
						})
					}
				}
			}
			if find != nil {
				a.renderConversationFindBar(c, parent, s, detail, right, find)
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
