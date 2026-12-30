//go:build ios || android

package main

import (
	"fmt"
	"hash/fnv"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type mobileCompNoticeSnap struct {
	message string
	unknown bool
}

type mobileStopSnap struct {
	errMsg  string
	problem string
	prog    bool
}

type mobileTranscriptRuntime struct {
	prefetch           transcriptPrefetch
	submission         mobileSubmissionProgress
	firstSweepStart    time.Time
	firstStatus        mobileProgressStatus
	steer              steerFooterHandoff
	tail               replyTail
	readVisit          [3]string
	activityCaptions   map[string]*mobileActivityCaption
	dockEl             ui.Element
	emergingFade       bool
	emergingAnim       *ui.Animated
	historyEditorFit   [2]float32
	stopMeasuredH      map[string]float32
	compNoticeSnap     mobileCompNoticeSnap
	stopSnap           mobileStopSnap
	attachErrSnap      string
	historyFrameStop   func()
	historyAfterCancel func()
	sendAfterCancel    func()
}

func (rt *mobileTranscriptRuntime) stopTimers() {
	if rt == nil {
		return
	}
	if rt.historyFrameStop != nil {
		rt.historyFrameStop()
		rt.historyFrameStop = nil
	}
	if rt.historyAfterCancel != nil {
		rt.historyAfterCancel()
		rt.historyAfterCancel = nil
	}
	if rt.sendAfterCancel != nil {
		rt.sendAfterCancel()
		rt.sendAfterCancel = nil
	}
}

func (a *mobileApp) transcriptRuntimeFor(key string) *mobileTranscriptRuntime {
	if a.transcriptRuntime == nil {
		a.transcriptRuntime = make(map[string]*mobileTranscriptRuntime)
	}
	rt := a.transcriptRuntime[key]
	if rt == nil {
		rt = &mobileTranscriptRuntime{}
		a.transcriptRuntime[key] = rt
	}
	return rt
}

func (rt *mobileTranscriptRuntime) activityCaption(turnID string) *mobileActivityCaption {
	if rt.activityCaptions == nil {
		rt.activityCaptions = make(map[string]*mobileActivityCaption)
	}
	cap := rt.activityCaptions[turnID]
	if cap == nil {
		cap = &mobileActivityCaption{}
		rt.activityCaptions[turnID] = cap
	}
	return cap
}

func (a *mobileApp) homeView() {
	c := ui.Current()
	a.capturePost()
	sig := a.signals()
	p := mobilePalette
	root := c.Root()
	root.Style(style.Dynamic(func() style.Attr {
		sig.padLayoutRev.Get()
		if a.wide {
			if runtime.GOOS == "android" {
				return style.Background(p.panel)
			}
			return style.Of(
				style.Background(p.panel),
				style.BorderWidth(style.Pad(0, 1, 0, 0).Logical()),
				style.BorderColor(p.line),
			)
		}
		return style.Background(p.canvas)
	}))
	searching := func() bool {
		sig.sessionsRev.Get()
		return a.searching
	}
	progress := ui.AnimateTo(func() float32 {
		if searching() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 230 * time.Millisecond, Ease: ui.EaseOut})

	// Both panes share the root content area, including the native safe-area insets.
	ui.Column().Key("home-panes").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Key("session-browser").Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Opacity(func() float32 { return 1 - progress.Get() }),
		).IgnoreInput(searching).AccessHidden(searching).Children(func() {
			landscape := func() bool {
				sig.padLayoutRev.Get()
				return sig.wide.Get() && a.padLandscape
			}
			ui.Show(landscape, a.landscapeSidebar, a.sessionList)
			ui.Show(sig.wide.Get, func() {
				a.homeComposeBounds = ui.Rect{}
				ui.DynamicOn(landscape, func(bool) { a.padSidebarBar() })
			}, func() {
				ui.Dynamic(func() {
					sig.sessionsRev.Get()
					sig.devicesRev.Get()
					sig.requestsRev.Get()
					sig.padLayoutRev.Get()
					if a.prominentCompose {
						a.homeComposeBounds = ui.Rect{}
						return
					}
					noDevice := !a.hasSavedDevices() && !a.preview
					size := mobileTapSize()
					button := iconButton("新建会话", composeSymbol, toolbarIconSize, func() {
						if noDevice {
							a.openPair(a.home, mobileclient.Endpoint{})
							return
						}
						a.openDraft(a.home)
					}).Key("compose-fab").Style(
						style.Position(style.Absolute), style.Width(size), style.Height(size),
						style.Right(16), style.Bottom(12),
					).Disabled(noDevice)
					fab := floatingSurface(button, size/2)
					fab.DrawOver(func(_ *ui.Painter, bounds ui.Rect) { a.homeComposeBounds = bounds })
				})
			})
		})
		ui.Show(func() bool { return searching() || progress.Get() > 0 }, func() {
			ui.Column().Key("session-search-pane").Style(
				style.Position(style.Absolute), style.Top(mobileHeaderSize()+6),
				style.Left(0), style.Right(0), style.Bottom(0),
				style.Opacity(progress.Get),
			).IgnoreInput(func() bool { return !searching() }).AccessHidden(func() bool { return !searching() }).Children(func() {
				ui.Dynamic(func() {
					sig.sessionsRev.Get()
					sig.devicesRev.Get()
					a.inlineSearch.signal().Get()
					if a.searching {
						a.inlineSearch.update(a, a.home)
					}
					a.sessionSearchResults()
				})
			})
		})
	})
}

// MyGo restores focus by tree position as a window rebuilds. On Android
// this can reopen the IME on another session, even after system Back.
func (a *mobileApp) watchConversationFocus() {
	if runtime.GOOS != "android" {
		return
	}
	sig := a.signals()
	ui.Watch(func() app.SessionLocation {
		return app.SessionLocation{DeviceID: sig.focusedDeviceID.Get(), SessionID: sig.activeSessionID.Get()}
	}, func(next, prev app.SessionLocation) {
		if prev.SessionID != "" && next.SessionID != "" {
			ui.Current().Root().Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
}

func (a *mobileApp) detailView() {
	sig := a.signals()
	p := mobilePalette
	ui.Show(sig.wide.Get, func() {
		a.padDetailView()
	}, func() {
		ui.Dynamic(func() {
			sig.detailRev.Get()
			sig.queueRev.Get()
			left := a.focusDevice()
			a.detailQueueMenu.drawQueues(left, a.detail)
		})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
				label("选择会话", 16, p.secondary)
			})
		})
	})
}

func splitColumn(visible func() bool, render func()) {
	c := ui.Current()
	weight := ui.AnimateTo(func() float32 {
		if visible() {
			return 1
		}
		return 0
	}, mobileLayoutMotion)
	effWeight := func() float32 {
		if ui.Untrack(c.Preferences).ReduceMotion {
			if visible() {
				return 1
			}
			return 0
		}
		return weight.Get()
	}
	pane := ui.Column().Style(
		style.Basis(0), style.MinWidth(0), style.Height(style.Percent(100)), style.Overflow(style.Clip),
		style.Grow(effWeight),
		style.Exit(style.Collapse(true), style.Opacity(1)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
			Colors:    true,
		}),
	).Disabled(func() bool { return !visible() })
	pane.Children(func() {
		ui.Show(func() bool { return effWeight() > 0 }, render)
	})
}

func (a *mobileApp) conversation(parent *mygo.Window, split bool) {
	c := ui.Current()
	sig := a.signals()
	p := mobilePalette
	c.Root().Style(style.Background(p.canvas))
	rightOwnsShortcut := func() bool {
		rightVisible := split && a.review == nil && (a.parallelDevice != nil || a.parallel != "")
		return rightVisible && a.parallelFindEl.Valid() && a.parallelFindEl.FocusWithin()
	}
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if rightOwnsShortcut() {
			return
		}
		if s := a.session(); s.ID != "" {
			a.openConversationFind(parent, s, false)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyG, func() {
		if rightOwnsShortcut() {
			return
		}
		if f := *a.findSlot(false); f != nil {
			f.step(a, 1)
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyG, func() {
		if rightOwnsShortcut() {
			return
		}
		if f := *a.findSlot(false); f != nil {
			f.step(a, -1)
		}
	})
	type convShellKey struct {
		sid            string
		opening        bool
		archived       bool
		initialCaption string
		covered        bool
	}
	ui.Watch(func() uint64 {
		return sig.detailRev.Get() + sig.findRev.Get() + sig.overlayRev.Get()
	}, func(_, _ uint64) {
		if !split && a.openingSessionID() == "" && a.takeFindShortcut(parent) {
			a.openConversationFind(parent, a.session(), false)
		}
	})
	shellKey := func() convShellKey {
		sig.detailRev.Get()
		sig.activeSessionID.Get()
		sig.overlayRev.Get()
		if id := a.openingSessionID(); id != "" {
			return convShellKey{opening: true, sid: id}
		}
		s := a.session()
		detail := a.model.Details[s.ID]
		initial := a.initialSubmissionDetail(parent, c.Now(), s, &detail)
		covered := parent != nil && parent == a.detail && a.draftPage != nil &&
			s.ID != "" && s.ID == a.promotedDraftSession
		archived := s.Archived || a.workspace(s.WorkspaceID).Archived
		return convShellKey{
			sid:            s.ID,
			archived:       archived,
			initialCaption: initial.caption,
			covered:        covered,
		}
	}
	ui.DynamicOn(shellKey, func(sk convShellKey) {
		if sk.opening {
			a.openingConversation(sk.sid, split)
			return
		}
		if sk.sid != "" && a.sessionLoadingTarget == sk.sid {
			a.sessionLoadingTarget = ""
		}
		s := a.session()
		detail := a.model.Details[s.ID]
		initial := a.initialSubmissionDetail(parent, c.Now(), s, &detail)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas)).AccessHidden(sk.covered).Children(func() {
			if split {
				ui.Dynamic(func() {
					sig.headerRev.Get()
					sig.padLayoutRev.Get()
					sig.devicesRev.Get()
					sig.requestsRev.Get()
					sig.detailRev.Get()
					cur := a.session()
					a.conversationHeader(cur.Title, a.conversationHeaderScope(cur),
						func() {
							if a.landscapePad() {
								a.showPadDevice()
							} else {
								a.openDevice(parent)
							}
						}, func() { a.openActivity(parent, cur.ID) })
				})
			}
			find := a.resolveConversationFind(parent, s, detail, false, func(ui.Modifiers, ui.Key) bool { return false })
			var draft *mobileDraftEditor
			if (initial.caption == "" || s.ID != "") && !s.Archived && !a.workspace(s.WorkspaceID).Archived {
				draft = a.bindDraftEditor(a.draftTarget())
			}
			ui.Box().Key("conversation-stage").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
				a.conversationBody(parent, s, detail, find, draft, false, initial)
				a.conversationTopOverlay(parent, s, detail, find, false, true, true)
				ui.Dynamic(func() {
					sig.detailRev.Get()
					sig.devicesRev.Get()
					sig.overlayRev.Get()
					if release := a.previewReleaseReceipt; a.preview && release != nil {
						action("确认测试回执", release).Key("preview-release-receipt").
							Style(style.Position(style.Absolute), style.Top(2), style.Right(16), style.ZIndex(3), style.Background(p.panel)).KeepFocus()
					}
				})
			})
		})
	})
}

func (a *mobileApp) conversationHeader(title, scope string, device, activity func()) {
	p := mobilePalette
	root := a.splitRoot()
	inspectorOpen := root.padInspectorOpen || a.currentSplitReview().state != nil
	padTopBar("conversation-header", func() {
		root.padHeaderButton("切换侧栏", panelSymbol, func() { a.callUIKit("toggleSidebar", nil, nil) })
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
			oneLine(title, conversationTitle, p.ink).Key("conversation-title").Style(style.FontWeight(650), style.Grow(1), style.Shrink(1)).
				ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
			if scope == "" {
				return
			}
			var row ui.Element
			if device != nil {
				row = ui.ButtonBase().Key("conversation-scope").Style(style.MinHeight(mobileTapSize())).
					Role(ui.RoleButton).Label("打开设备详情").Value(scope).OnClick(device)
			} else {
				row = ui.Row().Key("conversation-scope")
			}
			row.Style(
				style.MinWidth(0), style.MaxWidth(style.Percent(48)),
				style.Align(style.Center), style.Justify(style.End), style.Shrink(1),
			).Children(func() {
				ui.Row().Style(style.MinWidth(0), style.Align(style.Baseline), style.Gap(4)).PassThrough(true).Children(func() {
					_, glyph := mobileDeviceIcon(a.splitRoot().savedDevice(a.endpoint.DeviceID).Icon)
					transcriptSymbol(glyph, scope, mobileStatusFont(captionTextSize), 11, p.secondary)
					oneLine(scope, captionTextSize, p.secondary).Style(style.Shrink(1))
				})
			})
		})
		if activity != nil {
			sid := a.model.SessionID
			if root.landscapePad() {
				root.padHeaderButton("并排查看会话", padParallelSymbol, func() { a.openParallelPicker(root.detail, sid) })
			}
			activeWorks, pendingCount := a.sessionActivityCounts(sid)
			inspSlot := ui.Box().Key("inspector-toggle-slot").Style(style.NoShrink(true))
			inspSlot.Children(func() {
				btn := root.padHeaderButton("切换检查器", filesSymbol, func() { root.togglePadInspector() }).
					Key("inspector-toggle").AccessSelected(inspectorOpen)
				if inspectorOpen {
					if root.landscapePad() {
						btn.Style(style.Radius(12))
					}
					btn.Style(style.Background(p.selected))
				}
				if pendingCount > 0 || activeWorks > 0 {
					dotColor := p.active
					if pendingCount > 0 {
						dotColor = p.warning
					}
					ui.Box().Key("inspector-badge").Style(style.Position(style.Absolute), style.Top(6), style.Right(6), style.Width(8), style.Height(8), style.Radius(4), style.Background(dotColor)).PassThrough(true)
				}
			})
			root.padHeaderButton("会话活动", moreSymbol, activity).Key("session-activity")
		}
	})
}

func (a *mobileApp) sessionActivityCounts(sid string) (activeWorks, pendingRequests int) {
	if sid == "" {
		return 0, 0
	}
	for _, req := range a.model.Snapshot.PendingRequests {
		if req.SessionID == sid && req.WorkID != "" && pendingRequest(req) {
			pendingRequests++
		}
	}
	for _, work := range a.model.Details[sid].Works {
		if work.Active() {
			activeWorks++
		}
	}
	return activeWorks, pendingRequests
}

const dockHeightPercent = 92

func (a *mobileApp) conversationBody(parent *mygo.Window, session domain.Session, detail domain.SessionDetail,
	find *mobileConversationFind, draft *mobileDraftEditor, right bool, initial firstSubmissionView) {
	// The transcript and queue share the ordinary draft's motion even when
	// reopening a conversation in the middle of a saved edit. Don't sync the
	// queued text into that document.
	if draft != nil && draft.target.queueEdit != "" {
		target := draft.target
		target.queueEdit = ""
		draft = a.draftEditorSlot(target)
	}
	a.prefetchMobileSessionArtideckMeta(session, detail.Items)
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
		// When the IME or a growing draft leaves too little space for all
		// panels, keep the input controls visible. Panels remain scrollable.
		dock := ui.ScrollView().Key("conversation-dock").FollowEnd().Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
			style.MaxHeight(style.Percent(dockHeightPercent)), style.ZIndex(1),
		).PassThrough(true)
		latest := a.renderTranscript(parent, session, detail, !right, find, nil, draft, dock, initial)
		// The transcript is outside the dock's scroll clip. Dim just this pane.
		voice := newComposerDictation(a, parent)
		if voice != nil {
			voice.backdrop()
		}
		dock.Children(func() {
			sig := a.signals()
			liveSession := func() (domain.Session, domain.SessionDetail) {
				curSession := session
				curDetail := detail
				if curSession.ID != "" && a.model != nil {
					if s := a.sessionByID(curSession.ID); s.ID != "" {
						curSession = s
					}
					if d, ok := a.model.Details[curSession.ID]; ok {
						curDetail = d
					}
				}
				return curSession, curDetail
			}
			ui.Dynamic(func() {
				sig.detailRev.Get()
				sig.devicesRev.Get()
				sig.composerRev.Get()
				a.transcriptRev(session.ID).Get()
				curSession, _ := liveSession()
				a.historyStatus(parent, curSession)
			})
			type conversationDockMode uint8
			const (
				conversationDockNone conversationDockMode = iota
				conversationDockFirstSubmission
				conversationDockArchived
				conversationDockImportFooter
				conversationDockComposer
			)
			type conversationDockKey struct {
				mode      conversationDockMode
				sessionID string
				draftKey  string
			}
			dockKeyFn := func() conversationDockKey {
				sig.detailRev.Get()
				sig.devicesRev.Get()
				sig.sessionsRev.Get()
				a.transcriptRev(session.ID).Get()
				curSession, curDetail := liveSession()
				if initial.caption != "" && draft == nil {
					if curSession.ID == "" && a.firstSubmissionVisible(parent) {
						return conversationDockKey{mode: conversationDockFirstSubmission}
					}
					return conversationDockKey{mode: conversationDockNone}
				}
				if workspace := a.workspace(curSession.WorkspaceID); workspace.Archived || curSession.Archived {
					return conversationDockKey{mode: conversationDockArchived, sessionID: curSession.ID}
				}
				if a.hasImportedHistoryFooter(curSession, curDetail) {
					return conversationDockKey{mode: conversationDockImportFooter, sessionID: curSession.ID}
				}
				if draft == nil {
					return conversationDockKey{mode: conversationDockNone}
				}
				return conversationDockKey{
					mode:      conversationDockComposer,
					sessionID: curSession.ID,
					draftKey:  draft.target.key,
				}
			}
			ui.DynamicOn(dockKeyFn, func(k conversationDockKey) {
				curSession, _ := liveSession()
				switch k.mode {
				case conversationDockFirstSubmission:
					// The submitted input is already in the transcript. Keep the
					// read-only dock separate from the pending home draft.
					if a.firstSubmissionEditor == nil {
						a.firstSubmissionEditor = &mobileDraftEditor{
							Doc: richtext.NewDocument(richtext.NewText("")),
						}
					}
					editor := a.firstSubmissionEditor
					editor.model = a.model
					editor.target = mobileDraftTarget{workspace: a.model.WorkspaceID}
					a.drawComposer(parent, curSession, editor, false, right)
				case conversationDockArchived:
					ui.Dynamic(func() {
						sig.detailRev.Get()
						sig.devicesRev.Get()
						sig.sessionsRev.Get()
						s, _ := liveSession()
						a.archivedConversationFooter(parent, s, a.workspace(s.WorkspaceID))
					})
				case conversationDockImportFooter:
					ui.Dynamic(func() {
						sig.detailRev.Get()
						sig.devicesRev.Get()
						sig.sessionsRev.Get()
						a.transcriptRev(session.ID).Get()
						s, d := liveSession()
						a.importedHistoryFooter(parent, s, d)
					})
				case conversationDockComposer:
					composerFrame := ui.Column().Key("composer-find-yield:" + k.sessionID).Style(style.Width(style.Fill))
					visible := func() bool {
						sig.findRev.Get()
						s, _ := liveSession()
						cur := *a.findSlot(right)
						return cur == nil || !cur.matchesScope(a, parent, s)
					}
					// Only animate and clip this wrapper when yielding to search. The
					// dock already drives its own height and casts a shadow below it.
					initiallyVisible := ui.Untrack(visible)
					yielding := ui.NewSignal(!initiallyVisible)
					ui.Watch(visible, func(shown, _ bool) {
						if !shown {
							yielding.Set(true)
						}
					})
					composerFrame.Style(style.Overflow(func() style.OverflowMode {
						if yielding.Get() {
							return style.Clip
						}
						return style.Visible
					}))
					animation := ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut}
					height := conversationui.AnimatedContentHeightWith(composerFrame, visible, initiallyVisible, func() *ui.Animation {
						if yielding.Get() && !voice.showing() {
							return &animation
						}
						return nil
					}, func() {
						a.drawComposerWithHeader(parent, curSession, draft, false, right, nil, voice)
					})
					ui.Watch(func() bool { return visible() && !height.Pending() }, func(settled, _ bool) {
						if settled {
							yielding.Set(false)
						}
					})
				}
			})
		})
		if latest != nil {
			latest()
		}
	})
}

type mobileTranscriptMode uint8

const (
	mobileTranscriptReady mobileTranscriptMode = iota
	mobileTranscriptJump
	mobileTranscriptEntryLoading
	mobileTranscriptEmpty
)

type mobileTranscriptSnap struct {
	find                *mobileConversationFind
	mode                mobileTranscriptMode
	jumpErr             string
	session             domain.Session
	detail              domain.SessionDetail
	warningItem         string
	detachedEdit        bool
	stop                *mobileSessionStop
	timeline            *mobileToolTimeline
	compaction          *mobileCompaction
	older, newer        bool
	historyPreview      bool
	recovering          bool
	emerging            bool
	reduceMotion        bool
	historyVisual       *mobileHistoryVisual
	historyPose         conversationui.HistoryExitFrame
	presentConnected    bool
	items               []domain.Item
	transcript          []mobileclient.TranscriptRow
	groups              map[int]mobileclient.ToolGroup
	liveCompaction      string
	questionStatuses    map[string]string
	submissionCaption   string
	turns               map[string]domain.Turn
	workTurn            domain.Turn
	workCaption         string
	workStart           *time.Time
	workLive            bool
	toolsShowProgress   bool
	liveReasoning       string
	liveSweepStart      time.Time
	progressRow         int
	keepSteerProgress   bool
	offset              int
	target              string
	reveal              bool
	displayRows         []mobileTranscriptDisplayRow
	baseToDisplay       []int
	sendMotion          *mobileSendScroll
	skipAnchor          func(int) bool
	rowKeyAt            func(int) any
	rowArrival          map[any]float32
	foldedHandoffFooter int
	foldedHandoffRem    float32
	wasFollowingEnd     bool
	animateArrivals     bool
	canAnimate          bool
	canReadReply        bool
	lastReply           domain.Item
	startGap            float32
	endGap              float32
	userEditSource      domain.Session
	userEditBase        bool
	listItems           []mobileTranscriptItem
	rowHash             map[string]uint64
	rowIndex            map[string]int
	listBounds          func() ui.Rect
	current             func() bool
	latestCaption       string
	latestStart         *time.Time
	latestLive          bool
	latestPhase         time.Time
	historyNeedsFrame   bool
	footerStatus        mobileProgressStatus
}

func (a *mobileApp) renderTranscript(parent *mygo.Window, session domain.Session, detail domain.SessionDetail,
	interactive bool, find *mobileConversationFind, preview *archiveTranscript, draft *mobileDraftEditor, dock ui.Element, initial firstSubmissionView) func() {
	a.capturePost()
	c := ui.Current()
	p := mobilePalette
	sid := session.ID
	viewKey := sid
	if initial.key != "" {
		viewKey = initial.key
	}
	rightSlot := !interactive
	if initial.caption != "" {
		interactive = false
	}
	historyActions := interactive || preview != nil || parent != nil && parent == a.detail
	var state *mobileTranscriptList
	var rt *mobileTranscriptRuntime
	if preview != nil {
		rt = &preview.runtime
		if preview.list == nil {
			preview.list = newMobileTranscriptList()
		}
		state = preview.list
	} else {
		rt = a.transcriptRuntimeFor(viewKey)
		if first := a.newSessionSend; first != nil && viewKey == first.operation {
			state = &first.list
		} else {
			state = a.transcriptListFor(sid)
		}
	}
	ui.OnCleanup(rt.stopTimers)
	prefetch := &rt.prefetch
	tail := &rt.tail
	steer := &rt.steer
	tailTick := tail.ensureTick()
	var draftSendTick, draftQueueTick, initialSendTick *ui.Signal[uint64]
	if draft != nil {
		draftSendTick = draft.sendScroll.ensureTick()
		draftQueueTick = draft.queueMotion.rev()
	}
	if initial.motion != nil {
		initialSendTick = initial.motion.ensureTick()
	}
	var initTimeline *mobileToolTimeline
	if preview != nil {
		initTimeline = &preview.timeline
	} else {
		initTimeline = a.toolTimeline(session)
	}
	timelineTick := initTimeline.ensureTick()
	var processBase []ui.ListReveal
	processLoop := ui.OnFrame(func(f ui.Frame) bool {
		if !state.process.Advance(f.Now) {
			processBase = nil
			a.bump(a.transcriptRev(sid))
			return false
		}
		state.SetReveals(state.process.Reveal(processBase, f.Now))
		return true
	})
	processLoop.Stop()
	rowBounds := make(map[any]ui.Rect, 16)
	var frameSeq uint64
	var completion conversationui.ReplyHandoff
	// A live progress row and the settled receipt use different list keys.
	// Keep the turn while the last streamed characters catch up.
	var processAnswer string
	var liveFooterHeight float32
	var wasHistoryPreview bool

	computeSnap := func() *mobileTranscriptSnap {
		frameSeq++
		if preview == nil {
			_ = a.transcriptRev(sid).Get()
			if sid == "" {
				_ = a.signals().detailRev.Get()
			}
		}
		_ = a.signals().appearanceSig.Get()
		_ = tailTick.Get()
		_ = timelineTick.Get()
		if draftSendTick != nil {
			_ = draftSendTick.Get()
		}
		if draftQueueTick != nil {
			_ = draftQueueTick.Get()
		}
		if initialSendTick != nil {
			_ = initialSendTick.Get()
		}
		prefs := c.Preferences()
		reduceMotion := prefs.ReduceMotion
		textScale := prefs.TextScale

		curSession := session
		curDetail := detail
		if preview != nil && preview.page != nil {
			curDetail = *preview.page.Get()
		} else if preview == nil && initial.caption == "" && sid != "" && a.model != nil {
			if s := a.sessionByID(sid); s.ID != "" {
				curSession = s
			} else if d, ok := a.model.Details[sid]; ok && d.Session.ID != "" {
				curSession = d.Session
			}
			if d, ok := a.model.Details[sid]; ok {
				curDetail = d
			}
		}

		session := curSession
		detail := curDetail
		find := find
		if preview == nil {
			_ = a.signals().findRev.Get()
			if cur := *a.findSlot(rightSlot); cur != nil && cur.matchesScope(a, parent, session) {
				if cur.run == nil {
					cur.ctx = c
					cur.refresh(a, session.Revision, detail)
				}
				find = cur
			} else {
				find = nil
			}
		}
		var warningItem string
		if draft != nil && find == nil && preview == nil {
			_, warningItem = conversationui.ComposerWarning(detail, a.model.UsageLimitForSession(sid, c.Now()), a.model.Readiness.HarnessKind(session.HarnessID))
		}
		detachedEdit := historyActions && preview == nil && a.detachedHistoryEdit(sid).ItemID != ""
		var stop *mobileSessionStop
		var timeline *mobileToolTimeline
		var compaction *mobileCompaction
		if preview != nil {
			timeline, compaction = &preview.timeline, &preview.compaction
		} else {
			stop = a.sessionStop(session)
			detail = stop.transcript(detail)
			timeline, compaction = a.toolTimeline(session), a.compaction(session)
		}
		if timeline.tick != nil {
			_ = timeline.tick.Get()
		}
		if jump := a.historyJump; interactive && jump.session != "" && jump.session == sid && jump.thread == session.ThreadID && jump.center && (a.model.Connected || jump.workSource != nil) {
			if !jump.ready || jump.err != "" {
				return &mobileTranscriptSnap{
					mode:    mobileTranscriptJump,
					jumpErr: jump.err,
					session: session,
					detail:  detail,
				}
			}
		}
		workAnchor := ""
		if jump := a.historyJump; interactive && jump.session != "" && jump.session == sid && jump.thread == session.ThreadID && jump.workSource != nil && jump.ready {
			workAnchor = mobileclient.WorkSourceAnchor(detail, *jump.workSource)
			if workAnchor == "" {
				c.AddToast(ui.Toast{ID: "missing-work-source", Title: "该任务在会话中没有可定位的消息"})
				a.historyJump = transcriptJump{}
			}
		}
		older := detail.History != nil && detail.History.Older
		newer := detail.History != nil && detail.History.Newer
		recovering := a.connectionPresentation().recovering()
		var emerging bool
		if sid != "" && a.latestSessionEntry == sid && interactive && preview == nil {
			if !hasDisplayableLatestSessionHistory(detail, session) {
				return &mobileTranscriptSnap{
					mode:       mobileTranscriptEntryLoading,
					session:    session,
					detail:     detail,
					recovering: recovering,
				}
			}
			emerging = true
			a.latestSessionEntry = ""
		}
		var historyVisual *mobileHistoryVisual
		var historyPose conversationui.HistoryExitFrame
		var historyNeedsFrame bool
		if preview == nil {
			a.reduceConversationMotion = reduceMotion
			detail, historyVisual = a.historyVisualDetail(detail, sid)
			if historyVisual != nil {
				if historyVisual.started.IsZero() {
					historyVisual.started = c.Now()
				}
				historyPose = conversationui.HistoryExitAt(c.Now(), historyVisual.started, historyVisual.input.Restart, a.reduceConversationMotion)
				if !historyPose.Dispatch {
					historyNeedsFrame = true
				} else if !historyVisual.sent && historyVisual.dispatch != nil {
					dispatch := historyVisual.dispatch
					dispatch()
					// A fork can replace the session as soon as it is dispatched.
					// Finish painting this source frame with its suffix still faded.
					if historyVisual.input.Restart || !historyVisual.sent {
						detail, historyVisual = a.historyVisualDetail(detail, sid)
					}
				}
				if historyVisual != nil && historyVisual.confirmed {
					if historyVisual.confirmedAt.IsZero() {
						historyVisual.confirmedAt = c.Now()
					}
					if remaining := mobileHistoryRestartWait - c.Now().Sub(historyVisual.confirmedAt); remaining > 0 {
						if rt.historyAfterCancel != nil {
							rt.historyAfterCancel()
						}
						rt.historyAfterCancel = c.After(remaining, func() {
							rt.historyAfterCancel = nil
							a.bump(a.transcriptRev(sid))
						})
					} else {
						a.historyRequest(a.model.WorkKey(sid, "")).visual = nil
						historyVisual = nil
					}
				}
			}
		}
		reading := a.model.HistoryReads[sid]
		historyPreview := preview == nil && reading != nil && reading.Preview && reading.Pending
		// The first chunk and its prefix belong to one read. Don't animate
		// the prefix as newly arriving messages or reset tool disclosures.
		filledHistory := wasHistoryPreview && !historyPreview
		wasHistoryPreview = historyPreview
		reopening := preview == nil && a.model.FoldToolHistory[sid]
		// Another sync can run before layout. Reset only the growth baseline,
		// keeping the visible row if the reader has already scrolled away.
		if (reopening || filledHistory) && state.el != nil {
			state.el.ResetFollowBaseline()
		}
		if reopening && (detail.HasLoadedHistory() || len(detail.Items) > 0) {
			delete(a.model.FoldToolHistory, sid)
			timeline.ResetDisclosures()
			clear(timeline.lastOpen)
			clear(timeline.bodies)
			clear(timeline.motions)
			clear(timeline.morphs)
			clear(timeline.foldedHandoff)
			clear(timeline.keepStatus)
			timeline.projection = nil
			timeline.displayValid = false
			timeline.observeValid = false
			timeline.disclosureVersion++
		}
		presentConnected := a.presentationConnected()
		var answerMotion bool
		if interactive && preview == nil {
			detail.Items, answerMotion = a.asyncAnswers.Project(c, a.model, detail)
		}
		processMode := a.model.Preferences.ProcessMode
		if historyVisual != nil || find != nil || preview != nil {
			processMode = app.ProcessFull
		}
		projectedDetail := detail
		if processMode == app.ProcessFocus || processMode == app.ProcessFold {
			// A row available only in session activity must not split a
			// process or leave a disclosure with no visible children.
			projectedDetail.Items = mobileclient.ConversationSources(detail)
		}
		projectedDetail.Items = state.process.Project(projectedDetail, conversationui.ProcessOptions{
			OnExpand:   func(body []domain.Item) { a.restoreProcessText(sid, tail, body) },
			Compaction: compaction.action(session),
			Answers:    &a.asyncAnswers,
			Mode:       processMode, Now: c.Now(), Following: state.FollowingEnd(), Reduced: reduceMotion,
			Reset: reopening && frameSeq == 1, HistoryRefresh: reopening || filledHistory, Connected: presentConnected,
		})
		// A long-press card shows a snapshot. Refreshing cached history must
		// not open a newly discovered group like a live conversation would.
		foldTools := preview != nil || a.model.Preferences.CollapseLatestTools
		projection := a.transcriptProjection(session, projectedDetail, compaction, timeline, !newer, interactive || preview != nil,
			!a.preview && preview == nil && historyVisual == nil && !stop.pending() && compaction.action(session) == nil, presentConnected, foldTools)
		if preview != nil {
			projection.compactPreview()
		}
		items, transcript, groups := projection.items, projection.rows, projection.groups
		liveCompaction := projection.liveCompaction
		var questionStatuses map[string]string
		if projection.hasQuestions {
			questionStatuses = a.asyncAnswers.Statuses(items, a.model, sid, interactive && preview == nil)
		}
		if preview != nil {
			if older && len(transcript) == 0 {
				preview.fillEarlier()
			}
			older, newer = false, false
		}
		current := func() bool {
			if interactive || a.isParallelPane() {
				return a.model.SessionID == sid
			}
			return parent == a.detail && a.parallel == sid && a.review == nil
		}
		a.reloadInvalidatedTranscript(parent, detail, prefetch, current, parent != nil && preview == nil && historyActions && historyVisual == nil)
		var submission *mobileSubmissionProgress
		if draft != nil && preview == nil && !newer {
			submission = &rt.submission
			submission.update(a, draft, detail, items)
			draft.sendScroll.awaitingTurn = submission.caption != "" && !draft.sendScroll.steer && !draft.sendScroll.queued
		}
		submissionCaption := initial.caption
		if submission != nil && submission.caption != "" {
			submissionCaption = submission.caption
		}
		localSteerInput := ""
		if draft != nil && preview == nil && !newer {
			if draft.sendScroll.steer && !draft.sendScroll.queued {
				if op := draft.sendScroll.provisionalOperation(); op != "" {
					localSteerInput = "input:" + op
				}
			}
			failed := func(operation string) bool {
				return slices.ContainsFunc(a.operationFeedbackRecords(draft.target.workspace, sid), func(feedback app.Feedback) bool {
					return feedback.ID == operation && feedback.Kind == app.FeedbackSubmissionFailed
				})
			}
			appendInput := func(pending *domain.Item) {
				// The worker's item uses the same key and takes over this row.
				if pending.SentAt == nil || pending.SentAt.IsZero() {
					now := c.Now()
					pending.SentAt = &now
				}
				first := len(items)
				items = append(slices.Clip(items), *pending)
				at := len(transcript)
				if pending.TurnID != "" && at > 0 && transcript[at-1].Footer == pending.TurnID {
					at--
				}
				transcript = slices.Insert(slices.Clip(transcript), at, mobileclient.TranscriptRow{First: first, End: first + 1})
			}
			for _, old := range draft.sendScroll.syncPreviousInputs(a.model, items, failed) {
				appendInput(old.item)
			}
			if pending := draft.sendScroll.syncProvisional(a.model, items, submission); pending != nil {
				appendInput(pending)
			}
			if pending := draft.queueMotion.manualInput(a.model.ConversationGeneration(), items); pending != nil {
				appendInput(pending)
				submissionCaption = mobileWaitingCaption(a.model)
				if pending.TurnID != "" {
					localSteerInput = pending.ID
				}
			}
		}
		if submissionCaption == "" && !newer && preview == nil && historyVisual == nil {
			submissionCaption = a.acceptedInputProgress(session, detail, items, transcript)
		}
		if len(transcript) == 0 && !older && !newer && submissionCaption == "" {
			return &mobileTranscriptSnap{
				mode:       mobileTranscriptEmpty,
				session:    session,
				detail:     detail,
				recovering: recovering,
				current:    current,
			}
		}
		if dock.Valid() {
			dock.Ref(&rt.dockEl)
		}
		if emerging {
			rt.emergingFade = true
		}
		scope := replyHistoryScope{session: sid, thread: session.ThreadID, connection: a.model.ConnectionEpoch,
			snapshot: detail.Sequence, activation: a.replyActivation}
		// UIKit keeps a pushed page mounted while another view is in front.
		winActive := c.WindowActive().Get()
		front := parent == nil || parent != a.chat || winActive
		reconnecting := !a.model.Connected || a.connectionPhase() == app.ConnectionSyncing
		// Refreshing a window must not change the reader's follow intent.
		wasFollowingEnd := state.FollowingEnd()
		canStream := preview == nil && find == nil && !session.Archived && !session.ReadOnlyHistory() && !newer && !reduceMotion
		motionAllowed := canStream && !reopening && !filledHistory && a.model.Connected && detail.HasLoadedHistory() &&
			(detail.History == nil || !detail.History.Invalidated) && (reading == nil || !reading.Pending) && front && initial.caption == ""
		canAnimate := motionAllowed && wasFollowingEnd
		animateArrivals := interactive && canAnimate
		steer.onTick = func() { a.bump(a.transcriptRev(sid)) }
		var onSteerHandoff func(string)
		if draft != nil {
			onSteerHandoff = draft.sendScroll.markAfterToolFooter
		}
		prevInsertion := steer.insertion
		projected := steer.project(scope, transcript, items, a.model.UncertainSubmissions, animateArrivals, onSteerHandoff, localSteerInput)
		// Keep the live footer mounted while the preceding reply gains its
		// receipt. Only the input and subsequent output wait for the handoff.
		fullSteer := animateArrivals && (steer.insertion != "" || localSteerInput != "") && conversationui.TranscriptScrollable(state.ScrollState())
		keepProgress := false
		if fullSteer && len(projected) < len(transcript) && !steer.toolOnly && steer.tool == nil && steer.reasoning == nil {
			last := transcript[len(transcript)-1]
			if last.Footer == steer.insertionTurn && last.Receipt.BeforeInput == "" {
				projected = append(slices.Clip(projected), last)
				keepProgress = true
			}
		}
		transcript = projected
		if steer.toolOnly && steer.active(c.Now()) {
			if prevInsertion != steer.insertion {
				steer.captureGlide(timeline, groups)
			}
			timeline.requestFrame()
		}
		turns := projection.turns

		var workTurn domain.Turn
		var workCaption string
		var workStart *time.Time
		var workLive bool
		var hiddenLiveReasoning domain.Item
		var hasHiddenLiveReasoning bool
		for _, turn := range slices.Backward(detail.Turns) {
			if turn.Status.Active() {
				workTurn = turn
				activityItems := items
				if state.process.Live == turn.ID {
					activityItems = detail.Items
				}
				workCaption, workStart, workLive = a.liveTurnStatus(sid, turn, detail.Requests, activityItems, presentConnected)
				if workLive {
					if empty, ok := liveEmptyReasoningItem(detail.Items, turn.ID); ok {
						hiddenLiveReasoning, hasHiddenLiveReasoning = empty, true
						workCaption = "正在思考"
					}
				}
				break
			}
		}
		var toolsShowProgress bool
		var liveToolGroupKey string
		groupOpen := make(map[string]bool, len(groups))
		for _, group := range groups {
			groupOpen[group.Key] = group.Open
		}
		localSteer := localSteerInput != "" || submission != nil && submission.operation != "" && draft.sendScroll.steer && !draft.sendScroll.queued
		summaryLive := workTurn.ID != "" && state.process.Live == workTurn.ID
		if summaryLive {
			// The retiring group is still mounted for the height transition.
			for first, group := range groups {
				if group.Live {
					group.Live = false
					groups[first] = group
				}
			}
		}
		if workLive && workTurn.ID != "" && (submissionCaption == "" || localSteer) {
			for first, group := range groups {
				if group.Live && items[first].TurnID == workTurn.ID {
					toolsShowProgress = true
					liveToolGroupKey = group.Key
					break
				}
			}
		}
		prevActiveTurn, prevRunningGroup, prevRunningTurn, prevRunningReasoning, prevShowingProgressRow := timeline.activeTurn, timeline.runningGroup, timeline.runningTurn, timeline.runningReasoning, timeline.showingProgressRow
		prevOwner := timeline.indicatorState.PrevOwner
		prevFooterLabel := timeline.prevFooterCaption
		timeline.syncToolStopMotion(stop, detail.Turns, groupOpen, canAnimate)
		// The operation keeps its transcript runtime when the worker assigns
		// a session ID. Carry the sweep across that change of tool timeline.
		if initial.caption != "" {
			if rt.firstSweepStart.IsZero() {
				rt.firstSweepStart = c.Now()
			}
			timeline.prepSweepStart = rt.firstSweepStart
		}
		if workLive && workTurn.ID != "" {
			phase := workStart
			if !rt.firstSweepStart.IsZero() && slices.ContainsFunc(items, func(item domain.Item) bool {
				return item.ID == "input:"+initial.key && item.TurnID == workTurn.ID
			}) {
				phase = &rt.firstSweepStart
			}
			timeline.indicatorState.SyncTurn(sid, session.ThreadID, workTurn.ID, phase, c.Now())
			rt.firstSweepStart = time.Time{}
		} else if !workLive && workTurn.ID == "" {
			timeline.indicatorState.PrevOwner = conversationui.IndicatorOwner{}
		}
		if toolsShowProgress {
			timeline.runningGroup, timeline.runningTurn = liveToolGroupKey, workTurn.ID
		} else {
			timeline.runningGroup, timeline.runningTurn = "", ""
		}
		compactionGrouped := false
		if liveCompaction != "" {
			for _, row := range transcript {
				if row.Footer != "" {
					continue
				}
				if _, ok := groups[row.First]; !ok {
					continue
				}
				for idx := row.First; idx < row.End; idx++ {
					if items[idx].ID == liveCompaction {
						compactionGrouped = true
						break
					}
				}
				if compactionGrouped {
					break
				}
			}
		}
		standaloneLiveCompaction := liveCompaction != "" && !compactionGrouped
		var liveReasoning string
		if workLive && !summaryLive && !standaloneLiveCompaction && !toolsShowProgress && workTurn.ID != "" && (submissionCaption == "" || localSteer) {
			lastIdx := len(transcript) - 1
			if lastIdx >= 0 && transcript[lastIdx].Footer == workTurn.ID && transcript[lastIdx].Receipt.BeforeInput == "" {
				lastIdx--
			}
			if lastIdx >= 0 && transcript[lastIdx].Footer == "" {
				row := transcript[lastIdx]
				if row.First+1 == row.End && groups[row.First].Key == "" {
					item := items[row.First]
					if domain.ReasoningSummary(item) && !item.Final && item.TurnID == workTurn.ID && item.WorkID == "" {
						liveReasoning = item.ID
					}
				}
			}
			if liveReasoning == "" && hasHiddenLiveReasoning {
				afterToolGroup := lastIdx >= 0 && transcript[lastIdx].Footer == "" &&
					groups[transcript[lastIdx].First].Key != "" && items[transcript[lastIdx].First].TurnID == workTurn.ID
				if !afterToolGroup {
					// Cache augmented slices by (projection, hiddenLiveReasoning.ID, lastIdx)
					// so steady-state 60fps frames preserve slice pointers and hit both
					// observeTranscript and buildDisplayRows caches.
					if timeline.emptyReasonProj == projection && timeline.emptyReasonID == hiddenLiveReasoning.ID && timeline.emptyReasonIdx == lastIdx && len(timeline.emptyReasonItems) == len(items)+1 {
						items = timeline.emptyReasonItems
						transcript = timeline.emptyReasonRows
					} else {
						idx := len(items)
						nextItems := append(slices.Clone(items), hiddenLiveReasoning)
						insertAt := lastIdx + 1
						updated := make([]mobileclient.TranscriptRow, 0, len(transcript)+1)
						updated = append(updated, transcript[:insertAt]...)
						updated = append(updated, mobileclient.TranscriptRow{First: idx, End: idx + 1})
						updated = append(updated, transcript[insertAt:]...)
						timeline.emptyReasonProj = projection
						timeline.emptyReasonID = hiddenLiveReasoning.ID
						timeline.emptyReasonIdx = lastIdx
						timeline.emptyReasonItems = nextItems
						timeline.emptyReasonRows = updated
						items = nextItems
						transcript = updated
					}
					liveReasoning = hiddenLiveReasoning.ID
				}
			}
		}
		if workLive && workTurn.ID != "" {
			timeline.activeTurn = workTurn.ID
		} else {
			timeline.activeTurn = ""
		}
		timeline.runningReasoning = liveReasoning
		var lastItem domain.Item
		for i := len(transcript) - 1; i >= 0; i-- {
			if transcript[i].Footer != "" {
				continue
			}
			lastItem = items[transcript[i].First]
			break
		}
		lastIsAssistant := lastItem.Kind == "assistant" && lastItem.TurnID == workTurn.ID
		timeline.syncProgressHandoff(prevRunningGroup, prevRunningTurn, workTurn.ID, prevOwner, groups, toolsShowProgress, liveReasoning, lastIsAssistant, canAnimate && !stop.pending() && !summaryLive)
		captionOwner := ""
		if toolsShowProgress && liveToolGroupKey != "" {
			captionOwner = "group:" + liveToolGroupKey
		} else if liveReasoning != "" {
			captionOwner = "reasoning:" + liveReasoning
		} else if liveCompaction != "" {
			captionOwner = "compaction:" + liveCompaction
		}
		if workLive {
			caption := rt.activityCaption(workTurn.ID)
			// The old compaction owner cannot remain the phase of a new
			// reasoning or tool row while its transient caption is debounced.
			if prevOwner.Kind == conversationui.IndicatorOwnerCompaction && liveCompaction == "" {
				caption.filter = conversationui.ActivityCaptionFilter{}
			}
			workCaption = caption.update(captionOwner, workCaption, func() {
				a.bump(a.transcriptRev(sid))
			})
		}
		if liveCompaction != "" {
			workCaption = "正在压缩上下文"
		}
		fromReplyFooter := workLive && workTurn.ID != "" &&
			(prevOwner.Kind == conversationui.IndicatorOwnerTurnFooter ||
				((prevActiveTurn == workTurn.ID || (prevActiveTurn == "" && prevShowingProgressRow)) && prevRunningGroup == "" && prevRunningReasoning == "") ||
				(steer.active(c.Now()) && steer.toolOnly && steer.insertionTurn == workTurn.ID))
		liveEmptyReasoning := liveReasoning != "" && hasHiddenLiveReasoning && liveReasoning == hiddenLiveReasoning.ID
		var currentOwner conversationui.IndicatorOwner
		if workLive && workTurn.ID != "" && !stop.pending() {
			switch {
			case toolsShowProgress && liveToolGroupKey != "":
				if !groupOpen[liveToolGroupKey] && timeline.motions[liveToolGroupKey] == nil {
					currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerFoldedTool, Key: liveToolGroupKey}
				} else {
					currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerExpandedTool, Key: liveToolGroupKey}
				}
			case standaloneLiveCompaction:
				currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerCompaction, Key: compaction.rowKey(liveCompaction)}
			case liveEmptyReasoning:
				currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerEmptyReasoning, Key: liveReasoning}
			default:
				currentOwner = conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerTurnFooter, Key: "turn-footer:" + workTurn.ID}
			}
		}
		timeline.indicatorState.PrevOwner = currentOwner
		pinnedFooter := func() bool {
			return currentOwner.Kind == conversationui.IndicatorOwnerTurnFooter && !newer && wasFollowingEnd &&
				conversationui.TranscriptScrollable(state.ScrollState())
		}
		timeline.pinnedProse = timeline.handoff != nil && lastIsAssistant && pinnedFooter()
		clear(timeline.foldedHandoff)
		// A batch may include both the first prose and the next live activity.
		// Transfer directly from the last owner, without an intermediate footer.
		var handoffSuppressKey any
		// The turn and its first activity can arrive together. The submission
		// footer already occupies this line even though it has no turn ID yet.
		// Expanded groups keep the status separate and reveal only their body.
		if prevActiveTurn == "" && prevShowingProgressRow && workLive {
			switch currentOwner.Kind {
			case conversationui.IndicatorOwnerEmptyReasoning, conversationui.IndicatorOwnerFoldedTool, conversationui.IndicatorOwnerCompaction:
				handoffSuppressKey = currentOwner.Key
			}
		}
		if canAnimate && !reduceMotion && prevActiveTurn == workTurn.ID && currentOwner.Key != "" &&
			prevOwner.Key != "" && prevOwner.Key != currentOwner.Key {
			var h *mobileIndicatorHandoff
			phase := timeline.indicatorState.VisualPhase
			switch prevOwner.Kind {
			case conversationui.IndicatorOwnerTurnFooter:
				if currentOwner.Kind == conversationui.IndicatorOwnerExpandedTool {
					// The live trailing row already rides the tool height reveal.
					break
				}
				label := prevFooterLabel
				if label == "" {
					label = "进行中"
				}
				h = conversationui.NewInPlaceHandoff(label, workStart, phase, c.Now(), mobileIndicatorHandoffDuration)
				if steer.toolOnly && steer.active(c.Now()) && steer.insertionTurn == workTurn.ID {
					h.Glide = &steer.glide
				}
			case conversationui.IndicatorOwnerEmptyReasoning, conversationui.IndicatorOwnerCompaction:
				label := timeline.indicatorState.PrevLabel
				if label == "" {
					label = timeline.standalone[prevOwner.Key].label
				}
				vanished := prevOwner.Kind == conversationui.IndicatorOwnerEmptyReasoning && !lastIsAssistant &&
					!slices.ContainsFunc(items, func(it domain.Item) bool { return it.ID == prevOwner.Key && !domain.HistorySpacer(it) })
				// A full transcript transfers the entire line to the footer.
				// Opening a second slot lets arriving prose overlap the status.
				if pinnedFooter() || (vanished && currentOwner.Kind != conversationui.IndicatorOwnerExpandedTool) {
					h = conversationui.NewInPlaceHandoff(label, workStart, phase, c.Now(), mobileIndicatorHandoffDuration)
				} else {
					h = conversationui.RowHandoff(prevOwner, timeline.rowBounds[prevOwner.Key].Y, timeline.scrollY, label, workStart, phase, c.Now())
				}
			case conversationui.IndicatorOwnerFoldedTool, conversationui.IndicatorOwnerExpandedTool:
				if currentOwner.Kind != conversationui.IndicatorOwnerTurnFooter && !steer.active(c.Now()) {
					prev := timeline.trailing[prevOwner.Key]
					y, x := timeline.toolIndicatorOrigin(prevOwner.Key, prevOwner.Kind == conversationui.IndicatorOwnerFoldedTool, groups)
					h = conversationui.RowHandoff(prevOwner, y, timeline.scrollY, prev.phase, workStart, phase, c.Now())
					if h.Glide != nil {
						h.Glide.OriginX = x
					}
					timeline.proseOffset = nil
					timeline.handoff = &mobileProgressHandoff{Group: prevOwner.Key, Turn: workTurn.ID, FadeAt: c.Now(), Label: prev.phase, Started: prev.started, FromKind: prevOwner.Kind}
				}
			}
			if h != nil {
				handoffSuppressKey = currentOwner.Key
				timeline.recordIndicatorHandoff(currentOwner.Key, h)
			}
		}
		// The delayed phase belongs to the group, even when the heading is
		// offscreen or remounted to update the call count. A phase change
		// must never restart the prefix reveal or an existing row glide.
		sameOwner := currentOwner == prevOwner && prevActiveTurn == workTurn.ID && currentOwner.Key != ""
		if !canAnimate || reduceMotion || !sameOwner {
			timeline.phaseFade = nil
		} else if label := timeline.indicatorState.PrevLabel; label != "" && label != workCaption {
			if toolsShowProgress {
				timeline.phaseFade = &conversationui.IndicatorLabelCrossfade{FromLabel: label, Started: c.Now(), Duration: mobileReplyFade}
			} else if h := timeline.handoffs[currentOwner.Key]; liveEmptyReasoning && h != nil && h.Glide != nil {
				// The thinking delay may expire on the glide's last frame.
				h.Label = &conversationui.IndicatorLabelCrossfade{FromLabel: label, Started: c.Now(), Duration: mobileReplyFade}
			}
		}
		timeline.indicatorState.PrevLabel = workCaption
		foldedHandoffFooter := -1
		recoveringDelegated := false
		recoveringToolGroupKey := ""
		if !presentConnected && recovering && workTurn.ID != "" && !stop.pending() && submissionCaption == "" &&
			!toolsShowProgress && !liveEmptyReasoning && !standaloneLiveCompaction && len(transcript) >= 2 {
			last := transcript[len(transcript)-1]
			if last.Footer == workTurn.ID && last.Receipt.BeforeInput == "" {
				if _, _, wouldBeLive := a.liveTurnStatus(sid, workTurn, detail.Requests, items, true); wouldBeLive {
					prev := transcript[len(transcript)-2]
					if state.process.OfflineSummary == workTurn.ID {
						// The collapsed header already reserves the status line,
						// even when the final answer follows it.
						recoveringDelegated = true
					} else if prev.Footer == "" {
						if group, ok := groups[prev.First]; ok && items[prev.First].TurnID == workTurn.ID {
							if latest := mobileclient.LatestTurnActivity(items, workTurn.ID); latest != nil &&
								slices.ContainsFunc(items[prev.First:prev.End], func(item domain.Item) bool { return item.ID == latest.ID }) {
								recoveringDelegated = true
								if group.Open {
									recoveringToolGroupKey = group.Key
								}
							}
						} else if compID := a.currentLiveCompaction(session, detail, items, true); compID != "" &&
							slices.ContainsFunc(items[prev.First:prev.End], func(item domain.Item) bool { return item.ID == compID }) {
							recoveringDelegated = true
						}
					}
				}
			}
		}
		if toolsShowProgress || liveEmptyReasoning || standaloneLiveCompaction || recoveringDelegated {
			// Once the dot moves, its new owner handles the exit.
			completion = conversationui.ReplyHandoff{}
		}
		if (toolsShowProgress || liveEmptyReasoning || standaloneLiveCompaction) && !stop.pending() && len(transcript) > 0 {
			last := transcript[len(transcript)-1]
			if last.Footer == workTurn.ID && last.Receipt.BeforeInput == "" {
				if animateArrivals {
					var toolStatus, reasoningStatus *steerToolStatus
					if toolsShowProgress && liveToolGroupKey != "" {
						toolStatus = &steerToolStatus{groupKey: liveToolGroupKey, phase: workCaption, started: workStart}
					} else if liveEmptyReasoning {
						reasoningStatus = &steerToolStatus{groupKey: liveReasoning, phase: workCaption, started: workStart}
					}
					steer.observeDelegated(workTurn.ID, last.Receipt.AfterInput, toolStatus, reasoningStatus)
				}
				// The tool group, standalone compaction, or empty live reasoning row
				// owns the single live green dot immediately (in-place or via glide).
				// Strip the trailing footer to guarantee zero dual green dots.
				transcript = transcript[:len(transcript)-1]
			}
		} else if recoveringDelegated && len(transcript) > 0 {
			// While reconnecting, the top banner owns recovery status and
			// disconnectedReplyProgress renders only an empty height placeholder.
			// Keep the trailing footer stripped when live status was delegated so
			// recovery does not append an invisible row at the bottom of the list.
			transcript = transcript[:len(transcript)-1]
		}
		// The local receipt can arrive before the Worker has published the turn.
		// Reserve its eventual footer row while the journal catches up.
		progressRow := -1
		if !newer && !toolsShowProgress && !liveEmptyReasoning && !standaloneLiveCompaction && !recoveringDelegated && !stop.pending() {
			if last := len(transcript) - 1; last >= 0 && transcript[last].Footer != "" &&
				transcript[last].Footer == workTurn.ID && transcript[last].Receipt.BeforeInput == "" {
				progressRow = last
			}
			if progressRow < 0 && historyVisual.showRunning(c.Now(), a.reduceConversationMotion) {
				insertAt := len(transcript)
				for i, row := range transcript {
					if row.Footer != "" {
						continue
					}
					id := items[row.First].ID
					if id == historyVisual.preview.ID || id == "input:"+historyVisual.input.OperationID {
						insertAt = i + 1
						break
					}
				}
				progressRow = insertAt
				transcript = slices.Insert(slices.Clone(transcript), insertAt, mobileclient.TranscriptRow{Footer: viewKey})
				if submissionCaption == "" {
					submissionCaption = "进行中"
				}
			} else if progressRow < 0 && submissionCaption != "" {
				progressRow = len(transcript)
				transcript = append(slices.Clone(transcript), mobileclient.TranscriptRow{Footer: viewKey})
			}
		}
		timeline.showingProgressRow = progressRow >= 0
		if !summaryLive && progressRow < 0 {
			// A tool group owns the progress line inside the revealed body.
			liveFooterHeight = 0
		}
		if submissionCaption != "" || historyVisual.showRunning(c.Now(), a.reduceConversationMotion) {
			if timeline.prepSweepStart.IsZero() {
				timeline.prepSweepStart = c.Now()
				if localSteer && prevActiveTurn == workTurn.ID && !timeline.liveSweepStart.IsZero() {
					timeline.prepSweepStart = timeline.liveSweepStart
				}
			}
		} else if !workLive {
			timeline.prepSweepStart = time.Time{}
		}
		var liveSweepStart time.Time
		if !timeline.indicatorState.VisualPhase.IsZero() && timeline.indicatorState.TurnID == workTurn.ID && workTurn.ID != "" {
			liveSweepStart = timeline.indicatorState.VisualPhase
		} else if !timeline.prepSweepStart.IsZero() {
			liveSweepStart = timeline.prepSweepStart
		} else if workStart != nil && !workStart.IsZero() {
			liveSweepStart = *workStart
		}
		timeline.liveSweepStart = liveSweepStart
		timeline.observeTranscript(projection, transcript, items, groups, toolsShowProgress, liveReasoning, liveEmptyReasoning, liveCompaction, recovering, canAnimate, fromReplyFooter || timeline.handoffs[liveToolGroupKey] != nil, detail.Items)
		replyOrder, lastReply := projection.replyOrder, projection.lastReply

		offset := 0
		if older {
			offset = 1
		}
		target, reveal := "", false
		jumpAnchorItem := ""
		if jump := a.historyJump; interactive && jump.session != "" && jump.session == sid {
			if jump.thread != session.ThreadID {
				a.historyJump = transcriptJump{}
			} else if jump.center {
				if jump.ready && jump.err == "" {
					target, reveal = jump.item, true
					if jump.workSource != nil {
						target = workAnchor
					}
				}
				a.historyJump = transcriptJump{}
			} else {
				jumpAnchorItem = jump.item
				a.historyJump = transcriptJump{}
			}
		}
		if find != nil && find.run != nil && find.run.mark != nil {
			reveal = find.run.mark.reveal
			if reveal {
				target = find.run.mark.item
			}
		}
		revealBaseIndex := -1
		if reveal {
			for index, entry := range transcript {
				if entry.Footer != "" {
					continue
				}
				matched := slices.IndexFunc(items[entry.First:entry.End], func(item domain.Item) bool { return item.ID == target })
				if matched < 0 {
					continue
				}
				if group, ok := groups[entry.First]; ok && !group.Open {
					timeline.Toggle(group.Key)
					group.Open = true
					groups[entry.First] = group
				}
				switch items[entry.First+matched].Kind {
				case "tool", "activity", "reasoning":
					timeline.bodies[target] = new(true)
				}
				revealBaseIndex = index
				break
			}
		}
		var steerTool *steerToolStatus
		var steerOutOpacity, steerOutSlot float32
		if steer.active(c.Now()) && steer.tool != nil {
			steerTool = steer.tool
			if steer.toolOnly {
				// Reply footer glides the single live indicator across the steer bubble
				// from frame 0; vacate the outgoing tool row's dot while shrinking space.
				steerOutOpacity = 0
			} else {
				steerOutOpacity = steer.outgoingOpacity()
			}
			steerOutSlot = 1 - steer.progress()
		}
		displayRows, baseToDisplay, toolReveals := timeline.buildDisplayRows(
			projection, transcript, items, groups, state, dock, workCaption, workStart, liveSweepStart, toolsShowProgress, liveCompaction, recoveringToolGroupKey, target != "", offset, preview != nil, steerTool, steerOutOpacity, steerOutSlot,
		)
		rows := len(displayRows) + offset
		if newer {
			rows++
		}
		listBounds := func() ui.Rect {
			if state != nil && state.el != nil {
				return state.el.Bounds()
			}
			return timeline.viewport
		}
		reveals := append([]ui.ListReveal(nil), toolReveals...)
		if answerMotion {
			for i, row := range transcript {
				if row.Footer == "" {
					reveals = a.asyncAnswers.ReserveRow(c, reveals, baseToDisplay[i]+offset, items[row.First])
				} else if row.Receipt.BeforeInput != "" && i+1 < len(transcript) && transcript[i+1].Footer == "" {
					item := items[transcript[i+1].First]
					if item.ID == row.Receipt.BeforeInput {
						reveals = a.asyncAnswers.ReserveRow(c, reveals, baseToDisplay[i]+offset, item)
					}
				}
			}
		}
		var followAnim *ui.Animation
		// Measure the cached tail while disconnected or awaiting history, so a
		// background refresh has a starting position. Item entrances remain live-only.
		if front && preview == nil && find == nil && initial.caption == "" && !reduceMotion && !steer.holding(c.Now()) && timeline.toolStop == nil && !answerMotion {
			followAnim = &conversationui.TranscriptFollowAnimation
		}
		sendMotion := initial.motion
		if sendMotion != nil {
			if sendMotion.began.IsZero() {
				sendMotion.began = c.Now()
			}
			if !front || reduceMotion || sendMotion.source.W <= 0 {
				sendMotion.started = true
				sendMotion.progress = 1
				sendMotion.settledAt = c.Now().Add(-mobileSendSettleGrace)
			} else if sendMotion.progress < 1 {
				if sendMotion.advance(ui.Element{}) {
					for i, row := range transcript {
						if row.Footer == "" && items[row.First].ID == "input:"+sendMotion.operation {
							di := i
							if i < len(baseToDisplay) {
								di = baseToDisplay[i]
							}
							sendMotion.anchorFirstRow(state, offset+di)
							break
						}
					}
				}
			}
			// The frame callback can reach 1 before this snapshot runs.
			if sendMotion.progress >= 1 {
				if sendMotion.settledAt.IsZero() {
					sendMotion.settledAt = c.Now()
				}
				if sendMotion.settled(c.Now()) && initial.caption == "" {
					sendMotion = nil
				} else if remaining := mobileSendSettleGrace - c.Now().Sub(sendMotion.settledAt); remaining > 0 {
					if rt.sendAfterCancel != nil {
						rt.sendAfterCancel()
					}
					rt.sendAfterCancel = c.After(remaining, func() {
						rt.sendAfterCancel = nil
						a.bump(a.transcriptRev(sid))
					})
				}
			}
		}
		if draft != nil && sendMotion == nil {
			sendMotion = &draft.sendScroll
			if initial := a.newSessionSend; initial != nil {
				if initial.began.IsZero() {
					initial.began = c.Now()
				}
				_, initialPending := a.model.Pending[initial.operation]
				initialExpired := false
				if !initialPending {
					if a.model.Resolved[initial.operation] {
						if initial.receiptWithoutRow.IsZero() {
							initial.receiptWithoutRow = c.Now()
						}
						initialExpired = c.Now().Sub(initial.receiptWithoutRow) > mobileSendJournalWait
					} else {
						initialExpired = c.Now().Sub(initial.began) > mobileSendJournalWait
					}
				}
				if initial.epoch != a.model.ConversationGeneration() || initialExpired {
					a.newSessionSend = nil
				} else if session.WorkspaceID == initial.workspace && slices.ContainsFunc(items, func(item domain.Item) bool {
					return item.ID == "input:"+initial.operation
				}) {
					if !initial.previewed {
						initial.from, initial.composerProgress = sendMotion.composerProgress, sendMotion.composerProgress
						tick, frames, ctx, afterCancel := sendMotion.tick, sendMotion.frames, sendMotion.ctx, sendMotion.afterCancel
						*sendMotion = initial.mobileSendScroll
						sendMotion.tick, sendMotion.frames, sendMotion.ctx, sendMotion.afterCancel = tick, frames, ctx, afterCancel
					}
					if a.draftPage == nil || !initial.previewed {
						a.newSessionSend = nil
					}
				}
			}
			draft.queueMotion.observe(detail.Queue, items, a.model.ConversationGeneration(), sendMotion, canAnimate)
			sendFailed := sendMotion.operation != "" && slices.ContainsFunc(a.operationFeedbackRecords(draft.target.workspace, draft.target.session), func(feedback app.Feedback) bool {
				return feedback.ID == sendMotion.operation && feedback.Kind == app.FeedbackSubmissionFailed
			})
			sendMotion.reveal(&reveals, ui.Element{}, state, a.model, items, transcript, baseToDisplay, offset, motionAllowed, steer.holding(c.Now()), sendFailed)
		}
		skipAnchor := func(index int) bool {
			if index < offset || index-offset >= len(displayRows) {
				return true
			}
			d := displayRows[index-offset]
			return d.row.Footer != "" || d.kind == mobileRowToolStatus || d.kind == mobileRowToolGap
		}
		rowKeyAt := func(index int) any {
			switch {
			case index < offset:
				return transcriptOlder
			case index-offset < len(displayRows):
				d := displayRows[index-offset]
				switch d.kind {
				case mobileRowToolHeading:
					if key := timeline.groupKeys[d.group.Key]; key != "" {
						return key
					}
					return d.group.Key
				case mobileRowToolItem:
					return transcriptToolItemKey(items[d.itemIndex].ID)
				case mobileRowToolStatus:
					return transcriptToolStatusKey(d.group.Key)
				case mobileRowToolGap:
					return transcriptToolGapKey(d.gapKey)
				}
				row := d.row
				if d.baseIndex == progressRow || !keepProgress && !steer.toolOnly && steer.insertion != "" && row.Receipt.BeforeInput == steer.insertion {
					return transcriptProgressKey{}
				}
				if row.Footer != "" {
					if row.Receipt.AfterInput != "" {
						return transcriptReplyKey(row.Receipt.AfterInput)
					}
					return transcriptTurnKey(row.Footer)
				}
				return compaction.rowKey(items[row.First].ID)
			}
			return transcriptNewer
		}
		if interactive && detail.History != nil && !detail.History.Invalidated {
			first, last := state.Visible()
			if wasFollowingEnd && !newer {
				delete(a.model.HistoryAnchors, sid)
			} else {
				for index := max(first, offset); index <= last && index-offset < len(displayRows); index++ {
					d := displayRows[index-offset]
					if d.row.Footer != "" || d.kind == mobileRowToolStatus || d.kind == mobileRowToolGap {
						continue
					}
					itemIdx := d.row.First
					if d.kind == mobileRowToolItem {
						itemIdx = d.itemIndex
					}
					item := items[itemIdx]
					if _, ok := projection.detailItemIDs[item.ID]; ok {
						a.model.HistoryAnchors[sid] = item.ID
						break
					}
				}
			}
		}
		if jumpAnchorItem != "" {
			for index, row := range transcript {
				if row.Footer == "" && items[row.First].ID == jumpAnchorItem {
					state.KeepRowWithinContent(baseToDisplay[index]+offset, 10)
					a.model.HistoryAnchors[sid] = jumpAnchorItem
					break
				}
			}
		}
		if reveal {
			if revealBaseIndex >= 0 {
				scrollRow := baseToDisplay[revealBaseIndex] + offset
				for i := baseToDisplay[revealBaseIndex]; i < len(displayRows) && displayRows[i].baseIndex == revealBaseIndex; i++ {
					if displayRows[i].kind == mobileRowToolItem && items[displayRows[i].itemIndex].ID == target {
						scrollRow = i + offset
						break
					}
				}
				state.ScrollToRowWithinContent(scrollRow, listBounds().H*.25, mobilePositionMotion())
				if find != nil && find.run != nil && find.run.mark != nil {
					find.run.mark.row = scrollRow
					find.run.mark.reveal = false
				}
			}
			if find != nil {
				target, reveal = "", false
			}
		}
		readVisit := &rt.readVisit
		canReadReply := preview == nil && find == nil && parent != nil && !a.preview && winActive && mygo.App.IsActive() &&
			a.model.Connected && detail.HasLoadedHistory() && !newer && !session.Archived && !a.workspace(session.WorkspaceID).Archived
		if !canReadReply {
			*readVisit = [3]string{}
		}
		tail.observe(c.Now(), scope, replyOrder, items, mobileReplyMotion{
			stream:   motionAllowed,
			resume:   canStream,
			arrivals: animateArrivals,
			recovering: find == nil && !reduceMotion &&
				(reconnecting || detail.History != nil && detail.History.Invalidated || reading != nil && reading.Pending),
		}, projection, steer.itemHeld, turns)
		// Local sends already have a composer or queue flight. A remote
		// insertion opens only when its footer releases the actual row.
		if id := steer.remoteArrival; id != "" && tail.continuous && sendMotion.motionFor(id) == nil {
			if tail.arrivals == nil {
				tail.arrivals = make(map[any]time.Time)
			}
			tail.arrivals[id] = c.Now()
		}
		rowArrival := tail.revealEvents(&reveals, &state.process, transcript, items, displayRows, baseToDisplay, offset, func(row mobileclient.TranscriptRow) bool {
			if row.Footer == "" {
				if group, ok := groups[row.First]; ok {
					if timeline.groupKeys[group.Key] != "" || timeline.motions[group.Key] != nil {
						return true
					}
					if handoffSuppressKey == group.Key || (timeline.handoffs != nil && timeline.handoffs[group.Key] != nil) {
						return true
					}
				}
				itemID := items[row.First].ID
				// A live process header replaces the footer at full height.
				// HeaderLine animates just the new summary and chevron.
				if summaryLive && itemID == state.process.LiveHeader {
					return true
				}
				if handoffSuppressKey == itemID || handoffSuppressKey == compaction.rowKey(itemID) {
					return true
				}
				if timeline.handoffs != nil && (timeline.handoffs[itemID] != nil || timeline.handoffs[compaction.rowKey(itemID)] != nil) {
					return true
				}
			}
			return false
		})
		if h := timeline.handoff; h != nil && h.Group != "" && lastIsAssistant && progressRow >= 0 && progressRow < len(baseToDisplay) {
			// Transfer the outgoing status slot into the footer and open the
			// first prose with the same curve as the tool group closes.
			i := offset + baseToDisplay[progressRow]
			remaining := h.SlotExtent(c.Now())
			if m := timeline.closingProseGroup(); m != nil {
				remaining, _ = m.sample(c.Now())
				for k := range reveals {
					if reveals[k].First == i-1 && reveals[k].End == i {
						reveals[k].Progress = 1 - remaining
					}
				}
			}
			if !timeline.pinnedProse {
				reveals = append(reveals, ui.ListReveal{First: i, End: i + 1, Progress: 1 - remaining, LayoutOnly: true})
			}
		}
		foldedHandoffRemaining := float32(0)
		_ = foldedHandoffFooter
		_ = foldedHandoffRemaining
		timeline.observeLiveArrivals(transcript, items, groups, canAnimate && (tail.continuous || !interactive && preview == nil), target != "", func(key string) bool {
			return !tail.arrivals[key].IsZero()
		})
		// A live tail already animates its rows. A second glide can leave
		// the indicator behind the dock when a burst remounts a reply or
		// updates another tool before the previous one finishes opening.
		if len(reveals) != 0 || (!newer && canAnimate && currentOwner.Kind != conversationui.IndicatorOwnerNone) {
			followAnim = nil
		}
		if historyVisual != nil {
			followAnim = nil
			exitStart, exitEnd := -1, -1
			flushExitRange := func() {
				if exitStart >= 0 && exitEnd > exitStart {
					reveals = append(reveals, ui.ListReveal{First: exitStart, End: exitEnd, Progress: historyPose.Height})
				}
				exitStart, exitEnd = -1, -1
			}
			collapsing := historyPose.Height < 1 || (!historyVisual.started.IsZero() && c.Now().Sub(historyVisual.started) >= conversationui.HistoryShatterDuration)
			for i, d := range displayRows {
				index := i + offset
				if d.baseIndex != progressRow && historyVisual.rowExits(d.row, items) && historyPose.Height < 1 {
					covered := false
					for _, rv := range reveals {
						if index >= rv.First && index < rv.End {
							covered = true
							break
						}
					}
					if !covered {
						if exitStart < 0 {
							exitStart, exitEnd = index, index+1
						} else if index == exitEnd {
							exitEnd = index + 1
						} else {
							flushExitRange()
							exitStart, exitEnd = index, index+1
						}
					} else {
						flushExitRange()
					}
				} else {
					flushExitRange()
				}
				if d.kind == mobileRowNormal && d.row.Footer == "" && historyVisual.input.Restart {
					id := items[d.row.First].ID
					if id == historyVisual.preview.ID && historyVisual.placed {
						if !historyVisual.bound {
							if reduceMotion || collapsing {
								state.KeepRowWithinContent(index, historyVisual.y)
								historyVisual.bounded = true
							} else {
								state.KeepRow(index, historyVisual.y)
							}
							historyVisual.bound = true
						} else if collapsing && !historyVisual.bounded {
							state.KeepRowWithinContent(index, historyVisual.y)
							historyVisual.bounded = true
						}
					}
					if id == "input:"+historyVisual.input.OperationID && !historyVisual.handedOff {
						if historyVisual.placed {
							state.AnchorRow(index, historyVisual.y)
						}
						historyVisual.handedOff = true
					}
				}
			}
			flushExitRange()
			if historyVisual.hasNewTurn(detail) {
				a.historyRequest(a.model.WorkKey(sid, "")).visual = nil
			}
		}
		if sendMotion != nil && sendMotion.started && sendMotion.progress < 1 {
			followAnim = nil
		}
		slices.SortFunc(reveals, func(a, b ui.ListReveal) int { return a.First - b.First })
		if state.process.Animating() {
			state.process.Bind(offset+len(displayRows), func(i int) string {
				if i < offset {
					return ""
				}
				r := displayRows[i-offset].row
				if r.Footer != "" || r.First >= len(items) {
					return ""
				}
				return items[r.First].ID
			}, func(i int) bool {
				d := displayRows[i-offset]
				return d.kind != mobileRowNormal || d.row.Footer == "" && d.row.First < len(items) && state.process.InProcess(&items[d.row.First])
			}, mobileToolRevealBudget(state, dock, ui.Rect{}, false, 0))
			processBase = reveals
			reveals = state.process.Reveal(processBase, c.Now())
			processLoop.Start()
			followAnim = nil
		}
		state.SetReveals(reveals)
		state.SetFollowAnimation(followAnim)
		if jump := a.forkMotionTarget; preview == nil && jump.session != "" && jump.turn != "" && jump.session == sid && jump.thread == session.ThreadID {
			for i, row := range transcript {
				if row.Footer == jump.turn && row.Receipt.BeforeInput == "" {
					state.ScrollToEndFromRow(baseToDisplay[i]+offset, jump.y, mobilePositionMotion())
					a.forkMotionTarget = mobileForkPosition{}
					break
				}
			}
		}
		var startGap float32
		if preview == nil {
			// Leave room below the header in addition to the half-row gap.
			startGap = 4 + transcriptItemGap/2
		}
		timeline.applyPendingToolReveal(state, displayRows, offset, startGap, newer)
		endGap := float32(2)
		if preview != nil {
			// Preview rows already include the final gap.
			endGap = 0
		}
		if draft != nil || initial.key != "" {
			endGap = 8
		}
		var userEditSource domain.Session
		userEditBase := false
		if historyActions {
			userEditSource = a.sessionByID(sid)
			userEditBase = !userEditSource.Archived && a.historyActionAvailable(userEditSource) &&
				a.model.SessionReadiness(userEditSource).Capabilities.Restart &&
				a.model.HistoryActions[sid].OperationID == "" && !detachedEdit
		}
		listItems := make([]mobileTranscriptItem, rows)
		rowHash := make(map[string]uint64, rows)
		rowIndex := make(map[string]int, rows)
		var footerStatus mobileProgressStatus
		// Moving a match invalidates only the old and new highlighted rows.
		var mark *transcriptFindMark
		if find != nil && find.run != nil {
			mark = find.run.mark
		}
		for i := 0; i < rows; i++ {
			rk := fmt.Sprintf("%T:%v", rowKeyAt(i), rowKeyAt(i))
			listItems[i] = mobileTranscriptItem{key: rk}
			rowIndex[rk] = i
			rh := fnv.New64a()
			mWriteBool(rh, reduceMotion)
			mWriteFloat32(rh, textScale)
			if i < offset || i-offset >= len(displayRows) {
				mWriteBool(rh, older)
				mWriteBool(rh, newer)
				mWriteBool(rh, detail.History != nil && detail.History.Invalidated)
				if rd := a.model.HistoryReads[sid]; rd != nil {
					mWriteBool(rh, rd.Pending)
					mWriteStr(rh, rd.Error)
				}
			} else {
				d := displayRows[i-offset]
				entry := d.row
				mWriteInt(rh, int(d.kind))
				mWriteInt(rh, d.groupPos)
				mWriteInt(rh, d.groupLen)
				mWriteBool(rh, d.outside)
				mWriteBool(rh, d.keepStatus)
				mWriteBool(rh, d.hasOutgoing)
				mWriteFloat32(rh, d.reveal)
				mWriteFloat32(rh, d.outgoingSlot)
				mWriteFloat32(rh, d.morphP)
				mWriteBool(rh, d.group.Open)
				mWriteBool(rh, d.group.Live)
				mWriteInt(rh, d.group.Count)
				mWriteStr(rh, d.group.Key)
				if historyVisual != nil && historyVisual.rowExits(entry, items) {
					mWriteUint64(rh, frameSeq)
				}
				if d.kind == mobileRowToolHeading || d.kind == mobileRowToolItem || d.kind == mobileRowToolStatus {
					if d.kind == mobileRowToolHeading || d.kind == mobileRowToolStatus {
						mWriteStr(rh, workCaption)
						mWriteBool(rh, toolsShowProgress)
						mWriteBool(rh, presentConnected)
						mWriteBool(rh, stop != nil && stop.pending())
						mWriteBool(rh, timeline.toolStop != nil)
						if d.morph != nil || d.reveal < 1 || d.hasOutgoing || d.group.Live || timeline.toolStop != nil || len(timeline.handoffs) > 0 || timeline.handoff != nil || steer.active(c.Now()) {
							mWriteUint64(rh, frameSeq)
						}
					} else {
						it := items[d.itemIndex]
						if mark != nil && mark.item == it.ID && mark.text == it.Text {
							mWriteInt(rh, mark.start)
							mWriteInt(rh, mark.end)
						}
						mWriteStr(rh, it.ID)
						mWriteStr(rh, it.Status)
						mWriteStr(rh, it.Name)
						mWriteStr(rh, it.Text)
						mWriteBool(rh, it.Final)
						mWriteInt(rh, len(it.Parts))
						mWriteInt(rh, len(it.Files))
						mWriteBool(rh, d.group.Live && it.ID == liveCompaction)
						if _, arriving := rowArrival[d.group.Key]; arriving {
							mWriteUint64(rh, frameSeq)
						}
					}
				} else if entry.Footer != "" {
					turn := turns[entry.Footer]
					mWriteBool(rh, entry.Receipt.PendingAnswer)
					mWriteBool(rh, state.process.Live == entry.Footer)
					if state.process.Live == entry.Footer {
						mWriteBool(rh, state.process.LiveAnswer)
					}
					mWriteBool(rh, state.process.HasSummary(entry.Footer))
					mWriteBool(rh, d.baseIndex == progressRow)
					mWriteBool(rh, presentConnected)
					mWriteBool(rh, !presentConnected && submissionCaption == "")
					if d.baseIndex == progressRow {
						// The provisional footer becomes a real turn in place. Its ID,
						// caption and elapsed time must not remount the animated label.
						status, start, live := a.liveTurnStatus(sid, turn, detail.Requests, items, presentConnected)
						sweeping := live
						if live && workCaption != "" {
							status = workCaption
						}
						if submissionCaption != "" {
							// A pending steer changes the caption, but the current turn
							// still owns its live indicator until the worker replies.
							status, live = submissionCaption, submissionCaption == "进行中" || fullSteer && localSteer && live && presentConnected
							sweeping = presentConnected
						}
						footerStatus = mobileProgressStatus{caption: status, started: start, live: live, sweeping: sweeping}
						mWriteBool(rh, sweeping)
					} else {
						mWriteStr(rh, entry.Footer)
						mWriteStr(rh, string(turn.Status))
						mWriteStr(rh, turn.Error)
						mWriteStr(rh, turn.StopReason)
						mWriteBool(rh, turn.DurationMS != nil)
						mWriteBool(rh, workLive)
						mWriteBool(rh, toolsShowProgress)
						mWriteBool(rh, stop != nil && stop.pending())
						mWriteStr(rh, workCaption)
						mWriteStr(rh, submissionCaption)
						mWriteBool(rh, turn.Status == domain.ExecutionCompleted && tail.holdReceipt(turn.ID, ""))
					}
					turnFooterKey := "turn-footer:" + entry.Footer
					if d.baseIndex == foldedHandoffFooter || timeline.toolStop != nil || timeline.handoff != nil || timeline.handoffs[turnFooterKey] != nil || (!keepProgress && steer.active(c.Now()) && (steer.toolOnly || entry.Receipt.BeforeInput == steer.insertion)) {
						mWriteUint64(rh, frameSeq)
					}
				} else {
					it := items[entry.First]
					if mark != nil && mark.item == it.ID && mark.text == it.Text {
						mWriteInt(rh, mark.start)
						mWriteInt(rh, mark.end)
					}
					isReasoningWithBody := domain.ReasoningSummary(it) && (it.Text != "" || len(it.Parts) != 0 || len(it.Files) != 0 || it.Truncated)
					// The mounted Markdown stream observes text and completion together.
					// Retain its visible prefix and fade clock through turn completion.
					turn, hasTurn := turns[it.TurnID]
					streamedBody := it.Kind == "assistant" && hasTurn && turn.Status != domain.ExecutionInterrupted &&
						it.PlanProposal == nil && len(it.Questions) == 0 && it.ID != warningItem && find == nil && preview == nil
					asyncInFlight := it.Kind == "user" && it.ReplyTo != "" && a.asyncAnswers.InFlight(it.ID, c.Now(), reduceMotion)
					mWriteStr(rh, it.ID)
					mWriteStr(rh, it.Kind)
					if asyncInFlight {
						mWriteBool(rh, it.Status == "failed")
						mWriteBool(rh, true)
					} else if !isReasoningWithBody && !streamedBody {
						mWriteStr(rh, it.Status)
					}
					if it.Kind == conversationui.ProcessHeader {
						mWriteBool(rh, state.process.Flying(it.ID))
						if it.Status == "live" {
							mWriteBool(rh, workLive)
						}
					} else {
						mWriteStr(rh, it.Name)
					}
					mWriteStr(rh, it.Presentation)
					if !isReasoningWithBody && !streamedBody {
						mWriteBool(rh, it.Final)
					}
					mWriteBool(rh, isReasoningWithBody)
					mWriteBool(rh, it.Truncated)
					mWriteInt(rh, len(it.Parts))
					mWriteInt(rh, len(it.Files))
					mWriteInt(rh, len(it.Attachments))
					mWriteInt(rh, len(it.Questions))
					if !asyncInFlight {
						mWriteBool(rh, it.SentAt != nil)
					}
					if it.Kind != "assistant" && !isReasoningWithBody {
						mWriteStr(rh, it.Text)
					} else if it.Kind == "assistant" {
						mWriteBool(rh, it.Text != "")
						if it.ID == warningItem {
							mWriteStr(rh, it.Text)
						}
						if _, trailing, hasInPlace := a.splitMobileArtideckBlocks(it.Text, it.Final); hasInPlace || len(trailing) > 0 {
							mWriteInt(rh, len(trailing))
							mWriteBool(rh, hasInPlace)
							if hasInPlace {
								mWriteBool(rh, it.Final)
							}
						}
					}
					if it.Kind == "user" {
						mWriteBool(rh, userEditBase)
						mWriteBool(rh, a.model.HistoryEdits[sid].ItemID == it.ID)
						mWriteBool(rh, historyVisual != nil && historyVisual.input.Restart && it.ID == historyVisual.preview.ID)
						if motion := sendMotion.motionFor(it.ID); motion != nil && motion.started && (motion.progress < 1 || motion.bubbleDuration > 0) {
							// Bind the flying row once, including its footer fade.
							mWriteBool(rh, true)
						}
					}
					if domain.ReasoningSummary(it) && !isReasoningWithBody {
						mWriteBool(rh, it.ID == liveReasoning)
						if it.ID != liveReasoning {
							mWriteStr(rh, workCaption)
						}
						// Position still changes when the retained caption matches.
						if timeline.handoffs[it.ID] != nil {
							mWriteUint64(rh, frameSeq)
						}
					}
					if it.Presentation == "compaction" {
						mWriteStr(rh, liveCompaction)
						mWriteBool(rh, presentConnected)
						mWriteStr(rh, workCaption)
						if liveCompaction != "" || timeline.handoffs[compaction.rowKey(it.ID)] != nil || timeline.handoffs[it.ID] != nil || !it.Final {
							mWriteUint64(rh, frameSeq)
						}
					}
					if it.Kind == "request" || it.Kind == "user" {
						if _, arriving := rowArrival[rowKeyAt(i)]; arriving {
							mWriteUint64(rh, frameSeq)
						}
					}
				}
			}
			rowHash[rk] = rh.Sum64()
		}
		state.SetRowKey(rowKeyAt)

		// Manual compaction has no reply footer to supply the live caption.
		if (summaryLive || state.process.Flying(state.process.LiveHeader)) && workLive && footerStatus.caption == "" {
			footerStatus = mobileProgressStatus{caption: workCaption, started: workStart, live: true, sweeping: true}
		}
		latestCaption := workCaption
		if !workLive {
			latestCaption = "最新消息"
		}
		latestPhase := timeline.indicatorState.ResolvePhase(workTurn.ID, workStart, liveSweepStart)

		return &mobileTranscriptSnap{
			mode:                mobileTranscriptReady,
			session:             session,
			detail:              detail,
			warningItem:         warningItem,
			detachedEdit:        detachedEdit,
			stop:                stop,
			timeline:            timeline,
			compaction:          compaction,
			older:               older,
			historyPreview:      historyPreview,
			newer:               newer,
			recovering:          recovering,
			emerging:            emerging,
			reduceMotion:        reduceMotion,
			historyVisual:       historyVisual,
			historyPose:         historyPose,
			presentConnected:    presentConnected,
			items:               items,
			transcript:          transcript,
			groups:              groups,
			liveCompaction:      liveCompaction,
			questionStatuses:    questionStatuses,
			submissionCaption:   submissionCaption,
			turns:               turns,
			workTurn:            workTurn,
			workCaption:         workCaption,
			workStart:           workStart,
			workLive:            workLive,
			toolsShowProgress:   toolsShowProgress,
			liveReasoning:       liveReasoning,
			liveSweepStart:      liveSweepStart,
			progressRow:         progressRow,
			keepSteerProgress:   keepProgress,
			offset:              offset,
			target:              target,
			reveal:              reveal,
			find:                find,
			displayRows:         displayRows,
			baseToDisplay:       baseToDisplay,
			sendMotion:          sendMotion,
			skipAnchor:          skipAnchor,
			rowKeyAt:            rowKeyAt,
			rowArrival:          rowArrival,
			foldedHandoffFooter: foldedHandoffFooter,
			foldedHandoffRem:    foldedHandoffRemaining,
			wasFollowingEnd:     wasFollowingEnd,
			animateArrivals:     animateArrivals,
			canAnimate:          canAnimate,
			canReadReply:        canReadReply,
			lastReply:           lastReply,
			startGap:            startGap,
			endGap:              endGap,
			userEditSource:      userEditSource,
			userEditBase:        userEditBase,
			listItems:           listItems,
			rowHash:             rowHash,
			rowIndex:            rowIndex,
			listBounds:          listBounds,
			current:             current,
			latestCaption:       latestCaption,
			latestStart:         workStart,
			latestLive:          workLive,
			latestPhase:         latestPhase,
			historyNeedsFrame:   historyNeedsFrame || answerMotion,
			footerStatus:        footerStatus,
		}
	}

	snapMemo := ui.NewMemoFunc(computeSnap, func(a, b *mobileTranscriptSnap) bool { return false })
	historyNeedsFrameMemo := ui.NewMemo(func() bool {
		return snapMemo.Get().historyNeedsFrame
	})
	ui.Effect(func() {
		if historyNeedsFrameMemo.Get() {
			ui.OnFrame(func(ui.Frame) bool {
				a.bump(a.transcriptRev(sid))
				return true
			})
		}
	})
	workCaptionMemo := ui.NewMemo(func() string {
		s := snapMemo.Get()
		if s.workLive {
			return s.workCaption
		}
		return ""
	})
	footerStatusMemo := ui.NewMemo(func() mobileProgressStatus {
		return snapMemo.Get().footerStatus
	})

	ui.DynamicOn(func() mobileTranscriptMode { return snapMemo.Get().mode }, func(mode mobileTranscriptMode) {
		switch mode {
		case mobileTranscriptJump:
			ui.Dynamic(func() {
				snap := snapMemo.Get()
				mobileContent(contentMaxWidth).Key("history-jump-status").Style(style.Grow(1), style.Padding(pageInset)).Children(func() {
					if snap.jumpErr == "" {
						mobileMessage("正在定位消息…")
						return
					}
					mobileMessage(snap.jumpErr)
					action("打开最新消息", func() {
						a.historyJump = transcriptJump{}
						if a.controller != nil {
							a.controller.Select(sid)
						}
						a.refresh()
					}).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0))
				})
			})
		case mobileTranscriptEntryLoading:
			loading := ui.Column().Key("session-entry:"+viewKey+":loading").Style(style.Grow(1), mobileFeedbackFade(120*time.Millisecond))
			loading.Children(func() {
				mobileSessionLoadingPanel(false, func() mobileLoadingStatus {
					a.transcriptRev(sid).Get()
					a.signals().detailRev.Get()
					return a.entryLoadingStatus(sid, loading)
				})
			})
		case mobileTranscriptEmpty:
			emptyFrame := ui.Column().Key("session-entry:"+viewKey+":empty").Style(style.Grow(1), style.Basis(0), style.MinHeight(0))
			emptyFrame.Children(func() {
				if preview != nil {
					label("暂无会话记录", controlTextSize, p.secondary).Style(style.Padding(4, pageInset, transcriptItemGap)).Role(ui.RoleStatus).
						DrawOver(func(_ *ui.Painter, r ui.Rect) { preview.fitHeight((r.Y + r.H) * ui.Untrack(c.Zoom)) })
					return
				}
				mobileSessionLoadingPanel(false, func() mobileLoadingStatus {
					snap := snapMemo.Get()
					read := a.model.HistoryReads[sid]
					if !snap.recovering && read != nil && read.Error != "" {
						var retry func()
						if a.controller != nil && a.model.Connected {
							if interactive {
								retry = func() { a.controller.Select(sid) }
							} else if historyActions && a.model.WorkerMinor >= 37 {
								retry = func() {
									a.beginTranscriptHistory(sid, domain.SessionDetail{Session: snap.session}, domain.HistoryQuery{}, parent, snap.current, nil)
								}
							}
						}
						return mobileLoadingStatus{problem: "无法读取会话历史", retry: retry}
					} else if !snap.detail.HasLoadedHistory() && (!a.preview || read != nil && read.Pending) && a.model.Connected {
						return mobileLoadingStatus{caption: "正在读取会话", reading: true}
					}
					return mobileLoadingStatus{}
				})
			})
		case mobileTranscriptReady:
			initSnap := snapMemo.Peek()
			frame := ui.Column().Key("session-entry:"+viewKey+":transcript").Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0))
			if rt.emergingFade {
				emergingAnim := ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
				rt.emergingAnim = ui.NewAnimated(0, emergingAnim)
				rt.emergingAnim.Animate(1, emergingAnim)
				frame.Style(ui.LiveOpacity(rt.emergingAnim.Get))
				ui.Watch(rt.emergingAnim.Settled, func(settled, _ bool) {
					if settled {
						rt.emergingFade = false
					}
				})
			}
			frame.Children(func() {
				listItemsFn := func() []mobileTranscriptItem {
					return snapMemo.Get().listItems
				}
				listEl := ui.List(listItemsFn, func(it mobileTranscriptItem) string { return it.key }, func(it mobileTranscriptItem, listRow ui.ListRow) {
					rk := it.key
					ui.DynamicOn(func() uint64 {
						return snapMemo.Get().rowHash[rk]
					}, func(_ uint64) {
						snap := snapMemo.Peek()
						index, ok := snap.rowIndex[rk]
						if !ok {
							return
						}
						state.process.TrackRow(index, listRow)
						session := snap.session
						find := snap.find
						detail := snap.detail
						warningItem := snap.warningItem
						stop := snap.stop
						timeline := snap.timeline
						compaction := snap.compaction
						newer := snap.newer
						reduceMotion := snap.reduceMotion
						historyVisual := snap.historyVisual
						historyPose := snap.historyPose
						presentConnected := snap.presentConnected
						items := snap.items
						transcript := snap.transcript
						liveCompaction := snap.liveCompaction
						submissionCaption := snap.submissionCaption
						turns := snap.turns
						workTurn := snap.workTurn
						workCaption := snap.workCaption
						workStart := snap.workStart
						toolsShowProgress := snap.toolsShowProgress
						liveReasoning := snap.liveReasoning
						liveSweepStart := snap.liveSweepStart
						progressRow := snap.progressRow
						offset := snap.offset
						target := snap.target
						reveal := snap.reveal
						displayRows := snap.displayRows
						sendMotion := snap.sendMotion
						rowKeyAt := snap.rowKeyAt
						rowArrival := snap.rowArrival
						foldedHandoffFooter := snap.foldedHandoffFooter
						foldedHandoffRemaining := snap.foldedHandoffRem
						canAnimate := snap.canAnimate
						canReadReply := snap.canReadReply
						lastReply := snap.lastReply
						readVisit := &rt.readVisit
						startGap := snap.startGap
						userEditSource := snap.userEditSource
						userEditBase := snap.userEditBase
						listBounds := snap.listBounds
						current := snap.current
						if index < offset {
							a.transcriptHistoryControl(parent, detail, prefetch, transcriptOlder, current)
							return
						}
						displayIdx := index - offset
						if displayIdx == len(displayRows) {
							a.transcriptHistoryControl(parent, detail, prefetch, transcriptNewer, current)
							return
						}
						d := displayRows[displayIdx]
						entry := d.row
						baseIdx := d.baseIndex
						atEnd := !newer && displayIdx+1 == len(displayRows)
						previewTail := preview != nil && atEnd
						if d.kind == mobileRowToolGap {
							ui.Box().Key(rowKeyAt(index)).Style(style.Width(style.Fill), style.Height(transcriptTurnGap-transcriptItemGap)).PassThrough(true)
							return
						}
						if d.kind == mobileRowToolHeading || d.kind == mobileRowToolItem || d.kind == mobileRowToolStatus {
							lastInGroup := displayIdx+1 >= len(displayRows) || displayRows[displayIdx+1].baseIndex != baseIdx || displayRows[displayIdx+1].kind == mobileRowToolGap
							groupBottom := float32(transcriptItemGap / 2)
							if previewTail {
								groupBottom = transcriptItemGap
							}
							closingStatusMorph := d.morph != nil && d.morph.keepStatus && !d.group.Open && d.morphP > 0
							var topPad, bottomPad float32
							switch d.kind {
							case mobileRowToolHeading:
								topPad = transcriptItemGap / 2
								if closingStatusMorph {
									bottomPad = d.morph.closingHeadingBottom(c.Now())
								} else if lastInGroup {
									bottomPad = groupBottom
								} else {
									bottomPad = transcriptItemGap / 2
								}
							case mobileRowToolItem:
								if !closingStatusMorph {
									if d.groupPos == 0 {
										topPad = mobileToolRowGap - transcriptItemGap/2
									}
									if lastInGroup {
										bottomPad = groupBottom
									}
								}
							case mobileRowToolStatus:
								if closingStatusMorph {
									topPad = d.morph.closingStatusTop(c.Now())
								} else if d.outside {
									start := float32(transcriptItemGap - transcriptItemGap/2)
									target := float32(0)
									if d.groupLen == 0 {
										target = mobileToolRowGap - transcriptItemGap/2
									}
									topPad = start + (target-start)*d.reveal
								} else if arrivalP, arriving := rowArrival[d.group.Key]; arriving && d.keepStatus {
									start := float32(transcriptItemGap / 2)
									target := float32(0)
									if d.groupLen == 0 {
										target = mobileToolRowGap - transcriptItemGap/2
									}
									topPad = start + (target-start)*arrivalP
								} else if d.groupLen == 0 {
									topPad = mobileToolRowGap - transcriptItemGap/2
								}
								if lastInGroup {
									bottomPad = groupBottom
								}
								if d.hasOutgoing {
									topPad *= d.outgoingSlot
									bottomPad *= d.outgoingSlot
								}
							}
							content := mobileContent(contentMaxWidth).Key(rowKeyAt(index)).Style(style.Padding(topPad, pageInset, bottomPad))
							if d.kind == mobileRowToolHeading {
								groupKey := d.group.Key
								pad := topPad
								content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
									rowBounds[groupKey] = ui.Rect{X: r.X, Y: r.Y + pad, W: r.W, H: r.H - pad}
								})
							} else if d.kind == mobileRowToolStatus {
								if d.group.Live {
									state.process.ExpandedIndicator(content, topPad, "", "")
								}
								statusKey := transcriptToolStatusKey(d.group.Key)
								pad := topPad
								content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
									rowBounds[statusKey] = ui.Rect{X: r.X, Y: r.Y + pad, W: r.W, H: r.H - pad}
								})
							}
							if arrivalP, arriving := rowArrival[d.group.Key]; arriving {
								if d.kind == mobileRowToolHeading || d.kind == mobileRowToolItem {
									content.Style(ui.LiveOpacity(arrivalP))
									if d.kind == mobileRowToolItem && !reduceMotion {
										content.Style(style.Y(-4 * (1 - arrivalP)))
									}
								}
							}
							if historyVisual != nil && historyVisual.rowExits(entry, items) {
								keyID := d.group.Key
								if d.kind == mobileRowToolItem {
									keyID = items[d.itemIndex].ID
								}
								historyVisual.paint(content, keyID, historyPose)
							}
							content.Children(func() {
								var decorate func(domain.Item) *markdown.RangeDecoration
								if find != nil && find.run != nil && find.run.mark != nil {
									decorate = func(item domain.Item) *markdown.RangeDecoration {
										return find.decoration(item, state, content.Bounds)
									}
								}
								switch d.kind {
								case mobileRowToolHeading:
									a.toolGroupHeading(d, timeline, state, dock, index, startGap, workCaption, workStart, toolsShowProgress)
								case mobileRowToolItem:
									a.toolGroupItem(parent, session, items[d.itemIndex], d, lastInGroup, timeline, state, index, topPad, liveCompaction, target, reveal, func(id string) bool { return tail.reasoningFresh[id] }, decorate)
								case mobileRowToolStatus:
									if fh, u := timeline.activeIndicatorHandoff(d.group.Key); d.group.Live && !d.hasOutgoing && fh != nil && fh.Glide != nil && d.group.Open {
										g := fh.Glide
										mobileTranscriptProgressWithGlide(state, timeline, mobileProgressStatus{caption: d.trailing.phase, started: d.trailing.started, live: true, sweeping: true}, d.sweepStart, d.group.Key, fh, u, g.OriginY, g.OriginScrollY, g.OriginX, fh.FromLabel(), g.Fraction(c.Now(), reduceMotion), nil)
									} else if d.group.Live && !d.hasOutgoing && steer.toolOnly && steer.active(c.Now()) && steer.glide.OriginY > 0 {
										g := steer.glide
										mobileTranscriptProgressWithGlide(state, timeline, mobileProgressStatus{caption: d.trailing.phase, started: d.trailing.started, live: true, sweeping: true}, d.sweepStart, nil, nil, 1, g.OriginY, g.OriginScrollY, g.OriginX, timeline.prevFooterCaption, g.Fraction(c.Now(), reduceMotion), nil)
									} else {
										a.toolGroupStatus(d, timeline)
									}
								}
							})
							return
						}
						if entry.Footer != "" && entry.Receipt.BeforeInput == "" && state.process.Live == entry.Footer && workCaption != waitingForRequest {
							completion = conversationui.ReplyHandoff{}
							processAnswer = ""
							if state.process.LiveAnswer {
								processAnswer = entry.Footer
							}
							slot := ui.Column().Key(rowKeyAt(index))
							if progress := state.process.LiveCloseProgress(); progress != nil {
								height := liveFooterHeight
								slot.Style(style.Height(func() style.Length { return style.Px(height * (1 - ui.EaseOut(progress()))) }))
							} else {
								slot.Style(style.Height(0))
							}
							return
						}
						if entry.Footer != "" {
							rowKey := rowKeyAt(index)
							if baseIdx == foldedHandoffFooter {
								if foldedHandoffRemaining <= 0 {
									ui.Column().Key(rowKey).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.Height(0)).Hidden(true)
									return
								}
								statusFont := mobileStatusFont(mobileToolTextSize)
								baseHeight := mobileStatusLineHeight(statusFont) + transcriptItemGap
								shell := ui.Column().Key(rowKey).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.Height(baseHeight*foldedHandoffRemaining), style.Opacity(foldedHandoffRemaining))
								shell.Children(func() {
									mobileContent(contentMaxWidth).Style(style.Padding(transcriptItemGap/2, pageInset, transcriptItemGap/2)).Children(func() {
										turn := turns[entry.Footer]
										_, start, live := a.liveTurnStatus(sid, turn, detail.Requests, items, presentConnected)
										status := timeline.prevFooterCaption
										if status == "" {
											status = "进行中"
										}
										mobileReplyProgress(status, start, nil, live, liveSweepStart)
									})
								})
								return
							}
							turn := turns[entry.Footer]
							receipt := entry.Receipt
							intermediate := receipt.BeforeInput != ""
							hold := !intermediate && turn.Status == domain.ExecutionCompleted && tail.holdReceipt(turn.ID, "")
							fromProcess := !intermediate && processAnswer == entry.Footer
							if fromProcess {
								if hold {
									ui.Column().Key(rowKey).Style(style.Height(0))
									return
								}
								processAnswer = ""
							}
							settled := baseIdx != progressRow && !hold && (intermediate || !turn.Status.Active() && turn.Status != domain.ExecutionInterrupted)
							bottom := float32(transcriptItemGap / 2)
							if previewTail {
								bottom = transcriptItemGap
							} else if baseIdx != progressRow && (receipt.BeforeInput != "" || baseIdx+1 < len(transcript) && transcript[baseIdx+1].Footer == "" && items[transcript[baseIdx+1].First].Kind == "user") {
								bottom = transcriptTurnGap - transcriptItemGap/2
							}
							footerKey := rowKey
							if settled {
								footerKey = fmt.Sprintf("%v:settled-footer", rowKey)
							}
							if snap.keepSteerProgress && intermediate && receipt.BeforeInput == steer.insertion {
								frame := ui.Column().Key(footerKey).Style(style.Width(style.Fill), style.Overflow(style.Clip))
								conversationui.AnimatedContentHeight(frame, nil, false, conversationui.IndicatorSteerDuration, func() {
									mobileContent(contentMaxWidth).Style(style.Padding(transcriptItemGap/2, pageInset, bottom)).Children(func() {
										a.replyFooter(parent, sid, turn, receipt, historyActions, "", previewTail)
									})
								})
								return
							}
							fadeStyle := style.Of()
							revealReceipt := fromProcess && settled && canAnimate && atEnd && turn.Status == domain.ExecutionCompleted
							if revealReceipt {
								fadeStyle = mobileFeedbackFade(conversationui.ReplyHandoffDuration)
							} else if settled && canAnimate && !intermediate && atEnd && turn.Status == domain.ExecutionCompleted {
								left := pageInset + max(0, listBounds().W-contentMaxWidth)/2
								fadeStyle = completion.Crossfade(turn.ID, left, transcriptItemGap/2, drawOutgoingReplyStatus)
							} else if settled && canAnimate && (atEnd || intermediate) {
								if delay := sendMotion.replyFooterDelay(receipt.BeforeInput); delay > 0 {
									// Give the expanding row room to paint its full status line.
									fadeStyle = style.Of(
										style.Enter(style.Opacity(0)),
										style.Exit(style.Opacity(0)),
										ui.Animate(&ui.Transition{
											Animation: ui.Animation{Duration: mobileReplyFade, Delay: delay, Ease: ui.EaseOut},
											Opacity:   true,
											ExitDelay: -1,
										}),
									)
								} else {
									fadeStyle = mobileFeedbackFade(mobileReplyFade)
								}
							}
							top := float32(transcriptItemGap / 2)
							if baseIdx == progressRow && timeline.pinnedProse {
								// The expanded group status has no top padding. Introduce
								// the footer gap along with the first line of prose.
								if closing := timeline.closingProseGroup(); closing != nil {
									remaining, _ := closing.sample(c.Now())
									top *= 1 - remaining
								}
							}
							footer := mobileContent(contentMaxWidth).Key(footerKey).Style(fadeStyle)
							if baseIdx == progressRow {
								footer.DrawOver(func(_ *ui.Painter, r ui.Rect) { liveFooterHeight = r.H })
							}
							if receipt.PendingAnswer {
								footer.Style(style.Invisible(true)).IgnoreInput(true).AccessHidden(true)
							}
							if historyVisual != nil && baseIdx != progressRow && historyVisual.rowExits(entry, items) {
								historyVisual.paint(footer, entry.Footer, historyPose)
							}

							if hold && atEnd {
								// The remaining streamed text can outlast the live turn.
								// Keep sampling the visible row with its clock stopped.
								footer.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
									completion.Observe(c.Now(), turn.ID, "正在回复", turn.StartedAt, turn.CompletedAt, liveSweepStart)
								})
							}
							if !intermediate && canReadReply && !hold {
								a.observeReadCompletion(footer, state, session, turn, readVisit)
							}
							buildFooter := func() {
								if baseIdx == progressRow {
									runAnim := ui.Transition{
										Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut},
										Opacity:   true,
									}
									enterAttr := style.Of()
									if canAnimate && !steer.toolOnly && timeline.handoff == nil {
										if motion := sendMotion.motionFor(entry.Receipt.AfterInput); motion != nil && motion.steer && !(motion.opensProgressSpace && conversationui.TranscriptScrollable(state.ScrollState())) {
											if delay := sendMotion.replyFooterDelay(entry.Receipt.AfterInput); delay > 0 {
												enterAttr = style.Enter(style.Opacity(0))
												runAnim.Animation.Delay = delay
												runAnim.ExitDelay = -1
											}
										}
									}
									turnFooterKey := "turn-footer:" + workTurn.ID
									running := ui.Column().Key("running-footer").Style(
										style.Width(style.Fill),
										enterAttr,
										style.Exit(style.Opacity(0)),
										ui.Animate(&runAnim),
									).DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
										current := snapMemo.Peek()
										if bounds.H <= 0 || current.mode != mobileTranscriptReady || current.progressRow < 0 {
											return
										}
										if current.animateArrivals {
											steer.observeRunning(current.transcript[current.progressRow])
										}
										if current.footerStatus.live && current.workTurn.ID != "" {
											completion.Observe(c.Now(), current.workTurn.ID, current.footerStatus.caption, current.footerStatus.started, nil, current.liveSweepStart)
										}
										current.timeline.prevFooterCaption = current.footerStatus.caption
										if initial.caption != "" {
											rt.firstStatus = current.footerStatus
										} else if initial.key != "" {
											rt.firstStatus = mobileProgressStatus{}
										}
										rowBounds["turn-footer:"+current.workTurn.ID] = bounds
									})
									fh, fhU := timeline.activeIndicatorHandoff(turnFooterKey)
									var glideOriginY, glideOriginScrollY, glideOriginX float32
									var glideFromLabel string
									var glideU float32 = 1
									if steer.toolOnly && steer.active(c.Now()) {
										statusFont := mobileStatusFont(mobileToolTextSize)
										p := steer.progress()
										running.Style(style.Height(mobileStatusLineHeight(statusFont) * p))
										glideU = conversationui.SteerGlideFraction(steer.started, c.Now())
										glideOriginY, glideOriginScrollY, glideOriginX = steer.glide.OriginY, steer.glide.OriginScrollY, steer.glide.OriginX
										glideFromLabel = timeline.prevFooterCaption
										if steer.tool != nil {
											glideFromLabel = steer.tool.phase
										} else if steer.reasoning != nil {
											glideFromLabel = steer.reasoning.phase
										}
									} else if timeline.handoff != nil && timeline.handoff.Turn == workTurn.ID {
										glideU = timeline.handoff.Fraction(c.Now())
										glideOriginY = timeline.handoff.OriginY
										glideOriginScrollY = timeline.handoff.OriginScrollY
										glideOriginX = timeline.handoff.OriginX
										glideFromLabel = timeline.handoff.Label
									} else if fh != nil && fh.Glide != nil && fh.Glide.OriginY > 0 {
										if gu := fh.GlideFraction(c.Now(), reduceMotion); gu < 1 {
											glideU = gu
											glideOriginY = fh.Glide.OriginY
											glideOriginScrollY = fh.Glide.OriginScrollY
											glideOriginX = fh.Glide.OriginX
											glideFromLabel = fh.FromLabel()
											// Match macOS view.go: expand footer height smoothly from 0 -> lineHeight
											// in lockstep with the downward compaction/reasoning glide.
											statusFont := mobileStatusFont(mobileToolTextSize)
											lineH := mobileStatusLineHeight(statusFont)
											height := lineH * ui.EaseOut(gu)
											running.Style(style.MinHeight(0), style.Height(height))
										}
									}
									running.Children(func() {
										if !presentConnected && submissionCaption == "" {
											a.disconnectedReplyProgress()
											return
										}
										status, read := snap.footerStatus, footerStatusMemo.Get
										// Promotion changes the conversation shell. Seed the new
										// caption slot from the last painted provisional footer.
										if prev := rt.firstStatus; initial.key != "" && prev.caption != "" && !reduceMotion && fh == nil && glideU >= 1 {
											status = prev
											promoted := ui.NewSignal(false)
											ui.OnFrame(func(ui.Frame) bool { promoted.Set(true); return false })
											read = func() mobileProgressStatus {
												if !promoted.Get() {
													return prev
												}
												return footerStatusMemo.Get()
											}
										}
										progress := func() {
											mobileTranscriptProgressWithGlide(state, timeline, status, liveSweepStart, turnFooterKey, fh, fhU, glideOriginY, glideOriginScrollY, glideOriginX, glideFromLabel, glideU, read)
										}
										style := mobileProcessLineStyle()
										if !state.process.ClosingLine(workTurn.ID, style, progress, func() {
											paintMobileToolChevron("进行中", style.Font, -90, nil)
										}) {
											progress()
										}
									})
									return
								}
								if intermediate {
									a.replyFooter(parent, sid, turn, receipt, historyActions, "", previewTail)
									return
								}
								if turn.StopReason == "" && a.toolStopFooter(parent, sid, turn, receipt, historyActions, previewTail, stop, timeline.toolStop) {
									return
								}
								a.turnReceipt(parent, sid, turn, receipt, detail.Requests, items,
									historyActions, hold, toolsShowProgress && turn.ID == workTurn.ID, previewTail, workCaption, liveSweepStart, presentConnected)
							}
							padding := style.Padding(top, pageInset, bottom)
							if revealReceipt {
								footer.Style(style.Overflow(style.Clip))
								conversationui.AnimatedContentHeight(footer, nil, false, conversationui.ReplyHandoffDuration, func() {
									ui.Column().Style(style.Width(style.Fill), padding).Children(buildFooter)
								}).OnDelta(func(delta float32) {
									if delta != 0 && state.el != nil {
										state.el.ResetFollowBaseline()
									}
								})
							} else {
								footer.Style(padding).Children(buildFooter)
							}
							return
						}
						first, end := entry.First, entry.End
						item := items[first]
						rowKey := rowKeyAt(index)
						bottom := float32(transcriptItemGap / 2)
						if previewTail {
							bottom = transcriptItemGap
						} else if end < len(items) && items[end].Kind == "user" && item.Kind != "user" &&
							baseIdx+1 < len(transcript) && transcript[baseIdx+1].Footer == "" {
							bottom = transcriptTurnGap - transcriptItemGap/2
						}
						content := mobileContent(contentMaxWidth).Key(rowKey).Style(style.Padding(transcriptItemGap/2, pageInset, bottom))
						if item.Kind == conversationui.ProcessHeader {
							content.Children(func() {
								a.processHeader(sid, state, timeline, index, item, snap.turns[item.TurnID].Status == domain.ExecutionCompleted, liveSweepStart, footerStatusMemo.Get, func() string {
									current := snapMemo.Get()
									if pos, ok := current.rowIndex[rk]; ok && pos >= current.offset && pos-current.offset < len(current.displayRows) {
										idx := current.displayRows[pos-current.offset].row.First
										if idx >= 0 && idx < len(current.items) && current.items[idx].ID == item.ID {
											return current.items[idx].Name
										}
									}
									return item.Name
								})
							})
							return
						}
						if item.Presentation == "compaction" || domain.ReasoningSummary(item) {
							boundKey := item.ID
							if item.Presentation == "compaction" {
								boundKey = compaction.rowKey(item.ID)
							}
							const pad = float32(transcriptItemGap) / 2
							state.process.StandaloneIndicator(content, pad, boundKey, timeline.indicatorState.PrevOwner)
							content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
								rowBounds[boundKey] = ui.Rect{X: r.X, Y: r.Y + pad, W: r.W, H: r.H - pad}
							})
						}
						var historyRow ui.Element
						if historyActions && item.Kind == "user" {
							content.Ref(&historyRow)
						}
						if historyVisual != nil {
							if historyVisual.rowExits(entry, items) {
								historyVisual.paint(content, item.ID, historyPose)
							} else if historyVisual.bound && item.ID == historyVisual.preview.ID {
								content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
									if viewport := listBounds(); viewport.H > 0 && r.H > 0 {
										historyVisual.y = r.Y - viewport.Y
									}
								})
							}
						}
						if arrivalP, arriving := rowArrival[rowKey]; arriving && !reduceMotion && state.process.StreamingAnswer(&item) {
							// The Markdown spring owns the entire text height. Only
							// the surrounding spacing uses the row entrance.
							content.Style(style.Dynamic(func() style.Attr {
								p, ok := snapMemo.Get().rowArrival[rowKey]
								if !ok {
									p = 1
								}
								return style.Padding(transcriptItemGap/2*p, pageInset, bottom*p)
							}))
						} else if arriving && !reduceMotion && item.Kind == "user" {
							content.Style(ui.LiveOpacity(arrivalP), style.Y(12*(1-arrivalP)))
						} else if arriving && !reduceMotion && item.Kind == "request" {
							content.Style(ui.LiveOpacity(.25+.75*arrivalP), style.Y(4*(1-arrivalP)))
						}
						content.Children(func() {
							var decorate func(domain.Item) *markdown.RangeDecoration
							if find != nil && find.run != nil && find.run.mark != nil {
								decorate = func(item domain.Item) *markdown.RangeDecoration {
									return find.decoration(item, state, content.Bounds)
								}
							}
							if item.Presentation == domain.GoalContinuationPresentation {
								goalContinuation(item.Name)
								return
							}
							if item.Presentation == domain.WorkContinuationPresentation {
								if item.DelegationReport != nil && len(item.DelegationReport.Events) > 0 {
									a.mobileDelegationReportRow(parent, sid, item, true, state, index)
									return
								}
								workContinuation(item.Name)
								return
							}
							if item.DelegationReport != nil && len(item.DelegationReport.Events) > 0 {
								a.mobileDelegationReportRow(parent, sid, item, false, state, index)
								return
							}
							if item.Presentation == "compaction" {
								live := liveCompaction != "" && item.ID == liveCompaction
								if action := compaction.action(session); presentConnected && action != nil && action.State.Active() && !item.Final &&
									item.ID == "context-compaction:"+action.OperationID {
									live = true
								}
								turn := turns[item.TurnID]
								clockStart := workStart
								if clockStart == nil || item.TurnID != workTurn.ID {
									clockStart = turn.StartedAt
								}
								if clockStart == nil && live && !compaction.started.IsZero() {
									startedCopy := compaction.started
									clockStart = &startedCopy
								}
								compactionStopping := stop != nil && stop.pending() && stop.turn == item.TurnID
								a.compactionRow(session, item, live, turn, clockStart, interactive, compaction, timeline, state, liveSweepStart, compactionStopping)
								return
							}
							var mark *markdown.RangeDecoration
							if decorate != nil {
								mark = decorate(item)
							}
							switch item.Kind {
							case "user", "command":
								editing := item.Kind == "user" && historyActions && preview == nil && a.model.HistoryEdits[sid].ItemID == item.ID
								restarting := historyVisual != nil && historyVisual.input.Restart && item.ID == historyVisual.input.ItemID
								if editing && !restarting {
									content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
										viewport, dockBounds := listBounds(), rt.dockEl.Bounds()
										if viewport.H > 0 && r.H > 0 {
											req := a.historyRequest(a.model.WorkKey(sid, ""))
											req.anchorY, req.hasAnchor = r.Y-viewport.Y, true
										}
										if viewport.H > 0 && dockBounds.H > 0 && rt.historyEditorFit != [2]float32{r.H, dockBounds.Y} {
											rt.historyEditorFit = [2]float32{r.H, dockBounds.Y}
											if overflow := r.Y + r.H - dockBounds.Y; overflow > 0 {
												state.ScrollToRowWithinContent(index, max(8, r.Y-viewport.Y-overflow-8), mobilePositionMotion())
												a.post(func() { a.bump(a.transcriptRev(sid)) })
											}
										}
									})
								}
								render := func(morphing bool) {
									if editing && !restarting && a.historyEditor(parent, session, item) {
										return
									}
									runs := mobileclient.SentMessageRuns(item)
									message := sentMessageText(runs)
									if item.Kind == "command" && item.Presentation == "compact" {
										message = "压缩上下文"
										compactCommandChip(message)
									} else {
										if item.Kind == "command" && item.Name != "" {
											message = item.Name
										}
										a.transcriptUserBubble(parent, session, item, runs, mark, sendMotion, morphing)
									}
									var edit func()
									canEdit := false
									if item.Kind == "user" && historyActions && !userEditSource.Archived {
										source := userEditSource
										canEdit = userEditBase && detail.EditItemRestriction(item, a.model.SessionReadiness(source).Capabilities) == ""
										edit = func() {
											if !a.visibleLinkSource(parent, source) || a.detachedHistoryEdit(sid).ItemID != "" {
												return
											}
											if err := a.model.BeginSessionHistoryEdit(sid, item); err != nil {
												a.model.Error = err.Error()
											} else {
												req := a.historyRequest(a.model.WorkKey(sid, ""))
												bounds := historyRow.Bounds()
												req.anchorY, req.hasAnchor = bounds.Y-listBounds().Y, bounds.H > 0
												if req.hasAnchor {
													state.KeepRowWithinContent(index, req.anchorY)
												}
												a.save()
											}
											a.refresh()
										}
									}
									footerOpacity := sendMotion.actionsOpacity(item.ID)
									var footerOpacityFn func() float32
									if preview == nil {
										if op := a.asyncAnswers.ActionsOpacity(c, item); op < 1 {
											alphaSig := ui.NewSignal(min(footerOpacity, op))
											loop := ui.OnFrame(func(f ui.Frame) bool {
												cur := min(footerOpacity, a.asyncAnswers.ActionsOpacity(c, item))
												alphaSig.Set(cur)
												if cur >= 1 {
													return false
												}
												return a.asyncAnswers.InFlight(item.ID, f.Now, ui.Untrack(c.Preferences).ReduceMotion)
											})
											if !a.asyncAnswers.InFlight(item.ID, c.Now(), ui.Untrack(c.Preferences).ReduceMotion) {
												loop.Stop()
											}
											ui.Watch(a.transcriptRev(sid).Get, func(_, _ uint64) {
												cur := min(footerOpacity, a.asyncAnswers.ActionsOpacity(c, item))
												alphaSig.Set(cur)
												if cur < 1 && a.asyncAnswers.InFlight(item.ID, c.Now(), ui.Untrack(c.Preferences).ReduceMotion) {
													loop.Start()
												}
											})
											footerOpacityFn = alphaSig.Get
										}
									}
									if footerOpacityFn == nil && footerOpacity < 1 {
										footerOpacityFn = ui.NewMemo(func() float32 {
											sendMotion.frames.Get()
											return sendMotion.actionsOpacity(item.ID)
										}).Get
									}
									userMessageFooterReactive(message, item.SentAt, item.Kind == "user" && item.Status == "failed", edit, canEdit && !restarting, previewTail, footerOpacity, footerOpacityFn)
								}
								if preview != nil || item.Kind != "user" {
									render(false)
								} else {
									mobileHistoryMessageHeight(editing, restarting, render, state)
								}
							case "assistant":
								turn, hasTurn := turns[item.TurnID]
								if item.PlanProposal != nil {
									a.mobileProposedPlanCard(parent, session, item, interactive && preview == nil, state)
								} else if len(item.Questions) != 0 {
									if preamble := mobileAssistantQuestionPreamble(item); preamble != "" {
										reply := item
										reply.Text = preamble
										var layout mobileEmbedLayout
										a.drawTranscriptMarkdown(parent, session, float32(a.model.Preferences.ReplySize), mark, func(options *markdown.Options) {
											tail.draw(reply, options, state, &layout)
										}, &layout)
									}
									entering := false
									if entry := tail.streams[item.ID]; entry != nil {
										entering = entry.questions.TakeEntrance()
									}
									a.asyncQuestionCards(parent, session, item, func(qid string) string {
										return snapMemo.Get().questionStatuses[qid]
									}, interactive && preview == nil, entering, state)
								} else if item.Text != "" {
									reply := item
									if item.ID == warningItem {
										var regional bool
										reply.Text, regional = conversationui.SplitRegionalAccessWarning(item)
										if !regional {
											reply.Text, _, _ = conversationui.SplitAntigravityQuotaWarning(a.model.Readiness.HarnessKind(session.HarnessID), item)
										}
									}
									var layout mobileEmbedLayout
									var streamSig *mobileStreamItemSignals
									blocks, trailingArtideck, hasInPlace := a.splitMobileArtideckBlocks(reply.Text, item.Final)
									if !hasInPlace && reply.Text == item.Text {
										streamSig = a.streamItemSigSeeded(mobileStreamItemKey(sid, item.ID), item.Text, item.Final)
									}
									// Keep the same container ("artideck-reply-blocks") and stable segment key ("md:0")
									// from frame 1 so standalone link promotion never remounts preceding prose.
									ui.Column().Key("artideck-reply-blocks").Style(style.Width(style.Fill), style.Gap(mobileArtideckReplyCardGap)).Children(func() {
										if hasInPlace {
											for bi, blk := range blocks {
												if blk.Link != nil {
													slotKey := item.ID + ":" + app.ArtideckLinkKey(*blk.Link)
													a.mobileArtideckCard(parent, session, slotKey, *blk.Link)
													continue
												}
												if bi == len(blocks)-1 {
													seg := reply
													seg.Text = blk.Markdown
													a.drawTranscriptMarkdown(parent, session, float32(a.model.Preferences.ReplySize), mark, func(options *markdown.Options) {
														local := cloneMobileMarkdownOptions(options)
														if interactive && preview == nil {
															a.bindInteractive(parent, &local, detail, item, draft, blk.StartOffset, func() (string, bool) { return seg.Text, item.Final })
														}
														tail.draw(seg, &local, state, &layout)
													}, &layout)
												} else {
													a.drawTranscriptMarkdown(parent, session, float32(a.model.Preferences.ReplySize), mark, func(options *markdown.Options) {
														local := cloneMobileMarkdownOptions(options)
														if interactive && preview == nil && reply.Text == item.Text {
															a.bindInteractive(parent, &local, detail, item, draft, blk.StartOffset, func() (string, bool) { return blk.Markdown, item.Final })
														}
														markdown.View(blk.Markdown, &local).Selectable()
													}, &mobileEmbedLayout{list: state})
												}
											}
											return
										}
										a.drawTranscriptMarkdown(parent, session, float32(a.model.Preferences.ReplySize), mark, func(options *markdown.Options) {
											local := cloneMobileMarkdownOptions(options)
											if preview == nil && interactive && streamSig != nil {
												a.bindInteractive(parent, &local, detail, item, draft, 0, func() (string, bool) { return streamSig.text.Get(), streamSig.done.Get() })
											}
											tail.draw(reply, &local, state, &layout, streamSig)
										}, &layout)
									})
									if len(trailingArtideck) > 0 {
										a.mobileArtideckTrailingCards(parent, session, item.ID, trailingArtideck)
									}
								}
								a.contentParts(parent, session, item.Parts, state)
								for _, attachment := range item.Attachments {
									if parent == nil || attachment.InlineReference() {
										continue
									}
									if imageAttachment(attachment) {
										a.transcriptImageAttachment(parent, session, attachment, false, state)
										continue
									}
									att := attachment
									action(att.Name, func() {
										a.openAttachment(parent, a.sessionByID(session.ID), att)
									})
								}
								if item.Truncated {
									label("内容过长，已截断显示", captionTextSize, p.secondary)
								}
								if item.Final && !hasTurn && (!session.Status.Active() || item.ID != lastReply.ID) {
									// A reply from old history can have a message but no turn
									// metadata. Its actions and unknown fields are still useful.
									turn.ID = item.TurnID
									ui.Column().Key("reply-footer").Style(style.Width(style.Fill), style.Margin(transcriptItemGap, 0, 0)).Children(func() {
										if tail.holdReceipt(turn.ID, item.ID) {
											mobileReplyProgress("正在回复", nil, nil, true)
										} else {
											receipt := mobileclient.ReplyReceipt{Reply: []string{item.Text}}
											a.replyFooter(parent, sid, turn, receipt, historyActions, "", previewTail)
										}
									})
								}
							case "request":
								if item.AutoApprovalReview != nil {
									a.mobileAutoApprovalReviewCard(item)
								} else {
									a.requestSource(parent, sid, item, detail.Requests, historyActions, tail.receiptProgress(item.ID), nil, state)
								}
							case "request_result":
								a.requestResult(parent, session, item, tail.receiptProgress(item.ID), state)
							case "system":
								if item.SystemNotice != nil {
									a.mobileSystemNoticeItem(item)
								} else if item.Text != "" {
									label(item.Text, mobileToolTextSize, p.secondary).Style(style.FixedLineHeight(mobileStatusLineHeight(mobileStatusFont(mobileToolTextSize)))).Selectable()
								}
							case "activity", "reasoning":
								if item.SystemNotice != nil {
									a.mobileSystemNoticeItem(item)
									break
								}
								if item.AutoApprovalReview != nil {
									a.mobileAutoApprovalReviewCard(item)
									break
								}
								if item.PlanProposal != nil {
									a.mobileProposedPlanCard(parent, session, item, interactive && preview == nil, state)
									break
								}
								if item.McpApp != nil {
									a.mobileMcpAppSurfaceCard(item)
									break
								}
								var body *bool
								if target != "" || mark != nil {
									body = timeline.bodies[item.ID]
								}
								if domain.ReasoningSummary(item) {
									if steer.active(c.Now()) && steer.reasoning != nil && item.ID == steer.reasoning.groupKey {
										statusFont := mobileStatusFont(mobileToolTextSize)
										remaining := 1 - steer.progress()
										outOp := steer.outgoingOpacity()
										if steer.toolOnly {
											outOp = 0
										}
										ui.Column().Key("steer-reasoning-out").Style(style.Width(style.Fill), style.Overflow(style.Clip), style.Height(mobileStatusLineHeight(statusFont)*remaining), style.Opacity(outOp)).Children(func() {
											if outOp > 0 {
												a.reasoningItem(parent, session, item, body, mark, true, steer.reasoning.phase, steer.reasoning.started, state, timeline, false)
											}
										})
									} else {
										itemLiveFn := func() (domain.Item, bool) {
											cur := snapMemo.Get()
											if curIdx, ok := cur.rowIndex[rk]; ok && curIdx >= cur.offset && curIdx-cur.offset < len(cur.displayRows) {
												cd := cur.displayRows[curIdx-cur.offset]
												if cd.kind == mobileRowNormal && cd.row.Footer == "" && cd.row.First < len(cur.items) {
													ci := cur.items[cd.row.First]
													if ci.ID == item.ID {
														return ci, ci.ID == cur.liveReasoning
													}
												}
											}
											return item, item.ID == liveReasoning
										}
										a.reasoningItem(parent, session, item, body, mark, item.ID == liveReasoning, workCaption, workStart, state, timeline, tail.reasoningFresh[item.ID], workCaptionMemo.Get, itemLiveFn)
									}
								} else {
									a.toolItem(parent, session, item, body, mark, false, state)
								}
							default:
								if item.SystemNotice != nil {
									a.mobileSystemNoticeItem(item)
								} else if item.AutoApprovalReview != nil {
									a.mobileAutoApprovalReviewCard(item)
								} else if item.PlanProposal != nil {
									a.mobileProposedPlanCard(parent, session, item, interactive && preview == nil, state)
								} else if item.McpApp != nil {
									a.mobileMcpAppSurfaceCard(item)
								} else {
									if item.Text != "" {
										label(item.Text, 13, p.secondary).Selectable()
									}
									a.contentParts(parent, session, item.Parts, state)
								}
							}
						})
					})
				})
				listEl.Keep(state.process.IndicatorRows).FollowEnd()
				if initSnap.newer || !initSnap.wasFollowingEnd {
					listEl.HoldPlace()
				}
				state.attach(listEl)
				state.SetEndOverlay(dock)
				list := listEl.Key(viewKey).Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(initSnap.startGap, 0, initSnap.endGap))
				if preview != nil {
					// Resizing a read-only preview should not flash a scroll indicator.
					list.Scrollbars(false)
				}
				// Keep the initial alignment for this mount. Even the completed
				// window may fit above the dock after tool groups are folded.
				if initSnap.historyPreview {
					list.Style(style.Justify(style.End))
				}
				list.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					snap := snapMemo.Peek()
					if preview != nil {
						// The last row may be pinned to a short viewport. Measure the
						// laid-out rows, including the history above its visible top.
						height := listEl.ContentHeight()
						preview.fitHeight((r.Y + height) * ui.Untrack(c.Zoom))
						if height <= r.H+0.5 && snap.detail.History != nil && snap.detail.History.Older {
							preview.fillEarlier()
						}
					}
					if snap != nil && snap.timeline != nil {
						snap.timeline.rowBounds = rowBounds
						snap.timeline.scrollY, _ = state.ScrollEdges()
						snap.timeline.viewport = r
					}
				})
				wasNewer := initSnap.newer
				// The mounted list owns the read. Effect reruns on scroll and
				// pending-state updates must keep the direction and request.
				ui.OnCleanup(prefetch.stop)
				ui.Effect(func() {
					snap := snapMemo.Get()
					if snap.mode != mobileTranscriptReady {
						return
					}
					if !wasNewer && snap.newer {
						listEl.HoldPlace()
					}
					wasNewer = snap.newer
					listEl.SkipAnchor(snap.skipAnchor)
					a.prefetchTranscript(list, state, prefetch, parent, snap.detail, snap.current, parent != nil && preview == nil && historyActions && snap.find == nil && !snap.reveal)
				})
			})
		}
	})

	if !interactive {
		return nil
	}
	return func() {
		ui.Show(func() bool {
			snap := snapMemo.Get()
			if read := a.model.HistoryReads[sid]; read != nil && read.Pending && read.ReturningToLatest {
				return false
			}
			return snap.mode == mobileTranscriptReady && snap.find == nil && conversationui.ShowLatest(state.ScrollState(), state.FollowingEnd(), snap.newer)
		}, func() {
			snap := snapMemo.Peek()
			a.transcriptLatestReactive(
				dock,
				sid,
				snap.detail,
				state,
				prefetch,
				snap.newer,
				func() string { return snapMemo.Get().latestCaption },
				snap.latestStart,
				func() bool { return snapMemo.Get().latestLive },
				snap.latestPhase,
			)
		})
	}
}

func (a *mobileApp) drawComposer(parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, home, right bool) {
	a.drawComposerWithHeader(parent, session, editor, home, right, nil, newComposerDictation(a, parent))
}

func (a *mobileApp) drawComposerWithHeader(parent *mygo.Window, session domain.Session, editor *mobileDraftEditor, home, right bool, header func(), voice *composerDictation) {
	c := ui.Current()
	sig := a.signals()
	p := mobilePalette
	targetRef := editor.target
	key, sid := targetRef.key, targetRef.session
	rt := a.transcriptRuntimeFor(key)
	waitingForSession := !home && sid == ""
	// Only the document and its reference controls change identity. Keep
	// the queue, banner and composer animations mounted across both edges.
	active := ui.NewSignal(editor)
	queueMotion := &editor.queueMotion
	if !home && sid != "" {
		ui.Watch(func() string {
			sig.queueRev.Get()
			sig.composerRev.Get()
			return a.model.ActiveQueueEdit(sid).Token
		}, func(token, _ string) {
			prev := active.Peek()
			next := prev
			if token != prev.target.queueEdit {
				target := targetRef
				target.queueEdit = token
				next = a.bindDraftEditor(target)
				next.inputBounds = prev.inputBounds
				next.focused, next.keyboardVisible = prev.focused, prev.keyboardVisible
				prev.focused, prev.keyboardVisible = false, false
				queueMotion.composerHeightUntil = c.Now().Add(mobileQueueArrivalDuration)
				active.Set(next)
			}
			if !right {
				a.conversationEditor = next
			} else if a.isParallelPane() {
				a.parallelEditor = next
			}
		})
	}
	if runtime.GOOS == "android" && !home && parent != nil && parent == a.chat {
		// A popped SurfaceView can go away without sending a blur. Keep
		// the draft, but don't reopen its empty composer in the expanded state.
		ui.OnCleanup(func() {
			editor := active.Peek()
			editor.focused, editor.keyboardVisible = false, false
		})
	}
	send := &editor.sendScroll
	sendTick := send.ensureTick()
	queueMotionRev := queueMotion.rev()
	queueResize := func() bool {
		queueMotionRev.Get()
		return active.Get().target.queueEdit != "" || c.Now().Before(queueMotion.composerHeightUntil)
	}
	var parentHandle uintptr
	if parent != nil {
		parentHandle = parent.NativeHandle()
	}

	currentSession := func() domain.Session {
		if sid != "" && a.model != nil {
			if s := a.sessionByID(sid); s.ID != "" {
				return s
			}
		}
		return session
	}

	type composerLiveState struct {
		m                *app.Model
		session          domain.Session
		draftText        string
		sending          bool
		uncertain        []domain.Submission
		firstPending     bool
		firstUncertain   bool
		ready            domain.Readiness
		runtimeBlocked   bool
		config           domain.RunConfig
		modelUnavailable bool
		active           bool
		stop             *mobileSessionStop
		stopping         bool
		connected        bool
		readyPhase       bool
		saveFailed       bool
		queueEdit        app.QueueEdit
		queue            *mobileRequest
		compact          *mobileCompaction
		manualCompaction bool
		attachmentsReady bool
	}

	runConfig := func(session domain.Session) domain.RunConfig {
		if home || waitingForSession {
			return a.model.Config()
		}
		return a.model.SessionConfig(session)
	}
	readState := func() composerLiveState {
		editor := active.Get()
		m := a.model
		curSession := currentSession()
		draftText := editor.VisibleText(m, key)
		sending, _, uncertain := mobileclient.SubmissionPresentation(m, targetRef.workspace, sid)
		firstInput, firstPending := m.Pending[a.promotedDraftOperation]
		firstPending = firstPending && sid != "" && sid == a.promotedDraftSession
		firstUncertain := firstPending && m.UncertainSubmissions[firstInput.OperationID]
		if firstUncertain {
			uncertain = append(uncertain, firstInput)
		}
		ready := editor.readiness()
		runtimeBlocked := ready.State != domain.RuntimeReady
		config := runConfig(curSession)
		modelUnavailable := ready.ModelUnavailable(config.Model)
		active := curSession.Status.Active()
		stop := a.sessionStop(curSession)
		stopping := stop.pending()
		connected := m.Connected && (!right || m.ConnectionEpoch != "")
		readyPhase := m.ConnectionPhase == app.ConnectionIdle || m.ConnectionPhase == app.ConnectionSwitching
		saveFailed := a.draftSaveFailed()
		queueEdit := m.ActiveQueueEdit(sid)
		queue := a.queueRequest(sid)
		compact := a.compaction(curSession)
		work := compact.action(curSession)
		manualCompaction := work != nil && work.State.Active()
		attachmentsReady := a.preview || a.draftAttachmentsReady(editor.target)
		return composerLiveState{
			m:                m,
			session:          curSession,
			draftText:        draftText,
			sending:          sending,
			uncertain:        uncertain,
			firstPending:     firstPending,
			firstUncertain:   firstUncertain,
			ready:            ready,
			runtimeBlocked:   runtimeBlocked,
			config:           config,
			modelUnavailable: modelUnavailable,
			active:           active,
			stop:             stop,
			stopping:         stopping,
			connected:        connected,
			readyPhase:       readyPhase,
			saveFailed:       saveFailed,
			queueEdit:        queueEdit,
			queue:            queue,
			compact:          compact,
			manualCompaction: manualCompaction,
			attachmentsReady: attachmentsReady,
		}
	}

	micAvailable := ui.NewMemo(func() bool {
		if voice == nil || waitingForSession {
			return false
		}
		sig.composerRev.Get()
		sig.detailRev.Get()
		sig.queueRev.Get()
		sig.devicesRev.Get()
		a.transcriptRev(sid).Get()
		sendTick.Get()
		st := readState()
		e := active.Get()
		return !st.active && !st.sending && !st.firstPending && !st.stopping && !e.sendScroll.awaitingTurn && st.queueEdit.ID == "" &&
			!st.m.HasDraftContent(key) && e.Doc.Text().Len() == 0 && !e.Doc.Composing() && !st.m.HasPendingInputForSession(sid)
	})
	canComposeFor := func(st composerLiveState) bool {
		editor := active.Get()
		return !voice.busy() && !waitingForSession && st.connected && st.readyPhase && !st.session.ContextChanged && !a.draftSaveFailed() && st.attachmentsReady && !st.firstPending && !st.m.HasPendingInputForSession(sid) && !st.m.PermissionChangePending(sid) && st.queueEdit.ID == "" && !editor.pending() && !editor.attachmentMenuOpen && st.m.HasDraftContent(key)
	}
	canSubmitFor := func(st composerLiveState) bool {
		return canComposeFor(st) && ((!st.runtimeBlocked && !st.modelUnavailable) || mobileCompactCommand(st.m.Drafts[key]))
	}
	canStopFor := func(st composerLiveState) bool {
		return st.active && !st.stopping && st.connected && (a.preview || st.ready.Capabilities.Interrupt)
	}
	canSteerFor := func(st composerLiveState) bool {
		_, goalDraft := domain.GoalCommand(st.m.Drafts[key])
		if !st.active || st.stopping || st.manualCompaction || goalDraft || mobileCompactCommand(st.m.Drafts[key]) || !canComposeFor(st) ||
			!st.ready.Capabilities.Steer || st.m.ActiveTurnForSession(sid) == "" ||
			(st.session.Config.Model != "" && st.session.Config.Model != st.config.Model) {
			return false
		}
		// A catalog refresh can retire a model while the old process still
		// accepts input for the turn it is executing.
		if live, ok := st.ready.Sessions[sid]; ok && live.ID == targetRef.harness {
			return live.State == domain.RuntimeReady && live.Capabilities.Steer
		}
		return st.ready.State == domain.RuntimeReady && !st.modelUnavailable
	}
	canSaveQueueFor := func(st composerLiveState) bool {
		return st.connected && !a.draftSaveFailed() && st.attachmentsReady && !st.queue.busy && !active.Get().pending() &&
			st.m.HasDraftContent(key) && editableQueueItem(st.m.Details[sid].Queue, st.queueEdit.ID)
	}
	stopTurn := func() {
		st := readState()
		if canStopFor(st) && editor.current(a, parent) {
			a.stopSession(sid)
		}
	}
	submit := func(steer bool) {
		if !editor.current(a, parent) {
			return
		}
		st := readState()
		if steer && canSteerFor(st) || !steer && canSubmitFor(st) {
			a.submit(steer, editor)
		}
	}
	saveQueue := func() {
		editor := active.Get()
		st := readState()
		if editor.current(a, parent) && canSaveQueueFor(st) {
			a.saveQueueEdit(parent, st.session, editor, st.queue)
		}
	}

	// Keep the draft document synced on external updates (send clear, rollback,
	// path upload completion) without remounting richtext.EditorBase.
	ui.WatchFunc(func() [3]uint64 {
		return [3]uint64{sig.composerRev.Get(), sig.detailRev.Get(), sig.queueRev.Get()}
	}, func(_, _ [3]uint64) {
		if a.model == nil {
			return
		}
		editor := active.Peek()
		if editor.target.queueEdit != a.model.ActiveQueueEdit(sid).Token {
			return
		}
		editor.chipColors = ui.Untrack(palette)
		editor.chipColors.canvas = editor.chipColors.inset
		chip := editor.chipMaker()
		editor.Sync(a.model, key, chip)
		if editor.AdoptPathUploads(a.model, key, targetRef.device, targetRef.workspace, chip) {
			a.save()
		}
	}, nil)

	type composerKBState struct {
		keyboard      bool
		dismissed     bool
		bottomInset   float32
		expanded      bool
		kbProgressVal float32
		hasKBProgress bool
	}
	// Keyboard insets change every frame. Only recheck session configuration
	// and attachments when the underlying composer state changes.
	spaceMemo := ui.NewMemo(func() bool {
		sig.composerRev.Get()
		sig.queueRev.Get()
		sig.detailRev.Get()
		sig.devicesRev.Get()
		sig.appearanceSig.Get()
		sendTick.Get()
		st := readState()
		editor := active.Get()
		return editor.Doc.Text().Len() != 0 || len(editor.VisibleAttachments(st.m, key)) != 0 || st.queueEdit.ID != "" || st.modelUnavailable
	})
	// UIKit changes focus before it starts moving the keyboard. Keep the
	// empty composer at its current size until that motion takes over. A
	// hardware keyboard may never send a transition, so allow focus alone
	// to drive the animation after a short wait.
	waitingForKeyboard := ui.NewSignal(false)
	if runtime.GOOS == "ios" && !home {
		wasFocused := active.Peek().focused
		ui.Watch(sig.keyboardRev.Get, func(_, _ uint64) {
			// The next UIKit notification cancels the fallback, even when
			// it only announces the hardware keyboard's shortcut bar.
			editor := active.Get()
			changed := editor.focused != wasFocused
			wasFocused = editor.focused
			visible := mobileclient.ComposerKeyboardVisible(c.SafeArea().Get().Bottom * c.Zoom())
			wait := changed && editor.focused != visible && !a.splitRoot().keyboardMotion.Moving && !spaceMemo.Get()
			waitingForKeyboard.Set(wait)
			if wait {
				// A cold iPad keyboard can take over 300 ms to report its first frame.
				ui.OnCleanup(c.After(400*time.Millisecond, func() { waitingForKeyboard.Set(false) }))
			}
		})
	}
	kbMemo := ui.NewMemo(func() composerKBState {
		sig.keyboardRev.Get()
		editor := active.Get()
		needsSpace := spaceMemo.Get()
		covered := c.SafeArea().Get().Bottom
		zoom := c.Zoom()
		visibleCover := covered * zoom
		keyboard := mobileclient.ComposerKeyboardVisible(visibleCover)
		root := a.splitRoot()
		motion := root.keyboardMotion
		// The iPad hide key can finish at the shortcut bar without resigning
		// first responder. Don't let stale focus reopen the empty composer.
		hidden := editor.trackingKeyboard && motion.Morphing && !motion.Moving
		explicitDismissal := parentHandle != 0 && root.composerKeyboardDismissed == parentHandle
		dismissed := !home && !keyboard && editor.keyboardVisible && (explicitDismissal || hidden)
		if keyboard && editor.focused {
			editor.keyboardVisible = true
		}
		if !keyboard && explicitDismissal {
			root.composerKeyboardDismissed = 0
		}
		// Android ends editing through the IME event, without UIKit motion.
		if dismissed || (runtime.GOOS == "android" && !keyboard) {
			editor.keyboardVisible = false
		}
		// The hardware keyboard's shortcut bar changes the bottom inset
		// without opening a full keyboard. Let focus animate that case.
		moving := !home && motion.Moving && mobileclient.ComposerKeyboardVisible(motion.Peak)
		wasTracking := editor.trackingKeyboard
		editor.trackingKeyboard = moving && (editor.focused || editor.keyboardVisible || dismissed || wasTracking)
		bottomInset := float32(0)
		if home {
			bottomInset = composerBottomGap
		} else if runtime.GOOS == "android" && visibleCover == 0 {
			// The host already excludes tappable system bars. Keep the shadow
			// inside the canvas with the same clearance as the sides.
			bottomInset = conversationComposerInset
		} else if runtime.GOOS == "android" && visibleCover < 2*composerBottomGap {
			// A transient taskbar can report a smaller inset than its handle.
			// Keep the composer clear without moving the canvas or padding lists.
			bottomInset = min(composerBottomGap, 2*composerBottomGap-visibleCover) / zoom
		} else {
			// The keyboard extends past the bottom system bar. Keep this gap in
			// the dock so the last message follows the same geometry.
			bottomInset = composerBottomGap / zoom * min(1, max(0, (visibleCover-40)/60))
		}
		expanded := needsSpace || (editor.focused && !dismissed)
		usingKeyboardMotion := editor.trackingKeyboard && motion.Morphing && motion.Peak > motion.Bottom
		if !usingKeyboardMotion || needsSpace {
			editor.keyboardTransition = mobileclient.ComposerKeyboardTransition{}
		}
		var kbProgressVal float32
		hasKBProgress := false
		// Hand any remaining distance back to the normal animation when
		// UIKit stops reporting frames, including a partial dismissal.
		if !needsSpace && usingKeyboardMotion {
			hasKBProgress = true
			if !wasTracking {
				editor.keyboardTransition.Begin(visibleCover, motion.Bottom, motion.Peak, send.composerProgress)
			}
			kbProgressVal = editor.keyboardTransition.Progress(visibleCover, motion.Bottom, motion.Peak)
		} else if !needsSpace && waitingForKeyboard.Get() && editor.focused != keyboard {
			hasKBProgress = true
			kbProgressVal = send.composerProgress
		}
		return composerKBState{
			keyboard:      keyboard,
			dismissed:     dismissed,
			bottomInset:   bottomInset,
			expanded:      expanded,
			kbProgressVal: kbProgressVal,
			hasKBProgress: hasKBProgress,
		}
	})

	width, inset, topInset := float32(conversationComposerWidth), float32(conversationComposerInset), float32(4)
	if home {
		width, inset, topInset = draftComposerWidth, 12, 2
	}
	// Let scrollable panels give up height before the fixed input surface.
	mobileContent(width).Style(
		style.MinHeight(0),
		style.Gap(composerPanelGap),
		style.Dynamic(func() style.Attr {
			return style.Padding(topInset, inset, kbMemo.Get().bottomInset)
		}),
	).PassThrough(true).Children(func() {
		if !home && !waitingForSession {
			a.requestPanels(parent, sid, "", false)
			ui.Dynamic(func() {
				sig.detailRev.Get()
				sig.devicesRev.Get()
				sig.composerRev.Get()
				sig.overlayRev.Get()
				a.transcriptRev(sid).Get()
				st := readState()
				editor := active.Get()
				a.recoveryControls(parent, st.session, editor)
				if st.session.ContextChanged {
					a.branchContextNotice(parent, st.session, editor, right, st.connected)
				}
				a.goalControl(parent, st.session)
			})
			// While the inline editor owns the keyboard, give its actions room above
			// the ordinary composer. The queue resumes drawing as soon as focus leaves.
			showQueue := func() bool {
				sig.composerRev.Get()
				sig.detailRev.Get()
				kb := kbMemo.Get()
				return !kb.keyboard || active.Get().focused || a.model.HistoryEdits[sid].ItemID == ""
			}
			ui.Show(showQueue, func() {
				a.queueReactive(parent, currentSession(), editor, a.queueRequest(sid), func() bool {
					sig.mentionRev.Get()
					kb := kbMemo.Get()
					if !kb.keyboard {
						return false
					}
					editor := active.Get()
					if !isTablet() && editor.query.Marker != 0 && editor.query != editor.dismissed {
						return true
					}
					// A wide tablet can have very little vertical room above
					// a split keyboard. Budget for the expanded input first.
					safe := c.SafeArea().Get()
					available := c.Size().Get().Height - safe.Top - safe.Bottom
					if isTablet() {
						available -= padBarHeight()
					}
					queue := a.model.Details[sid].Queue
					row, header := queueDimensions(queue.Paused, c.Preferences().TextScale)
					input := mobileclient.ComposerGeometry(1, false, composerLineHeight(), mobileTapSize())
					rows := mobileclient.QueueViewport(len(queue.Items)) / mobileclient.QueueRowHeight
					need := topInset + header + rows*row + composerPanelGap + input.Height + kb.bottomInset
					return need > available*dockHeightPercent/100
				})
			})
			compNoticeFrame := ui.Column().Key("compaction-notice-presence:"+sid).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
			compVisible := func() bool {
				sig.detailRev.Get()
				sig.devicesRev.Get()
				sig.composerRev.Get()
				a.transcriptRev(sid).Get()
				compact := a.compaction(currentSession())
				if compact.message != "" {
					rt.compNoticeSnap = mobileCompNoticeSnap{message: compact.message, unknown: compact.phase == mobileCompactionUnknown}
					return true
				}
				return false
			}
			mobileDockPanelPresence(compNoticeFrame, compVisible, mobileReplyFade, func() {
				ui.DynamicOn(func() mobileCompNoticeSnap {
					compVisible()
					return rt.compNoticeSnap
				}, func(snap mobileCompNoticeSnap) {
					if snap.message == "" {
						return
					}
					ui.Row().Key("compaction-notice").Style(style.Align(style.Center), style.Gap(6)).Children(func() {
						label(snap.message, 12, p.warning).Style(style.Grow(1), style.MinWidth(0))
						if snap.unknown {
							action("核对压缩结果", func() {
								cur := currentSession()
								a.queryCompaction(cur, a.compaction(cur))
							}).KeepFocus().Disabled(func() bool { sig.devicesRev.Get(); return !a.model.Connected }).Style(style.Padding(0, 2, 0, 2))
						}
					})
				})
			})
		}
		ui.Dynamic(func() {
			sig.composerRev.Get()
			sig.detailRev.Get()
			sig.devicesRev.Get()
			sig.requestsRev.Get()
			st := readState()
			for _, submission := range st.uncertain {
				a.operationReceipt(parent, submission)
			}
			if len(st.uncertain) == 0 {
				a.composerOperationError(parent, active.Get(), !right || a.isParallelPane())
			}
		})
		stopFrame := ui.Column().Key("stop-feedback-presence:"+sid).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
		stopVisible := func() bool {
			sig.detailRev.Get()
			sig.devicesRev.Get()
			sig.composerRev.Get()
			a.transcriptRev(sid).Get()
			curSession := currentSession()
			stop := a.sessionStop(curSession)
			stopping := stop.pending()
			stopErrVisible := stop != nil && stop.err != ""
			stopProgVisible := !stopErrVisible && stopping && stop.turn == ""
			if stopErrVisible {
				msg := stop.problem
				if msg == "" {
					msg = stop.err
				}
				rt.stopSnap = mobileStopSnap{errMsg: msg, problem: stop.problem}
			} else if stopProgVisible {
				rt.stopSnap = mobileStopSnap{prog: true}
			}
			return stopErrVisible || stopProgVisible
		}
		mobileDockPanelPresence(stopFrame, stopVisible, mobileReplyFade, func() {
			type stopNotice struct {
				mobileStopSnap
				connected bool
			}
			ui.DynamicOn(func() stopNotice {
				stopVisible()
				return stopNotice{rt.stopSnap, a.model.Connected}
			}, func(snap stopNotice) {
				if snap.errMsg != "" {
					mobileInlinePanel().Key("stop-err-panel").Style(style.Padding(2, panelInset)).Children(func() {
						ui.Row().Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(6)).Children(func() {
							label(snap.errMsg, captionTextSize, p.warning).Role(ui.RoleStatus).Style(style.Grow(1))
							if snap.problem == "停止结果待确认" {
								if !snap.connected {
									action("重新连接", a.retryConnection).KeepFocus()
								}
							} else {
								action("重试停止", func() { a.stopSession(sid) }).Disabled(!snap.connected).KeepFocus()
							}
						})
					})
				} else if snap.prog {
					mobileProgressRow("正在停止…", nil, true, nil)
				}
			})
		})
		prepFrame := ui.Column().Key("preparing-attachment-presence:"+key).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
		mobileDockPanelPresence(prepFrame, func() bool {
			sig.composerRev.Get()
			return active.Get().preparingAttachment
		}, mobileReplyFade, func() {
			mobileProgressRow("正在处理附件…", nil, true, nil)
		})
		attachErrFrame := ui.Column().Key("attachment-error-presence:"+key).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
		attachErrVisible := func() bool {
			sig.composerRev.Get()
			editor := active.Get()
			if editor.attachmentError != "" {
				rt.attachErrSnap = editor.attachmentError
				return true
			}
			return false
		}
		mobileDockPanelPresence(attachErrFrame, attachErrVisible, mobileReplyFade, func() {
			ui.DynamicOn(func() string {
				attachErrVisible()
				return rt.attachErrSnap
			}, func(msg string) {
				if msg == "" {
					return
				}
				mobileInlinePanel().Key("attach-err-panel").Style(style.Padding(2, panelInset), style.NoShrink(true)).Children(func() {
					ui.Row().Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(6)).Children(func() {
						label(msg, captionTextSize, p.warning).Key("attach-err-msg").Style(style.Grow(1), style.MinWidth(0)).Role(ui.RoleStatus)
						iconButton("关闭附件提示", closeSymbol, 13, func() {
							active.Peek().attachmentError = ""
							a.refresh()
						}).Key("attach-err-close").KeepFocus()
					})
				})
			})
		})
		queueEditFrame := ui.Column().Key("queue-edit-banner-presence:"+sid).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
		mobileDockPanelPresence(queueEditFrame, func() bool {
			sig.queueRev.Get()
			sig.composerRev.Get()
			return a.model.ActiveQueueEdit(sid).ID != ""
		}, mobileReplyFade, func() {
			mobileInlinePanel().Key("queue-edit-banner").Style(style.Padding(6, panelInset), style.NoShrink(true)).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Icon(pencilSymbol).Style(style.Width(13), style.Height(13), style.TextColor(p.secondary)).PassThrough(true)
					oneLine("正在编辑待发消息", captionTextSize, p.secondary).Style(style.Grow(1), style.MinWidth(0))
				})
			})
		})
		ui.Dynamic(func() {
			sig.composerRev.Get()
			sig.detailRev.Get()
			sig.devicesRev.Get()
			st := readState()
			editor := active.Get()
			if st.saveFailed {
				a.draftSaveRecovery(parent, editor)
			}
			if st.connected && st.readyPhase && st.runtimeBlocked && !a.agentReadinessPending() {
				a.composerRuntimeStatus(parent, editor, st.ready.State, st.active)
			}
		})
		if !home {
			canRetryNotice := func() bool {
				st := readState()
				return st.connected && st.readyPhase && !st.firstPending && !a.draftSaveFailed() && st.m.CanRetryMessage(sid)
			}
			conversationui.ComposerNotice(conversationui.ComposerNoticeOptions{
				Warning: func() (domain.Turn, string) {
					sig.detailRev.Get()
					sig.devicesRev.Get()
					sig.composerRev.Get()
					a.transcriptRev(sid).Get()
					m := a.model
					return conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
				},
				Surface:     p.panel,
				Ink:         p.ink,
				Muted:       p.secondary,
				TextScale:   func() float32 { return c.Preferences().TextScale },
				TideWidth:   52,
				BottomGap:   0,
				RetryHeight: mobileTapSize,
				CanRetry: func() bool {
					sig.detailRev.Get()
					sig.devicesRev.Get()
					sig.composerRev.Get()
					a.transcriptRev(sid).Get()
					m := a.model
					limit, item := conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
					return (limit.ID != "" || item != "") && canRetryNotice()
				},
				OnRetry: func(button ui.Rect) {
					m := a.model
					limit, item := conversationui.ComposerWarning(m.Details[sid], m.UsageLimitForSession(sid, c.Now()), m.Readiness.HarnessKind(m.Details[sid].Session.HarnessID))
					if !editor.current(a, parent) || !canRetryNotice() || (limit.ID == "" && item == "") {
						return
					}
					in, err := m.BeginRetryMessage(sid)
					if err != nil {
						m.Error = err.Error()
						return
					}
					size := float32(m.Preferences.ReplySize) * ui.Untrack(c.Preferences).TextScale
					w := ui.ShapeText(in.Text, style.Of(style.Font(ui.Untrack(c.Theme).Font), style.FontSize(size)), 0).Width
					source := conversationui.MessageFlightOrigin(button, w+2*mobileUserBubbleInsetX, size*transcriptLeading+2*mobileUserBubbleInsetY)
					a.presentAndDeliverSubmission(editor, in, "session.submit", "", source)
				},
			}).Key("usage-limit:" + key)
			if !waitingForSession {
				a.contextUsageStrip(parent, currentSession, editor)
			}
		}
		if !home {
			a.mobileSideChatPanel(sid)
		}
		ui.DynamicOn(active.Get, func(editor *mobileDraftEditor) {
			a.mobileQuoteTray(parent, editor)
			a.pathAttachmentPanel(parent, editor)
			a.draftReferences(parent, editor)
			editor.referencePanel(a, parent)
		})

		surface, geometryMemo := mobileComposerSurface(
			key, home,
			func() bool { return kbMemo.Get().expanded },
			send,
			func() (float32, bool) {
				kb := kbMemo.Get()
				return kb.kbProgressVal, kb.hasKBProgress
			},
			queueResize,
		)
		if voice != nil {
			voice.holdHint(surface)
		}
		// Resolve wrapping once at the expanded width. Measuring the animated
		// width would retarget the height on each frame of an edit.
		size := surface.Size()
		surfaceWidth := ui.NewMemo(func() float32 { return size.Get().Width })
		growthFor := mobileComposerGrowth(send, queueResize, func() float32 {
			sig.composerRev.Get()
			sig.appearanceSig.Get()
			send.frames.Get()
			editor := active.Get()
			full := mobileclient.ComposerGeometry(1, home, composerLineHeight(), mobileTapSize())
			// The surface has a one-point border and the field four points of horizontal padding.
			width := surfaceWidth.Get() - full.TextInset - full.TextRight - 2*(1+4)
			return mobileComposerExtraHeight(width, editor, editor.VisibleText(a.model, key), full.EditorHeight)
		})
		layoutMemo := ui.NewMemo(func() mobileclient.ComposerMetrics {
			g := geometryMemo.Get()
			if voice != nil && voice.landing.Get() && voice.fade() > 0 {
				g = mobileclient.ComposerGeometry(1, home, composerLineHeight(), mobileTapSize())
			}
			growth := growthFor(g.ControlsProgress)
			g.Height += growth
			g.EditorHeight += growth
			g.ControlsY += growth
			g = voice.layout(g)
			return g
		})
		body := surface
		if header != nil {
			surface.Style(style.Height(style.Auto))
			surface.Children(func() {
				header()
				body = ui.Column().Style(style.Width(style.Fill), style.NoShrink(true))
			})
		}
		body.Style(style.Height(func() style.Length { return style.Px(layoutMemo.Get().Height) }))
		if !home {
			ui.Watch(func() float32 {
				send.frames.Get()
				g := layoutMemo.Get()
				kb := kbMemo.Get()
				if send.operation != "" && !send.queued && send.started && send.progress < 1 {
					// Aim the sent or steered message past the parts of the dock closing with it.
					settledProgress := float32(0)
					if kb.expanded {
						settledProgress = 1
					}
					settled := mobileclient.ComposerGeometry(settledProgress, false, composerLineHeight(), mobileTapSize())
					return max(0, g.Height-settled.Height)
				}
				return 0
			}, func(px, _ float32) {
				if list := a.history[sid]; list != nil {
					list.SetComposerOverlayRelease(px)
				}
			})
		}
		surface.DrawOver(func(_ *ui.Painter, r ui.Rect) { active.Peek().sendScroll.composerBounds = r })
		if editor.sendScroll.workspace != "" && editor.sendScroll.started && editor.sendScroll.composerSource.W > 0 && !ui.Untrack(c.Preferences).ReduceMotion {
			surface.Style(ui.Animate(&ui.Transition{
				From:      &editor.sendScroll.composerSource,
				Animation: ui.Animation{Duration: 400 * time.Millisecond, Ease: mobileComposerMotionEase},
				Position:  true,
				Size:      true,
			}))
		}
		ui.Watch(func() bool {
			return kbMemo.Get().dismissed && active.Get().focused
		}, func(shouldBlur, _ bool) {
			if shouldBlur {
				surface.FocusRing(false)
				surface.Focus(ui.FocusOptions{PreventScroll: true})
			}
		})
		body.Children(func() {
			placeholder := "发消息…"
			if home {
				harness := "Agent"
				for _, entry := range a.model.Readiness.Harnesses {
					if entry.ID == a.model.HarnessID() && entry.Name != "" {
						harness = entry.Name
						break
					}
				}
				placeholder = "与 " + harness + " 一起工作…"
			}
			ui.Column().Style(
				style.Padding(mobileclient.ComposerEditorPadding, 4),
				style.Dynamic(func() style.Attr {
					g := layoutMemo.Get()
					return style.Of(
						style.Margin(g.TextTop, g.TextRight, 0, g.TextInset),
						style.Height(g.EditorHeight),
					)
				}),
				style.Opacity(func() float32 {
					send.frames.Get()
					sig.composerRev.Get()
					editor := active.Get()
					if send.hidingPlaceholder() && editor.Doc.Text().Len() == 0 && !editor.Doc.Composing() {
						return 0
					}
					return voice.editorOpacity()
				}),
			).IgnoreInput(voice.busy).AccessHidden(voice.busy).Children(func() {
				title := "消息"
				if right {
					title = "右侧会话草稿"
				}
				ui.DynamicOn(active.Get, func(editor *mobileDraftEditor) {
					editorEl := editor.field(a, parent, title, placeholder, waitingForSession, 0, func(steer bool) {
						if a.model.ActiveQueueEdit(sid).ID != "" && !steer {
							saveQueue()
						} else {
							submit(steer)
						}
					})
					ui.Watch(sig.composerRev.Get, func(_, _ uint64) {
						if editor.focusRequested && !waitingForSession && editorEl != (ui.Element{}) {
							editorEl.Focus(ui.FocusOptions{PreventScroll: true})
							editor.focusRequested = false
						}
					})
				})
			})
			ui.Row().Style(
				style.Position(style.Absolute),
				style.Left(mobileclient.ComposerControlInset),
				style.Right(mobileclient.ComposerControlInset),
				style.Top(func() style.Length { return style.Px(layoutMemo.Get().ControlsY) }),
				style.Height(mobileTapSize()),
				style.Align(style.Center),
				style.Gap(mobileclient.ComposerControlGap),
				style.Opacity(voice.draftOpacity),
			).IgnoreInput(voice.busy).AccessHidden(voice.busy).PassThrough(true).Children(func() {
				ui.DynamicOn(active.Get, func(editor *mobileDraftEditor) {
					attachmentSize := float32(17)
					if home {
						attachmentSize = 12
					}
					attachmentTitle := "添加附件"
					if right {
						attachmentTitle = "添加右侧附件"
					}
					a.composerAttachmentMenu(parent, editor, attachmentTitle, attachmentSize, voice).Disabled(waitingForSession).DimDisabled(false)
				})
				controlsOpacity := func() float32 { return geometryMemo.Get().ControlsOpacity }
				controlsInert := func() bool { return waitingForSession || geometryMemo.Get().ControlsOpacity < 1 }
				row := ui.Row().Key("run-controls").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(mobileclient.ComposerControlGap), style.Opacity(controlsOpacity)).
					PassThrough(true).IgnoreInput(controlsInert).AccessHidden(controlsInert)
				row.Children(func() {
					// Sending, typing and streaming invalidate the action button much
					// more often than the permission popover or the model picker.
					controls := ui.NewMemoFunc(func() runControlsState {
						sig.composerRev.Get()
						sig.queueRev.Get()
						sig.requestsRev.Get()
						sig.devicesRev.Get()
						sig.detailRev.Get()
						sig.overlayRev.Get()
						a.transcriptRev(sid).Get()
						session := currentSession()
						return a.runControlsState(active.Get(), session, runConfig(session))
					}, runControlsState.equal)
					ui.Dynamic(func() {
						sig.appearanceSig.Get()
						state := controls.Get()
						a.runControls(parent, state, home, right)
					})
				})
				const (
					voiceAction = iota
					queueEditAction
					submitAction
					sendingAction
					stopAction
					optionsAction
				)
				type actionState struct {
					kind                int
					title               string
					disabled, queueBusy bool
					showSteer, canSteer bool
					canQueue, canStop   bool
					compact             bool
				}
				ui.DynamicOn(func() actionState {
					sig.composerRev.Get()
					sig.queueRev.Get()
					sig.requestsRev.Get()
					sig.mentionRev.Get()
					sig.devicesRev.Get()
					sig.detailRev.Get()
					sig.overlayRev.Get()
					a.transcriptRev(sid).Get()
					sendTick.Get()
					st := readState()
					m := st.m
					curSession := st.session
					editor := active.Get()
					canSubmit := canSubmitFor(st)
					canStop := canStopFor(st)
					canSteer := canSteerFor(st)
					switch {
					case micAvailable.Get() || voice.showing():
						return actionState{kind: voiceAction}
					case st.queueEdit.ID != "":
						return actionState{kind: queueEditAction, queueBusy: st.queue.busy, disabled: !canSaveQueueFor(st)}
					case !st.active && mobileCompactCommand(m.Drafts[key]):
						title := "执行压缩命令"
						if right {
							title = "执行右侧压缩命令"
						}
						return actionState{kind: submitAction, title: title, disabled: !canSubmit}
					case (st.sending || !home && !st.active && !st.stopping && editor.sendScroll.awaitingTurn || st.firstPending && !st.firstUncertain) && st.connected:
						title := "正在发送"
						if right {
							title = "正在发送右侧消息"
						}
						return actionState{kind: sendingAction, title: title}
					case st.active && !st.stopping && (st.saveFailed || curSession.ContextChanged || st.runtimeBlocked && !canSteer ||
						!m.HasDraftContent(key) || curSession.Status == domain.ExecutionStarting && m.HasPendingInputForSession(sid)):
						title := "停止"
						if right {
							title = "停止右侧回复"
						}
						return actionState{kind: stopAction, title: title, disabled: !canStop}
					case st.active && !st.stopping && (canStop || st.ready.Capabilities.Steer):
						title := "发送选项"
						if right {
							title = "右侧发送选项"
						}
						isCompact := mobileCompactCommand(m.Drafts[key])
						canQueue := canSubmit && !isCompact
						return actionState{kind: optionsAction, title: title, disabled: !canQueue && !canSteer && !canStop,
							showSteer: st.ready.Capabilities.Steer, canSteer: canSteer, canQueue: canQueue, canStop: canStop, compact: isCompact}
					default:
						title := "发送"
						if right {
							title = "发送右侧消息"
						}
						if st.active && (!st.stopping || m.HasDraftContent(key)) || curSession.Goal.Active() || len(m.Details[sid].Queue.Items) > 0 {
							title = "加入待发队列"
							if right {
								title = "加入右侧待发队列"
							}
						}
						awaitingCompaction := st.compact.phase == mobileCompactionSending && !st.active
						return actionState{kind: submitAction, title: title, disabled: !canSubmit || awaitingCompaction}
					}
				}, func(btn actionState) {
					switch btn.kind {
					case voiceAction:
						ui.Box().Style(style.Width(mobileTapSize), style.Height(mobileTapSize), style.NoShrink(true)).PassThrough(true)
					case queueEditAction:
						action("取消", func() {
							a.model.CancelQueueEdit(sid)
							a.save()
							a.bump(sig.queueRev, sig.composerRev)
						}).KeepFocus().Disabled(btn.queueBusy)
						sendButton("保存待发消息", checkSymbol, home, btn.disabled, saveQueue).Key("composer-action").KeepFocus()
					case submitAction:
						sendButton(btn.title, sendSymbol, home, btn.disabled, func() { submit(false) }).Key("composer-action")
					case sendingAction:
						sendButton(btn.title, nil, home, true, nil).Key("composer-action")
					case stopAction:
						sendButton(btn.title, stopSymbol, home, btn.disabled, stopTurn).Key("composer-action")
					case optionsAction:
						sendButton(btn.title, sendSymbol, home, btn.disabled, nil).Key("composer-action").Menu(func(menu *ui.Menu) {
							if btn.showSteer {
								menu.Item("立即介入").Disabled(!btn.canSteer).OnClick(func() {
									submit(true)
								})
							}
							queueItem := menu.Item("加入队列").Disabled(!btn.canQueue).OnClick(func() {
								submit(false)
							})
							if btn.compact {
								queueItem.Subtitle("等待当前轮完成后再执行 /compact")
							}
							menu.Item("停止当前").Disabled(!btn.canStop).OnClick(func() {
								stopTurn()
							})
						})
					}
				})
			})
			if voice != nil {
				voice.controls(active, micAvailable.Get, layoutMemo.Get, home)
			}
		})
	})
}

func sendButton(title string, symbol *ui.SVG, home, disabled bool, onClick func()) ui.Element {
	return sendButtonReactive(
		func() string { return title },
		func() *ui.SVG { return symbol },
		home,
		func() bool { return disabled },
		onClick,
	)
}

func sendButtonReactive(title func() string, symbol func() *ui.SVG, home bool, disabled func() bool, onClick func()) ui.Element {
	p := mobilePalette
	size, glyph := tapSize, float32(17)
	if home {
		size, glyph = 30, 14
	}
	fillFn := func() style.Color {
		if home && disabled != nil && disabled() {
			return p.selected
		}
		return p.ink
	}
	inkFn := func() style.Color {
		if home && disabled != nil && disabled() {
			return p.secondary
		}
		return p.canvas
	}
	normSym := ui.NewMemo(func() *ui.SVG {
		if symbol == nil {
			return nil
		}
		sym := symbol()
		if sym == sendSymbol {
			return composerSendSymbol
		}
		return sym
	})
	arrow := ui.AnimateTo(func() float32 {
		if !home && normSym.Get() == composerSendSymbol {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseInOut})
	morphing := ui.NewMemo(func() bool {
		if home {
			return false
		}
		sym := normSym.Get()
		if sym != stopSymbol && sym != composerSendSymbol {
			return false
		}
		a := arrow.Get()
		return a > 0 && a < 1
	})
	initTitle := ""
	if title != nil {
		initTitle = ui.Untrack(title)
	}
	button := mobileButton(initTitle, onClick).KeepFocus().Style(
		style.Width(mobileTapSize()), style.Height(mobileTapSize()), style.NoShrink(true),
		style.Align(style.Center), style.Justify(style.Center),
	).Disabled(disabled).DimDisabled(!home)
	if title != nil {
		button.Label(title)
	}
	return button.Children(func() {
		ui.Column().Style(
			style.Width(size), style.Height(size), style.Radius(size/2),
			style.Align(style.Center), style.Justify(style.Center), style.Background(fillFn),
		).PassThrough(true).Children(func() {
			glyphBox := ui.Box().Style(style.Width(glyph), style.Height(glyph)).PassThrough(true)
			glyphBox.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				if morphing.Peek() {
					drawComposerActionMorph(painter, r, inkFn(), arrow.Peek())
				}
			})
			ui.Effect(func() {
				_ = arrow.Get()
				_ = morphing.Get()
				glyphBox.Repaint()
			})
			glyphBox.Children(func() {
				ui.Show(func() bool { return !morphing.Get() }, func() {
					ui.DynamicOn(normSym.Get, func(sym *ui.SVG) {
						if sym == nil {
							ui.Spinner().Style(style.Width(glyph), style.Height(glyph), style.TextColor(inkFn)).PassThrough(true)
						} else {
							ui.Icon(sym).Style(style.Width(glyph), style.Height(glyph), style.TextColor(inkFn)).PassThrough(true)
						}
					})
				})
			})
		})
	})
}

func (a *mobileApp) toolStopFooter(parent *mygo.Window, sid string, turn domain.Turn, receipt mobileclient.ReplyReceipt,
	historyActions, previewTail bool, stop *mobileSessionStop, motion *mobileToolStopMotion) bool {
	c := ui.Current()
	isPending := stop != nil && stop.pending() && stop.turn == turn.ID && (stop.toolGroup != "" || stop.duringTool)
	if motion != nil && motion.stop.turn != turn.ID {
		motion = nil
	}
	if !isPending && (motion == nil || turn.Status != domain.ExecutionInterrupted) {
		return false
	}
	font := mobileStatusFont(mobileToolTextSize)
	lineHeight := mobileStatusLineHeight(font)
	frame := ui.Column().Key("interrupted-reply-footer").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	opacity := float32(1)
	rt := a.transcriptRuntimeFor(sid)
	if rt.stopMeasuredH == nil {
		rt.stopMeasuredH = make(map[string]float32)
	}
	measuredHeight := rt.stopMeasuredH[turn.ID]
	animatingStop := false
	if motion != nil {
		p := motion.fraction(c.Now())
		if p < 1 {
			animatingStop = true
			height := lineHeight
			if !isPending {
				height = max(height, measuredHeight)
				if !previewTail {
					height = max(height, mobileTapSize())
				}
			}
			frame.Style(style.Height(height * p))
		}
		opacity = max(0, (p-.25)/.75)
	}
	reduceMotion := ui.Untrack(c.Preferences).ReduceMotion
	if !animatingStop && !reduceMotion {
		frame.Style(ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut},
			Height:    true,
		}))
	}
	frame.Children(func() {
		body := ui.Column().Key("natural-content").Style(style.Width(style.Fill), style.NoShrink(true)).DrawOver(func(_ *ui.Painter, r ui.Rect) {
			rt.stopMeasuredH[turn.ID] = r.H
		})
		if opacity < 1 {
			body.Style(ui.LiveOpacity(opacity))
		}
		body.Children(func() {
			if isPending {
				enterAttr := style.Of()
				if !reduceMotion && motion == nil {
					enterAttr = style.Of(
						style.Enter(style.Opacity(0)),
						ui.Animate(&ui.Transition{
							Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut},
							Opacity:   true,
						}),
					)
				}
				row := ui.Row().Key("tool-stop").Style(style.MinHeight(lineHeight), style.Align(style.Baseline), enterAttr)
				row.Children(func() {
					oneLine("正在停止", mobileToolTextSize, mobilePalette.secondary).Style(style.Font(font.Family), style.FixedLineHeight(lineHeight)).Label("回复状态：正在停止")
				})
				return
			}
			a.replyFooter(parent, sid, turn, receipt, historyActions, "已停止", previewTail)
		})
	})
	return true
}

func (a *mobileApp) turnReceipt(parent *mygo.Window, sid string, turn domain.Turn, receipt mobileclient.ReplyReceipt, requests []domain.PendingRequest, items []domain.Item,
	historyActions, holding, toolsShowProgress, previewTail bool, caption string, sweepPhase time.Time, showLiveTurn bool) {
	if holding {
		mobileReplyProgress("正在回复", turn.StartedAt, turn.CompletedAt, true, sweepPhase)
		return
	}
	if turn.Status.Active() {
		if turn.Retry != nil {
			mobileTurnRetryBanner(turn.Retry)
		}
		if !showLiveTurn {
			a.disconnectedReplyProgress()
			return
		}
		if !toolsShowProgress {
			status, start, live := a.liveTurnStatus(sid, turn, requests, items, showLiveTurn)
			if live && caption != "" {
				status = caption
			}
			if status != "" {
				mobileReplyProgress(status, start, nil, live, sweepPhase)
			}
		}
		return
	}
	if turn.StopReason != "" {
		mobileTurnStopNotice(turn)
		if turn.Presentation == "compaction" {
			return
		}
	}
	status := ""
	failed := false
	switch turn.Status {
	case domain.ExecutionCompleted:
		status = "已完成"
	case domain.ExecutionInterrupted:
		if turn.StopReason == "" {
			status = "已停止"
		}
	case domain.ExecutionFailed:
		failed = true
		status = "本轮失败"
		if turn.UsageLimit != nil {
			status = "用量耗尽"
		}
	case domain.ExecutionAbandoned:
		status = "已结束 · 结果未确认"
	default:
		status = "执行状态待核实"
	}
	a.replyFooter(parent, sid, turn, receipt, historyActions, status, previewTail)
	if failed && turn.Failure != nil {
		mobileTurnFailureCard(turn.Failure)
	} else if failed && turn.Error != "" && turn.UsageLimit == nil {
		label(turn.Error, captionTextSize, mobilePalette.warning).Selectable()
	}
}

const waitingForRequest = "等待处理"

func mobileReplyProgress(status string, start, finish *time.Time, live bool, sweepPhase ...time.Time) {
	var sharedPhase time.Time
	if len(sweepPhase) > 0 {
		sharedPhase = sweepPhase[0]
	}
	font := mobileStatusFont(mobileToolTextSize)
	mobileProgressRowSized(status, start, sharedPhase, live, mobileToolTextSize, func(sweep *mobileToolSweep) {
		if start != nil && !start.IsZero() {
			slot := ui.Row().Key("elapsed").Style(style.NoShrink(true), mobileFeedbackFade(120*time.Millisecond))
			slot.Children(func() {
				mobileClock(*start, finish, font, sweep)
			})
		}
	})
}

func mobileProgressRow(status string, started *time.Time, live bool, details func(*mobileToolSweep)) {
	mobileProgressRowSized(status, started, time.Time{}, live, captionTextSize, details)
}

func mobileProgressRowSized(status string, started *time.Time, sweepPhase time.Time, live bool, textSize float32, details func(*mobileToolSweep)) {
	c := ui.Current()
	p := mobilePalette
	font := mobileStatusFont(textSize)
	minH := float32(transcriptMetadataHeight)
	gap := float32(6)
	if textSize == mobileToolTextSize {
		minH = mobileStatusLineHeight(font)
		gap = mobileToolSummaryGap
	}
	ui.Row().Style(style.MinHeight(minH), style.Align(style.Center)).Children(func() {
		row := ui.Row().Key("line").Style(style.MinWidth(0), style.MinHeight(minH), style.AlignSelf(style.Start), style.Shrink(1), style.Gap(gap), style.Align(style.Baseline))
		var sweep *mobileToolSweep
		if live {
			phase := c.Now()
			if !sweepPhase.IsZero() {
				phase = sweepPhase
			} else if started != nil && !started.IsZero() {
				phase = *started
			}
			sweep = newMobileToolSweep(row, phase)
		}
		row.Children(func() {
			if live {
				mobileToolStatusDotAt(status, font, sweep, sweepPhase)
			} else if status == waitingForRequest {
				transcriptStatusDot(status, font, p.warning, false)
			}
			sweep.captionSized(status, textSize, ui.ContentTransition{Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}})
			if details != nil {
				details(sweep)
			}
		})
	})
}

func mobileNumberStyle(font ui.Font, sweep *mobileToolSweep) conversationui.IndicatorNumberStyle {
	metrics := ui.ShapeText("国", fontStyleAttr(font), 0).Lines[0]
	return conversationui.IndicatorNumberStyle{
		Font:    font,
		Metrics: conversationui.IndicatorMetrics{Ascent: metrics.Ascent, Descent: metrics.Descent, LineHeight: mobileStatusLineHeight(font)},
		Ink:     mobilePalette.secondary,
		Paint:   sweep.text,
	}
}

func mobileClock(start time.Time, finish *time.Time, font ui.Font, sweep *mobileToolSweep) {
	style := mobileNumberStyle(font, sweep)
	style.Ink = mobileIndicatorTime
	style.Label = "本轮计时，开始于 " + start.Local().Format("15:04:05")
	conversationui.IndicatorClock(start, finish, style)
}

func liveEmptyReasoningItem(items []domain.Item, turnID string) (domain.Item, bool) {
	if i := mobileclient.LiveEmptyReasoningIndex(items, turnID); i >= 0 {
		return items[i], true
	}
	return domain.Item{}, false
}

func (a *mobileApp) liveTurnStatus(sid string, turn domain.Turn, requests []domain.PendingRequest, items []domain.Item, showLiveTurn bool) (string, *time.Time, bool) {
	if !showLiveTurn {
		return "", nil, false
	}
	waiting := func(r domain.PendingRequest) bool {
		return r.SessionID == sid && r.WorkID == "" && (r.TurnID == "" || r.TurnID == turn.ID) && pendingRequest(r)
	}
	if slices.ContainsFunc(requests, waiting) || slices.ContainsFunc(a.model.Snapshot.PendingRequests, waiting) {
		return waitingForRequest, nil, false
	}
	latest := mobileclient.LatestTurnActivity(items, turn.ID)
	start := conversationui.RunningElapsedStart(turn, items)
	status := "进行中"
	if turn.Status == domain.ExecutionStarting {
		status = "正在准备"
	}
	if latest != nil && !latest.Final {
		switch latest.Kind {
		case "assistant":
			status = "正在回复"
		case "tool":
			status = "正在执行工具"
			if latest.Presentation == "command" || latest.Presentation == "" {
				status = "正在执行命令"
			}
		case "reasoning", "activity":
			if domain.ReasoningSummary(*latest) {
				status = "正在思考"
			} else if domain.ContextCompaction(*latest) {
				status = "正在压缩上下文"
			}
		}
	}
	return status, start, true
}

func footerMetadataHeight() float32 {
	c := ui.Current()
	height := ui.ShapeText("用时 00:00", style.FontSize(captionTextSize*ui.Untrack(c.Preferences).TextScale), 0).Height
	return max(transcriptMetadataHeight, height)
}

func footerMetadata() ui.Element {
	return ui.Row().Style(style.MinHeight(footerMetadataHeight()), style.Align(style.Center)).PassThrough(true)
}

func footerLabel(text string) {
	footerMetadata().Children(func() {
		oneLine(text, captionTextSize, mobilePalette.secondary).PassThrough(true).
			ContentTransition(ui.ContentTransition{Numeric: true, Animation: mobileTitleMotion})
	})
}

func footerClock(stamp *time.Time, unknownLabel string) {
	text := "—"
	valid := stamp != nil && !stamp.IsZero()
	if valid {
		text = stamp.Local().Format("15:04")
	}
	footerMetadata().Children(func() {
		clock := oneLine(text, captionTextSize, mobilePalette.secondary).Style(style.Font("monospace")).PassThrough(true).ContentTransition(ui.ContentTransition{Numeric: true, Animation: mobileTitleMotion})
		if !valid {
			clock.Label(unknownLabel)
		}
	})
}

func messageFooter(trailing bool) ui.Element {
	row := ui.Row().Style(style.Align(style.Start), style.Wrap(true), style.GapX(footerElementGap), style.GapY(transcriptItemGap))
	if trailing {
		return row.Style(style.AlignSelf(style.End), style.MaxWidth(style.Percent(100)))
	}
	return row.Style(style.Width(style.Fill))
}

type footerAction struct {
	title    string
	icon     *ui.SVG
	copy     string
	click    func()
	disabled bool
}

func footerActionWidth() float32 {
	c := ui.Current()
	return footerActionSize / min(1, ui.Untrack(c.Zoom))
}

func footerActions(previewTail, atEnd bool, actions ...footerAction) {
	// User-message actions share the space beside the bubble while retaining a full vertical hit area.
	actionWidth := footerActionWidth()
	edgeInset := (actionWidth - footerIconSize) / 2
	lineHeight := footerMetadataHeight()
	targetHeight := max(mobileTapSize(), lineHeight)
	if previewTail {
		// The preview is tapped as a card. Its last row needs only the visible footer line.
		targetHeight = lineHeight
	}
	padding := targetHeight - lineHeight
	// Preserve full targets while reserving only six points for the space
	// they share with adjacent transcript rows.
	touchOverflow := max(0, (padding-6)/2)
	if atEnd {
		touchOverflow = padding / 2
	}
	ui.Row().Style(style.NoShrink(true), style.Margin(-touchOverflow, -edgeInset)).Children(func() {
		for _, action := range actions {
			footerActionButton(actionWidth, targetHeight, action).Key(action.title).
				Style(style.Padding(touchOverflow, 0, padding-touchOverflow))
		}
	})
}

func footerActionButton(width, height float32, action footerAction) ui.Element {
	c := ui.Current()
	activate := action.click
	copiedSig := ui.NewSignal(false)
	var cancelTimer func()
	ui.OnCleanup(func() {
		if cancelTimer != nil {
			cancelTimer()
		}
	})
	button := mobileButton(action.title, nil).Style(style.MinHeight(height), style.Width(width), style.Height(height), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Disabled(action.disabled)
	if action.copy != "" {
		activate = func() {
			action.click()
			mygo.Haptics.Light()
			copiedSig.Set(true)
			if cancelTimer != nil {
				cancelTimer()
			}
			cancelTimer = c.After(2*time.Second, func() {
				copiedSig.Set(false)
			})
		}
	}
	if activate != nil {
		button.OnClick(activate)
	}
	button.Children(func() {
		ui.Dynamic(func() {
			glyph := action.icon
			key := "icon"
			if copiedSig.Get() {
				glyph = checkSymbol
				key = "copied"
			}
			alignedSymbol(glyph, "00:00", mobileStatusFont(captionTextSize), footerIconSize, mobilePalette.secondary).
				Key(key).Style(mobileFeedbackFade(120 * time.Millisecond))
		})
	})
	return button
}

func copyFooterAction(title, text string) footerAction {
	return footerAction{title: title, icon: copySymbol, copy: text, click: func() { mygo.Clipboard.WriteText(text) }}
}

func userMessageFooter(text string, stamp *time.Time, failed bool, edit func(), canEdit, previewTail bool, opacity float32) {
	userMessageFooterReactive(text, stamp, failed, edit, canEdit, previewTail, opacity, nil)
}

func userMessageFooterReactive(text string, stamp *time.Time, failed bool, edit func(), canEdit, previewTail bool, opacity float32, opacityFn func() float32) {
	footer := messageFooter(true).Style(
		style.Margin(transcriptItemGap, 0, 0),
		style.Padding(0, transcriptItemGap, 0, (footerActionWidth()-footerIconSize)/2),
		style.Justify(style.End),
	)
	if opacityFn != nil {
		footer.Style(ui.LiveOpacity(opacityFn)).
			IgnoreInput(func() bool { return opacityFn() < 1 }).
			AccessHidden(func() bool { return opacityFn() < 1 })
	} else if opacity < 1 {
		footer.Style(ui.LiveOpacity(opacity)).IgnoreInput(true).AccessHidden(true)
	}
	footer.Children(func() {
		if failed {
			footerMetadata().Children(func() {
				oneLine("未送达", captionTextSize, mobilePalette.danger).PassThrough(true)
			})
		}
		copy := copyFooterAction("复制消息", text)
		if edit == nil {
			footerActions(previewTail, false, copy)
		} else {
			footerActions(previewTail, false, footerAction{title: "编辑消息", icon: pencilSymbol, click: edit, disabled: !canEdit}, copy)
		}
		footerClock(stamp, "发送时间未知")
	})
}

func mobileElapsed(milliseconds int64) string {
	seconds := max(0, milliseconds/1000)
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	if seconds < 3600 {
		return fmt.Sprintf("%d 分 %02d 秒", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%d 小时 %02d 分", seconds/3600, seconds/60%60)
}
