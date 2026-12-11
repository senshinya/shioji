package assets

import (
	_ "embed"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DeepSeek official brand asset, with the original shape and theme-controlled ink.
// https://github.com/deepseek-ai/awesome-deepseek-integration/blob/main/docs/_logo%20svg/ICON.svg
//
//go:embed deepseek-monochrome.svg
var deepSeekSVG []byte

var DeepSeek = ui.MustParseSVG(deepSeekSVG)

// Claude's original mark with theme-controlled ink.
// Source: https://github.com/pingdotgg/t3code/blob/cef38e408d45b74a02f99da0ed3d400d97fd4182/apps/marketing/public/harnesses/claude-ai-icon.svg
//
//go:embed claude-monochrome.svg
var claudeSVG []byte

var Claude = ui.MustParseSVG(claudeSVG)

// Google Antigravity official full-color mark (gradient-composed for MyGo native SVG rendering).
// Source: https://antigravity.google/press
//
//go:embed antigravity-full-color.svg
var antigravityColorSVG []byte

var AntigravityColor = ui.MustParseSVG(antigravityColorSVG)

// Optically aligned tight-viewBox marks so Claude, OpenAI, DeepSeek and Antigravity
// share identical visible mass inside a 16×16 session-row slot across Mac and iOS.
var (
	OpenAITight          = ui.MustParseSVG([]byte(`<svg width="16" height="16" viewBox="118.557 119.958 484.139 479.818" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M304.246 294.611V249.028C304.246 245.189 305.687 242.309 309.044 240.392L400.692 187.612C413.167 180.415 428.042 177.058 443.394 177.058C500.971 177.058 537.44 221.682 537.44 269.182C537.44 272.54 537.44 276.379 536.959 280.218L441.954 224.558C436.197 221.201 430.437 221.201 424.68 224.558L304.246 294.611ZM518.245 472.145V363.224C518.245 356.505 515.364 351.707 509.608 348.349L389.174 278.296L428.519 255.743C431.877 253.826 434.757 253.826 438.115 255.743L529.762 308.523C556.154 323.879 573.905 356.505 573.905 388.171C573.905 424.636 552.315 458.225 518.245 472.141V472.145ZM275.937 376.182L236.592 353.152C233.235 351.235 231.794 348.354 231.794 344.515V238.956C231.794 187.617 271.139 148.749 324.4 148.749C344.555 148.749 363.264 155.468 379.102 167.463L284.578 222.164C278.822 225.521 275.942 230.319 275.942 237.039V376.186L275.937 376.182ZM360.626 425.122L304.246 393.455V326.283L360.626 294.616L417.002 326.283V393.455L360.626 425.122ZM396.852 570.989C376.698 570.989 357.989 564.27 342.151 552.276L436.674 497.574C442.431 494.217 445.311 489.419 445.311 482.699V343.552L485.138 366.582C488.495 368.499 489.936 371.379 489.936 375.219V480.778C489.936 532.117 450.109 570.985 396.852 570.985V570.989ZM283.134 463.99L191.486 411.211C165.094 395.854 147.343 363.229 147.343 331.562C147.343 294.616 169.415 261.509 203.48 247.593V356.991C203.48 363.71 206.361 368.508 212.117 371.866L332.074 441.437L292.729 463.99C289.372 465.907 286.491 465.907 283.134 463.99ZM277.859 542.68C223.639 542.68 183.813 501.895 183.813 451.514C183.813 447.675 184.294 443.836 184.771 439.997L279.295 494.698C285.051 498.056 290.812 498.056 296.568 494.698L417.002 425.127V470.71C417.002 474.549 415.562 477.429 412.204 479.346L320.557 532.126C308.081 539.323 293.206 542.68 277.854 542.68H277.859ZM396.852 599.776C454.911 599.776 503.37 558.513 514.41 503.812C568.149 489.896 602.696 439.515 602.696 388.176C602.696 354.587 588.303 321.962 562.392 298.45C564.791 288.373 566.231 278.296 566.231 268.224C566.231 199.611 510.571 148.267 446.274 148.267C433.322 148.267 420.846 150.184 408.37 154.505C386.775 133.392 357.026 119.958 324.4 119.958C266.342 119.958 217.883 161.22 206.843 215.921C153.104 229.837 118.557 280.218 118.557 331.557C118.557 365.146 132.95 397.771 158.861 421.283C156.462 431.36 155.022 441.437 155.022 451.51C155.022 520.123 210.682 571.466 274.978 571.466C287.931 571.466 300.407 569.549 312.883 565.228C334.473 586.341 364.222 599.776 396.852 599.776Z"/></svg>`))
	DeepSeekTight        = ui.MustParseSVG([]byte(`<svg width="16" height="12" viewBox="0 0 71.69 52.76" xmlns="http://www.w3.org/2000/svg"><path d="M523.77,276.34c-.76-.38-1.08.33-1.53.69a4,4,0,0,0-.41.41,5.07,5.07,0,0,1-4.1,1.87,8,8,0,0,0-6.46,2.53,5.82,5.82,0,0,0-3.72-4.62,6.39,6.39,0,0,1-2.85-1.94,7.76,7.76,0,0,1-.92-2.31c-.16-.48-.32-1-.87-1.05s-.83.41-1.07.82a11,11,0,0,0-1.26,5.5,11.9,11.9,0,0,0,5.49,10.14.75.75,0,0,1,.39,1c-.25.84-.54,1.65-.79,2.49-.17.53-.41.65-1,.42a16.63,16.63,0,0,1-5.18-3.52c-2.56-2.48-4.88-5.21-7.76-7.35-.68-.5-1.36-1-2.06-1.41-2.94-2.86.39-5.2,1.16-5.48s.28-1.29-2.33-1.28-5,.88-8,2a8.23,8.23,0,0,1-1.39.41,28.67,28.67,0,0,0-8.61-.3,18.57,18.57,0,0,0-13.44,7.83c-4,5.47-4.91,11.67-3.76,18.15a27.68,27.68,0,0,0,10,16.88,26.8,26.8,0,0,0,19.23,6.39c4.43-.25,9.36-.84,14.92-5.55a13.84,13.84,0,0,0,5.32,1.18,17.24,17.24,0,0,0,5.09-.38c2.2-.46,2.05-2.5,1.25-2.87-6.43-3-5-1.78-6.3-2.77,3.27-3.87,8.2-7.89,10.13-20.92a12.44,12.44,0,0,0,0-2.52c0-.51.1-.71.68-.76a12.55,12.55,0,0,0,4.62-1.42c4.17-2.28,5.85-6,6.25-10.51A1.57,1.57,0,0,0,523.77,276.34Zm-36.34,40.37c-6.24-4.9-9.27-6.52-10.52-6.45s-1,1.41-.7,2.28a8.49,8.49,0,0,0,1.11,2.21,1.14,1.14,0,0,1-.34,1.8c-2,1.24-5.5-.42-5.66-.5a26.08,26.08,0,0,1-9.87-9.88,30.15,30.15,0,0,1-3.87-13.39c-.06-1.15.28-1.56,1.42-1.77a14.31,14.31,0,0,1,4.57-.11,28.56,28.56,0,0,1,16.33,8.29,54.06,54.06,0,0,1,6.58,8.63,41.46,41.46,0,0,0,7.41,8.71,24.36,24.36,0,0,0,2.66,2C494.16,318.82,490.16,318.87,487.43,316.71Zm3-19.23a.92.92,0,0,1,.92-.92.83.83,0,0,1,.32.06.8.8,0,0,1,.34.22.9.9,0,0,1,.25.64.92.92,0,0,1-1.83,0Zm9.29,4.76a5.27,5.27,0,0,1-1.77.48,3.75,3.75,0,0,1-2.38-.76,3.57,3.57,0,0,1-1.65-2.26,5.16,5.16,0,0,1,0-1.76,2,2,0,0,0-.71-2.17,3.1,3.1,0,0,0-2.06-.59,1.63,1.63,0,0,1-.76-.24.75.75,0,0,1-.34-1.07,3.47,3.47,0,0,1,.57-.62,3.9,3.9,0,0,1,3.43,0,10,10,0,0,1,3,2.34,18.62,18.62,0,0,1,2,2.73,10.9,10.9,0,0,1,1.33,2.53C500.65,301.47,500.4,302,499.71,302.24Z" transform="translate(-452.83 -271.91)" fill="currentColor"/></svg>`))
	AntigravityMonoTight = ui.MustParseSVG([]byte(`<svg width="16" height="16" viewBox="20 24 140 132" xmlns="http://www.w3.org/2000/svg"><path d="M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z" fill="currentColor"/></svg>`))
)

// HarnessBrandColor returns the native brand ink color for attention/active/unread
// session icons. Antigravity uses AntigravityColor rendered with ui.Image instead.
func HarnessBrandColor(icon string, dark bool) (s.Color, bool) {
	switch icon {
	case "claude":
		return s.Hex("#D97757"), true
	case "openai":
		if dark {
			return s.Hex("#FFFFFF"), true
		}
		return s.Hex("#000000"), true
	case "deepseek":
		return s.Hex("#4D6BFE"), true
	default:
		return s.Color{}, false
	}
}

const DefaultProfileIcon = "openai"

var ProfileIconChoices = [...]struct{ ID, Name string }{
	{DefaultProfileIcon, "Codex"},
	{"deepseek", "DeepSeek"},
	{"antigravity", "Antigravity"},
	{"claude", "Anthropic"},
}

var profileSymbols = map[string]*ui.SVG{
	"profile-sliders":  profileSymbol("M3 6h14M3 14h14M6 4v4M14 12v4"),
	"profile-terminal": profileSymbol("M3 4h14v12H3zM6 8l2 2-2 2M11 12h3"),
	"profile-code":     profileSymbol("m7 6-4 4 4 4m6-8 4 4-4 4m-2-10-2 12"),
	"profile-cube":     profileSymbol("m10 3 6 3.5v7L10 17l-6-3.5v-7L10 3ZM4 6.5l6 3.5 6-3.5M10 10v7"),
	"profile-spark":    profileSymbol("M10 3c.5 4 3 6.5 7 7-4 .5-6.5 3-7 7-.5-4-3-6.5-7-7 4-.5 6.5-3 7-7Z"),
	"profile-bolt":     profileSymbol("m11 2-7 10h5l-1 6 8-10h-6l1-6Z"),
	"profile-orbit":    profileSymbol("M10 8a2 2 0 1 0 0 4 2 2 0 0 0 0-4ZM4 14c-2-2 1-6 4-8s7-2 8 0-1 6-4 8-7 2-8 0Z"),
}

func ProfileSymbol(id string) *ui.SVG { return profileSymbols[id] }

func profileSymbol(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" stroke-linecap="round" d="` + path + `"/></svg>`))
}
