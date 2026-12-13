//go:build ios || android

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
	"github.com/egoist/mygo/style"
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
	imeSig           *ui.Signal[string]
	findSig          *ui.Signal[string]
	shortcutsOpenSig *ui.Signal[bool]
	uiRev            *ui.Signal[uint64]
	viewportEl       ui.Element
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
	canvas         style.Color
	barBG          style.Color
	stripBG        style.Color
	line           style.Color
	segTrack       style.Color
	segActive      style.Color
	segInk         style.Color
	segMuted       style.Color
	keyBG          style.Color
	modKeyBG       style.Color
	activeBG       style.Color
	activeInk      style.Color
	ink            style.Color
	muted          style.Color
	iconActive     style.Color
	iconActiveZero style.Color
}

var adaptiveTerminalPalette = terminalDockPalette{
	canvas:         style.LightDark(style.Hex("#f5f5f5"), style.Hex("#151515")),
	barBG:          mobilePalette.panel,
	stripBG:        mobilePalette.panel,
	line:           mobilePalette.line,
	segTrack:       style.LightDark(lightColors.selected, darkColors.inset),
	segActive:      style.LightDark(lightColors.floating, darkColors.selected),
	segInk:         mobilePalette.ink,
	segMuted:       mobilePalette.secondary,
	keyBG:          mobilePalette.floating,
	modKeyBG:       style.LightDark(lightColors.selected, darkColors.inset),
	activeBG:       mobilePalette.ink,
	activeInk:      mobilePalette.canvas,
	ink:            mobilePalette.ink,
	muted:          mobilePalette.secondary,
	iconActive:     mobilePalette.selected,
	iconActiveZero: style.LightDark(lightColors.selected.Alpha(0), darkColors.selected.Alpha(0)),
}

func terminalPalette(dark bool) terminalDockPalette {
	if dark {
		p := darkColors
		return terminalDockPalette{
			canvas:         style.Hex("#151515"),
			barBG:          p.panel,
			stripBG:        p.panel,
			line:           p.line,
			segTrack:       p.inset,
			segActive:      p.selected,
			segInk:         p.ink,
			segMuted:       p.secondary,
			keyBG:          p.floating,
			modKeyBG:       p.inset,
			activeBG:       p.ink,
			activeInk:      p.canvas,
			ink:            p.ink,
			muted:          p.secondary,
			iconActive:     p.selected,
			iconActiveZero: p.selected.Alpha(0),
		}
	}
	p := lightColors
	return terminalDockPalette{
		canvas:         style.Hex("#f5f5f5"),
		barBG:          p.panel,
		stripBG:        p.panel,
		line:           p.line,
		segTrack:       p.selected,
		segActive:      p.floating,
		segInk:         p.ink,
		segMuted:       p.secondary,
		keyBG:          p.floating,
		modKeyBG:       p.selected,
		activeBG:       p.ink,
		activeInk:      p.canvas,
		ink:            p.ink,
		muted:          p.secondary,
		iconActive:     p.selected,
		iconActiveZero: p.selected.Alpha(0),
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
	sig := a.signals()
	w := a.page(initialHeader.title, func() {
		ui.DynamicOn(func() *mobileTerminalSession {
			sig.terminalRev.Get()
			return root.terminalSession
		}, func(tab *mobileTerminalSession) {
			if tab != nil {
				tab.draw()
			}
		})
	})
	s.window = w
	root.terminalPage = w
	root.terminalSession = s
	a.bump(sig.terminalRev)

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
					s.bumpUI()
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

	inputState := mobileclient.NewTerminalInputState()
	s := &mobileTerminalSession{
		app:              a,
		id:               root.terminalTabSequence,
		window:           root.terminalPage,
		findIndex:        -1,
		endpoint:         endpoint,
		device:           device,
		workdir:          workdir,
		route:            routeLabel,
		screen:           terminalvt.New(80, 24),
		input:            inputState,
		phase:            mobileTerminalConnecting,
		cols:             80,
		rows:             24,
		paintOrigin:      time.Now(),
		imeSig:           ui.NewSignal(""),
		findSig:          ui.NewSignal(""),
		shortcutsOpenSig: ui.NewSignal(!inputState.ShortcutsCollapsed),
		uiRev:            ui.NewSignal(uint64(0)),
	}
	s.screen.OnReply = func(reply []byte) { s.sendBytes(reply) }
	s.screen.OnTitle = func(title string) {
		s.mu.Lock()
		s.title = title
		s.mu.Unlock()
		s.invalidate()
	}

	root.terminalTabs = append(root.terminalTabs, s)
	a.bump(a.signals().terminalRev)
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
	a.bump(a.signals().terminalRev)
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

func (s *mobileTerminalSession) ensureSignals() {
	if s.imeSig == nil {
		s.imeSig = ui.NewSignal("")
	}
	if s.findSig == nil {
		s.findSig = ui.NewSignal("")
	}
	if s.shortcutsOpenSig == nil {
		s.shortcutsOpenSig = ui.NewSignal(!s.input.ShortcutsCollapsed)
	}
	if s.uiRev == nil {
		s.uiRev = ui.NewSignal(uint64(0))
	}
}

func (s *mobileTerminalSession) bumpUI() {
	if s.uiRev != nil {
		s.uiRev.Set(s.uiRev.Peek() + 1)
	}
	if s.viewportEl.Valid() {
		s.viewportEl.Repaint()
	}
}

func (s *mobileTerminalSession) invalidate() {
	w := s.window
	if w == nil {
		return
	}
	s.lastPaintNano.Store(s.monotonicNano())
	mygo.RunOnMain(func() {
		if s.app.pageCurrent(w) && s.app.splitRoot().terminalSession == s {
			s.bumpUI()
		}
	})
}

func (s *mobileTerminalSession) repaintCanvas() {
	w := s.window
	if w == nil {
		return
	}
	s.lastPaintNano.Store(s.monotonicNano())
	mygo.RunOnMain(func() {
		if s.app.pageCurrent(w) && s.app.splitRoot().terminalSession == s {
			if s.findOpen {
				s.bumpUI()
			} else if s.viewportEl.Valid() {
				s.viewportEl.Repaint()
			} else {
				s.bumpUI()
			}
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
		s.repaintCanvas()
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
		s.repaintCanvas()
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

func (s *mobileTerminalSession) draw() {
	s.ensureSignals()
	c := ui.Current()
	sig := s.app.signals()
	tp := adaptiveTerminalPalette

	// Unify c.Root() with the terminal canvas so there is zero color seam
	// behind the status bar or home indicator.
	c.Root().Style(style.Background(tp.canvas))

	safeArea := c.SafeArea()
	keyboardOpenFn := func() bool {
		return mobileclient.ComposerKeyboardVisible(safeArea.Get().Bottom * c.Zoom())
	}

	ui.Effect(func() {
		s.uiRev.Get()
		sig.keyboardRev.Get()
		kbOpen := keyboardOpenFn()
		if rootApp := s.app.splitRoot(); s.window != nil && !kbOpen && rootApp.composerKeyboardDismissed == s.window.NativeHandle() {
			rootApp.composerKeyboardDismissed = 0
		}
		if s.pendingToast != "" {
			c.AddToast(ui.Toast{ID: "copy-terminal", Title: s.pendingToast, Timeout: 1600 * time.Millisecond})
			s.pendingToast = ""
		}
		phase, transportTag, _, _, oscTitle := s.statusSnapshot()
		s.syncNavHeader(phase, transportTag, oscTitle)
	})

	const canvasTop float32 = 6

	root := ui.Box().Key("mobile-terminal-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(tp.canvas))
	root.Children(func() {
		// Main vertical layout: edge-to-edge VT canvas + bottom dock.
		ui.Column().Key("mobile-terminal-layout").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				sig.terminalRev.Get()
				s.uiRev.Get()
				s.drawTabs(tp)
			})
			ui.Show(func() bool {
				s.uiRev.Get()
				return s.findOpen
			}, func() {
				s.drawFind(tp)
			})
			// Direct Painter cell-grid terminal viewport with touch scrollback & tap-to-focus.
			viewport := ui.Box().Key("mobile-terminal-viewport").Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0), style.Overflow(style.Clip)).KeepFocus()
			s.viewportEl = viewport
			viewport.Draw(func(painter *ui.Painter, r ui.Rect) {
				dark := c.Theme().Dark
				concreteTP := terminalPalette(dark)
				snap := s.screen.Snapshot(s.scrollOffset)
				if s.scrollOffset > snap.ScrollbackLen {
					s.scrollOffset = snap.ScrollbackLen
				}
				fontSize := s.input.FontSize
				if fontSize <= 0 {
					fontSize = mobileclient.DefaultMobileTerminalFontSize
				}
				kbOpen := mobileclient.ComposerKeyboardVisible(ui.Untrack(safeArea.Get).Bottom * c.Zoom())
				activeCursor := s.input.Mode == mobileclient.TerminalInputKeys || (s.imeFocused && kbOpen)
				highlight := -1
				if s.findOpen && s.findIndex >= 0 && s.findIndex < len(s.findMatches) {
					highlight = s.findMatches[s.findIndex].Row - snap.ScrollbackLen + s.scrollOffset
				}
				cols, rows := s.renderer.paint(
					painter, r, snap, s.app.terminalFont(), fontSize, canvasTop,
					dark, concreteTP.canvas, activeCursor, s.scrollOffset, highlight,
				)
				if cols > 0 && rows > 0 {
					s.syncGridSize(cols, rows)
				}
			})
			viewport.OnPointer(func(ev ui.PointerEvent) {
				snap := s.screen.Snapshot(s.scrollOffset)
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					s.touchActive = true
					s.touchDidDrag = false
					s.touchDownY = ev.Y
					s.touchLastY = ev.Y
					s.touchDragAccum = 0
				case ui.PointerMove:
					if !s.touchActive {
						return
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
				case ui.PointerCancel:
					s.touchActive = false
					s.touchDidDrag = false
					s.touchDragAccum = 0
				case ui.PointerRelease:
					if !s.touchActive {
						return
					}
					wasDrag := s.touchDidDrag
					s.touchActive = false
					s.touchDidDrag = false
					s.touchDragAccum = 0
					kbOpen := mobileclient.ComposerKeyboardVisible(ui.Untrack(safeArea.Get).Bottom * c.Zoom())
					if !wasDrag && s.input.Mode == mobileclient.TerminalInputSystem && !kbOpen {
						s.requestKeyboard(kbOpen)
					}
				}
			})
			viewport.OnScroll(func(ev ui.ScrollEvent) bool {
				s.scrollByPixels(-ev.DY, s.screen.Snapshot(s.scrollOffset))
				return true
			})

			// Floating scroll-to-bottom pill when reading scrollback history.
			ui.Dynamic(func() {
				s.uiRev.Get()
				if s.scrollOffset > 0 {
					ui.Row().Key("scroll-bottom-row").Style(
						style.Width(style.Fill),
						style.NoShrink(true),
						style.Justify(style.Center),
						style.Padding(0, 12, 6),
						mobileLiftFadeStyle(160*time.Millisecond, 6),
					).Children(func() {
						pill := floatingSurface(mobileButton("回到底部", func() {
							s.scrollOffset = 0
							s.bumpUI()
						}).KeepFocus().Style(style.MinWidth(0), style.MinHeight(0), style.Padding(6, 12), style.Align(style.Center), style.Justify(style.Center)), 16)
						pill.Children(func() {
							oneLine(fmt.Sprintf("↑ 已上翻 %d 行 · 回到底部", s.scrollOffset), 11.5, mobilePalette.ink)
						})
					})
				}
			})

			// Connection / exit status banner when not connected.
			ui.Dynamic(func() {
				s.uiRev.Get()
				phase, _, errMsg, exitCode, _ := s.statusSnapshot()
				if phase != mobileTerminalConnected {
					s.drawStatusBanner(phase, errMsg, exitCode)
				}
			})

			// Bottom input surface: System IME + shortcut dock OR 6-row Keys keyboard.
			ui.Show(func() bool {
				s.uiRev.Get()
				return !s.findOpen
			}, func() {
				ui.DynamicOn(func() mobileclient.TerminalInputMode {
					s.uiRev.Get()
					return s.input.Mode
				}, func(mode mobileclient.TerminalInputMode) {
					if mode == mobileclient.TerminalInputKeys {
						s.drawKeysDock(tp, safeArea)
					} else {
						s.drawSystemIMEDock(tp, safeArea)
					}
				})
			})
		})
	})
}

func (s *mobileTerminalSession) drawTabs(tp terminalDockPalette) {
	root := s.app.splitRoot()
	ui.Row().Key("terminal-tabs").Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Background(tp.barBG),
		style.Padding(2, 8),
		style.BorderColor(tp.line),
		style.Align(style.Center),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0)).Key("terminal-tabs-scroll").Scrollbars(false).Children(func() {
			ui.Row().Key("terminal-tabs-items").Style(style.Gap(3)).Children(func() {
				for _, tab := range root.terminalTabs {
					tab := tab
					title := tab.navHeader(mobileTerminalConnected, "", "").title
					if len(root.terminalTabs) > 1 {
						title = fmt.Sprintf("%s · %d", title, tab.id)
					}
					selected := tab == s
					button := mobileButton(title, func() {
						root.selectTerminal(tab, false)
					}).Key(tab.id).KeepFocus().Style(style.MinWidth(0), style.MinHeight(36), style.Padding(0, 9, 0, 9), style.Radius(6)).
						Role(ui.RoleTab).AccessSelected(selected)
					if selected {
						button.Style(style.Background(tp.segActive))
					}
					button.Children(func() { oneLine(title, 12, tp.ink).Style(style.MaxWidth(154), style.Ellipsis("…")).PassThrough(true) })
				}
			})
		})
		s.dockIconButton("新建终端标签页", plusSymbol, func() bool { return false }, func() { s.handleMenuAction("new") }, tp)
		s.dockIconButton("查找终端输出", searchSymbol, func() bool {
			s.uiRev.Get()
			return s.findOpen
		}, s.openFind, tp)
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

func (s *mobileTerminalSession) drawFind(tp terminalDockPalette) {
	ui.Column().Key("terminal-find").Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Background(tp.barBG),
		style.BorderColor(tp.line),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(3, 8), style.Gap(2)).Children(func() {
			var field *ui.TextInputElement
			step := func(delta int) {
				matches := s.screen.FindText(s.findSig.Peek())
				s.findMatches = matches
				if count := len(matches); count > 0 {
					s.findIndex = (max(0, s.findIndex) + delta + count) % count
					s.scrollOffset = matches[s.findIndex].ScrollOffset
				} else {
					s.findIndex = -1
				}
				s.bumpUI()
			}
			field = ui.TextInputBase(s.findSig).
				Placeholder("查找终端输出").
				Autocorrect(false).Capitalize(ui.CapitalizeNone).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape {
						s.closeFind()
						return true
					}
					return false
				}).
				OnSubmit(func() {
					if field != nil && !field.Composing() {
						step(1)
					}
				})
			field.Key("terminal-find-input").Style(
				style.Grow(1),
				style.MinWidth(0),
				style.MinHeight(36),
				style.Padding(0, 8, 0, 8),
				style.FontSize(13),
				style.TextColor(tp.ink),
				style.PlaceholderColor(tp.muted),
			).Label("查找终端输出")

			ui.Effect(func() {
				s.uiRev.Get()
				if s.findFocus {
					field.Focus(ui.FocusOptions{PreventScroll: true})
					s.findFocus = false
				}
			})
			ui.Effect(func() {
				q := s.findSig.Get()
				if s.findMatchedQuery != q && !field.Composing() {
					s.findMatchedQuery = q
					matches := s.screen.FindText(q)
					s.findMatches = matches
					s.findIndex = len(matches) - 1
					if count := len(matches); count > 0 {
						s.scrollOffset = matches[s.findIndex].ScrollOffset
					}
					s.bumpUI()
				}
			})

			ui.Dynamic(func() {
				s.uiRev.Get()
				q := s.findSig.Get()
				matches := s.screen.FindText(q)
				s.findMatches = matches
				if len(matches) > 0 {
					s.findIndex = min(max(s.findIndex, 0), len(matches)-1)
					oneLine(fmt.Sprintf("%d/%d", s.findIndex+1, len(matches)), 11.5, tp.muted).Style(style.NoShrink(true))
					s.dockIconButton("上一个匹配", upSymbol, func() bool { return false }, func() { step(-1) }, tp)
					s.dockIconButton("下一个匹配", downSymbol, func() bool { return false }, func() { step(1) }, tp)
				}
				s.dockIconButton("关闭终端查找", closeSymbol, func() bool { return false }, s.closeFind, tp)
				if s.findMatchedQuery != "" && len(matches) == 0 {
					oneLine("未找到匹配", 11.5, tp.muted).Style(style.NoShrink(true))
				}
			})
		})
	})
}

func (s *mobileTerminalSession) drawStatusBanner(phase mobileTerminalPhase, errMsg string, exitCode int) {
	ui.Row().Key("terminal-status-banner").Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Padding(4, 12, 6),
		mobileLiftFadeStyle(180*time.Millisecond, 6),
	).Children(func() {
		banner := floatingSurface(ui.Row().Key("banner-card").Style(style.Width(style.Fill), style.Padding(8, 12), style.Align(style.Center), style.Gap(10)), 12)
		banner.Children(func() {
			switch phase {
			case mobileTerminalConnecting:
				oneLine("正在建立远程 PTY 连接…", 12, mobilePalette.secondary).Style(style.Grow(1))
			case mobileTerminalExited:
				oneLine(fmt.Sprintf("终端会话已退出（退出码 %d）", exitCode), 12, mobilePalette.ink).Style(style.Grow(1))
				action("重新连接", func() { s.connect() }).KeepFocus()
			case mobileTerminalFailed:
				msg := errMsg
				if msg == "" {
					msg = "无法连接远程终端"
				}
				label(msg, 12, mobilePalette.danger).Style(style.Grow(1))
				action("重试", func() { s.connect() }).KeepFocus()
			}
		})
	})
}

func (s *mobileTerminalSession) drawDockControlRow(
	tp terminalDockPalette,
	safeArea ui.Reader[ui.Insets],
	bleedBottom bool,
) {
	c := ui.Current()
	inKeysFn := func() bool {
		s.uiRev.Get()
		return s.input.Mode == mobileclient.TerminalInputKeys
	}
	kbOpenFn := func() bool {
		return mobileclient.ComposerKeyboardVisible(safeArea.Get().Bottom * c.Zoom())
	}
	row := ui.Row().Key("terminal-control-row").Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Background(tp.barBG),
		style.BorderColor(tp.line),
		style.Align(style.Center),
		style.Justify(style.SpaceBetween),
		style.Gap(6),
		style.BorderWidth(1, 0, 0, 0),
		style.Dynamic(func() style.Attr {
			var extraBottom, marginBottom float32
			if bleedBottom {
				bottomSafe := safeArea.Get().Bottom
				if !mobileclient.ComposerKeyboardVisible(bottomSafe*c.Zoom()) && bottomSafe > 0 {
					extraBottom = bottomSafe
					marginBottom = -bottomSafe
				}
			}
			return style.Of(
				style.Padding(0, 8, extraBottom, 8),
				style.Margin(0, 0, marginBottom, 0),
			)
		}),
	)
	row.Children(func() {
		// Left utility buttons: Paste + Shortcut strip toggle (in text mode).
		ui.Row().Key("ctrl-left").Style(style.Width(76), style.Align(style.Center), style.Gap(4)).Children(func() {
			s.dockIconButton("粘贴", copySymbol, func() bool { return false }, func() {
				s.pasteFromClipboard(s.screen.Snapshot(s.scrollOffset))
			}, tp)
			ui.Show(func() bool { return !inKeysFn() }, func() {
				s.dockIconButton("切换快捷按键栏", terminalSymbol, func() bool {
					return s.shortcutsOpenSig.Get()
				}, func() {
					s.input.ToggleShortcuts()
					s.shortcutsOpenSig.Set(!s.input.ShortcutsCollapsed)
					s.bumpUI()
				}, tp)
			})
		})

		// Center segmented mode switch: 文字 (System IME) | 按键 (6-row Keys).
		// Matches mobileSegments: 44pt touch target, 28pt capsule track, sliding 24pt pill.
		ui.Column().Key("mode-seg").Style(style.Width(132), style.Height(44), style.NoShrink(true)).Children(func() {
			ui.Box().Key("mode-seg-track").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(8), style.Bottom(8), style.Radius(14), style.Background(tp.segTrack), style.ZIndex(-2)).PassThrough(true)
			ui.Row().Key("mode-seg-row").Style(style.Margin(0, 2), style.Height(44), style.Align(style.Center)).Children(func() {
				indicator := ui.Box().Key("mode-seg-indicator").Style(
					style.Position(style.Absolute),
					style.Top(10),
					style.Bottom(10),
					style.Width(style.Percent(50)),
					style.Radius(12),
					style.Background(tp.segActive),
					style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: mobilePalette.floatingContactShadow}),
					style.ZIndex(-1),
					style.Left(func() style.Length {
						if inKeysFn() {
							return style.Percent(50)
						}
						return style.Percent(0)
					}),
					style.Dynamic(func() style.Attr {
						if c.Theme().Dark {
							return style.Of(style.BorderWidth(1), style.BorderColor(mobilePalette.floatingEdge))
						}
						return style.BorderWidth(0)
					}),
				).PassThrough(true)
				if !ui.Untrack(c.Preferences).ReduceMotion {
					indicator.Style(ui.Animate(&ui.Transition{
						Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}},
						Position:  true,
					}))
				}

				s.modeSegmentButton("文字", func() bool { return !inKeysFn() }, tp, func() {
					kbOpen := ui.Untrack(kbOpenFn)
					if s.input.Mode == mobileclient.TerminalInputKeys {
						mygo.Haptics.Selection()
						s.input.Mode = mobileclient.TerminalInputSystem
						s.requestKeyboard(kbOpen)
					} else if !kbOpen {
						s.requestKeyboard(kbOpen)
					}
				})
				s.modeSegmentButton("按键", inKeysFn, tp, func() {
					if s.input.Mode != mobileclient.TerminalInputKeys {
						mygo.Haptics.Selection()
						s.input.Mode = mobileclient.TerminalInputKeys
						s.blurRequested = true
						s.refocusPending = false
						s.focusRequested = false
						s.bumpUI()
					}
				})
			})
		})

		// Right keyboard control: Dismiss keyboard / Keys OR Reopen keyboard.
		ui.Row().Key("ctrl-right").Style(style.Width(76), style.Justify(style.End), style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Dynamic(func() {
				inKeys := inKeysFn()
				kbOpen := kbOpenFn()
				if inKeys {
					s.dockIconButton("收起按键键盘", downSymbol, func() bool { return false }, func() {
						s.input.Mode = mobileclient.TerminalInputSystem
						s.blurRequested = true
						s.focusRequested = false
						s.refocusPending = false
						s.bumpUI()
					}, tp)
				} else if kbOpen {
					s.dockIconButton("收起键盘", downSymbol, func() bool { return false }, func() {
						s.blurRequested = true
						s.focusRequested = false
						s.refocusPending = false
						s.bumpUI()
					}, tp)
				} else {
					s.dockIconButton("打开键盘", keyboardSymbol, func() bool { return false }, func() {
						s.requestKeyboard(kbOpen)
					}, tp)
				}
			})
		})
	})
}

func (s *mobileTerminalSession) modeSegmentButton(title string, active func() bool, tp terminalDockPalette, onClick func()) {
	btn := ui.ButtonBase().KeepFocus().Style(
		style.Grow(1),
		style.Basis(0),
		style.MinWidth(0),
		style.MinHeight(0),
		style.Height(44),
		style.Align(style.Center),
		style.Justify(style.Center),
	).Role(ui.RoleTab).Label(title).AccessSelected(active).OnClick(onClick)
	applyButtonPress(btn)
	btn.Children(func() {
		oneLine(title, 12, tp.segMuted).Style(
			style.TextColor(func() style.Color {
				if active() {
					return tp.segInk
				}
				return tp.segMuted
			}),
			style.FontWeight(func() style.Weight {
				if active() {
					return 620
				}
				return 400
			}),
			ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true}),
		).PassThrough(true)
	})
}

func (s *mobileTerminalSession) dockIconButton(title string, symbol *ui.SVG, active func() bool, onClick func(), tp terminalDockPalette) {
	btn := mobileButton(title, onClick).KeepFocus().Style(
		style.MinWidth(0),
		style.MinHeight(0),
		style.Width(36),
		style.Height(44),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.NoShrink(true),
	)
	btn.Children(func() {
		surface := ui.Box().Key("surface").Style(
			style.Width(28),
			style.Height(28),
			style.Radius(14),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(func() style.Color {
				if active != nil && active() {
					return tp.iconActive
				}
				return tp.iconActiveZero
			}),
			ui.Animate(&ui.Transition{Animation: mobileNonMotion(130 * time.Millisecond), Colors: true}),
		).PassThrough(true)
		surface.Children(func() {
			ui.Icon(symbol).Style(style.Width(15), style.Height(15), style.TextColor(tp.ink)).PassThrough(true)
		})
	})
}

func (s *mobileTerminalSession) drawSystemIMEDock(tp terminalDockPalette, safeArea ui.Reader[ui.Insets]) {
	c := ui.Current()

	// Native system IME capture: disables autocapitalization and autocorrection
	// for terminal commands while preserving full Chinese/CJK IME composition.
	var field *ui.TextInputElement
	imeRow := ui.Row().Key("ime-capture-row").Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			if field != nil && field.Composing() {
				return style.Padding(0, 12, 6)
			}
			return style.Padding(0, 12, 0)
		}),
	)
	imeRow.Children(func() {
		field = ui.TextInputBase(s.imeSig).
			Capitalize(ui.CapitalizeNone).
			Autocorrect(false).
			OnPaste(func(text string) bool {
				if text == "" {
					return false
				}
				snap := s.screen.Snapshot(s.scrollOffset)
				s.sendBytes(s.input.EncodePaste(text, snap.BracketedPaste))
				return true
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyF && k.Mods == ui.Cmd {
					s.openFind()
					return true
				}
				snap := s.screen.Snapshot(s.scrollOffset)
				if b := s.encodeTextKey(k, snap.AppCursor); len(b) > 0 {
					s.sendBytes(b)
					if k.Text() != "" {
						k.SetText("")
					}
					s.bumpUI()
					return true
				}
				return false
			})
		field.Key("terminal-ime-input").
			Label("终端键盘输入").
			Style(
				style.Grow(1),
				style.MinWidth(0),
				style.FontSize(13),
				style.TextColor(mobilePalette.ink),
				style.Dynamic(func() style.Attr {
					if field.Composing() {
						return style.Of(
							style.Height(30),
							style.Padding(4, 10),
							style.Radius(8),
							style.Background(mobilePalette.floating),
							style.BorderWidth(1),
							style.BorderColor(mobilePalette.floatingEdge),
							style.Opacity(1),
						)
					}
					// Keep the native input mounted for iOS UITextInput without consuming visible space.
					return style.Of(
						style.Height(1),
						style.Padding(0),
						style.BorderWidth(0),
						style.Opacity(0.01),
					)
				}),
			).
			OnChange(func() {
				if committed := s.imeSig.Peek(); committed != "" && !field.Composing() {
					s.imeSig.Set("")
					s.sendBytes(s.input.EncodeText(committed))
					s.bumpUI()
				}
			})

		ui.WatchFunc(func() struct{} {
			s.uiRev.Get()
			field.Focused()
			field.Composing()
			s.imeSig.Get()
			return struct{}{}
		}, func(_, _ struct{}) {
			focused := field.Focused()
			if s.imeFocused != focused {
				s.imeFocused = focused
				if s.viewportEl.Valid() {
					s.viewportEl.Repaint()
				}
			}
			composing := field.Composing()
			if committed := s.imeSig.Peek(); committed != "" && !composing {
				s.imeSig.Set("")
				s.sendBytes(s.input.EncodeText(committed))
				s.bumpUI()
			}
			if s.refocusPending {
				c.Root().Focus(ui.FocusOptions{PreventScroll: true})
				s.refocusPending = false
				s.focusRequested = true
				c.After(16*time.Millisecond, func() {
					s.bumpUI()
				})
			} else if s.focusRequested {
				field.Focus(ui.FocusOptions{PreventScroll: true})
				s.focusRequested = false
			}
			if s.blurRequested {
				c.Root().Focus(ui.FocusOptions{PreventScroll: true})
				s.blurRequested = false
			}
		}, nil)
	})

	// Optional horizontally scrollable terminal shortcut strip above the control row.
	mobileDisclosureBody(s.shortcutsOpenSig.Get, func() {
		strip := ui.Row().Key("shortcut-strip-bar").Style(
			style.Width(style.Fill),
			style.NoShrink(true),
			style.Background(tp.stripBG),
			style.BorderColor(tp.line),
			style.Padding(6, 10, 6, 10),
			style.Align(style.Center),
			style.Gap(6),
			style.BorderWidth(1, 0, 0, 0),
		)
		strip.Children(func() {
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Basis(0), style.MinWidth(0)).Key("shortcut-strip").Scrollbars(false).Children(func() {
				ui.Row().Key("shortcut-keys").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
					sendSpecial := func(k terminalvt.SpecialKey) {
						s.sendBytes(s.input.EncodeSpecial(k, s.screen.Snapshot(s.scrollOffset).AppCursor))
						s.bumpUI()
					}
					sendText := func(t string) {
						s.sendBytes(s.input.EncodeText(t))
						s.bumpUI()
					}
					s.shortcutPill("Esc", nil, tp, func() { sendSpecial(terminalvt.KeyEsc) })
					s.shortcutPill("Tab", nil, tp, func() { sendSpecial(terminalvt.KeyTab) })
					s.shortcutPill("Ctrl", func() bool { s.uiRev.Get(); return s.input.CtrlLatched }, tp, func() {
						s.input.ToggleCtrl()
						s.bumpUI()
					})
					s.shortcutPill("Alt", func() bool { s.uiRev.Get(); return s.input.AltLatched }, tp, func() {
						s.input.ToggleAlt()
						s.bumpUI()
					})
					s.shortcutPill("↑", nil, tp, func() { sendSpecial(terminalvt.KeyUp) })
					s.shortcutPill("↓", nil, tp, func() { sendSpecial(terminalvt.KeyDown) })
					s.shortcutPill("←", nil, tp, func() { sendSpecial(terminalvt.KeyLeft) })
					s.shortcutPill("→", nil, tp, func() { sendSpecial(terminalvt.KeyRight) })
					s.shortcutPill("^C", nil, tp, func() { s.sendBytes([]byte{0x03}) })
					s.shortcutPill("^D", nil, tp, func() { s.sendBytes([]byte{0x04}) })
					s.shortcutPill("|", nil, tp, func() { sendText("|") })
					s.shortcutPill("/", nil, tp, func() { sendText("/") })
					s.shortcutPill("-", nil, tp, func() { sendText("-") })
					s.shortcutPill("~", nil, tp, func() { sendText("~") })
					s.shortcutPill("Home", nil, tp, func() { sendSpecial(terminalvt.KeyHome) })
					s.shortcutPill("End", nil, tp, func() { sendSpecial(terminalvt.KeyEnd) })
				})
			})
		})
	})

	// When keyboard is open, c.Root() already pads above the keyboard, so add
	// zero extra bottom padding/margin. When closed, extend the control row
	// seamlessly under the home indicator using MyGo's full-bleed bar idiom.
	s.drawDockControlRow(tp, safeArea, true)
}

func (s *mobileTerminalSession) shortcutPill(title string, active func() bool, tp terminalDockPalette, onClick func()) {
	isActive := func() bool { return active != nil && active() }
	colorAnim := mobileNonMotion(130 * time.Millisecond)
	btn := mobileButton(title, onClick).Key(title).KeepFocus().Style(
		style.MinWidth(32),
		style.MinHeight(0),
		style.Height(28),
		style.Padding(0, 10),
		style.Radius(14),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.NoShrink(true),
		style.Background(func() style.Color {
			if isActive() {
				return tp.activeBG
			}
			return tp.keyBG
		}),
		style.Dynamic(func() style.Attr {
			if isActive() {
				return style.BorderWidth(0)
			}
			return style.Of(
				style.BorderWidth(1),
				style.BorderColor(mobilePalette.floatingEdge),
				style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: mobilePalette.floatingContactShadow}),
			)
		}),
		ui.Animate(&ui.Transition{Animation: colorAnim, Colors: true}),
	)
	btn.Children(func() {
		oneLine(title, 11.5, tp.ink).Style(
			style.FontWeight(550),
			style.TextColor(func() style.Color {
				if isActive() {
					return tp.activeInk
				}
				return tp.ink
			}),
			ui.Animate(&ui.Transition{Animation: colorAnim, Colors: true}),
		).PassThrough(true)
	})
}

func (s *mobileTerminalSession) drawKeysDock(tp terminalDockPalette, safeArea ui.Reader[ui.Insets]) {
	c := ui.Current()
	ui.Effect(func() {
		s.uiRev.Get()
		if s.blurRequested {
			c.Root().Focus(ui.FocusOptions{PreventScroll: true})
			s.blurRequested = false
		}
	})
	s.imeFocused = false

	// Control row sits cleanly on top of the 6-row Keys keyboard.
	s.drawDockControlRow(tp, safeArea, false)

	sendSpecial := func(k terminalvt.SpecialKey) {
		s.sendBytes(s.input.EncodeSpecial(k, s.screen.Snapshot(s.scrollOffset).AppCursor))
		s.bumpUI()
	}

	kb := ui.Column().Key("keys-keyboard").Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Background(tp.barBG),
		style.Gap(5),
		style.Dynamic(func() style.Attr {
			var extraBottom, marginBottom float32
			bottomSafe := safeArea.Get().Bottom
			if !mobileclient.ComposerKeyboardVisible(bottomSafe*c.Zoom()) && bottomSafe > 0 {
				extraBottom = bottomSafe
				marginBottom = -bottomSafe
			}
			return style.Of(
				style.Padding(6, 5, extraBottom+6, 5),
				style.Margin(0, 0, marginBottom, 0),
			)
		}),
	)
	kb.Children(func() {
		// Row 1: Navigation & editing keys.
		ui.Row().Key("kb-row-1").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			s.keyCap("Esc", 1, true, nil, tp, func() { sendSpecial(terminalvt.KeyEsc) })
			s.keyCap("Tab", 1, true, nil, tp, func() { sendSpecial(terminalvt.KeyTab) })
			s.keyCap("Home", 1.1, true, nil, tp, func() { sendSpecial(terminalvt.KeyHome) })
			s.keyCap("End", 1, true, nil, tp, func() { sendSpecial(terminalvt.KeyEnd) })
			s.keyCap("PgUp", 1.1, true, nil, tp, func() { sendSpecial(terminalvt.KeyPageUp) })
			s.keyCap("PgDn", 1.1, true, nil, tp, func() { sendSpecial(terminalvt.KeyPageDown) })
			s.keyCap("Del", 1, true, nil, tp, func() { sendSpecial(terminalvt.KeyDelete) })
		})

		// Row 2: Numbers & punctuation + Backspace.
		s.drawRuneRow(tp, [][2]string{
			{"`", "~"}, {"1", "!"}, {"2", "@"}, {"3", "#"}, {"4", "$"}, {"5", "%"},
			{"6", "^"}, {"7", "&"}, {"8", "*"}, {"9", "("}, {"0", ")"}, {"-", "_"}, {"=", "+"},
		}, func() {
			s.keyCap("⌫", 1.4, true, nil, tp, func() { sendSpecial(terminalvt.KeyBackspace) })
		})

		// Row 3: QWERTY + brackets.
		s.drawRuneRow(tp, [][2]string{
			{"q", "Q"}, {"w", "W"}, {"e", "E"}, {"r", "R"}, {"t", "T"}, {"y", "Y"},
			{"u", "U"}, {"i", "I"}, {"o", "O"}, {"p", "P"}, {"[", "{"}, {"]", "}"}, {"\\", "|"},
		}, nil)

		// Row 4: ASDF + Enter.
		s.drawRuneRow(tp, [][2]string{
			{"a", "A"}, {"s", "S"}, {"d", "D"}, {"f", "F"}, {"g", "G"}, {"h", "H"},
			{"j", "J"}, {"k", "K"}, {"l", "L"}, {";", ":"}, {"'", "\""},
		}, func() {
			s.keyCap("⏎", 1.7, true, nil, tp, func() { sendSpecial(terminalvt.KeyEnter) })
		})

		// Row 5: Shift + ZXCV + Up arrow.
		ui.Row().Key("kb-row-5").Style(style.Width(style.Fill), style.Gap(3.5)).Children(func() {
			s.keyCap("⇧", 1.3, true, func() bool { s.uiRev.Get(); return s.input.ShiftLatched }, tp, func() {
				s.input.ToggleShift()
				s.bumpUI()
			})
			for _, pair := range [][2]string{
				{"z", "Z"}, {"x", "X"}, {"c", "C"}, {"v", "V"}, {"b", "B"},
				{"n", "N"}, {"m", "M"}, {",", "<"}, {".", ">"}, {"/", "?"},
			} {
				lower, shifted := pair[0], pair[1]
				s.keyCapDyn(lower, func() string {
					s.uiRev.Get()
					if s.input.ShiftLatched {
						return shifted
					}
					return lower
				}, 1, false, nil, tp, func() {
					s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
					s.bumpUI()
				})
			}
			s.keyCap("↑", 1.2, true, nil, tp, func() { sendSpecial(terminalvt.KeyUp) })
		})

		// Row 6: Modifiers + ^C + Space + Arrows.
		ui.Row().Key("kb-row-6").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			s.keyCap("Ctrl", 1.25, true, func() bool { s.uiRev.Get(); return s.input.CtrlLatched }, tp, func() {
				s.input.ToggleCtrl()
				s.bumpUI()
			})
			s.keyCap("Alt", 1.15, true, func() bool { s.uiRev.Get(); return s.input.AltLatched }, tp, func() {
				s.input.ToggleAlt()
				s.bumpUI()
			})
			s.keyCap("^C", 1.1, true, nil, tp, func() { s.sendBytes([]byte{0x03}) })
			s.keyCap("Space", 3.4, false, nil, tp, func() {
				s.sendBytes(s.input.EncodeText(" "))
				s.bumpUI()
			})
			s.keyCap("←", 1.15, true, nil, tp, func() { sendSpecial(terminalvt.KeyLeft) })
			s.keyCap("↓", 1.15, true, nil, tp, func() { sendSpecial(terminalvt.KeyDown) })
			s.keyCap("→", 1.15, true, nil, tp, func() { sendSpecial(terminalvt.KeyRight) })
		})
	})
}

func (s *mobileTerminalSession) drawRuneRow(tp terminalDockPalette, pairs [][2]string, trailing func()) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(3.5)).Children(func() {
		for _, pair := range pairs {
			lower, shifted := pair[0], pair[1]
			s.keyCapDyn(lower, func() string {
				s.uiRev.Get()
				if s.input.ShiftLatched {
					return shifted
				}
				return lower
			}, 1, false, nil, tp, func() {
				s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
				s.bumpUI()
			})
		}
		if trailing != nil {
			trailing()
		}
	})
}

func (s *mobileTerminalSession) keyCap(title string, weight float32, modifier bool, active func() bool, tp terminalDockPalette, onClick func()) {
	s.keyCapDyn(title, func() string { return title }, weight, modifier, active, tp, onClick)
}

func (s *mobileTerminalSession) keyCapDyn(key string, title func() string, weight float32, modifier bool, active func() bool, tp terminalDockPalette, onClick func()) {
	isActive := func() bool { return active != nil && active() }
	baseBG := tp.keyBG
	if modifier {
		baseBG = tp.modKeyBG
	}
	btn := mobileButton(key, onClick).Key(key).KeepFocus().Style(
		style.Grow(weight),
		style.Basis(0),
		style.MinWidth(0),
		style.MinHeight(0),
		style.Height(36),
		style.Radius(8),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(func() style.Color {
			if isActive() {
				return tp.activeBG
			}
			return baseBG
		}),
		style.Dynamic(func() style.Attr {
			if !isActive() && !modifier {
				return style.Of(
					style.BorderWidth(1),
					style.BorderColor(mobilePalette.floatingEdge),
					style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: mobilePalette.floatingContactShadow}),
				)
			}
			return style.BorderWidth(0)
		}),
	)
	btn.Children(func() {
		oneLineDyn(title, 12, tp.ink).Style(
			style.TextColor(func() style.Color {
				if isActive() {
					return tp.activeInk
				}
				return tp.ink
			}),
			style.FontWeight(func() style.Weight {
				if isActive() {
					return 620
				}
				return 400
			}),
		).PassThrough(true)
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
