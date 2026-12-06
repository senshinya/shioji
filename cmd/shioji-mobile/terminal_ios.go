package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
	"shioji/internal/terminalvt"
)

type terminalNavHeader struct {
	title    string
	subtitle string
	status   string
}

type mobileTerminalPhase uint8

const (
	mobileTerminalConnecting mobileTerminalPhase = iota
	mobileTerminalConnected
	mobileTerminalExited
	mobileTerminalFailed
)

type mobileTerminalSession struct {
	app      *mobileApp
	window   *mygo.Window
	endpoint mobileclient.Endpoint
	device   string
	workdir  string
	route    string
	id       int

	screen *terminalvt.Screen
	input  mobileclient.TerminalInputState

	mu           sync.Mutex
	stream       mobileclient.TerminalStream
	cancel       context.CancelFunc
	closed       bool
	phase        mobileTerminalPhase
	transportTag string
	errMessage   string
	exitCode     int
	title        string
	cols         int
	rows         int

	// UI state accessed only on the main thread.
	renderer         mobileTerminalRenderer
	imeBuffer        string
	imeFocused       bool
	focusRequested   bool
	refocusPending   bool
	blurRequested    bool
	scrollOffset     int
	showTitleDetail  bool
	lastNavHeader    terminalNavHeader
	pendingToast     string
	findOpen         bool
	findFocus        bool
	findQuery        string
	findMatchedQuery string
	findIndex        int
	findVersion      uint64
	findMatches      []terminalvt.SearchMatch

	// Touch scrollback / tap state on the terminal canvas.
	touchActive    bool
	touchDidDrag   bool
	touchDownY     float32
	touchLastY     float32
	touchDragAccum float32

	// Coalesced paint throttling for high-throughput PTY streams.
	paintOrigin   time.Time
	paintPending  atomic.Bool
	lastPaintNano atomic.Int64
}

type terminalDockPalette struct {
	canvas     ui.Color
	barBG      ui.Color
	stripBG    ui.Color
	line       ui.Color
	segTrack   ui.Color
	segActive  ui.Color
	segInk     ui.Color
	segMuted   ui.Color
	keyBG      ui.Color
	modKeyBG   ui.Color
	activeBG   ui.Color
	activeInk  ui.Color
	ink        ui.Color
	muted      ui.Color
	iconActive ui.Color
}

func terminalPalette(dark bool) terminalDockPalette {
	if dark {
		p := darkColors
		return terminalDockPalette{
			canvas:     ui.Hex("#151515"),
			barBG:      p.panel,
			stripBG:    p.panel,
			line:       p.line,
			segTrack:   p.inset,
			segActive:  p.selected,
			segInk:     p.ink,
			segMuted:   p.secondary,
			keyBG:      p.floating,
			modKeyBG:   p.inset,
			activeBG:   p.ink,
			activeInk:  p.canvas,
			ink:        p.ink,
			muted:      p.secondary,
			iconActive: p.selected,
		}
	}
	p := lightColors
	return terminalDockPalette{
		canvas:     ui.Hex("#f5f5f5"),
		barBG:      p.panel,
		stripBG:    p.panel,
		line:       p.line,
		segTrack:   p.selected,
		segActive:  p.floating,
		segInk:     p.ink,
		segMuted:   p.secondary,
		keyBG:      p.floating,
		modKeyBG:   p.selected,
		activeBG:   p.ink,
		activeInk:  p.canvas,
		ink:        p.ink,
		muted:      p.secondary,
		iconActive: p.selected,
	}
}

func workspacePrimaryFolder(w domain.Workspace) string {
	for _, folder := range w.Folders {
		if dir := strings.TrimSpace(folder); dir != "" {
			return dir
		}
	}
	return ""
}

func (a *mobileApp) openRemoteTerminal(parent *mygo.Window) {
	a.openRemoteTerminalInDir(parent, "")
}

func (a *mobileApp) openRemoteTerminalInDir(parent *mygo.Window, workdir string) {
	if parent == nil || !a.pageCurrent(parent) {
		return
	}
	workdir = strings.TrimSpace(workdir)
	endpoint := a.activeEndpoint()
	root := a.splitRoot()
	if w := root.terminalPage; w != nil && a.pageCurrent(w) {
		for _, tab := range root.terminalTabs {
			if tab.endpoint == endpoint && tab.workdir == workdir {
				root.selectTerminal(tab, false)
				return
			}
		}
		root.selectTerminal(a.addTerminal(endpoint, a.deviceName(), workdir), true)
		return
	}
	s := a.addTerminal(endpoint, a.deviceName(), workdir)
	initialHeader := s.navHeader(mobileTerminalConnecting, "", "")
	s.lastNavHeader = initialHeader
	w := a.page(initialHeader.title, func(c *ui.Context) {
		if tab := root.terminalSession; tab != nil {
			tab.draw(c.Key(fmt.Sprintf("terminal-tab:%d", tab.id)))
		}
	})
	s.window = w
	root.terminalPage = w
	root.terminalSession = s

	w.OnClosed(func() {
		if root.terminalPage != w {
			return
		}
		for _, tab := range root.terminalTabs {
			tab.shutdown()
		}
		root.terminalPage = nil
		root.terminalSession = nil
		root.terminalTabs = nil
	})

	// Start connecting immediately in parallel with the navigation push.
	s.connect()

	a.callUIKit("configureTerminalPage", map[string]any{
		"window":     w.NativeHandle(),
		"background": [2]int{0xf5f5f5, 0x151515},
		"title":      initialHeader.title,
		"subtitle":   initialHeader.subtitle,
		"status":     initialHeader.status,
		"moreIcon":   base64.StdEncoding.EncodeToString(toolbarImage(moreSymbol)),
	}, func(err error) {
		if err != nil || !a.pageCurrent(parent) || !a.pageCurrent(w) {
			w.Close()
			return
		}
		parent.Push(w)
		// Focus the native IME input once the push transition settles.
		delay := 360 * time.Millisecond
		if a.preferences.ReduceMotion {
			delay = 80 * time.Millisecond
		}
		time.AfterFunc(delay, func() {
			mygo.RunOnMain(func() {
				if !a.pageCurrent(w) || root.terminalSession != s || s.findOpen || s.blurRequested {
					return
				}
				if s.input.Mode == mobileclient.TerminalInputSystem && !s.imeFocused {
					s.focusRequested = true
					w.Invalidate()
				}
			})
		})
	})
}

func (a *mobileApp) addTerminal(endpoint mobileclient.Endpoint, device, workdir string) *mobileTerminalSession {
	root := a.splitRoot()
	root.terminalTabSequence++
	routeLabel := "直连"
	if endpoint.TailnetPeerID != "" {
		routeLabel = "Tailnet"
	}

	s := &mobileTerminalSession{
		app:         a,
		id:          root.terminalTabSequence,
		window:      root.terminalPage,
		findIndex:   -1,
		endpoint:    endpoint,
		device:      device,
		workdir:     workdir,
		route:       routeLabel,
		screen:      terminalvt.New(80, 24),
		input:       mobileclient.NewTerminalInputState(),
		phase:       mobileTerminalConnecting,
		cols:        80,
		rows:        24,
		paintOrigin: time.Now(),
	}
	s.screen.OnReply = func(reply []byte) { s.sendBytes(reply) }
	s.screen.OnTitle = func(title string) {
		s.mu.Lock()
		s.title = title
		s.mu.Unlock()
		s.invalidate()
	}

	root.terminalTabs = append(root.terminalTabs, s)
	return s
}

func (a *mobileApp) selectTerminal(tab *mobileTerminalSession, start bool) {
	if a.terminalSession == tab {
		return
	}
	a.terminalSession = tab
	tab.lastNavHeader = terminalNavHeader{}
	tab.focusRequested = tab.input.Mode == mobileclient.TerminalInputSystem && !tab.findOpen
	if start {
		tab.connect()
	}
	tab.invalidate()
}

func (s *mobileTerminalSession) dismiss() {
	root := s.app.splitRoot()
	i := slices.Index(root.terminalTabs, s)
	if i < 0 {
		return
	}
	s.shutdown()
	root.terminalTabs = slices.Delete(root.terminalTabs, i, i+1)
	if len(root.terminalTabs) == 0 {
		s.window.Pop()
		return
	}
	root.selectTerminal(root.terminalTabs[min(i, len(root.terminalTabs)-1)], false)
}

func (s *mobileTerminalSession) navHeader(phase mobileTerminalPhase, transportTag, oscTitle string) terminalNavHeader {
	title := s.device
	if title == "" {
		title = "远程终端"
	}
	if s.workdir != "" {
		base := path.Base(strings.TrimRight(s.workdir, "/"))
		if base != "" && base != "." && base != "/" {
			title = title + " · " + base
		}
	}
	subtitle := s.route
	if s.showTitleDetail {
		if oscTitle != "" {
			title = oscTitle
		} else if s.workdir != "" {
			title = s.workdir
		}
		if transportTag != "" {
			if subtitle != "" {
				subtitle = subtitle + " · " + transportTag
			} else {
				subtitle = transportTag
			}
		}
	}
	status := "connecting"
	switch phase {
	case mobileTerminalConnected:
		status = "connected"
	case mobileTerminalExited:
		status = "exited"
	case mobileTerminalFailed:
		status = "failed"
	}
	return terminalNavHeader{title: title, subtitle: subtitle, status: status}
}

func (s *mobileTerminalSession) syncNavHeader(phase mobileTerminalPhase, transportTag, oscTitle string) {
	if s.window == nil {
		return
	}
	header := s.navHeader(phase, transportTag, oscTitle)
	if header == s.lastNavHeader {
		return
	}
	s.lastNavHeader = header
	s.app.callUIKit("updateTerminalTitle", map[string]any{
		"window":   s.window.NativeHandle(),
		"title":    header.title,
		"subtitle": header.subtitle,
		"status":   header.status,
	}, nil)
}

func (s *mobileTerminalSession) toggleTitleDetail() {
	s.showTitleDetail = !s.showTitleDetail
	phase, transportTag, _, _, oscTitle := s.statusSnapshot()
	s.syncNavHeader(phase, transportTag, oscTitle)
	s.invalidate()
}

func (s *mobileTerminalSession) handleMenuAction(action string) {
	switch action {
	case "find":
		s.openFind()
	case "new":
		s.app.splitRoot().selectTerminal(s.app.addTerminal(s.endpoint, s.device, s.workdir), true)
	case "paste":
		s.pasteFromClipboard(s.screen.Snapshot(0))
	case "copyAll":
		if text := s.screen.PlainText(); text != "" {
			mygo.Clipboard.WriteText(text)
			mygo.Haptics.Light()
			s.pendingToast = "已复制终端输出"
			s.invalidate()
		}
	case "clear":
		s.screen.ClearScrollbackAndScreen()
		s.scrollOffset = 0
		s.sendBytes([]byte{0x0c}) // Ctrl+L redraw prompt
		s.invalidate()
	case "zoomIn":
		s.input.ZoomIn()
		s.invalidate()
	case "zoomOut":
		s.input.ZoomOut()
		s.invalidate()
	case "zoomReset":
		s.input.ResetZoom()
		s.invalidate()
	case "pageUp":
		snap := s.screen.Snapshot(s.scrollOffset)
		s.scrollOffset = min(snap.ScrollbackLen, s.scrollOffset+max(6, snap.Rows/2))
		s.invalidate()
	case "pageDown":
		snap := s.screen.Snapshot(s.scrollOffset)
		s.scrollOffset = max(0, s.scrollOffset-max(6, snap.Rows/2))
		s.invalidate()
	case "reconnect":
		s.connect()
	case "close":
		s.dismiss()
	}
}

func (s *mobileTerminalSession) monotonicNano() int64 {
	return time.Since(s.paintOrigin).Nanoseconds()
}

func (s *mobileTerminalSession) invalidate() {
	w := s.window
	if w == nil {
		return
	}
	s.lastPaintNano.Store(s.monotonicNano())
	mygo.RunOnMain(func() {
		if s.app.pageCurrent(w) && s.app.splitRoot().terminalSession == s {
			w.Invalidate()
		}
	})
}

const mobileTerminalPaintInterval = 16 * time.Millisecond

func (s *mobileTerminalSession) schedulePaint() {
	if !s.paintPending.CompareAndSwap(false, true) {
		return
	}
	elapsed := time.Duration(s.monotonicNano() - s.lastPaintNano.Load())
	if elapsed < 0 || elapsed >= mobileTerminalPaintInterval {
		s.paintPending.Store(false)
		s.invalidate()
		return
	}
	wait := mobileTerminalPaintInterval - elapsed
	time.AfterFunc(wait, func() {
		s.paintPending.Store(false)
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		s.invalidate()
	})
}

func (s *mobileTerminalSession) shutdown() {
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	stream := s.stream
	s.cancel = nil
	s.stream = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stream != nil {
		_ = stream.Close()
	}
}

func (s *mobileTerminalSession) connect() {
	if s.app.preview {
		s.mu.Lock()
		s.phase = mobileTerminalConnected
		s.transportTag = "预览"
		s.mu.Unlock()
		s.screen.ClearScrollbackAndScreen()
		_, _ = fmt.Fprintf(s.screen, "shioji preview — tab %d\r\nready: workspace files\r\nready: terminal search\r\n", s.id)
		s.invalidate()
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	prevCancel := s.cancel
	prevStream := s.stream
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.stream = nil
	s.phase = mobileTerminalConnecting
	s.errMessage = ""
	s.transportTag = ""
	cols, rows := s.cols, s.rows
	s.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevStream != nil {
		_ = prevStream.Close()
	}
	s.invalidate()

	signer, err := s.app.identity()
	if err != nil {
		s.fail(friendlyMobileError(err.Error()))
		return
	}
	routeDial := s.app.routeDial()
	endpoint := s.endpoint
	directOnly := s.app.connectionPhase() == app.ConnectionWorkerUnavailable

	go func() {
		req := protocol.TerminalOpenRequest{
			Workdir: s.workdir,
			Cols:    cols,
			Rows:    rows,
			Term:    "xterm-256color",
		}
		var (
			stream mobileclient.TerminalStream
			tag    string
			err    error
		)
		if directOnly {
			stream, tag, err = endpoint.OpenDirectTerminal(ctx, signer, routeDial, req)
		} else {
			stream, tag, err = endpoint.OpenTerminal(ctx, signer, routeDial, req)
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.fail(friendlyMobileError(err.Error()))
			return
		}

		s.mu.Lock()
		if s.closed || ctx.Err() != nil {
			s.mu.Unlock()
			_ = stream.Close()
			return
		}
		s.stream = stream
		s.phase = mobileTerminalConnected
		s.transportTag = tag
		curCols, curRows := s.cols, s.rows
		s.mu.Unlock()

		if curCols != cols || curRows != rows {
			_ = stream.Resize(curCols, curRows)
		}
		s.invalidate()

		buf := make([]byte, 32*1024)
		for {
			n, readErr := stream.Read(buf)
			if n > 0 {
				_, _ = s.screen.Write(buf[:n])
				s.schedulePaint()
			}
			if readErr != nil {
				if ctx.Err() != nil {
					return
				}
				code, hasCode := stream.ExitCode()
				s.mu.Lock()
				if s.stream == stream {
					s.stream = nil
					if hasCode || readErr == io.EOF {
						s.phase = mobileTerminalExited
						s.exitCode = code
					} else {
						s.phase = mobileTerminalFailed
						s.errMessage = friendlyMobileError(readErr.Error())
					}
				}
				s.mu.Unlock()
				_ = stream.Close()
				s.invalidate()
				return
			}
		}
	}()
}

func (s *mobileTerminalSession) fail(msg string) {
	s.mu.Lock()
	s.phase = mobileTerminalFailed
	s.errMessage = msg
	s.mu.Unlock()
	s.invalidate()
}

func (s *mobileTerminalSession) sendBytes(data []byte) {
	if len(data) == 0 {
		return
	}
	s.mu.Lock()
	stream := s.stream
	s.mu.Unlock()
	if stream == nil {
		return
	}
	s.scrollOffset = 0
	payload := append([]byte(nil), data...)
	go func() {
		_, _ = stream.Write(payload)
	}()
}

func (s *mobileTerminalSession) syncGridSize(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	s.mu.Lock()
	if s.cols == cols && s.rows == rows {
		s.mu.Unlock()
		return
	}
	s.cols, s.rows = cols, rows
	stream := s.stream
	s.mu.Unlock()

	s.screen.Resize(cols, rows)
	if stream != nil {
		go func() { _ = stream.Resize(cols, rows) }()
	}
	s.invalidate()
}

func (s *mobileTerminalSession) statusSnapshot() (mobileTerminalPhase, string, string, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase, s.transportTag, s.errMessage, s.exitCode, s.title
}

func (s *mobileTerminalSession) requestKeyboard(keyboardOpen bool) {
	if s.input.Mode != mobileclient.TerminalInputSystem {
		s.input.Mode = mobileclient.TerminalInputSystem
	}
	s.blurRequested = false
	if s.imeFocused && !keyboardOpen {
		// Force Active true -> false -> true so UIKit resets keyboardDismissed
		// and reopens the system keyboard reliably.
		s.refocusPending = true
	} else {
		s.focusRequested = true
	}
	s.invalidate()
}

func (s *mobileTerminalSession) scrollByPixels(dy float32, snap terminalvt.Snapshot) {
	stepH := s.renderer.cellH
	if stepH <= 0 {
		stepH = 18
	}
	s.touchDragAccum += dy
	lines := int(s.touchDragAccum / stepH)
	if lines == 0 {
		return
	}
	s.touchDragAccum -= float32(lines) * stepH
	if snap.AltScreen {
		// In alternate screen apps (less, vim, tmux), map vertical drags to arrow keys.
		key := terminalvt.KeyDown
		count := lines
		if lines > 0 {
			key = terminalvt.KeyUp
		} else {
			count = -lines
		}
		for range min(count, 6) {
			s.sendBytes(terminalvt.EncodeSpecialKey(key, false, false, false, snap.AppCursor))
		}
		return
	}
	if snap.ScrollbackLen <= 0 {
		s.scrollOffset = 0
		return
	}
	next := s.scrollOffset + lines
	if next < 0 {
		next = 0
	}
	if next > snap.ScrollbackLen {
		next = snap.ScrollbackLen
	}
	if next != s.scrollOffset {
		s.scrollOffset = next
		s.invalidate()
	}
}

func (s *mobileTerminalSession) pasteFromClipboard(snap terminalvt.Snapshot) {
	if text := mygo.Clipboard.ReadText(); text != "" {
		s.sendBytes(s.input.EncodePaste(text, snap.BracketedPaste))
	}
}

func (s *mobileTerminalSession) draw(c *ui.Context) {
	p := palette(c)
	dark := c.Theme().Dark
	tp := terminalPalette(dark)

	// Unify c.Root() with the terminal canvas so there is zero color seam
	// behind the status bar or home indicator.
	c.Root().Background(tp.canvas)

	// MyGo's engine.padInsets already pads c.Root() by (topSafe, rightSafe,
	// max(bottomSafe, keyboardHeight), leftSafe). Only use bottomSafe to
	// distinguish keyboard-open vs home-indicator-only for the bottom dock.
	_, _, bottomSafe, _ := c.SafeArea()
	keyboardOpen := mobileclient.ComposerKeyboardVisible(bottomSafe * c.Zoom())
	if rootApp := s.app.splitRoot(); s.window != nil && !keyboardOpen && rootApp.composerKeyboardDismissed == s.window.NativeHandle() {
		rootApp.composerKeyboardDismissed = 0
	}

	if s.pendingToast != "" {
		c.AddToast(ui.Toast{ID: "copy-terminal", Title: s.pendingToast, Timeout: 1600 * time.Millisecond})
		s.pendingToast = ""
	}

	phase, transportTag, errMsg, exitCode, oscTitle := s.statusSnapshot()
	s.syncNavHeader(phase, transportTag, oscTitle)
	snap := s.screen.Snapshot(s.scrollOffset)
	if s.scrollOffset > snap.ScrollbackLen {
		s.scrollOffset = snap.ScrollbackLen
	}

	fontSize := s.input.FontSize
	if fontSize <= 0 {
		fontSize = mobileclient.DefaultMobileTerminalFontSize
	}

	const canvasTop float32 = 6
	activeCursor := s.input.Mode == mobileclient.TerminalInputKeys || (s.imeFocused && keyboardOpen)

	root := ui.Box(c.Key("mobile-terminal-root")).Fill().Background(tp.canvas)
	root.Children(func() {
		// Main vertical layout: edge-to-edge VT canvas + bottom dock.
		ui.Column(c.Key("mobile-terminal-layout")).Fill().Children(func() {
			s.drawTabs(c, tp)
			highlight := -1
			if s.findOpen {
				s.drawFind(c, tp, snap.Version)
				snap = s.screen.Snapshot(s.scrollOffset)
				if s.findIndex >= 0 && s.findIndex < len(s.findMatches) {
					highlight = s.findMatches[s.findIndex].Row - snap.ScrollbackLen + s.scrollOffset
				}
			}
			// Direct Painter cell-grid terminal viewport with touch scrollback & tap-to-focus.
			viewport := ui.Box(c.Key("mobile-terminal-viewport")).FillWidth().Grow(1).Basis(0).MinHeight(0).
				Clip().KeepFocus()
			viewport.Draw(func(painter *ui.Painter, r ui.Rect) {
				cols, rows := s.renderer.paint(
					painter, r, snap, s.app.terminalFont(), fontSize, canvasTop,
					dark, tp.canvas, activeCursor, s.scrollOffset, highlight,
				)
				if cols > 0 && rows > 0 {
					s.syncGridSize(cols, rows)
				}
			})
			viewport.HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown:
					if ev.Button != 0 {
						return false
					}
					s.touchActive = true
					s.touchDidDrag = false
					s.touchDownY = ev.Y
					s.touchLastY = ev.Y
					s.touchDragAccum = 0
					return true
				case ui.InputPointerMove:
					if !s.touchActive {
						return false
					}
					dy := ev.Y - s.touchLastY
					s.touchLastY = ev.Y
					if !s.touchDidDrag {
						delta := ev.Y - s.touchDownY
						if delta < 0 {
							delta = -delta
						}
						if delta > 6 {
							s.touchDidDrag = true
						}
					}
					if s.touchDidDrag {
						s.scrollByPixels(dy, snap)
					}
					return true
				case ui.InputPointerUp:
					if !s.touchActive {
						return false
					}
					wasDrag := s.touchDidDrag
					s.touchActive = false
					s.touchDidDrag = false
					s.touchDragAccum = 0
					if !ev.Canceled && !wasDrag && s.input.Mode == mobileclient.TerminalInputSystem && !keyboardOpen {
						s.requestKeyboard(keyboardOpen)
					}
					return true
				case ui.InputScroll:
					s.scrollByPixels(-ev.DY, snap)
					return true
				}
				return false
			})

			// Floating scroll-to-bottom pill when reading scrollback history.
			if s.scrollOffset > 0 {
				ui.Row(c.Key("scroll-bottom-row")).FillWidth().Shrink(0).Justify(ui.Center).Padding(0, 12, 6).
					Transition(mobileLiftFade(c, 160*time.Millisecond, 6)).Children(func() {
					pill := floatingSurface(c, mobileButton(c.Key("jump-bottom"), "回到底部", func() {
						s.scrollOffset = 0
					}).KeepFocus().MinWidth(0).MinHeight(0).Padding(6, 12).AlignItems(ui.Center).Justify(ui.Center), 16)
					pill.Children(func() {
						oneLine(c, fmt.Sprintf("↑ 已上翻 %d 行 · 回到底部", s.scrollOffset), 11.5, p.ink)
					})
				})
			}

			// Connection / exit status banner when not connected.
			if phase != mobileTerminalConnected {
				s.drawStatusBanner(c, phase, errMsg, exitCode)
			}

			// Bottom input surface: System IME + shortcut dock OR 6-row Keys keyboard.
			if !s.findOpen {
				if s.input.Mode == mobileclient.TerminalInputKeys {
					s.drawKeysDock(c, tp, snap, bottomSafe, keyboardOpen)
				} else {
					s.drawSystemIMEDock(c, tp, snap, bottomSafe, keyboardOpen)
				}
			}
		})
	})
}

func (s *mobileTerminalSession) drawTabs(c *ui.Context, tp terminalDockPalette) {
	root := s.app.splitRoot()
	ui.Row(c.Key("terminal-tabs")).FillWidth().Shrink(0).Background(tp.barBG).Padding(2, 8).
		BorderWidth(0, 0, 1, 0).BorderColor(tp.line).AlignItems(ui.Center).Children(func() {
		ui.ScrollHorizontal(c.Key("terminal-tabs-scroll")).Grow(1).MinWidth(0).Scrollbars(false).Children(func() {
			ui.Row(c.Key("terminal-tabs-items")).Gap(3).Children(func() {
				for _, tab := range root.terminalTabs {
					title := tab.navHeader(mobileTerminalConnected, "", "").title
					if len(root.terminalTabs) > 1 {
						title = fmt.Sprintf("%s · %d", title, tab.id)
					}
					selected := tab == s
					button := mobileButton(c.Key(fmt.Sprintf("tab-%d", tab.id)), title, func() {
						root.selectTerminal(tab, false)
					}).KeepFocus().MinWidth(0).MinHeight(36).PaddingX(9).Radius(6).
						Role(ui.RoleTab).AccessSelected(selected)
					if selected {
						button.Background(tp.segActive)
					}
					button.Children(func() { oneLine(c, title, 12, tp.ink).MaxWidth(154).Ellipsis("…").PassThrough() })
				}
			})
		})
		s.dockIconButton(c.Key("terminal-new-tab"), "新建终端标签页", plusSymbol, false, func() { s.handleMenuAction("new") }, tp)
		s.dockIconButton(c.Key("terminal-find-open"), "查找终端输出", searchSymbol, s.findOpen, s.openFind, tp)
	})
}

func (s *mobileTerminalSession) openFind() {
	s.findOpen, s.findFocus = true, true
	s.focusRequested, s.refocusPending = false, false
	s.invalidate()
}

func (s *mobileTerminalSession) closeFind() {
	s.findOpen, s.findFocus = false, false
	s.focusRequested = s.input.Mode == mobileclient.TerminalInputSystem
	s.invalidate()
}

func (s *mobileTerminalSession) drawFind(c *ui.Context, tp terminalDockPalette, version uint64) {
	ui.Column(c.Key("terminal-find")).FillWidth().Shrink(0).Background(tp.barBG).
		BorderWidth(0, 0, 1, 0).BorderColor(tp.line).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(3, 8).Gap(2).Children(func() {
			field := ui.TextInputBase(c.Key("terminal-find-input"), &s.findQuery).Grow(1).MinWidth(0).
				MinHeight(36).PaddingX(8).FontSize(13).Label("查找终端输出").Placeholder("查找终端输出").
				TextColor(tp.ink).PlaceholderColor(tp.muted).Autocorrect(false).Capitalize(ui.CapitalizeNone).
				OnTextKey(func(k ui.TextKey) bool {
					if !k.Composing() && k.Key == ui.KeyEscape {
						s.closeFind()
						return true
					}
					return false
				})
			if s.findFocus {
				field.Focus(ui.FocusOptions{PreventScroll: true})
				s.findFocus = false
			}
			matches := s.screen.FindText(s.findQuery)
			step := func(delta int) {
				if count := len(matches); count > 0 {
					s.findIndex = (max(0, s.findIndex) + delta + count) % count
					s.scrollOffset = matches[s.findIndex].ScrollOffset
				}
			}
			if s.findMatchedQuery != s.findQuery && !field.Composing() {
				s.findMatchedQuery = s.findQuery
				s.findIndex = len(matches) - 1
				step(0)
			}
			if field.Submitted() && !field.Composing() {
				step(1)
			}
			if len(matches) > 0 {
				s.findIndex = min(max(s.findIndex, 0), len(matches)-1)
				oneLine(c, fmt.Sprintf("%d/%d", s.findIndex+1, len(matches)), 11.5, tp.muted).Shrink(0)
				s.dockIconButton(c.Key("previous"), "上一个匹配", upSymbol, false, func() { step(-1) }, tp)
				s.dockIconButton(c.Key("next"), "下一个匹配", downSymbol, false, func() { step(1) }, tp)
			}
			s.dockIconButton(c.Key("close"), "关闭终端查找", closeSymbol, false, s.closeFind, tp)
			if s.findMatchedQuery != "" {
				if len(matches) == 0 {
					oneLine(c, "未找到匹配", 11.5, tp.muted).Shrink(0)
				}
			}
		})
	})
}

func (s *mobileTerminalSession) drawStatusBanner(c *ui.Context, phase mobileTerminalPhase, errMsg string, exitCode int) {
	p := palette(c)
	ui.Row(c.Key("terminal-status-banner")).FillWidth().Shrink(0).Padding(4, 12, 6).
		Transition(mobileLiftFade(c, 180*time.Millisecond, 6)).Children(func() {
		banner := floatingSurface(c, ui.Row(c.Key("banner-card")).FillWidth().Padding(8, 12).
			AlignItems(ui.Center).Gap(10), 12)
		banner.Children(func() {
			switch phase {
			case mobileTerminalConnecting:
				oneLine(c, "正在建立远程 PTY 连接…", 12, p.secondary).Grow(1)
			case mobileTerminalExited:
				oneLine(c, fmt.Sprintf("终端会话已退出（退出码 %d）", exitCode), 12, p.ink).Grow(1)
				action(c.Key("reconnect"), "重新连接", func() { s.connect() }).KeepFocus()
			case mobileTerminalFailed:
				msg := errMsg
				if msg == "" {
					msg = "无法连接远程终端"
				}
				label(c, msg, 12, p.danger).Grow(1)
				action(c.Key("retry"), "重试", func() { s.connect() }).KeepFocus()
			}
		})
	})
}

func (s *mobileTerminalSession) drawDockControlRow(
	c *ui.Context,
	tp terminalDockPalette,
	snap terminalvt.Snapshot,
	keyboardOpen bool,
	extraBottom float32,
	marginBottom float32,
) {
	p := palette(c)
	dark := c.Theme().Dark
	inKeys := s.input.Mode == mobileclient.TerminalInputKeys
	row := ui.Row(c.Key("terminal-control-row")).FillWidth().Shrink(0).Background(tp.barBG).
		BorderWidth(1, 0, 0, 0).BorderColor(tp.line).
		Padding(0, 8, extraBottom, 8).
		Margin(0, 0, marginBottom, 0).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6)
	row.Children(func() {
		// Left utility buttons: Paste + Shortcut strip toggle (in text mode).
		ui.Row(c.Key("ctrl-left")).Width(76).AlignItems(ui.Center).Gap(4).Children(func() {
			s.dockIconButton(c.Key("dock-paste"), "粘贴", copySymbol, false, func() {
				s.pasteFromClipboard(snap)
			}, tp)
			if !inKeys {
				s.dockIconButton(c.Key("dock-strip-toggle"), "切换快捷按键栏", terminalSymbol, !s.input.ShortcutsCollapsed, func() {
					s.input.ToggleShortcuts()
				}, tp)
			}
		})

		// Center segmented mode switch: 文字 (System IME) | 按键 (6-row Keys).
		// Matches mobileSegments: 44pt touch target, 28pt capsule track, sliding 24pt pill.
		ui.Column(c.Key("mode-seg")).Width(132).Height(44).Shrink(0).Children(func() {
			ui.Box(c.Key("mode-seg-track")).Absolute().Left(0).Right(0).Top(8).Bottom(8).
				Radius(14).Background(tp.segTrack).ZIndex(-2).PassThrough()
			ui.Row(c.Key("mode-seg-row")).Margin(0, 2).Height(44).AlignItems(ui.Center).Children(func() {
				indicator := ui.Box(c.Key("mode-seg-indicator")).Absolute().Top(10).Bottom(10).WidthPercent(50).
					Radius(12).Background(tp.segActive).Shadow(0, 1, 2, 0, p.floatingContactShadow).ZIndex(-1).PassThrough()
				if dark {
					indicator.Border(1, p.floatingEdge)
				}
				targetPct := float32(0)
				if inKeys {
					targetPct = 50
				}
				if c.Preferences().ReduceMotion {
					indicator.Jump("terminal-mode-seg", targetPct)
					indicator.LeftPercent(targetPct)
				} else {
					indicator.LeftPercent(indicator.AnimateTo("terminal-mode-seg", targetPct, ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}}))
				}

				s.modeSegmentButton(c.Key("seg-text"), "文字", !inKeys, tp, func() {
					if inKeys {
						mygo.Haptics.Selection()
						s.input.Mode = mobileclient.TerminalInputSystem
						s.requestKeyboard(keyboardOpen)
					} else if !keyboardOpen {
						s.requestKeyboard(keyboardOpen)
					}
				})
				s.modeSegmentButton(c.Key("seg-keys"), "按键", inKeys, tp, func() {
					if !inKeys {
						mygo.Haptics.Selection()
						s.input.Mode = mobileclient.TerminalInputKeys
						s.blurRequested = true
						s.refocusPending = false
						s.focusRequested = false
					}
				})
			})
		})

		// Right keyboard control: Dismiss keyboard / Keys OR Reopen keyboard.
		ui.Row(c.Key("ctrl-right")).Width(76).Justify(ui.End).AlignItems(ui.Center).Gap(4).Children(func() {
			if inKeys {
				s.dockIconButton(c.Key("dock-hide-keys"), "收起按键键盘", downSymbol, false, func() {
					s.input.Mode = mobileclient.TerminalInputSystem
					s.blurRequested = true
					s.focusRequested = false
					s.refocusPending = false
				}, tp)
			} else if keyboardOpen {
				s.dockIconButton(c.Key("dock-hide-kb"), "收起键盘", downSymbol, false, func() {
					s.blurRequested = true
					s.focusRequested = false
					s.refocusPending = false
				}, tp)
			} else {
				s.dockIconButton(c.Key("dock-show-kb"), "打开键盘", keyboardSymbol, false, func() {
					s.requestKeyboard(keyboardOpen)
				}, tp)
			}
		})
	})
}

func (s *mobileTerminalSession) modeSegmentButton(c *ui.Context, title string, active bool, tp terminalDockPalette, onClick func()) {
	ink, weight := tp.segMuted, 400
	if active {
		ink, weight = tp.segInk, 620
	}
	btn := ui.ButtonBase(c).KeepFocus().Grow(1).Basis(0).MinWidth(0).MinHeight(0).Height(44).
		Role(ui.RoleTab).Label(title).AccessSelected(active).AlignItems(ui.Center).Justify(ui.Center).OnClick(onClick)
	applyButtonPress(btn)
	tabInk := btn.AnimateColor("seg-ink", ink, mobileNonMotion(140*time.Millisecond))
	btn.Children(func() {
		oneLine(c, title, 12, tabInk).FontWeight(weight).PassThrough()
	})
}

func (s *mobileTerminalSession) dockIconButton(c *ui.Context, title string, symbol *ui.SVG, active bool, onClick func(), tp terminalDockPalette) {
	bg := tp.iconActive.Alpha(0)
	if active {
		bg = tp.iconActive
	}
	btn := mobileButton(c, title, onClick).KeepFocus().MinWidth(0).MinHeight(0).Size(36, 44).
		AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
	btn.Children(func() {
		surface := ui.Box(c.Key("surface")).Size(28, 28).Radius(14).
			AlignItems(ui.Center).Justify(ui.Center).PassThrough()
		surface.Background(surface.AnimateColor("dock-icon-bg", bg, mobileNonMotion(130*time.Millisecond)))
		surface.Children(func() {
			ui.Icon(c, symbol).Size(15, 15).TextColor(tp.ink).PassThrough()
		})
	})
}

func (s *mobileTerminalSession) drawSystemIMEDock(c *ui.Context, tp terminalDockPalette, snap terminalvt.Snapshot, bottomSafe float32, keyboardOpen bool) {
	p := palette(c)

	// Native system IME capture: disables autocapitalization and autocorrection
	// for terminal commands while preserving full Chinese/CJK IME composition.
	imeRow := ui.Row(c.Key("ime-capture-row")).FillWidth().Shrink(0).Padding(0, 12, 0).AlignItems(ui.Center)
	var composing bool
	imeRow.Children(func() {
		var field ui.Element
		field = ui.TextInputBase(c.Key("terminal-ime-input"), &s.imeBuffer).
			Label("终端键盘输入").
			Capitalize(ui.CapitalizeNone).
			Autocorrect(false).
			Grow(1).MinWidth(0).FontSize(13).TextColor(p.ink).
			OnPaste(func(text string) bool {
				if text == "" {
					return false
				}
				s.sendBytes(s.input.EncodePaste(text, snap.BracketedPaste))
				return true
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if k.Key == ui.KeyF && k.Mods == ui.Cmd {
					s.openFind()
					return true
				}
				if b := s.encodeTextKey(k, snap.AppCursor); len(b) > 0 {
					s.sendBytes(b)
					if k.Text() != "" {
						k.SetText("")
					}
					return true
				}
				return false
			}).
			OnChange(func() {
				if s.imeBuffer != "" && !field.Composing() {
					committed := s.imeBuffer
					s.imeBuffer = ""
					s.sendBytes(s.input.EncodeText(committed))
				}
			})

		s.imeFocused = field.Focused()
		composing = field.Composing()
		if s.imeBuffer != "" && !composing {
			committed := s.imeBuffer
			s.imeBuffer = ""
			s.sendBytes(s.input.EncodeText(committed))
		}
		if composing {
			field.Height(30).Padding(4, 10).Radius(8).Background(p.floating).Border(1, p.floatingEdge)
		} else {
			// Keep the native input mounted for iOS UITextInput without consuming visible space.
			field.Height(1).Opacity(0.01)
		}
		if s.refocusPending {
			c.Root().Focus(ui.FocusOptions{PreventScroll: true})
			s.refocusPending = false
			s.focusRequested = true
			c.After(16 * time.Millisecond)
		} else if s.focusRequested {
			field.Focus(ui.FocusOptions{PreventScroll: true})
			s.focusRequested = false
		}
		if s.blurRequested {
			c.Root().Focus(ui.FocusOptions{PreventScroll: true})
			s.blurRequested = false
		}
	})
	if composing {
		imeRow.Padding(0, 12, 6)
	}

	// Optional horizontally scrollable terminal shortcut strip above the control row.
	mobileDisclosureBody(c.Key("terminal-shortcut-strip-disclosure"), !s.input.ShortcutsCollapsed, func(c *ui.Context) {
		strip := ui.Row(c.Key("shortcut-strip-bar")).FillWidth().Shrink(0).Background(tp.stripBG).
			BorderWidth(1, 0, 0, 0).BorderColor(tp.line).Padding(6, 10, 6, 10).AlignItems(ui.Center).Gap(6)
		strip.Children(func() {
			ui.ScrollHorizontal(c.Key("shortcut-strip")).Grow(1).Basis(0).MinWidth(0).Scrollbars(false).Children(func() {
				ui.Row(c.Key("shortcut-keys")).AlignItems(ui.Center).Gap(6).Children(func() {
					s.shortcutPill(c.Key("k-esc"), "Esc", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEsc, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-tab"), "Tab", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyTab, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-ctrl"), "Ctrl", s.input.CtrlLatched, tp, func() {
						s.input.ToggleCtrl()
					})
					s.shortcutPill(c.Key("k-alt"), "Alt", s.input.AltLatched, tp, func() {
						s.input.ToggleAlt()
					})
					s.shortcutPill(c.Key("k-up"), "↑", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyUp, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-down"), "↓", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDown, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-left"), "←", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyLeft, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-right"), "→", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyRight, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-ctrlc"), "^C", false, tp, func() {
						s.sendBytes([]byte{0x03})
					})
					s.shortcutPill(c.Key("k-ctrld"), "^D", false, tp, func() {
						s.sendBytes([]byte{0x04})
					})
					s.shortcutPill(c.Key("k-pipe"), "|", false, tp, func() {
						s.sendBytes(s.input.EncodeText("|"))
					})
					s.shortcutPill(c.Key("k-slash"), "/", false, tp, func() {
						s.sendBytes(s.input.EncodeText("/"))
					})
					s.shortcutPill(c.Key("k-dash"), "-", false, tp, func() {
						s.sendBytes(s.input.EncodeText("-"))
					})
					s.shortcutPill(c.Key("k-tilde"), "~", false, tp, func() {
						s.sendBytes(s.input.EncodeText("~"))
					})
					s.shortcutPill(c.Key("k-home"), "Home", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyHome, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-end"), "End", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnd, snap.AppCursor))
					})
				})
			})
		})
	})

	// When keyboard is open, c.Root() already pads above the keyboard, so add
	// zero extra bottom padding/margin. When closed, extend the control row
	// seamlessly under the home indicator using MyGo's full-bleed bar idiom.
	var extraBottom, marginBottom float32
	if !keyboardOpen && bottomSafe > 0 {
		extraBottom = bottomSafe
		marginBottom = -bottomSafe
	}
	s.drawDockControlRow(c, tp, snap, keyboardOpen, extraBottom, marginBottom)
}

func (s *mobileTerminalSession) shortcutPill(c *ui.Context, title string, active bool, tp terminalDockPalette, onClick func()) {
	p := palette(c)
	bg := tp.keyBG
	ink := tp.ink
	if active {
		bg = tp.activeBG
		ink = tp.activeInk
	}
	btn := mobileButton(c, title, onClick).KeepFocus().MinWidth(32).MinHeight(0).Height(28).
		Padding(0, 10).Radius(14).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
	colorAnim := mobileNonMotion(130 * time.Millisecond)
	btn.Background(btn.AnimateColor("pill-bg", bg, colorAnim))
	pillInk := btn.AnimateColor("pill-ink", ink, colorAnim)
	if !active {
		btn.Border(1, p.floatingEdge).Shadow(0, 1, 2, 0, p.floatingContactShadow)
	}
	btn.Children(func() {
		oneLine(c, title, 11.5, pillInk).FontWeight(550).PassThrough()
	})
}

func (s *mobileTerminalSession) drawKeysDock(c *ui.Context, tp terminalDockPalette, snap terminalvt.Snapshot, bottomSafe float32, keyboardOpen bool) {
	if s.blurRequested {
		c.Root().Focus(ui.FocusOptions{PreventScroll: true})
		s.blurRequested = false
	}
	s.imeFocused = false

	// Control row sits cleanly on top of the 6-row Keys keyboard.
	s.drawDockControlRow(c, tp, snap, keyboardOpen, 0, 0)

	var extraBottom, marginBottom float32
	if !keyboardOpen && bottomSafe > 0 {
		extraBottom = bottomSafe
		marginBottom = -bottomSafe
	}

	kb := ui.Column(c.Key("keys-keyboard")).FillWidth().Shrink(0).Background(tp.barBG).
		Padding(6, 5, extraBottom+6, 5).Margin(0, 0, marginBottom, 0).Gap(5)
	kb.Children(func() {
		// Row 1: Navigation & editing keys.
		ui.Row(c.Key("kb-row-1")).FillWidth().Gap(4).Children(func() {
			s.keyCap(c.Key("esc"), "Esc", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEsc, snap.AppCursor)) })
			s.keyCap(c.Key("tab"), "Tab", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyTab, snap.AppCursor)) })
			s.keyCap(c.Key("home"), "Home", 1.1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyHome, snap.AppCursor)) })
			s.keyCap(c.Key("end"), "End", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnd, snap.AppCursor)) })
			s.keyCap(c.Key("pgup"), "PgUp", 1.1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyPageUp, snap.AppCursor)) })
			s.keyCap(c.Key("pgdn"), "PgDn", 1.1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyPageDown, snap.AppCursor)) })
			s.keyCap(c.Key("del"), "Del", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDelete, snap.AppCursor)) })
		})

		// Row 2: Numbers & punctuation + Backspace.
		s.drawRuneRow(c.Key("kb-row-2"), tp, [][2]string{
			{"`", "~"}, {"1", "!"}, {"2", "@"}, {"3", "#"}, {"4", "$"}, {"5", "%"},
			{"6", "^"}, {"7", "&"}, {"8", "*"}, {"9", "("}, {"0", ")"}, {"-", "_"}, {"=", "+"},
		}, func() {
			s.keyCap(c.Key("bs"), "⌫", 1.4, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyBackspace, snap.AppCursor)) })
		})

		// Row 3: QWERTY + brackets.
		s.drawRuneRow(c.Key("kb-row-3"), tp, [][2]string{
			{"q", "Q"}, {"w", "W"}, {"e", "E"}, {"r", "R"}, {"t", "T"}, {"y", "Y"},
			{"u", "U"}, {"i", "I"}, {"o", "O"}, {"p", "P"}, {"[", "{"}, {"]", "}"}, {"\\", "|"},
		}, nil)

		// Row 4: ASDF + Enter.
		s.drawRuneRow(c.Key("kb-row-4"), tp, [][2]string{
			{"a", "A"}, {"s", "S"}, {"d", "D"}, {"f", "F"}, {"g", "G"}, {"h", "H"},
			{"j", "J"}, {"k", "K"}, {"l", "L"}, {";", ":"}, {"'", "\""},
		}, func() {
			s.keyCap(c.Key("ret"), "⏎", 1.7, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnter, snap.AppCursor)) })
		})

		// Row 5: Shift + ZXCV + Up arrow.
		ui.Row(c.Key("kb-row-5")).FillWidth().Gap(3.5).Children(func() {
			s.keyCap(c.Key("shift"), "⇧", 1.3, true, s.input.ShiftLatched, tp, func() { s.input.ToggleShift() })
			for _, pair := range [][2]string{
				{"z", "Z"}, {"x", "X"}, {"c", "C"}, {"v", "V"}, {"b", "B"},
				{"n", "N"}, {"m", "M"}, {",", "<"}, {".", ">"}, {"/", "?"},
			} {
				lower, shifted := pair[0], pair[1]
				shown := lower
				if s.input.ShiftLatched {
					shown = shifted
				}
				s.keyCap(c.Key(lower), shown, 1, false, false, tp, func() {
					s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
				})
			}
			s.keyCap(c.Key("up"), "↑", 1.2, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyUp, snap.AppCursor)) })
		})

		// Row 6: Modifiers + ^C + Space + Arrows.
		ui.Row(c.Key("kb-row-6")).FillWidth().Gap(4).Children(func() {
			s.keyCap(c.Key("ctrl"), "Ctrl", 1.25, true, s.input.CtrlLatched, tp, func() { s.input.ToggleCtrl() })
			s.keyCap(c.Key("alt"), "Alt", 1.15, true, s.input.AltLatched, tp, func() { s.input.ToggleAlt() })
			s.keyCap(c.Key("ctrl-c"), "^C", 1.1, true, false, tp, func() { s.sendBytes([]byte{0x03}) })
			s.keyCap(c.Key("space"), "Space", 3.4, false, false, tp, func() { s.sendBytes(s.input.EncodeText(" ")) })
			s.keyCap(c.Key("left"), "←", 1.15, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyLeft, snap.AppCursor)) })
			s.keyCap(c.Key("down"), "↓", 1.15, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDown, snap.AppCursor)) })
			s.keyCap(c.Key("right"), "→", 1.15, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyRight, snap.AppCursor)) })
		})
	})
}

func (s *mobileTerminalSession) drawRuneRow(c *ui.Context, tp terminalDockPalette, pairs [][2]string, trailing func()) {
	ui.Row(c).FillWidth().Gap(3.5).Children(func() {
		for _, pair := range pairs {
			lower, shifted := pair[0], pair[1]
			shown := lower
			if s.input.ShiftLatched {
				shown = shifted
			}
			s.keyCap(c.Key(lower), shown, 1, false, false, tp, func() {
				s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
			})
		}
		if trailing != nil {
			trailing()
		}
	})
}

func (s *mobileTerminalSession) keyCap(c *ui.Context, title string, weight float32, modifier, active bool, tp terminalDockPalette, onClick func()) {
	p := palette(c)
	bg := tp.keyBG
	if modifier {
		bg = tp.modKeyBG
	}
	ink := tp.ink
	if active {
		bg = tp.activeBG
		ink = tp.activeInk
	}
	btn := mobileButton(c, title, onClick).KeepFocus().Grow(weight).Basis(0).MinWidth(0).MinHeight(0).Height(36).
		Radius(8).Background(bg).AlignItems(ui.Center).Justify(ui.Center)
	if !active && !modifier {
		btn.Border(1, p.floatingEdge).Shadow(0, 1, 2, 0, p.floatingContactShadow)
	}
	btn.Children(func() {
		t := oneLine(c, title, 12, ink).PassThrough()
		if active {
			t.FontWeight(620)
		}
	})
}

func (s *mobileTerminalSession) encodeTextKey(k ui.TextKey, appCursor bool) []byte {
	ctrl := k.Mods&ui.Ctrl != 0 || s.input.CtrlLatched
	alt := k.Mods&ui.Alt != 0 || s.input.AltLatched
	shift := k.Mods&ui.Shift != 0 || s.input.ShiftLatched

	sendSpecial := func(sk terminalvt.SpecialKey) []byte {
		s.input.ClearModifiers()
		return terminalvt.EncodeSpecialKey(sk, ctrl, alt, shift, appCursor)
	}
	switch k.Key {
	case ui.KeyEnter:
		return sendSpecial(terminalvt.KeyEnter)
	case ui.KeyBackspace:
		return sendSpecial(terminalvt.KeyBackspace)
	case ui.KeyDelete:
		return sendSpecial(terminalvt.KeyDelete)
	case ui.KeyTab:
		return sendSpecial(terminalvt.KeyTab)
	case ui.KeyEscape:
		return sendSpecial(terminalvt.KeyEsc)
	case ui.KeyUp:
		return sendSpecial(terminalvt.KeyUp)
	case ui.KeyDown:
		return sendSpecial(terminalvt.KeyDown)
	case ui.KeyLeft:
		return sendSpecial(terminalvt.KeyLeft)
	case ui.KeyRight:
		return sendSpecial(terminalvt.KeyRight)
	case ui.KeyHome:
		return sendSpecial(terminalvt.KeyHome)
	case ui.KeyEnd:
		return sendSpecial(terminalvt.KeyEnd)
	case ui.KeyPageUp:
		return sendSpecial(terminalvt.KeyPageUp)
	case ui.KeyPageDown:
		return sendSpecial(terminalvt.KeyPageDown)
	case ui.KeyF1:
		return sendSpecial(terminalvt.KeyF1)
	case ui.KeyF2:
		return sendSpecial(terminalvt.KeyF2)
	case ui.KeyF3:
		return sendSpecial(terminalvt.KeyF3)
	case ui.KeyF4:
		return sendSpecial(terminalvt.KeyF4)
	case ui.KeyF5:
		return sendSpecial(terminalvt.KeyF5)
	case ui.KeyF6:
		return sendSpecial(terminalvt.KeyF6)
	case ui.KeyF7:
		return sendSpecial(terminalvt.KeyF7)
	case ui.KeyF8:
		return sendSpecial(terminalvt.KeyF8)
	case ui.KeyF9:
		return sendSpecial(terminalvt.KeyF9)
	case ui.KeyF10:
		return sendSpecial(terminalvt.KeyF10)
	case ui.KeyF11:
		return sendSpecial(terminalvt.KeyF11)
	case ui.KeyF12:
		return sendSpecial(terminalvt.KeyF12)
	}
	// Hardware keyboard Ctrl+A..Z shortcut passthrough.
	if ctrl && k.Key >= ui.KeyA && k.Key <= ui.KeyZ {
		ch := string(rune('a' + (k.Key - ui.KeyA)))
		s.input.ClearModifiers()
		return terminalvt.EncodeTextWithModifiers(ch, true, alt)
	}
	return nil
}
