//go:build ios || android

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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
	rev              *ui.Signal[uint64]
}

func (st *mobileWorktreeState) signal() *ui.Signal[uint64] {
	if st.rev == nil {
		st.rev = ui.NewSignal(uint64(0))
	}
	return st.rev
}

func (st *mobileWorktreeState) bump() {
	if st != nil && st.rev != nil {
		st.rev.Set(st.rev.Peek() + 1)
	}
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
		st.bump()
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
		st.bump()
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
		st.bump()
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
		st.bump()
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
		st.bump()
		return nil
	}))
}

// mobileWorkspaceWorktreeTab renders the 2-section borderless Worktree
// automation settings tab ("创建时" / "清理") inside mobile Workspace Settings.
func (a *mobileApp) mobileWorkspaceWorktreeTab(w *mygo.Window, ws *domain.Workspace, st *mobileWorktreeState, busy bool) {
	policy := ensureMobileWorktreePolicy(ws, st)
	if !st.req.busy && st.load.needsAutoLoad(a.model.ConnectionEpoch, ws.ID) {
		a.refreshMobileWorktreeStatus(w, ws, st)
	}
	okColor := style.LightDark(style.Hex("#16a34a"), style.Hex("#4ade80"))
	warnColor := style.LightDark(style.Hex("#b45309"), style.Hex("#fbbf24"))

	prewarmSig := ui.NewSignal(st.prewarmPathsText)
	ui.Watch(prewarmSig.Get, func(next, _ string) {
		st.prewarmPathsText = next
		parsed := parseMobilePrewarmPaths(next)
		policy.PrewarmPaths = parsed
		policy.PrewarmEnabled = len(parsed) > 0
	})
	autoCleanupSig := ui.NewSignal(policy.AutoCleanup)
	ui.Watch(autoCleanupSig.Get, func(next, _ bool) { policy.AutoCleanup = next })
	idleDaysSig := ui.NewSignal(policy.IdleDays)
	ui.Watch(idleDaysSig.Get, func(next, _ int) { policy.IdleDays = next })
	showScriptSig := ui.NewSignal(st.showScriptDetail)
	ui.Watch(showScriptSig.Get, func(next, _ bool) { st.showScriptDetail = next })
	showCandSig := ui.NewSignal(st.showCandidates)
	ui.Watch(showCandSig.Get, func(next, _ bool) { st.showCandidates = next })

	mobilePageBody(func() {
		// Section 1: 创建时
		ui.Row().Key("mwt-sec1-head").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(4, 0, 2, 0)).Children(func() {
			oneLine("创建时", 14, mobilePalette.ink).Style(style.FontWeight(600), style.Grow(1))
			action("刷新", func() {
				st.load.reset()
				a.refreshMobileWorktreeStatus(w, ws, st)
			}).Key("mwt-refresh").Style(style.Padding(0, 6, 0, 6)).Disabled(func() bool { st.req.signal().Get(); return st.req.busy })
		})

		// 1a. Initialization commands (.shioji/worktree.json)
		ui.Dynamic(func() {
			_ = st.signal().Get()
			_ = st.req.signal().Get()
			_ = showScriptSig.Get()
			ui.Row().Key("mwt-script-row").Style(style.Width(style.Fill), style.Wrap(true), style.MinHeight(44), style.Gap(8), style.Align(style.Center)).Children(func() {
				oneLine("初始化命令", 15, mobilePalette.ink).Style(style.Grow(1), style.MinWidth(0))
				if !st.status.Exists {
					oneLine("未配置", 13, mobilePalette.secondary)
				} else if st.status.ParseError != "" {
					oneLine("配置无效", 13, mobilePalette.warning)
				} else if st.status.Trusted {
					oneLine("已允许运行", 13, okColor).Style(style.NoShrink(true))
					lbl := "查看"
					if showScriptSig.Peek() {
						lbl = "收起"
					}
					action(lbl, func() { showScriptSig.Set(!showScriptSig.Peek()) }).Key("mwt-script-toggle").Style(style.Padding(0, 6, 0, 6))
					action("撤销", func() { a.setMobileWorktreeTrust(w, ws, st, true) }).Key("mwt-script-revoke").Style(style.Padding(0, 6, 0, 6)).Disabled(st.req.busy)
				} else {
					oneLine("等待确认", 13, warnColor).Style(style.NoShrink(true))
					action("允许运行", func() { a.setMobileWorktreeTrust(w, ws, st, false) }).Key("mwt-script-trust").Style(style.Padding(0, 8, 0, 8)).Disabled(st.req.busy)
				}
			})
		})

		mobileDisclosureBody(func() bool {
			_ = st.signal().Get()
			return st.status.Exists && (showScriptSig.Get() || !st.status.Trusted || st.status.ParseError != "")
		}, func() {
			ui.Dynamic(func() {
				_ = st.signal().Get()
				ui.Column().Key("mwt-script-card").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(10), style.Background(mobilePalette.panel), style.Gap(6)).Children(func() {
					if st.status.ParseError != "" {
						label(st.status.ParseError, 12.5, mobilePalette.warning)
					} else {
						if len(st.status.OnCreate) > 0 {
							ui.Row().Key("mwt-c").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
								oneLine("新建后", 11.5, mobilePalette.secondary).Style(style.Width(42), style.NoShrink(true))
								label(strings.Join(st.status.OnCreate, " && "), 12, mobilePalette.ink).Style(style.Font("monospace"), style.Grow(1), style.MinWidth(0))
							})
						}
						if len(st.status.OnCleanup) > 0 {
							ui.Row().Key("mwt-cl").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
								oneLine("清理前", 11.5, mobilePalette.secondary).Style(style.Width(42), style.NoShrink(true))
								label(strings.Join(st.status.OnCleanup, " && "), 12, mobilePalette.ink).Style(style.Font("monospace"), style.Grow(1), style.MinWidth(0))
							})
						}
						shortHash := st.status.SHA256
						if len(shortHash) > 12 {
							shortHash = shortHash[:12] + "…"
						}
						oneLine(fmt.Sprintf(".shioji/worktree.json · sha256:%s", shortHash), 11, mobilePalette.secondary)
					}
				})
			})
		})

		// 1b. Copy dependency directories (APFS CoW)
		ui.Column().Key("mwt-paths").Style(style.Width(style.Fill), style.Padding(6, 0, 4, 0), style.Gap(6)).Children(func() {
			oneLine("复制依赖目录", 15, mobilePalette.ink)
			ui.TextInputBase(prewarmSig).
				Placeholder("node_modules, .venv（留空跳过）").Key("mwt-paths-in").
				Style(style.Font("monospace"), style.FontSize(mobileScaledSize(13.5)), style.TextColor(mobilePalette.ink), style.PlaceholderColor(mobilePalette.secondary), style.Background(mobilePalette.inset), style.Radius(10), style.MinHeight(mobileTapSize()), style.Padding(9, 12), style.Width(style.Fill)).Disabled(busy).Label("复制依赖目录")
		})

		// Section 2: 清理
		ui.Spacer().Style(style.Height(12))
		oneLine("清理", 14, mobilePalette.ink).Style(style.FontWeight(600), style.Padding(4, 0, 2, 0))

		mobileToggle("自动清理闲置 Worktree", autoCleanupSig, nil).Disabled(busy)
		mobileDisclosureBody(autoCleanupSig.Get, func() {
			ui.Column().Key("mwt-auto-cleanup-body").Style(style.Width(style.Fill)).Children(func() {
				ui.Row().Key("mwt-days-row").Style(style.Width(style.Fill), style.Padding(4, 0, 6, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
					oneLine("闲置天数", 14, mobilePalette.secondary).Style(style.Grow(1))
					dayChoices := []int{7, 14, 30}
					pct := 100 / float32(len(dayChoices))
					leftPct := ui.AnimateTo(func() float32 {
						cur := idleDaysSig.Get()
						idx := float32(1)
						for i, d := range dayChoices {
							if cur == d {
								idx = float32(i)
								break
							}
						}
						return idx * pct
					}, ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut})
					ui.Box().Key("mwt-days-seg").Style(style.MinWidth(186), style.MinHeight(mobileTapSize()), style.Radius(12), style.Background(mobilePalette.panel), style.BorderWidth(1), style.BorderColor(mobilePalette.line), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.MinHeight(mobileTapSize()), style.Padding(3)).Children(func() {
							ui.Box().Key("mwt-days-pill").Style(
								style.Position(style.Absolute),
								style.Left(func() style.Length { return style.Percent(leftPct.Get()) }),
								style.Top(3), style.Bottom(3),
								style.Width(style.Percent(pct)),
								style.Radius(9), style.ZIndex(-1),
								style.Background(mobilePalette.selected),
							).PassThrough(true)
							for _, days := range dayChoices {
								days := days
								isActive := func() bool { return idleDaysSig.Get() == days }
								mobileButton(fmt.Sprintf("%d 天", days), func() {
									idleDaysSig.Set(days)
								}).Key(fmt.Sprintf("mwt-day-%d", days)).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(mobileTapSize()-6), style.Padding(0, 8, 0, 8), style.Radius(9), style.Align(style.Center), style.Justify(style.Center)).Role(ui.RoleTab).AccessSelected(isActive).Disabled(busy).
									Children(func() {
										oneLine(fmt.Sprintf("%d 天", days), 12.5, mobilePalette.secondary).Style(
											style.TextColor(func() style.Color {
												if isActive() {
													return mobilePalette.ink
												}
												return mobilePalette.secondary
											}),
											style.FontWeight(func() style.Weight {
												if isActive() {
													return 600
												}
												return 400
											}),
										).PassThrough(true)
									})
							}
						})
					})
				})
				label("仅清理已合并且无未提交改动的自建 Worktree，正在运行的会话不受影响。", captionTextSize, mobilePalette.secondary).Style(style.Padding(0, 0, 6, 0))
			})
		})

		ui.Dynamic(func() {
			_ = st.signal().Get()
			_ = st.req.signal().Get()
			if len(st.status.Candidates) > 0 {
				summary := fmt.Sprintf("可清理 %d 个（共 %d 个）", st.status.EligibleCount, len(st.status.Candidates))
				ui.Row().Key("mwt-cand-row").Style(style.Width(style.Fill), style.MinHeight(44), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						oneLine("可清理的旧 Worktree", 15, mobilePalette.ink)
						oneLine(summary, captionTextSize, mobilePalette.secondary)
					})
					ui.Dynamic(func() {
						lbl := "查看"
						if showCandSig.Get() {
							lbl = "收起"
						}
						action(lbl, func() { showCandSig.Set(!showCandSig.Peek()) }).Key("mwt-cand-toggle").Style(style.Padding(0, 6, 0, 6), style.MinHeight(32))
					})
					if st.status.EligibleCount > 0 {
						action("立即清理", func() {
							a.triggerMobileWorktreeCleanup(w, ws, st)
						}).Key("mwt-cand-clean").Style(style.Padding(0, 6, 0, 6), style.MinHeight(32)).Disabled(st.req.busy)
					}
				})
				mobileDisclosureBody(showCandSig.Get, func() {
					ui.Column().Key("mwt-cand-list").Style(style.Width(style.Fill), style.Padding(8, 12), style.Radius(10), style.Background(mobilePalette.panel), style.Gap(8)).Children(func() {
						for _, cand := range st.status.Candidates {
							name := cand.Branch
							if name == "" {
								name = filepath.Base(cand.Path)
							}
							statusText, statusColor := "可安全清理", okColor
							if !cand.Eligible {
								statusText, statusColor = cand.SkipReason, mobilePalette.secondary
							}
							ui.Row().Key("mwt-c:"+cand.Path).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								oneLine(name, 12.5, mobilePalette.ink).Style(style.Font("monospace"), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"))
								oneLine(statusText, 11.5, statusColor)
							})
						}
					})
				})
			}
			if st.notice != "" {
				label(st.notice, captionTextSize, mobilePalette.secondary).Style(style.Padding(8, 0))
			}
			if st.req.err != "" {
				label(st.req.err, captionTextSize, mobilePalette.warning).Style(style.Padding(6, 0))
			}
		})
	})
}
