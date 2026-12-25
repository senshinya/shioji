//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

type mobileRequest struct {
	busy       bool
	confirming bool
	err        string
	rev        *ui.Signal[uint64]
}

func (r *mobileRequest) signal() *ui.Signal[uint64] {
	if r.rev == nil {
		r.rev = ui.NewSignal(uint64(0))
	}
	return r.rev
}

func (r *mobileRequest) bump() {
	if r != nil && r.rev != nil {
		r.rev.Set(r.rev.Peek() + 1)
	}
}

// friendlyMobileError redacts sensitive diagnostics and maps raw Go/SSH/network
// error strings into concise, actionable Chinese messages for mobile UI.
func friendlyMobileError(text string) string {
	cleaned := mobileclient.RedactOperationDiagnostics(text)
	if cleaned == "" {
		return ""
	}
	lower := strings.ToLower(cleaned)
	switch {
	case strings.Contains(lower, "context deadline exceeded"), strings.Contains(lower, "i/o timeout"):
		return "连接超时，请检查网络或设备状态后重试"
	case strings.Contains(lower, "connection refused"):
		return "无法连接到设备，请确认 SSH 或执行服务已运行"
	case strings.Contains(lower, "no route to host"), strings.Contains(lower, "network is unreachable"):
		return "无法到达目标主机，请检查网络或 Tailnet 连接"
	case strings.Contains(lower, "no such host"), strings.Contains(lower, "lookup "):
		return "无法解析主机地址，请检查主机名或网络设置"
	case strings.Contains(lower, "ssh: unable to authenticate"), strings.Contains(lower, "ssh: handshake failed"):
		return "SSH 验证失败，请检查登录凭据或主机配置"
	case strings.Contains(lower, "broken pipe"), strings.Contains(lower, "connection reset by peer"):
		return "与设备的连接已中断，请重试"
	case lower == "eof", strings.HasSuffix(lower, ": eof"), strings.Contains(lower, "unexpected eof"):
		return "与设备的连接已断开，请重试"
	case strings.Contains(lower, "x509:"), strings.Contains(lower, "tls:"):
		return "安全连接校验失败，请检查网络环境"
	case strings.Contains(lower, "permission denied"):
		return "没有操作权限，请检查设备权限设置"
	case strings.Contains(lower, "no such file or directory"):
		return "找不到对应的文件或目录"
	default:
		return cleaned
	}
}

func (r *mobileRequest) status() {
	ui.Dynamic(func() {
		r.signal().Get()
		if r.err != "" {
			label(friendlyMobileError(r.err), 13, mobilePalette.warning).Style(s.Padding(8, 0))
		} else if r.busy && !r.confirming {
			mobileMessage("正在处理…")
		}
	})
}

// A page has its own result and error state. Jobs capture the current
// connection epoch and never update a page after it has left navigation.
func (a *mobileApp) pageJob(w *mygo.Window, state *mobileRequest, method string, input any, done func(json.RawMessage) error) {
	a.pageJobPrepared(w, state, method, input, nil, done)
}

func (a *mobileApp) pageJobPrepared(w *mygo.Window, state *mobileRequest, method string, input any, prepare func() error, done func(json.RawMessage) error) {
	a.runPageJob(nil, w, state, method, input, prepare, done)
}

func (a *mobileApp) runPageJob(ctx context.Context, w *mygo.Window, state *mobileRequest, method string, input any, prepare func() error, done func(json.RawMessage) error) {
	a.runPageJobResult(ctx, w, state, method, input, prepare, func(data json.RawMessage, err error) error {
		if err == nil && done != nil {
			return done(data)
		}
		return err
	})
}

func (a *mobileApp) runPageJobResult(ctx context.Context, w *mygo.Window, state *mobileRequest, method string, input any,
	prepare func() error, result func(json.RawMessage, error) error) {
	if state.busy || !a.pageCurrent(w) {
		return
	}
	model := a.model
	controller := a.controller
	state.err = ""
	if a.controller == nil || !a.model.Connected {
		state.err = "连接执行设备后再试"
		state.bump()
		a.refresh()
		return
	}
	state.busy = true
	if !a.controller.Do(app.Job{Context: ctx, Method: method, Input: input, ConnectionEpoch: a.model.ConnectionEpoch, Prepare: prepare,
		Apply: func(_ *app.Model, data json.RawMessage, err error) {
			state.busy = false
			if a.closed || !a.pageCurrent(w) || a.model != model || a.controller != controller || ctx != nil && ctx.Err() != nil {
				return
			}
			if err = result(data, err); err != nil {
				state.err = err.Error()
			}
			state.bump()
			a.refresh()
		},
	}) {
		state.busy = false
		if err := result(nil, &protocol.RemoteError{Code: "notSent", Message: "请求繁忙，请稍后重试"}); err != nil {
			state.err = err.Error()
		}
	}
	state.bump()
	a.refresh()
}

func decodePage[T any](done func(T) error) func(json.RawMessage) error {
	return func(data json.RawMessage) error {
		var value T
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		return done(value)
	}
}

func (a *mobileApp) openPlan(parent *mygo.Window, sid string) {
	var w *mygo.Window
	w = a.page("计划与任务", func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				a.transcriptRev(sid).Get()
				sig.requestsRev.Get()
				sig.devicesRev.Get()
				d := a.model.Details[sid]
				mobileSection("计划步骤")
				if d.Plan == nil {
					mobileMessage("本轮暂无计划")
				} else {
					if d.Plan.Narrative != "" {
						markdown.View(d.Plan.Narrative, &markdown.Options{Theme: mobileMarkdownTheme(markdown.Theme{})}).Key("plan-narrative").Selectable()
					}
					if d.Plan.Explanation != "" {
						mobileMessage(d.Plan.Explanation)
					}
					for _, step := range d.Plan.Steps {
						mobilePlanStep(step, a.model.Connected)
					}
					if d.Plan.Truncated {
						mobileMessage("任务内容过长，已截断显示")
					}
				}
				mobileGroupHeading("本轮活动")
				a.workRows(w, sid, "")
			})
		})
	})
	a.pushNative(parent, w)
}

func mobilePlanStep(step domain.PlanStep, connected bool) {
	p := palette()
	font := mobileStatusFont(captionTextSize)
	status, ink := "待处理", p.secondary
	running := step.Status == "running" || step.Status == "in_progress"
	if running {
		status, ink = "进行中", p.ink
	} else if step.Status == "completed" {
		status = "已完成"
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 0), s.Gap(8), s.Align(s.Baseline)).Children(func() {
		switch {
		case running:
			transcriptStatusDot(step.Text, font, p.active, connected)
		case step.Status == "completed":
			transcriptSymbol(checkSymbol, step.Text, font, 14, p.secondary)
		default:
			transcriptStatusDot(step.Text, font, p.secondary, false)
		}
		text := label(step.Text, captionTextSize, ink).Value(status).Style(s.Grow(1), s.MinWidth(0), s.FixedLineHeight(mobileStatusLineHeight(font)))
		if running && connected {
			mobileShimmeredText(text)
		}
	})
}

func (a *mobileApp) openWorkList(parent *mygo.Window, sid, kind, title string) {
	var w *mygo.Window
	w = a.page(title, func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				a.transcriptRev(sid).Get()
				sig.requestsRev.Get()
				sig.devicesRev.Get()
				a.workRows(w, sid, kind)
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) workRows(parent *mygo.Window, sid, kind string) {
	detail := a.model.Details[sid]
	found := false
	if kind == "" || kind == "agent" {
		if a.delegatedChildRows(parent, sid) {
			found = true
		}
	}
	for _, work := range domain.SessionWorks(detail) {
		if kind != "" && work.Kind != kind {
			continue
		}
		if !found && detail.WorksTruncated {
			mobileMessage("仅显示最近的工作记录")
		}
		found = true
		a.workRow(parent, sid, detail.Requests, work)
	}
	if !found {
		message := "暂无"
		switch kind {
		case "agent":
			message = "暂无子 Agent"
		case "background":
			message = "暂无后台任务"
		}
		mobileMessage(message)
	}
}

func (a *mobileApp) workRow(parent *mygo.Window, sid string, requests []domain.PendingRequest, work domain.WorkActivity) {
	c := ui.Current()
	p := palette()
	title, _, _ := strings.Cut(work.Title, "\n")
	preview, status := work.Latest, workStateName(work.State)
	active := a.model.Connected && work.Active()
	if !a.model.Connected && work.Active() {
		status = workStateName("unknown")
	}
	if work.Kind == "background" {
		preview = ""
	}
	var requestIcon *ui.SVG
	if a.model.Connected && work.State != "unknown" && work.State != "stopped" && work.State != "failed" {
		for _, request := range requests {
			if request.WorkID != work.ID || !request.State.AwaitingResolution() {
				continue
			}
			preview = request.Text
			if len(request.Questions) > 0 {
				preview = request.Questions[0].Text
			}
			requestIcon, status = conversationsSymbol, "等待回答"
			if request.Kind == "approval" || request.Kind == "permissions" {
				requestIcon, status = permissionSymbol, "等待授权"
			}
			break
		}
	}
	preview, _, _ = strings.Cut(strings.TrimSpace(preview), "\n")
	if requestIcon == nil {
		var telemetry []string
		if phase := strings.TrimSpace(work.Phase); phase != "" {
			telemetry = append(telemetry, phase)
		}
		if tool := strings.TrimSpace(work.LastToolName); tool != "" {
			telemetry = append(telemetry, tool)
		}
		if work.ToolUses != nil && *work.ToolUses > 0 {
			telemetry = append(telemetry, fmt.Sprintf("%d 次工具", *work.ToolUses))
		}
		if work.TotalTokens != nil && *work.TotalTokens > 0 {
			telemetry = append(telemetry, mobileFormatCompactTokens(*work.TotalTokens)+" tokens")
		}
		if len(telemetry) > 0 {
			meta := strings.Join(telemetry, " · ")
			if preview != "" {
				preview = meta + " · " + preview
			} else {
				preview = meta
			}
		}
	}
	staticDuration := ""
	if !active {
		if work.DurationMS != nil {
			staticDuration = mobileElapsed(*work.DurationMS)
		} else if work.StartedAt != nil && !work.StartedAt.IsZero() && work.CompletedAt != nil {
			staticDuration = mobileElapsed(work.CompletedAt.Sub(*work.StartedAt).Milliseconds())
		}
	}
	row := mobileButton(work.Title, func() { a.openWork(parent, sid, work) }).Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(8, 0, 8, 0), s.Align(s.Center)).Value(status)
	if preview != "" {
		row.Description(preview)
	}
	row.Children(func() {
		font := mobileStatusFont(captionTextSize)
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Baseline)).PassThrough(true).Children(func() {
			switch {
			case requestIcon != nil:
				transcriptSymbol(requestIcon, title, font, 14, p.warning)
			case work.State == "failed":
				transcriptSymbol(closeSymbol, title, font, 14, p.diffRemoved)
			case work.State == "stopped":
				transcriptSymbol(stopSymbol, title, font, 14, p.secondary)
			case work.State == "completed":
				transcriptSymbol(checkSymbol, title, font, 14, p.secondary)
			case active:
				transcriptStatusDot(title, font, p.active, true)
			default:
				transcriptStatusDot(title, font, p.secondary, false)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).PassThrough(true).Children(func() {
				metadata := ui.Row().Key("metadata").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Baseline)).PassThrough(true)
				titleInk, durationInk := p.ink, p.secondary
				if active && work.State != "waiting" && requestIcon == nil {
					if mobileTextSweep(metadata) {
						titleInk, durationInk = mobileSweepMask, mobileSweepMask
					}
				}
				metadata.Children(func() {
					oneLine(title, captionTextSize, titleInk).Style(s.Grow(1), s.FixedLineHeight(mobileStatusLineHeight(font))).PassThrough(true)
					if origin, live := mobileWorkLiveOrigin(metadata, work, active); live {
						clockFont := ui.Font{Family: "Menlo", Size: (captionTextSize - 1) * ui.Untrack(c.Preferences).TextScale, Features: "tnum"}
						mobileLiveClock(clockFont, durationInk, true, func(now time.Time) (string, time.Duration) {
							d := max(time.Duration(0), now.Sub(origin))
							return strings.ReplaceAll(mobileElapsed(d.Milliseconds()), " ", ""), mobileNextSecondTick(d)
						}).PassThrough(true)
					} else if staticDuration != "" {
						oneLine(strings.ReplaceAll(staticDuration, " ", ""), captionTextSize-1, durationInk).
							Style(s.Font("Menlo"), s.FontFeatures("tnum"), s.NoShrink(true)).PassThrough(true)
					}
				})
				stateInk := p.secondary
				if work.State == "failed" {
					stateInk = p.diffRemoved
				} else if requestIcon != nil {
					stateInk = p.warning
				}
				if status != "" || preview != "" {
					ui.Row().Key("work-status").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(5), s.Align(s.Baseline)).PassThrough(true).Children(func() {
						if status != "" {
							oneLine(status, captionTextSize-1, stateInk).Style(s.NoShrink(true)).PassThrough(true)
						}
						if status != "" && preview != "" {
							oneLine("·", captionTextSize-1, p.secondary).Style(s.NoShrink(true)).PassThrough(true)
						}
						if preview != "" {
							oneLine(preview, captionTextSize-1, p.secondary).Style(s.MinWidth(0), s.Shrink(1)).PassThrough(true)
						}
					})
				}
			})
			transcriptSymbol(rightSymbol, title, font, 12, p.secondary)
		})
	})
}

type mobileWorkDurationAnchor struct {
	id         string
	durationMS int64
	observedAt time.Time
}

var mobileWorkDurationAnchors = map[string]mobileWorkDurationAnchor{}

func mobileWorkLiveOrigin(_ ui.Element, work domain.WorkActivity, active bool) (time.Time, bool) {
	c := ui.Current()
	if !active {
		return time.Time{}, false
	}
	if work.StartedAt != nil && !work.StartedAt.IsZero() {
		return *work.StartedAt, true
	}
	if work.DurationMS != nil {
		anchor := mobileWorkDurationAnchors[work.ID]
		if anchor.observedAt.IsZero() || anchor.id != work.ID || anchor.durationMS != *work.DurationMS {
			anchor = mobileWorkDurationAnchor{id: work.ID, durationMS: *work.DurationMS, observedAt: c.Now()}
			mobileWorkDurationAnchors[work.ID] = anchor
		}
		return anchor.observedAt.Add(-time.Duration(max(anchor.durationMS, int64(0))) * time.Millisecond), true
	}
	return time.Time{}, false
}

func workStateName(state string) string {
	if name := (map[string]string{"running": "运行中", "starting": "启动中", "waiting": "等待中", "completed": "已完成", "failed": "失败", "stopped": "已停止", "unknown": "待核对"})[state]; name != "" {
		return name
	}
	return state
}

func (a *mobileApp) openWork(parent *mygo.Window, sid string, work domain.WorkActivity) {
	req := mobileRequest{}
	read := mobileRequest{}
	list := newMobileTranscriptList()
	var terminal codeViewport
	terminal.scroll = ui.NewScrollState()
	var terminalText string
	terminalFollowing := true
	var terminalLastScroll float32
	terminalPlaced := false
	var tail replyTail
	timeline := mobileToolTimeline{bodies: make(map[string]*bool)}
	list.ScrollToEnd()
	key := a.model.WorkKey(sid, work.ID)
	source := a.sessionByID(sid)
	model := a.model
	ctx, cancel := context.WithCancel(context.Background())
	inputState := newMobileChildInput(model, key)
	var w *mygo.Window
	var attempted, paged bool
	load := func(before int64) {
		epoch, generation := model.ConnectionEpoch, model.Snapshot.Generation
		history := work.Kind == "agent" && model.WorkerMinor >= 41
		method := "session.work"
		var input any = protocol.WorkQuery{SessionID: sid, ID: work.ID}
		if history {
			method = "session.work.history"
			input = domain.WorkHistoryQuery{ID: work.ID, HistoryQuery: domain.HistoryQuery{
				SessionID: sid, ThreadID: source.ThreadID, Generation: generation,
				Before: before, Rounds: model.Preferences.HistoryPageRounds,
			}}
			if cache := model.WorkDetails[key]; !paged && cache.History == nil {
				// Preserve live observations made while the initial page is in flight.
				cache.History, cache.ThreadID = &domain.HistoryWindow{}, source.ThreadID
				model.WorkDetails[key] = cache
			}
		}
		attempted = true
		a.runPageJob(ctx, w, &read, method, input, nil, decodePage(func(detail domain.WorkDetail) error {
			if a.model != model || model.ConnectionEpoch != epoch || model.Snapshot.Generation != generation ||
				detail.SessionID != sid || detail.Work.ID != work.ID || a.sessionByID(sid).ThreadID != source.ThreadID ||
				history && (detail.ThreadID != source.ThreadID || detail.History == nil) {
				return fmt.Errorf("执行任务历史已改变，请重试")
			}
			if before > 0 {
				model.MergeWorkHistoryPage(detail)
			} else {
				model.MergeWorkDetail(detail)
				inputState.ready = true
			}
			paged = history
			return nil
		}))
	}
	draw := func() {
		sig := a.signals()
		inputState.ensureSignals()
		stopWork := func() {
			a.pageJob(w, &req, "session.work.stop", protocol.WorkQuery{SessionID: sid, ID: work.ID}, nil)
		}
		currentWork := func() domain.WorkActivity {
			d := a.model.WorkDetails[key]
			if d.Work.ID != "" {
				return d.Work
			}
			return work
		}
		renderWorkHeader := func(c *ui.Context, d domain.WorkDetail, current domain.WorkActivity, items []domain.Item, conversation, liveWork bool, workCaption string, sweepStart time.Time) {
			p := mobilePalette
			session := a.sessionByID(sid)
			var siblings []domain.WorkActivity
			for _, candidate := range a.model.Details[sid].Works {
				if candidate.Kind == current.Kind {
					siblings = append(siblings, candidate)
				}
			}
			if len(siblings) > 1 {
				pos := slices.IndexFunc(siblings, func(item domain.WorkActivity) bool { return item.ID == current.ID })
				if pos >= 0 {
					ui.Row().Key("work-nav").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(0, 0, 4)).Children(func() {
						oneLine(fmt.Sprintf("第 %d / %d 项", pos+1, len(siblings)), captionTextSize, p.secondary).Style(s.Grow(1))
						action("上一项", func() {
							a.openWork(parent, sid, siblings[pos-1])
						}).Style(s.Padding(0, 4, 0, 4)).Disabled(pos == 0)
						action("下一项", func() {
							a.openWork(parent, sid, siblings[pos+1])
						}).Style(s.Padding(0, 4, 0, 4)).Disabled(pos+1 >= len(siblings))
					})
				}
			}
			if current.Kind == "background" {
				if current.State != "" {
					live := a.model.Connected && (current.State == "running" || current.State == "starting")
					mobileProgressRow(workStateName(current.State), current.StartedAt, live, func(sweep *mobileToolSweep) {
						switch {
						case live && current.StartedAt != nil && !current.StartedAt.IsZero():
							mobileClock(*current.StartedAt, nil, mobileStatusFont(captionTextSize), sweep)
						case live && current.DurationMS != nil:
							origin, _ := mobileWorkLiveOrigin(c.Root(), current, true)
							mobileClock(origin, nil, mobileStatusFont(captionTextSize), sweep)
						case current.DurationMS != nil:
							sweep.caption(mobileElapsed(*current.DurationMS), ui.ContentTransition{})
						case current.StartedAt != nil && !current.StartedAt.IsZero() && current.CompletedAt != nil && !current.CompletedAt.IsZero():
							mobileClock(*current.StartedAt, current.CompletedAt, mobileStatusFont(captionTextSize), sweep)
						}
					})
				}
			} else {
				var meta []string
				if current.Model != "" {
					meta = append(meta, current.Model)
				}
				if current.Effort != "" {
					meta = append(meta, current.Effort)
				}
				if current.ToolUses != nil && *current.ToolUses > 0 {
					meta = append(meta, fmt.Sprintf("%d 次工具", *current.ToolUses))
				}
				if current.TotalTokens != nil && *current.TotalTokens > 0 {
					meta = append(meta, mobileFormatCompactTokens(*current.TotalTokens)+" tokens")
				}
				hasLiveDuration := liveWork && (current.StartedAt != nil && !current.StartedAt.IsZero() || current.DurationMS != nil)
				if !hasLiveDuration && current.DurationMS != nil {
					meta = append(meta, strings.ReplaceAll(mobileElapsed(*current.DurationMS), " ", ""))
				}
				if len(meta) > 0 || hasLiveDuration || current.SourceItemID != "" {
					metaRow := ui.Row().Key("work-meta").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(0, 0, 4))
					metaRow.Children(func() {
						if len(meta) > 0 || hasLiveDuration {
							ui.Row().Key("work-meta-values").Style(s.Align(s.Baseline), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
								if len(meta) > 0 {
									prefix := strings.Join(meta, " · ")
									if hasLiveDuration {
										prefix += " · "
									}
									oneLine(prefix, captionTextSize, p.secondary).Style(s.FontFeatures("tnum"))
								}
								if hasLiveDuration {
									origin, _ := mobileWorkLiveOrigin(metaRow, current, true)
									mobileLiveClock(mobileStatusFont(captionTextSize), p.secondary, false, func(now time.Time) (string, time.Duration) {
										d := max(time.Duration(0), now.Sub(origin))
										return strings.ReplaceAll(mobileElapsed(d.Milliseconds()), " ", ""), mobileNextSecondTick(d)
									})
								}
							})
						} else {
							ui.Spacer()
						}
						if current.SourceItemID != "" {
							available := a.model.Connected && a.controller != nil ||
								mobileclient.WorkSourceAnchor(a.model.Details[source.ID], current) != ""
							action("定位来源", func() {
								a.openWorkSource(w, source, current)
							}).Style(s.Padding(0, 2, 0, 2)).Disabled(!available)
						}
					})
				}
				prompt := current.Brief
				if prompt == "" && len(items) == 0 {
					prompt = current.Title
				}
				if prompt != "" && (len(items) == 0 || items[0].Kind != "user" || items[0].Text != prompt) {
					briefItem := domain.Item{ID: "brief:" + current.ID, Kind: "user", Text: prompt, Status: "sent", Final: true, SentAt: current.StartedAt}
					runs := mobileclient.SentMessageRuns(briefItem)
					ui.Column().Key("brief-prompt").Style(s.Width(s.Fill), s.Padding(transcriptItemGap/2, 0, transcriptTurnGap-transcriptItemGap/2)).Children(func() {
						a.transcriptUserBubble(w, session, briefItem, runs, nil, nil, false)
						userMessageFooter(prompt, current.StartedAt, false, nil, false, false, 1)
					})
				}
				if !conversation && current.State != "" {
					if liveWork {
						mobileReplyProgress(workCaption, current.StartedAt, nil, true, sweepStart)
					} else {
						mobileProgressRow(workStateName(current.State), current.StartedAt, false, func(sweep *mobileToolSweep) {
							if current.DurationMS != nil {
								sweep.caption(mobileElapsed(*current.DurationMS), ui.ContentTransition{})
							}
						})
					}
				}
			}
			if d.Truncated || current.Kind == "background" && slices.ContainsFunc(d.Items, func(entry domain.WorkItem) bool {
				return entry.Item.Truncated
			}) {
				mobileMessage("仅显示最近的输出")
			}
		}

		ui.DynamicOn(func() string {
			a.transcriptRev(sid).Get()
			sig.devicesRev.Get()
			sig.detailRev.Get()
			if cur := a.sessionByID(sid); !a.preview && (cur.ID == "" || cur.ThreadID != source.ThreadID) {
				return "invalidated"
			}
			if !a.preview && !attempted && a.model.Connected {
				load(0)
			}
			if currentWork().Kind == "background" {
				return "background"
			}
			return "agent"
		}, func(mode string) {
			p := mobilePalette
			if mode == "invalidated" {
				mobilePageBody(func() { mobileMessage("会话历史已改变，请返回重新打开此页面") })
				return
			}
			if mode == "background" {
				ui.Dynamic(func() {
					a.transcriptRev(sid).Get()
					sig.devicesRev.Get()
					sig.detailRev.Get()
					req.signal().Get()
					read.signal().Get()
					c := ui.Current()
					d := a.model.WorkDetails[key]
					current := currentWork()
					items := mobileclient.WorkConversationItems(d, a.model.Details[sid].Requests)
					sweepStart := c.Now()
					if current.StartedAt != nil && !current.StartedAt.IsZero() {
						sweepStart = *current.StartedAt
					}
					header := func() {
						renderWorkHeader(c, d, current, items, false, false, "", sweepStart)
					}
					output := mobileclient.BackgroundWorkOutput(items, current.Latest)
					text := output
					if current.Brief != "" {
						text = "$ " + current.Brief
						if output != "" {
							text += "\n" + output
						}
					}
					scrollY, scrollMaxY := ui.Untrack(terminal.scroll.Y), ui.Untrack(terminal.scroll.MaxY)
					if !ui.Untrack(terminal.scroll.Scrolling) && scrollY != terminalLastScroll {
						terminalFollowing = scrollY >= scrollMaxY-1
					}
					follow := text != terminalText && terminalFollowing
					terminalText = text
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
						mobilePageContent(pageInset).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
							header()
							view := codeViewportSurface("终端输出", text, 0, nil, nil, &terminal, darkColors.inset, darkColors.ink, a.codeFont(), captionTextSize)
							view.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
								curX, curY, curMaxY := ui.Untrack(terminal.scroll.X), ui.Untrack(terminal.scroll.Y), ui.Untrack(terminal.scroll.MaxY)
								terminalLastScroll = curY
								if follow && bounds.H > 0 && curMaxY > curY {
									if !terminalPlaced {
										terminalPlaced = true
										terminal.scroll.ScrollTo(curX, curMaxY)
									} else {
										terminal.scroll.ScrollTo(curX, curMaxY, mobileOutputFollowMotion())
									}
								} else if bounds.H > 0 {
									terminalPlaced = true
								}
							})
							var latest func()
							if scrollY < scrollMaxY-1 {
								latest = func() {
									terminalFollowing = true
									terminal.scroll.ScrollTo(ui.Untrack(terminal.scroll.X), ui.Untrack(terminal.scroll.MaxY), workScrollMotion())
								}
							}
							a.workDetailActions(w, source, current, latest, output)
							read.status()
							if read.err != "" {
								action("重新读取", func() { load(0) }).Disabled(!a.model.Connected)
							}
							if current.Active() && current.CanStop {
								action("停止任务", stopWork).Disabled(req.busy || !a.model.Connected)
							}
							req.status()
						})
					})
				})
				return
			}

			ui.Box().Key("work-stage").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.canvas)).Children(func() {
				dock := ui.ScrollView().Key("work-dock").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.MaxHeight(s.Percent(92)), s.ZIndex(1)).PassThrough(true)
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Dynamic(func() {
						a.transcriptRev(sid).Get()
						sig.requestsRev.Get()
						sig.devicesRev.Get()
						sig.detailRev.Get()
						req.signal().Get()
						read.signal().Get()
						inputState.revSig.Get()
						c := ui.Current()
						d := a.model.WorkDetails[key]
						current := currentWork()
						session := a.sessionByID(sid)
						items := mobileclient.WorkConversationItems(d, a.model.Details[sid].Requests)
						conversation := current.Kind == "agent" && len(items) != 0
						pendingChildReq := false
						for _, r := range a.model.Snapshot.PendingRequests {
							if r.SessionID == sid && r.WorkID == current.ID && pendingRequest(r) {
								pendingChildReq = true
								break
							}
						}
						liveWork := a.model.Connected && current.Active() && !pendingChildReq
						workCaption := current.Phase
						if workCaption == "" {
							workCaption = workStateName(current.State)
						}
						sweepStart := c.Now()
						if current.StartedAt != nil && !current.StartedAt.IsZero() {
							sweepStart = *current.StartedAt
						}
						header := func() {
							renderWorkHeader(c, d, current, items, conversation, liveWork, workCaption, sweepStart)
						}
						var order int64
						for _, item := range items {
							order = max(order, item.Order)
						}
						reduceMotion := sig.appearanceSig.Get().ReduceMotion
						animate := conversation && a.model.Connected && inputState.ready && list.FollowingEnd() && !reduceMotion
						tail.observe(c.Now(), replyHistoryScope{session: work.ID, thread: source.ThreadID, connection: a.model.ConnectionEpoch},
							order, items, mobileReplyMotion{stream: animate, arrivals: animate, recovering: !a.model.Connected}, nil, nil)
						var replies map[string]string
						var lastReplyID string
						if conversation {
							replies, lastReplyID = childReplyFooters(items)
						}
						entry := func(item domain.Item) {
							if item.SystemNotice != nil && item.Presentation != "compaction" {
								a.mobileSystemNoticeItem(item)
								return
							}
							if item.AutoApprovalReview != nil {
								a.mobileAutoApprovalReviewCard(item)
								return
							}
							if item.PlanProposal != nil {
								a.mobileProposedPlanCard(w, session, item, false, list)
								return
							}
							if item.McpApp != nil && item.Kind != "tool" {
								a.mobileMcpAppSurfaceCard(item)
								return
							}
							switch item.Kind {
							case "tool", "activity", "reasoning":
								a.toolItem(w, session, item, nil, nil, false, list)
							case "request":
								a.requestSource(w, sid, item, a.model.Snapshot.PendingRequests, true, tail.receiptProgress(item.ID), func() {
									if reduceMotion {
										list.ScrollToEnd()
									} else {
										list.ScrollToEnd(ui.Smooth)
									}
								})
							case "request_result":
								a.requestResult(w, session, item, tail.receiptProgress(item.ID), list)
							case "user", "command":
								runs := mobileclient.SentMessageRuns(item)
								message := sentMessageText(runs)
								if item.Kind == "command" && item.Presentation == "compact" {
									message = "压缩上下文"
									compactCommandChip(message)
								} else {
									if item.Kind == "command" && item.Name != "" {
										message = item.Name
									}
									content := ui.Column().Key("child-input-arrival").Style(s.Width(s.Fill))
									if item.ID == inputState.presented && !reduceMotion {
										content.Style(mobileLiftFadeStyle(160*time.Millisecond, 8))
									}
									content.Children(func() { a.transcriptUserBubble(w, session, item, runs, nil, nil, false) })
								}
								userMessageFooter(message, item.SentAt, item.Kind == "user" && item.Status == "failed", nil, false, false, 1)
							case "assistant":
								if len(item.Questions) != 0 {
									if preamble := mobileAssistantQuestionPreamble(item); preamble != "" {
										a.transcriptMarkdown(w, session, preamble, float32(a.model.Preferences.ReplySize), nil, list)
									}
									a.asyncQuestionMessage(w, session, item, nil, false, list)
								} else if item.Text != "" {
									var layout mobileEmbedLayout
									a.drawTranscriptMarkdown(w, session, float32(a.model.Preferences.ReplySize), nil, func(options *markdown.Options) {
										tail.draw(item, options, list, &layout)
									}, &layout)
								}
								a.contentParts(w, session, item.Parts, list)
								for _, att := range item.Attachments {
									att := att
									if imageAttachment(att) {
										a.transcriptImageAttachment(w, session, att, false, list)
									} else {
										action(att.Name, func() {
											a.openAttachment(w, session, att)
										})
									}
								}
								if item.Truncated {
									label("内容过长，已截断显示", captionTextSize, p.secondary).Style(s.Padding(4, 0, 0))
								}
								if text := replies[item.ID]; text != "" && !tail.holdReceipt(item.TurnID, item.ID) && (item.ID != lastReplyID || !current.Active()) {
									a.childReplyFooter(current, text, item.ID == lastReplyID)
								}
							default:
								if item.Text != "" {
									a.transcriptMarkdown(w, session, item.Text, float32(a.model.Preferences.ReplySize), nil, list)
								}
								a.contentParts(w, session, item.Parts, list)
							}
						}
						if conversation {
							a.workHistoryList(w, session, list, dock, d.History, items, &timeline, current,
								liveWork, workCaption, current.StartedAt, sweepStart,
								&read, a.model.Connected, load, header, entry,
								func(id string) bool { return tail.reasoningFresh[id] })
						} else {
							ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
								mobilePageContent(88).Children(func() {
									header()
									if !read.busy && current.Latest != "" {
										a.transcriptMarkdown(w, session, current.Latest, float32(a.model.Preferences.ReplySize), nil, list)
									}
								})
							})
						}
					})
				})
				dock.Children(func() {
					mobileContent(conversationComposerWidth).Style(s.Padding(4, conversationComposerInset, composerBottomGap), s.Gap(panelContentGap)).
						Children(func() {
							ui.Dynamic(func() {
								read.signal().Get()
								sig.devicesRev.Get()
								read.status()
								if read.err != "" {
									action("重新读取", func() { load(0) }).Disabled(!a.model.Connected)
								}
							})
							a.requestPanels(w, sid, work.ID, false)
							inputState.view(a, w, source, currentWork, func() bool {
								req.signal().Get()
								return req.busy
							}, stopWork)
							ui.Dynamic(func() {
								a.transcriptRev(sid).Get()
								sig.devicesRev.Get()
								req.signal().Get()
								inputState.revSig.Get()
								current := currentWork()
								if !inputState.handlesStop(current) && current.Active() && current.CanStop {
									action("停止任务", stopWork).Disabled(req.busy || !a.model.Connected)
								}
								req.status()
							})
						})
				})
				ui.Show(func() bool {
					a.transcriptRev(sid).Get()
					d := a.model.WorkDetails[key]
					current := currentWork()
					items := mobileclient.WorkConversationItems(d, a.model.Details[sid].Requests)
					conversation := current.Kind == "agent" && len(items) != 0
					return conversation && conversationui.ShowLatest(list.ScrollState(), list.FollowingEnd(), false)
				}, func() {
					ui.Dynamic(func() {
						a.transcriptRev(sid).Get()
						sig.requestsRev.Get()
						sig.devicesRev.Get()
						current := currentWork()
						pendingChildReq := false
						for _, r := range a.model.Snapshot.PendingRequests {
							if r.SessionID == sid && r.WorkID == current.ID && pendingRequest(r) {
								pendingChildReq = true
								break
							}
						}
						liveWork := a.model.Connected && current.Active() && !pendingChildReq
						latestCaption := "最新输出"
						if liveWork {
							latestCaption = current.Phase
							if latestCaption == "" {
								latestCaption = workStateName(current.State)
							}
						}
						mobileWorkLatestButton(dock, list, latestCaption, current.StartedAt, liveWork, func() {
							list.ScrollToEnd(workScrollMotion())
						})
					})
				})
			})
		})
	}
	title := work.Title
	subtitle := strings.Trim(a.deviceName()+" · "+source.Title, " ·")
	if work.Kind == "background" {
		subtitle = a.conversationScope(source)
		if title == "" {
			title = "后台任务"
		}
	} else if title == "" {
		title = "子 Agent"
	}
	w = a.page(title, draw)
	w.OnClosed(cancel)
	if !a.preview {
		a.model.BeginWorkRead(sid, work.ID)
		w.OnClosed(func() { model.ReleaseWorkHistory(key) })
	}
	a.pushNativePage(parent, w, nativePageOptions{Title: title, Subtitle: subtitle})
}

func (a *mobileApp) childReplyFooter(work domain.WorkActivity, copyText string, finalReply bool) {
	c := ui.Current()
	p := mobilePalette
	var row ui.Element
	if ui.Untrack(c.Preferences).TextScale >= 1.35 {
		row = ui.Column().Key("child-reply-footer").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(4), s.Margin(transcriptItemGap, 0, 0))
	} else {
		row = ui.Row().Key("child-reply-footer").Style(s.Width(s.Fill), s.Wrap(true), s.GapX(8), s.Align(s.Center), s.Margin(transcriptItemGap, 0, 0))
	}
	row.Children(func() {
		if finalReply && !work.Active() && (work.State == "completed" || work.State == "stopped" || work.State == "failed") {
			ink := p.secondary
			if work.State == "failed" {
				ink = p.danger
			}
			ui.Row().Key("metadata").Style(s.Grow(1), s.Gap(6), s.Wrap(true), s.Align(s.Baseline)).Children(func() {
				label(workStateName(work.State), captionTextSize, ink).PassThrough(true)
				if work.DurationMS != nil {
					elapsed := strings.ReplaceAll(mobileElapsed(*work.DurationMS), " ", "")
					oneLine("·", captionTextSize, p.secondary).AccessHidden(true).PassThrough(true)
					oneLine(elapsed, captionTextSize, p.secondary).Style(s.NoShrink(true), s.FontFeatures("tnum")).
						Label("用时 " + elapsed).PassThrough(true)
				}
			})
		} else {
			ui.Spacer()
		}
		footerActions(false, false, copyFooterAction("复制回复", copyText))
	})
}
