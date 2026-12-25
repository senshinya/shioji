//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func (a *mobileApp) openSessionActions(parent *mygo.Window, sid string) {
	opened := a.sessionByID(sid)
	plugins := a.loadPlugins()
	nameSig := ui.NewSignal(opened.Title)
	savedName, titleRevision := opened.Title, opened.TitleRevision
	req := mobileRequest{}
	pinError := ""
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }
	var w *mygo.Window
	canEditTitle := func(s domain.Session) bool {
		workspace := a.workspace(s.WorkspaceID)
		return s.ID != "" && !s.Archived && !workspace.Archived && workspace.DeviceID == a.model.Snapshot.DeviceID &&
			!req.busy && a.model.Connected && (a.preview || a.model.ConnectionEpoch != "")
	}
	saveTitle := func(useSource bool) {
		s := a.sessionByID(sid)
		if !a.pageCurrent(w) || !canEditTitle(s) {
			return
		}
		curName := nameSig.Peek()
		method := "session.rename"
		input := protocol.SessionChangeInput{SessionID: sid, TitleRevision: titleRevision, Title: strings.TrimSpace(curName)}
		if useSource {
			if !s.TitleOverride || s.SourceTitle == "" {
				return
			}
			method = "session.reset-title"
			input.TitleRevision, input.Title = s.TitleRevision, ""
		} else if input.Title == "" {
			req.err = "请输入会话名称"
			req.bump()
			return
		}
		submittedName := curName
		a.pageJob(w, &req, method, input, decodePage(func(updated domain.Session) error {
			if updated.ID != sid || updated.WorkspaceID != s.WorkspaceID || updated.TitleRevision <= input.TitleRevision {
				return fmt.Errorf("名称回执不属于当前会话")
			}
			if live := a.sessionByID(sid); live.TitleRevision > updated.TitleRevision {
				updated = live
			}
			savedName, titleRevision = updated.Title, updated.TitleRevision
			if nameSig.Peek() == submittedName {
				nameSig.Set(savedName)
			}
			bumpLocal()
			return nil
		}))
	}
	w = a.page("会话操作", func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Watch(func() uint64 {
				sig.sessionsRev.Get()
				sig.detailRev.Get()
				return sig.headerRev.Get()
			}, func(_, _ uint64) {
				s := a.sessionByID(sid)
				if s.ID != "" && !req.busy && nameSig.Peek() == savedName && s.TitleRevision >= titleRevision {
					savedName, titleRevision = s.Title, s.TitleRevision
					nameSig.Set(s.Title)
					bumpLocal()
				}
			})
			ui.Show(func() bool {
				sig.sessionsRev.Get()
				sig.detailRev.Get()
				return a.sessionByID(sid).ID == ""
			}, func() {
				mobileMessage("会话已不可用")
			}, func() {
				ui.Dynamic(func() {
					sig.sessionsRev.Get()
					sig.headerRev.Get()
					s := a.sessionByID(sid)
					mobilePageContext(a.workspace(s.WorkspaceID).Name, a.deviceName())
				})
				mobileSection("整理")
				formField("会话名称", "", nameSig)
				mobileDisclosureBody(func() bool {
					localRev.Get()
					return strings.TrimSpace(nameSig.Get()) != savedName
				}, func() {
					action("保存名称", func() { saveTitle(false) }).Style(style.AlignSelf(style.End), style.Padding(0, 0, 0, 0)).
						Disabled(func() bool {
							req.signal().Get()
							sig.sessionsRev.Get()
							sig.detailRev.Get()
							return !canEditTitle(a.sessionByID(sid)) || strings.TrimSpace(nameSig.Get()) == ""
						})
				})
				ui.Dynamic(func() {
					localRev.Get()
					req.signal().Get()
					sig.sessionsRev.Get()
					sig.detailRev.Get()
					sig.headerRev.Get()
					sig.devicesRev.Get()
					s := a.sessionByID(sid)
					if s.ID == "" {
						return
					}
					if s.TitleOverride && s.SourceTitle != "" {
						const restoreTitle = "使用来源名称"
						row := ui.ButtonBase().Key("source-name").Role(ui.RoleButton).Label(restoreTitle).Value(s.SourceTitle).
							Style(style.MinHeight(max(contentRowHeight, mobileTapSize()))).
							Disabled(!canEditTitle(s)).OnClick(func() {
							mygo.Haptics.Selection()
							saveTitle(true)
						})
						applyRowPress(row)
						mobileRowContent(row, restoreTitle, s.SourceTitle, nil, false, nil)
					}
					if a.preview || a.model.WorkerMinor >= protocol.TitleRegenerateMinor {
						const regenTitle = "重新生成标题"
						regenDetail := ""
						if s.TitleGenerating {
							regenDetail = "正在生成…"
						}
						row := ui.ButtonBase().Key("regenerate-title").Role(ui.RoleButton).Label(regenTitle).
							Style(style.MinHeight(max(contentRowHeight, mobileTapSize()))).
							Disabled(!canEditTitle(s) || s.TitleGenerating).OnClick(func() {
							mygo.Haptics.Selection()
							cur := a.sessionByID(sid)
							if !a.pageCurrent(w) || !canEditTitle(cur) || cur.TitleGenerating {
								return
							}
							a.pageJob(w, &req, "session.regenerate-title", protocol.SessionChangeInput{SessionID: sid, TitleRevision: cur.TitleRevision}, decodePage(func(updated domain.Session) error {
								if updated.ID == sid && updated.TitleRevision > titleRevision {
									titleRevision = updated.TitleRevision
								}
								return nil
							}))
						})
						applyRowPress(row)
						mobileRowContent(row, regenTitle, regenDetail, nil, false, nil)
					}
					req.status()
					ref := app.SessionLocation{SessionID: s.ID, WorkspaceID: s.WorkspaceID, DeviceID: a.model.Snapshot.DeviceID}
					if !s.Archived && !a.workspace(s.WorkspaceID).Archived {
						pinnedSig := ui.NewSignal(slices.Contains(a.sessionPins, ref))
						mobileToggle("置顶会话", pinnedSig, func() {
							pinError = ""
							if err := a.setSessionPin(ref, pinnedSig.Peek()); err != nil {
								pinError = err.Error()
							}
							bumpLocal()
						})
						if pinError != "" {
							label(pinError, captionTextSize, mobilePalette.warning)
						}
					}
					workspace := a.workspace(s.WorkspaceID)
					if !workspace.Archived && !s.Archived {
						mobileRow("迁移到其他工作区", "", "", swapSymbol, func() {
							a.openSessionMigration(w, s.ID)
						}).Disabled(req.busy || !a.canMigrateSession(s))
					}
					if !workspace.Archived {
						archiveTitle := "归档会话"
						if s.Archived {
							archiveTitle = "恢复会话"
						}
						mobileRow(archiveTitle, "", "", filesSymbol, func() {
							a.confirmSessionArchive(w, &req, s)
						}).Disabled(req.busy || !a.canChangeSessionArchive(s))
					}
					if s.Archived || workspace.Archived {
						catalog := a.sessionCatalog(workspace.DeviceID)
						device := catalog.ArchiveDevice()
						row := mobileclient.ArchivedConversation{SessionCatalogEntry: mobileclient.SessionCatalogEntry{Session: s, Workspace: workspace}, Device: device}
						action("彻底删除会话", func() {
							a.confirmArchiveDeletion(w, []mobileArchiveTarget{archiveSessionTarget(row)}, false, "")
						}).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0)).Disabled(req.busy || !a.canUseArchiveDevice(device, 40))
					}
					a.mobilePluginCommands(w, plugins, sid)
					mobileGroupHeading("历史与执行")
					mobileRow("打开旁聊（/btw）", "", "", sideChatSymbol, func() {
						w.Pop()
						a.openSideChat(sid, "")
					})
					mobileRow("搜索对话内容", "", "", searchSymbol, func() { a.openConversationFindFromActions(w, parent, sid) })
					mobileDetailRow("分叉会话", "", "分叉会话", branchSymbol, func() { a.confirmFork(w, s, "", nil) }, nil).Disabled(!a.forkAvailable(s) || !a.model.Details[s.ID].CanForkSession(a.model.SessionReadiness(s).Capabilities))
					if s.ForkedFrom != "" {
						origin := a.forkOrigin(s)
						subtitle := origin.Title
						if origin.ID == "" {
							subtitle = "来源会话已不可用"
						}
						const originTitle = "查看来源会话"
						mobileDetailRow(originTitle, subtitle, originTitle, branchSymbol, func() {
							if !a.pageCurrent(w) {
								return
							}
							current := a.forkOrigin(a.sessionByID(sid))
							if current.ID == "" {
								return
							}
							a.openSession(current.ID)
							if a.wide && a.detail != nil {
								root := a.detail
								if parent == a.home {
									root = a.home
								}
								a.callUIKit("showPage", map[string]uintptr{"window": root.NativeHandle()}, nil)
							}
						}, nil).Key("fork-origin").Disabled(origin.ID == "").Value(subtitle)
					}
					a.historyStatus(w, s)
					mobileRow("切换分支", s.GitBranch, "", branchSymbol, func() { a.openBranch(w, s) })
					mobileRow("会话 Hooks", "", "", permissionSymbol, func() { a.openHooks(w, s.WorkspaceID, s.ID, false) })
					a.sessionReloadRow(s)
				})
			})
		})
	})
	a.pushNative(parent, w)
	a.querySessionReload(sid)
}

func (a *mobileApp) forkOrigin(fork domain.Session) domain.Session {
	source := a.sessionByID(fork.ForkedFrom)
	ws := a.workspace(fork.WorkspaceID)
	device := a.model.Snapshot.DeviceID
	if source.ID == "" || source.ID == fork.ID || source.WorkspaceID != fork.WorkspaceID ||
		device == "" || ws.DeviceID != device || source.Context.DeviceID != "" && source.Context.DeviceID != device {
		return domain.Session{}
	}
	return source
}

func (a *mobileApp) canChangeSessionArchive(source domain.Session) bool {
	if source.ID == "" {
		return false
	}
	workspace := a.workspace(source.WorkspaceID)
	m := a.model
	return workspace.ID != "" && !workspace.Archived && workspace.DeviceID == m.Snapshot.DeviceID && m.Connected &&
		(a.preview || m.ConnectionEpoch != "" && a.endpoint.DeviceID == workspace.DeviceID)
}

func sessionArchiveAlertContent(source domain.Session, workspaceName string) (title, detail, confirmTitle string) {
	header := "“" + source.Title + "”"
	if workspaceName != "" {
		header += " · " + workspaceName
	}
	if source.Archived {
		return "恢复会话？", header + "\n\n恢复后会话将回到活跃列表，可继续对话。", "恢复会话"
	}
	return "归档会话？", header + "\n\n归档会话会结束其运行环境。历史、草稿和文件仍可保留。", "归档会话"
}

func (a *mobileApp) canArchiveImmediately(source domain.Session) bool {
	if source.Status.BlocksCheckout() || source.ExecutionGuard != "" {
		return false
	}
	if slices.ContainsFunc(a.model.Snapshot.PendingRequests, func(req domain.PendingRequest) bool {
		return req.SessionID == source.ID && pendingRequest(req)
	}) {
		return false
	}
	return !slices.ContainsFunc(a.model.Details[source.ID].Queue.Items, func(item domain.QueueItem) bool {
		return item.State.Reserved()
	})
}

func (a *mobileApp) confirmSessionArchive(w *mygo.Window, req *mobileRequest, source domain.Session) {
	if req.busy || a.archiveConfirmation != nil || !a.pageCurrent(w) || !a.canChangeSessionArchive(source) {
		return
	}
	if !source.Archived && a.canArchiveImmediately(source) {
		a.changeSessionArchive(w, req, source, true)
		return
	}
	m := a.model
	epoch, generation := m.ConnectionEpoch, m.Snapshot.Generation
	title, detail, confirmTitle := sessionArchiveAlertContent(source, a.workspace(source.WorkspaceID).Name)
	args := map[string]any{
		"window":       w.NativeHandle(),
		"title":        title,
		"detail":       detail,
		"confirmTitle": confirmTitle,
		"destructive":  false,
	}
	a.archiveConfirmation = w
	ctx, cancel := context.WithCancel(context.Background())
	unregister := w.OnClosed(cancel)
	go func() {
		defer cancel()
		var confirmed bool
		err := uikit.Call(ctx, "confirmAction", args, &confirmed)
		mygo.RunOnMain(func() {
			unregister()
			if a.archiveConfirmation == w {
				a.archiveConfirmation = nil
			}
			if !a.pageCurrent(w) || a.model != m || m.ConnectionEpoch != epoch || m.Snapshot.Generation != generation {
				return
			}
			if err != nil {
				req.err = err.Error()
				req.bump()
				return
			}
			if confirmed {
				a.changeSessionArchive(w, req, source, !source.Archived)
			}
		})
	}()
}

func (a *mobileApp) changeSessionArchive(w *mygo.Window, req *mobileRequest, source domain.Session, archived bool) {
	if req.busy || !a.pageCurrent(w) || !a.canChangeSessionArchive(source) {
		return
	}
	current := a.sessionByID(source.ID)
	if current.ID == "" || current.WorkspaceID != source.WorkspaceID || current.Revision != source.Revision || current.Archived == archived {
		req.err = "会话已改变，请重新载入后再试"
		req.bump()
		return
	}
	if a.preview {
		current.Archived = archived
		current.ArchivedAt = nil
		current.Revision++
		if archived {
			now := time.Now().UTC()
			current.ArchivedAt = &now
		}
		req.err = ""
		a.applySessionArchiveResult(current)
		return
	}
	input := protocol.SessionChangeInput{SessionID: current.ID, Revision: current.Revision, Archived: archived}
	a.pageJob(w, req, "session.archive", input, decodePage(func(result domain.Session) error {
		if result.ID != current.ID || result.WorkspaceID != current.WorkspaceID || result.Revision <= current.Revision || result.Archived != archived {
			return errors.New("归档状态回执不属于当前会话")
		}
		a.applySessionArchiveResult(result)
		return nil
	}))
}

func (a *mobileApp) applySessionArchiveResult(result domain.Session) {
	sessions := slices.Clone(a.model.Snapshot.Sessions)
	wasArchived := false
	if i := slices.IndexFunc(sessions, func(s domain.Session) bool { return s.ID == result.ID }); i >= 0 &&
		sessions[i].Revision <= result.Revision {
		wasArchived = sessions[i].Archived
		sessions[i] = result
		a.model.Snapshot.Sessions = sessions
	}
	if result.Archived && !wasArchived {
		a.showArchiveUndoToast(result)
	}
	a.refresh()
}

func (a *mobileApp) openBranch(parent *mygo.Window, s domain.Session) {
	var w *mygo.Window
	var status domain.GitStatus
	var statusEpoch, requestedEpoch, selected string
	var choseBranch bool
	req := mobileRequest{}
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }
	q := protocol.GitQuery{SessionID: s.ID, WorkspaceID: s.WorkspaceID}
	read := func() {
		epoch := a.model.ConnectionEpoch
		if a.model.Connected && epoch != "" {
			requestedEpoch = epoch
		}
		a.pageJob(w, &req, "git.status", q, decodePage(func(in domain.GitStatus) error {
			if a.model.ConnectionEpoch == epoch {
				status, statusEpoch = in, epoch
				bumpLocal()
			}
			return nil
		}))
	}
	w = a.page("分支", func() {
		sig := a.signals()
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				localRev.Get()
				req.signal().Get()
				sig.detailRev.Get()
				sig.devicesRev.Get()
				m := a.model
				phase := a.connectionPhase()
				if !a.preview && !req.busy && m.Connected && m.ConnectionEpoch != "" &&
					(phase == app.ConnectionIdle || phase == app.ConnectionSwitching) &&
					requestedEpoch != m.ConnectionEpoch {
					read()
				}
				current := a.sessionByID(s.ID)
				workspace := a.workspace(s.WorkspaceID)
				observed := status
				fresh := status.Applicable && statusEpoch == m.ConnectionEpoch
				branch := current.GitBranch
				switch {
				case choseBranch:
					branch = selected
				case current.ContextChanged && fresh:
					branch = status.Branch
				}
				confirming := current.ContextChanged && (!choseBranch || branch == status.Branch)
				supported := m.WorkerMinor >= protocol.GitConfirmationMinor
				mobilePageContext(s.Title, workspace.Name, a.deviceName())
				mobileSection("当前分支")
				actual := current.GitBranch
				head := ""
				if status.Applicable {
					actual = status.Branch
					if actual == "" {
						actual = "分离 HEAD"
					}
					head = status.Head[:min(7, len(status.Head))]
				}
				mobileRow(actual, "", head, branchSymbol, nil)
				if current.ContextChanged && current.GitBranch != "" {
					mobileMessage("此会话原先使用 " + current.GitBranch + "。")
				}
				if fresh && len(status.Branches) != 0 {
					target := branch
					if confirming {
						target = "选择其他分支"
					}
					formRow("切换到", func() {
						iconAction(target, "切换到", nil, 0, pickerSymbol, pickerIconSize, bodyTextSize, 400, func() {
							epoch := statusEpoch
							choices := observed.Branches
							detached := observed.Branch == "" && current.ContextChanged
							if detached {
								choices = append([]string{""}, choices...)
							}
							a.openBranchPicker(w, choices, branch, func(name string) bool {
								if a.model != m || !m.Connected || m.ConnectionEpoch != epoch || statusEpoch != epoch ||
									status.Repository != observed.Repository ||
									!(name == "" && detached && status.Branch == "" || slices.Contains(status.Branches, name)) {
									return false
								}
								selected, choseBranch = name, true
								bumpLocal()
								return true
							})
						}).Style(style.Padding(0, 0, 0, 0), style.MaxWidth(style.Percent(62))).Value(branch).Disabled(req.busy || !m.Connected)
					})
				}
				switch {
				case confirming && !supported:
					mobileMessage("更新执行服务后可确认当前分支。")
				case confirming && status.Dirty:
					mobileMessage("确认后可沿用当前分支，未提交改动会保留。")
				case !confirming && status.Dirty:
					mobileMessage("工作目录有未提交改动。处理改动后再切换。")
				case !confirming && fresh:
					mobileMessage("切换会更新此会话所在设备的共享工作目录。")
				}
				req.status()
				if !req.busy && (req.err != "" || !fresh) {
					action("刷新分支", read).Disabled(!m.Connected)
				}
			})
		}, func() {
			ui.Dynamic(func() {
				localRev.Get()
				req.signal().Get()
				sig.detailRev.Get()
				sig.devicesRev.Get()
				m := a.model
				current := a.sessionByID(s.ID)
				workspace := a.workspace(s.WorkspaceID)
				observed := status
				fresh := status.Applicable && statusEpoch == m.ConnectionEpoch
				branch := current.GitBranch
				switch {
				case choseBranch:
					branch = selected
				case current.ContextChanged && fresh:
					branch = status.Branch
				}
				confirming := current.ContextChanged && (!choseBranch || branch == status.Branch)
				supported := m.WorkerMinor >= protocol.GitConfirmationMinor
				activeConfirmation := confirming && m.WorkerMinor >= protocol.ActiveGitConfirmationMinor
				disabled := !fresh || !m.Connected || req.busy || current.ID == "" || current.Archived || workspace.Archived ||
					current.Status == domain.ExecutionUnknown || current.ExecutionGuard != ""
				if !activeConfirmation {
					disabled = disabled || current.Status.BlocksCheckout() || current.Goal.Active() || m.HasPendingInputForSession(s.ID)
					for _, request := range m.Snapshot.PendingRequests {
						if request.SessionID == s.ID && request.State.AwaitingResolution() {
							disabled = true
							break
						}
					}
				}
				if confirming {
					primaryAction("确认当前分支", func() {
						a.pageJob(w, &req, "git.confirm", protocol.ConfirmCheckoutInput{
							CheckoutInput: protocol.CheckoutInput{GitQuery: q, Branch: observed.Branch}, Head: observed.Head,
						}, func(_ json.RawMessage) error { w.Pop(); return nil })
					}).Disabled(disabled || !supported || req.err != "")
				} else {
					primaryAction("检查并切换", func() {
						a.pageJob(w, &req, "git.checkout", protocol.CheckoutInput{GitQuery: q, Branch: branch},
							func(_ json.RawMessage) error { w.Pop(); return nil })
					}).Disabled(disabled || status.Dirty || branch == "" || branch == status.Branch)
				}
			})
		})
	})
	if a.preview {
		status, statusEpoch = a.model.GitStatuses["workspace:"+s.WorkspaceID], a.model.ConnectionEpoch
	} else {
		read()
	}
	a.pushNative(parent, w)
}

func (a *mobileApp) branchContextNotice(parent *mygo.Window, s domain.Session, editor *mobileDraftEditor, right, connected bool) {
	mobileInlinePanel().Style(style.Padding(0, panelInset, 0, panelInset), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Wrap(true)).Children(func() {
			label("执行分支已改变", captionTextSize, mobilePalette.warning).Style(style.Grow(1)).Role(ui.RoleStatus)
			button := action("查看分支", func() {
				if editor.current(a, parent) {
					a.openBranch(parent, s)
				}
			}).Key("view-branch").Style(style.Padding(0, 6, 0, 6)).Disabled(!connected)
			if right {
				button.Label("查看右侧分支")
			}
		})
	})
}

func (a *mobileApp) historyRequest(key app.WorkKey) *mobileHistoryRequest {
	if req := a.historyRequests[key]; req != nil {
		return req
	}
	if a.historyRequests == nil {
		a.historyRequests = make(map[app.WorkKey]*mobileHistoryRequest)
	}
	req := &mobileHistoryRequest{}
	a.historyRequests[key] = req
	return req
}

func (a *mobileApp) forkAvailable(s domain.Session) bool {
	req := a.historyRequests[a.model.WorkKey(s.ID, "")]
	return (req == nil || !req.busy && req.visual == nil) && a.model.HistoryActions[s.ID].OperationID == "" &&
		a.model.HistoryEdits[s.ID].ItemID == "" && a.historyActionAvailable(s) &&
		a.model.SessionReadiness(s).Capabilities.Fork
}

type mobileHistoryStatusSnapshot struct {
	busy, showComplete, canContinue bool
	err                             string
	pending                         domain.HistoryChange
}

func (a *mobileApp) historyStatus(parent *mygo.Window, s domain.Session) {
	c := ui.Current()
	a.capturePost()
	sig := a.signals()
	key := a.model.WorkKey(s.ID, "")
	state := a.historyRequest(key)

	ui.Dynamic(func() {
		sig.detailRev.Get()
		sig.composerRev.Get()
		pending := a.model.HistoryActions[s.ID]
		a.historyDraftRecovery(parent, s, pending.OperationID == "")
	})

	evalPresent := func() bool {
		sig.detailRev.Get()
		sig.composerRev.Get()
		m := a.model
		pending := m.HistoryActions[s.ID]
		req := a.historyRequests[key]
		showComplete := req != nil && c.Now().Before(req.completedUntil)
		if showComplete {
			cancel := c.After(req.completedUntil.Sub(c.Now()), func() {
				a.bump(sig.detailRev, sig.composerRev)
			})
			ui.OnCleanup(cancel)
		}
		// While a local restart/fork visual handoff is active, keep the dock quiet:
		// the transcript owns the in-place running state, avoiding transient
		// "正在处理…" or recovery button flashes before journal confirmation.
		inProgressVisual := req != nil && req.visual != nil && req.err == "" && !showComplete
		// When no operation is pending and the inline editor is mounted, the editor
		// displays local validation/failure errors in place rather than repeating
		// them in a second dock card.
		inlineEditorOwnsErr := pending.OperationID == "" && !showComplete && (req == nil || !req.busy) &&
			m.HistoryEdits[s.ID].ItemID != "" && a.detachedHistoryEdit(s.ID).ItemID == ""
		present := !inProgressVisual && !inlineEditorOwnsErr &&
			(pending.OperationID != "" || req != nil && (req.busy || req.err != "" || showComplete))
		if present {
			snap := mobileHistoryStatusSnapshot{
				showComplete: showComplete,
				pending:      pending,
			}
			if req != nil {
				snap.busy = req.busy
				snap.err = req.err
				snap.canContinue = req.canContinue(pending.OperationID, m.ConnectionEpoch)
			}
			state.lastStatus = snap
		}
		return present
	}

	frame := ui.Column().Key("history-status:"+s.ID).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	conversationui.AnimatedContentHeight(frame, evalPresent, false, mobileReplyFade, func() {
		ui.Dynamic(func() {
			sig.detailRev.Get()
			sig.composerRev.Get()
			m := a.model
			snap := state.lastStatus
			if snap.pending.OperationID == "" && !snap.busy && snap.err == "" && !snap.showComplete {
				return
			}
			query, resume := "查询分叉回执", "继续完成分叉"
			run := func(intent historyIntent) { a.submitFork(parent, s, "", intent) }
			if snap.pending.Restart {
				query, resume = "核对重开回执", "继续完成重开"
				run = func(intent historyIntent) { a.submitHistoryEdit(parent, s, nil, intent) }
			}
			p := mobilePalette
			panel := mobileContent(contentMaxWidth).Key("history-status-content").Style(style.Padding(2, pageInset, 4))
			panel.Children(func() {
				mobileInlinePanel().Key("history-panel").Style(style.Padding(4, panelInset)).Children(func() {
					if snap.busy {
						oneLine("正在处理…", captionTextSize, p.secondary).Role(ui.RoleStatus)
						return
					}
					if snap.err != "" {
						label(snap.err, captionTextSize, p.warning)
					}
					if snap.showComplete {
						label("操作已完成", captionTextSize, p.secondary).Role(ui.RoleStatus)
					}
					if snap.pending.OperationID != "" {
						ui.Row().Key("history-panel-actions").Style(style.Wrap(true), style.Gap(4)).Children(func() {
							action(query, func() { run(historyLookup) }).KeepFocus().Disabled(!m.Connected)
							if snap.canContinue {
								action(resume, func() { run(historyContinue) }).KeepFocus().Disabled(!m.Connected)
							}
							action("取消本次操作", func() { a.cancelHistory(parent, s) }).KeepFocus().Disabled(!m.Connected)
						})
					}
				})
			})
		})
	})
}

func (a *mobileApp) detachedHistoryEdit(sid string) app.HistoryEdit {
	edit := a.model.HistoryEdits[sid]
	if edit.ItemID == "" || edit.OperationID != "" {
		return app.HistoryEdit{}
	}
	for _, item := range a.model.Details[sid].Items {
		if item.Kind == "user" && item.ID == edit.ItemID {
			return app.HistoryEdit{}
		}
	}
	return edit
}

func (a *mobileApp) historyDraftRecovery(parent *mygo.Window, s domain.Session, allowed bool) {
	c := ui.Current()
	m := a.model
	var edit app.HistoryEdit
	if allowed {
		edit = a.detachedHistoryEdit(s.ID)
	}
	present := edit.ItemID != ""
	frame := ui.Column().Key("history-draft:"+s.ID).Style(style.Width(style.Fill), style.Overflow(style.Clip), style.NoShrink(true))
	state := a.historyRequest(m.WorkKey(s.ID, ""))
	if present {
		state.retainedEdit = edit
	}
	conversationui.AnimatedContentHeight(frame, func() bool { return present }, false, mobileReplyFade, func() {
		saved := state.retainedEdit
		if saved.ItemID == "" {
			return
		}
		current := func() bool {
			return a.model == m && a.visibleLinkSource(parent, s) && m.HistoryActions[s.ID].OperationID == "" &&
				a.detachedHistoryEdit(s.ID).ItemID == saved.ItemID
		}
		key := m.SessionHistoryDraftKey(s.ID)
		mobileContent(contentMaxWidth).Style(style.Padding(2, pageInset, 4)).Children(func() {
			mobileInlinePanel().Style(style.Padding(4, panelInset)).Children(func() {
				ui.Row().Style(style.Wrap(true), style.Gap(panelContentGap), style.Align(style.Center)).Children(func() {
					label("修改稿已保留", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus).Style(style.Grow(1))
					action("定位原消息", func() {
						if !current() {
							return
						}
						detail := m.Details[s.ID]
						detail.Session = s
						a.requestTranscriptHistory(s.ID, detail, domain.HistoryQuery{AroundID: saved.ItemID}, parent, func(err error) {
							if err == nil {
								a.historyJump = transcriptJump{session: s.ID, thread: s.ThreadID, item: saved.ItemID, center: true}
								a.refresh()
							}
						})
					}).Key("locate-origin").Style(style.Padding(0, 4, 0, 4)).KeepFocus().Disabled(!m.Connected)
					action("复制修改稿", func() {
						if !current() {
							return
						}
						item := domain.Item{Text: m.Drafts[key], ReferencePositions: m.DraftReferencePositions(key)}
						for _, file := range m.Attachments[key] {
							item.Attachments = append(item.Attachments, file.Attachment)
						}
						for _, skill := range m.DraftSkills[key] {
							item.Skills = append(item.Skills, skill.Reference)
						}
						mygo.Clipboard.WriteText(sentMessageText(mobileclient.SentMessageRuns(item)))
						c.AddToast(ui.Toast{ID: key, Title: "修改稿已复制"})
					}).Key("copy-draft").Style(style.Padding(0, 4, 0, 4)).KeepFocus().Disabled(!m.HasDraftContent(key))
					action("放弃编辑", func() {
						if current() {
							m.CancelSessionHistoryEdit(s.ID)
							a.save()
							a.refresh()
						}
					}).Key("discard-edit").Style(style.Padding(0, 4, 0, 4)).Label("放弃历史编辑").KeepFocus()
				})
			})
		})
	})
}

func (a *mobileApp) confirmFork(parent *mygo.Window, source domain.Session, turn string, anchorY *float32) {
	if a.forkConfirmation != nil || !a.visibleLinkSource(parent, source) || !a.forkAvailable(source) {
		return
	}
	m := a.model
	epoch, generation := m.ConnectionEpoch, m.Snapshot.Generation
	detail := "将从当前会话创建一个独立会话。"
	if turn != "" {
		detail = "将从这条回复创建一个独立会话，保留截至这条回复的对话。"
	}
	args := map[string]any{"window": parent.NativeHandle(), "title": "分叉会话？",
		"detail": detail, "confirmTitle": "分叉会话"}
	a.forkConfirmation = parent
	ctx, cancel := context.WithCancel(context.Background())
	unregister := parent.OnClosed(cancel)
	go func() {
		defer cancel()
		var confirmed bool
		err := uikit.Call(ctx, "confirmAction", args, &confirmed)
		mygo.RunOnMain(func() {
			unregister()
			a.forkConfirmation = nil
			if a.model != m || m.ConnectionEpoch != epoch || m.Snapshot.Generation != generation ||
				!a.visibleLinkSource(parent, source) {
				return
			}
			if err != nil {
				a.linkError(err)
				return
			}
			if confirmed {
				current := a.sessionByID(source.ID)
				if current.Revision != source.Revision || !a.forkAvailable(current) {
					a.linkError(errors.New("会话已改变，请重新确认分叉"))
					return
				}
				a.openFork(parent, current, turn, anchorY)
			}
		})
	}()
}

func (a *mobileApp) openFork(parent *mygo.Window, s domain.Session, turn string, anchorY *float32) {
	req := a.historyRequest(a.model.WorkKey(s.ID, ""))
	req.hasAnchor = anchorY != nil
	if anchorY != nil {
		req.anchorY = *anchorY
	}
	detail := a.model.Details[s.ID]
	in := domain.HistoryChange{SessionID: s.ID, Revision: s.Revision, TurnID: turn}
	if detail.Session.ID == "" || (parent != a.chat && parent != a.detail) {
		a.submitFork(parent, s, turn, historySubmit)
		return
	}
	a.animateHistoryExit(parent, s, req, in, func() { a.submitFork(parent, s, turn, historySubmit) })
}

func (a *mobileApp) submitFork(parent *mygo.Window, s domain.Session, turn string, intent historyIntent) {
	m := a.model
	if !m.Connected || !a.visibleLinkSource(parent, s) || !a.preview && a.controller == nil {
		return
	}
	s = a.sessionByID(s.ID)
	key := m.WorkKey(s.ID, "")
	req := a.historyRequest(key)
	in := m.HistoryActions[s.ID]
	if req.busy || in.Restart {
		return
	}

	method := "session.fork"
	var input any
	var prepare func() error
	switch intent {
	case historyLookup:
		if in.OperationID == "" {
			return
		}
		method = "session.history-operation"
		input = protocol.HistoryOperationQuery{ID: in.OperationID, SessionID: s.ID}
	case historyContinue:
		if a.stateWriter == nil || !req.canContinue(in.OperationID, m.ConnectionEpoch) {
			return
		}
		req.prepared = ""
		input, prepare = in, a.stateWriter.FlushLatest
	case historySubmit:
		if !a.forkAvailable(s) && (req.visual == nil || !req.visual.sent) {
			return
		}
		req.completedUntil = time.Time{}
		in = domain.HistoryChange{OperationID: domain.NewID(), SessionID: s.ID, Revision: s.Revision, TurnID: turn}
		if a.preview {
			a.previewFork(parent, s, in)
			delete(a.historyRequests, key)
			return
		}
		if a.stateWriter == nil {
			req.err = "当前无法保存分叉回执"
			a.refresh()
			return
		}
		input, prepare = in, a.stateWriter.FlushLatest
		m.HistoryActions[s.ID] = in
		a.save()
	}
	clear := func() { a.clearHistoryAction(in, req, false) }
	clearOnMissing := clear
	if intent == historyContinue {
		clearOnMissing = nil
	}
	sourceDetail := m.Details[s.ID]
	sourceDetail.Items = slices.Clone(sourceDetail.Items)
	sourceDetail.Turns = slices.Clone(sourceDetail.Turns)
	sourceDetail.Requests = slices.Clone(sourceDetail.Requests)
	epoch := m.ConnectionEpoch
	a.historyPageJob(parent, &req.mobileRequest, method, input, prepare, clearOnMissing, decodePage(func(op domain.HistoryOperation) error {
		if !historyReceiptMatches(op, in, s, m.Snapshot.DeviceID) {
			return fmt.Errorf("分叉回执与源会话不一致")
		}
		switch op.State {
		case domain.HistoryFailed:
			clear()
		case domain.HistoryForked:
			req.visual = nil
			req.prepared, req.epoch = op.ID, epoch
		case domain.HistoryComplete:
			clear()
			a.finishFork(parent, s, op, sourceDetail)
		}
		a.refresh()
		if op.Error != "" {
			return fmt.Errorf("%s", op.Error)
		}
		if op.State == domain.HistoryFailed {
			return fmt.Errorf("分叉未能完成")
		}
		return nil
	}))
	a.refresh()
}

func (a *mobileApp) finishFork(parent *mygo.Window, source domain.Session, op domain.HistoryOperation, history domain.SessionDetail) {
	if a.sessionByID(op.Session.ID).ID == "" {
		a.model.Snapshot.Sessions = append(a.model.Snapshot.Sessions, op.Session)
	}
	if !a.visibleLinkSource(parent, source) {
		return
	}
	a.seedForkHistory(op, history)
	if req := a.historyRequests[a.model.WorkKey(source.ID, "")]; req != nil && req.visual != nil && req.visual.placed {
		a.forkMotionTarget = mobileForkPosition{session: op.Session.ID, thread: op.Session.ThreadID,
			turn: req.visual.input.TurnID, y: req.visual.y}
		req.visual = nil
	}
	delete(a.historyRequests, a.model.WorkKey(source.ID, ""))
	if parent == a.detail {
		if !a.isParallelPane() && source.ID != a.model.SessionID && source.ID == a.parallel {
			a.openParallel(op.Session.ID)
		} else {
			a.selectSession(op.Session.ID)
		}
		return
	}
	if a.wide && a.chat == nil && a.detail != nil {
		a.selectSession(op.Session.ID)
		a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
		return
	}
	a.openSessionFrom(parent, op.Session.ID)
}

func mobileForkRoundMarker(item domain.Item) bool {
	return item.Kind == "user" ||
		item.Kind == "activity" && (item.Presentation == domain.WorkContinuationPresentation || item.Presentation == domain.GoalContinuationPresentation)
}

func (a *mobileApp) seedForkHistory(op domain.HistoryOperation, source domain.SessionDetail) {
	if a.model.Details[op.Session.ID].HasLoadedHistory() ||
		source.Session.ID != op.Source.ID || source.Session.ThreadID != op.Source.ThreadID ||
		source.Session.Revision != op.Source.Revision || !source.HasLoadedHistory() || source.HasMore ||
		source.History != nil && source.History.Invalidated {
		return
	}
	target := a.sessionByID(op.Session.ID)
	if target.ThreadID != op.Session.ThreadID || target.Revision != op.Session.Revision {
		return
	}
	detail := domain.SessionDetail{Session: target, Queue: domain.QueueState{SessionID: target.ID}}
	if source.CompactedThrough <= op.KeepOrder {
		detail.CompactedThrough = source.CompactedThrough
	}
	kept := make(map[string]bool)
	for _, turn := range source.Turns {
		if turn.Order <= op.KeepOrder {
			kept[turn.ID] = true
			detail.Turns = append(detail.Turns, turn)
		}
	}
	if op.TurnID != "" && !kept[op.TurnID] {
		return
	}
	hasTargetMarker := op.TurnID == ""
	for _, item := range source.Items {
		if kept[item.TurnID] {
			detail.Items = append(detail.Items, item)
			if item.TurnID == op.TurnID && mobileForkRoundMarker(item) {
				hasTargetMarker = true
			}
		}
	}
	if len(detail.Items) == 0 {
		return
	}
	if source.History != nil && source.History.Older {
		if !mobileForkRoundMarker(detail.Items[0]) || !hasTargetMarker {
			return
		}
	}
	detail.HistoryLoaded = true
	if source.History != nil {
		first, last := detail.Items[0].Order, detail.Items[len(detail.Items)-1].Order
		h := &domain.HistoryWindow{First: first, Last: last, Older: source.History.Older, Newer: false}
		for _, g := range source.History.Groups {
			if g.First >= first && g.Last <= last {
				h.Groups = append(h.Groups, g)
			}
		}
		detail.History = h
	}
	for _, request := range source.Requests {
		if kept[request.TurnID] && !request.State.AwaitingResolution() {
			request.SessionID = target.ID
			detail.Requests = append(detail.Requests, request)
		}
	}
	a.model.Details[target.ID] = detail
}

func (a *mobileApp) openHistoryMatch(parent *mygo.Window, hit domain.SearchResult) {
	source := a.sessionByID(hit.SessionID)
	if source.ID == "" || source.WorkspaceID != hit.WorkspaceID {
		return
	}
	a.openConversationFrom(parent, source.ID, transcriptJump{
		session: source.ID, thread: source.ThreadID, item: hit.ItemID, center: true,
	})
}

type mobileOperationReceiptState struct {
	req          mobileRequest
	originalOpen *ui.Signal[bool]
}

func (a *mobileApp) operationReceiptState(id string) *mobileOperationReceiptState {
	if a.operationReceipts == nil {
		a.operationReceipts = make(map[string]*mobileOperationReceiptState)
	}
	st := a.operationReceipts[id]
	if st == nil {
		st = &mobileOperationReceiptState{originalOpen: ui.NewSignal(false)}
		a.operationReceipts[id] = st
	}
	return st
}

func (a *mobileApp) operationReceipt(parent *mygo.Window, submission domain.Submission) {
	m, id := a.model, submission.OperationID
	if !mobileclient.CanCheckSubmission(m, id, submission.WorkspaceID, submission.SessionID) {
		return
	}
	st := a.operationReceiptState(id)
	req := &st.req
	showOriginal := func() bool { return st.originalOpen.Get() && submission.Text != "" }
	p := mobilePalette
	mobileInlinePanel().Key("operation-receipt:"+id).Style(style.Padding(panelInset), style.Gap(2*panelContentGap)).Children(func() {
		ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
			ui.Icon(clockSymbol).Style(style.Width(15), style.Height(15), style.TextColor(p.secondary))
			title := "消息是否送达仍待确认"
			if submission.QuestionReply != nil {
				title = "答案待核对"
			}
			oneLine(title, 13, p.ink).Style(style.FontWeight(620), style.Grow(1))
		})
		ui.Show(func() bool { return submission.Text != "" && !showOriginal() }, func() {
			label(submission.Text, 13, p.secondary).Style(style.MaxLines(2), style.Ellipsis("…"))
		})
		ui.Row().Key("receipt-actions").Style(style.Wrap(true), style.Gap(panelContentGap), style.Align(style.Center)).Children(func() {
			primaryAction("查询接纳结果", func() {
				if a.model != m || !mobileclient.CanCheckSubmission(m, id, submission.WorkspaceID, submission.SessionID) {
					return
				}
				a.pageJob(parent, req, "operation", m.SubmissionReceiptQuery(id), decodePage(func(op domain.Operation) error {
					missing := op.Deleted && op.State == domain.OperationRejected && op.SessionID == ""
					if op.ID != id || !missing && submission.SessionID != "" && op.SessionID != submission.SessionID {
						return fmt.Errorf("接纳回执不属于当前提交")
					}
					m.ApplyOperation(op)
					a.save()
					return nil
				}))
			}).Key("receipt-query").Style(style.Grow(1)).Disabled(func() bool {
				req.signal().Get()
				return parent == nil || req.busy || !m.Connected
			})
			if submission.Text != "" {
				ui.Dynamic(func() {
					open := showOriginal()
					title := "查看原文"
					if open {
						title = "收起原文"
					}
					action(title, func() { st.originalOpen.Set(!st.originalOpen.Peek()) }).Key("receipt-original").
						KeepFocus().Expanded(open)
				})
			}
		})
		if submission.Text != "" {
			mobileDisclosureBody(showOriginal, func() {
				ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(112)).Label("待核对消息原文").Children(func() {
					label(submission.Text, 13, p.secondary).Style(style.Width(style.Fill)).Selectable()
				})
			})
		}
		req.status()
	})
}

func (a *mobileApp) openParallelPicker(parent *mygo.Window, sid string) {
	var w *mygo.Window
	message := ""
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }
	w = a.page("并排查看会话", func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				localRev.Get()
				sig.sessionsRev.Get()
				sig.devicesRev.Get()
				if message != "" {
					label(message, captionTextSize, mobilePalette.warning)
				}
				for _, catalog := range a.browseCatalogs() {
					for _, entry := range mobileclient.BrowseSessionCatalog(catalog.Snapshot, mobileclient.WorkspaceLocation{}, false) {
						id, other := catalog.Snapshot.DeviceID, entry.Session
						if id == a.model.Snapshot.DeviceID && other.ID == sid {
							continue
						}
						ref := app.SessionLocation{DeviceID: id, WorkspaceID: entry.Workspace.ID, SessionID: other.ID}
						scope := entry.Workspace.Name + " · " + mobileDeviceName(catalog.Name, catalog.Address)
						mobileRow(other.Title, scope, "", layersSymbol, func() {
							if err := a.openParallelSession(ref); err != nil {
								message = err.Error()
								bumpLocal()
								return
							}
							a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
						}).Key(id + ":" + other.ID)
					}
				}
			})
		})
	})
	a.refreshSessionCatalogs()
	a.pushNative(parent, w)
}

func (a *mobileApp) openParallel(id string) {
	source := a.sessionByID(id)
	if !a.wide || id == a.model.SessionID || source.ID == "" || a.detail == nil {
		return
	}
	a.setParallel(id)
	a.refresh()
}

func (a *mobileApp) setParallel(id string) {
	if a.parallel != id {
		a.positionConversationEntry(id)
		a.suspendParallelFind()
		if a.reviewBelongsToParallel(a.review) {
			a.replaceReview(nil)
		}
	}
	a.parallel = id
	if a.controller != nil {
		var visible []string
		if id != "" {
			visible = append(visible, id)
		}
		a.controller.Do(app.Job{Method: "$visible", Input: visible})
	}
	a.syncPadSidebarForDetail()
}

func (a *mobileApp) parallelContent() {
	pane, id := a, a.parallel
	if a.parallelDevice != nil {
		pane = a.parallelDevice
		id = pane.model.SessionID
	}
	pane.drawParallelPane(id, func() {
		if err := a.closeParallelDevice(); err == nil {
			a.setParallel("")
		}
		a.refresh()
	})
}

func (a *mobileApp) drawParallelPane(id string, closePane func()) {
	s := a.sessionByID(id)
	p := mobilePalette
	var draft *mobileDraftEditor
	if s.ID != "" && !s.Archived && !a.workspace(s.WorkspaceID).Archived {
		target := a.parallelDraftTarget()
		if a.isParallelPane() {
			target = a.draftTarget()
		}
		draft = a.bindDraftEditor(target)
	}
	title := s.Title
	if s.ID == "" {
		title = "会话已不可用"
	}
	pane := ui.Column().Key(a.model.WorkKey(id, "parallel")).Style(
		style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(style.Percent(100)),
		style.BorderColor(p.line), style.BorderWidth(style.Pad(0, 0, 0, 1).Logical()),
	).Ref(&a.splitRoot().parallelFindEl)
	pane.Children(func() {
		ui.Row().Style(style.Height(padBarHeight()), style.NoShrink(true), style.Padding(0, 12, 0, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				oneLine(title, 16, p.ink).Style(style.FontWeight(650))
				scope := a.conversationWorkspaceScope(s)
				if a.isParallelPane() {
					scope = a.conversationScope(s)
				}
				oneLine(scope, 12, p.secondary)
			})
			if s.ID != "" {
				mobileHeaderButton(inParallelFind, searchSymbol, func() { a.openConversationFind(a.detail, s, true) })
				mobileHeaderButton("右栏文件改动", filesSymbol, func() {
					reviewDraft := draft
					if a.model.ActiveQueueEdit(s.ID).ID != "" {
						reviewDraft = nil
					}
					a.openReview(a.detail, s, a.detail, reviewDraft)
				})
				mobileHeaderButton("右栏会话活动", moreSymbol, func() { a.openActivity(a.detail, s.ID) })
			}
			iconButton("关闭并排会话", closeSymbol, 17, closePane).Style(style.Width(mobileHeaderSize()), style.Height(mobileHeaderSize()))
		})
		if s.ID == "" {
			if a.isParallelPane() {
				ui.Box().Key("parallel-empty-stage").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
					a.conversationTopOverlay(a.detail, s, domain.SessionDetail{}, nil, true, true, false)
				})
			}
			return
		}
		detail := a.model.Details[s.ID]
		pane.OnShortcut(ui.Cmd, ui.KeyF, func() {
			if cur := a.sessionByID(id); cur.ID != "" {
				a.openConversationFind(a.detail, cur, true)
			}
		}).OnShortcut(ui.Cmd, ui.KeyG, func() {
			if f := *a.findSlot(true); f != nil {
				f.step(a, 1)
			}
		}).OnShortcut(ui.Cmd|ui.Shift, ui.KeyG, func() {
			if f := *a.findSlot(true); f != nil {
				f.step(a, -1)
			}
		})
		find := a.resolveConversationFind(a.detail, s, detail, true, func(ui.Modifiers, ui.Key) bool { return false })
		ui.Box().Key("parallel-conversation-stage").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
			a.conversationBody(a.detail, s, detail, find, draft, true, firstSubmissionView{})
			a.conversationTopOverlay(a.detail, s, detail, find, true, a.isParallelPane(), false)
		})
	})
}

type mobileHistoryRequest struct {
	mobileRequest
	prepared, epoch string
	completedUntil  time.Time
	visual          *mobileHistoryVisual
	anchorY         float32
	hasAnchor       bool
	lastStatus      mobileHistoryStatusSnapshot
	retainedEdit    app.HistoryEdit
}

func (r *mobileHistoryRequest) canContinue(id, epoch string) bool {
	return id != "" && r.prepared == id && r.epoch == epoch
}

type historyIntent uint8

const (
	historySubmit historyIntent = iota
	historyLookup
	historyContinue
)

// History edits bind to the original item and have a separate persisted draft.
func (a *mobileApp) historyEditor(parent *mygo.Window, s domain.Session, item domain.Item) bool {
	m := a.model
	edit := m.HistoryEdits[s.ID]
	if edit.ItemID != item.ID || !a.visibleLinkSource(parent, s) {
		return false
	}
	target := a.draftTarget()
	if target.session != s.ID && parent == a.detail {
		target = a.parallelDraftTarget()
	}
	if target.session != s.ID || target.workspace != s.WorkspaceID {
		return false
	}
	key := m.SessionHistoryDraftKey(s.ID)
	target.key, target.history = key, true
	editor := a.bindDraftEditor(target)
	req := a.historyRequests[m.WorkKey(s.ID, "")]
	busy := req != nil && req.busy
	p := mobilePalette
	ui.Column().Key("user-surface").Style(
		style.Width(style.Percent(92)), style.AlignSelf(style.End), style.Padding(12, 14, 6, 14),
		style.Gap(4), style.Background(p.inset), style.Radius(18), mobileHistoryBubbleMotion,
	).Children(func() {
		a.mobileQuoteTray(parent, editor)
		ui.Column().Style(style.Width(style.Fill), style.MinHeight(mobileTapSize())).Children(func() {
			editor.field(a, parent, "编辑已发送消息", "", edit.OperationID != "", 6, func(bool) {
				curReq := a.historyRequests[m.WorkKey(s.ID, "")]
				curBusy := curReq != nil && curReq.busy
				if !curBusy && !editor.pending() && m.Connected && m.HasDraftContent(key) {
					a.submitHistoryEdit(parent, s, editor, historySubmit)
				}
			}).Style(style.MinHeight(composerLineHeight() * 2))
		})
		a.draftReferences(parent, editor)
		editor.referencePanel(a, parent)
		ui.Dynamic(func() {
			sig := a.signals()
			sig.composerRev.Get()
			sig.detailRev.Get()
			sig.devicesRev.Get()
			a.transcriptRev(s.ID).Get()
			curEdit := m.HistoryEdits[s.ID]
			curReq := a.historyRequests[m.WorkKey(s.ID, "")]
			curBusy := curReq != nil && curReq.busy
			if curReq != nil && curReq.err != "" && curEdit.OperationID == "" {
				label(curReq.err, captionTextSize, p.warning).Key("history-edit-err").Style(style.Padding(2, 0, 0))
			}
			if curEdit.OperationID == "" {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.End), style.Gap(4)).Children(func() {
					action("取消", func() {
						delete(a.historyRequests, m.WorkKey(s.ID, ""))
						m.CancelSessionHistoryEdit(s.ID)
						a.save()
					}).KeepFocus().Disabled(curBusy)
					iconButton("确认修改并重开", returnSymbol, 16, func() { a.submitHistoryEdit(parent, s, editor, historySubmit) }).
						KeepFocus().Disabled(curBusy || editor.pending() || !m.Connected || !m.HasDraftContent(key))
				})
			}
		})
	})
	_ = req
	_ = busy
	return true
}

func (a *mobileApp) submitHistoryEdit(parent *mygo.Window, s domain.Session, editor *mobileDraftEditor, intent historyIntent) {
	m := a.model
	edit := m.HistoryEdits[s.ID]
	if !m.Connected || a.controller == nil || !a.visibleLinkSource(parent, s) {
		return
	}
	req := a.historyRequest(m.WorkKey(s.ID, ""))
	if req.busy || req.visual != nil && !req.visual.sent {
		return
	}
	in := m.HistoryActions[s.ID]
	var prepare func() error
	method := "session.restart"
	var input any
	switch intent {
	case historyLookup:
		if in.OperationID == "" || !in.Restart {
			return
		}
		method = "session.history-operation"
		input = protocol.HistoryOperationQuery{ID: in.OperationID, SessionID: s.ID}
	case historyContinue:
		if a.stateWriter == nil || !in.Restart || !req.canContinue(in.OperationID, m.ConnectionEpoch) {
			return
		}
		req.prepared = ""
		input, prepare = in, a.stateWriter.FlushLatest
	case historySubmit:
		s = a.sessionByID(s.ID)
		if edit.ItemID == "" || a.stateWriter == nil || !a.historyActionAvailable(s) || !m.SessionReadiness(s).Capabilities.Restart ||
			in.OperationID != "" || !editor.current(a, parent) || editor.pending() || editor.Doc.Composing() {
			req.err = "当前会话无法修改这条历史消息"
			a.refresh()
			return
		}
		key := editor.target.key
		editor.Publish(m, key)
		if !m.HasDraftContent(key) {
			return
		}
		refs, err := m.SessionHistoryReferences(s)
		if err != nil {
			req.err = err.Error()
			a.refresh()
			return
		}
		req.completedUntil = time.Time{}
		in = domain.HistoryChange{OperationID: domain.NewID(), SessionID: s.ID, Revision: s.Revision, ItemID: edit.ItemID,
			Restart: true, RequestPromptSuggestion: !m.Preferences.DisablePromptSuggestions, Text: m.Drafts[key], Config: m.SessionConfig(s), References: refs}
		input, prepare = in, a.stateWriter.FlushLatest
	}
	dispatch := func() {
		if intent == historySubmit {
			edit.OperationID, edit.SubmittedText, edit.SubmittedReferences = in.OperationID, in.Text, in.References
			m.HistoryEdits[s.ID], m.HistoryActions[s.ID] = edit, in
			a.save()
		}
		clear := func() {
			req.visual = nil
			a.clearHistoryAction(in, req, true)
		}
		clearOnMissing := clear
		if intent == historyContinue {
			clearOnMissing = nil
		}
		a.historyPageJob(parent, &req.mobileRequest, method, input, prepare, clearOnMissing, decodePage(func(op domain.HistoryOperation) error {
			if !historyReceiptMatches(op, in, s, m.Snapshot.DeviceID) {
				return fmt.Errorf("历史修改回执与当前会话不一致")
			}
			if op.State == domain.HistoryFailed {
				clear()
				return fmt.Errorf("%s", op.Error)
			}
			if op.State == domain.HistoryForked {
				req.visual = nil
				req.prepared, req.epoch = op.ID, m.ConnectionEpoch
			}
			if op.State == domain.HistoryComplete {
				if req.visual != nil && req.visual.input.OperationID == op.ID {
					req.visual.confirmed = true
				}
				if m.WorkerMinor < 37 && m.SessionID == s.ID {
					a.controller.Select(s.ID)
				}
			}
			return nil
		}))
	}
	if intent == historySubmit {
		a.animateHistoryExit(parent, s, req, in, dispatch)
	} else {
		dispatch()
	}
}

func historyReceiptMatches(op domain.HistoryOperation, in domain.HistoryChange, source domain.Session, device string) bool {
	if op.ID != in.OperationID || !op.Input.Equal(in) || op.Source.ID != source.ID || op.Source.Context.DeviceID != device ||
		op.Source.WorkspaceID != source.WorkspaceID || op.Session.WorkspaceID != source.WorkspaceID ||
		op.Session.Context.DeviceID != device || op.Session.ID == "" {
		return false
	}
	if in.Restart {
		return op.Session.ID == source.ID
	}
	return op.Session.ID != source.ID && op.Session.ForkedFrom == source.ID
}

func (a *mobileApp) clearHistoryAction(in domain.HistoryChange, req *mobileHistoryRequest, unlock bool) {
	m := a.model
	if m.HistoryActions[in.SessionID].OperationID != in.OperationID {
		return
	}
	delete(m.HistoryActions, in.SessionID)
	if edit := m.HistoryEdits[in.SessionID]; unlock && edit.OperationID == in.OperationID {
		edit.OperationID = ""
		m.HistoryEdits[in.SessionID] = edit
	}
	req.prepared = ""
	a.save()
}

func (a *mobileApp) cancelHistory(parent *mygo.Window, s domain.Session) {
	m := a.model
	in := m.HistoryActions[s.ID]
	if in.OperationID == "" || !m.Connected || a.controller == nil || !a.visibleLinkSource(parent, s) {
		return
	}
	req := a.historyRequest(m.WorkKey(s.ID, ""))
	input := protocol.HistoryOperationQuery{ID: in.OperationID, SessionID: s.ID}
	a.pageJob(parent, &req.mobileRequest, "session.cancel-history", input, decodePage(func(op domain.HistoryOperation) error {
		if !historyReceiptMatches(op, in, s, m.Snapshot.DeviceID) {
			return fmt.Errorf("历史操作回执与当前会话不一致")
		}
		if pending := m.HistoryActions[s.ID].OperationID; pending != "" && pending != in.OperationID {
			return nil
		}
		switch op.State {
		case domain.HistoryFailed:
			a.clearHistoryAction(in, req, true)
		case domain.HistoryComplete:
			// A committed restart is reconciled by the ordinary input receipt.
			a.clearHistoryAction(in, req, false)
			req.completedUntil = time.Now().Add(6 * time.Second)
			if in.Restart && m.SessionID == s.ID {
				a.controller.Select(s.ID)
			}
		default:
			return fmt.Errorf("还未确认取消，请核对操作回执")
		}
		a.refresh()
		return nil
	}))
}

func (a *mobileApp) historyPageJob(page *mygo.Window, req *mobileRequest, method string, input any,
	prepare func() error, clear func(), receipt func(json.RawMessage) error) {
	a.runPageJobResult(nil, page, req, method, input, prepare, func(data json.RawMessage, err error) error {
		if err == nil {
			return receipt(data)
		}
		var remote *protocol.RemoteError
		query := method == "session.history-operation"
		if clear != nil && errors.As(err, &remote) && (query && remote.Code == "notFound" || !query && remote.Code == "notSent") {
			clear()
		}
		return err
	})
}

func (a *mobileApp) historyActionAvailable(s domain.Session) bool {
	return a.model.Connected && s.ID != "" && s.ThreadID != "" && s.Status.CanSubmit() && !s.ReadOnlyHistory() &&
		!s.Archived && !a.workspace(s.WorkspaceID).Archived && !s.ContextChanged && s.ExecutionGuard == "" && !s.Goal.Active() &&
		!a.model.HasPendingInputForSession(s.ID)
}

// A confirmation is valid only for the connection that supplied its contents.
func (a *mobileApp) confirmDeviceAction(w *mygo.Window, req *mobileRequest, title, detail, action string, destructive bool, run func()) {
	if req.busy || !a.pageCurrent(w) || !a.model.Connected || a.controller == nil {
		return
	}
	m, epoch, gen := a.model, a.model.ConnectionEpoch, a.model.Snapshot.Generation
	args := map[string]any{"window": w.NativeHandle(), "title": title, "detail": detail, "confirmTitle": action, "destructive": destructive}
	ctx, cancel := context.WithCancel(context.Background())
	off := w.OnClosed(cancel)
	req.busy, req.confirming, req.err = true, true, ""
	req.bump()
	go func() {
		defer cancel()
		var confirmed bool
		err := uikit.Call(ctx, "confirmAction", args, &confirmed)
		mygo.RunOnMain(func() {
			off()
			req.busy, req.confirming = false, false
			if !a.pageCurrent(w) {
				return
			}
			defer req.bump()
			switch {
			case err != nil:
				req.err = err.Error()
			case !confirmed:
				return
			case a.model != m || !m.Connected || m.ConnectionEpoch != epoch || m.Snapshot.Generation != gen:
				req.err = "连接已改变，请重新核对"
			default:
				run()
			}
		})
	}()
}
