//go:build ios || android

package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

type contextMenuCommand struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Symbol      string `json:"symbol"`
	Destructive bool   `json:"destructive,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	run         func()
}

type contextMenuRow struct {
	Node     string               `json:"node,omitempty"`
	Key      string               `json:"key"`
	Rect     [4]float32           `json:"rect"`
	Preview  bool                 `json:"preview"`
	Message  *contextMenuMessage  `json:"message,omitempty"`
	Commands []contextMenuCommand `json:"commands,omitempty"`
}

type contextMenuMessage struct {
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"`
}

type contextMenuTarget struct {
	location app.SessionLocation
	session  domain.Session
	open     func()
	message  *contextMenuMessage
	commands []contextMenuCommand
}

type contextMenuFrame struct {
	rows     []contextMenuRow
	excluded [][4]float32
	targets  map[string]contextMenuTarget
	zoom     float32
}

func (f *contextMenuFrame) excludeRect(r ui.Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	rect := [4]float32{r.X, r.Y, r.W, r.H}
	if !slices.Contains(f.excluded, rect) {
		f.excluded = append(f.excluded, rect)
	}
}

func (f *contextMenuFrame) exclude(el ui.Element) {
	el.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if !el.Valid() {
			return
		}
		f.excludeRect(el.Bounds())
	})
}

func (f *contextMenuFrame) add(row ui.Element, key string, target contextMenuTarget, clips ...ui.Element) {
	if target.session.ID == "" && target.message == nil && len(target.commands) == 0 {
		return
	}
	if f.targets == nil {
		f.targets = make(map[string]contextMenuTarget)
	}
	f.targets[key] = target
	row.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		// A row retained for its exit transition no longer owns a menu target.
		if !row.Valid() {
			return
		}
		r := row.Bounds()
		for _, clip := range clips {
			r = intersectMenuRect(r, clip.Bounds())
		}
		if r.W <= 0 || r.H <= 0 {
			return
		}
		node := ""
		if len(target.commands) > 0 || target.message != nil {
			node = strconv.FormatUint(row.ID(), 10)
		}
		entry := contextMenuRow{Node: node, Key: key, Rect: [4]float32{r.X, r.Y, r.W, r.H},
			Preview: target.session.ID != "", Message: target.message, Commands: target.commands}
		if idx := slices.IndexFunc(f.rows, func(existing contextMenuRow) bool { return existing.Key == key }); idx >= 0 {
			f.rows[idx] = entry
		} else {
			f.rows = append(f.rows, entry)
		}
	})
}

func intersectMenuRect(r, clip ui.Rect) ui.Rect {
	left, top := max(r.X, clip.X), max(r.Y, clip.Y)
	right, bottom := min(r.X+r.W, clip.X+clip.W), min(r.Y+r.H, clip.Y+clip.H)
	return ui.Rect{X: left, Y: top, W: max(0, right-left), H: max(0, bottom-top)}
}

const contextMenuUpdateInterval = 80 * time.Millisecond

type mobileContextMenu struct {
	sequence        int
	lastRows        []contextMenuRow
	lastExcluded    [][4]float32
	pendingRows     []contextMenuRow
	pendingExcluded [][4]float32
	debounceTimer   *time.Timer
	pendingToken    uint64
	targets         map[string]contextMenuTarget
	preview         *archiveConversationPreview
}

func (m *mobileContextMenu) cancelPending() {
	m.pendingToken++
	if m.debounceTimer != nil {
		m.debounceTimer.Stop()
		m.debounceTimer = nil
	}
	m.pendingRows, m.pendingExcluded = nil, nil
}

func contextMenuMessageEqual(a, b *contextMenuMessage) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Text == b.Text && slices.Equal(a.Attachments, b.Attachments)
}

func contextMenuCommandsEqual(a, b []contextMenuCommand) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Title != b[i].Title || a[i].Symbol != b[i].Symbol ||
			a[i].Destructive != b[i].Destructive || a[i].Disabled != b[i].Disabled {
			return false
		}
	}
	return true
}

// contextMenuRowsEqual checks exact equality including rects; structureSame is
// true when keys, commands, preview and message metadata match and only rects
// moved (e.g., during active scrolling).
func contextMenuRowsDiff(a, b []contextMenuRow) (exactEqual, structureSame bool) {
	if len(a) != len(b) {
		return false, false
	}
	exact := true
	for i := range a {
		ra, rb := a[i], b[i]
		if ra.Key != rb.Key || ra.Node != rb.Node || ra.Preview != rb.Preview ||
			!contextMenuMessageEqual(ra.Message, rb.Message) ||
			!contextMenuCommandsEqual(ra.Commands, rb.Commands) {
			return false, false
		}
		if ra.Rect != rb.Rect {
			exact = false
		}
	}
	return exact, true
}

func (m *mobileContextMenu) flushPending(a *mobileApp, w *mygo.Window, token uint64) {
	if m.pendingToken != token || m.pendingRows == nil {
		return
	}
	rows, excl := m.pendingRows, m.pendingExcluded
	m.pendingRows, m.pendingExcluded = nil, nil
	m.debounceTimer = nil
	m.sendToUIKit(a, w, rows, excl)
}

func (m *mobileContextMenu) sendToUIKit(a *mobileApp, w *mygo.Window, rows []contextMenuRow, excluded [][4]float32) {
	m.lastRows = rows
	m.lastExcluded = excluded
	m.sequence++
	if a == nil || w == nil {
		return
	}
	a.callUIKit("rowContextMenus", map[string]any{
		"window":   w.NativeHandle(),
		"sequence": m.sequence,
		"rows":     rows,
		"excluded": excluded,
	}, nil)
}

func (m *mobileContextMenu) publish(a *mobileApp, w *mygo.Window, f contextMenuFrame, viewport ui.Rect) {
	m.targets = f.targets
	visible := make([]contextMenuRow, 0, len(f.rows))
	for _, row := range f.rows {
		r := intersectMenuRect(ui.Rect{X: row.Rect[0], Y: row.Rect[1], W: row.Rect[2], H: row.Rect[3]}, viewport)
		if r.W > 0 && r.H > 0 {
			rect := mobileWindowRect(r, f.zoom)
			row.Rect = [4]float32{rect.X, rect.Y, rect.W, rect.H}
			visible = append(visible, row)
		}
	}
	excluded := make([][4]float32, 0, len(f.excluded))
	for _, rect := range f.excluded {
		r := intersectMenuRect(ui.Rect{X: rect[0], Y: rect[1], W: rect[2], H: rect[3]}, viewport)
		if r.W > 0 && r.H > 0 {
			scaled := mobileWindowRect(r, f.zoom)
			excluded = append(excluded, [4]float32{scaled.X, scaled.Y, scaled.W, scaled.H})
		}
	}
	exactRows, structureSame := contextMenuRowsDiff(m.lastRows, visible)
	exactExcluded := slices.Equal(m.lastExcluded, excluded)
	if exactRows && exactExcluded {
		m.cancelPending()
		return
	}
	// If only rects moved (active scroll or row transition) and we already
	// published a frame, throttle UIKit bridge pushes to ~80ms so scrolling and
	// animations stay 120Hz silky while still delivering settled rects promptly
	// even if unrelated timers or animations keep rebuilding the window.
	if m.sequence > 0 && structureSame && len(visible) > 0 && len(excluded) == len(m.lastExcluded) {
		m.pendingRows = visible
		m.pendingExcluded = excluded
		if m.debounceTimer != nil {
			return
		}
		m.pendingToken++
		token := m.pendingToken
		m.debounceTimer = time.AfterFunc(contextMenuUpdateInterval, func() {
			mygo.RunOnMain(func() { m.flushPending(a, w, token) })
		})
		return
	}
	m.cancelPending()
	m.sendToUIKit(a, w, visible, excluded)
}

// A retained row need not paint again when another part of the conversation
// changes. Read all mounted queue hit areas together at the window's draw,
// including both panes on iPad. Disposing a queue drops its action closures.
type queueMenuPanel struct {
	panel, list ui.Element
	rows        []queueMenuRow
}

type queueMenuRow struct {
	item, slot, edit, remove ui.Element
	key                      string
	target                   contextMenuTarget
}

var queueMenus sync.Map // *ui.Context -> *[]*queueMenuPanel

func mountQueueMenu(panel, list ui.Element) *queueMenuPanel {
	q := &queueMenuPanel{panel: panel, list: list}
	if v, ok := queueMenus.Load(ui.Current()); ok {
		panels := v.(*[]*queueMenuPanel)
		*panels = append(*panels, q)
		ui.OnCleanup(func() {
			*panels = slices.DeleteFunc(*panels, func(p *queueMenuPanel) bool { return p == q })
		})
	}
	return q
}

func (m *mobileContextMenu) drawQueues(a *mobileApp, w *mygo.Window) {
	c := ui.Current()
	var panels []*queueMenuPanel
	queueMenus.Store(c, &panels)
	ui.OnCleanup(func() { queueMenus.CompareAndDelete(c, &panels) })
	c.Root().DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
		frame := contextMenuFrame{zoom: ui.Untrack(c.Zoom)}
		for _, panel := range panels {
			clip := intersectMenuRect(panel.panel.Bounds(), panel.list.Bounds())
			for _, row := range panel.rows {
				r := intersectMenuRect(row.item.Bounds(), intersectMenuRect(clip, row.slot.Bounds()))
				if r.W <= 0 || r.H <= 0 {
					continue
				}
				if frame.targets == nil {
					frame.targets = make(map[string]contextMenuTarget)
				}
				frame.targets[row.key] = row.target
				frame.rows = append(frame.rows, contextMenuRow{
					Node: strconv.FormatUint(row.item.ID(), 10), Key: row.key,
					Rect:    [4]float32{r.X, r.Y, r.W, r.H},
					Message: row.target.message, Commands: row.target.commands,
				})
				frame.excludeRect(intersectMenuRect(clip, row.edit.Bounds()))
				frame.excludeRect(intersectMenuRect(clip, row.remove.Bounds()))
			}
		}
		m.publish(a, w, frame, viewport)
	})
}

func (m *mobileContextMenu) listen(a *mobileApp, w *mygo.Window) {
	off := uikit.On("rowContextAction", func(data []byte) {
		var event struct {
			Window               uintptr
			Key, Action, Request string
		}
		if json.Unmarshal(data, &event) != nil || event.Window != w.NativeHandle() {
			return
		}
		if event.Action == "closePreview" {
			if m.preview != nil && m.preview.request == event.Request {
				m.preview.close()
				m.preview = nil
			}
			return
		}
		if !a.pageCurrent(w) {
			return
		}
		target, found := m.targets[event.Key]
		if !found {
			return
		}
		switch event.Action {
		case "preview":
			if target.session.ID != "" && event.Request != "" {
				m.preview.close()
				m.preview = a.startArchiveConversationPreview(w, target.location, target.session, event.Request)
			}
		case "open":
			if target.open != nil {
				target.open()
			}
		default:
			if i := slices.IndexFunc(target.commands, func(command contextMenuCommand) bool { return command.ID == event.Action && !command.Disabled }); i >= 0 {
				target.commands[i].run()
			}
		}
	})
	w.OnClosed(func() {
		off()
		m.cancelPending()
		m.preview.close()
		m.preview = nil
	})
}
