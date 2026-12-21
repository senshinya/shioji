package ui

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/portforward"
)

func (v *View) forwardLinkMenu(session domain.Session) func(*n.Menu, string) {
	c := n.Current()
	connection := v.Model.WorkspaceConnection(session.WorkspaceID)
	device := v.Model.ConnectionDeviceID(connection)
	owned := session.ID != "" && (session.Context.DeviceID == "" || session.Context.DeviceID == device)
	return func(menu *n.Menu, dest string) {
		if _, err := portforward.URLTarget(dest); owned && err == nil && connection != "" && connection != "local" && device != "" {
			menu.Item("端口转发并打开").Disabled(v.Controller == nil).OnClick(func() {
				v.openForwardedLink(session, dest)
			})
			menu.Separator()
		}
		address, _ := url.Parse(dest)
		web := address != nil && (address.Scheme == "http" || address.Scheme == "https") && address.Hostname() != "" && address.User == nil
		path, position, fileErr := fileLinkTarget(dest)
		file := fileErr == nil && !n.SafeToOpen(dest) && !strings.HasPrefix(dest, "#")
		if owned && (web || file || n.SafeToOpen(dest)) {
			label := "用默认应用打开"
			if file {
				label = "打开方式…"
			}
			menu.Item(label).Disabled(file && (v.Controller == nil || !v.Model.Connected)).OnClick(func() {
				if file {
					v.startFileDestination(session, path, fileLinkPreview, position, dest)
				} else if _, err := portforward.URLTarget(dest); err == nil && connection != "" && connection != "local" {
					v.openForwardedLink(session, dest)
				} else {
					c.OpenURLThen(dest, func(err error) {
						if err != nil {
							v.persistenceModel().Error = err.Error()
							v.bump(v.signals().bannerRev)
						}
					})
				}
			})
		}
		if owned && (web || file) {
			menu.Item("另存为…").Disabled(v.Controller == nil || !v.Model.Connected).OnClick(func() {
				resource := dest
				if file {
					resource = path
				}
				v.startLinkResource(session, resource, fileLinkSave)
			})
		}
		menu.Item("复制链接").OnClick(func() {
			c.WriteClipboard(dest)
		})
		menu.EditItemsWithCopyFallback(func() {
			if file {
				c.WriteClipboard(path)
			} else {
				c.WriteClipboard(dest)
			}
		})
	}
}

func (v *View) openForwardedLink(session domain.Session, dest string) {
	connection := v.Model.WorkspaceConnection(session.WorkspaceID)
	v.openDeviceForwardedLink(connection, dest)
}

func (v *View) openDeviceForwardedLink(connection, dest string) bool {
	if connection == "" || connection == "local" || v.Controller == nil {
		return false
	}
	device := v.Model.ConnectionDeviceID(connection)
	target, err := portforward.URLTarget(dest)
	if err != nil || device == "" {
		return false
	}
	input := app.ForwardInput{Request: portforward.Request{DeviceID: device, ConnectionID: connection, Name: v.Model.DeviceName(device), Target: target, LocalPort: target.Port, AutoPort: true}, URL: dest, OpenURL: openForwardURL}
	if !v.Controller.Do(app.Job{ConnectionID: connection, Method: "$forward.create", Input: input, Apply: func(m *app.Model, body json.RawMessage, err error) {
		if err != nil {
			m.Error = err.Error()
			return
		}
		var item portforward.Mapping
		if json.Unmarshal(body, &item) == nil {
			v.revealForward(item.ID)
		}
	}}) {
		v.persistenceModel().Error = "操作繁忙，请重试"
	}
	return true
}

var messageURL = regexp.MustCompile(`(?i)(?:https?://|file:///)[^\s<>"']+`)

// Plain user text keeps its native selection and inline reference objects;
// only actual URL runs become native links, without parsing Markdown syntax.
func (v *View) userMessageLinks(text string) {
	menu := v.forwardLinkMenu(v.Model.Details[v.Model.SessionID].Session)
	at := 0
	for _, span := range messageURL.FindAllStringIndex(text, -1) {
		start, end := span[0], span[1]
		raw := strings.TrimRight(text[start:end], ".,!?;，。！？；、）】")
		for strings.HasSuffix(raw, ")") && strings.Count(raw, ")") > strings.Count(raw, "(") {
			raw = strings.TrimSuffix(raw, ")")
		}
		end = start + len(raw)
		n.Text(text[at:start])
		target := raw
		if !n.SafeToOpen(raw) {
			target = ""
		}
		rawURL := raw
		link := n.Link(raw, target).Style(s.Underline(true), s.TextColor(s.Palette.Text))
		if target == "" {
			link.OnClick(func() {
				if path, position, err := fileLinkTarget(rawURL); err == nil {
					v.startFileDestination(v.Model.Details[v.Model.SessionID].Session, path, fileLinkPreview, position, rawURL)
				}
			})
		}
		if menu != nil {
			link.ContextMenu(func(m *n.Menu) { menu(m, rawURL) })
		}
		at = end
	}
	if at < len(text) {
		n.Text(text[at:])
	}
}
