package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
	"shioji/internal/terminalvt"
)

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
	route    string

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
	imeBuffer       string
	focusRequested  bool
	blurRequested   bool
	scrollOffset    int
	showTitleDetail bool
}

func (a *mobileApp) openRemoteTerminal(parent *mygo.Window) {
	if a.terminalPage != nil && a.pageCurrent(a.terminalPage) {
		return
	}
	endpoint := a.activeEndpoint()
	routeLabel := "直连"
	if endpoint.TailnetPeerID != "" {
		routeLabel = "Tailnet"
	}

	s := &mobileTerminalSession{
		app:            a,
		endpoint:       endpoint,
		device:         a.deviceName(),
		route:          routeLabel,
		screen:         terminalvt.New(80, 24),
		input:          mobileclient.NewTerminalInputState(),
		phase:          mobileTerminalConnecting,
		cols:           80,
		rows:           24,
		focusRequested: true,
	}
	s.screen.OnReply = func(reply []byte) { s.sendBytes(reply) }
	s.screen.OnTitle = func(title string) {
		s.mu.Lock()
		s.title = title
		s.mu.Unlock()
		s.invalidate()
	}

	w := a.page("远程终端", func(c *ui.Context) {
		s.draw(c)
	})
	s.window = w
	a.terminalPage = w

	w.OnClosed(func() {
		s.shutdown()
		if a.terminalPage == w {
			a.terminalPage = nil
		}
	})

	a.callUIKit("presentImmersive", map[string]any{
		"window":       w.NativeHandle(),
		"reduceMotion": a.preferences.ReduceMotion,
	}, func(err error) {
		if err != nil {
			s.shutdown()
			if a.terminalPage == w {
				a.terminalPage = nil
			}
			w.Close()
			return
		}
		s.connect()
	})
}

func (s *mobileTerminalSession) dismiss() {
	s.shutdown()
	if s.window != nil {
		s.app.callUIKit("dismissImmersive", map[string]uintptr{"window": s.window.NativeHandle()}, nil)
	}
}

func (s *mobileTerminalSession) invalidate() {
	w := s.window
	if w == nil {
		return
	}
	mygo.RunOnMain(func() {
		if s.app.pageCurrent(w) {
			w.Invalidate()
		}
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

	go func() {
		stream, tag, err := endpoint.OpenTerminal(ctx, signer, routeDial, protocol.TerminalOpenRequest{
			Cols: cols,
			Rows: rows,
			Term: "xterm-256color",
		})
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

		buf := make([]byte, 4096)
		for {
			n, readErr := stream.Read(buf)
			if n > 0 {
				_, _ = s.screen.Write(buf[:n])
				s.invalidate()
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

func (s *mobileTerminalSession) syncSize(width, height float32) {
	if width < 40 || height < 40 {
		return
	}
	fontSize := s.input.FontSize
	if fontSize <= 0 {
		fontSize = mobileclient.DefaultMobileTerminalFontSize
	}
	cellW := fontSize * 0.61
	cellH := fontSize * 1.38
	cols := max(24, min(200, int(math.Floor(float64((width-20)/cellW)))))
	rows := max(8, min(100, int(math.Floor(float64((height-8)/cellH)))))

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
}

func (s *mobileTerminalSession) statusSnapshot() (mobileTerminalPhase, string, string, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase, s.transportTag, s.errMessage, s.exitCode, s.title
}

func (s *mobileTerminalSession) draw(c *ui.Context) {
	p := palette(c)
	dark := c.Theme().Dark
	termBG := ui.Hex("#f5f5f5")
	if dark {
		termBG = ui.Hex("#151515")
	}
	topSafe, _, bottomSafe, _ := c.SafeArea()
	phase, transportTag, errMsg, exitCode, oscTitle := s.statusSnapshot()
	snap := s.screen.Snapshot(s.scrollOffset)
	if s.scrollOffset > snap.ScrollbackLen {
		s.scrollOffset = snap.ScrollbackLen
	}

	root := ui.Box(c.Key("mobile-terminal-root")).Fill().Background(termBG)
	root.Children(func() {
		// Main vertical layout: edge-to-edge VT canvas + bottom IME/shortcut dock or Keys keyboard.
		ui.Column(c.Key("mobile-terminal-layout")).Fill().Children(func() {
			// Viewport area with generous top clearance for floating glass controls.
			canvasTop := max(float32(58), topSafe+54)
			viewport := ui.Box(c.Key("mobile-terminal-viewport")).FillWidth().Grow(1).Basis(0).MinHeight(0).
				Padding(canvasTop, 10, 6).Clip()
			viewport.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				s.syncSize(r.W, r.H-canvasTop-6)
			})
			viewport.OnClick(func() {
				if s.input.Mode == mobileclient.TerminalInputSystem {
					s.focusRequested = true
					if s.window != nil {
						s.window.Invalidate()
					}
				}
			})
			viewport.Children(func() {
				s.drawTerminalScreen(c, snap, dark, termBG)
			})

			// Floating scroll-to-bottom pill when reading scrollback history.
			if s.scrollOffset > 0 {
				ui.Row(c.Key("scroll-bottom-row")).FillWidth().Justify(ui.Center).Padding(0, 12, 6).Children(func() {
					pill := floatingSurface(c, mobileButton(c.Key("jump-bottom"), "回到底部", func() {
						s.scrollOffset = 0
					}).KeepFocus().Padding(5, 12), 16)
					pill.Children(func() {
						oneLine(c, fmt.Sprintf("↑ 已上翻 %d 行 · 回到底部", s.scrollOffset), 11.5, p.ink)
					})
				})
			}

			// Connection / exit status banner when not connected.
			if phase != mobileTerminalConnected {
				s.drawStatusBanner(c, phase, errMsg, exitCode)
			}

			// Bottom input surface: System IME + collapsible shortcut bar OR 6-row Keys keyboard.
			if s.input.Mode == mobileclient.TerminalInputKeys {
				s.drawKeysKeyboard(c, snap, bottomSafe)
			} else {
				s.drawSystemIMEDock(c, snap, bottomSafe)
			}
		})

		// Immersive floating glass top bar (no opaque navigation bar seam).
		s.drawFloatingTopBar(c, topSafe, phase, transportTag, oscTitle)
	})
}

func (s *mobileTerminalSession) drawFloatingTopBar(c *ui.Context, topSafe float32, phase mobileTerminalPhase, transportTag, oscTitle string) {
	p := palette(c)
	barTop := max(float32(10), topSafe+6)
	bar := ui.Row(c.Key("floating-top-bar")).Absolute().Top(barTop).Left(12).Right(12).ZIndex(30).
		AlignItems(ui.Center).Gap(8)
	bar.Children(func() {
		// Left: circular floating glass Back button.
		backBtn := floatingSurface(c, mobileButton(c.Key("terminal-back"), "关闭远程终端", func() {
			s.dismiss()
		}).Size(38, 38).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).KeepFocus(), 19)
		backBtn.Children(func() {
			ui.Icon(c, backSymbol).Size(17, 17).TextColor(p.ink).PassThrough()
		})

		// Center: folded floating glass device & status pill.
		ui.Row(c.Key("terminal-pill-wrap")).Grow(1).MinWidth(0).Justify(ui.Center).Children(func() {
			dotColor := p.warning
			switch phase {
			case mobileTerminalConnected:
				dotColor = p.active
			case mobileTerminalFailed:
				dotColor = p.danger
			case mobileTerminalExited:
				dotColor = p.secondary
			}
			pill := floatingSurface(c, mobileButton(c.Key("terminal-device-pill"), s.device+" 终端状态", func() {
				s.showTitleDetail = !s.showTitleDetail
			}).MinHeight(36).MaxWidthPercent(96).Padding(6, 13).AlignItems(ui.Center).Gap(7).KeepFocus(), 18)
			pill.Children(func() {
				ui.Box(c.Key("status-dot")).Size(7, 7).Radius(3.5).Shrink(0).Background(dotColor).PassThrough()
				title := s.device + " · " + s.route
				if s.showTitleDetail && oscTitle != "" {
					title = oscTitle
				}
				oneLine(c, title, 12.5, p.ink).Bold()
				if s.showTitleDetail && transportTag != "" {
					oneLine(c, transportTag, 10.5, p.secondary).Shrink(0)
				}
			})
		})

		// Right: circular floating glass More menu button.
		moreBtn := floatingSurface(c, mobileButton(c.Key("terminal-more"), "终端更多操作", nil).
			Size(38, 38).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).KeepFocus(), 19)
		moreBtn.Menu(func(m *ui.Menu) {
			if m.Item("粘贴").Chosen() {
				if text := mygo.Clipboard.ReadText(); text != "" {
					snap := s.screen.Snapshot(0)
					s.sendBytes(s.input.EncodePaste(text, snap.BracketedPaste))
				}
			}
			if m.Item("复制全部输出").Chosen() {
				copyTextWithFeedback(c, "copy-terminal", s.screen.PlainText(), "已复制终端输出")
			}
			if m.Item("清屏").Chosen() {
				s.screen.ClearScrollbackAndScreen()
				s.scrollOffset = 0
				s.sendBytes([]byte{0x0c}) // Ctrl+L redraw prompt
			}
			m.Separator()
			if m.Item("放大字号").Chosen() {
				s.input.ZoomIn()
			}
			if m.Item("缩小字号").Chosen() {
				s.input.ZoomOut()
			}
			if m.Item("默认字号").Chosen() {
				s.input.ResetZoom()
			}
			m.Separator()
			if m.Item("向上翻页").Chosen() {
				snap := s.screen.Snapshot(s.scrollOffset)
				s.scrollOffset = min(snap.ScrollbackLen, s.scrollOffset+max(6, snap.Rows/2))
			}
			if m.Item("向下翻页").Chosen() {
				snap := s.screen.Snapshot(s.scrollOffset)
				s.scrollOffset = max(0, s.scrollOffset-max(6, snap.Rows/2))
			}
			m.Separator()
			if m.Item("重新连接").Chosen() {
				s.connect()
			}
			if m.Item("关闭终端").Chosen() {
				s.dismiss()
			}
		})
		moreBtn.Children(func() {
			ui.Icon(c, moreSymbol).Size(17, 17).TextColor(p.ink).PassThrough()
		})
	})
}

func (s *mobileTerminalSession) drawTerminalScreen(c *ui.Context, snap terminalvt.Snapshot, dark bool, termBG ui.Color) {
	fontSize := s.input.FontSize
	if fontSize <= 0 {
		fontSize = mobileclient.DefaultMobileTerminalFontSize
	}
	lineH := fontSize * 1.38
	font := s.app.codeFont()
	cursorBG := ui.Hex("#252525")
	if dark {
		cursorBG = ui.Hex("#e4e4e7")
	}

	ui.Column(c.Key("vt-rows")).Fill().Children(func() {
		for rowIdx, row := range snap.VisibleRows {
			r := ui.Row(c.Key(rowIdx)).FillWidth().Height(lineH).AlignItems(ui.Center).Clip()
			r.Children(func() {
				colOffset := 0
				if len(row.Spans) == 0 && !(snap.CursorVisible && snap.CursorRow == rowIdx) {
					return
				}
				for spanIdx, span := range row.Spans {
					fgR, fgG, fgB, _ := span.Style.FG.ResolveRGB(dark, true)
					bgR, bgG, bgB, bgDefault := span.Style.BG.ResolveRGB(dark, false)
					if span.Style.Inverse {
						fgR, fgG, fgB, bgR, bgG, bgB = bgR, bgG, bgB, fgR, fgG, fgB
						bgDefault = false
					}
					fgColor := ui.RGB(fgR, fgG, fgB)
					if span.Style.Dim {
						fgColor = fgColor.Alpha(0.62)
					}
					t := ui.Text(c.Key(spanIdx), span.Text).Font(font).FontSize(fontSize).
						TextColor(fgColor).Shrink(0)
					if !bgDefault {
						t.Background(ui.RGB(bgR, bgG, bgB))
					}
					if span.Style.Bold {
						t.Bold()
					}
					if span.Style.Italic {
						t.Italic()
					}
					if span.Style.Underline {
						t.Underline()
					}
					if span.Style.Strike {
						t.Strikethrough()
					}
					colOffset += span.Cols
				}
				// Draw live cursor block at cursor column when on this row.
				if snap.CursorVisible && snap.CursorRow == rowIdx {
					padCols := max(0, snap.CursorCol-colOffset)
					if padCols > 0 {
						ui.Box(c.Key("cursor-gap")).Width(float32(padCols) * fontSize * 0.61).Height(lineH)
					}
					ui.Box(c.Key("cursor-block")).Width(max(2, fontSize*0.58)).Height(fontSize * 1.15).
						Radius(1.5).Background(cursorBG.Alpha(0.82))
				}
			})
		}
	})
	_ = termBG
}

func (s *mobileTerminalSession) drawStatusBanner(c *ui.Context, phase mobileTerminalPhase, errMsg string, exitCode int) {
	p := palette(c)
	ui.Row(c.Key("terminal-status-banner")).FillWidth().Padding(4, 12, 6).Children(func() {
		banner := floatingSurface(c, ui.Row(c.Key("banner-card")).FillWidth().Padding(8, 12).
			AlignItems(ui.Center).Gap(10), 12)
		banner.Children(func() {
			switch phase {
			case mobileTerminalConnecting:
				oneLine(c, "正在建立远程 PTY 连接…", 12.5, p.secondary).Grow(1)
			case mobileTerminalExited:
				oneLine(c, fmt.Sprintf("终端会话已退出（退出码 %d）", exitCode), 12.5, p.ink).Grow(1)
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

func (s *mobileTerminalSession) drawSystemIMEDock(c *ui.Context, snap terminalvt.Snapshot, bottomSafe float32) {
	p := palette(c)
	dockBottom := max(float32(4), bottomSafe)

	// Heeler-style native system IME capture: unobtrusive when idle, reveals a
	// crisp floating composition bar only while Pinyin/IME preedit is active.
	imeRow := ui.Row(c.Key("ime-capture-row")).FillWidth().Padding(0, 12, 0).AlignItems(ui.Center)
	var composing bool
	imeRow.Children(func() {
		field := ui.TextInputBase(c.Key("terminal-ime-input"), &s.imeBuffer).
			Label("终端键盘输入").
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
				if s.imeBuffer != "" {
					committed := s.imeBuffer
					s.imeBuffer = ""
					s.sendBytes(s.input.EncodeText(committed))
				}
			})

		composing = field.Composing()
		if s.imeBuffer != "" && !composing {
			committed := s.imeBuffer
			s.imeBuffer = ""
			s.sendBytes(s.input.EncodeText(committed))
		}
		if composing {
			field.Height(30).Padding(4, 10).Radius(8).Background(p.floating).Border(1, p.floatingEdge)
		} else {
			// Keep the native input live for iOS IME without taking visual space.
			field.Height(1).Opacity(0.01)
		}
		if s.focusRequested {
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

	// Collapsible shortcut bar pinned above the iOS keyboard (all .KeepFocus()).
	if s.input.ShortcutsCollapsed {
		ui.Row(c.Key("collapsed-shortcut-row")).FillWidth().Justify(ui.End).
			Padding(2, 12, dockBottom+4).Gap(6).Children(func() {
			floatingSurface(c, mobileButton(c.Key("expand-shortcuts"), "展开快捷栏", func() {
				s.input.ToggleShortcuts()
			}).KeepFocus().Padding(6, 12).AlignItems(ui.Center).Gap(5), 16).Children(func() {
				ui.Icon(c, keyboardSymbol).Size(14, 14).TextColor(p.ink).PassThrough()
				oneLine(c, "快捷栏", 11.5, p.ink)
			})
		})
		return
	}

	bar := ui.Row(c.Key("shortcut-bar")).FillWidth().Background(p.panel).
		BorderWidth(1, 0, 0, 0).BorderColor(p.line).Padding(6, 8, dockBottom+6).AlignItems(ui.Center).Gap(6)
	bar.Children(func() {
		// Mode switch button: System IME <-> 6-row Keys keyboard.
		s.shortcutPill(c.Key("mode-keys"), "Keys", false, func() {
			s.input.ToggleMode()
			s.blurRequested = true
		})

		// Horizontally scrollable shortcut strip.
		ui.ScrollHorizontal(c.Key("shortcut-strip")).Grow(1).Basis(0).MinWidth(0).Scrollbars(false).Children(func() {
			ui.Row(c.Key("shortcut-keys")).AlignItems(ui.Center).Gap(5).Children(func() {
				s.shortcutPill(c.Key("k-esc"), "Esc", false, func() {
					s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEsc, snap.AppCursor))
				})
				s.shortcutPill(c.Key("k-tab"), "Tab", false, func() {
					s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyTab, snap.AppCursor))
				})
				s.shortcutPill(c.Key("k-ctrl"), "Ctrl", s.input.CtrlLatched, func() {
					s.input.ToggleCtrl()
				})
				s.shortcutPill(c.Key("k-alt"), "Alt", s.input.AltLatched, func() {
					s.input.ToggleAlt()
				})
				s.shortcutPill(c.Key("k-up"), "↑", false, func() {
					s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyUp, snap.AppCursor))
				})
				s.shortcutPill(c.Key("k-down"), "↓", false, func() {
					s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDown, snap.AppCursor))
				})
				s.shortcutPill(c.Key("k-left"), "←", false, func() {
					s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyLeft, snap.AppCursor))
				})
				s.shortcutPill(c.Key("k-right"), "→", false, func() {
					s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyRight, snap.AppCursor))
				})
				s.shortcutPill(c.Key("k-ctrlc"), "^C", false, func() {
					s.sendBytes([]byte{0x03})
				})
				s.shortcutPill(c.Key("k-pipe"), "|", false, func() {
					s.sendBytes(s.input.EncodeText("|"))
				})
				s.shortcutPill(c.Key("k-slash"), "/", false, func() {
					s.sendBytes(s.input.EncodeText("/"))
				})
				s.shortcutPill(c.Key("k-dash"), "-", false, func() {
					s.sendBytes(s.input.EncodeText("-"))
				})
				s.shortcutPill(c.Key("k-tilde"), "~", false, func() {
					s.sendBytes(s.input.EncodeText("~"))
				})
			})
		})

		// Collapse shortcut bar button.
		s.shortcutPill(c.Key("collapse-shortcuts"), "⌄", false, func() {
			s.input.ToggleShortcuts()
		})
	})
}

func (s *mobileTerminalSession) shortcutPill(c *ui.Context, title string, active bool, onClick func()) {
	p := palette(c)
	bg := p.inset
	ink := p.ink
	if active {
		bg = p.ink
		ink = p.canvas
	}
	btn := mobileButton(c, title, onClick).KeepFocus().MinHeight(32).MinWidth(34).
		Padding(0, 9).Radius(8).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
	btn.Children(func() {
		oneLine(c, title, 12, ink).Bold()
	})
}

func (s *mobileTerminalSession) drawKeysKeyboard(c *ui.Context, snap terminalvt.Snapshot, bottomSafe float32) {
	p := palette(c)
	kb := ui.Column(c.Key("keys-keyboard")).FillWidth().Background(p.panel).
		BorderWidth(1, 0, 0, 0).BorderColor(p.line).Padding(6, 5, max(float32(10), bottomSafe+4)).Gap(5)
	kb.Children(func() {
		// Row 1: Toolbar (System IME switch + Esc, Tab, Ctrl, Alt, Home, End, PgUp, PgDn).
		ui.Row(c.Key("kb-row-1")).FillWidth().Gap(4).Children(func() {
			s.keyCap(c.Key("to-ime"), "中文/IME", 1.7, true, func() {
				s.input.ToggleMode()
				s.focusRequested = true
			})
			s.keyCap(c.Key("esc"), "Esc", 1, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEsc, snap.AppCursor)) })
			s.keyCap(c.Key("tab"), "Tab", 1, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyTab, snap.AppCursor)) })
			s.keyCap(c.Key("ctrl"), "Ctrl", 1.1, s.input.CtrlLatched, func() { s.input.ToggleCtrl() })
			s.keyCap(c.Key("alt"), "Alt", 1, s.input.AltLatched, func() { s.input.ToggleAlt() })
			s.keyCap(c.Key("home"), "Home", 1.1, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyHome, snap.AppCursor)) })
			s.keyCap(c.Key("end"), "End", 1, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnd, snap.AppCursor)) })
		})

		// Row 2: Numbers & punctuation + Backspace.
		s.drawRuneRow(c.Key("kb-row-2"), [][2]string{
			{"`", "~"}, {"1", "!"}, {"2", "@"}, {"3", "#"}, {"4", "$"}, {"5", "%"},
			{"6", "^"}, {"7", "&"}, {"8", "*"}, {"9", "("}, {"0", ")"}, {"-", "_"}, {"=", "+"},
		}, func() {
			s.keyCap(c.Key("bs"), "⌫", 1.4, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyBackspace, snap.AppCursor)) })
		})

		// Row 3: QWERTY + brackets.
		s.drawRuneRow(c.Key("kb-row-3"), [][2]string{
			{"q", "Q"}, {"w", "W"}, {"e", "E"}, {"r", "R"}, {"t", "T"}, {"y", "Y"},
			{"u", "U"}, {"i", "I"}, {"o", "O"}, {"p", "P"}, {"[", "{"}, {"]", "}"}, {"\\", "|"},
		}, nil)

		// Row 4: ASDF + Enter.
		s.drawRuneRow(c.Key("kb-row-4"), [][2]string{
			{"a", "A"}, {"s", "S"}, {"d", "D"}, {"f", "F"}, {"g", "G"}, {"h", "H"},
			{"j", "J"}, {"k", "K"}, {"l", "L"}, {";", ":"}, {"'", "\""},
		}, func() {
			s.keyCap(c.Key("ret"), "⏎", 1.7, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnter, snap.AppCursor)) })
		})

		// Row 5: Shift + ZXCV + Up arrow.
		ui.Row(c.Key("kb-row-5")).FillWidth().Gap(3.5).Children(func() {
			s.keyCap(c.Key("shift"), "⇧", 1.3, s.input.ShiftLatched, func() { s.input.ToggleShift() })
			for _, pair := range [][2]string{
				{"z", "Z"}, {"x", "X"}, {"c", "C"}, {"v", "V"}, {"b", "B"},
				{"n", "N"}, {"m", "M"}, {",", "<"}, {".", ">"}, {"/", "?"},
			} {
				lower, shifted := pair[0], pair[1]
				shown := lower
				if s.input.ShiftLatched {
					shown = shifted
				}
				s.keyCap(c.Key(lower), shown, 1, false, func() {
					s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
				})
			}
			s.keyCap(c.Key("up"), "↑", 1.2, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyUp, snap.AppCursor)) })
		})

		// Row 6: Quick signals + Space + Left/Down/Right arrows.
		ui.Row(c.Key("kb-row-6")).FillWidth().Gap(4).Children(func() {
			s.keyCap(c.Key("ctrl-c"), "^C", 1.3, false, func() { s.sendBytes([]byte{0x03}) })
			s.keyCap(c.Key("ctrl-d"), "^D", 1.3, false, func() { s.sendBytes([]byte{0x04}) })
			s.keyCap(c.Key("space"), "Space", 4.0, false, func() { s.sendBytes(s.input.EncodeText(" ")) })
			s.keyCap(c.Key("left"), "←", 1.2, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyLeft, snap.AppCursor)) })
			s.keyCap(c.Key("down"), "↓", 1.2, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDown, snap.AppCursor)) })
			s.keyCap(c.Key("right"), "→", 1.2, false, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyRight, snap.AppCursor)) })
		})
	})
}

func (s *mobileTerminalSession) drawRuneRow(c *ui.Context, pairs [][2]string, trailing func()) {
	ui.Row(c).FillWidth().Gap(3.5).Children(func() {
		for _, pair := range pairs {
			lower, shifted := pair[0], pair[1]
			shown := lower
			if s.input.ShiftLatched {
				shown = shifted
			}
			s.keyCap(c.Key(lower), shown, 1, false, func() {
				s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
			})
		}
		if trailing != nil {
			trailing()
		}
	})
}

func (s *mobileTerminalSession) keyCap(c *ui.Context, label string, weight float32, active bool, onClick func()) {
	p := palette(c)
	bg := p.inset
	ink := p.ink
	if active {
		bg = p.ink
		ink = p.canvas
	}
	btn := mobileButton(c, label, onClick).KeepFocus().Grow(weight).Basis(0).MinWidth(0).Height(36).
		Radius(7).Background(bg).AlignItems(ui.Center).Justify(ui.Center)
	btn.Children(func() {
		oneLine(c, label, 12.5, ink)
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
