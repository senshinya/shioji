//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type deviceAcquireReason int

const (
	acquireFocus deviceAcquireReason = iota
	acquireParallel
	acquirePage
	acquireDraft
	acquireBackground
)

func newMobileShared() *mobileShared {
	return &mobileShared{
		preferences:    (app.ClientPreferences{}).Normalized(),
		devicePool:     mobileclient.NewConnectionPool(app.DefaultMobileMaxConnections),
		sshPool:        mobileclient.NewSSHPool(),
		poolDevices:    make(map[string]*mobileApp),
		evictedDetails: make(map[string]map[string]domain.SessionDetail),
		windows:        make(map[*mygo.Window]bool),
		windowOwner:    make(map[*mygo.Window]*mobileApp),
		sessionReloads: make(map[mobileclient.SessionReloadTarget]*mobileSessionReload),
	}
}

func (a *mobileApp) splitRoot() *mobileApp {
	if a.owner != nil {
		return a.owner
	}
	return a
}

func (a *mobileApp) isParallelPane() bool {
	return a != nil && a.mobileShared != nil && a.parallelDevice == a
}

func (a *mobileApp) poolDevice(id string) *mobileApp {
	if id == "" || a == nil || a.mobileShared == nil {
		return nil
	}
	root := a.splitRoot()
	if dev := root.poolDevices[id]; dev != nil {
		return dev
	}
	if root.preview && (root.model.Snapshot.DeviceID == id || root.endpoint.DeviceID == id) {
		return root
	}
	return nil
}

func (a *mobileApp) allPoolDevices() []*mobileApp {
	if a == nil || a.mobileShared == nil {
		return nil
	}
	root := a.splitRoot()
	if len(root.poolDevices) == 0 {
		if root.preview || root.endpoint.Address != "" {
			return []*mobileApp{root}
		}
		return nil
	}
	out := make([]*mobileApp, 0, len(root.poolDevices))
	seen := make(map[string]bool, len(root.poolDevices))
	for _, saved := range root.savedDevices.Devices {
		id := saved.Endpoint.DeviceID
		if dev := root.poolDevices[id]; dev != nil {
			out = append(out, dev)
			seen[id] = true
		}
	}
	var extra []string
	for id, dev := range root.poolDevices {
		if !seen[id] && dev != nil {
			extra = append(extra, id)
		}
	}
	slices.Sort(extra)
	for _, id := range extra {
		out = append(out, root.poolDevices[id])
	}
	return out
}

func (a *mobileApp) focusDevice() *mobileApp {
	if a == nil || a.mobileShared == nil {
		return a
	}
	root := a.splitRoot()
	if root.focusedDeviceID != "" {
		if dev := root.poolDevices[root.focusedDeviceID]; dev != nil {
			return dev
		}
	}
	if id := root.devicePool.MostRecent(); id != "" {
		if dev := root.poolDevices[id]; dev != nil {
			return dev
		}
	}
	return root
}

func (a *mobileApp) hasSavedDevices() bool {
	if a == nil || a.mobileShared == nil {
		return false
	}
	root := a.splitRoot()
	return len(root.savedDevices.Devices) > 0 || root.focusDevice().endpoint.Address != ""
}

func (a *mobileApp) setFocusedDevice(dev *mobileApp) {
	if dev == nil || a == nil || a.mobileShared == nil {
		return
	}
	root := a.splitRoot()
	id := dev.endpoint.DeviceID
	if id == "" {
		id = dev.model.Snapshot.DeviceID
	}
	if id != "" {
		root.focusedDeviceID = id
		if root.devicePool.Touch(id) {
			root.persistRecentOrder()
		}
	}
	if root.parallelDevice == dev {
		// Same device is becoming the primary focus; promote any other session
		// on the right into same-device parallel mode rather than showing the
		// same mobileApp instance in both columns.
		root.parallelDevice = nil
		if dev.model.SessionID == dev.parallel {
			dev.setParallel("")
		}
	}
}

func (a *mobileApp) loadPreferences() {
	root := a.splitRoot()
	if root.rootDirectory == "" {
		return
	}
	migrated := false
	path := filepath.Join(root.rootDirectory, "preferences.json")
	data, err := os.ReadFile(path)
	if err == nil {
		var prefs app.ClientPreferences
		if err := json.Unmarshal(data, &prefs); err == nil {
			root.preferences = prefs.Normalized()
		} else {
			root.setupError = err.Error()
		}
	} else if os.IsNotExist(err) {
		migrated = root.migrateLegacyPreferences()
	} else {
		root.setupError = err.Error()
	}
	root.prefsWriter = root.newPreferencesWriter()
	root.devicePool = mobileclient.NewConnectionPool(root.connectionLimit())
	root.syncPreferences()
	if migrated {
		_ = root.savePreferences()
	}
}

func (a *mobileApp) migrateLegacyPreferences() bool {
	root := a.splitRoot()
	var candidates []string
	if root.savedDevices.Active != "" {
		for _, d := range root.savedDevices.Devices {
			if d.Endpoint.DeviceID == root.savedDevices.Active {
				if dir, err := mobileDeviceDirectory(root.rootDirectory, d.Slot); err == nil {
					candidates = append(candidates, filepath.Join(dir, "state.json"))
				}
				break
			}
		}
	}
	candidates = append(candidates, filepath.Join(root.rootDirectory, "state.json"))
	for _, d := range root.savedDevices.Devices {
		if dir, err := mobileDeviceDirectory(root.rootDirectory, d.Slot); err == nil {
			p := filepath.Join(dir, "state.json")
			if !slices.Contains(candidates, p) {
				candidates = append(candidates, p)
			}
		}
	}
	for _, candidate := range candidates {
		m := app.NewModel()
		if err := m.Load(candidate); err == nil {
			root.preferences = m.Preferences.Normalized()
			return true
		}
	}
	root.preferences = (app.ClientPreferences{}).Normalized()
	return false
}

func (a *mobileApp) newPreferencesWriter() *app.StateWriter {
	root := a.splitRoot()
	writer := app.NewStateWriter(filepath.Join(root.rootDirectory, "preferences.json"))
	var failed atomic.Bool
	writer.SetInvalidate(func() {
		_, err := writer.Result()
		next := err != nil
		if failed.Swap(next) == next {
			return
		}
		go mygo.RunOnMain(func() {
			if root.prefsWriter == writer {
				root.refresh()
			}
		})
	})
	return writer
}

func (a *mobileApp) syncPreferences() {
	root := a.splitRoot()
	prefs := root.preferences.Normalized()
	root.preferences = prefs
	if root.model != nil {
		root.model.Preferences = prefs
		if prefs.DisablePromptSuggestions {
			clear(root.model.PromptSuggestions)
		}
	}
	for _, dev := range root.poolDevices {
		if dev != nil && dev.model != nil {
			dev.model.Preferences = prefs
			if prefs.DisablePromptSuggestions {
				clear(dev.model.PromptSuggestions)
			}
		}
	}
}

func (a *mobileApp) preferencesSaveFailed() bool {
	root := a.splitRoot()
	if root.prefsEncodingFailed {
		return true
	}
	if root.prefsWriter == nil {
		return false
	}
	_, err := root.prefsWriter.Result()
	return err != nil
}

func (a *mobileApp) savePreferences() error {
	root := a.splitRoot()
	root.syncPreferences()
	if root.prefsWriter == nil {
		return nil
	}
	data, err := json.Marshal(root.preferences)
	if root.prefsEncodingFailed != (err != nil) {
		root.prefsEncodingFailed = err != nil
		root.refresh()
	}
	if err != nil {
		return err
	}
	root.prefsWriter.Queue(data)
	return nil
}

func (a *mobileApp) connectionLimit() int {
	return a.splitRoot().preferences.MobileConnectionLimit()
}

func (a *mobileApp) setConnectionLimit(limit int) {
	root := a.splitRoot()
	next := (app.ClientPreferences{MobileMaxConnections: limit}).MobileConnectionLimit()
	if root.preferences.MobileMaxConnections == next && root.devicePool.Limit() == next {
		return
	}
	root.preferences.MobileMaxConnections = next
	_ = root.savePreferences()
	if root.preview {
		root.devicePool.SetLimit(next, nil, nil)
		root.refresh()
		return
	}
	evicted := root.devicePool.SetLimit(next, root.evictionPriority(acquireBackground), root.evictPoolDevice)
	root.fillConnectionPool()
	if len(evicted) > 0 {
		root.refreshSessionCatalogs()
	}
	root.persistRecentOrder()
	root.refresh()
}

func (a *mobileApp) enforceConnectionLimit() {
	root := a.splitRoot()
	if root.preview || root.devicePool.Len() <= root.devicePool.Limit() {
		return
	}
	evicted := root.devicePool.Trim(root.evictionPriority(acquireBackground), root.evictPoolDevice)
	if len(evicted) > 0 {
		root.persistRecentOrder()
		root.refreshSessionCatalogs()
	}
}

func (a *mobileApp) deviceHasOpenWindow(dev *mobileApp) bool {
	if dev == nil {
		return false
	}
	root := a.splitRoot()
	for w, owner := range root.windowOwner {
		if owner == dev && !root.rootPage(w) && w != root.chat && w != root.draftPage {
			return true
		}
	}
	return false
}

func (a *mobileApp) evictionPriority(reason deviceAcquireReason) func(string) int {
	root := a.splitRoot()
	var parallelID, draftID string
	if root.parallelDevice != nil {
		parallelID = root.parallelDevice.endpoint.DeviceID
	}
	if root.activeDraftWindow() != nil && root.draftOwner != nil {
		draftID = root.draftOwner.endpoint.DeviceID
	}
	return func(id string) int {
		dev := root.poolDevices[id]
		if dev == nil {
			return 0
		}
		isFocus := id != "" && id == root.focusedDeviceID || root.chat != nil && root.chatOwner == dev
		isParallel := id != "" && id == parallelID
		isDraft := id != "" && id == draftID
		hasWindow := root.deviceHasOpenWindow(dev)
		hasInFlight := len(dev.model.Pending) > 0 || dev.newSessionSend != nil

		switch reason {
		case acquireBackground:
			if isFocus || isParallel || isDraft || hasWindow || hasInFlight {
				return -1
			}
			return 0
		case acquireParallel:
			if isFocus || isDraft {
				return -1
			}
			if isParallel {
				return 1
			}
			if hasWindow || hasInFlight {
				return 2
			}
			return 0
		case acquireDraft:
			if isFocus || isParallel {
				return 2
			}
			if hasWindow || hasInFlight {
				return 1
			}
			return 0
		case acquirePage:
			if isParallel || isDraft || hasInFlight {
				return 2
			}
			if isFocus {
				return 2
			}
			if hasWindow {
				return 1
			}
			return 0
		default: // acquireFocus
			if isDraft {
				return -1
			}
			if isFocus {
				return 2
			}
			if isParallel {
				return 1
			}
			if hasWindow || hasInFlight {
				return 1
			}
			return 0
		}
	}
}

const (
	maxEvictedDetailDevices    = 6
	maxEvictedDetailsPerDevice = 4
)

func (a *mobileApp) saveEvictedDeviceDetails(deviceID string, model *app.Model) {
	root := a.splitRoot()
	if deviceID == "" || model == nil || len(model.Details) == 0 {
		return
	}
	model.PruneHistoryCache(model.SessionID)
	saved := make(map[string]domain.SessionDetail)
	add := func(sid string, d domain.SessionDetail) {
		if sid == "" || len(saved) >= maxEvictedDetailsPerDevice || !hasLatestSessionHistory(d) {
			return
		}
		if _, exists := saved[sid]; exists {
			return
		}
		d.Requests = nil
		d.HistoryLoaded = true
		if d.History != nil {
			h := *d.History
			h.Invalidated = true
			d.History = &h
		} else {
			d.History = &domain.HistoryWindow{Invalidated: true}
		}
		saved[sid] = d
	}
	if model.SessionID != "" {
		if d, ok := model.Details[model.SessionID]; ok {
			add(model.SessionID, d)
		}
	}
	for _, s := range model.Snapshot.Sessions {
		if len(saved) >= maxEvictedDetailsPerDevice {
			break
		}
		if d, ok := model.Details[s.ID]; ok {
			add(s.ID, d)
		}
	}
	for sid, d := range model.Details {
		if len(saved) >= maxEvictedDetailsPerDevice {
			break
		}
		add(sid, d)
	}
	if len(saved) == 0 {
		return
	}
	if root.evictedDetails == nil {
		root.evictedDetails = make(map[string]map[string]domain.SessionDetail)
	}
	root.evictedDetails[deviceID] = saved
	root.evictedDetailsOrder = slices.DeleteFunc(root.evictedDetailsOrder, func(id string) bool { return id == deviceID })
	root.evictedDetailsOrder = append(root.evictedDetailsOrder, deviceID)
	for len(root.evictedDetailsOrder) > maxEvictedDetailDevices {
		oldest := root.evictedDetailsOrder[0]
		root.evictedDetailsOrder = root.evictedDetailsOrder[1:]
		delete(root.evictedDetails, oldest)
	}
}

func (a *mobileApp) restoreEvictedDeviceDetails(deviceID string, model *app.Model) {
	root := a.splitRoot()
	if deviceID == "" || model == nil || len(root.evictedDetails) == 0 {
		return
	}
	cached := root.evictedDetails[deviceID]
	delete(root.evictedDetails, deviceID)
	root.evictedDetailsOrder = slices.DeleteFunc(root.evictedDetailsOrder, func(id string) bool { return id == deviceID })
	for sid, d := range cached {
		if existing, ok := model.Details[sid]; ok && existing.HasLoadedHistory() {
			continue
		}
		model.Details[sid] = d
	}
}

func (a *mobileApp) evictPoolDevice(id string) error {
	root := a.splitRoot()
	dev := root.poolDevices[id]
	if dev == nil {
		return nil
	}
	dev.collectOperationFeedback()
	if editor := dev.conversationEditor; editor != nil && editor.Doc != nil && !editor.Doc.Composing() {
		editor.Publish(dev.model, editor.target.key)
	}
	if editor := dev.parallelEditor; editor != nil && editor.Doc != nil && !editor.Doc.Composing() {
		editor.Publish(dev.model, editor.target.key)
	}
	if err := dev.flushDrafts(); err != nil {
		return fmt.Errorf("设备“%s”的草稿尚未保存，请稍后重试", dev.deviceName())
	}
	dev.cacheSessionCatalog()
	root.saveEvictedDeviceDetails(id, dev.model)
	dev.closeConversationFind()
	dev.suspendParallelFind()
	dev.replaceReview(nil)
	dev.retireAgentSignIns()
	dev.releaseMarkdownImages("")
	if dev.cancel != nil {
		dev.cancel()
		dev.cancel = nil
	}
	dev.controller = nil
	if dev.stateWriter != nil {
		dev.stateWriter.Close()
		dev.stateWriter = nil
	}
	if dev.catalogWriter != nil {
		dev.catalogWriter.Close()
		dev.catalogWriter = nil
	}
	dev.closed = true
	delete(root.poolDevices, id)
	if root.parallelDevice == dev {
		root.parallelDevice = nil
	}
	if root.focusedDeviceID == id {
		root.focusedDeviceID = ""
	}
	if root.chatOwner == dev {
		root.chatOwner = nil
	}
	if root.draftOwner == dev {
		root.draftOwner = nil
	}
	if root.draftReturnOwner == dev {
		root.draftReturnOwner = nil
		root.draftReturnSession = ""
	}
	return nil
}

func (a *mobileApp) openPoolDevice(saved savedMobileDevice) (*mobileApp, error) {
	root := a.splitRoot()
	id := saved.Endpoint.DeviceID
	if id == "" {
		return nil, fmt.Errorf("设备标识无效")
	}
	path, err := root.deviceDirectory(saved)
	if err != nil {
		return nil, err
	}
	dev := &mobileApp{
		mobileShared: root.mobileShared,
		owner:        root,
		directory:    path,
		endpoint:     saved.Endpoint,
		model:        root.model.NewDeviceSelection(),
		history:      make(map[string]*mobileTranscriptList),
	}
	dev.loadDeviceFiles()
	dev.model.Preferences = root.preferences.Normalized()
	if dev.model.Snapshot.DeviceID == "" {
		if catalog, ok := root.sessionCatalogs[id]; ok && catalog.Snapshot.DeviceID == id {
			snap := catalog.Snapshot
			observed := snap.ObservedAt
			snap.ObservedAt = time.Time{}
			dev.model.ApplySnapshot(snap)
			dev.model.Snapshot.ObservedAt = observed
		}
	}
	root.restoreEvictedDeviceDetails(id, dev.model)
	dev.stateWriter = dev.newDraftWriter()
	dev.catalogWriter = app.NewStateWriter(filepath.Join(path, "catalog.json"))
	root.poolDevices[id] = dev
	dev.connect(saved.Endpoint)
	return dev, nil
}

func (a *mobileApp) acquireDevice(id string, reason deviceAcquireReason) (*mobileApp, error) {
	root := a.splitRoot()
	if id == "" {
		return nil, fmt.Errorf("未指定执行设备")
	}
	if root.preview {
		if id == root.endpoint.DeviceID || id == root.model.Snapshot.DeviceID {
			return root, nil
		}
		if root.previewSessionOpening {
			if saved := root.savedDevice(id); saved.Endpoint.DeviceID == id {
				root.previewSessionDeviceOpening(saved.Endpoint)
				return root, nil
			}
		}
		if dev := root.poolDevices[id]; dev != nil {
			return dev, nil
		}
		if saved := root.savedDevice(id); saved.Endpoint.DeviceID == id {
			dev := &mobileApp{
				mobileShared: root.mobileShared,
				owner:        root,
				endpoint:     saved.Endpoint,
				model:        root.model.NewDeviceSelection(),
				history:      make(map[string]*mobileTranscriptList),
			}
			dev.model.Preferences = root.preferences.Normalized()
			if catalog, ok := root.sessionCatalogs[id]; ok && catalog.Snapshot.DeviceID == id {
				dev.model.Snapshot = catalog.Snapshot
				dev.model.Connected = !catalog.RequestedAt.IsZero()
				dev.model.DevicePaths = []app.DevicePathStatus{{ID: saved.Endpoint.RouteID(), Phase: app.PathActive, Timing: catalog.Timing}}
			} else {
				dev.model.Snapshot.DeviceID = id
				dev.model.Connected = id == "preview-laptop"
			}
			root.poolDevices[id] = dev
			return dev, nil
		}
		return nil, fmt.Errorf("此执行设备已移除")
	}
	var saved savedMobileDevice
	found := false
	for _, d := range root.savedDevices.Devices {
		if d.Endpoint.DeviceID == id {
			saved = d
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("此执行设备已移除")
	}
	if dev := root.poolDevices[id]; dev != nil {
		if root.devicePool.Touch(id) {
			root.persistRecentOrder()
		}
		return dev, nil
	}
	evicted, err := root.devicePool.TryAcquire(id, root.evictionPriority(reason), root.evictPoolDevice)
	if err != nil {
		if errors.Is(err, mobileclient.ErrConnectionLimitReached) && reason == acquireParallel {
			return nil, fmt.Errorf("同时连接设备上限为 %d，请在设置中调高后再并排查看其他设备", root.connectionLimit())
		}
		return nil, err
	}
	dev, err := root.openPoolDevice(saved)
	if err != nil {
		root.devicePool.Remove(id)
		return nil, err
	}
	root.persistRecentOrder()
	if len(evicted) > 0 {
		root.refreshSessionCatalogs()
	}
	root.refresh()
	return dev, nil
}

func (a *mobileApp) enrollDevice(endpoint mobileclient.Endpoint) (*mobileApp, error) {
	return a.connectVerifiedDevice(endpoint, acquirePage)
}

func (a *mobileApp) connectVerifiedDevice(endpoint mobileclient.Endpoint, reason deviceAcquireReason) (*mobileApp, error) {
	root := a.splitRoot()
	if err := root.rememberDevice(endpoint, reason == acquirePage || len(root.savedDevices.Devices) == 0); err != nil {
		return nil, err
	}
	saved := root.savedDevice(endpoint.DeviceID)
	if dev := root.poolDevices[endpoint.DeviceID]; dev != nil {
		dev.endpoint = saved.Endpoint
		root.devicePool.Touch(endpoint.DeviceID)
		if dev.controller != nil && dev.controller.ExpectedDeviceID == endpoint.DeviceID &&
			dev.controller.UpdateAuthenticatedDevicePaths(dev.authenticatedPaths(saved, root.signer)) {
			root.persistRecentOrder()
			root.refresh()
			return dev, nil
		}
		dev.connect(saved.Endpoint)
		root.persistRecentOrder()
		root.refresh()
		return dev, nil
	}
	dev, err := root.acquireDevice(endpoint.DeviceID, reason)
	if err != nil {
		return nil, err
	}
	if root.focusedDeviceID == "" {
		root.focusedDeviceID = endpoint.DeviceID
	}
	return dev, nil
}

func (a *mobileApp) fillConnectionPool() {
	root := a.splitRoot()
	if root.preview || len(root.savedDevices.Devices) == 0 {
		return
	}
	savedIDs := make([]string, 0, len(root.savedDevices.Devices))
	byID := make(map[string]savedMobileDevice, len(root.savedDevices.Devices))
	for _, d := range root.savedDevices.Devices {
		if id := d.Endpoint.DeviceID; id != "" {
			savedIDs = append(savedIDs, id)
			byID[id] = d
		}
	}
	recent := append([]string(nil), root.savedDevices.Recent...)
	if root.savedDevices.Active != "" && !slices.Contains(recent, root.savedDevices.Active) {
		recent = append([]string{root.savedDevices.Active}, recent...)
	}
	candidates := root.devicePool.FillOrder(savedIDs, recent)
	// Admit in reverse priority order so the most-recently-used candidate lands
	// at the MRU end of the pool.
	for i := len(candidates) - 1; i >= 0; i-- {
		id := candidates[i]
		if _, ok := root.poolDevices[id]; ok {
			continue
		}
		if _, err := root.devicePool.TryAcquire(id, root.evictionPriority(acquireBackground), nil); err != nil {
			continue
		}
		if _, err := root.openPoolDevice(byID[id]); err != nil {
			root.devicePool.Remove(id)
			root.setupError = err.Error()
		}
	}
	if root.focusedDeviceID == "" || root.poolDevices[root.focusedDeviceID] == nil {
		if id := root.devicePool.MostRecent(); id != "" {
			root.focusedDeviceID = id
		}
	}
	if len(savedIDs) > root.devicePool.Len() {
		root.refreshSessionCatalogs()
	}
}

func (a *mobileApp) persistRecentOrder() {
	root := a.splitRoot()
	if root.preview || root.rootDirectory == "" || len(root.savedDevices.Devices) == 0 {
		return
	}
	savedIDs := make([]string, 0, len(root.savedDevices.Devices))
	for _, d := range root.savedDevices.Devices {
		if d.Endpoint.DeviceID != "" {
			savedIDs = append(savedIDs, d.Endpoint.DeviceID)
		}
	}
	nextRecent := root.devicePool.SnapshotRecent(savedIDs, root.savedDevices.Recent)
	if slices.Equal(nextRecent, root.savedDevices.Recent) {
		return
	}
	next := root.savedDevices
	next.Recent = nextRecent
	if len(nextRecent) > 0 {
		next.Active = nextRecent[0]
	}
	_ = root.saveDeviceRegistry(next)
}

func (a *mobileApp) retryDisconnectedPoolDevices() {
	for _, dev := range a.allPoolDevices() {
		if dev.preview {
			continue
		}
		if !dev.model.Connected && dev.endpoint.Address != "" {
			dev.wakeConnection()
		}
	}
}

func (a *mobileApp) resyncPoolDevicesAfterBackground() {
	a.splitRoot().sshPool.CloseAll()
	for _, dev := range a.allPoolDevices() {
		if dev.preview {
			continue
		}
		dev.connectionRecoveryUntil = a.splitRoot().backgroundResyncAt.Add(sessionCatalogTimeout)
		if dev.controller != nil {
			dev.controller.ResumeFromBackground()
		} else if !dev.model.Connected && dev.endpoint.Address != "" {
			dev.connect(dev.endpoint)
		}
	}
}

func (a *mobileApp) resyncTailnetPoolDevicesAfterBackground() {
	for _, dev := range a.allPoolDevices() {
		if dev.preview {
			continue
		}
		usesTailnet := dev.activeEndpoint().TailnetPeerID != "" ||
			(!dev.model.Connected && deviceHasTailnetRoute(a.savedDevice(dev.endpoint.DeviceID)))
		if !usesTailnet {
			continue
		}
		dev.connectionRecoveryUntil = a.splitRoot().backgroundResyncAt.Add(sessionCatalogTimeout)
		if dev.controller != nil {
			dev.controller.ResumeFromBackground()
		} else if !dev.model.Connected && dev.endpoint.Address != "" {
			dev.connect(dev.endpoint)
		}
	}
}

func (a *mobileApp) updatePoolAuthenticatedPaths() {
	root := a.splitRoot()
	for _, dev := range root.allPoolDevices() {
		if dev.controller != nil && dev.endpoint.DeviceID != "" {
			dev.controller.UpdateAuthenticatedDevicePaths(dev.authenticatedPaths(root.savedDevice(dev.endpoint.DeviceID), root.signer))
		}
	}
}

func (a *mobileApp) totalAttentionCount() int {
	root := a.splitRoot()
	count := 0
	seen := make(map[string]bool, len(root.poolDevices))
	for _, dev := range root.allPoolDevices() {
		id := dev.model.Snapshot.DeviceID
		if id != "" {
			seen[id] = true
		}
		count += len(dev.currentAttentionEntries().requests) + len(dev.model.Pending)
	}
	for _, saved := range root.savedDevices.Devices {
		id := saved.Endpoint.DeviceID
		if id == "" || seen[id] {
			continue
		}
		if catalog, ok := root.sessionCatalogs[id]; ok && catalog.Snapshot.DeviceID == id {
			count += len(root.remoteAttentionEntries(catalog).requests)
		}
	}
	return count
}

func (a *mobileApp) connectedDeviceCount() int {
	count := 0
	for _, dev := range a.allPoolDevices() {
		if dev.model.Connected {
			count++
		}
	}
	return count
}
