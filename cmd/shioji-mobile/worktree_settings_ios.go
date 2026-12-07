package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileWorktreeLoadPhase int

const (
	worktreeLoadIdle mobileWorktreeLoadPhase = iota
	worktreeLoadAttempted
	worktreeLoadReady
)

type mobileWorktreeLoadTracker struct {
	phase     mobileWorktreeLoadPhase
	epoch     string
	workspace string
}

func (t mobileWorktreeLoadTracker) needsAutoLoad(epoch, workspace string) bool {
	if t.phase == worktreeLoadReady {
		return false
	}
	return t.phase == worktreeLoadIdle || t.epoch != epoch || t.workspace != workspace
}

func (t *mobileWorktreeLoadTracker) markAttempted(epoch, workspace string) {
	t.phase = worktreeLoadAttempted
	t.epoch = epoch
	t.workspace = workspace
}

func (t *mobileWorktreeLoadTracker) markReady() {
	t.phase = worktreeLoadReady
}

func (t *mobileWorktreeLoadTracker) reset() {
	*t = mobileWorktreeLoadTracker{}
}

type mobileWorktreeState struct {
	load             mobileWorktreeLoadTracker
	prewarmPathsText string
	showScriptDetail bool
	showCandidates   bool
	status           protocol.WorktreeStatusResult
	notice           string
	req              mobileRequest
}

func ensureMobileWorktreePolicy(ws *domain.Workspace, st *mobileWorktreeState) *domain.WorktreePolicy {
	if ws.Worktree == nil {
		ws.Worktree = &domain.WorktreePolicy{
			IdleDays:      14,
			RequireMerged: true,
		}
	}
	if ws.Worktree.IdleDays <= 0 {
		ws.Worktree.IdleDays = 14
	}
	if st.prewarmPathsText == "" && len(ws.Worktree.PrewarmPaths) > 0 {
		st.prewarmPathsText = strings.Join(ws.Worktree.PrewarmPaths, ", ")
	}
	return ws.Worktree
}

func parseMobilePrewarmPaths(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (a *mobileApp) refreshMobileWorktreeStatus(w *mygo.Window, ws *domain.Workspace, st *mobileWorktreeState) {
	if st.req.busy || ws.ID == "" {
		return
	}
	if a.preview {
		st.load.markReady()
		st.status = protocol.WorktreeStatusResult{
			Exists:        true,
			ConfigPath:    ".shioji/worktree.json",
			SHA256:        "9a4f31e2c8b70d12a98b",
			Trusted:       true,
			Prewarm:       []string{"node_modules", ".venv"},
			OnCreate:      []string{"pnpm install --frozen-lockfile"},
			OnCleanup:     []string{"rm -rf .tmp-cache"},
			EligibleCount: 1,
			Candidates: []protocol.WorktreeCleanupCandidate{
				{Path: "/Users/shinya/.shioji-wt/fix-scroll", Branch: "fix/scroll-anchor", Clean: true, Merged: true, IdleDays: 19, Eligible: true},
				{Path: "/Users/shinya/.shioji-wt/feat-ios", Branch: "feat/ios-verify", Clean: false, Merged: false, IdleDays: 2, Eligible: false, SkipReason: "有未提交改动"},
			},
		}
		return
	}
	if !a.model.Connected || a.model.WorkerMinor < protocol.WorktreeAutomationMinor {
		return
	}
	a.pageJob(w, &st.req, "workspace.worktree-status", protocol.WorktreeStatusRequest{WorkspaceID: ws.ID}, decodePage(func(res protocol.WorktreeStatusResult) error {
		st.load.markReady()
		st.status = res
		return nil
	}))
	if st.req.busy || st.req.err != "" {
		st.load.markAttempted(a.model.ConnectionEpoch, ws.ID)
	}
}

func (a *mobileApp) setMobileWorktreeTrust(w *mygo.Window, ws *domain.Workspace, st *mobileWorktreeState, revoke bool) {
	if st.req.busy || ws.ID == "" {
		return
	}
	if a.preview {
		st.status.Trusted = !revoke
		if revoke {
			st.notice = "已撤销仓库脚本授权"
		} else {
			st.notice = "已允许运行当前仓库脚本"
		}
		return
	}
	st.notice = ""
	a.pageJob(w, &st.req, "workspace.worktree-trust", protocol.WorktreeTrustRequest{
		WorkspaceID: ws.ID,
		SHA256:      st.status.SHA256,
		Revoke:      revoke,
	}, decodePage(func(updated domain.Workspace) error {
		ws.Revision = updated.Revision
		st.status.Trusted = !revoke
		if revoke {
			st.notice = "已撤销仓库脚本授权"
		} else {
			st.notice = "已允许运行当前仓库脚本"
		}
		return nil
	}))
}

func (a *mobileApp) triggerMobileWorktreeCleanup(w *mygo.Window, ws *domain.Workspace, st *mobileWorktreeState) {
	if st.req.busy || ws.ID == "" {
		return
	}
	if a.preview {
		st.notice = "已清理 1 个 Worktree，保留 1 个"
		st.status.EligibleCount = 0
		st.status.Candidates = st.status.Candidates[1:]
		return
	}
	reqMerged := ws.Worktree == nil || ws.Worktree.RequireMerged
	st.notice = ""
	a.pageJob(w, &st.req, "workspace.worktree-cleanup", protocol.WorktreeCleanupRequest{
		WorkspaceID:   ws.ID,
		RequireMerged: &reqMerged,
	}, decodePage(func(res protocol.WorktreeCleanupResult) error {
		st.notice = fmt.Sprintf("已清理 %d 个 Worktree，保留 %d 个", len(res.Removed), len(res.Skipped))
		a.refreshMobileWorktreeStatus(w, ws, st)
		return nil
	}))
}

// mobileWorkspaceWorktreeTab renders the 2-section borderless Worktree
// automation settings tab ("创建时" / "清理") inside mobile Workspace Settings.
func (a *mobileApp) mobileWorkspaceWorktreeTab(c *ui.Context, w *mygo.Window, ws *domain.Workspace, st *mobileWorktreeState, busy bool) {
	policy := ensureMobileWorktreePolicy(ws, st)
	if !st.req.busy && st.load.needsAutoLoad(a.model.ConnectionEpoch, ws.ID) {
		a.refreshMobileWorktreeStatus(w, ws, st)
	}
	p := palette(c)
	okColor := ui.Hex("#16a34a")
	warnColor := ui.Hex("#b45309")
	if c.Theme().Dark {
		okColor = ui.Hex("#4ade80")
		warnColor = ui.Hex("#fbbf24")
	}

	mobilePageBody(c, func() {
		// Section 1: 创建时
		ui.Row(c.Key("mwt-sec1-head")).FillWidth().AlignItems(ui.Center).Padding(4, 0, 2, 0).Children(func() {
			oneLine(c, "创建时", 14, p.ink).FontWeight(600).Grow(1)
			action(c.Key("mwt-refresh"), "刷新", func() {
				st.load.reset()
				a.refreshMobileWorktreeStatus(w, ws, st)
			}).PaddingX(6).Disabled(st.req.busy)
		})

		// 1a. Initialization commands (.shioji/worktree.json)
		ui.Row(c.Key("mwt-script-row")).FillWidth().Wrap().MinHeight(44).Gap(8).AlignItems(ui.Center).Children(func() {
			oneLine(c, "初始化命令", 15, p.ink).Grow(1).MinWidth(0)
			if !st.status.Exists {
				oneLine(c, "未配置", 13, p.secondary)
			} else if st.status.ParseError != "" {
				oneLine(c, "配置无效", 13, p.warning)
			} else if st.status.Trusted {
				oneLine(c, "已允许运行", 13, okColor).Shrink(0)
				lbl := "查看"
				if st.showScriptDetail {
					lbl = "收起"
				}
				action(c.Key("mwt-toggle-cmd"), lbl, func() { st.showScriptDetail = !st.showScriptDetail }).PaddingX(6)
				action(c.Key("mwt-revoke"), "撤销", func() { a.setMobileWorktreeTrust(w, ws, st, true) }).PaddingX(6).Disabled(st.req.busy)
			} else {
				oneLine(c, "等待确认", 13, warnColor).Shrink(0)
				action(c.Key("mwt-allow"), "允许运行", func() { a.setMobileWorktreeTrust(w, ws, st, false) }).PaddingX(8).Disabled(st.req.busy)
			}
		})

		showScriptCard := st.status.Exists && (st.showScriptDetail || !st.status.Trusted || st.status.ParseError != "")
		mobileDisclosureBody(c.Key("mwt-script-disclosure"), showScriptCard, func(c *ui.Context) {
			ui.Column(c.Key("mwt-script-card")).FillWidth().Padding(10, 12).Radius(10).Background(p.panel).Gap(6).Children(func() {
				if st.status.ParseError != "" {
					label(c, st.status.ParseError, 12.5, p.warning)
				} else {
					if len(st.status.OnCreate) > 0 {
						ui.Row(c.Key("mwt-c")).FillWidth().Gap(8).AlignItems(ui.Baseline).Children(func() {
							oneLine(c, "新建后", 11.5, p.secondary).Width(42).Shrink(0)
							label(c, strings.Join(st.status.OnCreate, " && "), 12, p.ink).Font("monospace").Grow(1).MinWidth(0)
						})
					}
					if len(st.status.OnCleanup) > 0 {
						ui.Row(c.Key("mwt-cl")).FillWidth().Gap(8).AlignItems(ui.Baseline).Children(func() {
							oneLine(c, "清理前", 11.5, p.secondary).Width(42).Shrink(0)
							label(c, strings.Join(st.status.OnCleanup, " && "), 12, p.ink).Font("monospace").Grow(1).MinWidth(0)
						})
					}
					shortHash := st.status.SHA256
					if len(shortHash) > 12 {
						shortHash = shortHash[:12] + "…"
					}
					oneLine(c, fmt.Sprintf(".shioji/worktree.json · sha256:%s", shortHash), 11, p.secondary)
				}
			})
		})

		// 1b. Copy dependency directories (APFS CoW)
		ui.Column(c.Key("mwt-paths")).FillWidth().Padding(6, 0, 4, 0).Gap(6).Children(func() {
			oneLine(c, "复制依赖目录", 15, p.ink)
			ui.TextInputBase(c.Key("mwt-paths-in"), &st.prewarmPathsText).
				Placeholder("node_modules, .venv（留空跳过）").Font("monospace").FontSize(13.5*c.Preferences().TextScale).
				TextColor(p.ink).PlaceholderColor(p.secondary).Background(p.inset).Radius(10).
				MinHeight(mobileTapSize(c)).Padding(9, 12).FillWidth().Disabled(busy).Label("复制依赖目录")
			parsed := parseMobilePrewarmPaths(st.prewarmPathsText)
			policy.PrewarmPaths = parsed
			policy.PrewarmEnabled = len(parsed) > 0
		})

		// Section 2: 清理
		ui.Spacer(c).Height(12)
		oneLine(c, "清理", 14, p.ink).FontWeight(600).Padding(4, 0, 2, 0)

		mobileToggle(c, "自动清理闲置 Worktree", &policy.AutoCleanup, nil).Disabled(busy)
		mobileDisclosureBody(c.Key("mwt-auto-cleanup-disclosure"), policy.AutoCleanup, func(c *ui.Context) {
			ui.Column(c.Key("mwt-auto-cleanup-body")).FillWidth().Children(func() {
				ui.Row(c.Key("mwt-days-row")).FillWidth().Padding(4, 0, 6, 0).Gap(8).AlignItems(ui.Center).Children(func() {
					oneLine(c, "闲置天数", 14, p.secondary).Grow(1)
					dayChoices := []int{7, 14, 30}
					activeIdx := float32(1)
					for i, d := range dayChoices {
						if policy.IdleDays == d {
							activeIdx = float32(i)
							break
						}
					}
					reduced := c.Preferences().ReduceMotion
					pct := 100 / float32(len(dayChoices))
					seg := ui.Box(c.Key("mwt-days-seg")).MinWidth(186).MinHeight(mobileTapSize(c)).
						Radius(12).Background(p.panel).Border(1, p.line).Clip().Shrink(0)
					target := activeIdx * pct
					var pos float32
					if reduced {
						seg.Jump("mwt-days-thumb", target)
						pos = target
					} else {
						pos = seg.AnimateTo("mwt-days-thumb", target, ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut})
					}
					seg.Children(func() {
						ui.Row(c).FillWidth().MinHeight(mobileTapSize(c)).Padding(3).Children(func() {
							ui.Box(c.Key("mwt-days-pill")).Absolute().LeftPercent(pos).Top(3).Bottom(3).
								WidthPercent(pct).Radius(9).ZIndex(-1).Background(p.selected).PassThrough()
							for _, days := range dayChoices {
								days := days
								active := policy.IdleDays == days
								fg, weight := p.secondary, 400
								if active {
									fg, weight = p.ink, 600
								}
								mobileButton(c.Key(fmt.Sprintf("mwt-d-%d", days)), fmt.Sprintf("%d 天", days), func() {
									policy.IdleDays = days
								}).Grow(1).Basis(0).MinWidth(0).MinHeight(mobileTapSize(c) - 6).PaddingX(8).Radius(9).
									Role(ui.RoleTab).AccessSelected(active).Disabled(busy).
									AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									oneLine(c, fmt.Sprintf("%d 天", days), 12.5, fg).FontWeight(weight).PassThrough()
								})
							}
						})
					})
				})
				label(c.Key("mwt-clean-hint"), "仅清理已合并且无未提交改动的自建 Worktree，正在运行的会话不受影响。", captionTextSize, p.secondary).Padding(0, 0, 6, 0)
			})
		})

		if len(st.status.Candidates) > 0 {
			summary := fmt.Sprintf("可清理 %d 个（共 %d 个）", st.status.EligibleCount, len(st.status.Candidates))
			ui.Row(c.Key("mwt-cand-row")).FillWidth().MinHeight(44).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					oneLine(c, "可清理的旧 Worktree", 15, p.ink)
					oneLine(c, summary, captionTextSize, p.secondary)
				})
				lbl := "查看"
				if st.showCandidates {
					lbl = "收起"
				}
				action(c.Key("mwt-cand-toggle"), lbl, func() { st.showCandidates = !st.showCandidates }).PaddingX(6).MinHeight(32)
				if st.status.EligibleCount > 0 {
					action(c.Key("mwt-clean-now"), "立即清理", func() {
						a.triggerMobileWorktreeCleanup(w, ws, st)
					}).PaddingX(6).MinHeight(32).Disabled(st.req.busy)
				}
			})
			mobileDisclosureBody(c.Key("mwt-cand-disclosure"), st.showCandidates, func(c *ui.Context) {
				ui.Column(c.Key("mwt-cand-list")).FillWidth().Padding(8, 12).Radius(10).Background(p.panel).Gap(8).Children(func() {
					for _, cand := range st.status.Candidates {
						name := cand.Branch
						if name == "" {
							name = filepath.Base(cand.Path)
						}
						statusText, statusColor := "可安全清理", okColor
						if !cand.Eligible {
							statusText, statusColor = cand.SkipReason, p.secondary
						}
						ui.Row(c.Key("mwt-c:" + cand.Path)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							oneLine(c, name, 12.5, p.ink).Font("monospace").Grow(1).MinWidth(0).Ellipsis("…")
							oneLine(c, statusText, 11.5, statusColor)
						})
					}
				})
			})
		}

		if st.notice != "" {
			label(c.Key("mwt-notice"), st.notice, captionTextSize, p.secondary).Padding(8, 0)
		}
		if st.req.err != "" {
			label(c.Key("mwt-err"), st.req.err, captionTextSize, p.warning).Padding(6, 0)
		}
	})
}
