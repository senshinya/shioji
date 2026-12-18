package ui

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

type requestPage struct {
	request  domain.PendingRequest
	question int
}

func approvalPresentation(r domain.PendingRequest, items []domain.Item) domain.PendingRequest {
	if r.Kind != "approval" || r.Title == "" {
		return r
	}
	// Some runtimes send the literal command as the request title.
	commandTitle := strings.ContainsAny(r.Title, "\r\n")
	if !commandTitle && r.ItemID != "" {
		for _, item := range items {
			if item.ID == r.ItemID {
				commandTitle = commandItem(item) && item.Name == r.Title
				break
			}
		}
	}
	if commandTitle {
		if r.Text == "" {
			r.Text = r.Title
		} else if r.Text != r.Title {
			r.Text = r.Title + "\n" + r.Text
		}
		r.Title = "待审批"
	}
	return r
}

func (p requestPage) key() string {
	if p.question >= 0 && p.question < len(p.request.Questions) {
		return p.request.ID + "/" + p.request.Questions[p.question].ID
	}
	return p.request.ID
}

type requestPageMotion struct {
	current   requestPage
	previous  requestPage
	phase     requestPagePhase
	index     int
	height    float32
	started   time.Time
	direction float32
	immediate bool
}
type requestPagePhase uint8

const (
	pageMeasuring requestPagePhase = iota
	pageSettled
	pageMeasuringSwitch
	pageReadyToSlide
	pageSliding
)

func (s *requestPageMotion) hasPrevious() bool {
	return s.phase == pageMeasuringSwitch || s.phase == pageReadyToSlide || s.phase == pageSliding
}
func (s *requestPageMotion) measured() bool {
	return s.phase != pageMeasuring && s.phase != pageMeasuringSwitch
}
func (s *requestPageMotion) acceptMeasurement(height float32) {
	s.height = height
	switch s.phase {
	case pageMeasuring:
		s.phase = pageSettled
	case pageMeasuringSwitch:
		s.phase = pageReadyToSlide
	}
}

type requestPageMotionKey struct{}
type questionOptionScrollKey struct{}

type requestStatusMotion struct {
	status, epoch string
	started       time.Time
}

var requestStatusTracker struct {
	mu      sync.Mutex
	byModel map[*app.Model]map[string]requestStatusMotion
}

func (v *View) recordRequestStatus(key, status, epoch string) (requestStatusMotion, bool) {
	if v == nil || v.Model == nil || key == "" {
		return requestStatusMotion{}, false
	}
	requestStatusTracker.mu.Lock()
	defer requestStatusTracker.mu.Unlock()
	if requestStatusTracker.byModel == nil {
		requestStatusTracker.byModel = make(map[*app.Model]map[string]requestStatusMotion)
	}
	if len(requestStatusTracker.byModel) > 64 {
		clear(requestStatusTracker.byModel)
	}
	m := requestStatusTracker.byModel[v.Model]
	if m == nil {
		m = make(map[string]requestStatusMotion)
		requestStatusTracker.byModel[v.Model] = m
	}
	prev, ok := m[key]
	m[key] = requestStatusMotion{status: status, epoch: epoch}
	return prev, ok
}

func (v *View) requestStatusProgress(key string, statusFn func() string) func() float32 {
	c := n.Current()
	epoch := v.Model.ConnectionEpoch
	lastStatus := statusFn()
	prev, seen := v.recordRequestStatus(key, lastStatus, epoch)
	initial := float32(1)
	if seen && prev.epoch == epoch && prev.status != lastStatus && lastStatus != "" && !n.Untrack(c.Preferences).ReduceMotion {
		initial = 0
	}
	progAnim := n.NewAnimated(initial, n.Animation{Duration: receiptEntranceDuration, Ease: n.EaseOut})
	if initial == 0 {
		progAnim.Animate(1, n.Animation{Duration: receiptEntranceDuration, Ease: n.EaseOut})
	}
	n.Watch(statusFn, func(next, _ string) {
		curEpoch := v.Model.ConnectionEpoch
		v.recordRequestStatus(key, next, curEpoch)
		if next == "" || curEpoch != epoch || c.Preferences().ReduceMotion {
			epoch = curEpoch
			lastStatus = next
			progAnim.Jump(1)
			return
		}
		if next != lastStatus {
			lastStatus = next
			progAnim.Jump(0)
			progAnim.Animate(1, n.Animation{Duration: receiptEntranceDuration, Ease: n.EaseOut})
		}
	})
	return progAnim.Get
}

func requestStatusText(text n.Element, progress func() float32) {
	text.Style(
		style.Opacity(func() float32 { return .3 + .7*progress() }),
		style.Y(func() float32 { return 4 * (1 - progress()) }),
	)
}

func (v *View) pendingBody(
	t *n.Theme,
	heightAnim *n.Animated,
	presenceAnim *n.Animated,
	bodyMeasured *n.Signal[bool],
	currentFn func() (requestPage, int),
	expandedOptions map[string]bool,
	expandedRev *n.Signal[uint64],
	collapsedFn func() bool,
	enteringFn func() bool,
) {
	c := n.Current()
	sig := v.signals()

	initPage, initIndex := currentFn()
	activePageSig := n.NewSignalFunc(initPage, func(a, b requestPage) bool { return a.key() == b.key() })
	prevPageSig := n.NewSignalFunc(requestPage{}, func(a, b requestPage) bool { return a.key() == b.key() })
	slideDir := float32(1)
	lastIndex := initIndex
	measuredH := n.NewSignal(float32(0))
	slideAnim := n.NewAnimated(float32(1), motionAnimation(240*time.Millisecond))
	immediateFirst := v.dockHeight == 0 || enteringFn()
	pendingSlide := false

	useAuto := func() bool {
		return immediateFirst && !bodyMeasured.Get() && !collapsedFn() && presenceAnim.Get() >= 0.999
	}

	var frame n.Element
	frame = n.Column().Ref(&frame).Key("request-body").Style(
		style.Width(style.Fill),
		style.Overflow(style.Clip),
		style.Height(func() style.Length {
			if useAuto() {
				return style.Auto
			}
			return style.Px(heightAnim.Get())
		}),
	).Label("请求内容区域").IgnoreInput(collapsedFn).Disabled(collapsedFn)

	n.Watch(func() string {
		p, _ := currentFn()
		return p.key()
	}, func(nextKey, _ string) {
		p, idx := currentFn()
		cur := activePageSig.Peek()
		if cur.key() != nextKey {
			prevPageSig.Set(cur)
			slideDir = 1
			if idx < lastIndex {
				slideDir = -1
			}
			activePageSig.Set(p)
			lastIndex = idx
			if c.Preferences().ReduceMotion {
				pendingSlide = false
				slideAnim.Jump(1)
				prevPageSig.Set(requestPage{})
			} else {
				pendingSlide = true
				slideAnim.Jump(0)
			}
		} else {
			lastIndex = idx
		}
	})

	n.Watch(func() bool { return slideAnim.Settled() && slideAnim.Get() >= 0.999 }, func(done, _ bool) {
		if done && !pendingSlide && prevPageSig.Peek().key() != "" {
			prevPageSig.Set(requestPage{})
		}
	})

	updateTargetHeight := func() {
		target := measuredH.Peek()
		if collapsedFn() {
			target = 0
		}
		if immediateFirst && !bodyMeasured.Peek() && target > 0 {
			immediateFirst = false
			bodyMeasured.Set(true)
			if !collapsedFn() {
				heightAnim.Jump(target)
				return
			}
		}
		heightAnim.Animate(target, motionAnimation(240*time.Millisecond))
	}
	n.Watch(measuredH.Get, func(_, _ float32) {
		if !pendingSlide {
			updateTargetHeight()
		}
	})
	n.Watch(collapsedFn, func(_, _ bool) { updateTargetHeight() })

	distanceOf := func() float32 {
		if c.Preferences().ReduceMotion || !frame.Valid() {
			return 0
		}
		return frame.LayoutBounds().W * slideDir
	}

	build := func(page requestPage, old bool) {
		key := "page:" + page.key()
		if old {
			key = "outgoing:" + page.key()
		}
		inset := float32(processingPanelTextInset)
		if page.question >= 0 || page.request.Kind == "form" || page.request.Kind == "permissions" {
			inset = 0
		}
		var content n.Element
		content = n.Column().Ref(&content).Key(key).Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(8, 0, 0, inset), style.Gap(10))
		if old {
			content.IgnoreInput(true).Disabled(true).Style(
				style.Position(style.Absolute),
				style.Left(0), style.Right(0), style.Top(0),
				style.X(func() float32 { return -distanceOf() * slideAnim.Get() }),
			)
		} else {
			content.Style(
				style.X(func() float32 {
					if prevPageSig.Get().key() == "" {
						return 0
					}
					return distanceOf() * (1 - slideAnim.Get())
				}),
			)
		}
		content.Children(func() {
			position := n.NewScrollState()
			scroll := n.ScrollView().Key("fields:"+page.key()).Style(style.Width(style.Fill), style.MaxHeight(questionBodyHeight())).Label("问题选项内容")
			scroll.TrackScroll(position).Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					v.requestBody(t, page.request, page.question, func() bool {
						_ = expandedRev.Get()
						return expandedOptions[page.key()]
					})
				})
			})
			v.requestActions(t, page, expandedOptions, expandedRev, position, func() bool {
				return !old && !collapsedFn() && content.Valid() && content.FocusWithin()
			})
			statusKind := func() (string, bool) {
				_ = sig.requestsRev.Get()
				if msg := v.requestAction(page.request).err; msg != "" {
					return msg, true
				}
				if page.request.Kind == "form" {
					if _, err := domain.FormContent(page.request.Fields, v.formAnswers(page.request)); err != nil {
						return err.Error(), true
					}
				} else if page.question >= 0 {
					missing := 0
					for _, q := range page.request.Questions {
						if len(v.questionValues(page.request, q)) == 0 {
							missing++
						}
					}
					if missing > 0 {
						return fmt.Sprintf("还有 %d 个问题未回答", missing), false
					}
				}
				return "", false
			}
			n.Show(func() bool {
				msg, _ := statusKind()
				return msg != ""
			}, func() {
				n.Text(func() string {
					msg, _ := statusKind()
					return msg
				}).Style(
					style.FontSize(11),
					style.TextColor(func() style.Color {
						_, danger := statusKind()
						if danger {
							return style.Palette.Danger
						}
						return style.Palette.TextMuted
					}),
					liftFadeStyle(180*time.Millisecond, 140*time.Millisecond, 4, 4),
				).Role(n.RoleStatus)
			})
		})
		if !old {
			contentSize := content.Size()
			n.Watch(contentSize.Get, func(sz, _ n.Size) {
				if sz.Height <= 0 {
					return
				}
				if pendingSlide && page.key() == activePageSig.Peek().key() {
					pendingSlide = false
					measuredH.Set(sz.Height)
					anim := motionAnimation(240 * time.Millisecond)
					slideAnim.Animate(1, anim)
					target := sz.Height
					if collapsedFn() {
						target = 0
					}
					heightAnim.Animate(target, anim)
					return
				}
				if math.Abs(float64(sz.Height-measuredH.Peek())) > .5 {
					measuredH.Set(sz.Height)
				}
			})
		}
	}

	frame.Children(func() {
		n.DynamicOn(func() string { return prevPageSig.Get().key() }, func(k string) {
			if k != "" {
				build(prevPageSig.Peek(), true)
			}
		})
		n.DynamicOn(func() string { return activePageSig.Get().key() }, func(k string) {
			if k != "" {
				build(activePageSig.Peek(), false)
			}
		})
	})
}

// Keep the keyed card mounted while its actual dock height closes. Snapshot
// only its presentation; answered requests never remain actionable.
type requestCardMotion struct {
	pages           []requestPage
	expandedOptions map[string]bool
	index           int
	known           map[string]bool
	unread          map[string]bool
	presence        requestCardPhase
	noticeUntil     time.Time
	noticeCount     int
	noticeKind      string
}
type requestCardPhase uint8

const (
	requestCardHidden requestCardPhase = iota
	requestCardActive
	requestCardClosing
)

func (v *View) pending(t *n.Theme, detail domain.SessionDetail) {
	c := n.Current()
	sig := v.signals()

	sessionKey := func() string {
		if sid := sig.activeSessionID.Get(); sid != "" {
			return sid
		}
		return detail.Session.ID
	}

	n.DynamicOn(sessionKey, func(sid string) {
		currentDetail := func() domain.SessionDetail {
			if d, ok := v.Model.Details[sid]; ok && (len(d.Requests) > 0 || d.Session.ID != "") {
				return d
			}
			return detail
		}
		buildPages := func(d domain.SessionDetail) []requestPage {
			v.pruneSecretAnswers(d)
			v.pruneRequestActions(d)
			var pages []requestPage
			for _, r := range d.Requests {
				if r.AutoApproving || !r.State.AwaitingResolution() {
					continue
				}
				if len(r.Questions) == 0 {
					pages = append(pages, requestPage{approvalPresentation(r, d.Items), -1})
				} else {
					for i := range r.Questions {
						pages = append(pages, requestPage{r, i})
					}
				}
			}
			return pages
		}

		initPages := buildPages(currentDetail())
		initKnown := map[string]bool{}
		for _, p := range initPages {
			initKnown[p.key()] = true
		}
		state := &requestCardMotion{
			pages:           initPages,
			expandedOptions: map[string]bool{},
			known:           initKnown,
			unread:          map[string]bool{},
		}
		if len(initPages) > 0 {
			state.presence = requestCardActive
			state.index = min(max(0, v.Model.Pager[sid]), len(initPages)-1)
			v.Model.Pager[sid] = state.index
		}

		stateRev := n.NewSignal(uint64(0))
		expandedRev := n.NewSignal(uint64(0))
		activeSig := n.NewSignal(len(initPages) > 0)

		reduceMotion := n.Untrack(c.Preferences).ReduceMotion
		presenceMotion := n.Animation{Duration: 320 * time.Millisecond, Ease: n.CubicBezier(.2, 0, 0, 1)}
		if reduceMotion {
			presenceMotion = n.Animation{}
		}
		initPresence := float32(0)
		if len(initPages) > 0 {
			initPresence = 1
		}
		presenceAnim := n.NewAnimated(initPresence, presenceMotion)
		reduceOpacityAnim := n.NewAnimated(initPresence, nonMotionAnimation(100*time.Millisecond))
		noticeWidthAnim := n.NewAnimated(float32(0), motionAnimation(240*time.Millisecond))

		initPad := float32(processingPanelExpandedDisclosureInset)
		if v.Model.Collapsed[sid] {
			initPad = processingPanelFoldedDisclosureInset
		}
		paddingAnim := n.NewAnimated(initPad, motionAnimation(240*time.Millisecond))
		heightAnim := n.NewAnimated(float32(0), motionAnimation(240*time.Millisecond))
		bodyMeasured := n.NewSignal(false)

		var noticeCancel func()
		stopNoticeTimer := func() {
			if noticeCancel != nil {
				noticeCancel()
				noticeCancel = nil
			}
		}
		n.OnCleanup(stopNoticeTimer)

		syncState := func() {
			m := v.Model
			pages := buildPages(currentDetail())
			active := len(pages) > 0
			if active && state.presence != requestCardActive {
				list := v.lists[sid]
				composing := v.composerHadFocus && (strings.TrimSpace(m.Drafts[m.DraftKey()]) != "" || len(m.Attachments[m.DraftKey()]) > 0)
				if composing || list != nil && !list.FollowingEnd() {
					m.Collapsed[sid] = true
				}
			}
			if active {
				index := min(max(0, m.Pager[sid]), len(pages)-1)
				if len(state.pages) > 0 && m.Pager[sid] == state.index && state.index < len(state.pages) {
					for i, page := range pages {
						if page.key() == state.pages[state.index].key() {
							index = i
							break
						}
					}
				}
				known := map[string]bool{}
				for _, page := range pages {
					key := page.key()
					known[key] = true
					if state.presence == requestCardActive && !state.known[key] {
						state.unread[key] = true
						state.noticeUntil = c.Now().Add(4 * time.Second)
					}
				}
				for key := range state.unread {
					if !known[key] {
						delete(state.unread, key)
					}
				}
				for key := range state.expandedOptions {
					if !known[key] {
						delete(state.expandedOptions, key)
					}
				}
				if !m.Collapsed[sid] {
					delete(state.unread, pages[index].key())
				}
				state.known, state.pages, state.index = known, pages, index
				m.Pager[sid] = index
				state.presence = requestCardActive
			} else {
				clear(state.unread)
				clear(state.known)
				if state.presence == requestCardActive {
					state.presence = requestCardClosing
				}
			}
			activeSig.Set(active)
			target := float32(0)
			if active {
				target = 1
			}
			rm := c.Preferences().ReduceMotion
			if rm {
				presenceAnim.Jump(target)
				reduceOpacityAnim.Animate(target, nonMotionAnimation(100*time.Millisecond))
			} else {
				presenceAnim.Animate(target, n.Animation{Duration: 320 * time.Millisecond, Ease: n.CubicBezier(.2, 0, 0, 1)})
			}

			unread := 0
			kind := "问题"
			for _, page := range state.pages {
				if state.unread[page.key()] {
					unread++
					if page.question < 0 {
						kind = "请求"
					}
				}
			}
			noticeTarget := float32(0)
			if unread > 0 {
				state.noticeCount, state.noticeKind = unread, kind
				if c.Now().Before(state.noticeUntil) {
					noticeTarget = 92
					stopNoticeTimer()
					noticeCancel = c.After(state.noticeUntil.Sub(c.Now()), func() {
						noticeCancel = nil
						noticeWidthAnim.Animate(0, motionAnimation(240*time.Millisecond))
						stateRev.Set(stateRev.Peek() + 1)
					})
				}
			} else {
				stopNoticeTimer()
			}
			noticeWidthAnim.Animate(noticeTarget, motionAnimation(240*time.Millisecond))

			padTarget := float32(processingPanelExpandedDisclosureInset)
			if m.Collapsed[sid] {
				padTarget = processingPanelFoldedDisclosureInset
			}
			paddingAnim.Animate(padTarget, motionAnimation(240*time.Millisecond))
			stateRev.Set(stateRev.Peek() + 1)
		}

		n.Watch(func() uint64 {
			return sig.requestsRev.Get() + v.transcriptRev(sid).Get()
		}, func(_, _ uint64) { syncState() })
		n.Watch(func() bool {
			return noticeWidthAnim.Settled() && noticeWidthAnim.Get() <= 0.001
		}, func(done, _ bool) {
			if done && len(state.unread) > 0 && !c.Now().Before(state.noticeUntil) {
				clear(state.unread)
				state.noticeCount = 0
			}
		})

		isHidden := func() bool {
			if activeSig.Get() {
				return false
			}
			if c.Preferences().ReduceMotion {
				return presenceAnim.Get() <= 0.001 && reduceOpacityAnim.Get() <= .001
			}
			return presenceAnim.Get() <= 0.001
		}

		n.Watch(isHidden, func(hid, _ bool) {
			if hid && !activeSig.Peek() {
				state.pages = nil
				state.presence = requestCardHidden
				heightAnim.Jump(0)
				bodyMeasured.Set(false)
				stateRev.Set(stateRev.Peek() + 1)
			}
		})

		card := processingPanelSurface(
			n.Column().Key("pending:"+sid).Style(style.Width(style.Fill), style.MaxWidth(768)).Label("待处理请求卡片"),
			t,
		).Hidden(isHidden).
			IgnoreInput(func() bool { return !activeSig.Get() }).
			AccessHidden(func() bool { return !activeSig.Get() }).
			Style(
				style.Overflow(style.Clip),
				style.MarginBottom(func() float32 { return -8 * (1 - presenceAnim.Get()) }),
				style.Y(func() float32 {
					if c.Preferences().ReduceMotion {
						return 0
					}
					return 8 * (1 - presenceAnim.Get())
				}),
				style.Opacity(func() float32 {
					if c.Preferences().ReduceMotion {
						return reduceOpacityAnim.Get()
					}
					if presenceAnim.Get() <= 0.001 {
						return 0
					}
					return 1
				}),
				style.Height(func() style.Length {
					_ = stateRev.Get()
					if len(state.pages) == 0 || isHidden() {
						return style.Px(0)
					}
					if !bodyMeasured.Get() && !v.Model.Collapsed[sid] && presenceAnim.Get() >= 0.999 {
						return style.Auto
					}
					return style.Px((2*processingPanelBorder + processingPanelHeadingRow + 2*paddingAnim.Get() + heightAnim.Get()) * presenceAnim.Get())
				}),
			)

		card.Children(func() {
			n.Show(func() bool {
				_ = stateRev.Get()
				return len(state.pages) > 0 && !isHidden()
			}, func() {
				currentPageOf := func() (requestPage, int) {
					_ = stateRev.Get()
					if len(state.pages) == 0 {
						return requestPage{}, 0
					}
					idx := min(max(0, state.index), len(state.pages)-1)
					return state.pages[idx], idx
				}
				collapsedOf := func() bool {
					_ = stateRev.Get()
					_ = sig.requestsRev.Get()
					return v.Model.Collapsed[sid]
				}
				contentInset := float32(processingPanelInset - processingPanelBorder)
				var content n.Element
				content = n.Column().Ref(&content).Key("request-card-content").Style(
					style.Width(style.Fill),
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						pad := paddingAnim.Get()
						prog := (pad - processingPanelFoldedDisclosureInset) / (processingPanelExpandedDisclosureInset - processingPanelFoldedDisclosureInset)
						shift := processingPanelDisclosureShift * prog
						return style.Padding(style.Pad(pad-shift, contentInset, pad+shift, contentInset))
					}),
				)
				content.Children(func() {
					n.Row().Key("request-header").Style(style.Width(style.Fill), style.Height(processingPanelHeadingRow), style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Children(func() {
						headerTitleOf := func() (string, string, domain.PendingRequest) {
							page, _ := currentPageOf()
							r := page.request
							titleText, summary := r.Title, ""
							if collapsedOf() {
								summary = fmt.Sprintf("%d 个问题", len(state.pages))
								for _, p := range state.pages {
									if p.question < 0 {
										titleText, summary = "待处理", fmt.Sprintf("%d 项", len(state.pages))
										break
									}
								}
							}
							return titleText, summary, r
						}
						title := processingPanelDisclosure().Style(style.MinWidth(0), style.Shrink(1)).
							Label(func() string { _, _, r := headerTitleOf(); return r.Title }).
							Description(func() string { t1, sum, _ := headerTitleOf(); return t1 + " " + sum }).
							OnClick(func() {
								v.Model.Collapsed[sid] = !v.Model.Collapsed[sid]
								v.bump(sig.requestsRev)
							})
						title.Children(func() {
							n.Row().Style(style.MinWidth(0), style.Gap(processingPanelIconGap), style.Align(style.Baseline)).Children(func() {
								font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 13, Weight: 500}
								n.DynamicOn(func() bool {
									_, _, r := headerTitleOf()
									return r.Kind == "approval" || r.Kind == "permissions"
								}, func(isShield bool) {
									icon := questionIcon
									if isShield {
										icon = shieldIcon
									}
									t1, _, _ := headerTitleOf()
									inlineSymbol(icon, t1, font, processingPanelIconSize, t.TextMuted).Style(style.NoShrink(true))
								})
								n.Text(func() string { t1, _, _ := headerTitleOf(); return t1 }).Style(
									style.SingleLine(true),
									style.MinWidth(0),
									style.Ellipsis("…"),
									style.FontSize(13),
									style.FontWeight(500),
									style.FixedLineHeight(processingPanelHeadingLine),
								).TooltipTruncated()
								initTitle, _, _ := headerTitleOf()
								inlineSymbolRotated(disclosureDown, initTitle, font, 11, t.TextMuted, motionAnimation(180*time.Millisecond), func() float32 {
									if collapsedOf() {
										return -90
									}
									return 0
								}).Style(style.NoShrink(true))
							})
						})

						v.requestOriginDyn(t, func() domain.PendingRequest {
							p, _ := currentPageOf()
							return p.request
						})
						n.Row().Style(style.Grow(1), style.MinWidth(0))

						firstUnread := func() int {
							_ = stateRev.Get()
							for i, page := range state.pages {
								if state.unread[page.key()] {
									return i
								}
							}
							return -1
						}
						noticeHidden := func() bool { return noticeWidthAnim.Get() <= 0.001 }
						noticeInactive := func() bool { return firstUnread() < 0 }
						notice := n.Column().Key("request-arrival").
							Hidden(noticeHidden).
							IgnoreInput(noticeInactive).
							AccessHidden(noticeInactive).
							Style(
								style.Width(func() style.Length { return style.Px(noticeWidthAnim.Get()) }),
								style.Height(24),
								style.NoShrink(true),
								style.Overflow(style.Clip),
							)
						notice.Children(func() {
							button := n.ButtonBase().Style(
								style.Width(92),
								style.Height(24),
								style.NoShrink(true),
								style.Justify(style.End),
								textHoverStyle(style.Palette.TextMuted),
							).Label(func() string {
								_ = stateRev.Get()
								return "查看新增" + state.noticeKind
							}).OnClick(func() {
								if idx := firstUnread(); idx >= 0 {
									v.Model.Pager[sid] = idx
									v.Model.Collapsed[sid] = false
									v.bump(sig.requestsRev)
								}
							})
							button.Children(func() {
								n.Text(func() string {
									_ = stateRev.Get()
									return fmt.Sprintf("新增 %d 个%s", state.noticeCount, state.noticeKind)
								}).Style(style.FontSize(11), style.FixedLineHeight(18), style.SingleLine(true))
							})
						})

						unitOf := func() string {
							_ = stateRev.Get()
							for _, page := range state.pages {
								if page.question < 0 {
									return " 项"
								}
							}
							return " 个问题"
						}
						v.requestPager(
							t,
							sid,
							func() int { _, idx := currentPageOf(); return idx },
							func() int { _ = stateRev.Get(); return len(state.pages) },
							unitOf,
							collapsedOf,
						)
					})

					v.pendingBody(
						t,
						heightAnim,
						presenceAnim,
						bodyMeasured,
						currentPageOf,
						state.expandedOptions,
						expandedRev,
						collapsedOf,
						func() bool { return presenceAnim.Peek() < 1 },
					)

					n.Shortcut(n.Cmd|n.Alt, n.KeyLeft, func() {
						if !collapsedOf() && content.Valid() && content.FocusWithin() {
							if _, idx := currentPageOf(); idx > 0 {
								v.Model.Pager[sid] = idx - 1
								v.bump(sig.requestsRev)
							}
						}
					})
					n.Shortcut(n.Cmd|n.Alt, n.KeyRight, func() {
						if !collapsedOf() && content.Valid() && content.FocusWithin() {
							if _, idx := currentPageOf(); idx+1 < len(state.pages) {
								v.Model.Pager[sid] = idx + 1
								v.bump(sig.requestsRev)
							}
						}
					})
				})
			})
		})
	})
}

// Keep one total glyph mounted while its surrounding words become a pager.
func (v *View) requestPager(t *n.Theme, sid string, indexFn, totalFn func() int, unitFn func() string, collapsedFn func() bool) {
	sig := v.signals()
	targetOf := func() float32 {
		if !collapsedFn() && totalFn() > 1 {
			return 1
		}
		return 0
	}
	progressAnim := n.NewAnimated(targetOf(), motionAnimation(240*time.Millisecond))
	n.Watch(targetOf, func(tgt, _ float32) {
		progressAnim.Animate(tgt, motionAnimation(240*time.Millisecond))
	})

	prefixOf := func() string { return fmt.Sprintf("%d /", indexFn()+1) }
	prefixWidthOf := func() float32 {
		return n.ShapeText(prefixOf(), style.Of(style.Font("system-ui"), style.FontSize(11), style.FontWeight(400), style.FontFeatures("tnum")), 0).Width
	}
	suffixWidthOf := func() float32 {
		return n.ShapeText(unitFn(), style.Of(style.Font("system-ui"), style.FontSize(11), style.FontWeight(400)), 0).Width
	}

	row := n.Row().Key("request-pager").Style(
		style.Height(24),
		style.NoShrink(true),
		style.Gap(0),
		style.Align(style.Center),
		style.TextColor(style.Palette.TextMuted),
	).Label(func() string {
		if targetOf() == 1 {
			return fmt.Sprintf("%d / %d", indexFn()+1, totalFn())
		}
		return fmt.Sprintf("%d%s", totalFn(), unitFn())
	})

	inactive := func() bool { return targetOf() == 0 }
	row.Children(func() {
		previous := n.Column().Key("previous").
			Hidden(func() bool { return progressAnim.Get() <= 0.001 }).
			IgnoreInput(inactive).
			AccessHidden(inactive).
			Style(
				style.Width(func() style.Length { return style.Px(28 * progressAnim.Get()) }),
				style.Height(24),
				style.NoShrink(true),
				style.Overflow(style.Clip),
			)
		previous.Children(func() {
			ghost("‹", requestRadius).Style(style.Width(24), style.Height(24), style.Padding(0), style.Justify(style.Center)).
				Label("上一个请求").Tooltip("上一个请求 ⌘⌥←").
				Disabled(func() bool { return indexFn() == 0 }).
				OnClick(func() {
					if v.Model.Pager[sid] > 0 {
						v.Model.Pager[sid]--
						v.bump(sig.requestsRev)
					}
				})
		})
		n.Column().Key("prefix").
			Hidden(func() bool { return progressAnim.Get() <= 0.001 }).
			Style(
				style.Width(func() style.Length { return style.Px((prefixWidthOf() + 4) * progressAnim.Get()) }),
				style.Height(24),
				style.NoShrink(true),
				style.Justify(style.Center),
				style.Overflow(style.Clip),
			).Children(func() {
			n.Text(prefixOf).Style(
				style.Width(func() style.Length { return style.Px(prefixWidthOf()) }),
				style.NoShrink(true),
				style.FontSize(11),
				style.FontWeight(400),
				style.FontFeatures("tnum"),
				style.FixedLineHeight(20),
				style.SingleLine(true),
			)
		})
		n.Text(func() string { return fmt.Sprint(totalFn()) }).Key("total").Style(
			style.NoShrink(true),
			style.FontSize(11),
			style.FontWeight(400),
			style.FontFeatures("tnum"),
			style.FixedLineHeight(20),
		).Label("待处理总数")
		n.Column().Key("suffix").
			Hidden(func() bool { return progressAnim.Get() >= 0.999 }).
			Style(
				style.Width(func() style.Length { return style.Px(suffixWidthOf() * (1 - progressAnim.Get())) }),
				style.Height(24),
				style.NoShrink(true),
				style.Justify(style.Center),
				style.Overflow(style.Clip),
			).Children(func() {
			n.Text(unitFn).Style(
				style.Width(func() style.Length { return style.Px(suffixWidthOf()) }),
				style.NoShrink(true),
				style.FontSize(11),
				style.FontWeight(400),
				style.FixedLineHeight(20),
				style.SingleLine(true),
			)
		})
		next := n.Column().Key("next").
			Hidden(func() bool { return progressAnim.Get() <= 0.001 }).
			IgnoreInput(inactive).
			AccessHidden(inactive).
			Style(
				style.Width(func() style.Length { return style.Px(28 * progressAnim.Get()) }),
				style.Height(24),
				style.NoShrink(true),
				style.Align(style.End),
				style.Overflow(style.Clip),
			)
		next.Children(func() {
			ghost("›", requestRadius).Style(style.Width(24), style.Height(24), style.Padding(0), style.Justify(style.Center)).
				Label("下一个请求").Tooltip("下一个请求 ⌘⌥→").
				Disabled(func() bool { return indexFn() >= totalFn()-1 }).
				OnClick(func() {
					if v.Model.Pager[sid] < totalFn()-1 {
						v.Model.Pager[sid]++
						v.bump(sig.requestsRev)
					}
				})
		})
	})
}
