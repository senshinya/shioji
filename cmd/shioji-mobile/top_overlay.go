//go:build ios || android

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
		sig := a.signals()
		resolveCurrent := func() (domain.Session, domain.SessionDetail) {
			cur := s
			if cur.ID != "" {
				if latest := a.sessionByID(cur.ID); latest.ID != "" {
					cur = latest
				}
			} else if !right {
				cur = a.session()
			}
			curDetail := detail
			if cur.ID != "" && a.model != nil {
				curDetail = a.model.Details[cur.ID]
			}
			return cur, curDetail
		}
		if showConnection {
			a.connectionNotice(parent)
		}
		type historyNoticeKey struct {
			session, thread, reason string
			appearance              mobileAppearanceSnap
		}
		ui.DynamicOn(func() historyNoticeKey {
			sig.detailRev.Get()
			sig.devicesRev.Get()
			sig.overlayRev.Get()
			if s.ID != "" {
				a.transcriptRev(s.ID).Get()
			}
			cur, curDetail := resolveCurrent()
			return historyNoticeKey{cur.ID, cur.ThreadID, a.historyRefreshError(cur, curDetail), sig.appearanceSig.Get()}
		}, func(key historyNoticeKey) {
			if key.reason != "" {
				cur, curDetail := resolveCurrent()
				a.historyRefreshNotice(cur, curDetail, interactiveHistory)
			}
		})
		c := ui.Current()
		type findBarKey struct {
			find      *mobileConversationFind
			sessionID string
		}
		ui.DynamicOn(func() findBarKey {
			sig.findRev.Get()
			sig.detailRev.Get()
			sig.devicesRev.Get()
			if s.ID != "" {
				a.transcriptRev(s.ID).Get()
			}
			cur, _ := resolveCurrent()
			if cur.ID == "" {
				return findBarKey{}
			}
			curFind := *a.findSlot(right)
			if curFind == nil || !curFind.matchesScope(a, parent, cur) {
				return findBarKey{}
			}
			curFind.ctx = c
			return findBarKey{find: curFind, sessionID: cur.ID}
		}, func(k findBarKey) {
			if k.find == nil || k.sessionID == "" {
				return
			}
			cur, curDetail := resolveCurrent()
			if cur.ID != k.sessionID {
				cur = a.sessionByID(k.sessionID)
				if cur.ID != "" && a.model != nil {
					curDetail = a.model.Details[cur.ID]
				}
			}
			k.find.ctx = c
			k.find.refresh(a, cur.Revision, curDetail)
			ui.Watch(func() [3]uint64 {
				return [3]uint64{sig.findRev.Get(), sig.detailRev.Get(), a.transcriptRev(k.sessionID).Get()}
			}, func(_, _ [3]uint64) {
				if *a.findSlot(right) != k.find {
					return
				}
				latest, latestDetail := resolveCurrent()
				if latest.ID != k.sessionID {
					latest = a.sessionByID(k.sessionID)
					if latest.ID != "" && a.model != nil {
						latestDetail = a.model.Details[latest.ID]
					}
				}
				k.find.refresh(a, latest.Revision, latestDetail)
			})
			a.renderConversationFindBar(parent, cur, curDetail, right, k.find)
		})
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
