package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// Balance the weight of the bottom stroke against the three bars.
var quickQuotaIcon = svg("M3 17h14M4 13V6M10 13V1.5M16 13V5")
var quickQuotaPickIcon = svg("M4.5 6.5h11M4.5 13.5h11M7 5v3M13 12v3")

const (
	quickQuotaMaxHeight   float32 = 310
	quickQuotaTabHeight   float32 = 28
	quickQuotaBottomInset float32 = 14
)

func (v *View) saveQuotaState() {
	root := v.splitRoot()
	if root.Saver != nil {
		root.queueState()
	}
}

func (v *View) stopQuotaTimers() {
	if v.globalSidebar == nil {
		return
	}
	if v.globalSidebar.quotaTimer != nil {
		v.globalSidebar.quotaTimer.Stop()
		v.globalSidebar.quotaTimer = nil
	}
	v.globalSidebar.quotaTimerAt = time.Time{}
}

func (v *View) windowVisibleForQuota() bool {
	if v.nativeWindow == nil {
		return true
	}
	return !v.nativeWindow.IsDestroyed() && v.nativeWindow.IsVisible() && !v.nativeWindow.IsMinimized()
}

func (v *View) quotaRefreshableTargets() []app.QuotaProfileDescriptor {
	pm := v.persistenceModel()
	prefs := pm.QuotaPanel.Normalized()
	var out []app.QuotaProfileDescriptor
	for _, target := range prefs.Targets {
		desc := pm.ResolveQuotaProfile(target)
		if desc.Connected && !desc.WorkerLegacy {
			out = append(out, desc)
		}
	}
	return out
}

func (v *View) fetchQuotaTarget(desc app.QuotaProfileDescriptor, force bool, now time.Time) bool {
	if !desc.Connected || desc.WorkerLegacy {
		return false
	}
	pm := v.persistenceModel()
	if !force {
		if st := pm.QuotaState(desc.Target); st != nil && st.Loading {
			return false
		}
	}
	pm.BeginQuotaFetch(desc.Target, now)
	target := desc.Target
	kind := desc.Kind
	sent := v.do(app.Job{
		ConnectionID: target.ConnectionID,
		Method:       "runtime.quota",
		Input:        protocol.QuotaQuery{HarnessID: target.ProfileID, Force: force},
		Apply: func(m *app.Model, body json.RawMessage, err error) {
			var res protocol.QuotaResult
			if err == nil && len(body) > 0 {
				if decErr := json.Unmarshal(body, &res); decErr != nil {
					err = decErr
				}
			}
			m.ApplyQuotaResult(target, kind, res, err, time.Now())
		},
	})
	if !sent {
		if st := pm.QuotaState(target); st != nil {
			st.Loading = false
		}
	}
	return sent
}

func (v *View) refreshAllQuotas(force bool, now time.Time) {
	targets := v.quotaRefreshableTargets()
	for _, desc := range targets {
		v.fetchQuotaTarget(desc, force, now)
	}
}

// syncQuotaScheduler runs scheduled polls and countdown refreshes strictly while
// the window is visible and the left-sidebar quota drawer is open.
func (v *View) syncQuotaScheduler() {
	c := n.Current()
	s := v.quickUI()
	pm := v.persistenceModel()
	prefs := pm.QuotaPanel.Normalized()
	if s.selected != "quota" || !v.windowVisibleForQuota() || len(prefs.Targets) == 0 {
		v.stopQuotaTimers()
		return
	}
	now := c.Now()

	// Enforce the 45s batch ceiling on any stuck in-flight fetch on the UI thread.
	for _, target := range prefs.Targets {
		st := pm.QuotaState(target)
		if st != nil && st.Loading && !st.LastAttemptAt.IsZero() && now.Sub(st.LastAttemptAt) >= app.QuotaBatchCeiling {
			desc := pm.ResolveQuotaProfile(target)
			pm.ApplyQuotaResult(target, desc.Kind, protocol.QuotaResult{}, errors.New("额度刷新超时"), now)
		}
	}

	if v.Controller != nil {
		if due := pm.DueQuotaTargets(now); len(due) > 0 {
			for _, desc := range due {
				v.fetchQuotaTarget(desc, false, now)
			}
		}
	}

	// Compute the next wakeup needed for scheduled polls, backoff expiry,
	// or batch ceiling timeout. Visible countdown strings self-tick on the GPU
	// at exact unit boundaries without rebuilding the view.
	nextDelay := 60 * time.Second
	shorten := func(d time.Duration) {
		if d < time.Second {
			d = time.Second
		}
		if d < nextDelay {
			nextDelay = d
		}
	}
	for _, target := range prefs.Targets {
		st := pm.QuotaState(target)
		if st == nil {
			continue
		}
		if st.Loading && !st.LastAttemptAt.IsZero() {
			rem := app.QuotaBatchCeiling - now.Sub(st.LastAttemptAt)
			shorten(rem)
		}
		if !st.BackoffUntil.IsZero() && st.BackoffUntil.After(now) {
			shorten(st.BackoffUntil.Sub(now))
		}
		if !st.NextRefreshAt.IsZero() && st.NextRefreshAt.After(now) {
			shorten(st.NextRefreshAt.Sub(now))
		}
	}

	targetAt := now.Add(nextDelay)
	if s.quotaTimer == nil || s.quotaTimerAt.IsZero() || targetAt.Before(s.quotaTimerAt.Add(-250*time.Millisecond)) || !s.quotaTimerAt.After(now) {
		if s.quotaTimer != nil {
			s.quotaTimer.Stop()
		}
		s.quotaTimerAt = targetAt
		s.quotaTimer = time.AfterFunc(nextDelay, func() {
			v.post(func() {
				v.bump(v.signals().quotaRev)
			})
		})
	}
}

func (v *View) trackQuickQuotaHeight(content n.Element, precedingHeight float32) {
	s := v.quickUI()
	sig := v.signals()
	// Measure the natural content inside the scrollport. The quick panel owns
	// the height animation and caps the viewport when the content is taller.
	content.Style(style.Shrink(0)).DrawOver(func(_ *n.Painter, bounds n.Rect) {
		height := quickPanelHeaderHeight + precedingHeight + bounds.H
		if s.selected == "quota" && s.quotaHeight != height {
			s.quotaHeight = height
			v.bump(sig.quotaRev, sig.sidebarRev)
		}
	})
}

func (v *View) quickQuotaHeadingStatusInfo() (loading bool, latest time.Time) {
	pm := v.persistenceModel()
	prefs := pm.QuotaPanel.Normalized()
	if len(prefs.Targets) == 0 {
		return false, time.Time{}
	}
	for _, target := range prefs.Targets {
		st := pm.QuotaState(target)
		if st == nil {
			continue
		}
		if st.Loading {
			loading = true
		}
		if st.LastSuccessAt.After(latest) {
			latest = st.LastSuccessAt
		}
	}
	return loading, latest
}

func (v *View) quickQuotaHeadingStatus(now time.Time) string {
	loading, latest := v.quickQuotaHeadingStatusInfo()
	if loading {
		return "刷新中…"
	}
	if !latest.IsZero() {
		return formatRelativeAgo(now.Sub(latest))
	}
	return ""
}

func (v *View) quickQuota(t *n.Theme) {
	s := v.quickUI()
	sig := v.signals()

	type quotaMode uint8
	const (
		quotaModeEmpty quotaMode = iota
		quotaModePicker
		quotaModeContent
	)
	modeOf := func() quotaMode {
		_ = sig.quotaRev.Get()
		if s.quotaPickerSig.Get() || s.quotaPickerOpen {
			return quotaModePicker
		}
		if len(v.persistenceModel().QuotaPanel.Normalized().Targets) == 0 {
			return quotaModeEmpty
		}
		return quotaModeContent
	}

	configurationTabPanel(func() (string, int) {
		switch modeOf() {
		case quotaModePicker:
			return "picker", 1
		case quotaModeEmpty:
			return "empty", 0
		default:
			return "content", 0
		}
	}, configurationPanelFill, func(panelKey string) {
		pm := v.persistenceModel()
		switch panelKey {
		case "picker":
			v.quickQuotaPicker(t, pm)
			return
		case "empty":
			v.quickQuotaEmpty(t)
			return
		}

		type quotaTab struct {
			key     string
			label   string
			profile *app.QuotaProfileDescriptor
		}
		buildTabs := func() ([]app.QuotaProfileDescriptor, []string, []quotaTab, string, int) {
			prefs := pm.QuotaPanel.Normalized()
			profiles := make([]app.QuotaProfileDescriptor, len(prefs.Targets))
			for i, target := range prefs.Targets {
				profiles[i] = pm.ResolveQuotaProfile(target)
			}
			tabLabels := app.QuotaTabLabels(profiles)
			var tabs []quotaTab
			if len(profiles) >= 2 {
				tabs = append(tabs, quotaTab{key: "all", label: fmt.Sprintf("全部 %d", len(profiles))})
			}
			for i := range profiles {
				p := profiles[i]
				tabs = append(tabs, quotaTab{key: p.Target.Key(), label: tabLabels[i], profile: &p})
			}
			activeTab := prefs.ActiveTab
			if len(profiles) == 1 {
				activeTab = profiles[0].Target.Key()
			} else if activeTab == "" {
				activeTab = "all"
			}
			activeIdx := 0
			found := false
			for i, tab := range tabs {
				if tab.key == activeTab {
					activeIdx = i
					found = true
					break
				}
			}
			if !found && len(tabs) > 0 {
				activeTab = tabs[0].key
				activeIdx = 0
			}
			return profiles, tabLabels, tabs, activeTab, activeIdx
		}

		_, _, initTabs, initActiveTab, initActiveIdx := buildTabs()
		idxSig := n.NewSignal(initActiveIdx)
		activeTabSig := n.NewSignal(initActiveTab)

		n.Watch(sig.quotaRev.Get, func(_, _ uint64) {
			_, _, _, tab, idx := buildTabs()
			activeTabSig.Set(tab)
			idxSig.Set(idx)
		})

		selectTab := func(nextKey string, nextIdx int) {
			pm.SetQuotaActiveTab(nextKey)
			v.saveQuotaState()
			s.quotaLastTab = nextKey
			activeTabSig.Set(nextKey)
			idxSig.Set(nextIdx)
			v.bump(sig.quotaRev)
		}

		body := n.Column().Key("quota-body").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
		body.OnShortcut(0, n.KeyLeft, func() {
			if s.selected != "quota" {
				return
			}
			_, _, tabs, _, idx := buildTabs()
			if len(tabs) >= 2 && idx > 0 {
				selectTab(tabs[idx-1].key, idx-1)
			}
		})
		body.OnShortcut(0, n.KeyRight, func() {
			if s.selected != "quota" {
				return
			}
			_, _, tabs, _, idx := buildTabs()
			if len(tabs) >= 2 && idx+1 < len(tabs) {
				selectTab(tabs[idx+1].key, idx+1)
			}
		})

		tabSignature := func() string {
			_ = sig.quotaRev.Get()
			_ = sig.devicesRev.Get()
			_, _, tabs, _, _ := buildTabs()
			var b strings.Builder
			for _, tab := range tabs {
				b.WriteString(tab.key)
				b.WriteByte('=')
				b.WriteString(tab.label)
				b.WriteByte(';')
			}
			return b.String()
		}

		body.Children(func() {
			tabHeightOf := func() float32 {
				_ = sig.quotaRev.Get()
				if len(pm.QuotaPanel.Normalized().Targets) >= 2 {
					return quickQuotaTabHeight
				}
				return 0
			}
			n.Show(func() bool { return tabHeightOf() > 0 }, func() {
				scroller := n.ScrollView().Style(
					style.Direction(style.Horizontal),
					style.Overflow(style.ScrollX),
					style.Width(style.Fill),
					style.NoShrink(true),
					style.Height(quickQuotaTabHeight),
				).Key("quota-tab-scroll").TrackScroll(s.quotaTabs).Scrollbars(false).Label("额度 Profile 切换栏")
				scroller.Children(func() {
					n.DynamicOn(tabSignature, func(_ string) {
						_, _, tabs, _, _ := buildTabs()
						parts := n.TabsBase(idxSig)
						list := parts.List.Key("quota-tabs").Style(style.Height(24), style.Padding(0, 12), style.Gap(4), style.Align(style.Center))
						list.OnChange(func() {
							idx := idxSig.Peek()
							if idx >= 0 && idx < len(tabs) {
								selectTab(tabs[idx].key, idx)
							}
						})
						list.Children(func() {
							for i, tab := range tabs {
								i, tab := i, tab
								isSelected := func() bool { return idxSig.Get() == i }
								var el n.Element
								el = parts.Tab().Ref(&el).Style(
									style.Height(22),
									style.Padding(0, 8),
									style.Radius(6),
									style.Shrink(0),
									style.Background(func() style.Color {
										if isSelected() {
											return style.Palette.SurfacePressed
										}
										return style.Transparent
									}),
									style.TextColor(func() style.Color {
										if isSelected() {
											return style.Palette.Text
										}
										return style.Palette.TextMuted
									}),
									style.Hover(style.Background(colorControlHover)),
									controlTransition,
								).Label(tab.label)
								n.Watch(isSelected, func(sel, was bool) {
									if sel && !was && el.Valid() {
										el.ScrollIntoView(n.ScrollIntoViewOptions{Animation: &n.Smooth})
									}
								})
								el.Children(func() {
									n.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
										if tab.profile != nil {
											prof := *tab.profile
											sevOf := func() app.QuotaSeverity {
												_ = sig.quotaRev.Get()
												return pm.TargetSeverity(prof)
											}
											n.Show(func() bool { return !isSelected() && sevOf() != app.QuotaSeverityNone }, func() {
												n.Box().Style(
													style.Width(5),
													style.Height(5),
													style.Radius(3),
													style.Background(func() style.Color { return quotaSeverityToken(sevOf()) }),
												).Role(n.RoleNone)
											})
										}
										n.Text(tab.label).Style(
											style.FontSize(11),
											style.FontWeight(func() style.Weight {
												if isSelected() {
													return 500
												}
												return 400
											}),
											style.FixedLineHeight(16),
											style.SingleLine(true),
										)
									})
								})
							}
						})
					})
				})
			})

			_ = initTabs
			configurationTabPanel(func() (string, int) {
				return activeTabSig.Get(), idxSig.Get()
			}, configurationPanelFill, func(tabKey string) {
				n.ScrollView().Key("quota-content-scroll").TrackScroll(s.quotaScroll).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
					n.DynamicOn(func() uint64 { return sig.quotaRev.Get() + sig.devicesRev.Get() }, func(_ uint64) {
						profiles, tabLabels, tabs, _, _ := buildTabs()
						tabH := float32(0)
						if len(tabs) >= 2 {
							tabH = quickQuotaTabHeight
						}
						if tabKey == "all" && len(profiles) >= 2 {
							v.quickQuotaAllTab(t, pm, profiles, tabLabels, tabH)
							return
						}
						var current app.QuotaProfileDescriptor
						found := false
						for _, tab := range tabs {
							if tab.key == tabKey && tab.profile != nil {
								current = *tab.profile
								found = true
								break
							}
						}
						if !found && len(profiles) > 0 {
							current = profiles[0]
						}
						v.quickQuotaProfileDetail(t, pm, current, tabH)
					})
				})
			}, false)
		})
	}, false)
}

func (v *View) quickQuotaEmpty(t *n.Theme) {
	content := n.Column().Key("quota-empty").Style(style.Width(style.Fill), style.Padding(12, 12, quickQuotaBottomInset, 12), style.Gap(10), style.Align(style.Center))
	v.trackQuickQuotaHeight(content, 0)
	content.Children(func() {
		n.Icon(quickQuotaIcon).Style(style.Width(24), style.Height(24), style.TextColor(style.Palette.TextMuted)).IgnoreInput(true).Role(n.RoleNone)
		btn := control(6).Style(style.Height(28), style.Padding(0, 12), style.Radius(6), style.Background(style.Palette.SurfacePressed)).Label("选择 Profile")
		btn.Children(func() {
			n.Text("选择 Profile").Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text))
		})
		btn.OnClick(func() {
			qs := v.quickUI()
			qs.quotaPickerOpen = true
			qs.quotaPickerSig.Set(true)
			v.bump(v.signals().quotaRev)
		})
	})
}

func (v *View) quickQuotaPicker(t *n.Theme, pm *app.Model) {
	c := n.Current()
	s := v.quickUI()
	sig := v.signals()
	const noteLineHeight, noteBottomInset = 16, 6
	n.Column().Key("quota-picker").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
		n.Text("配置仅保存在本机，不同步到其他设备").Style(style.FontSize(11), style.FixedLineHeight(noteLineHeight), style.TextColor(style.Palette.TextMuted), style.Padding(0, 12, noteBottomInset, 12), style.NoShrink(true))
		n.ScrollView().Key("quota-picker-scroll").TrackScroll(s.quotaPickerList).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Label("可选择的额度 Profile 列表").Children(func() {
			content := n.Column().Style(style.Width(style.Fill), style.Padding(0, 8, quickQuotaBottomInset, 8), style.Gap(6))
			v.trackQuickQuotaHeight(content, noteLineHeight+noteBottomInset)
			content.Children(func() {
				n.DynamicOn(func() uint64 { return sig.quotaRev.Get() + sig.devicesRev.Get() }, func(_ uint64) {
					prefs := pm.QuotaPanel.Normalized()
					catalog := pm.QuotaCatalog()
					for _, dev := range catalog {
						dev := dev
						n.Column().Key("dev:"+dev.ConnectionID).Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
							n.Row().Style(style.Height(22), style.Width(style.Fill), style.Padding(0, 4), style.Gap(6), style.Align(style.Center)).Children(func() {
								dotColor := style.Palette.TextMuted
								if dev.Connected {
									dotColor = style.Palette.Success
								}
								n.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(dotColor)).Role(n.RoleNone)
								n.Text(dev.DeviceName).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
								if !dev.Connected {
									n.Text("离线").Style(style.FontSize(10), style.FixedLineHeight(14), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
								} else if !dev.WorkerSupport {
									n.Text("需升级").Style(style.FontSize(10), style.FixedLineHeight(14), style.TextColor(style.Palette.Warning), style.NoShrink(true))
								}
							})
							if len(dev.Profiles) == 0 {
								msg := "暂无支持的 Profile"
								if !dev.Connected {
									msg = "设备离线，连接后可发现 Profile"
								}
								n.Text(msg).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.Padding(2, 16, 4, 16))
								return
							}
							for _, p := range dev.Profiles {
								p := p
								checked := prefs.Has(p.Target)
								bg := style.Transparent
								if checked {
									bg = style.Palette.SurfaceHover
								}
								row := control(6).Key(p.Target.Key()).Style(style.Width(style.Fill), style.Height(32), style.Padding(0, 8), style.Background(bg)).Label("选择 " + p.Label + "（" + dev.DeviceName + "）").Selected(checked)
								row.Children(func() {
									n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
										box := n.Row().Style(style.Width(14), style.Height(14), style.Radius(3), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
										if checked {
											box.Style(style.Background(style.Palette.Accent))
											box.Children(func() {
												n.Icon(check).Style(style.Width(10), style.Height(10), style.TextColor(style.Palette.AccentText)).Role(n.RoleNone)
											})
										} else {
											box.Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border))
										}
										renderColoredHarnessIcon(t, quotaHarnessDescriptor(p).Icon, 16)
										n.Text(p.Label).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).TooltipTruncated()
										if tag := quotaKindTag(p.Kind); tag != "" {
											n.Text(tag).Style(style.FontSize(10), style.FixedLineHeight(14), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
										}
									})
								})
								row.OnClick(func() {
									added := pm.ToggleQuotaTarget(p.Target)
									v.saveQuotaState()
									if added && p.Connected && !p.WorkerLegacy && v.Controller != nil {
										v.fetchQuotaTarget(p, false, c.Now())
									}
									v.bump(sig.quotaRev)
								})
							}
						})
					}
				})
			})
		})
	})
}

func (v *View) quickQuotaAllTab(t *n.Theme, pm *app.Model, profiles []app.QuotaProfileDescriptor, tabLabels []string, tabHeight float32) {
	sig := v.signals()
	content := n.Column().Key("quota-all-list").Style(style.Width(style.Fill), style.Padding(2, 8, quickQuotaBottomInset, 8), style.Gap(2))
	v.trackQuickQuotaHeight(content, tabHeight)
	content.Children(func() {
		for i, desc := range profiles {
			i, desc := i, desc
			st := pm.QuotaState(desc.Target)
			sev := pm.TargetSeverity(desc)
			row := control(6).Key("all:"+desc.Target.Key()).Style(style.Width(style.Fill), style.Padding(6, 8)).Label("查看 " + tabLabels[i] + " 额度详情")
			row.Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
					n.Row().Style(style.Width(style.Fill), style.Height(18), style.Gap(6), style.Align(style.Center)).Children(func() {
						dotColor := style.Palette.Success
						if !desc.Connected {
							dotColor = style.Palette.TextMuted
						} else if sev != app.QuotaSeverityNone {
							dotColor = quotaSeverityToken(sev)
						}
						n.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(dotColor), style.NoShrink(true)).Role(n.RoleNone)
						renderColoredHarnessIcon(t, quotaHarnessDescriptor(desc).Icon, 15)
						n.Text(tabLabels[i]).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).TooltipTruncated()
						summary, summaryColor := quotaCompactSummary(t, desc, st)
						n.Text(summary).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(summaryColor), style.NoShrink(true))
					})
					if prefix, resetAt := quotaCompactSubtitleParts(desc, st); prefix != "" || resetAt != nil {
						if resetAt == nil {
							n.Text(prefix).Style(style.FontSize(10), style.FixedLineHeight(14), style.PaddingStart(32), style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
						} else {
							rt := *resetAt
							subFont := n.Font{Family: t.Font, Size: 10, Weight: 400, Features: "tnum"}
							n.Row().Key("all-sub").Style(style.Width(style.Fill), style.PaddingStart(32), style.Align(style.Baseline)).Children(func() {
								if prefix != "" {
									n.Text(prefix+" · ").Style(style.FontSize(10), style.FixedLineHeight(14), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1), style.TextColor(style.Palette.TextMuted)).TooltipTruncated()
								}
								liveClockText(subFont, 14, t.TextMuted, false, "置", func(now time.Time) (string, time.Duration) {
									return formatResetTime(rt, now), nextCountdownBoundary(rt.Sub(now))
								})
							})
						}
					}
				})
			})
			row.OnClick(func() {
				pm.SetQuotaActiveTab(desc.Target.Key())
				v.saveQuotaState()
				v.bump(sig.quotaRev)
			})
		}
	})
}

func (v *View) quickQuotaProfileDetail(t *n.Theme, pm *app.Model, desc app.QuotaProfileDescriptor, tabHeight float32) {
	c := n.Current()
	st := pm.QuotaState(desc.Target)
	now := c.Now()
	topPad := float32(2)
	if tabHeight == 0 {
		topPad = 0
	}

	content := n.Column().Key("detail:"+desc.Target.Key()).Style(style.Width(style.Fill), style.Padding(topPad, 12, quickQuotaBottomInset, 12), style.Gap(8))
	v.trackQuickQuotaHeight(content, tabHeight)
	content.Children(func() {
		// Compact profile context line directly anchored to the tab bar (no heavy header gap).
		n.Row().Style(style.Width(style.Fill), style.Height(20), style.Gap(6), style.Align(style.Center)).Children(func() {
			renderColoredHarnessIcon(t, quotaHarnessDescriptor(desc).Icon, 16)
			n.Text(desc.Label).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).TooltipTruncated()
			if desc.DeviceName != "" {
				n.Text("· "+desc.DeviceName).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).TooltipTruncated()
			} else {
				n.Spacer().Style(style.Grow(1))
			}
			if st != nil && st.Snapshot != nil {
				if plan := strings.TrimSpace(st.Snapshot.PlanType); plan != "" {
					n.Text(formatPlanBadge(plan)).Style(style.FontSize(10), style.FixedLineHeight(14), style.Padding(1, 5), style.Radius(4), style.Background(style.Palette.SurfacePressed), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				if st.Snapshot.Source == domain.QuotaSourcePush {
					n.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(style.Palette.Success), style.NoShrink(true)).Tooltip("实时推送更新")
				}
			}
		})

		if !desc.Connected && (st == nil || st.Snapshot == nil) {
			n.Text("设备已离线，连接后自动获取额度").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
			return
		}
		if desc.WorkerLegacy {
			n.Text("该设备执行服务版本较旧，升级后可查看额度").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.Warning))
			return
		}

		// Stale/error warning bar (preserves cached snapshot dimmed below when available).
		if st != nil && st.Error != "" {
			v.quickQuotaErrorBar(t, desc, st, now)
		} else if !desc.Connected && st != nil && st.Snapshot != nil {
			n.Text("设备离线，显示上次缓存数据").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.Warning))
		}

		if st == nil || st.Snapshot == nil {
			if st != nil && st.Error != "" {
				return
			}
			msg := "正在获取额度…"
			if st != nil && !st.Loading {
				msg = "等待刷新额度"
			}
			n.Text(msg).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
			return
		}

		snap := st.Snapshot
		stale := !desc.Connected || st.Error != ""
		snapBody := n.Column().Key("snapshot-body").Style(style.Width(style.Fill), style.Gap(8))
		if stale {
			snapBody.Style(style.Opacity(0.58))
		}
		snapBody.Children(func() {
			if snap.SpendControlReached || (snap.OrdinaryUsageAllowed != nil && !*snap.OrdinaryUsageAllowed) {
				n.Text("已达到用量上限").Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.Padding(2, 6), style.Radius(4), style.Background(style.Palette.Danger.Alpha(0.14)), style.TextColor(style.Palette.Danger), style.AlignSelf(style.Start))
			}

			// Balance-only provider (DeepSeek): render currency balances only, no progress bar or reset time.
			if snap.Balance != nil {
				v.quickQuotaBalance(t, snap.Balance)
			}

			// Dynamically returned top-level rate-limit windows (only render what actually exists).
			for i, w := range snap.Windows {
				quotaWindowRow(t, fmt.Sprintf("w:%d:%s", i, w.ID), w, now)
			}

			// Dynamically returned window groups (Antigravity model groups or Codex rateLimitsByLimitId).
			for gi, g := range snap.Groups {
				if len(g.Windows) == 0 {
					continue
				}
				n.Column().Key(fmt.Sprintf("g:%d:%s", gi, g.ID)).Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					groupTitle := strings.TrimSpace(g.Name)
					if groupTitle == "" {
						groupTitle = strings.TrimSpace(g.LimitID)
					}
					if groupTitle != "" {
						n.Text(groupTitle).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(15), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
					}
					for wi, w := range g.Windows {
						quotaWindowRow(t, fmt.Sprintf("gw:%d:%s", wi, w.ID), w, now)
					}
				})
			}

			// Codex spend limit (if returned).
			if snap.SpendLimit != nil {
				quotaSpendLimitRow(t, snap.SpendLimit, now)
			}

			// Codex credits (if returned).
			if snap.Credits != nil && (snap.Credits.Unlimited || snap.Credits.HasCredits || strings.TrimSpace(snap.Credits.Balance) != "") {
				value := strings.TrimSpace(snap.Credits.Balance)
				if snap.Credits.Unlimited {
					value = "无限制"
				} else if value == "" {
					value = "可用"
				}
				n.Row().Key("credits").Style(style.Width(style.Fill), style.Height(18), style.Gap(8), style.Align(style.Center)).Children(func() {
					n.Text("Credits").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
					n.Spacer().Style(style.Grow(1))
					n.Text(value).Style(style.FontSize(12), style.FontWeight(500), style.FixedLineHeight(16), style.TextColor(style.Palette.Text))
				})
			}
		})
	})
}

func (v *View) quickQuotaErrorBar(t *n.Theme, desc app.QuotaProfileDescriptor, st *app.QuotaProfileState, now time.Time) {
	accent := style.Palette.Warning
	if st.AuthUnavailable {
		accent = style.Palette.Danger
	}
	n.Row().Key("quota-err").Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(accent.Alpha(0.10)), style.Gap(8), style.Align(style.Center)).Children(func() {
		n.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			n.Text(st.Error).Style(style.FontSize(11), style.FixedLineHeight(15), style.TextColor(accent)).TooltipTruncated()
			if !st.BackoffUntil.IsZero() && st.BackoffUntil.After(now) {
				backoffAt := st.BackoffUntil
				cdFont := n.Font{Family: t.Font, Size: 10, Weight: 400, Features: "tnum"}
				liveClockText(cdFont, 14, t.TextMuted, false, "试", func(now time.Time) (string, time.Duration) {
					rem := backoffAt.Sub(now)
					if rem <= 0 {
						return "即将自动重试", 0
					}
					return formatCountdown(rem) + " 后自动重试", nextCountdownBoundary(rem)
				})
			}
		})
		if desc.Connected && !desc.WorkerLegacy && !st.Unsupported {
			retry := control(5).Style(style.Height(22), style.Padding(0, 8), style.Background(style.Palette.Surface)).Label("重试刷新额度").Disabled(st.Loading)
			retry.Children(func() {
				label := "重试"
				if st.Loading {
					label = "刷新中"
				}
				n.Text(label).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.TextColor(style.Palette.Text))
			})
			retry.OnClick(func() {
				v.fetchQuotaTarget(desc, true, now)
				v.bump(v.signals().quotaRev)
			})
		}
	})
}

func (v *View) quickQuotaBalance(t *n.Theme, balance *domain.QuotaBalance) {
	n.Column().Key("balance").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		if !balance.Available {
			n.Text("余额不可用").Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.Padding(2, 6), style.Radius(4), style.Background(style.Palette.Danger.Alpha(0.14)), style.TextColor(style.Palette.Danger), style.AlignSelf(style.Start))
		}
		if len(balance.Entries) == 0 {
			n.Text("暂无余额明细").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
			return
		}
		for i, entry := range balance.Entries {
			n.Column().Key(fmt.Sprintf("bal:%d:%s", i, entry.Currency)).Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Align(style.Baseline), style.Gap(6)).Children(func() {
					label := "可用余额"
					if len(balance.Entries) > 1 && entry.Currency != "" {
						label = "余额 (" + entry.Currency + ")"
					}
					n.Text(label).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
					n.Spacer().Style(style.Grow(1))
					n.Text(formatCurrencyAmount(entry.Currency, entry.TotalBalance)).Style(style.FontSize(15), style.FontWeight(600), style.FixedLineHeight(20), style.TextColor(style.Palette.Text))
				})
				var parts []string
				if topped := strings.TrimSpace(entry.ToppedUpBalance); topped != "" {
					parts = append(parts, "充值 "+formatCurrencyAmount(entry.Currency, topped))
				}
				if granted := strings.TrimSpace(entry.GrantedBalance); granted != "" {
					parts = append(parts, "赠金 "+formatCurrencyAmount(entry.Currency, granted))
				}
				if len(parts) > 0 {
					n.Text(strings.Join(parts, " · ")).Style(style.FontSize(10), style.FixedLineHeight(14), style.TextColor(style.Palette.TextMuted))
				}
			})
		}
	})
}

func quotaWindowRow(t *n.Theme, key string, w domain.QuotaWindow, now time.Time) {
	rem, hasPct := w.EffectiveRemainingPercent()
	label := w.DisplayLabel()
	pctColor := style.Palette.Text
	barColor := t.Accent
	if hasPct {
		switch {
		case rem <= 5:
			pctColor, barColor = style.Palette.Danger, t.Danger
		case rem <= 20:
			pctColor, barColor = style.Palette.Warning, t.Warning
		}
	}
	n.Column().Key(key).Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Height(16), style.Gap(6), style.Align(style.Baseline)).Children(func() {
			n.Text(label).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).TooltipTruncated()
			if w.ResetAt != nil {
				rt := *w.ResetAt
				cdFont := n.Font{Family: t.Font, Size: 10, Weight: 400, Features: "tnum"}
				liveClockText(cdFont, 14, t.TextMuted, true, "置", func(now time.Time) (string, time.Duration) {
					return formatResetTime(rt, now), nextCountdownBoundary(rt.Sub(now))
				})
			}
			if hasPct {
				n.Textf("%d%%", int(math.Round(rem))).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.TextColor(pctColor), style.NoShrink(true))
			}
		})
		if hasPct {
			quotaProgressBar(t, float32(rem/100), barColor)
		}
		if detail := w.AmountDetail(); detail != "" {
			n.Text(detail).Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
		}
	})
}

func quotaSpendLimitRow(t *n.Theme, spend *domain.QuotaSpendLimit, now time.Time) {
	n.Column().Key("spend-limit").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Height(16), style.Gap(6), style.Align(style.Baseline)).Children(func() {
			n.Text("消费限额").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.Text), style.NoShrink(true))
			if spend.Used != "" || spend.Limit != "" {
				detail := strings.TrimSpace(spend.Used)
				if spend.Limit != "" {
					if detail != "" {
						detail += " / " + spend.Limit
					} else {
						detail = spend.Limit
					}
				}
				n.Text(detail).Style(style.FontSize(10), style.FixedLineHeight(14), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
			} else {
				n.Spacer().Style(style.Grow(1))
			}
			if spend.ResetAt != nil {
				rt := *spend.ResetAt
				cdFont := n.Font{Family: t.Font, Size: 10, Weight: 400, Features: "tnum"}
				liveClockText(cdFont, 14, t.TextMuted, true, "置", func(now time.Time) (string, time.Duration) {
					return formatResetTime(rt, now), nextCountdownBoundary(rt.Sub(now))
				})
			}
			if spend.RemainingPercent != nil {
				rem := *spend.RemainingPercent
				pctColor := style.Palette.Text
				if rem <= 5 {
					pctColor = style.Palette.Danger
				} else if rem <= 20 {
					pctColor = style.Palette.Warning
				}
				n.Textf("%d%%", rem).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.TextColor(pctColor), style.NoShrink(true))
			}
		})
		if spend.RemainingPercent != nil {
			rem := float32(*spend.RemainingPercent) / 100
			if rem < 0 {
				rem = 0
			}
			if rem > 1 {
				rem = 1
			}
			barColor := t.Accent
			if *spend.RemainingPercent <= 5 {
				barColor = t.Danger
			} else if *spend.RemainingPercent <= 20 {
				barColor = t.Warning
			}
			quotaProgressBar(t, rem, barColor)
		}
	})
}

func quotaProgressBar(t *n.Theme, ratio float32, fill style.Color) {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	track := t.SurfacePressed
	n.Box().Style(style.Width(style.Fill), style.Height(4), style.Radius(2)).Role(n.RoleNone).Draw(func(p *n.Painter, r n.Rect) {
		p.Fill(r, track, 2)
		if ratio > 0 {
			w := r.W * ratio
			if w < 3 {
				w = min(3, r.W)
			}
			p.Fill(n.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, fill, 2)
		}
	})
}

func quotaSeverityToken(sev app.QuotaSeverity) style.Color {
	switch sev {
	case app.QuotaSeverityCritical:
		return style.Palette.Danger
	case app.QuotaSeverityWarning:
		return style.Palette.Warning
	default:
		return style.Palette.Success
	}
}

func quotaSeverityColor(t *n.Theme, sev app.QuotaSeverity) style.Color {
	switch sev {
	case app.QuotaSeverityCritical:
		return t.Danger
	case app.QuotaSeverityWarning:
		return t.Warning
	default:
		return t.Success
	}
}

func quotaHarnessDescriptor(desc app.QuotaProfileDescriptor) domain.HarnessDescriptor {
	if desc.Harness.ID != "" {
		return domain.HarnessDescriptor{ID: desc.Harness.ID, Name: desc.Harness.Name, Icon: desc.Harness.Icon}
	}
	return domain.HarnessDescriptor{ID: desc.Kind, Name: desc.Label}
}

func quotaKindTag(kind string) string {
	switch kind {
	case domain.QuotaKindCodex, domain.QuotaKindClaude, domain.QuotaKindPlugin:
		return "订阅"
	case domain.QuotaKindAntigravity:
		return "系统"
	case domain.QuotaKindDeepSeek:
		return "余额"
	default:
		return ""
	}
}

func quotaCompactSummary(t *n.Theme, desc app.QuotaProfileDescriptor, st *app.QuotaProfileState) (string, style.Color) {
	if !desc.Connected && (st == nil || st.Snapshot == nil) {
		return "离线", t.TextMuted
	}
	if desc.WorkerLegacy {
		return "需升级", t.Warning
	}
	if st == nil {
		return "—", t.TextMuted
	}
	if st.Snapshot == nil {
		if st.Loading {
			return "刷新中…", t.TextMuted
		}
		if st.Error != "" {
			if st.AuthUnavailable {
				return "未登录", t.Danger
			}
			return "获取失败", t.Warning
		}
		return "—", t.TextMuted
	}
	snap := st.Snapshot
	if snap.Balance != nil {
		if len(snap.Balance.Entries) > 0 {
			e := snap.Balance.Entries[0]
			col := t.Text
			if !snap.Balance.Available {
				col = t.Danger
			}
			return formatCurrencyAmount(e.Currency, e.TotalBalance), col
		}
		if !snap.Balance.Available {
			return "不可用", t.Danger
		}
	}
	if w, _, ok := app.SnapshotTightestWindow(*snap); ok {
		rem, _ := w.EffectiveRemainingPercent()
		col := t.Text
		if rem <= 5 {
			col = t.Danger
		} else if rem <= 20 {
			col = t.Warning
		}
		lbl := w.DisplayLabel()
		if lbl != "" && lbl != "额度窗口" && len([]rune(lbl)) <= 8 {
			return fmt.Sprintf("%s %d%%", lbl, int(math.Round(rem))), col
		}
		return fmt.Sprintf("%d%%", int(math.Round(rem))), col
	}
	if snap.SpendLimit != nil && snap.SpendLimit.RemainingPercent != nil {
		rem := *snap.SpendLimit.RemainingPercent
		col := t.Text
		if rem <= 5 {
			col = t.Danger
		} else if rem <= 20 {
			col = t.Warning
		}
		return fmt.Sprintf("%d%%", rem), col
	}
	if snap.Credits != nil && snap.Credits.Unlimited {
		return "无限制", t.Text
	}
	if snap.Credits != nil && snap.Credits.Balance != "" {
		return snap.Credits.Balance, t.Text
	}
	return "正常", t.TextMuted
}

func quotaCompactSubtitleParts(desc app.QuotaProfileDescriptor, st *app.QuotaProfileState) (prefix string, resetAt *time.Time) {
	var parts []string
	if desc.DeviceName != "" {
		parts = append(parts, desc.DeviceName)
	}
	if st != nil && st.Error != "" {
		parts = append(parts, "刷新失败")
		return strings.Join(parts, " · "), nil
	}
	if !desc.Connected {
		parts = append(parts, "离线")
		return strings.Join(parts, " · "), nil
	}
	if st != nil && st.Snapshot != nil {
		if w, group, ok := app.SnapshotTightestWindow(*st.Snapshot); ok {
			if group != "" {
				parts = append(parts, group)
			}
			if w.ResetAt != nil {
				rt := *w.ResetAt
				resetAt = &rt
			}
		}
	}
	return strings.Join(parts, " · "), resetAt
}

func quotaCompactSubtitle(desc app.QuotaProfileDescriptor, st *app.QuotaProfileState, now time.Time) string {
	prefix, resetAt := quotaCompactSubtitleParts(desc, st)
	if resetAt == nil {
		return prefix
	}
	rt := formatResetTime(*resetAt, now)
	if rt == "" {
		return prefix
	}
	if prefix == "" {
		return rt
	}
	return prefix + " · " + rt
}

func formatCurrencyAmount(currency, amount string) string {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		amount = "0"
	}
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "CNY", "RMB":
		return "¥" + amount
	case "USD":
		return "$" + amount
	case "EUR":
		return "€" + amount
	case "":
		return amount
	default:
		return strings.ToUpper(currency) + " " + amount
	}
}

func formatPlanBadge(plan string) string {
	p := strings.TrimSpace(plan)
	if p == "" {
		return ""
	}
	if len(p) <= 12 {
		return strings.ToUpper(p[:1]) + p[1:]
	}
	return p
}

func formatResetTime(resetAt, now time.Time) string {
	d := resetAt.Sub(now)
	if d <= 0 {
		return "即将重置"
	}
	return formatCountdown(d) + "后重置"
}

func formatCountdown(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSecs := int64(math.Ceil(d.Seconds()))
	if totalSecs < 60 {
		return fmt.Sprintf("%ds", totalSecs)
	}
	mins := totalSecs / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if hours < 24 {
		if remMins == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, remMins)
	}
	days := hours / 24
	remHours := hours % 24
	if remHours == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd %dh", days, remHours)
}

func formatRelativeAgo(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < 30*time.Second {
		return "刚刚"
	}
	mins := int(d / time.Minute)
	if mins < 60 {
		return fmt.Sprintf("%dm前", mins)
	}
	hours := mins / 60
	if hours < 24 {
		return fmt.Sprintf("%dh前", hours)
	}
	return fmt.Sprintf("%dd前", hours/24)
}
