package ui

import (
	"context"
	"sync/atomic"

	"github.com/egoist/mygo"
)

type nativeNotificationDelivery struct {
	note   *mygo.Notification
	cancel context.CancelFunc
}

// AttachWindow pumps worker updates on the application thread even while the
// window is minimized. Native notifications do not depend on a rendered frame.
func (v *View) AttachWindow(window *mygo.Window, settings *Settings) {
	v.nativeWindow = window
	v.settings = settings
	v.notificationContext, v.cancelNotifications = context.WithCancel(context.Background())
	v.watchEngine(v.notificationContext)
	window.Update(v.syncArtideckResidency)
	window.OnClosed(func() {
		v.cancelNotifications()
		v.closeArtideckWebView()
	})
	if v.Controller != nil {
		var queued atomic.Bool
		v.Controller.SetInvalidate(func() {
			if !queued.CompareAndSwap(false, true) {
				return
			}
			window.Update(func() {
				queued.Store(false)
				if !window.IsDestroyed() {
					v.pumpUpdates()
				}
			})
		})
	}
}

// A command reply can call Sync before ApplyDeviceUpdate commits its device
// projection. Draining the next event there would let the reply overwrite it.
func (v *View) drainControllerUpdates(s *viewSignals) bool {
	if v.Controller == nil || v.parent != nil || v.Model == nil {
		return false
	}
	s.drainingUpdates = true
	defer func() { s.drainingUpdates = false }()
	updated := false
	for {
		select {
		case update := <-v.Controller.Updates:
			if update == nil {
				return updated
			}
			update(v.Model)
			updated = true
		default:
			return updated
		}
	}
}

func (v *View) pumpUpdates() {
	s := v.signals()
	if s.drainingUpdates {
		return
	}
	updated := v.drainControllerUpdates(s)
	v.syncArchivePolicies()
	// Sync can drain the queue before the window wake arrives. A queued
	// native notification still needs delivery, even on a minimized window.
	if !updated && s.initialized && len(v.Model.Notifications) == 0 {
		return
	}
	v.readVisibleCompletedReplies()
	// Sync reconciles only the reactive signals whose slice changed and only
	// wakes Settings or RemoteTerminal when their relevant data changed.
	v.Sync()
	if v.nativeWindow != nil && !v.nativeWindow.IsDestroyed() {
		v.deliverNotifications()
	}
	if updated && v.Saver != nil {
		v.queueStateFrame()
	}
}

func (v *View) foregroundNotificationSuppressed(id string, foreground bool) bool {
	if p := v.Model.Preferences.Notifications; p != nil && p.Foreground {
		return false
	}
	return foreground && v.sessionVisible(id)
}

func (v *View) sessionVisible(id string) bool {
	if id == "" || v.devices || v.workspaceEditor != nil || v.Model.SessionID == "" ||
		v.splitRoot().schedulePageOpen() || v.archive != nil && v.archive.open {
		return false
	}
	m := v.Model
	wide := v.viewportWidth >= 1180
	return id == m.SessionID && (wide || !m.FocusSecondary || m.SecondarySessionID == "") || id == m.SecondarySessionID && (wide || m.FocusSecondary)
}

func (v *View) deliverNotifications() {
	queue := v.Model.Notifications
	v.Model.Notifications = nil
	options := v.Model.Preferences.Notifications
	if options == nil || !options.Enabled {
		return
	}
	foreground := v.nativeWindow.IsFocused() && v.nativeWindow.IsVisible() && !v.nativeWindow.IsMinimized()
	for _, event := range queue {
		if event.SessionID != "" && v.persistenceModel().SessionMuted(event.SessionID) {
			continue
		}
		if event.Kind == "recovery" && foreground && v.devices && v.deviceSelected == event.ConnectionID {
			continue
		}
		if v.foregroundNotificationSuppressed(event.SessionID, foreground) {
			continue
		}
		if event.Kind == "completed" && !options.Completed || event.Kind == "attention" && !options.Attention || event.Kind == "failed" && !options.Failed || event.Kind == "recovery" && !options.Attention {
			continue
		}
		if !mygo.NotificationsSupported() {
			continue
		}
		id := "shioji:" + event.ConnectionID + ":" + event.SessionID + ":" + event.Kind
		for i, previous := range v.notificationDeliveries {
			if previous.note.ID() == id {
				previous.cancel()
				previous.note.Close()
				v.notificationDeliveries = append(v.notificationDeliveries[:i], v.notificationDeliveries[i+1:]...)
				break
			}
		}
		note := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: event.Title, Body: event.Body, Group: event.ConnectionID + ":" + event.SessionID, Silent: !options.Sound})
		deliveryContext, cancel := context.WithCancel(v.notificationContext)
		v.notificationDeliveries = append(v.notificationDeliveries, nativeNotificationDelivery{note: note, cancel: cancel})
		if len(v.notificationDeliveries) > 64 {
			old := v.notificationDeliveries[0]
			old.cancel()
			old.note.Close()
			v.notificationDeliveries = append([]nativeNotificationDelivery(nil), v.notificationDeliveries[1:]...)
		}
		note.OnClick(func() {
			if v.nativeWindow.IsDestroyed() {
				return
			}
			if event.Kind == "recovery" {
				v.devices = true
				v.deviceSelected = event.ConnectionID
			}
			for _, session := range v.Model.Snapshot.Sessions {
				if session.ID == event.SessionID {
					v.navigateSession(session.ID, session.WorkspaceID)
					if event.Kind == "attention" {
						v.Model.SetCollapsed(session.ID, false)
						v.revealNavigationSession(session)
					}
					break
				}
			}
			v.nativeWindow.Show()
			v.nativeWindow.Focus()
			v.Sync()
			note.Close()
		})
		go func() {
			if err := note.ShowContext(deliveryContext); err != nil && deliveryContext.Err() == nil && v.settings != nil {
				v.nativeWindow.Update(func() {
					if !v.nativeWindow.IsDestroyed() {
						v.settings.reportNotificationError(err)
					}
				})
			}
		}()
	}
}
