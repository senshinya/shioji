//go:build ios || android

package main

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/portforward"
)

var mobileMessageURL = regexp.MustCompile(`(?i)(?:https?://|file:///)[^\s<>"']+`)

// The default accent is blue and dims when the window becomes inactive.
// Use the paragraph's ink, including the muted text of reasoning blocks.
func mobileMarkdownTheme(th markdown.Theme) *markdown.Theme {
	th.Link = th.Text
	if !th.Link.IsSet() {
		th.Link = s.Palette.Text
	}
	th.LinkWeight = 500
	th.LinkUnderline = true
	return &th
}

func (a *mobileApp) messageTextLinks(parent *mygo.Window, source domain.Session, text string) {
	offset := 0
	for _, indices := range mobileMessageURL.FindAllStringIndex(text, -1) {
		start, end := indices[0], indices[1]
		dest := strings.TrimRight(text[start:end], ".,!?;，。！？；、）】")
		for strings.HasSuffix(dest, ")") && strings.Count(dest, ")") > strings.Count(dest, "(") {
			dest = strings.TrimSuffix(dest, ")")
		}
		if !ui.SafeToOpen(dest) {
			if _, _, err := mobileFileLinkTarget("", dest); err != nil {
				continue
			}
		}
		if start != offset {
			ui.Text(text[offset:start]).Key(start)
		}
		destCopy := dest
		link := ui.Link(destCopy, "").Key(start+1).Label(destCopy).Style(s.TextColor(mobilePalette.ink), s.Underline(true))
		link.ContextMenu(func(menu *ui.Menu) { a.conversationLinkMenu(menu, parent, source, "", destCopy) })
		link.OnClick(func() {
			a.activateConversationLink(parent, source, "", destCopy)
		})
		offset = start + len(dest)
	}
	if offset < len(text) {
		ui.Text(text[offset:])
	}
}

func (a *mobileApp) conversationLinkMenu(menu *ui.Menu, parent *mygo.Window, source domain.Session, sourcePath, dest string) {
	var filePath string
	if target, err := portforward.URLTarget(dest); err == nil && source.ID != "" {
		menu.Item("端口转发并打开").Disabled(!a.model.Connected || a.controller == nil || a.preview).OnClick(func() {
			a.openConversationPage(parent, source, conversationPage{dest: dest, forward: target})
		})
	} else if ui.SafeToOpen(dest) {
		menu.Item("在浏览器中打开").OnClick(func() {
			a.activateConversationLink(parent, source, sourcePath, dest)
		})
	} else if !strings.HasPrefix(dest, "#") {
		if path, _, err := mobileFileLinkTarget(sourcePath, dest); err == nil && source.ID != "" {
			filePath = path
			menu.Item("打开文件…").OnClick(func() {
				a.activateConversationLink(parent, source, sourcePath, dest)
			})
		}
	}
	web := mobileDownloadableURL(dest)
	if source.ID != "" && (web || filePath != "") {
		menu.Item("另存为…").Disabled(a.preview || !a.model.Connected || a.controller == nil).OnClick(func() {
			resource := filePath
			if web {
				resource = dest
			}
			a.exportConversationLink(parent, source, resource, web)
		})
	}
	menu.Item("复制链接").OnClick(func() {
		copyText := dest
		if st := a.artideckState(); st != nil {
			if match, ok := app.MatchArtideckLink(dest, st.status); ok {
				copyText = match.DisplayURL
			}
		}
		mygo.Clipboard.WriteText(copyText)
		mygo.Haptics.Light()
	})
	menu.EditItems()
}

func (a *mobileApp) activateConversationLink(parent *mygo.Window, source domain.Session, sourcePath, dest string) {
	if a.tryOpenMobileArtideckLink(parent, source, dest) {
		return
	}
	if target, err := portforward.URLTarget(dest); err == nil && (target.Host == "localhost" || loopbackAddress(target.Host)) {
		a.openConversationPage(parent, source, conversationPage{dest: dest, forward: target})
		return
	}
	if ui.SafeToOpen(dest) {
		if err := mygo.Shell.OpenExternal(dest); err != nil {
			a.linkError(err)
		}
		return
	}
	target, position, err := mobileFileLinkTarget(sourcePath, dest)
	if err != nil {
		a.linkError(err)
		return
	}
	if !a.preview && a.controller != nil && a.model.Connected {
		a.inspectLinkedFile(parent, source, sourcePath, dest, target, position)
		return
	}
	if position.Line == 0 && app.IsHTMLFile(target) {
		a.openConversationPage(parent, source, conversationPage{dest: dest, htmlPath: target})
		return
	}
	a.openLinkedFile(parent, source, sourcePath, &mobileLinkedPreview{target: target, position: position})
}

func loopbackAddress(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

func (a *mobileApp) linkError(err error) {
	a.model.Error = err.Error()
	a.refresh()
}

func (a *mobileApp) visibleLinkSource(parent *mygo.Window, source domain.Session) bool {
	if !a.pageCurrent(parent) || source.ID == "" {
		return false
	}
	current := a.sessionByID(source.ID)
	if current.WorkspaceID != source.WorkspaceID || current.ThreadID != source.ThreadID {
		return false
	}
	if parent == a.detail {
		root := a.splitRoot()
		if !root.wide {
			return false
		}
		if review := root.currentSplitReview(); review.state != nil {
			return review.owner == a && review.state.session.ID == source.ID
		}
		if a.isParallelPane() {
			return a.model.SessionID == source.ID
		}
		return a.model.SessionID == source.ID || a.parallelDevice == nil && a.parallel == source.ID
	}
	return parent != a.chat || a.model.SessionID == source.ID
}

// HTML files use a scoped worker preview. Only HTTP links create TCP mappings.
type conversationPage struct {
	dest, htmlPath string
	forward        portforward.Target
}

func (a *mobileApp) openConversationPage(parent *mygo.Window, source domain.Session, page conversationPage) {
	if !a.visibleLinkSource(parent, source) {
		return
	}
	root := a.splitRoot()
	m, controller, manager := a.model, a.controller, root.forwards
	device := m.Snapshot.DeviceID
	if a.preview || (page.htmlPath == "" && manager == nil) || controller == nil || !m.Connected || device == "" ||
		source.Context.DeviceID != "" && source.Context.DeviceID != device {
		a.linkError(errors.New("连接会话所属设备后再打开网页"))
		return
	}
	if root.forwardedPageOpen {
		return
	}
	root.forwardedPageOpen = true
	epoch := m.ConnectionEpoch
	generation := m.Snapshot.Generation
	ctx, cancel := context.WithCancel(context.Background())
	unregister := parent.OnClosed(cancel)
	endpoint := a.endpoint
	dial := root.forwardDial(device)
	visible := func() bool {
		return ctx.Err() == nil && a.model == m && a.controller == controller && m.ConnectionEpoch == epoch &&
			m.Snapshot.Generation == generation && a.visibleLinkSource(parent, source)
	}
	go func() {
		probe, done := context.WithTimeout(ctx, 20*time.Second)
		var address string
		var mapping portforward.Mapping
		var created bool
		var err error
		if page.htmlPath != "" {
			address, err = page.previewHTML(probe, controller, endpoint.RouteID(), device, source)
		} else {
			req := portforward.Request{ID: domain.NewID(), DeviceID: device, Name: endpoint.Address,
				Target: page.forward, LocalPort: page.forward.Port, AutoPort: true}
			mapping, err = manager.Create(probe, req, dial)
			created = mapping.ID == req.ID
			if err == nil && mapping.State != "available" {
				err = manager.Retry(probe, mapping.ID)
			}
		}
		done()
		finish := func(err error) {
			mygo.RunOnMain(func() {
				defer cancel()
				defer unregister()
				root.forwardedPageOpen = false
				if err != nil && visible() {
					a.linkError(err)
				}
			})
		}
		if err != nil {
			finish(err)
			return
		}
		mygo.RunOnMain(func() {
			if !visible() {
				if created {
					go manager.CloseID(mapping.ID)
				}
				finish(nil)
				return
			}
			window := parent.NativeHandle()
			go func() {
				if page.htmlPath != "" {
					finish(showForwardedPage(ctx, window, address))
				} else {
					finish(showManagedForward(ctx, window, manager, mapping.ID, page.dest))
				}
			}()
		})
	}()
}

func (page conversationPage) previewHTML(ctx context.Context, controller *app.Controller, connection, device string, source domain.Session) (string, error) {
	target := app.RemoteAttachmentTarget(device, source.WorkspaceID, controller.DialDeviceStream)
	u, err := controller.RemoteHTMLPreview(ctx, connection, target, source.ID, page.htmlPath)
	if err != nil {
		return "", err
	}
	return app.HTMLPreviewAddress(u, page.dest), nil
}
