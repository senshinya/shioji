package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type gitLoadPhase uint8

const (
	gitUnrequested gitLoadPhase = iota
	gitRequesting
	gitReady
	gitRefreshing
)

type gitRequest struct {
	connection, epoch string
	refreshingChoices bool
}

type gitLoadState struct {
	phase            gitLoadPhase
	active           *gitRequest
	tag              string
	previous         *domain.GitStatus
	problem, details string
	recheckCheckout  bool
	showProblem      bool
}

type branchCheckout struct {
	connection, epoch      string
	branch, previousBranch string
	confirming             bool
}

func deviceConnectionEpoch(m *app.Model, connection string) string {
	if state := m.DeviceStates[connection]; state != nil {
		return state.ConnectionEpoch
	}
	if connection == "local" && len(m.DeviceStates) == 0 {
		return m.ConnectionEpoch
	}
	return ""
}

func (v *View) gitLoading(key string) bool {
	s := v.gitLoads[key]
	if s == nil || (s.phase != gitRequesting && s.phase != gitRefreshing) {
		return false
	}
	if s.active != nil && (s.active.connection != v.Model.ConnectionID() || s.active.epoch != v.Model.ConnectionEpoch) {
		return false
	}
	return true
}

func (v *View) gitBlocksSend(key string) bool {
	if v.Model.Active() || len(v.Model.Queue().Items) > 0 {
		return false
	}
	if load := v.gitLoads[key]; load != nil && load.recheckCheckout && v.gitLoading(key) {
		return true
	}
	if v.Model.SessionID != "" {
		return false
	}
	choice := v.Model.GitDrafts[v.Model.WorkspaceID]
	return (choice.Branch != "" || choice.NewWorktree) && v.Model.GitEpochs[key] != v.Model.ConnectionEpoch
}

func (s *gitLoadState) begin() {
	if s.phase == gitReady {
		s.phase = gitRefreshing
	} else {
		s.phase = gitRequesting
	}
}

func (s *gitLoadState) finish() {
	if s.phase == gitRefreshing {
		s.phase = gitReady
	} else {
		s.phase = gitUnrequested
	}
}

func (v *View) gitQuery() (string, protocol.GitQuery) {
	m := v.Model
	q := protocol.GitQuery{WorkspaceID: m.WorkspaceID, SessionID: m.SessionID}
	if m.SessionID != "" {
		for _, s := range m.Snapshot.Sessions {
			if s.ID == m.SessionID {
				q.WorkspaceID = s.WorkspaceID
			}
		}
		return "session:" + m.SessionID, q
	}
	return "workspace:" + m.WorkspaceID, q
}

func (v *View) requestGit(force bool) {
	if v.Controller == nil || !v.Model.Connected || v.currentConnectionPhase() != app.ConnectionIdle {
		return
	}
	key, q := v.gitQuery()
	if q.WorkspaceID == "" || v.activeBranchCheckout(key) != nil {
		return
	}
	if v.gitLoads == nil {
		v.gitLoads = map[string]*gitLoadState{}
	}
	state := v.gitLoads[key]
	if state == nil {
		state = &gitLoadState{}
		// Home already displayed this checkout. Carry its branch row through
		// the receipt -> session-status handoff without treating it as fresh
		// permission to switch branches (GitEpochs still comes from the worker).
		if sent := v.sent; sent != nil && sent.origin == "" && sent.session == q.SessionID && q.SessionID != "" {
			if previous, ok := v.Model.GitStatuses["workspace:"+sent.workspace]; ok && previous.Applicable {
				if branch := v.Model.GitDrafts[sent.workspace].Branch; branch != "" {
					previous.Branch = branch
				}
				state.previous = &previous
			}
		}
		v.gitLoads[key] = state
	}
	revision := int64(0)
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == q.WorkspaceID {
			revision = w.Revision
		}
	}
	tag := fmt.Sprintf("%s:%d", v.Model.ConnectionEpoch, revision)
	if v.Model.Details[q.SessionID].Session.ContextChanged {
		tag += ":review"
	}
	if force {
		state.showProblem = true
		v.bump(v.signals().branchRev)
	}
	if v.gitLoading(key) || (!force && state.tag == tag) {
		return
	}
	connection := v.Model.ConnectionID()
	epoch := v.Model.ConnectionEpoch
	req := &gitRequest{
		connection: connection, epoch: epoch,
		refreshingChoices: state.phase == gitReady && state.tag == tag && state.problem == "" && !state.recheckCheckout,
	}
	state.active = req
	state.begin()
	v.bump(v.signals().branchRev)
	accepted := v.do(app.Job{ConnectionID: connection, Method: "git.status", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer v.bump(v.signals().branchRev)
		current := state.active == req
		if current {
			state.active = nil
			state.finish()
		}
		waiting := v.feedbackGitWait == key
		if waiting && (current || state.active == nil) {
			v.feedbackGitWait = ""
		}
		if !current || deviceConnectionEpoch(m, connection) != epoch {
			return
		}
		state.tag = tag
		var status domain.GitStatus
		if err == nil {
			err = json.Unmarshal(b, &status)
		}
		if err != nil {
			if waiting || m.GitEpochs[key] != epoch {
				state.showProblem = true
			}
			state.problem, state.details = "无法读取分支", gitFeedbackDetail(err)
			if state.recheckCheckout {
				state.problem = "分支切换结果待确认"
			}
			return
		}
		state.phase, state.previous = gitReady, nil
		state.recheckCheckout, state.showProblem = false, false
		if m.ConnectionID() == connection {
			m.SetGitStatus(key, status)
		} else {
			m.ApplyDeviceUpdate(connection, func(p *app.Model) { p.SetGitStatus(key, status) })
		}
	}})
	if !accepted {
		if state.active == req {
			state.active = nil
			state.finish()
		}
	} else {
		state.problem, state.details = "", ""
	}
	v.bump(v.signals().branchRev)
}

func (v *View) gitActionReady(key string) bool {
	m := v.Model
	if !m.Connected || m.GitEpochs[key] != m.ConnectionEpoch || v.activeBranchCheckout(key) != nil {
		return false
	}
	if !v.gitLoading(key) {
		return true
	}
	// A menu refresh can run alongside a choice already observed in this
	// connection and workspace revision. The worker still validates the action.
	req := v.gitLoads[key].active
	return req != nil && req.refreshingChoices && v.feedbackGitWait != key
}

func (v *View) canSwitchBranch() bool {
	m := v.Model
	key, _ := v.gitQuery()
	if !v.gitActionReady(key) {
		return false
	}
	for _, s := range m.Snapshot.Sessions {
		if s.ID == m.SessionID && (s.Status.BlocksCheckout() || s.Goal.Active()) {
			return false
		}
	}
	for _, r := range m.Details[m.SessionID].Requests {
		if r.State.AwaitingResolution() {
			return false
		}
	}
	for _, in := range m.Pending {
		if in.SessionID == m.SessionID {
			return false
		}
	}
	return true
}

func (v *View) canConfirmBranch(key string) bool {
	m := v.Model
	session := m.Details[m.SessionID].Session
	if session.ID == "" || session.Status == domain.ExecutionUnknown || session.ExecutionGuard != "" || m.ArchivedContext() != "" ||
		!v.gitActionReady(key) || !m.GitStatuses[key].Applicable || m.WorkerMinor < protocol.GitConfirmationMinor {
		return false
	}
	return m.WorkerMinor >= protocol.ActiveGitConfirmationMinor || v.canSwitchBranch()
}

func (v *View) activeBranchCheckout(key string) *branchCheckout {
	if p := v.splitRoot().branchCheckouts[key]; p != nil && p.connection == v.Model.ConnectionID() && p.epoch == v.Model.ConnectionEpoch {
		return p
	}
	return nil
}

func (v *View) chooseBranch(branch string) {
	m := v.Model
	v.branchOpen = false
	v.signals().branchOpen.Set(false)
	if m.SessionID == "" {
		choice := m.GitDrafts[m.WorkspaceID]
		choice.Branch = branch
		m.GitDrafts[m.WorkspaceID] = choice
		v.Sync()
		return
	}
	if !v.canSwitchBranch() || v.Controller == nil {
		v.Sync()
		return
	}
	v.submitBranchAction(branch, nil)
	v.Sync()
}

func (v *View) confirmBranch(status domain.GitStatus) {
	key, _ := v.gitQuery()
	if !v.canConfirmBranch(key) || v.Controller == nil {
		return
	}
	v.branchOpen = false
	v.signals().branchOpen.Set(false)
	v.submitBranchAction(status.Branch, &status.Head)
	v.Sync()
}

func (v *View) submitBranchAction(branch string, observedHead *string) {
	m := v.Model
	key, q := v.gitQuery()
	root := v.splitRoot()
	pending := &branchCheckout{connection: m.ConnectionID(), epoch: m.ConnectionEpoch, branch: branch, previousBranch: m.GitStatuses[key].Branch, confirming: observedHead != nil}
	checkout := protocol.CheckoutInput{GitQuery: q, Branch: branch}
	method, input := "git.checkout", any(checkout)
	if observedHead != nil {
		method, input = "git.confirm", protocol.ConfirmCheckoutInput{CheckoutInput: checkout, Head: *observedHead}
	}
	if root.branchCheckouts == nil {
		root.branchCheckouts = map[string]*branchCheckout{}
	}
	// The action's receipt supersedes any older menu read, even when the
	// read returns after the checkout has completed.
	if state := v.gitLoads[key]; state != nil && state.active != nil {
		state.active = nil
		state.finish()
	}
	root.branchCheckouts[key] = pending
	v.bump(v.signals().branchRev)
	if !v.do(app.Job{Method: method, Input: input, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer v.bump(v.signals().branchRev)
		if root.branchCheckouts[key] != pending {
			return
		}
		delete(root.branchCheckouts, key)
		if v.deviceState(pending.connection).ConnectionEpoch != pending.epoch {
			return
		}
		current := m.GitStatuses[key].Branch
		if current != pending.previousBranch && current == pending.branch {
			return // A newer, independently delivered checkout observation owns the row.
		}
		var status domain.GitStatus
		if err == nil {
			err = json.Unmarshal(b, &status)
		}
		if err != nil {
			v.branchCheckoutError(key, pending, err)
			return
		}
		if state := v.gitLoads[key]; state != nil {
			state.problem, state.details = "", ""
		}
		if m.ConnectionID() == pending.connection {
			m.SetGitStatus(key, status)
		} else {
			m.ApplyDeviceUpdate(pending.connection, func(p *app.Model) { p.SetGitStatus(key, status) })
		}
	}}) {
		delete(root.branchCheckouts, key)
		v.branchCheckoutError(key, pending, &protocol.RemoteError{Code: "notSent", Message: "设备操作繁忙"})
	}
}

func gitFeedbackDetail(err error) string {
	if isFeedbackTimeout(err.Error()) {
		return "等待设备响应超时。"
	}
	if strings.Contains(err.Error(), exec.ErrWaitDelay.Error()) {
		return "Git 未返回完整结果"
	}
	return err.Error()
}

func (v *View) branchCheckoutError(key string, pending *branchCheckout, err error) {
	if v.gitLoads == nil {
		v.gitLoads = make(map[string]*gitLoadState)
	}
	state := v.gitLoads[key]
	if state == nil {
		state = &gitLoadState{}
		v.gitLoads[key] = state
	}
	var remote *protocol.RemoteError
	state.recheckCheckout = !pending.confirming && (!errors.As(err, &remote) || remote.Code == "gitOutputIncomplete" || strings.Contains(err.Error(), exec.ErrWaitDelay.Error()))
	state.problem, state.details, state.showProblem = "无法切换分支", gitFeedbackDetail(err), true
	if pending.confirming {
		state.problem = "无法确认分支"
	}
	if state.recheckCheckout {
		state.problem = "分支切换结果待确认"
		if current, _ := v.gitQuery(); current == key && v.Model.ConnectionID() == pending.connection {
			v.requestGit(true)
		}
	}
	v.bump(v.signals().branchRev)
}

type branchViewSnap struct {
	key            string
	status         domain.GitStatus
	known          bool
	load           *gitLoadState
	showIssue      bool
	rechecking     bool
	visible        bool
	branch         string
	label          string
	contextChanged bool
	canSwitch      bool
	canReview      bool
	pending        *branchCheckout
}

func (v *View) readBranchViewSnap(home bool) branchViewSnap {
	sig := v.signals()
	sig.branchRev.Get()
	sig.activeSessionID.Get()
	sig.activeWorkspaceID.Get()
	sig.composerRev.Get()

	key, _ := v.gitQuery()
	status, known := v.composerGitStatus(key)
	load := v.gitLoads[key]
	showIssue := load != nil && load.problem != "" && (!known || load.showProblem || v.feedbackGitWait == key)
	rechecking := load != nil && (load.recheckCheckout || v.feedbackGitWait == key || !known && load.showProblem) && v.gitLoading(key)
	visible := known && status.Applicable || showIssue || rechecking

	branch := status.Branch
	if home {
		if draftBranch := v.Model.GitDrafts[v.Model.WorkspaceID].Branch; draftBranch != "" {
			branch = draftBranch
		}
	}
	label := branch
	if label == "" {
		label = "分离 HEAD"
		if len(status.Head) >= 7 {
			label += " · " + status.Head[:7]
		}
	}
	contextChanged := !home && v.Model.Details[v.Model.SessionID].Session.ContextChanged
	if contextChanged {
		label += " · 待确认"
	}
	return branchViewSnap{
		key:            key,
		status:         status,
		known:          known,
		load:           load,
		showIssue:      showIssue,
		rechecking:     rechecking,
		visible:        visible,
		branch:         branch,
		label:          label,
		contextChanged: contextChanged,
		canSwitch:      v.canSwitchBranch(),
		canReview:      contextChanged && v.Model.Connected,
		pending:        v.activeBranchCheckout(key),
	}
}

func (v *View) branchPickerPopover(t *n.Theme, trigger n.Element, openSig *n.Signal[bool], home bool) {
	c := n.Current()
	popover(trigger, openSig, func(panel n.Element) {
		searchSig := v.stringSignal("branch-search", &v.branchSearch)
		cursorSig := n.NewSignal("")
		searchFocused := n.NewSignal(true)

		var previousQuery string
		var shown []string
		choicesMemo := n.NewMemoFunc(func() []string {
			branches := v.readBranchViewSnap(home).status.Branches
			needle := strings.ToLower(searchSig.Get())
			choices := branches
			if needle != "" {
				choices = nil
				for _, name := range branches {
					if strings.Contains(strings.ToLower(name), needle) {
						choices = append(choices, name)
					}
				}
			}
			if needle == previousQuery {
				choices = stableSearchResults(shown, choices, func(name string) string { return name })
			}
			previousQuery, shown = needle, choices
			return choices
		}, slices.Equal[[]string])
		choicesFn := choicesMemo.Get

		enabledFor := func(snap branchViewSnap, name string) bool {
			if !home && name == snap.status.Branch {
				return snap.contextChanged && v.canConfirmBranch(snap.key)
			}
			return snap.canSwitch
		}

		chooseBranchName := func(name string) {
			snap := n.Untrack(func() branchViewSnap { return v.readBranchViewSnap(home) })
			if !enabledFor(snap, name) {
				return
			}
			if !home && name == snap.status.Branch {
				v.confirmBranch(snap.status)
			} else {
				v.chooseBranch(name)
			}
		}

		compactMenuSurface(panel, t).Style(style.Width(260), style.Gap(4)).Children(func() {
			search := textField(searchSig).
				Placeholder("搜索分支…").
				OnChange(func() {
					cursorSig.Set("")
					v.branchSearch = searchSig.Peek()
				}).
				OnTextKey(func(key n.TextKey) bool {
					if key.Mods != 0 {
						return false
					}
					switch key.Key {
					case n.KeyDown, n.KeyUp, n.KeyHome, n.KeyEnd, n.KeyEnter:
					default:
						return false
					}
					snap := n.Untrack(func() branchViewSnap { return v.readBranchViewSnap(home) })
					choices := choicesMemo.Peek()
					options := slices.DeleteFunc(slices.Clone(choices), func(name string) bool { return !enabledFor(snap, name) })
					if len(options) == 0 {
						return false
					}
					index := slices.Index(options, cursorSig.Peek())
					switch key.Key {
					case n.KeyDown:
						index = min(index+1, len(options)-1)
					case n.KeyUp:
						if index < 0 {
							index = len(options)
						}
						index = max(0, index-1)
					case n.KeyHome:
						index = 0
					case n.KeyEnd:
						index = len(options) - 1
					case n.KeyEnter:
						chooseBranchName(options[max(0, index)])
						return true
					}
					next := options[index]
					cursorSig.Set(next)
					if v.branchList != nil {
						if pos := slices.Index(choices, next); pos >= 0 {
							v.branchList.ScrollTo(pos, 0)
						}
					}
					return true
				})
			search.Style(style.Width(style.Fill), style.Height(28), style.FontSize(12)).
				Label("搜索分支").
				AutoFocus().
				OnFocus(func(on bool) { searchFocused.Set(on) })

			n.Show(func() bool {
				snap := v.readBranchViewSnap(home)
				return !home && snap.contextChanged
			}, func() {
				confirm := ghost("确认当前分支").Style(style.Width(style.Fill), style.FontSize(12)).
					Disabled(func() bool {
						snap := v.readBranchViewSnap(home)
						return !v.canConfirmBranch(snap.key)
					}).
					Tooltip(func() string {
						snap := v.readBranchViewSnap(home)
						if v.Model.WorkerMinor < protocol.GitConfirmationMinor || snap.contextChanged && !snap.canSwitch && v.Model.WorkerMinor < protocol.ActiveGitConfirmationMinor {
							return "更新执行服务后可确认当前分支"
						}
						return ""
					})
				confirm.OnClick(func() {
					snap := n.Untrack(func() branchViewSnap { return v.readBranchViewSnap(home) })
					v.confirmBranch(snap.status)
				})
			})

			n.Show(func() bool { return len(choicesFn()) == 0 }, func() {
				n.Text("没有匹配的分支").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(8))
			})

			branchHeight := n.AnimateTo(func() float32 {
				return min(240, float32(len(choicesFn()))*28)
			}, motionAnimation(160*time.Millisecond))

			v.branchList = n.List(choicesFn, func(name string) string { return name }, func(name string, _ n.ListRow) {
				isCurrent := func() bool { return v.readBranchViewSnap(home).branch == name }
				isDisabled := func() bool { return !enabledFor(v.readBranchViewSnap(home), name) }
				row := control(compactMenuRowRadius).
					Style(
						style.Width(style.Fill),
						style.MinHeight(compactMenuRowHeight),
						style.Padding(3, compactMenuRowInset),
						style.Radius(compactMenuRowRadius),
						style.Background(func() style.Color {
							if searchFocused.Get() && cursorSig.Get() == name {
								return style.Palette.Selection
							}
							return style.Transparent
						}),
					).
					Label("分支:" + name).
					Role(n.RoleMenuItemRadio).
					AccessSelected(isCurrent).
					Disabled(isDisabled)
				row.Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
						n.Text(name).Style(style.Grow(1), style.FontSize(compactMenuFontSize), style.FixedLineHeight(20))
						n.Show(isCurrent, func() {
							inlineSymbol(check, name, n.Font{Family: n.Untrack(c.Theme).Font, Size: 13, Weight: 400}, 14, style.Palette.Text)
						})
					})
				})
				row.OnClick(func() {
					chooseBranchName(name)
				})
			}).Style(
				style.Width(style.Fill),
				style.Height(func() style.Length { return style.Px(branchHeight.Get()) }),
			)
		})
	})
}

func (v *View) branchStrip(t *n.Theme, home bool) {
	sig := v.signals()
	openSig := sig.branchOpen
	n.Watch(openSig.Get, func(on, _ bool) {
		v.branchOpen = on
	})
	n.Watch(func() string {
		sig.branchRev.Get()
		sig.composerRev.Get()
		sig.activeSessionID.Get()
		sig.activeWorkspaceID.Get()
		return fmt.Sprintf("%s:%t:%s:%d", v.Model.ConnectionID(), v.Model.Connected, v.Model.ConnectionEpoch, v.currentConnectionPhase())
	}, func(_, _ string) {
		if v.archive == nil || !v.archive.open {
			v.requestGit(false)
		}
	})

	initialSnap := n.Untrack(func() branchViewSnap { return v.readBranchViewSnap(home) })
	retained := n.NewSignalFunc(initialSnap, nil)
	n.Watch(func() string {
		snap := v.readBranchViewSnap(home)
		if !snap.visible {
			return ""
		}
		return snap.label
	}, func(lbl, _ string) {
		if lbl != "" {
			retained.Set(n.Untrack(func() branchViewSnap { return v.readBranchViewSnap(home) }))
		}
	})

	heightAnim := n.AnimateTo(func() float32 {
		if v.readBranchViewSnap(home).visible {
			return 25
		}
		return 0
	}, motionAnimation(180*time.Millisecond))

	frame := n.Column().Key("branch-presence").
		Style(
			style.Width(style.Fill),
			style.Overflow(style.Clip),
			style.Margin(0, 0, -4, 0),
			style.Height(func() style.Length { return style.Px(heightAnim.Get()) }),
			n.LiveOpacity(func() float32 { return heightAnim.Get() / 25 }),
		).
		IgnoreInput(func() bool { return !v.readBranchViewSnap(home).visible }).
		AccessHidden(func() bool { return !v.readBranchViewSnap(home).visible })

	frame.Children(func() {
		n.Show(func() bool { return heightAnim.Get() > 0 }, func() {
			n.Row().Key("branch-strip").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Width(style.Fill), style.Height(21), style.Gap(12), style.Align(style.Center)).Children(func() {
				n.Show(func() bool {
					snap := v.readBranchViewSnap(home)
					return snap.showIssue || snap.rechecking
				}, func() {
					n.Show(func() bool { return v.readBranchViewSnap(home).rechecking }, func() {
						n.Text(func() string {
							snap := v.readBranchViewSnap(home)
							if snap.load != nil && (snap.load.recheckCheckout || v.feedbackGitWait == snap.key) {
								return "正在核对当前分支"
							}
							return "正在读取分支"
						}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					}, func() {
						n.Text(func() string {
							if load := v.readBranchViewSnap(home).load; load != nil {
								return load.problem
							}
							return ""
						}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted)).Tooltip(func() string {
							if load := v.readBranchViewSnap(home).load; load != nil {
								return feedbackDetails(load.details)
							}
							return ""
						})
						ghost("重新读取分支").Style(style.FontSize(11), style.Height(21)).
							Disabled(func() bool {
								sig.branchRev.Get()
								return !v.Model.Connected
							}).
							OnClick(func() {
								v.requestGit(true)
								v.Sync()
							})
					})
				}, func() {
					labelFn := func() string {
						if snap := v.readBranchViewSnap(home); snap.visible {
							return snap.label
						}
						return retained.Get().label
					}
					trigger := control(5).
						Style(style.Height(21), style.MaxWidth(330), style.MinWidth(0), style.Shrink(1), style.Padding(2, 10), style.Radius(5)).
						Label("选择分支").
						Tooltip(labelFn).
						Disabled(func() bool {
							snap := v.readBranchViewSnap(home)
							return !snap.canSwitch && !snap.canReview
						}).
						Children(func() {
							inlineIconTextDyn(branchIcon, labelFn, n.Font{Family: "Menlo", Size: 11, Weight: 400}, 12, 5, style.Palette.TextMuted).
								Style(style.MinWidth(0), style.Shrink(1), style.Ellipsis("…"))
						})
					trigger.OnClick(func() {
						next := !openSig.Peek()
						v.branchOpen = next
						v.branchSearch = ""
						openSig.Set(next)
						v.requestGit(true)
						v.Sync()
					})
					v.branchPickerPopover(t, trigger, openSig, home)

					n.Show(func() bool {
						snap := v.readBranchViewSnap(home)
						return snap.pending != nil && (snap.pending.previousBranch == snap.pending.branch || snap.branch != snap.pending.branch)
					}, func() {
						n.Text(func() string {
							if p := v.readBranchViewSnap(home).pending; p != nil && p.confirming {
								return "正在确认分支"
							}
							return "正在切换分支"
						}).Key("branch-checkout").
							Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).
							Tooltip(func() string {
								if p := v.readBranchViewSnap(home).pending; p != nil {
									return p.branch
								}
								return ""
							})
					})

					if home {
						isolateSig := n.NewSignal(v.Model.GitDrafts[v.Model.WorkspaceID].NewWorktree)
						n.Watch(func() bool {
							sig.branchRev.Get()
							sig.activeWorkspaceID.Get()
							return v.Model.GitDrafts[v.Model.WorkspaceID].NewWorktree
						}, func(val, _ bool) {
							if isolateSig.Peek() != val {
								isolateSig.Set(val)
							}
						})
						controlFeedback(
							n.Checkbox(isolateSig, "新建 worktree").
								Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.Align(style.Center)).
								Disabled(func() bool {
									snap := v.readBranchViewSnap(home)
									return !v.Model.Connected || snap.status.Head == ""
								}).
								OnChange(func() {
									choice := v.Model.GitDrafts[v.Model.WorkspaceID]
									choice.NewWorktree = isolateSig.Peek()
									v.Model.GitDrafts[v.Model.WorkspaceID] = choice
									v.Sync()
								}),
							4,
						)
					}
				})
			})
		})
	})
}

// toolbarBranchControl renders the single interactive branch picker in the
// conversation top bar for existing sessions (replacing the duplicate row
// inside the composer).
func (v *View) toolbarBranchControl(t *n.Theme) {
	sig := v.signals()
	openSig := sig.branchOpen
	n.Watch(openSig.Get, func(on, _ bool) {
		v.branchOpen = on
	})
	n.Watch(func() string {
		sig.branchRev.Get()
		sig.composerRev.Get()
		sig.activeSessionID.Get()
		sig.activeWorkspaceID.Get()
		return fmt.Sprintf("%s:%t:%s:%d", v.Model.ConnectionID(), v.Model.Connected, v.Model.ConnectionEpoch, v.currentConnectionPhase())
	}, func(_, _ string) {
		if v.archive == nil || !v.archive.open {
			v.requestGit(false)
		}
	})

	n.Show(func() bool { return v.readBranchViewSnap(false).visible }, func() {
		n.Show(func() bool {
			snap := v.readBranchViewSnap(false)
			return snap.showIssue || snap.rechecking
		}, func() {
			n.Show(func() bool { return v.readBranchViewSnap(false).rechecking }, func() {
				n.Text("读取分支…").Key("tb-branch-loading").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			}, func() {
				ghost("重试分支").Style(style.FontSize(11), style.Height(22)).
					Disabled(func() bool {
						sig.branchRev.Get()
						return !v.Model.Connected
					}).
					OnClick(func() {
						v.requestGit(true)
						v.Sync()
					})
			})
		}, func() {
			labelFn := func() string { return v.readBranchViewSnap(false).label }
			canInteract := func() bool {
				snap := v.readBranchViewSnap(false)
				return snap.canSwitch || snap.canReview
			}
			trigger := control(6).
				Style(style.Height(24), style.MaxWidth(196), style.MinWidth(0), style.Shrink(1), style.Padding(2, 8), style.Radius(6), style.Background(style.Palette.Text.Alpha(.045))).
				Label("选择分支").
				Tooltip(labelFn).
				Disabled(func() bool { return !canInteract() }).
				Children(func() {
					n.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						inlineIconTextDyn(branchIcon, labelFn, n.Font{Family: "Menlo", Size: 11, Weight: 400}, 12, 4, style.Palette.TextMuted).
							Style(style.MinWidth(0), style.Shrink(1), style.Ellipsis("…"))
						n.Show(canInteract, func() {
							n.Icon(disclosureDown).Style(style.Width(10), style.Height(10), style.TextColor(style.Palette.TextMuted), style.NoShrink(true)).Role(n.RoleNone)
						})
					})
				})
			trigger.OnClick(func() {
				next := !openSig.Peek()
				v.branchOpen = next
				v.branchSearch = ""
				openSig.Set(next)
				v.requestGit(true)
				v.Sync()
			})
			v.branchPickerPopover(t, trigger, openSig, false)

			n.Show(func() bool {
				snap := v.readBranchViewSnap(false)
				return snap.pending != nil && (snap.pending.previousBranch == snap.pending.branch || snap.branch != snap.pending.branch)
			}, func() {
				n.Text(func() string {
					if p := v.readBranchViewSnap(false).pending; p != nil && p.confirming {
						return "正在确认分支"
					}
					return "正在切换分支"
				}).Key("toolbar-branch-checkout").
					Style(style.FontSize(11), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true)).
					Tooltip(func() string {
						if p := v.readBranchViewSnap(false).pending; p != nil {
							return p.branch
						}
						return ""
					})
			})
		})
	})
}

// Last accepted metadata keeps geometry stable; only a fresh worker status
// populates GitEpochs and authorizes checkout or submission.
func (v *View) composerGitStatus(key string) (domain.GitStatus, bool) {
	m := v.Model
	if status, ok := m.GitStatuses[key]; ok {
		return status, true
	}
	if load := v.gitLoads[key]; load != nil && load.previous != nil {
		return *load.previous, true
	}
	if m.SessionID != "" {
		for _, s := range m.Snapshot.Sessions {
			if s.ID == m.SessionID {
				return domain.GitStatus{Applicable: s.Context.Repository != "" || s.GitBranch != "" || s.GitHead != "", Repository: s.Context.Repository, Branch: s.GitBranch, Head: s.GitHead}, true
			}
		}
	}
	if repo, ok := m.GitRepositories[m.WorkspaceID]; ok {
		return domain.GitStatus{Applicable: repo != "", Repository: repo, Branch: m.GitDrafts[m.WorkspaceID].Branch}, true
	}
	return domain.GitStatus{}, false
}
