//go:build ios || android

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
)

type savedMobileDevice = mobileclient.SavedDevice

type savedMobileDevices struct {
	Active  string              `json:"active"`
	Recent  []string            `json:"recent,omitempty"`
	Devices []savedMobileDevice `json:"devices"`
}

func (a *mobileApp) loadSavedDevices() {
	data, err := os.ReadFile(filepath.Join(a.rootDirectory, "devices.json"))
	if err == nil {
		err = json.Unmarshal(data, &a.savedDevices)
	}
	if err != nil && !os.IsNotExist(err) {
		a.setupError = err.Error()
		return
	}
	if os.IsNotExist(err) {
		if a.endpoint.Address != "" && a.endpoint.DeviceID != "" {
			a.savedDevices.Active = a.endpoint.DeviceID
			a.savedDevices.Recent = []string{a.endpoint.DeviceID}
			a.savedDevices.Devices = []savedMobileDevice{{Endpoint: a.endpoint}}
		}
		return
	}
	if len(a.savedDevices.Recent) == 0 && a.savedDevices.Active != "" {
		a.savedDevices.Recent = []string{a.savedDevices.Active}
	}
}

func (a *mobileApp) deviceDirectory(d savedMobileDevice) (string, error) {
	dir, err := mobileDeviceDirectory(a.rootDirectory, d.Slot)
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0700)
}

func mobileDeviceDirectory(root, slot string) (string, error) {
	if slot == "" {
		return root, nil
	}
	if filepath.Base(slot) != slot || slot == "." || slot == ".." {
		return "", fmt.Errorf("保存的设备目录无效")
	}
	return filepath.Join(root, "devices", slot), nil
}

func (a *mobileApp) rememberDevice(endpoint mobileclient.Endpoint, activate bool) error {
	if a.rootDirectory == "" || endpoint.DeviceID == "" {
		return fmt.Errorf("尚未确认设备身份")
	}
	next := a.savedDevices
	next.Devices = append([]savedMobileDevice(nil), next.Devices...)
	found := false
	for i, entry := range next.Devices {
		if entry.Endpoint.DeviceID == endpoint.DeviceID {
			merged, err := entry.WithRoute(endpoint)
			if err != nil {
				return err
			}
			next.Devices[i] = merged
			found = true
			break
		}
	}
	if !found {
		slot := domain.NewID()
		if len(next.Devices) == 0 && a.directory == a.rootDirectory &&
			(a.endpoint.DeviceID == "" || a.endpoint.DeviceID == endpoint.DeviceID) {
			slot = ""
		}
		d := savedMobileDevice{Slot: slot, Endpoint: endpoint}
		if endpoint.RelayID != "" {
			d.Name = endpoint.TargetName
		}
		if _, err := a.deviceDirectory(d); err != nil {
			return err
		}
		next.Devices = append(next.Devices, d)
	}
	if activate {
		next.Active = endpoint.DeviceID
		recent := []string{endpoint.DeviceID}
		for _, id := range next.Recent {
			if id != "" && id != endpoint.DeviceID {
				recent = append(recent, id)
			}
		}
		next.Recent = recent
	}
	return a.saveDeviceRegistry(next)
}

func (a *mobileApp) saveDeviceRegistry(next savedMobileDevices) error {
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := app.WriteState(filepath.Join(a.rootDirectory, "devices.json"), encoded); err != nil {
		return err
	}
	a.savedDevices = next
	return nil
}

func (a *mobileApp) savedDevice(id string) savedMobileDevice {
	for _, device := range a.savedDevices.Devices {
		if device.Endpoint.DeviceID == id {
			return device
		}
	}
	return savedMobileDevice{Endpoint: a.endpoint}
}

func (a *mobileApp) authenticatedPaths(device savedMobileDevice, signer ssh.Signer) []app.AuthenticatedDevicePath {
	var paths []app.AuthenticatedDevicePath
	route := a.routeDial()
	pool := a.splitRoot().sshPool
	for _, endpoint := range device.Endpoints() {
		if endpoint.DeviceID != device.Endpoint.DeviceID || endpoint.Validate() != nil {
			continue
		}
		if endpoint.RelayID != "" {
			paths = append(paths, app.AuthenticatedDevicePath{ID: endpoint.RouteID(), Dial: func(ctx context.Context) (net.Conn, error) { return pool.DialRoute(ctx, endpoint, signer, route) }})
			continue
		}
		host, port, _ := net.SplitHostPort(endpoint.Address)
		number, _ := strconv.Atoi(port)
		ep := endpoint
		paths = append(paths, app.AuthenticatedDevicePath{
			ID: ep.RouteID(), Endpoint: transport.SSHEndpoint{User: ep.User, Host: host, Port: number},
			Dial: func(ctx context.Context) (net.Conn, error) { return pool.DialRoute(ctx, ep, signer, route) },
			DialTCP: func(ctx context.Context, targetHost string, targetPort int) (net.Conn, error) {
				return pool.DialTCP(ctx, ep, signer, route, targetHost, targetPort)
			},
			Worker: pool.WorkerSSH(ep, signer, route),
		})
	}
	return paths
}

func (a *mobileApp) activeEndpoint() mobileclient.Endpoint {
	endpoints := a.savedDevice(a.endpoint.DeviceID).Endpoints()
	for _, want := range []app.DevicePathPhase{app.PathActive, app.PathWorkerUnavailable} {
		for _, state := range a.model.DevicePaths {
			if state.Phase != want {
				continue
			}
			for _, endpoint := range endpoints {
				if endpoint.RouteID() == state.ID {
					return endpoint
				}
			}
		}
	}
	return a.endpoint
}

func (a *mobileApp) connectionName() string {
	if ep := a.activeEndpoint(); ep.RelayID != "" {
		return "经 " + ep.RelayName
	}
	if a.activeEndpoint().TailnetPeerID != "" {
		return "Tailnet"
	}
	return "直接 SSH"
}

func (a *mobileApp) activeDeviceTiming(route string) *app.DeviceTiming {
	for _, path := range a.model.DevicePaths {
		if path.ID == route && path.Timing != nil {
			return path.Timing
		}
	}
	if catalog := a.sessionCatalogs[a.endpoint.DeviceID]; catalog.RouteID == route {
		return catalog.Timing
	}
	return nil
}

type mobileDeviceRouteDisplay struct {
	name, latency string
	tailnet       mobileclient.TailnetObservation
}

func (route mobileDeviceRouteDisplay) summary() string {
	if route.latency == "" {
		return route.name
	}
	return route.name + " · " + route.latency
}

func (a *mobileApp) deviceRouteDisplay(endpoint mobileclient.Endpoint, timing *app.DeviceTiming, online bool, now time.Time) mobileDeviceRouteDisplay {
	if endpoint.RelayID == "" && endpoint.TailnetPeerID != "" {
		observation := a.tailnetObservation(endpoint, online, now)
		route := mobileDeviceRouteDisplay{name: "Tailnet", tailnet: observation}
		if observation.Measured {
			route.latency = observation.Latency
		}
		return route
	}
	if endpoint.Address == "" {
		return mobileDeviceRouteDisplay{name: "尚未确认"}
	}
	route := mobileDeviceRouteDisplay{name: "直接 SSH"}
	if endpoint.RelayID != "" {
		route.name = "经 " + endpoint.RelayName
	}
	if timing == nil || timing.Milliseconds <= 0 || timing.ObservedAt.IsZero() || timing.ObservedAt.After(now) {
		return route
	}
	route.latency = fmt.Sprintf("%.0f ms", timing.Milliseconds)
	if timing.Milliseconds < 1 {
		route.latency = "<1 ms"
	}
	if !online || now.Sub(timing.ObservedAt) > 2*sessionCatalogInterval {
		route.latency = "上次 " + route.latency
	}
	return route
}

func (a *mobileApp) tailnetObservation(endpoint mobileclient.Endpoint, active bool, now time.Time) mobileclient.TailnetObservation {
	return mobileclient.TailnetRouteObservation(endpoint, a.tailnetStatus, a.tailnetLastPeers, active, now)
}

func (a *mobileApp) routeDial() mobileclient.RouteDial {
	if a.tailnetNode == nil {
		return nil
	}
	return a.tailnetNode.DialPeer
}

func (a *mobileApp) startTailnet() {
	if a.preview || a.rootDirectory == "" || a.tailnetNode != nil {
		return
	}
	node := tailnet.NewOutboundNode(filepath.Join(a.rootDirectory, "Tailnet"), func() ([]byte, error) {
		return mygo.Secrets.Service("ai.shioji.mobile").Get("tailnet-identity-key")
	})
	a.tailnetNode = node
	if a.tailnetStatus.State == "" {
		a.tailnetStatus = node.InitialSnapshot()
	}
	a.updatePoolAuthenticatedPaths()
	go func() {
		node.Run(context.Background(), func(snapshot tailnet.Snapshot) {
			mygo.RunOnMain(func() { a.applyTailnetSnapshot(snapshot) })
		})
		mygo.RunOnMain(func() {
			a.tailnetNode, a.tailnetPending = nil, ""
			a.refresh()
		})
	}()
}

func (a *mobileApp) applyTailnetSnapshot(snapshot tailnet.Snapshot) {
	prev := a.tailnetStatus
	wasRunning := prev.State == "Running"
	switch snapshot.State {
	case "Running":
		merged := mergeTailnetLastPeers(a.tailnetLastPeers, snapshot.Peers)
		changed := !tailnetPeersMeasurementsEqual(a.tailnetLastPeers, merged)
		a.tailnetLastPeers = merged
		if changed {
			a.saveTailnetLastPeers(merged)
		}
	case "NotStarted":
		a.tailnetLastPeers = nil
		a.clearTailnetLastPeers()
	}
	a.tailnetStatus = snapshot
	becameRunning := snapshot.State == "Running" && !wasRunning
	peerCameOnline := snapshot.State == "Running" && tailnetPeersCameOnline(prev.Peers, snapshot.Peers)
	peerWentOffline := snapshot.State == "Running" && tailnetPeersWentOffline(prev.Peers, snapshot.Peers)
	resuming := snapshot.State == "Starting" && prev.State != "" && prev.State != "Starting"
	if becameRunning || peerCameOnline {
		a.wakePoolRoutes()
		a.retryDisconnectedPoolDevices()
		a.refreshSessionCatalogs()
	} else if peerWentOffline || resuming {
		a.wakePoolRoutes()
	}
	if snapshot.OperationID == a.tailnetPending {
		a.tailnetPending = ""
	}
	a.refresh()
}

func (a *mobileApp) wakePoolRoutes() {
	for _, dev := range a.splitRoot().allPoolDevices() {
		if dev.controller != nil {
			dev.controller.WakeRoutes()
		}
	}
}

func (a *mobileApp) wakeTailnetForForeground() {
	root := a.splitRoot()
	if root.tailnetNode != nil {
		root.tailnetNode.WakeNetwork()
	}
	root.wakePoolRoutes()
}

func (a *mobileApp) tailnetNeedsBackgroundReset() bool {
	root := a.splitRoot()
	if root.tailnetNode == nil {
		return false
	}
	switch root.tailnetStatus.State {
	case "NotStarted", "Stopped", "NeedsLogin", "NeedsMachineAuth":
		return false
	default:
		return !root.tailnetStatus.Authorizing
	}
}

func (a *mobileApp) resetTailnetForForeground() {
	root := a.splitRoot()
	root.sshPool.CloseTailnet()
	if root.tailnetNode != nil {
		root.tailnetNode.ResetNetwork()
	}
	root.wakePoolRoutes()
}

func (a *mobileApp) tailnetLastPeersPath() string {
	return filepath.Join(a.rootDirectory, "tailnet-last-peers.json")
}

func (a *mobileApp) loadTailnetLastPeers() {
	if a.preview || a.rootDirectory == "" {
		return
	}
	data, err := os.ReadFile(a.tailnetLastPeersPath())
	if err != nil {
		return
	}
	var peers []tailnet.Peer
	if json.Unmarshal(data, &peers) == nil {
		a.tailnetLastPeers = peers
	}
}

func (a *mobileApp) saveTailnetLastPeers(peers []tailnet.Peer) {
	if a.preview || a.rootDirectory == "" {
		return
	}
	if data, err := json.Marshal(peers); err == nil {
		_ = app.WriteState(a.tailnetLastPeersPath(), data)
	}
}

func (a *mobileApp) clearTailnetLastPeers() {
	if a.preview || a.rootDirectory == "" {
		return
	}
	_ = os.Remove(a.tailnetLastPeersPath())
}

// mergeTailnetLastPeers keeps a peer's last measurement when the initial Running
// NetMap arrives before the first fresh PingDisco completes, while dropping any
// stale measurement if the peer's Tailnet address changed.
func mergeTailnetLastPeers(prev, next []tailnet.Peer) []tailnet.Peer {
	if len(next) == 0 {
		return nil
	}
	byID := make(map[string]tailnet.Peer, len(prev))
	for _, p := range prev {
		byID[p.ID] = p
	}
	out := make([]tailnet.Peer, len(next))
	for i, p := range next {
		if p.Measurement == nil {
			if old, ok := byID[p.ID]; ok && old.Address == p.Address && old.Measurement != nil {
				m := *old.Measurement
				p.Measurement = &m
			}
		}
		out[i] = p
	}
	return out
}

func tailnetPeersMeasurementsEqual(a, b []tailnet.Peer) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Address != b[i].Address || a[i].Online != b[i].Online {
			return false
		}
		am, bm := a[i].Measurement, b[i].Measurement
		if (am == nil) != (bm == nil) {
			return false
		}
		if am != nil && *am != *bm {
			return false
		}
	}
	return true
}

func tailnetPeersCameOnline(prev, next []tailnet.Peer) bool {
	wasOnline := make(map[string]bool, len(prev))
	for _, p := range prev {
		if p.Online {
			wasOnline[p.ID] = true
		}
	}
	for _, p := range next {
		if p.Online && !wasOnline[p.ID] {
			return true
		}
	}
	return false
}

func tailnetPeersWentOffline(prev, next []tailnet.Peer) bool {
	nowOnline := make(map[string]bool, len(next))
	for _, p := range next {
		if p.Online {
			nowOnline[p.ID] = true
		}
	}
	for _, p := range prev {
		if p.Online && !nowOnline[p.ID] {
			return true
		}
	}
	return false
}

type tailnetLocalPhase int

const (
	tailnetLocalUnknown tailnetLocalPhase = iota
	tailnetLocalStarting
	tailnetLocalRunning
	tailnetLocalPaused
)

func (a *mobileApp) tailnetLocalPhase() tailnetLocalPhase {
	root := a.splitRoot()
	if root.tailnetNode != nil {
		switch root.tailnetNode.Phase() {
		case tailnet.NodePhaseResetting, tailnet.NodePhaseStarting:
			return tailnetLocalStarting
		}
	}
	switch root.tailnetStatus.State {
	case "Running":
		return tailnetLocalRunning
	case "Starting", "NoState":
		return tailnetLocalStarting
	case "Stopped", "NotStarted", "NeedsLogin", "NeedsMachineAuth", "Offline":
		return tailnetLocalPaused
	case "":
		if root.tailnetNode != nil {
			return tailnetLocalStarting
		}
		return tailnetLocalUnknown
	default:
		return tailnetLocalUnknown
	}
}

func (a *mobileApp) tailnetRowStatus(p colors) (string, s.Color) {
	root := a.splitRoot()
	switch root.tailnetStatus.State {
	case "Running":
		return "已连接", p.active
	case "Starting", "NoState":
		return "连接中", p.secondary
	case "Stopped":
		return "已暂停", p.warning
	case "NeedsLogin", "NeedsMachineAuth":
		return "需登录", p.warning
	case "Offline":
		return "网络离线", p.warning
	case "NotStarted":
		return "未加入", p.secondary
	case "":
		if root.tailnetNode != nil {
			return "连接中", p.secondary
		}
		return "", p.secondary
	default:
		return "", p.secondary
	}
}

func (a *mobileApp) tailnetPausedRowLabel() string {
	switch a.splitRoot().tailnetStatus.State {
	case "NeedsLogin", "NeedsMachineAuth":
		return "需登录"
	case "NotStarted":
		return "未加入网络"
	case "Offline":
		return "网络离线"
	default:
		return "网络已暂停"
	}
}

type deviceTailnetAvailability int

const (
	deviceTailnetNotApplicable deviceTailnetAvailability = iota
	deviceTailnetStarting
	deviceTailnetPaused
	deviceTailnetPeerOnline
	deviceTailnetPeerOffline
)

func (a *mobileApp) deviceTailnetState(device savedMobileDevice) deviceTailnetAvailability {
	endpoints := device.Endpoints()
	hasTailnet := false
	hasDirect := false
	for _, ep := range endpoints {
		if ep.TailnetPeerID != "" {
			hasTailnet = true
		} else if ep.Address != "" {
			hasDirect = true
		}
	}
	if !hasTailnet {
		return deviceTailnetNotApplicable
	}
	root := a.splitRoot()
	switch root.tailnetLocalPhase() {
	case tailnetLocalStarting:
		return deviceTailnetStarting
	case tailnetLocalPaused:
		if !hasDirect {
			return deviceTailnetPaused
		}
		return deviceTailnetNotApplicable
	case tailnetLocalRunning:
		for _, ep := range endpoints {
			if ep.TailnetPeerID == "" {
				continue
			}
			host, _, err := net.SplitHostPort(ep.Address)
			if err != nil {
				continue
			}
			for _, peer := range root.tailnetStatus.Peers {
				if peer.ID == ep.TailnetPeerID && peer.Address == host && peer.Online {
					return deviceTailnetPeerOnline
				}
			}
		}
		if !hasDirect {
			return deviceTailnetPeerOffline
		}
		return deviceTailnetNotApplicable
	default:
		return deviceTailnetNotApplicable
	}
}

func (a *mobileApp) deviceRowPresentation(saved savedMobileDevice, p colors, now time.Time) (name, subtitle, status string, statusInk s.Color) {
	ep := saved.Endpoint
	live := a.poolDevice(ep.DeviceID)
	name = mobileDeviceName(saved.Name, ep.Address)
	root := a.splitRoot()
	catalog := root.sessionCatalogs[ep.DeviceID]
	fresh := !catalog.RequestedAt.IsZero() && now.Sub(catalog.CheckedAt) < 2*sessionCatalogInterval
	timing := catalog.Timing
	status, statusInk = "正在检查", p.secondary
	refreshing := root.sessionCatalogCancels[ep.DeviceID] != nil
	resyncGrace := !root.backgroundResyncAt.IsZero() && now.Sub(root.backgroundResyncAt) >= 0 && now.Sub(root.backgroundResyncAt) < backgroundCatalogGrace
	if !catalog.CheckedAt.IsZero() && !refreshing && !resyncGrace {
		status = "离线"
	}
	online := fresh
	workerUnavailable := false
	var livePhase app.ConnectionPhase
	if live != nil {
		name, ep = live.deviceName(), live.activeEndpoint()
		timing = live.activeDeviceTiming(ep.RouteID())
		livePhase = live.connectionPhase()
		online = live.model.Connected
		workerUnavailable = !online && livePhase == app.ConnectionWorkerUnavailable
		if !online {
			switch livePhase {
			case app.ConnectionWorkerUnavailable:
				status, statusInk = "仅 SSH", p.warning
			case app.ConnectionUnavailable, app.ConnectionSyncFailed:
				status = "离线"
			default:
				status = "正在检查"
			}
		}
	} else {
		for _, route := range saved.Endpoints() {
			if route.RouteID() == catalog.RouteID {
				ep = route
				break
			}
		}
	}
	tnState := a.deviceTailnetState(saved)
	if live == nil && (tnState == deviceTailnetPeerOffline || tnState == deviceTailnetPaused) {
		online = false
	}
	if online {
		status, statusInk = "在线", p.active
	} else if workerUnavailable {
		status, statusInk = "仅 SSH", p.warning
	} else {
		switch tnState {
		case deviceTailnetStarting:
			status, statusInk = "等待网络", p.secondary
		case deviceTailnetPaused:
			status, statusInk = a.tailnetPausedRowLabel(), p.warning
		case deviceTailnetPeerOffline:
			status, statusInk = "离线", p.secondary
		case deviceTailnetPeerOnline:
			if status == "正在检查" {
				status = "正在连接"
			}
		}
	}
	route := a.deviceRouteDisplay(ep, timing, online || workerUnavailable, now)
	subtitle = route.summary()
	if !online && !workerUnavailable && tnState == deviceTailnetPeerOffline && ep.TailnetPeerID != "" && !route.tailnet.Measured {
		subtitle = "Tailnet · 节点离线"
	}
	return name, subtitle, status, statusInk
}

func (a *mobileApp) openTailnet(parent *mygo.Window) { a.openTailnetPage(parent, nil) }

func (a *mobileApp) openTailnetPage(parent *mygo.Window, selectPeer func(tailnet.Peer)) *mygo.Window {
	title := "Tailnet"
	if selectPeer != nil {
		title = "选择 Tailnet 设备"
	}
	messageSig := ui.NewSignal("")
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
	refreshID := ""
	autoOpenOp := ""
	var w *mygo.Window
	send := func(kind string) {
		if a.tailnetPending != "" || a.tailnetNode == nil && (!a.preview || kind != "refresh") {
			return
		}
		hostname := mobileHostname()
		id := domain.NewID()
		messageSig.Set("")
		if !a.preview && !a.tailnetNode.Do(tailnet.Action{Kind: kind, Hostname: hostname, ID: id}) {
			messageSig.Set("网络操作繁忙，请重试")
			return
		}
		a.tailnetPending = id
		if kind == "join" {
			autoOpenOp = id
		} else {
			autoOpenOp = ""
		}
		if kind == "refresh" {
			refreshID = id
			time.AfterFunc(10*time.Second, func() {
				a.post(func() {
					if a.tailnetPending == id {
						a.tailnetPending = ""
						messageSig.Set("刷新未确认，请重试")
						a.refresh()
					}
				})
			})
		}
		if a.preview {
			time.AfterFunc(170*time.Millisecond, func() {
				a.post(func() {
					if a.tailnetPending == id {
						updated := a.tailnetStatus
						updated.OperationID = id
						a.applyTailnetSnapshot(updated)
					}
				})
			})
		}
		bump()
	}
	w = a.page(title, func() {
		a.capturePost()
		ui.Watch(a.signals().devicesRev.Get, func(_, _ uint64) {
			n := a.tailnetStatus
			if autoOpenOp != "" && n.Authorizing && n.AuthURL != "" && n.State != "NeedsMachineAuth" &&
				(n.OperationID == autoOpenOp || a.tailnetPending == "") {
				authURL := n.AuthURL
				autoOpenOp = ""
				a.post(func() {
					if !a.pageCurrent(w) {
						return
					}
					if err := mygo.Shell.OpenExternal(authURL); err != nil {
						messageSig.Set("无法自动打开浏览器，请点击下方按钮手动授权")
					}
				})
			}
		})
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				c := ui.Current()
				n := a.tailnetStatus
				busy := a.tailnetPending != ""
				refreshing := busy && a.tailnetPending == refreshID
				message := messageSig.Get()
				deviceLabel := mobileDeviceLabel()
				mobilePageContext(deviceLabel, "应用内节点")
				state := map[string]string{"Running": "已连接", "Stopped": "已暂停", "Offline": "网络离线",
					"NeedsLogin": "等待授权", "NeedsMachineAuth": "等待管理员批准", "Starting": "正在连接"}[n.State]
				if state == "" {
					state = "等待加入网络"
				}
				detail := "在浏览器完成授权后，将返回 Shioji 查看可见设备。"
				if n.State == "NeedsMachineAuth" {
					detail = "网络管理员批准这台设备后即可连接。"
				} else if n.Authorizing {
					detail = "在浏览器授权后，返回 Shioji 查看连接状态。"
				} else if n.Address != "" {
					detail = strings.Trim(n.Network+" · "+n.Hostname, " ·")
				}
				remoteStatus(networkSymbol, state, detail)
				if selectPeer == nil {
					mobileMetadataField("Tailnet 地址", n.Address, "复制本机 Tailnet 地址")
				}
				if n.State == "Running" || n.State == "Stopped" {
					activeSig := ui.NewSignal(n.State == "Running")
					mobileToggle("保持连接", activeSig, func() {
						if activeSig.Get() {
							send("resume")
						} else {
							send("pause")
						}
					})
				}
				if n.Error != "" {
					mobileMessage(friendlyMobileError(n.Error))
				}
				if message != "" {
					mobileMessage(friendlyMobileError(message))
				}
				if n.State == "Running" {
					ui.Row().Key("network-peers-heading").Style(s.MinHeight(mobileTapSize), s.Align(s.Center), s.Margin(10, 0, 0)).Children(func() {
						oneLine("可见设备", captionTextSize, mobilePalette.secondary).Style(s.FontWeight(640), s.Grow(1))
						button := iconButton("刷新网络设备", refreshSymbol, inlineIconSize, func() { send("refresh") }).Key("refresh-peers").
							Disabled(busy || a.tailnetNode == nil && !a.preview)
						if refreshing {
							button.Value("刷新中")
						}
					})
					if len(n.Peers) == 0 {
						mobileMessage("当前网络没有可见设备。")
					}
					now := c.Now()
					for _, peer := range n.Peers {
						peer := peer
						subtitle, status := peer.Address, "离线"
						var open func()
						if selectPeer == nil {
							open = func() { a.openTailnetPeer(w, peer.ID) }
						}
						if peer.Online {
							status = "在线"
							if selectPeer != nil {
								open = func() {
									if current, allowed := a.currentTailnetPeer(peer.ID); allowed {
										selectPeer(current)
										w.Pop()
									}
								}
							}
						}
						observed := mobileclient.TailnetPeerObservation(peer, true, now)
						if observed.Current {
							status = observed.Latency
							subtitle += " · " + observed.Path
						} else if observed.Measured {
							subtitle += " · " + observed.Latency
						}
						mobileDetailRow(peer.Name, subtitle, peer.Name, deviceSymbol, open, func() {
							label(status, captionTextSize, mobilePalette.secondary).PassThrough(true)
						}).Key("peer-" + peer.ID).Value(subtitle + "，" + status)
					}
				}
			})
		}, func() {
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				n := a.tailnetStatus
				busy := a.tailnetPending != ""
				refreshing := busy && a.tailnetPending == refreshID
				switch {
				case busy && !refreshing:
					ui.Row().Key("tailnet-busy").Style(s.MinHeight(mobileTapSize), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Spinner().Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.secondary))
						label("正在准备授权…", controlTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
					})
				case n.Authorizing:
					if n.AuthURL == "" && n.State != "NeedsMachineAuth" {
						ui.Row().Key("tailnet-auth-loading").Style(s.MinHeight(mobileTapSize), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Spinner().Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.secondary))
							label("正在获取授权链接…", controlTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
						})
					} else if n.AuthURL != "" && n.State != "NeedsMachineAuth" {
						primaryAction("在浏览器授权", func() {
							current := a.tailnetStatus
							if current.OperationID != n.OperationID || !current.Authorizing || current.AuthURL == "" || a.tailnetPending != "" {
								return
							}
							if err := mygo.Shell.OpenExternal(current.AuthURL); err != nil {
								messageSig.Set("无法打开授权页面")
							}
						})
					}
					action("取消加入", func() { send("cancel") }).Disabled(a.tailnetNode == nil)
				case n.State == "Running" || n.State == "Stopped":
					secondaryAction("退出当前 Tailnet", func() {
						go func() {
							result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: w, Type: mygo.MessageWarning,
								Message: "退出 Tailnet？", Detail: "通过 Tailnet 建立的连接会断开。重新加入时需要授权。",
								Buttons: []string{"取消", "退出网络"}, DestructiveButtons: []int{1}})
							a.post(func() {
								if err == nil && result.Button == 1 && a.pageCurrent(w) &&
									(a.tailnetStatus.State == "Running" || a.tailnetStatus.State == "Stopped") {
									send("logout")
								}
							})
						}()
					}).Disabled(a.tailnetNode == nil)
				case n.State == "Offline" && a.tailnetNode == nil:
					primaryAction("重新启动节点", a.startTailnet)
				case n.State == "Offline":
					primaryAction("恢复连接", func() { send("resume") }).Disabled(a.tailnetNode == nil)
				case n.State == "Starting" || n.State == "NeedsMachineAuth":
					action("暂停连接", func() { send("pause") }).Disabled(a.tailnetNode == nil)
				default:
					primaryAction("在浏览器授权", func() {
						if a.tailnetNode == nil {
							return
						}
						prefs := mygo.Secrets.Service("ai.shioji.mobile")
						key, err := prefs.Get("tailnet-identity-key")
						clear(key)
						if errors.Is(err, mygo.ErrSecretNotFound) {
							key := make([]byte, 32)
							if _, err := rand.Read(key); err != nil {
								messageSig.Set("无法生成节点密钥")
								return
							}
							err = prefs.Set("tailnet-identity-key", key)
							clear(key)
							if err != nil {
								messageSig.Set("无法保存节点密钥")
								return
							}
						} else if err != nil {
							messageSig.Set("无法读取节点密钥")
							return
						}
						send("join")
					}).Disabled(a.tailnetNode == nil && !a.preview)
				}
			})
		})
	})
	a.pushNative(parent, w)
	return w
}

func (a *mobileApp) openPair(parent *mygo.Window, draft mobileclient.Endpoint) {
	a.pairForm(parent, draft, nil)
}

func (a *mobileApp) pairForm(parent *mygo.Window, draft mobileclient.Endpoint, picker *draftWorkspacePicker) {
	busy := ui.NewSignal(false)
	initialHost, initialPort, _ := net.SplitHostPort(draft.Address)
	directHost := ""
	if draft.TailnetPeerID == "" {
		directHost = initialHost
	}
	if initialPort == "" {
		initialPort = "22"
	}
	if draft.WorkerPath == "" {
		draft.WorkerPath = mobileclient.DefaultWorkerPath
	}
	hostSig := ui.NewSignal(initialHost)
	portSig := ui.NewSignal(initialPort)
	userSig := ui.NewSignal(draft.User)
	workerPathSig := ui.NewSignal(draft.WorkerPath)
	tailnetPeerSig := ui.NewSignal(draft.TailnetPeerID)
	messageSig := ui.NewSignal("")
	editingWorkerPathSig := ui.NewSignal(draft.WorkerPath != mobileclient.DefaultWorkerPath)
	var w *mygo.Window
	check := func() {
		in := draft
		in.TailnetPeerID = tailnetPeerSig.Get()
		address, service := strings.TrimSpace(hostSig.Get()), strings.TrimSpace(portSig.Get())
		in.Address = net.JoinHostPort(address, service)
		in.User, in.WorkerPath = strings.TrimSpace(userSig.Get()), strings.TrimSpace(workerPathSig.Get())
		n, _ := strconv.Atoi(service)
		if address == "" || in.User == "" || n < 1 || n > 65535 {
			messageSig.Set("请填写主机、端口和 SSH 用户名")
			return
		}
		messageSig.Set("")
		if picker == nil {
			a.openHostVerification(w, in)
			return
		}
		if busy.Peek() || !picker.current() {
			return
		}
		busy.Set(true)
		a.readPairHostKey(w, in, func(key mobileclient.HostKeyInfo, err error) {
			if err != nil {
				busy.Set(false)
				messageSig.Set(friendlyMobileError(err.Error()))
				return
			}
			in.HostFingerprint = key.Fingerprint
			if err := in.Validate(); err != nil {
				busy.Set(false)
				messageSig.Set(err.Error())
				return
			}
			if !picker.current() {
				picker.dismiss()
				return
			}
			go func() {
				result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: w, Message: "信任这台设备？", Detail: in.User + "@" + in.Address + "\n" + key.Type + "\n" + key.Fingerprint + "\n\n请与目标设备上的 SSH 主机指纹核对。", Buttons: []string{"取消", "信任并继续"}})
				mygo.RunOnMain(func() {
					if !a.pageCurrent(w) || !picker.current() {
						return
					}
					busy.Set(false)
					if err != nil {
						messageSig.Set(err.Error())
						return
					}
					if result.Button == 1 {
						a.sshCredentials(w, in, key.Type, picker)
					}
				})
			}()
		})
	}
	pairInput := func(title, placeholder string, value *ui.Signal[string]) *ui.TextInputElement {
		return formInput(title, placeholder, value).Capitalize(ui.CapitalizeNone).Autocorrect(false)
	}
	togglePath := func() { editingWorkerPathSig.Set(!editingWorkerPathSig.Peek()) }
	body := func() {
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				peerID := tailnetPeerSig.Get()
				transportLabel := "直接 SSH"
				if peerID != "" {
					transportLabel = "Tailnet"
				}
				formChoice("连接方式", transportLabel, func(m *ui.Menu) {
					menuChoice(m, "直接 SSH", peerID == "", func() {
						if tailnetPeerSig.Get() != "" {
							tailnetPeerSig.Set("")
							hostSig.Set(directHost)
						}
					})
					menuChoice(m, "通过已有设备", false, func() { a.openRelay(w, draft.DeviceID, picker) })
					menuChoice(m, "通过 Tailnet 连接", peerID != "", func() {
						a.openTailnetPage(w, func(peer tailnet.Peer) {
							if tailnetPeerSig.Get() == "" {
								directHost = hostSig.Get()
							}
							tailnetPeerSig.Set(peer.ID)
							hostSig.Set(peer.Address)
						})
					})
				}).Style(s.MinHeight(49))
			})
			ui.Dynamic(func() {
				if tailnetPeerSig.Get() == "" {
					formRow("主机", func() {
						pairInput("主机", "主机名或 IP 地址", hostSig).ReturnKey(ui.ReturnNext)
					}).Style(s.MinHeight(49))
				} else {
					formRow("主机", func() {
						oneLineDyn(hostSig.Get, 15, mobilePalette.secondary).Style(s.MaxWidth(s.Percent(58)))
					}).Style(s.MinHeight(49))
				}
			})
			formRow("端口", func() {
				pairInput("端口", "22", portSig).ReturnKey(ui.ReturnNext)
			}).Style(s.MinHeight(49))
			formRow("用户名", func() {
				pairInput("用户名", "设备上的用户名", userSig).ReturnKey(ui.ReturnGo).OnSubmit(check)
			}).Style(s.MinHeight(49))
			ui.Show(editingWorkerPathSig.Get, func() {
				formRow("执行服务路径", func() {
					pairInput("执行服务路径", mobileclient.DefaultWorkerPath, workerPathSig).
						ReturnKey(ui.ReturnGo).OnSubmit(check)
				})
			})
			label("连接前核对主机的 SSH 公钥指纹。", 13, mobilePalette.secondary).Style(s.Padding(10, 0))
			ui.Show(func() bool { return messageSig.Get() != "" }, func() {
				labelDyn(messageSig.Get, controlTextSize, mobilePalette.secondary).Style(s.Padding(10, 0))
			})
		}, func() {
			ui.Show(busy.Get, func() { mobileMessage("正在检查连接…") }, func() { primaryAction("检查连接", check) })
		})
	}
	w = a.page("添加设备", func() {
		if picker == nil {
			body()
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			picker.header("添加设备", func() { mobileHeaderButton("执行服务路径", moreSymbol, togglePath) })
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).IgnoreInput(busy.Get).Children(body)
		})
	})
	if picker != nil {
		picker.present(w)
		return
	}
	mygo.SetBarItems(w, mygo.BarItem{Title: "执行服务路径", Icon: toolbarImage(moreSymbol), OnClick: togglePath})
	a.pushNative(parent, w)
}

func (a *mobileApp) readPairHostKey(w *mygo.Window, draft mobileclient.Endpoint, done func(mobileclient.HostKeyInfo, error)) {
	if a.preview {
		done(mobileclient.HostKeyInfo{Fingerprint: "SHA256:mS6bQ1EiR4uJvWRbUZYqASfMJgzeoLaM98ib5qEqOg8", Type: "ssh-ed25519"}, nil)
		return
	}
	route := a.routeDial()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	w.OnClosed(cancel)
	go func() {
		defer cancel()
		key, err := draft.InspectHostKey(ctx, route)
		a.post(func() {
			if a.pageCurrent(w) {
				done(key, err)
			}
		})
	}()
}

func (a *mobileApp) openHostVerification(parent *mygo.Window, draft mobileclient.Endpoint) {
	keySig := ui.NewSignal(mobileclient.HostKeyInfo{})
	problemSig := ui.NewSignal("")
	busySig := ui.NewSignal(false)
	var w *mygo.Window
	scan := func() {
		if busySig.Get() {
			return
		}
		busySig.Set(true)
		problemSig.Set("")
		a.readPairHostKey(w, draft, func(value mobileclient.HostKeyInfo, err error) {
			busySig.Set(false)
			if err != nil {
				problemSig.Set(err.Error())
				keySig.Set(mobileclient.HostKeyInfo{})
			} else {
				keySig.Set(value)
			}
		})
	}
	proceed := func() {
		key := keySig.Get()
		if busySig.Get() || key.Fingerprint == "" {
			return
		}
		in := draft
		in.HostFingerprint = key.Fingerprint
		if err := in.Validate(); err != nil {
			problemSig.Set(err.Error())
			return
		}
		problemSig.Set("")
		a.openSSHCredentials(w, in, key.Type)
	}
	w = a.page("核对主机身份", func() {
		a.capturePost()
		mobilePageWithFooter(func() {
			mobileDetailRow("主机", "", "主机", deviceSymbol, nil, func() {
				oneLine(draft.Address, 11.5, mobilePalette.secondary).Style(s.Font("monospace"), s.MaxWidth(s.Percent(64)))
			})
			ui.Dynamic(func() {
				key := keySig.Get()
				busy := busySig.Get()
				problem := problemSig.Get()
				keyType := "—"
				if key.Type != "" {
					keyType = strings.ToUpper(strings.TrimPrefix(key.Type, "ssh-"))
				}
				mobileRow("密钥类型", "", keyType, permissionSymbol, nil)
				label("在目标设备上核对 SSH 主机指纹，一致后点击「信任并继续」。", 13, mobilePalette.secondary).Style(s.Padding(10, 0, 18))
				if key.Fingerprint != "" {
					label(key.Fingerprint, 13, mobilePalette.ink).Style(s.Font("monospace"), s.Padding(10, 12), s.Radius(10), s.Background(mobilePalette.inset)).Selectable()
					action("复制核对命令", func() {
						copyTextWithFeedback("copy-host-verify-cmd", `for file in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$file" -E sha256; done`, "已复制核对命令")
					})
				}
				if busy {
					mobileMessage("正在检查连接…")
				}
				if problem != "" {
					mobileMessage(problem)
				}
				if !busy && key.Fingerprint == "" {
					action("重新读取指纹", scan)
				}
			})
		}, func() {
			ui.Column().Style(s.Gap(8)).Children(func() {
				primaryAction("信任并继续", proceed).Disabled(func() bool { return busySig.Get() || keySig.Get().Fingerprint == "" })
				secondaryAction("取消", func() { w.Pop() })
			})
		})
	})
	scan()
	a.pushNative(parent, w)
}
