package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
		return
	}
	wsID := e.Workspace.ID
	st := e.Worktree
	st.Loading = true
	st.Error = ""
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
				return
			}
			st.Status = res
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
		return
	}
	wsID := e.Workspace.ID
	digest := e.Worktree.Status.SHA256
	st := e.Worktree
	st.ActionBusy = true
	st.Error = ""
	st.Notice = ""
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
		return
	}
	wsID := e.Workspace.ID
	reqMerged := e.Workspace.Worktree == nil || e.Workspace.Worktree.RequireMerged
	st := e.Worktree
	st.ActionBusy = true
	st.Error = ""
	st.Notice = ""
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
				return
			}
			st.Notice = fmt.Sprintf("已清理 %d 个 Worktree，保留 %d 个", len(res.Removed), len(res.Skipped))
			if len(res.Errors) > 0 {
				st.Error = strings.Join(res.Errors, "；")
			}
			v.refreshWorkspaceWorktreeStatus(e)
		}
	})
}

// workspaceWorktreeTab renders the dedicated Worktree tab inside Workspace
// Settings, aligned with Workspace Settings' borderless spacing style (no
// per-row hairlines) and organized into two timing sections ("创建时" / "清理").
func (v *View) workspaceWorktreeTab(c *n.Context, t *n.Theme, e *workspaceEditor) {
	policy := v.ensureWorkspaceWorktreePolicy(e)
	st := e.Worktree
	if !st.Loaded && !st.Loading {
		v.refreshWorkspaceWorktreeStatus(e)
	}

	okColor := n.Hex("#16a34a")
	warnColor := n.Hex("#b45309")
	if t.Dark {
		okColor = n.Hex("#4ade80")
		warnColor = n.Hex("#fbbf24")
	}

	wtRow := func(key, label string, trailing func()) {
		n.Row(c.Key(key)).FillWidth().MinHeight(36).Gap(16).AlignItems(n.Center).Children(func() {
			n.Text(c, label).FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine).TextColor(t.Text).Grow(1).MinWidth(0)
			trailing()
		})
	}

	n.Column(c.Key("workspace-worktree-tab")).Fill().Children(func() {
		n.Scroll(c.Key("workspace-worktree-scroll")).AlignSelf(n.Stretch).Grow(1).MinHeight(0).Children(func() {
			n.Column(c.Key("workspace-worktree-body")).FillWidth().Padding(8, workspaceDirectoryScrollInset, 12, 0).Gap(22).Children(func() {
				// Section 1: 创建时
				n.Column(c.Key("wt-sec-create")).FillWidth().Gap(8).Children(func() {
					n.Row(c.Key("wt-sec-create-head")).FillWidth().AlignItems(n.Center).Children(func() {
						n.Text(c, "创建时").FontSize(13).FontWeight(500).TextColor(t.Text)
						n.Spacer(c).Grow(1)
						if ghost(c.Key("wt-refresh"), "刷新").Height(24).FontSize(11.5).Disabled(st.Loading || st.ActionBusy).Clicked() {
							v.refreshWorkspaceWorktreeStatus(e)
						}
					})

					// 1a. Initialization commands (.shioji/worktree.json)
					wtRow("wt-row-script", "初始化命令", func() {
						if !st.Status.Exists {
							n.Text(c, "未配置 .shioji/worktree.json").FontSize(12).TextColor(t.TextMuted)
							return
						}
						n.Row(c.Key("wt-script-ctrl")).Gap(8).AlignItems(n.Center).Children(func() {
							if st.Status.ParseError != "" {
								n.Text(c, "配置无效").FontSize(12).TextColor(t.Danger)
							} else if st.Status.Trusted {
								n.Text(c, "已允许运行").FontSize(12).TextColor(okColor)
							} else {
								n.Text(c, "等待确认").FontSize(12).TextColor(warnColor)
							}
							if st.Status.Trusted && st.Status.ParseError == "" {
								detailLabel := "查看命令"
								if st.ShowScriptDetail {
									detailLabel = "收起"
								}
								if ghost(c.Key("wt-toggle-script"), detailLabel).Height(26).FontSize(12).Clicked() {
									st.ShowScriptDetail = !st.ShowScriptDetail
								}
							}
							if st.Status.ParseError == "" {
								if st.Status.Trusted {
									if ghost(c.Key("wt-revoke"), "撤销授权").Height(26).FontSize(12).Disabled(st.ActionBusy).Clicked() {
										v.setWorkspaceWorktreeTrust(e, true)
									}
								} else {
									btn := controlFeedback(c, n.ButtonBase(c.Key("wt-approve")).Height(26).Padding(0, 10).Radius(6).Background(t.Text).AlignItems(n.Center).Justify(n.Center).Disabled(st.ActionBusy).Label("允许运行"), 6, true)
									btn.Children(func() {
										n.Text(c, "允许运行").FontSize(12).FontWeight(500).TextColor(t.Background).SingleLine()
									})
									if btn.Clicked() {
										v.setWorkspaceWorktreeTrust(e, false)
									}
								}
							}
						})
					})

					if st.Status.Exists && (st.ShowScriptDetail || !st.Status.Trusted || st.Status.ParseError != "") {
						n.Column(c.Key("wt-script-detail")).FillWidth().Padding(10, 12).Radius(8).Background(t.Surface).Gap(6).Clip().
							Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
							if st.Status.ParseError != "" {
								n.Text(c, st.Status.ParseError).FontSize(12).TextColor(t.Danger)
							} else {
								if len(st.Status.OnCreate) > 0 {
									n.Row(c.Key("wt-cmd-create")).FillWidth().Gap(10).AlignItems(n.Baseline).Children(func() {
										n.Text(c, "新建后").Width(44).FontSize(11.5).TextColor(t.TextMuted).Shrink(0)
										n.Text(c, strings.Join(st.Status.OnCreate, " && ")).Font("monospace").FontSize(11.5).TextColor(t.Text).Grow(1).MinWidth(0)
									})
								}
								if len(st.Status.OnCleanup) > 0 {
									n.Row(c.Key("wt-cmd-cleanup")).FillWidth().Gap(10).AlignItems(n.Baseline).Children(func() {
										n.Text(c, "清理前").Width(44).FontSize(11.5).TextColor(t.TextMuted).Shrink(0)
										n.Text(c, strings.Join(st.Status.OnCleanup, " && ")).Font("monospace").FontSize(11.5).TextColor(t.Text).Grow(1).MinWidth(0)
									})
								}
								shortHash := st.Status.SHA256
								if len(shortHash) > 12 {
									shortHash = shortHash[:12] + "…"
								}
								n.Text(c, fmt.Sprintf(".shioji/worktree.json · sha256:%s（文件内容变动后需重新确认）", shortHash)).FontSize(11).TextColor(t.TextMuted)
							}
						})
					}

					// 1b. Copy dependency directories
					wtRow("wt-row-paths", "复制依赖目录", func() {
						configurationTextField(c.Key("wt-prewarm-paths"), &st.PrewarmPathsText).
							Width(240).Height(28).Font("monospace").FontSize(12).
							Placeholder("node_modules, .venv（留空跳过）").Label("复制依赖目录").
							Tooltip("新建 Worktree 时使用 APFS 写时复制克隆所填目录，不占用双倍磁盘空间").
							Disabled(e.Busy)
						parsed := parsePrewarmPathsText(st.PrewarmPathsText)
						policy.PrewarmPaths = parsed
						policy.PrewarmEnabled = len(parsed) > 0
					})
				})

				// Section 2: 清理
				n.Column(c.Key("wt-sec-cleanup")).FillWidth().Gap(8).Children(func() {
					n.Text(c, "清理").FontSize(13).FontWeight(500).TextColor(t.Text)

					// 2a. Auto-cleanup switch + inline idle days selector
					n.Column(c.Key("wt-clean-group")).FillWidth().Gap(2).Children(func() {
						wtRow("wt-row-autoclean", "自动清理闲置 Worktree", func() {
							n.Row(c.Key("wt-clean-ctrl")).Gap(10).AlignItems(n.Center).Children(func() {
								if policy.AutoCleanup {
									dayChoices := []int{7, 14, 30}
									activeIdx := float32(1)
									for i, d := range dayChoices {
										if policy.IdleDays == d {
											activeIdx = float32(i)
											break
										}
									}
									const itemW, segPad, segH, borderW = float32(44), float32(2), float32(26), float32(1)
									seg := n.Box(c.Key("wt-idle-seg")).Width(itemW*float32(len(dayChoices))+segPad*2+borderW*2).Height(segH+borderW*2).
										Radius(7).Background(t.Surface).Border(borderW, t.Border).Clip().Shrink(0).
										Transition(fadeMotion(c, 150*time.Millisecond))
									pos := seg.AnimateTo("wt-days-thumb", activeIdx, motionAnimation(c, 220*time.Millisecond))
									seg.Children(func() {
										n.Box(c.Key("wt-days-pill")).Absolute().Left(segPad + pos*itemW).Top(segPad).
											Width(itemW).Height(segH - segPad*2).Radius(5).ZIndex(-1).
											Background(raised(t)).Border(0.5, t.Border).PassThrough()
										n.Row(c).Fill().Padding(segPad).AlignItems(n.Center).Children(func() {
											for _, days := range dayChoices {
												days := days
												active := policy.IdleDays == days
												txt := t.TextMuted
												weight := 400
												if active {
													txt = t.Text
													weight = 500
												}
												btn := control(c.Key(fmt.Sprintf("wt-days-%d", days)), 5).
													Width(itemW).FillHeight().Radius(5).
													AlignItems(n.Center).Justify(n.Center).Disabled(e.Busy).Label(fmt.Sprintf("%d 天", days))
												btn.Children(func() {
													n.Text(c, fmt.Sprintf("%d 天", days)).FontSize(11.5).FontWeight(weight).TextColor(txt).SingleLine()
												})
												if btn.Clicked() {
													policy.IdleDays = days
												}
											}
										})
									})
								}
								configurationSwitch(c.Key("wt-autoclean"), &policy.AutoCleanup).
									Label("自动清理闲置 Worktree").
									Disabled(e.Busy)
							})
						})
						if policy.AutoCleanup {
							n.Column(c.Key("wt-clean-hint-wrap")).FillWidth().Clip().
								Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
								n.Text(c.Key("wt-clean-hint"), "仅清理已合并且无未提交改动的自建 Worktree，正在运行的会话不受影响。").
									FontSize(11.5).TextColor(t.TextMuted)
							})
						}
					})

					// 2b. Conditional candidates row
					if len(st.Status.Candidates) > 0 {
						summary := fmt.Sprintf("可清理 %d 个（共 %d 个）", st.Status.EligibleCount, len(st.Status.Candidates))
						wtRow("wt-row-cands", "可清理的旧 Worktree", func() {
							n.Row(c.Key("wt-cands-ctrl")).Gap(8).AlignItems(n.Center).Children(func() {
								n.Text(c, summary).FontSize(12).TextColor(t.TextMuted).SingleLine()
								toggleLabel := "查看"
								if st.ShowCandidates {
									toggleLabel = "收起"
								}
								if ghost(c.Key("wt-toggle-cands"), toggleLabel).Height(26).FontSize(12).Clicked() {
									st.ShowCandidates = !st.ShowCandidates
								}
								if st.Status.EligibleCount > 0 {
									cleanBtn := control(c.Key("wt-clean-now"), 6).Height(26).PaddingX(10).Radius(6).
										Background(t.Background).Border(1, t.Border).AlignItems(n.Center).
										Disabled(st.ActionBusy).Label("立即清理")
									cleanBtn.Children(func() {
										n.Text(c, "立即清理").FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
									})
									if cleanBtn.Clicked() {
										v.triggerWorkspaceWorktreeCleanup(e)
									}
								}
							})
						})
						if st.ShowCandidates {
							n.Column(c.Key("wt-cand-list")).FillWidth().Padding(8, 12).Radius(8).Background(t.Surface).Gap(6).Clip().
								Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
								for _, cand := range st.Status.Candidates {
									name := cand.Branch
									if name == "" {
										name = filepath.Base(cand.Path)
									}
									statusText := "可安全清理"
									statusColor := okColor
									if !cand.Eligible {
										statusText = cand.SkipReason
										statusColor = t.TextMuted
									}
									n.Row(c.Key("wt-c:"+cand.Path)).FillWidth().MinHeight(24).Gap(10).AlignItems(n.Center).Children(func() {
										n.Text(c, name).Font("monospace").FontSize(12).TextColor(t.Text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
										n.Text(c, statusText).FontSize(11.5).TextColor(statusColor).SingleLine()
									})
								}
							})
						}
					}
				})

				if st.Notice != "" {
					n.Text(c.Key("wt-notice"), st.Notice).FontSize(11.5).TextColor(t.TextMuted)
				}
				if st.Error != "" {
					n.Text(c.Key("wt-err"), st.Error).FontSize(11.5).TextColor(t.Danger)
				}
				if e.Error != "" {
					n.Text(c.Key("wt-save-err"), e.Error).FontSize(12).TextColor(t.Danger)
				}
			})
		})

		n.Row(c.Key("wt-actions")).FillWidth().Padding(10, workspaceDirectoryScrollInset, 4, 0).Gap(8).Children(func() {
			if ghost(c.Key("wt-cancel"), "取消").Label("取消工作区编辑").Clicked() {
				v.workspaceEditor = nil
			}
			n.Spacer(c).Grow(1)
			if n.PrimaryButton(c.Key("wt-save"), "保存").Label("保存工作区").Height(28).FontSize(12).Radius(6).
				Disabled(e.Busy || strings.TrimSpace(e.Workspace.Name) == "" || !v.canManage(e.Connection)).Clicked() {
				v.saveWorkspace(e)
			}
		})
	})
}
