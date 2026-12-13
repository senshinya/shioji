//go:build ios || android

package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type attentionTarget struct {
	device, workspace, session, thread string
	request, work, completion          string
	revision                           int64
}

type attentionEntries struct {
	requests []mobileclient.DeviceRequest
	replies  []mobileclient.DeviceReply
}

func requestAttentionTarget(entry mobileclient.DeviceRequest) attentionTarget {
	return attentionTarget{device: entry.DeviceID, workspace: entry.WorkspaceID, session: entry.Request.SessionID,
		thread: entry.ThreadID, request: entry.Request.ID, work: entry.Request.WorkID, revision: entry.Request.Revision}
}

func replyAttentionTarget(entry mobileclient.DeviceReply) attentionTarget {
	return attentionTarget{device: entry.DeviceID, workspace: entry.Session.WorkspaceID, session: entry.Session.ID,
		thread: entry.Session.ThreadID, completion: entry.CompletionID}
}

func (a *mobileApp) currentAttentionEntries() attentionEntries {
	address := a.deviceLabel(a.endpoint.DeviceID, a.activeEndpoint().Address)
	if a.preview {
		address = a.deviceName()
	}
	catalog := a.model.Snapshot
	return attentionEntries{
		requests: mobileclient.DeviceRequests(catalog, address),
		replies: mobileclient.DeviceReplies(catalog, address, func(s domain.Session) bool {
			return (a.preview || a.model.WorkerMinor > 0) && a.model.HasCompletedReply(s.ID)
		}),
	}
}

func (a *mobileApp) remoteAttentionEntries(catalog mobileclient.DeviceCatalog) attentionEntries {
	cutoff := a.focusDevice().model.CompletionCutoffForSnapshot(catalog.Snapshot, catalog.RequestedAt)
	return attentionEntries{
		requests: mobileclient.DeviceRequests(catalog.Snapshot, mobileDeviceName(catalog.Name, catalog.Address)),
		replies: mobileclient.DeviceReplies(catalog.Snapshot, mobileDeviceName(catalog.Name, catalog.Address), func(s domain.Session) bool {
			return mobileclient.UnreadReplySince(s, cutoff)
		}),
	}
}

func (a *mobileApp) openAttentionTarget(parent *mygo.Window, target attentionTarget) string {
	session := a.sessionByID(target.session)
	if !a.model.Connected || a.model.Snapshot.DeviceID != target.device ||
		session.ID == "" || session.WorkspaceID != target.workspace || session.ThreadID != target.thread ||
		session.Context.DeviceID != "" && session.Context.DeviceID != target.device {
		return "会话已改变，请重试"
	}
	if target.request == "" {
		if !a.model.HasCompletedReply(session.ID) ||
			target.completion != "" && (session.Completion == nil || session.Completion.ID != target.completion || !session.Completion.Unread) {
			return "回复已处理或更新"
		}
		a.openAttentionReply(parent, session.ID)
		return ""
	}
	for _, record := range a.model.Snapshot.PendingRequests {
		if record.ID == target.request && record.SessionID == target.session && record.WorkID == target.work &&
			record.Revision == target.revision && pendingRequest(record) {
			if a.wide && parent == a.home && target.work != "" {
				a.selectSession(session.ID)
				parent = a.detail
			}
			a.showAttentionRequest(parent, record)
			return ""
		}
	}
	return "请求已处理或失效"
}

func (a *mobileApp) openAttention(parent *mygo.Window) {
	if a.wide && parent == a.home {
		parent = a.detail
	}
	var w *mygo.Window
	var chosen *attentionTarget
	var deadline time.Time
	var stop context.CancelFunc
	pending, failed := 0, 0
	notice := ""
	remotes := map[string]attentionEntries{}
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }
	readOthers := func() {
		if a.preview || pending > 0 || chosen != nil {
			return
		}
		notice = ""
		a.retryDisconnectedPoolDevices()
		var devices []savedMobileDevice
		for _, device := range a.savedDevices.Devices {
			if a.poolDevice(device.Endpoint.DeviceID) == nil {
				devices = append(devices, device)
			}
		}
		if len(devices) == 0 {
			return
		}
		defer bumpLocal()
		signer, err := a.identity()
		if err != nil {
			notice = "无法读取设备连接身份"
			return
		}
		if stop != nil {
			stop()
		}
		ctx, cancel := context.WithCancel(context.Background())
		stop = cancel
		route := a.routeDial()
		pool := a.splitRoot().sshPool
		pending, failed = len(devices), 0
		for _, device := range devices {
			device := device
			go func() {
				read, cancel := context.WithTimeout(mobileclient.WithSSHPool(ctx, pool), 15*time.Second)
				defer cancel()
				catalog, err := mobileclient.ReadDeviceCatalog(read, device, signer, route)
				mygo.RunOnMain(func() {
					if ctx.Err() != nil || !a.pageCurrent(w) {
						return
					}
					pending--
					id := device.Endpoint.DeviceID
					if err != nil {
						failed++
						delete(remotes, id)
					} else {
						remotes[id] = a.remoteAttentionEntries(catalog)
					}
					bumpLocal()
				})
			}()
		}
	}
	focus := func(target attentionTarget) {
		defer bumpLocal()
		notice = ""
		if !a.preview {
			dev, err := a.acquireDevice(target.device, acquireFocus)
			if err != nil {
				notice = err.Error()
				return
			}
			a.setFocusedDevice(dev)
		}
		chosen, deadline = &target, time.Now().Add(15*time.Second)
	}
	w = a.page("待我处理", func() {
		c := ui.Current()
		sig := a.signals()
		p := mobilePalette
		mobilePageBody(func() {
			ui.Dynamic(func() {
				localRev.Get()
				sig.requestsRev.Get()
				sig.devicesRev.Get()
				sig.sessionsRev.Get()
				if chosen != nil {
					target := *chosen
					targetDev := a.poolDevice(target.device)
					if a.preview {
						targetDev = a.focusDevice()
					}
					switch {
					case targetDev != nil && targetDev.model.Connected && targetDev.model.Snapshot.DeviceID == target.device:
						chosen = nil
						a.setFocusedDevice(targetDev)
						notice = targetDev.openAttentionTarget(w, target)
					case !c.Now().Before(deadline):
						chosen, notice = nil, "无法连接会话所属的设备"
					default:
						cancel := c.After(deadline.Sub(c.Now()), bumpLocal)
						ui.OnCleanup(cancel)
					}
				}
				var items attentionEntries
				included := make(map[string]bool)
				disconnected := false
				for _, dev := range a.allPoolDevices() {
					if !dev.model.Connected && dev.endpoint.DeviceID != "" {
						disconnected = true
					}
					id := dev.model.Snapshot.DeviceID
					if id == "" {
						continue
					}
					included[id] = true
					entries := dev.currentAttentionEntries()
					items.requests = append(items.requests, entries.requests...)
					items.replies = append(items.replies, entries.replies...)
				}
				for _, device := range a.savedDevices.Devices {
					if id := device.Endpoint.DeviceID; id != "" && !included[id] && a.poolDevice(id) == nil {
						items.requests = append(items.requests, remotes[id].requests...)
						items.replies = append(items.replies, remotes[id].replies...)
					}
				}
				mobileSection("需要行动")
				status := notice
				switch {
				case chosen != nil:
					status = "正在连接会话所属的设备…"
				case status == "" && pending > 0:
					status = "正在检查其他设备…"
				case status == "" && (failed > 0 || disconnected):
					status = "部分设备暂不可用，列表可能不完整"
				}
				if status != "" {
					label(status, captionTextSize, p.secondary).Key("attention-status").Style(s.Padding(2, 0, 6)).Role(ui.RoleStatus)
				}
				for _, entry := range items.requests {
					entry := entry
					request := entry.Request
					title := requestName(request)
					state := "待审批"
					if len(request.Questions) != 0 || len(request.Fields) != 0 {
						state = "待答问题"
					}
					scope := strings.Join(slices.DeleteFunc([]string{entry.SessionTitle, entry.Workspace, entry.Address}, func(part string) bool {
						return part == "" || part == title
					}), " · ")
					mobileDetailRow(title, scope, title, infoSymbol,
						func() {
							focus(requestAttentionTarget(entry))
						}, func() {
							oneLine(state, captionTextSize, p.warning)
						}).Key([4]string{entry.DeviceID, request.SessionID, request.WorkID, request.ID}).Value(scope).Disabled(chosen != nil)
				}
				found := len(items.requests)+len(items.replies) != 0
				type pendingSendItem struct {
					dev     *mobileApp
					id      string
					session domain.Session
				}
				var pendingSends []pendingSendItem
				for _, dev := range a.allPoolDevices() {
					for id, pending := range dev.model.Pending {
						if session := dev.sessionByID(pending.SessionID); session.ID != "" {
							pendingSends = append(pendingSends, pendingSendItem{dev: dev, id: id, session: session})
						}
					}
				}
				hasPendingSends := len(pendingSends) > 0
				if hasPendingSends {
					if len(a.savedDevices.Devices) > 1 || len(items.requests) > 0 {
						mobileGroupHeading("待核对发送")
					}
					for _, item := range pendingSends {
						found = true
						item := item
						var open func()
						if chosen == nil {
							open = func() {
								a.setFocusedDevice(item.dev)
								item.dev.openSessionFrom(w, item.session.ID)
							}
						}
						mobileRow(item.session.Title, item.dev.workspace(item.session.WorkspaceID).Name+" · "+item.dev.deviceName(),
							"待核对", clockSymbol, open).Key("pending:" + item.id)
					}
				}
				if len(items.replies) > 0 && (len(items.requests) > 0 || hasPendingSends) {
					mobileGroupHeading("未读回复")
				}
				for _, reply := range items.replies {
					reply := reply
					session := reply.Session
					scope := strings.Trim(reply.Workspace+" · "+reply.Address, " ·")
					mobileDetailRow(session.Title, scope, "查看未读回复："+session.Title, checkSymbol, func() {
						focus(replyAttentionTarget(reply))
					}, func() {
						oneLine("未读回复", captionTextSize, p.secondary)
					}).Key([3]string{"completion", reply.DeviceID, session.ID}).Value(scope).Disabled(chosen != nil)
				}
				if !found && status == "" {
					mobileMessage("当前没有待处理事项")
				}
			})
		})
	})
	w.OnClosed(func() {
		if stop != nil {
			stop()
		}
	})
	if len(a.savedDevices.Devices) > 1 && !a.preview {
		mygo.SetBarItems(w, mygo.BarItem{Title: "刷新待处理请求", Icon: toolbarImage(refreshSymbol), OnClick: readOthers})
	}
	readOthers()
	a.pushNative(parent, w)
}

func (a *mobileApp) openAttentionReply(w *mygo.Window, session string) {
	delete(a.model.HistoryAnchors, session)
	a.openSessionFrom(w, session)
	detail := a.model.Details[session]
	if detail.History != nil && detail.History.Newer {
		a.readTranscriptHistory(session, detail, domain.HistoryQuery{})
	} else if state := a.history[session]; state != nil {
		state.ScrollToEnd()
	}
}

func (a *mobileApp) showAttentionRequest(w *mygo.Window, request domain.PendingRequest) {
	a.focusRequest(request)
	if request.WorkID == "" {
		a.openSessionFrom(w, request.SessionID)
		return
	}
	for _, work := range domain.SessionWorks(a.model.Details[request.SessionID]) {
		if work.ID == request.WorkID {
			a.openWork(w, request.SessionID, work)
			return
		}
	}
	a.openWork(w, request.SessionID, domain.WorkActivity{ID: request.WorkID, Kind: "agent"})
}
