//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// Preferences use stable device identity. A controller's own cache uses its
// local connection key, just like push updates from that controller.
type mobileQuotaSelection struct {
	Device  string `json:"device"`
	Profile string `json:"profile"`
	Name    string `json:"name"`
}

func findQuotaSelection(items []mobileQuotaSelection, q mobileQuotaSelection) int {
	return slices.IndexFunc(items, func(it mobileQuotaSelection) bool { return it.Device == q.Device && it.Profile == q.Profile })
}

func (a *mobileApp) quotaFile() string { return filepath.Join(a.rootDirectory, "quota-profiles.json") }

func (a *mobileApp) loadQuotaSelection() error {
	if a.preview || a.rootDirectory == "" {
		return nil
	}
	data, err := os.ReadFile(a.quotaFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var selected []mobileQuotaSelection
	if err = json.Unmarshal(data, &selected); err != nil {
		return err
	}
	a.quotaProfiles = selected
	return nil
}

func (a *mobileApp) saveQuotaSelection(items []mobileQuotaSelection) error {
	if !a.preview {
		if a.rootDirectory == "" {
			return errors.New("设备存储不可用")
		}
		data, err := json.Marshal(items)
		if err != nil {
			return err
		}
		if err = app.WriteState(a.quotaFile(), data); err != nil {
			return err
		}
	}
	a.quotaProfiles = slices.Clone(items)
	return nil
}

func (a *mobileApp) quotaChoices() []mobileQuotaSelection {
	var choices []mobileQuotaSelection
	for _, dev := range a.allPoolDevices() {
		id := dev.model.Snapshot.DeviceID
		if id == "" || dev.endpoint.DeviceID != "" && dev.endpoint.DeviceID != id {
			continue
		}
		for _, h := range dev.model.Readiness.Harnesses {
			if domain.SupportsQuota(h) {
				choices = append(choices, mobileQuotaSelection{Device: id, Profile: h.ID, Name: h.Name})
			}
		}
	}
	for _, q := range a.quotaProfiles {
		if findQuotaSelection(choices, q) < 0 {
			choices = append(choices, q)
		}
	}
	return choices
}

func (a *mobileApp) quotaSource(q mobileQuotaSelection) (*mobileApp, string, string, string) {
	d := a.poolDevice(q.Device)
	device := a.savedDevice(q.Device)
	title := a.deviceLabel(q.Device, device.Endpoint.Address)
	if d == nil || d.model.Snapshot.DeviceID != q.Device || !d.model.Connected {
		if device.Endpoint.DeviceID != q.Device {
			title = "设备不可用"
		}
		return d, title, "", "设备离线"
	}
	title = d.deviceName()
	if d.model.WorkerMinor < protocol.QuotaMinor {
		return d, title, "", "更新执行服务后可查询额度"
	}
	for _, h := range d.model.Readiness.Harnesses {
		if h.ID == q.Profile && domain.SupportsQuota(h) {
			return d, title, domain.QuotaSupportKind(h), ""
		}
	}
	return d, title, "", "Profile 不可用"
}

func quotaDue(state *app.QuotaProfileState, now time.Time, force bool) bool {
	if state == nil {
		return true
	}
	if state.Loading {
		return false
	}
	return force || !state.Unsupported && !state.AuthUnavailable && !now.Before(state.NextRefreshAt) && !now.Before(state.BackoffUntil)
}

func (a *mobileApp) fetchMobileQuotas(force bool, changed func()) {
	if !a.backgroundedAt.IsZero() || a.preview {
		return
	}
	for _, q := range a.quotaProfiles {
		dev, _, kind, problem := a.quotaSource(q)
		if problem != "" || dev.controller == nil {
			continue
		}
		m, controller := dev.model, dev.controller
		epoch := m.ConnectionEpoch
		target := app.QuotaTarget{ConnectionID: m.ActiveConnection, ProfileID: q.Profile}.Normalized()
		now := time.Now()
		if !quotaDue(m.QuotaState(target), now, force) {
			continue
		}
		m.BeginQuotaFetch(target, now)
		fetching := m.QuotaState(target)
		apply := func(_ *app.Model, raw json.RawMessage, err error) {
			if m.QuotaState(target) != fetching || fetching.LastAttemptAt != now {
				return
			}
			if controller != dev.controller || dev.model != m || epoch != m.ConnectionEpoch || m.Snapshot.DeviceID != q.Device {
				fetching.Loading = false
				changed()
				return
			}
			var result protocol.QuotaResult
			if err == nil {
				err = json.Unmarshal(raw, &result)
			}
			if snap := result.Snapshot; snap != nil && snap.HarnessID != "" && snap.HarnessID != q.Profile {
				err = errors.New("额度与所选 Profile 不一致")
			}
			m.ApplyQuotaResult(target, kind, result, err, time.Now())
			dev.bump(dev.signals().composerRev)
			changed()
		}
		if !controller.Do(app.Job{Method: "runtime.quota", ConnectionEpoch: epoch, Input: protocol.QuotaQuery{HarnessID: q.Profile, Force: force}, Apply: apply}) {
			apply(m, nil, errors.New("设备繁忙，请稍后重试"))
		}
		changed()
	}
}

func (a *mobileApp) openQuotas(parent *mygo.Window) {
	var w *mygo.Window
	var req mobileRequest
	if err := a.loadQuotaSelection(); err != nil {
		req.err = "读取展示设置失败：" + err.Error()
	}
	changed := func() {
		if a.pageCurrent(w) {
			req.bump()
		}
	}
	w = a.page("额度", func() {
		c := ui.Current()
		var cancel func()
		var tick func()
		tick = func() {
			if !a.pageCurrent(w) {
				return
			}
			if w.IsFocused() && a.backgroundedAt.IsZero() {
				a.fetchMobileQuotas(false, changed)
				changed()
			}
			cancel = c.After(5*time.Second, tick)
		}
		cancel = c.After(500*time.Millisecond, tick)
		ui.OnCleanup(func() { cancel() })
		a.quotaPageBody(w, &req, changed)
	})
	mygo.SetBarItems(w, mygo.BarItem{Title: "管理", OnClick: func() { a.chooseQuotas(w, changed) }})
	a.pushNative(parent, w)
}

func (a *mobileApp) quotaPageBody(w *mygo.Window, req *mobileRequest, changed func()) {
	// The periodic check also picks up worker pushes. Copy mutable state so
	// unchanged profiles keep their views when another device replies.
	type quotaRow struct {
		profile          mobileQuotaSelection
		heading, problem string
		state            app.QuotaProfileState
	}
	rows := ui.NewMemoFunc(func() []quotaRow {
		req.signal().Get()
		a.signals().devicesRev.Get()
		out := make([]quotaRow, 0, len(a.quotaProfiles))
		for _, q := range a.quotaProfiles {
			dev, device, _, problem := a.quotaSource(q)
			name := q.Name
			if name == "" {
				name = q.Profile
			}
			row := quotaRow{profile: q, problem: problem}
			if dev != nil && dev.model.Snapshot.DeviceID == q.Device {
				target := app.QuotaTarget{ConnectionID: dev.model.ActiveConnection, ProfileID: q.Profile}
				if st := dev.model.QuotaState(target); st != nil {
					row.state = *st
				} else if problem == "" {
					row.problem = "等待刷新"
				}
				for _, h := range dev.model.Readiness.Harnesses {
					if h.ID == q.Profile && h.Name != "" {
						name = h.Name
					}
				}
			}
			row.heading = name + " · " + device
			out = append(out, row)
		}
		return out
	}, slices.Equal[[]quotaRow])
	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		scroll := mobilePageBody(func() {
			req.status()
			ui.For(rows.Get, func(row quotaRow) mobileQuotaSelection { return row.profile }, func(row quotaRow) {
				mobileGroupHeading(row.heading)
				mobileQuotaSummary(&row.state, row.problem)
			})
		})
		mobilePullToRefresh(scroll, func() bool {
			return slices.ContainsFunc(rows.Get(), func(row quotaRow) bool { return row.problem == "" && row.state.Loading })
		}, func() { a.fetchMobileQuotas(true, changed) })
	}, func() {
		mobilePageBody(func() {
			req.status()
			mobileMessage("选择要一起查看的 Profile。")
			primaryAction("选择 Profile", func() { a.chooseQuotas(w, changed) })
		})
	})
}

func mobileQuotaSummary(st *app.QuotaProfileState, problem string) {
	switch {
	case problem != "":
		mobileMessage(problem)
	case st == nil:
		mobileMessage("等待刷新")
	case st.Loading:
		if st.Snapshot == nil {
			mobileMessage("正在刷新…")
		}
	case st.Error != "":
		label(friendlyMobileError(st.Error), captionTextSize, mobilePalette.warning)
	}
	if st == nil || st.Snapshot == nil {
		return
	}
	snap := st.Snapshot
	stamp := snap.FetchedAt
	if stamp.IsZero() {
		stamp = st.LastSuccessAt
	}
	if !stamp.IsZero() {
		mobileMessage("上次更新 " + stamp.Local().Format("01-02 15:04"))
	}
	if snap.PlanType != "" {
		mobileMessage(snap.PlanType)
	}
	if snap.SpendControlReached || snap.OrdinaryUsageAllowed != nil && !*snap.OrdinaryUsageAllowed {
		label("已达到使用限制", captionTextSize, mobilePalette.warning)
	}
	for _, win := range snap.Windows {
		mobileQuotaWindow(win)
	}
	for _, group := range snap.Groups {
		if group.Name != "" {
			mobileMessage(group.Name)
		}
		for _, win := range group.Windows {
			mobileQuotaWindow(win)
		}
	}
	if b := snap.Balance; b != nil {
		if !b.Available {
			mobileMessage("余额不可用")
		}
		for _, e := range b.Entries {
			mobileMessage("余额 " + e.TotalBalance + " " + e.Currency)
		}
	}
	if credits := snap.Credits; credits != nil {
		if credits.Unlimited {
			mobileMessage("积分不限量")
		} else if credits.Balance != "" {
			mobileMessage("剩余积分 " + credits.Balance)
		}
	}
	if spend := snap.SpendLimit; spend != nil {
		win := domain.QuotaWindow{Label: "消费限额", Amount: spend.Used, Limit: spend.Limit, ResetAt: spend.ResetAt}
		if spend.RemainingPercent != nil {
			rem := float64(*spend.RemainingPercent)
			win.RemainingPercent = &rem
		}
		mobileQuotaWindow(win)
	}
}

func mobileQuotaWindow(win domain.QuotaWindow) {
	rem, ok := win.EffectiveRemainingPercent()
	ink := mobilePalette.ink
	if ok && rem <= 10 {
		ink = mobilePalette.danger
	} else if ok && rem <= 25 {
		ink = mobilePalette.warning
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.MinHeight(36)).Children(func() {
		oneLine(win.DisplayLabel(), bodyTextSize, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0))
		if ok {
			label(fmt.Sprintf("剩余 %.0f%%", rem), bodyTextSize, ink)
		}
	})
	if ok {
		ui.ProgressBar(rem/100).Style(s.Width(s.Fill), s.TextColor(ink))
	}
	if detail := win.AmountDetail(); detail != "" {
		mobileMessage(detail)
	} else if !ok {
		mobileMessage("剩余额度未知")
	}
	if win.ResetAt != nil && !win.ResetAt.IsZero() {
		mobileMessage(win.ResetAt.Local().Format("01-02 15:04") + " 重置")
	}
}

func (a *mobileApp) chooseQuotas(parent *mygo.Window, changed func()) {
	var w *mygo.Window
	var req mobileRequest
	draft := slices.Clone(a.quotaProfiles)
	w = a.page("展示的 Profile", func() {
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				req.signal().Get()
				a.signals().devicesRev.Get()
				options := a.quotaChoices()
				if len(options) == 0 {
					mobileMessage("连接支持额度查询的设备后可选择 Profile")
				}
				for _, q := range options {
					_, device, _, problem := a.quotaSource(q)
					if problem != "" {
						device += " · " + problem
					}
					title := q.Name
					if title == "" {
						title = q.Profile
					}
					mobileMultiChoiceRow(title, device, func() bool { return findQuotaSelection(draft, q) >= 0 }, func() {
						if i := findQuotaSelection(draft, q); i >= 0 {
							draft = slices.Delete(draft, i, i+1)
						} else {
							draft = append(draft, q)
						}
						req.bump()
					}).Key(q.Device + ":" + q.Profile)
				}
			})
			req.status()
		}, func() {
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				secondaryAction("取消", w.Pop)
				primaryAction("完成", func() {
					if err := a.saveQuotaSelection(draft); err != nil {
						req.err = err.Error()
						req.bump()
						return
					}
					changed()
					w.Pop()
					a.fetchMobileQuotas(false, changed)
				})
			})
		})
	})
	a.pushNative(parent, w)
}
