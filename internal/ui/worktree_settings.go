package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type workspaceWorktreeState struct {
	Loaded           bool
	Loading          bool
	ActionBusy       bool
	PrewarmPathsText string
	ShowCandidates   bool
	ShowScriptDetail bool
	Status           protocol.WorktreeStatusResult
	Notice           string
	Error            string
}

func (v *View) ensureWorkspaceWorktreePolicy(e *workspaceEditor) *domain.WorktreePolicy {
	if e.Workspace.Worktree == nil {
		e.Workspace.Worktree = &domain.WorktreePolicy{
			IdleDays:      14,
			RequireMerged: true,
		}
	}
	if e.Workspace.Worktree.IdleDays <= 0 {
		e.Workspace.Worktree.IdleDays = 14
	}
	if e.Worktree == nil {
		e.Worktree = &workspaceWorktreeState{
			PrewarmPathsText: strings.Join(e.Workspace.Worktree.PrewarmPaths, ", "),
		}
	}
	return e.Workspace.Worktree
}

func parsePrewarmPathsText(raw string) []string {
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (v *View) refreshWorkspaceWorktreeStatus(e *workspaceEditor) {
	if e == nil || e.Worktree == nil || e.Worktree.Loading || v.Controller == nil {
		return
	}
	if !v.canManage(e.Connection) || v.deviceState(e.Connection).WorkerMinor < protocol.WorktreeAutomationMinor {
		return
	}
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), e.Workspace.ID)
	if err != nil {
		e.Worktree.Error = err.Error()
		v.bump(v.signals().workspaceEditorRev)
		return
	}
	wsID := e.Workspace.ID
	st := e.Worktree
	st.Loading = true
	st.Error = ""
	v.bump(v.signals().workspaceEditorRev)
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, callErr := target.WorktreeStatus(ctx, wsID)
		return func(_ *app.Model) {
			if v.workspaceEditor != e || e.Worktree != st {
				return
			}
			st.Loading = false
			st.Loaded = true
			if callErr != nil {
				st.Error = callErr.Error()
				v.bump(v.signals().workspaceEditorRev)
				return
			}
			st.Status = res
			v.bump(v.signals().workspaceEditorRev)
		}
	})
}

func (v *View) setWorkspaceWorktreeTrust(e *workspaceEditor, revoke bool) {
	if e == nil || e.Worktree == nil || e.Worktree.ActionBusy || v.Controller == nil {
		return
	}
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), e.Workspace.ID)
	if err != nil {
		e.Worktree.Error = err.Error()
		v.bump(v.signals().workspaceEditorRev)
		return
	}
	wsID := e.Workspace.ID
	digest := e.Worktree.Status.SHA256
	st := e.Worktree
	st.ActionBusy = true
	st.Error = ""
	st.Notice = ""
	v.bump(v.signals().workspaceEditorRev)
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		updated, callErr := target.TrustWorktreeScript(ctx, wsID, digest, revoke)
		return func(_ *app.Model) {
			if v.workspaceEditor != e || e.Worktree != st {
				return
			}
			st.ActionBusy = false
			if callErr != nil {
				st.Error = callErr.Error()
				v.bump(v.signals().workspaceEditorRev)
				return
			}
			e.Workspace.Revision = updated.Revision
			if updated.Worktree != nil && e.Workspace.Worktree != nil {
				e.Workspace.Worktree.TrustedScriptHash = updated.Worktree.TrustedScriptHash
			}
			st.Status.Trusted = !revoke
			if revoke {
				st.Notice = "已撤销仓库脚本授权"
			} else {
				st.Notice = "已允许运行当前仓库脚本"
			}
			v.bump(v.signals().workspaceEditorRev)
		}
	})
}

func (v *View) triggerWorkspaceWorktreeCleanup(e *workspaceEditor) {
	if e == nil || e.Worktree == nil || e.Worktree.ActionBusy || v.Controller == nil {
		return
	}
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), e.Workspace.ID)
	if err != nil {
		e.Worktree.Error = err.Error()
		v.bump(v.signals().workspaceEditorRev)
		return
	}
	wsID := e.Workspace.ID
	reqMerged := e.Workspace.Worktree == nil || e.Workspace.Worktree.RequireMerged
	st := e.Worktree
	st.ActionBusy = true
	st.Error = ""
	st.Notice = ""
	v.bump(v.signals().workspaceEditorRev)
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, callErr := target.CleanupWorktrees(ctx, wsID, reqMerged, false)
		return func(_ *app.Model) {
			if v.workspaceEditor != e || e.Worktree != st {
				return
			}
			st.ActionBusy = false
			if callErr != nil {
				st.Error = callErr.Error()
				v.bump(v.signals().workspaceEditorRev)
				return
			}
			st.Notice = fmt.Sprintf("已清理 %d 个 Worktree，保留 %d 个", len(res.Removed), len(res.Skipped))
			if len(res.Errors) > 0 {
				st.Error = strings.Join(res.Errors, "；")
			}
			v.bump(v.signals().workspaceEditorRev)
			v.refreshWorkspaceWorktreeStatus(e)
		}
	})
}

// workspaceWorktreeTab renders the dedicated Worktree tab inside Workspace
// Settings, aligned with Workspace Settings' borderless spacing style (no
// per-row hairlines) and organized into two timing sections ("创建时" / "清理").
func (v *View) workspaceWorktreeTab(t *n.Theme, e *workspaceEditor) {
	policy := v.ensureWorkspaceWorktreePolicy(e)
	st := e.Worktree
	if !st.Loaded && !st.Loading {
		v.refreshWorkspaceWorktreeStatus(e)
	}

	okColor := style.LightDark(style.Hex("#16a34a"), style.Hex("#4ade80"))
	warnColor := style.LightDark(style.Hex("#b45309"), style.Hex("#fbbf24"))

	pathsSig := v.stringSignal("wt-prewarm-paths:"+e.Workspace.ID, &st.PrewarmPathsText)
	if parsed := parsePrewarmPathsText(st.PrewarmPathsText); len(parsed) > 0 || policy.PrewarmEnabled {
		policy.PrewarmPaths = parsed
		policy.PrewarmEnabled = len(parsed) > 0
	}
	n.Watch(v.signals().workspaceEditorRev.Get, func(_, _ uint64) {
		parsed := parsePrewarmPathsText(st.PrewarmPathsText)
		policy.PrewarmPaths = parsed
		policy.PrewarmEnabled = len(parsed) > 0
		if pathsSig.Peek() != st.PrewarmPathsText {
			pathsSig.Set(st.PrewarmPathsText)
		}
	})
	autoCleanSig := v.boolSignal("wt-auto-cleanup:"+e.Workspace.ID, &policy.AutoCleanup)
	idleDaysSig := n.NewSignal(policy.IdleDays)
	busyFn := func() bool {
		_ = v.signals().workspaceEditorRev.Get()
		return e.Busy
	}

	wtRow := func(key, label string, trailing func()) {
		n.Row().Key(key).Style(style.Width(style.Fill), style.MinHeight(36), style.Gap(16), style.Align(style.Center)).Children(func() {
			n.Text(label).Style(style.FontSize(configurationLabelSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
			trailing()
		})
	}

	n.Column().Key("workspace-worktree-tab").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		n.ScrollView().Key("workspace-worktree-scroll").Style(style.AlignSelf(style.Stretch), style.Grow(1), style.MinHeight(0)).Children(func() {
			n.Column().Key("workspace-worktree-body").Style(style.Width(style.Fill), style.Padding(8, workspaceDirectoryScrollInset, 12, 0), style.Gap(22)).Children(func() {
				// Section 1: 创建时
				n.Column().Key("wt-sec-create").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					n.Row().Key("wt-sec-create-head").Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						n.Text("创建时").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(style.Palette.Text))
						n.Spacer().Style(style.Grow(1))
						ghost("刷新").Key("wt-refresh").Style(style.Height(24), style.FontSize(11.5)).Disabled(func() bool {
							_ = v.signals().workspaceEditorRev.Get()
							return st.Loading || st.ActionBusy
						}).OnClick(func() {
							v.refreshWorkspaceWorktreeStatus(e)
						})
					})

					// 1a. Initialization commands (.shioji/worktree.json)
					n.DynamicOn(func() uint64 { return v.signals().workspaceEditorRev.Get() }, func(_ uint64) {
						wtRow("wt-row-script", "初始化命令", func() {
							if !st.Status.Exists {
								n.Text("未配置 .shioji/worktree.json").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
								return
							}
							n.Row().Key("wt-script-ctrl").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
								if st.Status.ParseError != "" {
									n.Text("配置无效").Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
								} else if st.Status.Trusted {
									n.Text("已允许运行").Style(style.FontSize(12), style.TextColor(okColor))
								} else {
									n.Text("等待确认").Style(style.FontSize(12), style.TextColor(warnColor))
								}
								if st.Status.Trusted && st.Status.ParseError == "" {
									detailLabel := "查看命令"
									if st.ShowScriptDetail {
										detailLabel = "收起"
									}
									ghost(detailLabel).Key("wt-script-toggle").Style(style.Height(26), style.FontSize(12)).OnClick(func() {
										st.ShowScriptDetail = !st.ShowScriptDetail
										v.bump(v.signals().workspaceEditorRev)
									})
								}
								if st.Status.ParseError == "" {
									if st.Status.Trusted {
										ghost("撤销授权").Key("wt-revoke").Style(style.Height(26), style.FontSize(12)).Disabled(st.ActionBusy).OnClick(func() {
											v.setWorkspaceWorktreeTrust(e, true)
										})
									} else {
										btn := controlFeedback(n.ButtonBase().Key("wt-approve").Style(style.Height(26), style.Padding(0, 10), style.Radius(6), style.Background(style.Palette.Text), style.Align(style.Center), style.Justify(style.Center)).Disabled(st.ActionBusy).Label("允许运行"), 6, true)
										btn.Children(func() {
											n.Text("允许运行").Style(style.FontSize(12), style.FontWeight(500), style.TextColor(style.Palette.Background), style.SingleLine(true))
										})
										btn.OnClick(func() {
											v.setWorkspaceWorktreeTrust(e, false)
										})
									}
								}
							})
						})

						if st.Status.Exists && (st.ShowScriptDetail || !st.Status.Trusted || st.Status.ParseError != "") {
							n.Column().Key("wt-script-detail").Style(
								style.Width(style.Fill),
								style.Padding(10, 12),
								style.Radius(8),
								style.Background(style.Palette.Surface),
								style.Gap(6),
								style.Overflow(style.Clip),
								disclosureStyle(180*time.Millisecond),
							).Children(func() {
								if st.Status.ParseError != "" {
									n.Text(st.Status.ParseError).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
								} else {
									if len(st.Status.OnCreate) > 0 {
										n.Row().Key("wt-cmd-create").Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Baseline)).Children(func() {
											n.Text("新建后").Style(style.Width(44), style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
											n.Text(strings.Join(st.Status.OnCreate, " && ")).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
										})
									}
									if len(st.Status.OnCleanup) > 0 {
										n.Row().Key("wt-cmd-cleanup").Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Baseline)).Children(func() {
											n.Text("清理前").Style(style.Width(44), style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
											n.Text(strings.Join(st.Status.OnCleanup, " && ")).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
										})
									}
									shortHash := st.Status.SHA256
									if len(shortHash) > 12 {
										shortHash = shortHash[:12] + "…"
									}
									n.Textf(".shioji/worktree.json · sha256:%s（文件内容变动后需重新确认）", shortHash).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
								}
							})
						}
					})

					// 1b. Copy dependency directories
					wtRow("wt-row-paths", "复制依赖目录", func() {
						field := configurationTextField(pathsSig).
							Placeholder("node_modules, .venv（留空跳过）").
							OnChange(func() {
								parsed := parsePrewarmPathsText(pathsSig.Peek())
								policy.PrewarmPaths = parsed
								policy.PrewarmEnabled = len(parsed) > 0
							})
						field.Key("wt-prewarm-input").
							Style(style.Width(240), style.Height(28), style.Font("monospace"), style.FontSize(12)).
							Label("复制依赖目录").
							Tooltip("新建 Worktree 时使用 APFS 写时复制克隆所填目录，不占用双倍磁盘空间").
							Disabled(busyFn)
					})
				})

				// Section 2: 清理
				n.Column().Key("wt-sec-cleanup").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					n.Text("清理").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(style.Palette.Text))

					// 2a. Auto-cleanup switch + inline idle days selector
					n.Column().Key("wt-clean-group").Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
						wtRow("wt-row-autoclean", "自动清理闲置 Worktree", func() {
							n.Row().Key("wt-clean-ctrl").Style(style.Gap(10), style.Align(style.Center)).Children(func() {
								n.Show(autoCleanSig.Get, func() {
									dayChoices := []int{7, 14, 30}
									const itemW, segPad, segH, borderW = float32(44), float32(2), float32(26), float32(1)
									pos := n.AnimateTo(func() float32 {
										cur := idleDaysSig.Get()
										for i, d := range dayChoices {
											if cur == d {
												return float32(i)
											}
										}
										return 1
									}, motionAnimation(220*time.Millisecond))
									seg := n.Box().Key("wt-idle-seg").Style(
										style.Width(itemW*float32(len(dayChoices))+segPad*2+borderW*2),
										style.Height(segH+borderW*2),
										style.Radius(7),
										style.Background(style.Palette.Surface),
										style.BorderWidth(borderW),
										style.BorderColor(style.Palette.Border),
										style.Overflow(style.Clip),
										style.NoShrink(true),
										fadeStyle(150*time.Millisecond),
									)
									seg.Children(func() {
										n.Box().Key("wt-days-pill").Style(
											style.Position(style.Absolute),
											style.Left(func() float32 { return segPad + pos.Get()*itemW }),
											style.Top(segPad),
											style.Width(itemW),
											style.Height(segH-segPad*2),
											style.Radius(5),
											style.ZIndex(-1),
											style.Background(colorRaised),
											style.BorderWidth(0.5),
											style.BorderColor(style.Palette.Border),
										).PassThrough(true)
										n.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(segPad), style.Align(style.Center)).Children(func() {
											for _, days := range dayChoices {
												days := days
												btn := control(5).Key(fmt.Sprintf("wt-days-%d", days)).
													Style(style.Width(itemW), style.Height(style.Fill), style.Radius(5), style.Align(style.Center), style.Justify(style.Center)).
													Disabled(busyFn).Label(fmt.Sprintf("%d 天", days))
												btn.Children(func() {
													n.Textf("%d 天", days).Style(
														style.FontSize(11.5),
														style.SingleLine(true),
														style.FontWeight(func() style.Weight {
															if idleDaysSig.Get() == days {
																return 500
															}
															return 400
														}),
														style.TextColor(style.Palette.TextMuted),
														style.When(func() bool { return idleDaysSig.Get() == days }, style.TextColor(style.Palette.Text)),
													)
												})
												btn.OnClick(func() {
													policy.IdleDays = days
													idleDaysSig.Set(days)
												})
											}
										})
									})
								})
								configurationSwitch(autoCleanSig).
									Key("wt-autoclean-switch").
									Label("自动清理闲置 Worktree").
									Disabled(busyFn)
							})
						})
						n.Show(autoCleanSig.Get, func() {
							n.Column().Key("wt-clean-hint-wrap").Style(
								style.Width(style.Fill),
								style.Overflow(style.Clip),
								disclosureStyle(180*time.Millisecond),
							).Children(func() {
								n.Text("仅清理已合并且无未提交改动的自建 Worktree，正在运行的会话不受影响。").Key("wt-clean-hint").
									Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
							})
						})
					})

					// 2b. Conditional candidates row
					n.DynamicOn(func() uint64 { return v.signals().workspaceEditorRev.Get() }, func(_ uint64) {
						if len(st.Status.Candidates) > 0 {
							summary := fmt.Sprintf("可清理 %d 个（共 %d 个）", st.Status.EligibleCount, len(st.Status.Candidates))
							wtRow("wt-row-cands", "可清理的旧 Worktree", func() {
								n.Row().Key("wt-cands-ctrl").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
									n.Text(summary).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
									toggleLabel := "查看"
									if st.ShowCandidates {
										toggleLabel = "收起"
									}
									ghost(toggleLabel).Key("wt-cands-toggle").Style(style.Height(26), style.FontSize(12)).OnClick(func() {
										st.ShowCandidates = !st.ShowCandidates
										v.bump(v.signals().workspaceEditorRev)
									})
									if st.Status.EligibleCount > 0 {
										cleanBtn := control(6).Key("wt-clean-now").Style(style.Height(26), style.Padding(0, 10, 0, 10), style.Radius(6), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center)).
											Disabled(st.ActionBusy).Label("立即清理")
										cleanBtn.Children(func() {
											n.Text("立即清理").Style(style.FontSize(12), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true))
										})
										cleanBtn.OnClick(func() {
											v.triggerWorkspaceWorktreeCleanup(e)
										})
									}
								})
							})
							if st.ShowCandidates {
								n.Column().Key("wt-cand-list").Style(
									style.Width(style.Fill),
									style.Padding(8, 12),
									style.Radius(8),
									style.Background(style.Palette.Surface),
									style.Gap(6),
									style.Overflow(style.Clip),
									disclosureStyle(180*time.Millisecond),
								).Children(func() {
									for _, cand := range st.Status.Candidates {
										name := cand.Branch
										if name == "" {
											name = filepath.Base(cand.Path)
										}
										statusText := "可安全清理"
										statusColor := okColor
										if !cand.Eligible {
											statusText = cand.SkipReason
											statusColor = style.Palette.TextMuted
										}
										n.Row().Key("wt-c:"+cand.Path).Style(style.Width(style.Fill), style.MinHeight(24), style.Gap(10), style.Align(style.Center)).Children(func() {
											n.Text(name).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
											n.Text(statusText).Style(style.FontSize(11.5), style.TextColor(statusColor), style.SingleLine(true))
										})
									}
								})
							}
						}
					})
				})

				n.DynamicOn(func() uint64 { return v.signals().workspaceEditorRev.Get() }, func(_ uint64) {
					if st.Notice != "" {
						n.Text(st.Notice).Key("wt-notice").Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					}
					if st.Error != "" {
						n.Text(st.Error).Key("wt-err").Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
					}
					if e.Error != "" {
						n.Text(e.Error).Key("wt-save-err").Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
					}
				})
			})
		})

		n.Row().Key("wt-actions").Style(style.Width(style.Fill), style.Padding(10, workspaceDirectoryScrollInset, 4, 0), style.Gap(8)).Children(func() {
			ghost("取消").Key("wt-cancel").Label("取消工作区编辑").OnClick(func() {
				v.workspaceEditor = nil
				v.bump(v.signals().workspaceEditorRev)
				v.Sync()
			})
			n.Spacer().Style(style.Grow(1))
			n.PrimaryButton("保存").Key("wt-save").Label("保存工作区").Style(style.Height(28), style.FontSize(12), style.Radius(6)).
				Disabled(func() bool {
					_ = v.signals().workspaceEditorRev.Get()
					_ = v.signals().devicesRev.Get()
					return e.Busy || strings.TrimSpace(e.Workspace.Name) == "" || !v.canManage(e.Connection)
				}).OnClick(func() {
				v.saveWorkspace(e)
			})
		})
	})
}
