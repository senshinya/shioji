//go:build ios || android

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type mobileThirdPartyNotice struct {
	Module  string
	Version string
	Text    string
}

func loadMobileThirdPartyNotices() ([]mobileThirdPartyNotice, error) {
	directory, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(directory, "THIRD_PARTY_NOTICES.json"))
	if err != nil {
		return nil, err
	}
	var notices []mobileThirdPartyNotice
	err = json.Unmarshal(data, &notices)
	return notices, err
}

func (a *mobileApp) openThirdPartyLicenses(parent *mygo.Window) {
	notices, err := loadMobileThirdPartyNotices()
	var w *mygo.Window
	w = a.page("第三方许可", func() {
		mobilePageBody(func() {
			if err != nil || len(notices) == 0 {
				mobileMessage("无法读取第三方许可")
				return
			}
			for _, notice := range notices {
				notice := notice
				mobileRow(notice.Module, notice.Version, "", nil, func() {
					a.openThirdPartyNotice(w, notice)
				}).Key(notice.Module)
			}
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) openThirdPartyNotice(parent *mygo.Window, notice mobileThirdPartyNotice) {
	w := a.page(notice.Module, func() {
		c := ui.Current()
		p := mobilePalette
		mobilePageBody(func() {
			ui.Row().Key("metadata").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				label(notice.Version, controlTextSize, p.secondary).Key("version").Style(s.Grow(1), s.MinWidth(0))
				mobileCopyButton("复制许可", notice.Text)
			})
			label(notice.Text, controlTextSize, p.ink).Key("text").Style(
				s.Width(s.Fill),
				s.FixedLineHeight(func() float32 {
					return controlTextSize * transcriptLeading * c.Preferences().TextScale
				}),
			).Selectable()
		})
	})
	a.pushNative(parent, w)
}
