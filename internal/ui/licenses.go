package ui

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

//go:embed third_party_notices.json
var thirdPartyNotices []byte

type thirdPartyNotice struct{ Module, Version, Text string }

var bundledNotices = func() []thirdPartyNotice {
	var result []thirdPartyNotice
	if err := json.Unmarshal(thirdPartyNotices, &result); err != nil {
		panic(err)
	}
	return result
}()

func (s *Settings) licenseView(t *n.Theme) {
	label := "返回关于"
	if s.license >= 0 {
		label = "返回第三方许可"
	}
	configurationAction(label).Key("license-back").Style(style.Margin(0, 0, 12, -8)).OnClick(func() {
		if s.license >= 0 {
			s.license = -1
		} else {
			s.licenses = false
		}
		s.Sync()
	})
	if s.license >= 0 && s.license < len(bundledNotices) {
		notice := bundledNotices[s.license]
		n.Text(notice.Module).Style(style.FontSize(configurationSectionSize), style.FontWeight(500), style.FixedLineHeight(configurationTitleLine)).Selectable()
		n.Text(notice.Version).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, configurationSectionGap, 0))
		n.Text(notice.Text).Style(style.FontSize(12), style.FixedLineHeight(20), style.Width(style.Fill)).Selectable()
		return
	}
	settingsHeading(t, "第三方许可")
	for i, notice := range bundledNotices {
		i, notice := i, notice
		configurationRowControl(6).Key(fmt.Sprintf("license-row:%d", i)).Style(style.Justify(style.Start), style.Height(56), style.Padding(8, 0, 8, 0)).Label("许可：" + notice.Module).Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
				n.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					n.Text(notice.Module).Style(style.FontSize(configurationLabelSize), style.FixedLineHeight(configurationTextLine), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
					n.Text(notice.Version).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted))
				})
				inlineSymbol(disclosureRight, notice.Module, n.Font{Family: t.Font, Size: configurationLabelSize, Weight: 400}, 12, style.Palette.TextMuted)
			})
		}).OnClick(func() {
			s.license = i
			s.Sync()
		})
	}
}
