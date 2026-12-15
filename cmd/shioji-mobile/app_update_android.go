package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/androidupdate"
)

// Shared by the phone and both tablet settings layouts, including search.
type mobileAppUpdate struct {
	mobileRequest
	release        androidupdate.Release
	path           string
	current, ready bool
	progress       int
	cancel         context.CancelFunc
}

func (a *mobileApp) appUpdateRow() {
	u := &a.appUpdate
	ui.Dynamic(func() {
		u.signal().Get()
		title, detail, value, icon := "检查更新", u.err, "", refreshSymbol
		click := u.start
		switch {
		case u.busy && u.ready:
			title, click = "正在准备安装…", nil
		case u.busy:
			title, value, click = "正在检查更新…", "取消", u.cancel
			if u.release.Code != 0 {
				title = fmt.Sprintf("正在下载更新 · %d%%", u.progress)
				if u.progress == 100 {
					title = "正在校验安装包…"
				}
			}
		case u.ready:
			title, value, icon = "安装更新", u.release.Version, downloadSymbol
		case u.release.Code != 0:
			title, value, icon = "下载更新", u.release.Version, downloadSymbol
			if detail == "" {
				detail = fmt.Sprintf("Shioji · %.1f MB", float64(u.release.Size)/1e6)
			}
		case u.current:
			value = "已是最新版本"
		}
		ui.Row().Key("app-update").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			mobileRow(title, detail, value, icon, click).Style(s.Grow(1), s.MinWidth(0)).Value(value)
			if !u.busy && u.release.Code != 0 {
				iconButton("忽略本次更新", closeSymbol, 13, u.reset)
			}
		})
	})
}

func (u *mobileAppUpdate) reset() {
	if u.busy {
		return
	}
	if u.path != "" {
		os.Remove(u.path)
	}
	u.release, u.ready, u.current, u.err = androidupdate.Release{}, false, false, ""
	u.bump()
}

func (u *mobileAppUpdate) start() {
	if u.busy {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.busy, u.current, u.err, u.progress, u.cancel = true, false, "", 0, cancel
	u.bump()
	release, path, install := u.release, u.path, u.ready
	go func() {
		defer cancel()
		var err error
		current, ready := false, install
		verify := func(method string) error {
			return uikit.Call(ctx, method, map[string]any{"version": release.Version, "code": release.Code}, nil)
		}
		switch {
		case install:
			if !release.Cached(path) {
				ready = false
				os.Remove(path)
				err = errors.New("安装包已失效，请重新下载")
			} else {
				err = verify("installAppUpdate")
			}
		case release.Code != 0:
			err = release.Download(ctx, path, func(percent int) {
				mygo.RunOnMain(func() {
					u.progress = percent
					u.bump()
				})
			})
			ready = err == nil
		default:
			var installed struct {
				Code int64
				Path string
			}
			err = uikit.Call(ctx, "appUpdateInfo", nil, &installed)
			if err == nil {
				path = installed.Path
				release, err = androidupdate.Check(ctx, installed.Code)
				current = err == nil && release.Code == 0
				if err == nil {
					ready = !current && release.Cached(path)
					if !ready {
						os.Remove(path)
					}
				}
			}
		}
		if ready && !install {
			err = verify("verifyAppUpdate")
			ready = err == nil
		}
		mygo.RunOnMain(func() {
			u.busy, u.cancel = false, nil
			if ctx.Err() != nil {
				u.reset()
				return
			}
			u.release, u.path, u.ready, u.current = release, path, ready, current
			if err != nil {
				var native *mygo.NativeError
				if errors.As(err, &native) {
					if native.Code == "InvalidUpdate" {
						u.release, u.ready = androidupdate.Release{}, false
					}
					u.err = native.Message
				} else {
					u.err = err.Error()
				}
			}
			u.bump()
		})
	}()
}
