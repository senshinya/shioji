//go:build ios || android

package main

import (
	"bytes"
	"image/color"
	"image/png"
	"sync"
	"time"
	"unicode"

	"shioji/internal/conversationui"
	"shioji/internal/ui/assets"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Lucide glyphs match the approved mobile artboard. See third_party/lucide/LICENSE.
func mobileSymbol(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

var (
	pencilSymbol        = mobileSymbol(`<path d="M21.17 7.83a2 2 0 0 0-5-5L4 15l-2 7 7-2Z"></path><path d="m15 4 5 5"></path>`)
	swapSymbol          = mobileSymbol(`<path d="M8 3 4 7l4 4M4 7h16m-4 6 4 4-4 4m4-4H4"></path>`)
	reorderGripSymbol   = mobileSymbol(`<path d="M9 5h.1M15 5h.1M9 12h.1M15 12h.1M9 19h.1M15 19h.1"/>`)
	plusSymbol          = mobileSymbol(`<path d="M12 5v14M5 12h14"/>`)
	panelSymbol         = mobileSymbol(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/>`)
	moreSymbol          = mobileSymbol(`<circle cx="12" cy="12" r="1"></circle><circle cx="19" cy="12" r="1"></circle><circle cx="5" cy="12" r="1"></circle>`)
	searchSymbol        = mobileSymbol(`<path d="m21 21-4.34-4.34"></path><circle cx="11" cy="11" r="8"></circle>`)
	readOnlySymbol      = mobileSymbol(`<path d="M2.1 12s3.6-7 9.9-7 9.9 7 9.9 7-3.6 7-9.9 7-9.9-7-9.9-7Z"/><circle cx="12" cy="12" r="3"/>`)
	refreshSymbol       = mobileSymbol(`<path d="M20 7v5h-5M4 17v-5h5"/><path d="M6.1 8a7 7 0 0 1 11.5-2L20 12M4 12l2.4 6a7 7 0 0 0 11.5-2"/>`)
	filterSymbol        = mobileSymbol(`<path d="M2 5h20"></path><path d="M6 12h12"></path><path d="M9 19h6"></path>`)
	folderSymbol        = mobileSymbol(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"></path>`)
	copySymbol          = mobileSymbol(`<rect width="14" height="14" x="8" y="8" rx="2" ry="2"></rect><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"></path>`)
	terminalSymbol      = mobileSymbol(`<path d="M12 19h8"></path><path d="m4 17 6-6-6-6"></path>`)
	compactSymbol       = mobileSymbol(`<path d="m14 10 7-7M20 10h-6V4m-11 17 7-7M4 14h6v6"/>`)
	permissionSymbol    = mobileSymbol(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"></path>`)
	verifiedHostSymbol  = mobileSymbol(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>`)
	keySymbol           = mobileSymbol(`<path d="m13.5 10.5-10 10H2v-3l8.5-8.5"/><circle cx="16" cy="7" r="5"/>`)
	keyboardSymbol      = mobileSymbol(`<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M6 9h.01M10 9h.01M14 9h.01M18 9h.01M6 13h.01M18 13h.01M10 15h4"/>`)
	serverSymbol        = mobileSymbol(`<rect x="2" y="3" width="20" height="8" rx="2"/><rect x="2" y="13" width="20" height="8" rx="2"/><path d="M6 7h.01M6 17h.01"/>`)
	accountSymbol       = mobileSymbol(`<circle cx="12" cy="7" r="4"/><path d="M4 21v-2a4 4 0 0 1 4-4h8a4 4 0 0 1 4 4v2"/>`)
	networkSymbol       = mobileSymbol(`<rect x="9" y="2" width="6" height="6" rx="1"/><rect x="2" y="16" width="6" height="6" rx="1"/><rect x="16" y="16" width="6" height="6" rx="1"/><path d="M12 8v4M5 16v-4h14v4"/>`)
	processorSymbol     = mobileSymbol(`<rect x="4" y="4" width="16" height="16" rx="2"/><rect x="9" y="9" width="6" height="6" rx="1"/><path d="M9 2v2m6-2v2m-6 16v2m6-2v2M2 9h2m-2 6h2m16-6h2m-2 6h2"/>`)
	memorySymbol        = mobileSymbol(`<rect x="2" y="7" width="20" height="10" rx="2"/><path d="M6 11h2m3 0h2m3 0h2M6 17v3m4-3v3m4-3v3m4-3v3"/>`)
	storageSymbol       = mobileSymbol(`<path d="m4 13 2-8h12l2 8"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 16.5h.01m4 0h.01"/>`)
	downloadSymbol      = mobileSymbol(`<path d="M12 3v12m-4-4 4 4 4-4M3 15v4a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-4"/>`)
	parentFolderSymbol  = mobileSymbol(`<path d="M20 18h-7a5 5 0 0 1-5-5V4m-5 5 5-5 5 5"/>`)
	pickerSymbol        = mobileSymbol(`<path d="m7 15 5 5 5-5"></path><path d="m7 9 5-5 5 5"></path>`)
	composeSymbol       = mobileSymbol(`<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"></path><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"></path>`)
	rightSymbol         = mobileSymbol(`<path d="m9 18 6-6-6-6"></path>`)
	backSymbol          = mobileSymbol(`<path d="m15 18-6-6 6-6"></path>`)
	sendSymbol          = mobileSymbol(`<path d="m5 12 7-7 7 7"></path><path d="M12 19V5"></path>`)
	composerSendSymbol  = mobileSymbol(`<path d="M3 12 12 3l9 9M12 3v18"/>`)
	stopSymbol          = mobileSymbol(`<rect width="18" height="18" x="3" y="3" rx="2"></rect>`)
	checkSymbol         = mobileSymbol(`<path d="M20 6 9 17l-5-5"></path>`)
	deviceSymbol        = mobileSymbol(`<rect width="20" height="14" x="2" y="3" rx="2"></rect><line x1="8" x2="16" y1="21" y2="21"></line><line x1="12" x2="12" y1="17" y2="21"></line>`)
	conversationsSymbol = mobileSymbol(`<path d="M16 10a2 2 0 0 1-2 2H6.828a2 2 0 0 0-1.414.586l-2.202 2.202A.71.71 0 0 1 2 14.286V4a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"></path><path d="M20 9a2 2 0 0 1 2 2v10.286a.71.71 0 0 1-1.212.502l-2.202-2.202A2 2 0 0 0 17.172 19H10a2 2 0 0 1-2-2v-1"></path>`)
	emptyInboxSymbol    = mobileSymbol(`<path d="M22 12h-6l-2 3h-4l-2-3H2"/><path d="m5.45 5.11-3.45 6.89v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)
	gearSymbol          = mobileSymbol(`<path d="M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915"></path><circle cx="12" cy="12" r="3"></circle>`)
	fileCodeSymbol      = mobileSymbol(`<path d="M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2z"></path><path d="M14 2v5a1 1 0 0 0 1 1h5"></path><path d="M10 12.5 8 15l2 2.5"></path><path d="m14 12.5 2 2.5-2 2.5"></path>`)
	compareSymbol       = mobileSymbol(`<circle cx="18" cy="18" r="3"></circle><circle cx="6" cy="6" r="3"></circle><path d="M13 6h3a2 2 0 0 1 2 2v7"></path><path d="M11 18H8a2 2 0 0 1-2-2V9"></path>`)
	clockSymbol         = mobileSymbol(`<circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/>`)
	linkSymbol          = mobileSymbol(`<path d="M9 17H7A5 5 0 0 1 7 7h2m6 0h2a5 5 0 0 1 0 10h-2M8 12h8"/>`)
	returnSymbol        = mobileSymbol(`<path d="M20 5v5a4 4 0 0 1-4 4H4m0 0 5-5m-5 5 5 5"/>`)
	fastSymbol          = mobileSymbol(`<path d="m13 2-9 12h7l-1 8 10-12h-7l1-8Z"/>`)
	planSymbol          = mobileSymbol(`<path d="m3 5 2 2 4-4M11 6h10M3 12l2 2 4-4m2 3h10M3 19l2 2 4-4m2 3h10"/>`)
	goalSymbol          = mobileSymbol(`<path d="M20.1 10a8.4 8.4 0 1 1-6.2-6.2M16 12a4 4 0 1 1-4-4m0 4L21 3m-5 0h5v5"/>`)
	downSymbol          = mobileSymbol(`<path d="m6 9 6 6 6-6"></path>`)
	branchSymbol        = mobileSymbol(`<path d="M15 6a9 9 0 0 0-9 9V3"></path><circle cx="18" cy="6" r="3"></circle><circle cx="6" cy="18" r="3"></circle>`)
	mergeSymbol         = mobileSymbol(`<circle cx="6" cy="6" r="3"/><circle cx="18" cy="18" r="3"/><path d="M6 9v12M6 9c0 6 3 9 9 9"/>`)
	forkSymbol          = mobileSymbol(`<circle cx="12" cy="18" r="3"></circle><circle cx="6" cy="6" r="3"></circle><circle cx="18" cy="6" r="3"></circle><path d="M18 9v2a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V9m6 4v2"></path>`)
	infoSymbol          = mobileSymbol(`<circle cx="12" cy="12" r="10"></circle><path d="M12 16v-4"></path><path d="M12 8h.01"></path>`)
	alertTriangleSymbol = mobileSymbol(`<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"></path><path d="M12 9v4"></path><path d="M12 17h.01"></path>`)
	layersSymbol        = mobileSymbol(`<path d="M12 2 2 7l10 5 10-5-10-5Z"/><path d="m2 12 10 5 10-5M2 17l10 5 10-5"/>`)
	filesSymbol         = mobileSymbol(`<path d="M15 2H8a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V7Z"/><path d="M14 2v6h6M4 6v14a2 2 0 0 0 2 2h10"/>`)
	closeSymbol         = mobileSymbol(`<path d="m18 6-12 12M6 6l12 12"/>`)
	trashSymbol         = mobileSymbol(`<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>`)
	wifiOffSymbol       = mobileSymbol(`<path d="M12 20h.01"></path><path d="M8.5 16.429a5 5 0 0 1 7 0"></path><path d="M5 12.859a10 10 0 0 1 5.17-2.69"></path><path d="M19 12.859a10 10 0 0 0-2.007-1.523"></path><path d="M2 8.82a15 15 0 0 1 4.177-2.643"></path><path d="M22 8.82a15 15 0 0 0-11.288-3.764"></path><path d="m2 2 20 20"></path>`)
	upSymbol            = mobileSymbol(`<path d="m6 15 6-6 6 6"/>`)
	checkedSymbol       = mobileSymbol(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="m8 12 3 3 5-6"/>`)
	appearanceSymbol    = mobileSymbol(`<circle cx="12" cy="12" r="9"/><path d="M12 3v18"/>`)
	quoteSymbol         = mobileSymbol(`<path d="M3 21c3 0 7-1 7-8V5c0-1.25-.756-2.017-2-2H4c-1.25 0-2 .75-2 1.972V11c0 1.25.75 2 2 2 1 0 1 0 1 1v1c0 1-1 2-2 2s-1 .008-1 1.031V20c0 1 0 1 1 1z"/><path d="M15 21c3 0 7-1 7-8V5c0-1.25-.757-2.017-2-2h-4c-1.25 0-2 .75-2 1.972V11c0 1.25.75 2 2 2h.75c0 2.25.25 4-2.75 4v3c0 1 0 1 1 1z"/>`)
	sideChatSymbol      = mobileSymbol(`<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/><path d="M8 9h8M8 13h5"/>`)
	markupRectSymbol    = mobileSymbol(`<rect width="16" height="14" x="4" y="5" rx="2"/>`)
	markupArrowSymbol   = mobileSymbol(`<path d="M5 19 19 5M10 5h9v9"/>`)
	markupTextSymbol    = mobileSymbol(`<path d="M4 7V5h16v2M12 5v14M9 19h6"/>`)
	markupStepSymbol    = mobileSymbol(`<circle cx="12" cy="12" r="9"/><path d="M11 9h1v6M10 15h4"/>`)
	undoSymbol          = mobileSymbol(`<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5 5.5 5.5 0 0 1-5.5 5.5H11"/>`)
	bellOffSymbol       = mobileSymbol(`<path d="M8.7 3A6 6 0 0 1 18 8a21.3 21.3 0 0 0 .6 5"/><path d="M17 17H3s3-2 3-9a4.67 4.67 0 0 1 .3-1.7"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/><path d="m2 2 20 20"/>`)
	openAISymbol        = ui.MustParseSVG([]byte(`<svg viewBox="118.557 119.958 484.139 479.818" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M304.246 294.611V249.028C304.246 245.189 305.687 242.309 309.044 240.392L400.692 187.612C413.167 180.415 428.042 177.058 443.394 177.058C500.971 177.058 537.44 221.682 537.44 269.182C537.44 272.54 537.44 276.379 536.959 280.218L441.954 224.558C436.197 221.201 430.437 221.201 424.68 224.558L304.246 294.611ZM518.245 472.145V363.224C518.245 356.505 515.364 351.707 509.608 348.349L389.174 278.296L428.519 255.743C431.877 253.826 434.757 253.826 438.115 255.743L529.762 308.523C556.154 323.879 573.905 356.505 573.905 388.171C573.905 424.636 552.315 458.225 518.245 472.141V472.145ZM275.937 376.182L236.592 353.152C233.235 351.235 231.794 348.354 231.794 344.515V238.956C231.794 187.617 271.139 148.749 324.4 148.749C344.555 148.749 363.264 155.468 379.102 167.463L284.578 222.164C278.822 225.521 275.942 230.319 275.942 237.039V376.186L275.937 376.182ZM360.626 425.122L304.246 393.455V326.283L360.626 294.616L417.002 326.283V393.455L360.626 425.122ZM396.852 570.989C376.698 570.989 357.989 564.27 342.151 552.276L436.674 497.574C442.431 494.217 445.311 489.419 445.311 482.699V343.552L485.138 366.582C488.495 368.499 489.936 371.379 489.936 375.219V480.778C489.936 532.117 450.109 570.985 396.852 570.985V570.989ZM283.134 463.99L191.486 411.211C165.094 395.854 147.343 363.229 147.343 331.562C147.343 294.616 169.415 261.509 203.48 247.593V356.991C203.48 363.71 206.361 368.508 212.117 371.866L332.074 441.437L292.729 463.99C289.372 465.907 286.491 465.907 283.134 463.99ZM277.859 542.68C223.639 542.68 183.813 501.895 183.813 451.514C183.813 447.675 184.294 443.836 184.771 439.997L279.295 494.698C285.051 498.056 290.812 498.056 296.568 494.698L417.002 425.127V470.71C417.002 474.549 415.562 477.429 412.204 479.346L320.557 532.126C308.081 539.323 293.206 542.68 277.854 542.68H277.859ZM396.852 599.776C454.911 599.776 503.37 558.513 514.41 503.812C568.149 489.896 602.696 439.515 602.696 388.176C602.696 354.587 588.303 321.962 562.392 298.45C564.791 288.373 566.231 278.296 566.231 268.224C566.231 199.611 510.571 148.267 446.274 148.267C433.322 148.267 420.846 150.184 408.37 154.505C386.775 133.392 357.026 119.958 324.4 119.958C266.342 119.958 217.883 161.22 206.843 215.921C153.104 229.837 118.557 280.218 118.557 331.557C118.557 365.146 132.95 397.771 158.861 421.283C156.462 431.36 155.022 441.437 155.022 451.51C155.022 520.123 210.682 571.466 274.978 571.466C287.931 571.466 300.407 569.549 312.883 565.228C334.473 586.341 364.222 599.776 396.852 599.776Z"/></svg>`))
	antigravitySymbol   = ui.MustParseSVG([]byte(`<svg viewBox="0 0 180 180" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z"/></svg>`))
)

func fontStyleAttr(font ui.Font) s.Attr {
	var attrs [5]s.Attr
	n := 0
	if font.Family != "" {
		attrs[n] = s.Font(font.Family)
		n++
	}
	if font.Size > 0 {
		attrs[n] = s.FontSize(font.Size)
		n++
	}
	if font.Weight > 0 {
		attrs[n] = s.FontWeight(font.Weight)
		n++
	}
	if font.Italic {
		attrs[n] = s.Italic(true)
		n++
	}
	if font.Features != "" {
		attrs[n] = s.FontFeatures(font.Features)
		n++
	}
	return s.Of(attrs[:n]...)
}

func mobileHarnessSymbol(icon string) *ui.SVG {
	switch icon {
	case "openai":
		return assets.OpenAITight
	case "antigravity":
		return assets.AntigravityMonoTight
	case "claude":
		return assets.Claude
	case "deepseek":
		return assets.DeepSeekTight
	default:
		if symbol := assets.ProfileSymbol(icon); symbol != nil {
			return symbol
		}
		return terminalSymbol
	}
}

func mobileHarnessAdaptiveBrandColor(token string, fallback s.Color) s.Color {
	lightBrand, okL := assets.HarnessBrandColor(token, false)
	darkBrand, okD := assets.HarnessBrandColor(token, true)
	if okL && okD {
		return s.LightDark(lightBrand, darkBrand)
	}
	if okL {
		return lightBrand
	}
	if okD {
		return darkBrand
	}
	return fallback
}

func renderMobileColoredHarnessIcon(token string, slotSize float32) {
	iconW, iconH := slotSize*0.84, slotSize*0.84
	switch token {
	case "deepseek":
		iconW, iconH = slotSize*0.94, slotSize*0.70
	case "antigravity":
		iconW, iconH = slotSize*0.84, slotSize*0.80
	}
	left := (slotSize - iconW) / 2
	top := (slotSize - iconH) / 2
	ui.Box().Style(s.Width(slotSize), s.Height(slotSize), s.NoShrink(true)).PassThrough(true).Children(func() {
		if token == "antigravity" {
			ui.Image(assets.AntigravityColor).Style(s.Position(s.Absolute), s.Left(left), s.Top(top), s.Width(iconW), s.Height(iconH)).PassThrough(true)
			return
		}
		ink := mobileHarnessAdaptiveBrandColor(token, mobilePalette.secondary)
		ui.Icon(mobileHarnessSymbol(token)).Style(s.Position(s.Absolute), s.Left(left), s.Top(top), s.Width(iconW), s.Height(iconH), s.TextColor(ink)).PassThrough(true)
	})
}

func mobileSessionHarnessToken(harnessID, descriptorIcon string) string {
	if descriptorIcon != "" {
		return descriptorIcon
	}
	switch harnessID {
	case "claude", "claudecode", "anthropic":
		return "claude"
	case "codex", "openai":
		return "openai"
	case "deepseek":
		return "deepseek"
	case "antigravity":
		return "antigravity"
	}
	return ""
}

const mobileSessionMarkerSlot float32 = 20

var mobileHarnessColorAnim = ui.Animate(&ui.Transition{
	Animation: mobileNonMotion(220 * time.Millisecond),
	Colors:    true,
})

// renderMobileSessionHarnessMarker mirrors the Mac sidebar's 4-harness native
// brand color attention state with smooth read-to-gray fading and corner micro-dot.
func renderMobileSessionHarnessMarker(p colors, title string, font ui.Font, token string, pending int, active, liveActive, unread, failed, completed bool, dotCutout s.Color) {
	renderMobileSessionHarnessMarkerReactive(
		token,
		func() int { return pending },
		func() bool { return active },
		func() bool { return liveActive },
		func() bool { return unread },
		func() bool { return failed },
		func() bool { return completed },
		dotCutout,
	)
}

// renderMobileSessionHarnessMarkerReactive renders the harness marker driven by
// reactive getters so per-session signal updates transition colors/dots smoothly
// without rebuilding the enclosing row.
func renderMobileSessionHarnessMarkerReactive(
	token string,
	pendingFn func() int,
	activeFn, liveActiveFn, unreadFn, failedFn, completedFn func() bool,
	dotCutout s.Color,
) {
	c := ui.Current()
	const slotSize = mobileSessionMarkerSlot
	mutedColor := mobilePalette.secondary.Alpha(.72)
	isColored := ui.NewMemo(func() bool {
		return pendingFn() > 0 || activeFn() || failedFn() || (completedFn() && unreadFn())
	})

	// Optical sizing per harness for iOS's 15pt title line inside the 20×20 slot.
	iconW, iconH := float32(17), float32(17)
	switch token {
	case "deepseek":
		iconW, iconH = 19, 14.2
	case "antigravity":
		iconW, iconH = 17, 16.1
	}
	left := (slotSize - iconW) / 2
	top := (slotSize - iconH) / 2

	slot := ui.Box().Key("m-harness-slot").Style(s.Width(slotSize), s.Height(slotSize), s.NoShrink(true)).PassThrough(true)
	slot.Children(func() {
		if token == "antigravity" {
			mix := ui.AnimateTo(func() float32 {
				if isColored.Get() {
					return 1
				}
				return 0
			}, mobileNonMotion(220*time.Millisecond))
			ui.Show(func() bool { return mix.Get() < 1 }, func() {
				ui.Icon(assets.AntigravityMonoTight).Key("m-agy-mono").Style(
					s.Position(s.Absolute), s.Left(left), s.Top(top),
					s.Width(iconW), s.Height(iconH), s.TextColor(mutedColor),
					ui.LiveOpacity(func() float32 { return 1 - mix.Get() }),
				).PassThrough(true)
			})
			ui.Show(func() bool { return mix.Get() > 0 }, func() {
				ui.Image(assets.AntigravityColor).Key("m-agy-color").Style(
					s.Position(s.Absolute), s.Left(left), s.Top(top),
					s.Width(iconW), s.Height(iconH),
					ui.LiveOpacity(mix),
				).PassThrough(true)
			})
		} else {
			var icon *ui.SVG
			switch token {
			case "openai":
				icon = assets.OpenAITight
			case "deepseek":
				icon = assets.DeepSeekTight
			case "claude":
				icon = assets.Claude
			default:
				icon = mobileHarnessSymbol(token)
			}
			brandColor := mobileHarnessAdaptiveBrandColor(token, mobilePalette.ink)
			ui.Icon(icon).Key("m-harness-glyph").Style(
				s.Position(s.Absolute), s.Left(left), s.Top(top),
				s.Width(iconW), s.Height(iconH),
				s.TextColor(func() s.Color {
					if isColored.Get() {
						return brandColor
					}
					return mutedColor
				}),
				mobileHarnessColorAnim,
			).PassThrough(true)
		}

		type dotSpec struct {
			show      bool
			color     s.Color
			breathing bool
		}
		dotMemo := ui.NewMemo(func() dotSpec {
			switch {
			case pendingFn() > 0:
				return dotSpec{show: true, color: mobilePalette.warning}
			case activeFn():
				if liveActiveFn() {
					return dotSpec{show: true, color: mobilePalette.active, breathing: !c.Preferences().ReduceMotion}
				}
				return dotSpec{show: true, color: mobilePalette.secondary}
			case failedFn():
				return dotSpec{show: true, color: mobilePalette.diffRemoved}
			default:
				return dotSpec{}
			}
		})
		ui.Show(func() bool { return dotMemo.Get().show }, func() {
			// 6.2pt opaque cutout ring with a crisp 4.0pt inner status indicator.
			dot := ui.Box().Key("m-harness-dot").Style(s.Position(s.Absolute), s.Right(-1), s.Bottom(-1), s.Width(6.2), s.Height(6.2)).PassThrough(true)
			dot.Draw(func(painter *ui.Painter, r ui.Rect) {
				spec := dotMemo.Peek()
				painter.Fill(r, dotCutout, r.H/2)
				inner := ui.Rect{X: r.X + 1.1, Y: r.Y + 1.1, W: r.W - 2.2, H: r.H - 2.2}
				painter.Fill(inner, mobileBreathingInk(painter, spec.color, spec.breathing), inner.H/2)
			})
			ui.Effect(func() {
				dotMemo.Get()
				dot.Repaint()
			})
		})
	})
}

const (
	toolbarIconSize float32 = 19
	inlineIconSize  float32 = 16
	pickerIconSize  float32 = 12
)

func iconButton(title string, icon *ui.SVG, size float32, onClick func()) ui.Element {
	return mobileButton(title, onClick).Style(
		s.Width(mobileTapSize), s.Height(mobileTapSize), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(size), s.Height(size), s.TextColor(mobilePalette.ink)).PassThrough(true)
	})
}

type glyphReference struct {
	font   ui.Font
	sample string
}

type inlineGlyphMetrics struct {
	center, ascent, descent float32
}

var textCenters sync.Map
var symbolCenters sync.Map

// Preserve the first line's baseline with optical centering against either
// the Latin cap height or the visible body of the Han fallback font.
func inlineGlyphReference(label string, font ui.Font) inlineGlyphMetrics {
	sample := "H"
	for _, r := range label {
		if unicode.Is(unicode.Han, r) {
			sample = "国"
			break
		}
	}
	key := glyphReference{font, sample}
	if metrics, ok := textCenters.Load(key); ok {
		return metrics.(inlineGlyphMetrics)
	}
	ink := font.InkBounds(sample)
	layout := ui.ShapeText(sample, fontStyleAttr(font), 0)
	var asc, desc float32
	if len(layout.Lines) > 0 {
		asc, desc = layout.Lines[0].Ascent, layout.Lines[0].Descent
	}
	m := inlineGlyphMetrics{ink.Y + ink.H/2, asc, desc}
	textCenters.Store(key, m)
	return m
}

func inkCenterOffset(label string, font ui.Font) float32 {
	m := inlineGlyphReference(label, font)
	return m.center + (m.ascent-m.descent)/2
}

// An SVG's painted strokes may be centered away from the viewBox midpoint.
func paintCenteredSymbol(p *ui.Painter, icon *ui.SVG, r ui.Rect, ink s.Color) {
	center, ok := symbolCenters.Load(icon)
	if !ok {
		const resolution = 128
		img := icon.Image(resolution, resolution, color.White)
		left, top, right, bottom := resolution, resolution, -1, -1
		for y := range resolution {
			for x := range resolution {
				if img.RGBAAt(x, y).A >= 64 {
					left, right = min(left, x), max(right, x)
					top, bottom = min(top, y), max(bottom, y)
				}
			}
		}
		delta := ui.Point{}
		if right >= left {
			delta = ui.Point{X: .5 - float32(left+right+1)/(2*resolution), Y: .5 - float32(top+bottom+1)/(2*resolution)}
		}
		center, _ = symbolCenters.LoadOrStore(icon, delta)
	}
	delta := center.(ui.Point)
	r.X += delta.X * r.W
	r.Y += delta.Y * r.H
	p.Icon(icon, r, ink)
}

func alignedSymbol(icon *ui.SVG, labelText string, font ui.Font, size float32, color s.Color) ui.Element {
	if c := ui.TryCurrent(); font.Family == "" && c != nil {
		font.Family = c.Theme().Font
	}
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).PassThrough(true).Draw(func(p *ui.Painter, r ui.Rect) {
		r.Y += inkCenterOffset(labelText, font)
		paintCenteredSymbol(p, icon, r, color)
	})
}

// inlineIconText renders an optically baseline-aligned icon inline with text
// using MyGo 1.0 RichText + inline Box + BaselineShift (zero DrawObjects).
func inlineIconText(icon *ui.SVG, labelText string, font ui.Font, size, gap float32, color s.Color) ui.Element {
	if c := ui.TryCurrent(); font.Family == "" && c != nil {
		font.Family = ui.Untrack(c.Theme).Font
	}
	m := inlineGlyphReference(labelText, font)
	return ui.RichText(func() {
		ui.Box().Style(
			s.Width(size),
			s.Height(size),
			s.MarginEnd(gap),
			s.BaselineShift(-m.center-size/2),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			paintCenteredSymbol(p, icon, r, color)
		})
		ui.Text(labelText)
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(mobileStatusLineHeight(font)),
		s.SingleLine(true),
		s.TextColor(color),
	).Label(labelText)
}

const transcriptGlyphSlot = conversationui.ActivityGlyphSlot

func transcriptGlyph(label string, font ui.Font, slot, size float32, draw func(*ui.Painter, ui.Rect)) ui.Element {
	text, _ := transcriptGlyphWithBox(label, font, slot, size, draw)
	return text
}

// A changing glyph must invalidate the inline drawing node. Repainting
// RichText alone can reuse the previous frame's cached box.
func transcriptGlyphWithBox(label string, font ui.Font, slot, size float32, draw func(*ui.Painter, ui.Rect)) (ui.Element, ui.Element) {
	m := inlineGlyphReference(label, font)
	var box ui.Element
	text := ui.RichText(func() {
		ui.Box().Ref(&box).Style(
			s.Width(slot),
			s.Height(m.ascent+m.descent),
			s.BaselineShift(-m.descent),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			draw(p, ui.Rect{
				X: r.X + (slot-size)/2,
				Y: r.Y + m.ascent + m.center - size/2,
				W: size,
				H: size,
			})
		})
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(mobileStatusLineHeight(font)),
		s.SingleLine(true),
		s.NoShrink(true),
	).Role(ui.RoleNone).PassThrough(true)
	return text, box
}

func transcriptSymbol(icon *ui.SVG, label string, font ui.Font, size float32, ink s.Color) ui.Element {
	return transcriptGlyph(label, font, transcriptGlyphSlot, size, func(p *ui.Painter, r ui.Rect) {
		paintCenteredSymbol(p, icon, r, ink)
	})
}

func mobileActivityLabel(icon *ui.SVG, text string, attrs ...s.Attr) ui.Element {
	font := mobileStatusFont(mobileToolTextSize)
	var caption ui.Element
	ui.Row().Style(s.Align(s.Baseline), s.Gap(mobileToolSummaryGap)).Style(attrs...).Children(func() {
		mobileToolGlyph(icon, text, font)
		caption = label(text, mobileToolTextSize, mobilePalette.secondary).Style(s.Font(font.Family), s.FixedLineHeight(mobileStatusLineHeight(font)), s.MinWidth(0), s.Shrink(1))
	})
	return caption
}

func mobileDisclosureChevron(title string, font ui.Font, icon *ui.SVG) ui.Element {
	const size = conversationui.ActivityChevronSize
	return transcriptGlyph(title, font, size, size, func(p *ui.Painter, r ui.Rect) {
		paintCenteredSymbol(p, icon, r, mobilePalette.secondary)
	})
}

var mobileBreathingEpoch = time.Now()

func mobileBreathingInk(p *ui.Painter, ink s.Color, pulse bool) s.Color {
	return mobileBreathingInkAt(p, ink, pulse, mobileBreathingEpoch)
}

func transcriptStatusDot(label string, font ui.Font, ink s.Color, live bool) ui.Element {
	c := ui.TryCurrent()
	const size = 6
	pulse := live && (c == nil || !ui.Untrack(c.Preferences).ReduceMotion)
	return transcriptGlyph(label, font, transcriptGlyphSlot, size, func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, mobileBreathingInk(p, ink, pulse), size/2)
	})
}

func iconAction(title, accessibleName string, before *ui.SVG, beforeSize float32, after *ui.SVG, afterSize, fontSize float32, weight int, onClick func()) ui.Element {
	c := ui.TryCurrent()
	textScale := float32(1)
	if c != nil {
		textScale = c.Preferences().TextScale
	}
	font := ui.Font{Size: fontSize * textScale, Weight: weight}
	return mobileButton(accessibleName, onClick).Style(s.Padding(0, 12, 0, 12), s.Gap(7), s.Align(s.Center)).
		Children(func() {
			if before != nil {
				alignedSymbol(before, title, font, beforeSize, mobilePalette.ink)
			}
			oneLine(title, fontSize, mobilePalette.ink).Style(s.FontWeight(s.Weight(weight)), s.Shrink(1)).PassThrough(true)
			if after != nil {
				alignedSymbol(after, title, font, afterSize, mobilePalette.secondary)
			}
		})
}

// UIKit receives a template at 3× and lays it out in its native toolbar.
func toolbarImage(symbol *ui.SVG) []byte {
	return nativeIconImage(symbol, int(toolbarIconSize))
}

func tabIconImage(symbol *ui.SVG) []byte {
	return nativeIconImage(symbol, 24)
}

func nativeIconImage(symbol *ui.SVG, points int) []byte {
	var pngData bytes.Buffer
	size := points * 3
	if err := png.Encode(&pngData, symbol.Image(size, size, color.Black)); err != nil {
		return nil
	}
	return pngData.Bytes()
}

func toolbarButton(title string, symbol *ui.SVG, activate func()) ui.Element {
	return floatingSurface(iconButton(title, symbol, toolbarIconSize, activate), pillRadius)
}
