//go:build ios || android

package main

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

// A menu action can finish several screens later. Only its original composer
// may accept the result, even when the tablet detail window has been reused.
type draftWorkspacePicker struct {
	source    *mobileApp
	parent    *mygo.Window
	editor    *mobileDraftEditor
	workspace string
	form      *mygo.Window
	closeForm func()
	dismissed bool
}

func (a *mobileApp) draftPicker(parent *mygo.Window, editor *mobileDraftEditor) *draftWorkspacePicker {
	return &draftWorkspacePicker{source: a, parent: parent, editor: editor, workspace: a.model.WorkspaceID}
}

func (p *draftWorkspacePicker) current() bool {
	a := p.source
	if p.dismissed || !a.pageCurrent(p.parent) || a.activeDraftWindow() != p.parent || a.model.SessionID != "" || a.model.HasPendingInputForSession("") || a.firstSubmissionVisible(p.parent) {
		return false
	}
	owner := a.draftOwner
	if owner == nil {
		owner = a.focusDevice()
	}
	if owner != a {
		return false
	}
	if p.workspace != "" && a.model.WorkspaceID != p.workspace {
		return false
	}
	return p.editor == nil || (p.editor.model == a.model && p.editor.target.key == "home" && !p.editor.pending())
}

func (p *draftWorkspacePicker) saveSource() bool {
	if !p.current() {
		return false
	}
	if p.editor != nil {
		p.editor.Publish(p.source.model, "home")
	}
	p.source.save()
	return true
}

func (p *draftWorkspacePicker) menu(menu *ui.Menu) {
	a := p.source
	catalogs := a.browseCatalogs()
	devices := a.sessionDeviceChoices(catalogs)
	items := a.orderedWorkspaces(catalogs)
	id := a.model.Snapshot.DeviceID
	if id == "" {
		id = a.endpoint.DeviceID
	}
	if len(items) == 0 {
		for _, ws := range a.model.Snapshot.Workspaces {
			if !ws.Archived && ws.ID != "" && (ws.DeviceID == "" || ws.DeviceID == id) {
				items = append(items, sessionWorkspaceChoice{name: ws.Name, device: a.deviceName(), location: mobileclient.WorkspaceLocation{DeviceID: id, WorkspaceID: ws.ID}})
			}
		}
	}
	for _, item := range items {
		loc := item.location
		name := item.name
		if len(devices) > 1 && item.device != "" {
			name += " · " + item.device
		}
		selected := loc.DeviceID == id && loc.WorkspaceID == p.workspace
		menuChoice(menu, name, selected, func() {
			if selected || !p.saveSource() {
				return
			}
			dev := a
			if loc.DeviceID != id {
				var err error
				dev, err = a.acquireDevice(loc.DeviceID, acquireDraft)
				if err != nil {
					a.model.Error = err.Error()
					a.refresh()
					return
				}
			}
			p.selectWorkspace(dev, loc.WorkspaceID)
		})
	}
	if len(items) > 0 {
		menu.Separator()
	}
	if len(devices) > 1 {
		menu.Submenu("新建工作区", func(sub *ui.Menu) {
			for _, d := range devices {
				sub.Item(d.name).Icon(mobileDeviceMenuIcon(d.icon)).OnClick(func() { p.create(d.deviceID) })
			}
		}).Icon(mobileMenuIcon(plusSymbol))
	} else if len(devices) == 1 {
		menu.Item("新建工作区").Icon(mobileMenuIcon(plusSymbol)).OnClick(func() { p.create(devices[0].deviceID) })
	} else if id != "" {
		menu.Item("新建工作区").Icon(mobileMenuIcon(plusSymbol)).OnClick(func() { p.create(id) })
	}
	menu.Item("添加设备").Icon(mobileMenuIcon(deviceSymbol)).OnClick(p.addDevice)
}

func (p *draftWorkspacePicker) create(id string) {
	if !p.saveSource() {
		return
	}
	a := p.source
	dev := a
	if id != "" && id != a.model.Snapshot.DeviceID && id != a.endpoint.DeviceID {
		var err error
		dev, err = a.acquireDevice(id, acquireBackground)
		if err != nil {
			a.model.Error = err.Error()
			a.refresh()
			return
		}
	}
	dev.workspaceForm(p.parent, domain.Workspace{}, "常规", nil, p)
}

func (p *draftWorkspacePicker) addDevice() {
	if p.saveSource() {
		p.source.splitRoot().pairForm(p.parent, mobileclient.Endpoint{}, p)
	}
}

func (p *draftWorkspacePicker) present(w *mygo.Window) {
	p.form = w
	w.OnClosed(func() { p.dismissed = true })
	if runtime.GOOS == "android" {
		// The native form stack consumes both navigation and keyboard insets on
		// pushed pages. A collapsed Material sheet clips the directory footer.
		id := w.NativeHandle()
		p.closeForm = func() { p.source.callUIKit("dismissForm", map[string]uintptr{"window": id}, nil) }
		p.source.callUIKit("presentForm", map[string]any{"window": id, "hideBar": true, "width": 520, "height": 620}, func(err error) {
			if err != nil && p.source.windows[w] {
				w.Close()
			}
		})
		return
	}
	sheet := mygo.PresentSheet(p.parent, w, mygo.SheetOptions{Detents: []float64{0.72, 1}})
	p.closeForm = sheet.Dismiss
}

func (p *draftWorkspacePicker) dismiss() {
	if p.closeForm != nil && !p.dismissed {
		p.dismissed = true
		p.closeForm()
	}
}

func (p *draftWorkspacePicker) header(title string, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(14, 16, 4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		mobileHeaderButton("取消", closeSymbol, p.dismiss)
		oneLine(title, 17, mobilePalette.ink).Style(s.Grow(1), s.TextAlign(s.Center), s.FontWeight(620))
		trailing()
	})
}

func (p *draftWorkspacePicker) selectWorkspace(dev *mobileApp, id string) {
	// Direct choices were validated immediately before acquiring the device.
	// At a one-device limit this acquisition can evict the saved source.
	if dev.closed || (p.form != nil && !p.current()) {
		return
	}
	ws := dev.workspace(id)
	if id == "" || ws.Archived || (ws.ID == "" && dev.model.Connected) || (ws.DeviceID != "" && ws.DeviceID != dev.model.Snapshot.DeviceID) {
		return
	}
	a := p.source
	a.gitSendWait = ""
	a.draftOwner = dev
	dev.model.WorkspaceID = id
	dev.model.SessionID = ""
	dev.rebindHomeDraftAttachments()
	dev.save()
	dev.gitSendWait = ""
	if dev.model.Error == mobileGitCheckingSubmissionError {
		dev.model.Error = ""
	}
	dev.loadGit(id)
	dev.refresh()
	if dev != a && !dev.model.HasDraftContent("home") && !dev.model.HasPendingInputForSession("") {
		text := a.model.Drafts["home"]
		if strings.TrimSpace(text) != "" {
			offer := func() { dev.offerDraftText(p.parent, id, text) }
			if p.form != nil {
				p.form.OnClosed(offer)
			} else {
				offer()
			}
		}
	}
	p.dismiss()
}

func (a *mobileApp) offerDraftText(parent *mygo.Window, workspace, text string) {
	picker := a.draftPicker(parent, nil)
	if picker.workspace != workspace || !picker.current() {
		return
	}
	go func() {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Message: "带入原设备的草稿文字？", Detail: "仅复制文字，附件和引用保留在原设备。", Buttons: []string{"取消", "带入文字"}})
		if err == nil && result.Button == 1 {
			mygo.RunOnMain(func() {
				if picker.current() && !a.model.HasDraftContent("home") {
					a.model.Drafts["home"] = text
					a.save()
					a.refresh()
				}
			})
		}
	}()
}

func (p *draftWorkspacePicker) created(dev *mobileApp, ws domain.Workspace) error {
	if ws.ID == "" || ws.Archived || ws.DeviceID == "" || ws.DeviceID != dev.model.Snapshot.DeviceID {
		return fmt.Errorf("执行设备返回的工作区无效")
	}
	if !p.current() {
		p.dismiss()
		return nil
	}
	// The create receipt can arrive before the snapshot subscription.
	if dev.workspace(ws.ID).ID == "" {
		dev.model.Snapshot.Workspaces = append(dev.model.Snapshot.Workspaces, ws)
	}
	p.selectWorkspace(dev, ws.ID)
	return nil
}
