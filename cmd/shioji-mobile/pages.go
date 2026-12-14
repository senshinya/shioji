//go:build ios || android

package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func conversationHeaderScope(workspace, device string) string {
	return strings.Trim(workspace+" · "+device, " ·")
}

func (a *mobileApp) conversationHeaderScope(s domain.Session) string {
	return conversationHeaderScope(a.workspace(s.WorkspaceID).Name, a.deviceName())
}

func (a *mobileApp) conversationScope(s domain.Session) string {
	return strings.Trim(a.deviceName()+" · "+a.conversationWorkspaceScope(s), " ·")
}

func (a *mobileApp) conversationWorkspaceScope(s domain.Session) string {
	return strings.Trim(a.workspace(s.WorkspaceID).Name+" · "+s.GitBranch, " ·")
}

func (a *mobileApp) deviceName() string {
	if name := a.splitRoot().savedDevice(a.endpoint.DeviceID).Name; name != "" {
		return name
	}
	if a.preview {
		if a.previewDeviceName != "" {
			return a.previewDeviceName
		}
		return "Studio Display Mac"
	}
	if a.endpoint.Address == "" {
		return ""
	}
	return mobileDeviceName("", a.endpoint.Address)
}

func (a *mobileApp) devicesView() {
	c := ui.Current()
	sig := a.signals()
	p := mobilePalette
	ui.Watch(func() uint64 {
		return sig.devicesRev.Get()
	}, func(_, _ uint64) {
		a.maintainSessionCatalogs()
		if root := a.splitRoot(); !root.backgroundResyncAt.IsZero() {
			if remaining := backgroundCatalogGrace - c.Now().Sub(root.backgroundResyncAt); remaining > 0 {
				cancel := c.After(remaining, func() {
					a.bump(sig.devicesRev)
				})
				ui.OnCleanup(cancel)
			}
		}
	})
	scroll := mobilePageBody(func() {
		ui.Dynamic(func() {
			sig.devicesRev.Get()
			mobileSection("远程设备")
			devices := a.savedDevices.Devices
			if len(devices) == 0 && a.focusDevice().deviceName() != "" {
				focus := a.focusDevice()
				devices = append([]savedMobileDevice{{Endpoint: focus.endpoint, Name: focus.deviceName()}}, devices...)
			}
			for _, saved := range devices {
				saved := saved
				ep := saved.Endpoint
				name, subtitle, status, statusInk := a.deviceRowPresentation(saved, p, c.Now())
				if a.preview && ep.DeviceID != a.endpoint.DeviceID {
					switch ep.DeviceID {
					case "preview-laptop":
						name, subtitle, status, statusInk = "MacBook Pro", "直接 SSH · 18 ms", "在线", p.active
					case "preview-builder":
						name, subtitle, status = "构建机", "上次连接 09:26", "离线"
					}
				}
				_, glyph := mobileDeviceIcon(saved.Icon)
				mobileDetailRow(name, subtitle, name, glyph, func() {
					dev, err := a.acquireDevice(saved.Endpoint.DeviceID, acquirePage)
					if err != nil {
						a.setupError = err.Error()
						a.bump(sig.devicesRev)
						a.refresh()
						return
					}
					a.setupError = ""
					dev.openDevice(a.devices)
				}, func() {
					oneLine(status, 13, statusInk).PassThrough(true)
				}).Key("device:" + ep.DeviceID).Value(status + "，" + subtitle)
			}
			mobileGroupHeading("自动化")
			mobileRow("定时任务", "", "", clockSymbol, func() {
				a.openSchedules(a.devices, "")
			}).Key("schedules")
			mobileGroupHeading("网络")
			tnStatus, tnInk := a.tailnetRowStatus(p)
			tnRow := mobileDetailRow("Tailnet", "设备发现与连接", "Tailnet", networkSymbol, func() {
				a.openTailnet(a.devices)
			}, func() {
				if tnStatus != "" {
					oneLine(tnStatus, 13, tnInk).PassThrough(true)
				}
			}).Key("tailnet")
			if tnStatus != "" {
				tnRow.Value(tnStatus)
			}
			mobileRow("端口转发", "", "", linkSymbol, func() { a.openPortForwards(a.devices) }).Key("forwards")
			if a.setupError != "" {
				label(a.setupError, 13, p.warning).Style(style.Padding(6, 12))
			}
		})
	})
	mobilePullToRefresh(scroll, func() bool { return false }, func() {
		a.wakeTailnetForForeground()
		a.refreshSessionCatalogs()
		a.retryDisconnectedPoolDevices()
		a.refresh()
	})
}

func deviceHost(endpoint mobileclient.Endpoint) string {
	if host, _, err := net.SplitHostPort(endpoint.Address); err == nil && host != "" {
		return host
	}
	return endpoint.Address
}

func (a *mobileApp) newConversationView(startAtTop bool) {
	a.capturePost()
	sig := a.signals()
	p := mobilePalette
	type gitHelperSnapshot struct {
		applicable bool
		showIssue  bool
		problem    string
		details    string
	}
	var helperSnap gitHelperSnapshot
	type newConvMode uint8
	const (
		newConvCompose newConvMode = iota
		newConvFirstSub
		newConvNoWorkspaces
	)
	draftParent := func() *mygo.Window {
		if a.draftPage != nil {
			return a.draftPage
		}
		if a.wide {
			return a.detail
		}
		return nil
	}
	modeFn := func() newConvMode {
		sig.detailRev.Get()
		sig.devicesRev.Get()
		sig.sessionsRev.Get()
		m := a.model
		parent := draftParent()
		if a.firstSubmissionVisible(parent) {
			return newConvFirstSub
		}
		workspaces := m.Snapshot.Workspaces
		allArchived := len(workspaces) > 0 && !slices.ContainsFunc(workspaces, func(w domain.Workspace) bool { return !w.Archived })
		if allArchived || len(workspaces) == 0 && m.Connected && a.connectionPhase() == app.ConnectionIdle {
			return newConvNoWorkspaces
		}
		return newConvCompose
	}
	ui.DynamicOn(modeFn, func(mode newConvMode) {
		parent := draftParent()
		if mode == newConvFirstSub {
			a.conversation(parent, parent == a.detail)
			return
		}
		if mode == newConvNoWorkspaces {
			ui.Dynamic(func() {
				sig.detailRev.Get()
				sig.devicesRev.Get()
				sig.sessionsRev.Get()
				m := a.model
				workspaces := m.Snapshot.Workspaces
				allArchived := len(workspaces) > 0 && !slices.ContainsFunc(workspaces, func(w domain.Workspace) bool { return !w.Archived })
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas)).Children(func() {
					a.connectionNotice(parent)
					ui.Spacer().Style(style.Grow(1))
					mobileContent(draftComposerWidth).Style(style.Padding(0, pageInset), style.Gap(14), style.Align(style.Center)).Children(func() {
						title := "从一个工作区开始"
						if allArchived {
							title = "工作区已全部归档"
						}
						label(title, 20, p.ink).Style(style.FontWeight(620), style.TextAlign(style.Center))
						ui.Row().Style(style.Wrap(true), style.Gap(8), style.Justify(style.Center)).Children(func() {
							primaryAction("创建工作区", func() { a.openWorkspace(parent, domain.Workspace{}) }).
								Disabled(!m.Connected || a.connectionPhase() != app.ConnectionIdle || a.controller == nil && !a.preview)
							if allArchived {
								secondaryAction("查看已归档", func() {
									a.archivePage(parent, mobileclient.WorkspaceLocation{}, "已归档", "工作区", false)
									a.refreshSessionCatalogs()
								})
							}
						})
					})
					ui.Spacer().Style(style.Grow(1.2))
				})
			})
			return
		}

		ui.Effect(func() {
			sig.detailRev.Get()
			sig.devicesRev.Get()
			sig.composerRev.Get()
			sig.sessionsRev.Get()
			if a.model != nil && a.model.WorkspaceID != "" {
				a.requestGit(a.model.WorkspaceID, false)
			}
		})

		showGitSlotFn := func() bool {
			sig.detailRev.Get()
			sig.devicesRev.Get()
			sig.composerRev.Get()
			sig.sessionsRev.Get()
			m := a.model
			ws := a.workspace(m.WorkspaceID)
			gitKey := "workspace:" + ws.ID
			status := m.GitStatuses[gitKey]
			gitState := a.gitLoads[gitKey]
			gitLoading := a.gitLoading(ws.ID)
			gitBlocks := a.gitBlocksSend(ws.ID)
			gitChecking := gitLoading && (a.gitSendWait == gitKey || gitBlocks || status.Applicable || gitState != nil && gitState.showProblem)
			gitShowIssue := !gitLoading && m.Connected && !a.connectionPresentation().recovering() && gitState != nil && gitState.problem != "" && (gitState.showProblem || gitBlocks)
			return status.Applicable || gitChecking || gitShowIssue
		}
		showHelperFn := func() bool {
			sig.detailRev.Get()
			sig.devicesRev.Get()
			sig.composerRev.Get()
			sig.sessionsRev.Get()
			m := a.model
			ws := a.workspace(m.WorkspaceID)
			gitKey := "workspace:" + ws.ID
			status := m.GitStatuses[gitKey]
			gitState := a.gitLoads[gitKey]
			gitLoading := a.gitLoading(ws.ID)
			gitBlocks := a.gitBlocksSend(ws.ID)
			gitChecking := gitLoading && (a.gitSendWait == gitKey || gitBlocks || status.Applicable || gitState != nil && gitState.showProblem)
			gitShowIssue := !gitLoading && m.Connected && !a.connectionPresentation().recovering() && gitState != nil && gitState.problem != "" && (gitState.showProblem || gitBlocks)
			isErrorTrack := !status.Applicable && !gitChecking && gitShowIssue
			return (status.Applicable && gitShowIssue) || (isErrorTrack && gitState != nil && gitState.details != "")
		}

		editor := a.bindDraftEditor(a.draftTarget())
		if startAtTop {
			editor.Doc.SetSelection(0, 0)
			startAtTop = false
		}
		landscape := a.landscapePad() && parent == a.detail
		drawGit := func() {
			mobileDisclosureBody(showGitSlotFn, func() {
				ui.Column().Key("git-slot").Style(style.Width(style.Fill)).Children(func() {
					if !landscape {
						ui.Row().Key("git-hairline-wrap").Style(style.Width(style.Fill), style.Padding(0, 0, 0, 40)).PassThrough(true).Children(func() {
							ui.Box().Key("git-hairline").Style(style.Grow(1), style.Height(0.5), style.Background(p.line)).PassThrough(true)
						})
					}
					ui.Dynamic(func() {
						sig.detailRev.Get()
						sig.devicesRev.Get()
						sig.composerRev.Get()
						sig.sessionsRev.Get()
						m := a.model
						ws := a.workspace(m.WorkspaceID)
						editor := a.bindDraftEditor(a.draftTarget())
						gitKey := "workspace:" + ws.ID
						status := m.GitStatuses[gitKey]
						gitState := a.gitLoads[gitKey]
						gitLoading := a.gitLoading(ws.ID)
						gitBlocks := a.gitBlocksSend(ws.ID)
						gitChecking := gitLoading && (a.gitSendWait == gitKey || gitBlocks || status.Applicable || gitState != nil && gitState.showProblem)
						gitShowIssue := !gitLoading && m.Connected && !a.connectionPresentation().recovering() && gitState != nil && gitState.problem != "" && (gitState.showProblem || gitBlocks)
						reduceMotion := sig.appearanceSig.Get().ReduceMotion
						rowHeight := mobileTapSize()
						config := m.GitDrafts[ws.ID]
						checkingText := "正在读取分支…"
						if a.gitSendWait == gitKey || gitBlocks {
							checkingText = "正在核对当前分支…"
						}
						isErrorTrack := !status.Applicable && !gitChecking && gitShowIssue
						stageFade := mobileLiftFadeStyle(mobileReplyFade, 0)
						if (status.Applicable && gitShowIssue) || (isErrorTrack && gitState != nil && gitState.details != "") {
							helperSnap = gitHelperSnapshot{
								applicable: status.Applicable,
								showIssue:  gitShowIssue,
								problem:    gitState.problem,
								details:    gitState.details,
							}
						}
						ui.Row().Key("git-track").Style(style.Width(style.Fill), style.MinHeight(rowHeight), style.Padding(0, 14, 0, 14), style.Align(style.Center), style.Gap(10)).Children(func() {
							anchorSymbol, anchorColor := branchSymbol, p.secondary
							if isErrorTrack {
								anchorSymbol, anchorColor = alertTriangleSymbol, p.warning
							}
							ui.Row().Key("git-anchor").Style(style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).PassThrough(true).Children(func() {
								ui.Icon(anchorSymbol).Style(style.Width(16), style.Height(16), style.TextColor(anchorColor)).PassThrough(true)
							})

							if status.Applicable {
								epoch := m.ConnectionEpoch
								applyBranch := func(branch string) bool {
									latest := m.GitStatuses[gitKey]
									if !editor.current(a, draftParent()) || m.HasPendingInputForSession("") || m.ConnectionEpoch != epoch ||
										!latest.Applicable || latest.Repository != status.Repository || !slices.Contains(latest.Branches, branch) {
										return false
									}
									updated := m.GitDrafts[ws.ID]
									updated.Branch = branch
									m.GitDrafts[ws.ID] = updated
									a.save()
									a.refresh()
									return true
								}
								stage := ui.Row().Key("git-branch-stage").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(8))
								if !reduceMotion {
									stage.Style(stageFade)
								}
								stage.Children(func() {
									branchTitle := config.Branch
									if branchTitle == "" {
										branchTitle = "选择分支"
									}
									triggerWrap := ui.Row().Key("branch-trigger-wrap").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center))
									if landscape {
										triggerWrap.Style(style.Grow(0), style.Shrink(1))
									}
									triggerWrap.Children(func() {
										trigger := ui.ButtonBase().Key("branch-trigger").Style(style.MinHeight(rowHeight), style.Padding(0, 6, 0, 0), style.Radius(7), style.Align(style.Center), style.Gap(5), style.MinWidth(0), style.Shrink(1)).
											Label("选择分支").Value(config.Branch).Role(ui.RoleButton)
										if gitChecking {
											trigger.Style(ui.LiveOpacity(float32(0.62)))
										}
										trigger.Children(func() {
											oneLine(branchTitle, 14.5, p.ink).Style(style.FontWeight(500), style.Shrink(1)).PassThrough(true)
											ui.Icon(pickerSymbol).Style(style.Width(12), style.Height(12), style.TextColor(p.secondary), style.NoShrink(true)).PassThrough(true)
										})
										if len(status.Branches) > 0 && len(status.Branches) <= 12 {
											trigger.Disabled(editor.pending() || m.HasPendingInputForSession("")).Menu(func(menu *ui.Menu) {
												for _, branch := range status.Branches {
													branch := branch
													menuChoice(menu, branch, branch == config.Branch, func() {
														applyBranch(branch)
													})
												}
											})
										} else {
											trigger.Disabled(len(status.Branches) == 0 || editor.pending() || m.HasPendingInputForSession("")).OnClick(func() {
												curParent := draftParent()
												if !editor.current(a, curParent) || editor.pending() || m.HasPendingInputForSession("") {
													return
												}
												if editor.Publish(m, editor.target.key) {
													a.save()
												}
												a.openBranchPicker(curParent, status.Branches, config.Branch, applyBranch)
											})
										}
									})

									if gitChecking {
										whisper := oneLine("核对中…", 12, p.secondary).Key("git-checking-whisper").
											Style(style.NoShrink(true)).Role(ui.RoleStatus).Label(checkingText)
										mobileShimmeredText(whisper)
									} else {
										worktreeSig := ui.NewSignal(config.NewWorktree)
										ui.SwitchBase(worktreeSig).Key("worktree-toggle").Style(style.MinHeight(rowHeight), style.Align(style.Center), style.NoShrink(true)).Label("新建 worktree").OnChange(func() {
											latest := m.GitDrafts[ws.ID]
											latest.NewWorktree = worktreeSig.Peek()
											m.GitDrafts[ws.ID] = latest
											a.save()
											a.refresh()
										}).Children(func() {
											bg, fg, border := p.inset, p.secondary, p.line
											sym := plusSymbol
											if config.NewWorktree {
												bg, fg, border = p.ink, p.canvas, p.ink
												sym = checkSymbol
											}
											if landscape {
												ui.Row().Style(style.Gap(6), style.Align(style.Center)).PassThrough(true).Children(func() {
													ui.Box().Style(style.Width(15), style.Height(15), style.Radius(4), style.BorderWidth(1), style.BorderColor(border), style.Background(bg), style.Align(style.Center), style.Justify(style.Center)).PassThrough(true).Children(func() {
														if config.NewWorktree {
															ui.Icon(checkSymbol).Style(style.Width(12), style.Height(12), style.TextColor(fg)).PassThrough(true)
														}
													})
													oneLine("新建 worktree", 13, p.ink).PassThrough(true)
												})
												return
											}
											pill := ui.Row().Style(style.Height(28), style.Padding(0, 10, 0, 10), style.Radius(14), style.Gap(4.5), style.Align(style.Center), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).PassThrough(true)
											if !reduceMotion {
												pill.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}))
											}
											pill.Children(func() {
												ui.Icon(sym).Style(style.Width(12), style.Height(12), style.TextColor(fg)).PassThrough(true)
												oneLine("新建 worktree", 12, fg).Style(style.FontWeight(500)).PassThrough(true)
											})
										})
									}
								})
							} else if gitChecking {
								stage := ui.Row().Key("git-checking-stage").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center))
								if !reduceMotion {
									stage.Style(stageFade)
								}
								stage.Children(func() {
									lbl := oneLine(checkingText, 14, p.secondary).Key("git-checking-label").Style(style.FontWeight(450)).Role(ui.RoleStatus)
									mobileShimmeredText(lbl)
								})
							} else if gitShowIssue {
								stage := ui.Row().Key("git-error-stage").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(8))
								if !reduceMotion {
									stage.Style(stageFade)
								}
								stage.Children(func() {
									oneLine(gitState.problem, 13.5, p.warning).Key("git-error-label").Style(style.FontWeight(500), style.Grow(1), style.Shrink(1)).Role(ui.RoleStatus)
									ui.ButtonBase().Key("retry-git").Style(style.MinHeight(rowHeight), style.Align(style.Center), style.NoShrink(true)).
										Label("重新读取分支").Role(ui.RoleButton).Disabled(!m.Connected).OnClick(func() {
										a.requestGit(ws.ID, true)
										a.refresh()
									}).Children(func() {
										ui.Row().Style(style.Height(28), style.Padding(0, 10, 0, 10), style.Radius(14), style.Gap(4.5), style.Align(style.Center), style.Background(p.inset), style.BorderWidth(1), style.BorderColor(p.line)).PassThrough(true).Children(func() {
											ui.Icon(refreshSymbol).Style(style.Width(11.5), style.Height(11.5), style.TextColor(p.ink)).PassThrough(true)
											oneLine("重试", 12, p.ink).Style(style.FontWeight(500)).PassThrough(true)
										})
									})
								})
							}
						})
					})

					mobileDisclosureBody(showHelperFn, func() {
						ui.Dynamic(func() {
							sig.detailRev.Get()
							sig.devicesRev.Get()
							sig.composerRev.Get()
							m := a.model
							ws := a.workspace(m.WorkspaceID)
							editor := a.bindDraftEditor(a.draftTarget())
							snap := helperSnap
							if !snap.showIssue && snap.details == "" {
								return
							}
							ui.Column().Key("git-helper:"+editor.target.device+":"+ws.ID).Style(style.Width(style.Fill), style.Padding(0, 14, 10, 40), style.Gap(4)).Children(func() {
								if snap.applicable && snap.showIssue {
									ui.Row().Key("git-cached-issue").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
										label(snap.problem, captionTextSize, p.warning).Style(style.Grow(1)).Role(ui.RoleStatus)
										action("重新读取分支", func() {
											a.requestGit(ws.ID, true)
											a.refresh()
										}).Disabled(!m.Connected)
									})
								}
								if snap.showIssue && snap.details != "" {
									label(snap.details, captionTextSize, p.secondary)
								}
							})
						})
					})
				})
			})
		}
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.canvas)).Children(func() {
			a.connectionNotice(parent)
			ui.Spacer().Style(style.MinHeight(0))
			mobileContent(draftComposerWidth).Style(style.Padding(0, 12)).Children(func() {
				card := ui.Column().Key("context-card").Style(style.Width(style.Fill))
				if landscape {
					card.Style(style.Margin(0, 0, 16))
				} else {
					card.Style(style.Radius(16), style.Background(p.panel), style.BorderWidth(1), style.BorderColor(p.line), style.Overflow(style.Clip), style.Margin(0, 0, 6))
				}
				card.Children(func() {
					type workspaceRowKey struct {
						workspaceID   string
						workspaceName string
						deviceName    string
						multiDevice   bool
						disabled      bool
						tapSize       float32
					}
					ui.DynamicOn(func() workspaceRowKey {
						sig.detailRev.Get()
						sig.devicesRev.Get()
						sig.composerRev.Get()
						sig.sessionsRev.Get()
						sig.appearanceSig.Get()
						m := a.model
						ws := a.workspace(m.WorkspaceID)
						curEd := a.bindDraftEditor(a.draftTarget())
						return workspaceRowKey{
							workspaceID:   ws.ID,
							workspaceName: ws.Name,
							deviceName:    a.deviceName(),
							multiDevice:   len(a.savedDevices.Devices) > 1,
							disabled:      curEd.pending() || m.HasPendingInputForSession(""),
							tapSize:       mobileTapSize(),
						}
					}, func(rk workspaceRowKey) {
						editor := a.bindDraftEditor(a.draftTarget())
						title := rk.workspaceName
						if title == "" {
							title = "选择工作区"
						}
						rowHeight := mobileTapSize()
						button := ui.ButtonBase().Key("workspace-row").Style(style.Width(style.Fill), style.MinHeight(rowHeight), style.Padding(0, 14, 0, 14), style.Align(style.Center), style.Gap(10))
						if landscape {
							button.Style(style.Justify(style.Center), style.Gap(6))
						}
						button.
							Disabled(rk.disabled).
							Label("选择工作区，" + title).Role(ui.RoleButton).Children(func() {
							if landscape {
								if rk.workspaceName != "" {
									oneLine("在", 23, p.ink).Style(style.FontWeight(600), style.NoShrink(true)).PassThrough(true)
								}
								oneLine(title, 23, p.ink).Style(style.FontWeight(650), style.Shrink(1), style.MinWidth(0)).PassThrough(true)
								ui.Icon(downSymbol).Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(p.secondary)).PassThrough(true)
								if rk.workspaceName != "" {
									oneLine("中开始", 23, p.ink).Style(style.FontWeight(600), style.NoShrink(true)).PassThrough(true)
								}
								return
							}
							ui.Row().Style(style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).PassThrough(true).Children(func() {
								ui.Icon(folderSymbol).Style(style.Width(16), style.Height(16), style.TextColor(p.secondary)).PassThrough(true)
							})
							ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Baseline), style.Gap(6)).PassThrough(true).Children(func() {
								oneLine(title, 14.5, p.ink).Style(style.FontWeight(560), style.Shrink(1)).PassThrough(true)
								if rk.multiDevice && rk.deviceName != "" && rk.workspaceName != "" {
									oneLine("· "+rk.deviceName, 12.5, p.secondary).Style(style.NoShrink(true)).PassThrough(true)
								}
							})
							ui.Icon(pickerSymbol).Style(style.Width(13), style.Height(13), style.TextColor(p.secondary), style.NoShrink(true)).PassThrough(true)
						}).Menu(func(menu *ui.Menu) {
							curM := a.model
							curWS := a.workspace(curM.WorkspaceID)
							curDeviceID := curM.Snapshot.DeviceID
							if curDeviceID == "" {
								curDeviceID = a.endpoint.DeviceID
							}
							canSwitch := func() bool {
								curParent := draftParent()
								return a.pageCurrent(curParent) && a.model == curM && curM.SessionID == "" &&
									!editor.pending() && !curM.HasPendingInputForSession("")
							}
							publishDraft := func() {
								if editor.model == curM && editor.target.key == curM.DraftKey() {
									editor.Publish(curM, editor.target.key)
								}
							}
							allWorkspaces := a.orderedWorkspaces(a.browseCatalogs())
							multiDevice := len(a.savedDevices.Devices) > 1
							if len(allWorkspaces) == 0 {
								for _, item := range curM.Snapshot.Workspaces {
									item := item
									if !item.Archived {
										menuChoice(menu, item.Name, item.ID == curWS.ID, func() {
											selected := a.workspace(item.ID)
											if !canSwitch() || selected.ID == "" || selected.Archived ||
												(curDeviceID != "" && selected.DeviceID != "" && selected.DeviceID != curDeviceID) ||
												selected.ID == curM.WorkspaceID {
												return
											}
											publishDraft()
											curM.WorkspaceID = item.ID
											a.rebindHomeDraftAttachments()
											a.save()
											a.gitSendWait = ""
											if curM.Error == mobileGitCheckingSubmissionError {
												curM.Error = ""
											}
											a.loadGit(item.ID)
											a.refresh()
										})
									}
								}
								return
							}
							for _, entry := range allWorkspaces {
								entry := entry
								choiceTitle := entry.name
								if multiDevice && entry.device != "" {
									choiceTitle = entry.name + " · " + entry.device
								}
								current := entry.location.DeviceID == curDeviceID && entry.location.WorkspaceID == curWS.ID
								menuChoice(menu, choiceTitle, current, func() {
									if !canSwitch() {
										return
									}
									if entry.location.DeviceID == curDeviceID {
										selected := a.workspace(entry.location.WorkspaceID)
										if selected.ID == "" || selected.Archived || selected.ID == curM.WorkspaceID {
											return
										}
										publishDraft()
										curM.WorkspaceID = selected.ID
										a.rebindHomeDraftAttachments()
										a.save()
										a.gitSendWait = ""
										if curM.Error == mobileGitCheckingSubmissionError {
											curM.Error = ""
										}
										a.loadGit(selected.ID)
										a.refresh()
										return
									}
									dev, err := a.acquireDevice(entry.location.DeviceID, acquireDraft)
									if err != nil {
										curM.Error = err.Error()
										a.refresh()
										return
									}
									publishDraft()
									a.save()
									a.gitSendWait = ""
									a.draftOwner = dev
									dev.model.WorkspaceID = entry.location.WorkspaceID
									dev.model.SessionID = ""
									dev.rebindHomeDraftAttachments()
									dev.save()
									dev.gitSendWait = ""
									if dev.model.Error == mobileGitCheckingSubmissionError {
										dev.model.Error = ""
									}
									dev.loadGit(entry.location.WorkspaceID)
									a.refresh()
								})
							}
						})
					})

					if !landscape {
						drawGit()
					}
				})
			})
			ui.DynamicOn(func() mobileDraftTarget {
				sig.detailRev.Get()
				sig.devicesRev.Get()
				sig.composerRev.Get()
				return a.draftTarget()
			}, func(target mobileDraftTarget) {
				curEditor := a.bindDraftEditor(target)
				if landscape {
					a.drawComposerWithHeader(draftParent(), a.session(), curEditor, true, false, drawGit)
				} else {
					a.drawComposer(draftParent(), a.session(), curEditor, true, false)
				}
			})
			if landscape {
				ui.Spacer().Style(style.MinHeight(0))
			}
		})
	})
}

const mobileGitCheckingSubmissionError = "正在核对设备上的分支，请稍后提交"

type mobileGitRequest struct {
	epoch string
}

type mobileGitLoadState struct {
	tag         string
	active      *mobileGitRequest
	problem     string
	details     string
	showProblem bool
}

func (a *mobileApp) gitWorkspaceTag(workspace string) string {
	ws := a.workspace(workspace)
	return fmt.Sprintf("%s:%d", a.model.ConnectionEpoch, ws.Revision)
}

func (a *mobileApp) gitLoading(workspace string) bool {
	if a.preview || workspace == "" || !a.model.Connected || a.model.ConnectionEpoch == "" {
		return false
	}
	state := a.gitLoads["workspace:"+workspace]
	return state != nil && state.active != nil && state.active.epoch == a.model.ConnectionEpoch
}

func (a *mobileApp) gitBlocksSend(workspace string) bool {
	if a.preview || workspace == "" {
		return false
	}
	choice := a.model.GitDrafts[workspace]
	if choice.Branch == "" && !choice.NewWorktree {
		return false
	}
	return a.model.GitEpochs["workspace:"+workspace] != a.model.ConnectionEpoch
}

func (a *mobileApp) loadGit(workspace string) {
	a.requestGit(workspace, false)
}

func (a *mobileApp) requestGit(workspace string, force bool) {
	if a.preview || workspace == "" || a.controller == nil || !a.model.Connected || a.model.ConnectionEpoch == "" {
		return
	}
	phase := a.connectionPhase()
	if phase != app.ConnectionIdle && phase != app.ConnectionSwitching {
		return
	}
	key := "workspace:" + workspace
	if a.gitLoads == nil {
		a.gitLoads = map[string]*mobileGitLoadState{}
	}
	state := a.gitLoads[key]
	if state == nil {
		state = &mobileGitLoadState{}
		a.gitLoads[key] = state
	}
	tag := a.gitWorkspaceTag(workspace)
	if force {
		state.showProblem = true
	}
	if a.gitLoading(workspace) || (!force && state.tag == tag) {
		return
	}
	model := a.model
	controller := a.controller
	epoch := model.ConnectionEpoch
	req := &mobileGitRequest{epoch: epoch}
	state.active = req
	query := protocol.GitQuery{WorkspaceID: workspace}
	accepted := controller.Do(app.Job{Method: "git.status", Input: query, ConnectionEpoch: epoch,
		Apply: func(m *app.Model, data json.RawMessage, err error) {
			current := state.active == req
			if current {
				state.active = nil
			}
			waiting := a.gitSendWait == key
			if waiting && (current || state.active == nil) {
				a.gitSendWait = ""
			}
			if a.closed || a.model != model || a.controller != controller || !current || !m.Connected || m.ConnectionEpoch != epoch {
				if !a.closed && a.model == model {
					a.refresh()
				}
				return
			}
			state.tag = tag
			var status domain.GitStatus
			if err == nil {
				err = json.Unmarshal(data, &status)
			}
			if err != nil {
				if waiting || m.GitEpochs[key] != epoch {
					state.showProblem = true
				}
				state.problem = "无法读取分支"
				state.details = mobileGitErrorDetail(err)
				m.ReportFeedback(app.Feedback{WorkspaceID: workspace, Title: "Git 操作未完成", Details: err.Error()})
				a.refresh()
				return
			}
			state.problem, state.details, state.showProblem = "", "", false
			m.SetGitStatus(key, status)
			if m.Error == mobileGitCheckingSubmissionError {
				m.Error = ""
			}
			a.refresh()
		},
	})
	if !accepted {
		if state.active == req {
			state.active = nil
		}
		if a.gitSendWait == key {
			a.gitSendWait = ""
		}
		state.tag = tag
		if force || model.GitEpochs[key] != epoch {
			state.showProblem = true
		}
		state.problem = "无法读取分支"
		state.details = "请求繁忙，请稍后重试。"
		model.ReportFeedback(app.Feedback{WorkspaceID: workspace, Title: "Git 操作未完成", Body: "请求繁忙，请稍后重试。"})
		a.refresh()
		return
	}
	state.problem, state.details = "", ""
}

func mobileGitErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	if strings.Contains(err.Error(), exec.ErrWaitDelay.Error()) {
		return "Git 未返回完整结果"
	}
	return friendlyMobileError(err.Error())
}

func (a *mobileApp) openActivity(parent *mygo.Window, sid string) {
	var w *mygo.Window
	w = a.page("会话活动", func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				sig.detailRev.Get()
				sig.requestsRev.Get()
				a.transcriptRev(sid).Get()
				p := mobilePalette
				immediate := func(key, title string, symbol *ui.SVG, run func()) {
					mobileRowContent(rowDivider(mobileButton(title, run).Key(key), p.line), title, "", symbol, false, nil)
				}
				mobileSection("导航")
				mobileRow("对话导航", "", "", conversationsSymbol, func() { a.openConversationOutline(w, parent, sid) }).Key("outline")
				immediate("find", inConversationFind, searchSymbol, func() {
					a.openConversationFind(parent, a.sessionByID(sid), false)
					a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
				})
				mobileRow("计划与任务", "", "", planSymbol, func() {
					if a.wide && parent == a.detail {
						a.openPadInspector(padInspectorTasks)
						a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
						return
					}
					a.openPlan(w, sid)
				}).Key("plan")
				mobileGroupHeading("操作")
				mobileRow("会话操作", "", "", moreSymbol, func() { a.openSessionActions(w, sid) }).Key("actions")
				if session := a.sessionByID(sid); session.ID != "" {
					if a.model.SessionReadiness(session).Capabilities.CanRequestCompaction() {
						state := a.compaction(session)
						if a.compactionReason(session, state) == "" {
							immediate("compact", "压缩上下文", compactSymbol, func() {
								a.beginCompaction(session, nil)
								a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
							})
						}
					}
					mobileRow("最近操作", "", "", clockSymbol, func() {
						a.openOperationHistory(w, session.WorkspaceID, sid)
					}).Key("recent-ops")
				}
				mobileRow("工作区改动", "", "", filesSymbol, func() {
					if a.wide && parent == a.detail {
						a.openReview(parent, a.sessionByID(sid), parent, a.conversationEditor)
						a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
						return
					}
					a.openReview(w, a.sessionByID(sid), parent, a.conversationEditor)
				}).Key("changes")
				if a.wide {
					mobileRow("并排查看会话", "", "", panelSymbol, func() { a.openParallelPicker(w, sid) }).Key("parallel")
				}
				mobileGroupHeading("执行")
				pending := make(map[string]bool)
				for _, request := range a.model.Snapshot.PendingRequests {
					if request.SessionID == sid && request.WorkID != "" && pendingRequest(request) {
						pending[request.WorkID] = true
					}
				}
				summary := func(kind string) string {
					var active, attention, failed, done int
					if kind == "agent" {
						for _, ch := range a.model.DelegatedChildren(sid) {
							if ch.Detached {
								continue
							}
							if ch.State == domain.DelegatedStateApproval || ch.PendingRequestCount > 0 {
								attention++
							} else if ch.Active() {
								active++
							} else if ch.State == domain.DelegatedStateFailed || ch.State == domain.DelegatedStateCircuitBroken {
								failed++
							} else {
								done++
							}
						}
					}
					for _, work := range a.model.Details[sid].Works {
						if work.Kind == kind {
							if pending[work.ID] {
								attention++
							} else if work.Active() {
								active++
							} else if work.State == string(domain.ExecutionFailed) {
								failed++
							} else {
								done++
							}
						}
					}
					var labels []string
					if active > 0 {
						labels = append(labels, fmt.Sprintf("%d 运行中", active))
					}
					if attention > 0 {
						labels = append(labels, fmt.Sprintf("%d 待处理", attention))
					}
					if failed > 0 {
						labels = append(labels, fmt.Sprintf("%d 失败", failed))
					}
					if done > 0 && len(labels) == 0 {
						labels = append(labels, fmt.Sprintf("%d 项", done))
					}
					return strings.Join(labels, " · ")
				}
				mobileRow("子 Agent", summary("agent"), "", branchSymbol, func() {
					if a.wide && parent == a.detail {
						a.openPadInspector(padInspectorAgents)
						a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
						return
					}
					a.openWorkList(w, sid, "agent", "子 Agent")
				}).Key("agents")
				mobileRow("后台任务", summary("background"), "", terminalSymbol, func() {
					if a.wide && parent == a.detail {
						a.openPadInspector(padInspectorBackground)
						a.callUIKit("showPage", map[string]uintptr{"window": parent.NativeHandle()}, nil)
						return
					}
					a.openWorkList(w, sid, "background", "后台任务")
				}).Key("background")
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) seedPreview() {
	m := a.model
	m.Connected = true
	m.Snapshot.DeviceID = "preview-device"
	m.WorkerMinor = 40
	m.Readiness = domain.Readiness{State: "ready", HarnessID: "codex", Permissions: []string{"default"},
		PermissionChoices: []domain.OptionChoice{{ID: "default", Name: "默认权限"}},
		Models:            []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true}}}
	m.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ios", DeviceID: m.Snapshot.DeviceID, Name: "Shioji iOS", Folders: []string{"/Users/developer/Shioji"}, Revision: 1},
		{ID: "desktop", DeviceID: m.Snapshot.DeviceID, Name: "Shioji Mac"},
	}
	m.WorkspaceID = "ios"
	m.GitStatuses["workspace:ios"] = domain.GitStatus{Applicable: true, Branch: "main", DefaultBranch: "main", Branches: []string{"main", "mobile-composer"}}
	m.GitDrafts["ios"] = domain.GitChoice{Branch: "main"}
	m.Snapshot.Sessions = []domain.Session{
		{ID: "review", WorkspaceID: "ios", Title: "检查移动端会话体验", GitBranch: "main", Status: "running", HarnessID: "codex"},
		{ID: "keyboard", WorkspaceID: "ios", Title: "整理键盘交互和阅读位置", GitBranch: "mobile-composer", Status: "completed", HarnessID: "codex"},
		{ID: "work", WorkspaceID: "desktop", Title: "核对本轮后台任务", GitBranch: "main", Status: "idle", HarnessID: "codex"},
		{ID: "archived", WorkspaceID: "ios", Title: "旧版原生动画验证", Status: "completed", Archived: true},
	}
	s := m.Snapshot.Sessions[0]
	queue := domain.QueueState{SessionID: s.ID, Revision: 1}
	for i, text := range []string{"核对浅色和深色状态", "检查 iPad 窄窗切换后的阅读位置", "补上系统减少动态效果的录制", "确认长队列保留最后一条"} {
		queue.Items = append(queue.Items, domain.QueueItem{ID: fmt.Sprint(i), Input: domain.Submission{Text: text, WorkspaceID: s.WorkspaceID}})
	}
	sentAt := time.Date(2026, time.November, 19, 9, 36, 0, 0, time.Local)
	m.Details[s.ID] = domain.SessionDetail{Session: s, HistoryLoaded: true, Queue: queue, Plan: &domain.Plan{Steps: []domain.PlanStep{{Text: "核对原生动画", Status: "completed"}, {Text: "验证断线重连", Status: "in_progress"}}}, Items: []domain.Item{
		{ID: "prompt", Kind: "user", SentAt: &sentAt, Text: "帮我检查会话切换、待发消息和返回手势，尽量使用原生动画。"},
		{ID: "tool", Kind: "tool", Name: "读取会话和导航实现", Text: "读取了会话列表、输入框和待发消息的原生组件。"},
		{ID: "reply", Kind: "assistant", Text: "我先核对了会话列表和输入框。\n\n- 返回使用系统导航，侧滑取消时保留选中状态。\n- 待发消息展开后可以滚动，最多露出两条半。", Final: true},
	}, Works: []domain.WorkActivity{
		{ID: "agent", Kind: "agent", Title: "检查 iPad 分栏", State: "running"},
		{ID: "task", Kind: "background", Title: "编译模拟器构建", State: "completed"},
	}}
	if a.previewRoute == "board-home-empty" {
		m.Snapshot.Sessions = nil
	}
	if a.previewRoute == "batch2-list" || a.previewRoute == "batch2-chat" {
		a.seedPreviewBatch2()
	}
}

func (a *mobileApp) seedPreviewBatch2() {
	m := a.model
	now := time.Now()
	m.Readiness = domain.Readiness{
		State:     domain.RuntimeReady,
		HarnessID: "claude",
		Harnesses: []domain.HarnessInfo{
			{ID: "claude", Name: "Claude", Icon: "claude", State: domain.RuntimeReady},
			{ID: "codex", Name: "Codex", Icon: "openai", State: domain.RuntimeReady},
			{ID: "deepseek", Name: "DeepSeek", Icon: "deepseek", State: domain.RuntimeReady},
			{ID: "antigravity", Name: "Antigravity", Icon: "antigravity", State: domain.RuntimeReady},
		},
		Models:            []domain.Model{{ID: "claude-opus-5-5", Name: "Opus 5.5", Default: true}},
		Permissions:       []string{"default"},
		PermissionChoices: []domain.OptionChoice{{ID: "default", Name: "默认权限"}},
	}
	m.Snapshot.Workspaces = []domain.Workspace{
		{ID: "shioji", DeviceID: m.Snapshot.DeviceID, Name: "shioji", Folders: []string{"/Users/shinya/src/shioji"}, Revision: 1},
		{ID: "mobile", DeviceID: m.Snapshot.DeviceID, Name: "shioji-mobile", Folders: []string{"/Users/shinya/src/shioji-mobile"}, Revision: 1},
	}
	m.WorkspaceID = "shioji"
	tRun1 := now.Add(-147 * time.Second)
	tRun2 := now.Add(-48 * time.Second)
	tUnreadClaude := now.Add(-8 * time.Minute)
	tUnreadAGY := now.Add(-16 * time.Minute)
	tFailed := now.Add(-1 * time.Hour)
	tYesterday := now.Add(-26 * time.Hour)
	m.Snapshot.Sessions = []domain.Session{
		{ID: "b2-chat", WorkspaceID: "shioji", Title: "多设备延迟与表格导出", GitBranch: "desktop-native-mygo", Status: domain.ExecutionCompleted, HarnessID: "claude"},
		{ID: "b2-work-claude", WorkspaceID: "shioji", Title: "MyGo 列表虚拟化回归", GitBranch: "perf/virtual-list", Status: domain.ExecutionRunning, HarnessID: "claude"},
		{ID: "b2-work-codex", WorkspaceID: "shioji", Title: "Codex app-server 升级", GitBranch: "chore/codex", Status: domain.ExecutionRunning, HarnessID: "codex"},
		{ID: "b2-needs-ds", WorkspaceID: "shioji", Title: "DeepSeek 成本压测", GitBranch: "feat/deepseek", Status: domain.ExecutionRunning, HarnessID: "deepseek"},
		{ID: "b2-unread-agy", WorkspaceID: "mobile", Title: "AGY 附件同步校验", GitBranch: "ios/sync", Status: domain.ExecutionCompleted, HarnessID: "antigravity"},
		{ID: "b2-failed-ds", WorkspaceID: "mobile", Title: "DeepSeek 分块超时排查", GitBranch: "fix/chunk", Status: domain.ExecutionFailed, HarnessID: "deepseek"},
		{ID: "b2-read-codex", WorkspaceID: "mobile", Title: "历史修改散沙退场优化", GitBranch: "main", Status: domain.ExecutionCompleted, HarnessID: "codex"},
	}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"b2-chat":        tUnreadClaude,
		"b2-work-claude": tRun1,
		"b2-work-codex":  tRun2,
		"b2-needs-ds":    now.Add(-3 * time.Minute),
		"b2-unread-agy":  tUnreadAGY,
		"b2-failed-ds":   tFailed,
		"b2-read-codex":  tYesterday,
	}
	m.CompletedReplies = map[string]app.CompletedReply{
		"b2-chat":       {TurnID: "t1", Unread: true},
		"b2-unread-agy": {TurnID: "t2", Unread: true},
	}
	m.Preferences.SetSessionMuted("b2-work-claude", true)
	m.Preferences.SetSessionMuted("b2-needs-ds", true)

	m.Details["b2-needs-ds"] = domain.SessionDetail{
		Session:  m.Snapshot.Sessions[3],
		Requests: []domain.PendingRequest{{ID: "req-ds", SessionID: "b2-needs-ds", State: "pending"}},
	}
	replyMD := "已完成多设备 Worker 连接延迟基准核对：\n\n" +
		"| 执行设备 | 活跃路径 | 端到端 RTT |\n" +
		"| --- | --- | --- |\n" +
		"| 本机 Mac | Local Socket | < 1 ms |\n" +
		"| Mac Studio | Tailnet Direct | 14 ms |\n" +
		"| Mac mini | DERP (Tokyo) | 62 ms |\n\n" +
		"```go\nfunc formatContextCompact(used int64) string {\n\tif used >= 1000 {\n\t\treturn fmt.Sprintf(\"%dk\", used/1000)\n\t}\n\treturn strconv.FormatInt(used, 10)\n}\n```"
	sentAt := tUnreadClaude
	completedAt := tUnreadClaude.Add(42 * time.Second)
	durMS := int64(42000)
	m.Details["b2-chat"] = domain.SessionDetail{
		Session:       m.Snapshot.Sessions[0],
		HistoryLoaded: true,
		Turns: []domain.Turn{{
			ID:          "t1",
			Status:      domain.ExecutionCompleted,
			CompletedAt: &completedAt,
			DurationMS:  &durMS,
		}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Kind: "user", SentAt: &sentAt, Text: "帮我核对一下多设备连接延迟，并列出精简上下文计数函数。"},
			{ID: "a1", TurnID: "t1", Kind: "assistant", Text: replyMD, Final: true},
		},
	}
}
