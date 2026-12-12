package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func (v *View) resetSearchRequest() {
	v.searchRequest++
	v.searchSent, v.searchProblem = "", ""
	v.searchPending, v.searchFailed = 0, 0
	v.searchCursor = ""
}

func (v *View) toggleSearch() {
	v.searchOpen = !v.searchOpen
	v.resetSearchRequest()
	sig := v.signals()
	sig.searchOpen.Set(v.searchOpen)
	if v.searchOpen && v.searchInput != nil && v.searchInput.Valid() {
		v.searchInput.Focus()
	}
	v.Sync()
}

func (v *View) requestSearch(query string) {
	c := n.TryCurrent()
	if c == nil {
		c = v.uiContext()
	}
	v.resetSearchRequest()
	v.searchSent = query
	v.searchResultsQuery, v.searchResults = "", nil
	if v.Controller == nil {
		v.searchProblem = "没有可搜索的设备"
		v.Sync()
		return
	}
	request := v.searchRequest
	apply := func(update app.SearchProgress) {
		if !v.searchOpen || request != v.searchRequest || query != strings.TrimSpace(v.searchText) {
			return
		}
		v.searchResults, v.searchResultsQuery = update.Results, query
		v.searchPending, v.searchFailed = update.Pending, update.Failed
		if update.Error != nil {
			v.searchProblem = "搜索失败"
		}
	}
	v.searchPending = 1
	if !v.do(app.Job{
		Method: "session.search", Input: protocol.SearchQuery{Query: query},
		SearchProgress: func(_ *app.Model, update app.SearchProgress) { apply(update) },
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			var results []domain.SearchResult
			if err == nil {
				err = json.Unmarshal(body, &results)
			}
			apply(app.SearchProgress{Results: results, Error: err})
		},
	}) {
		v.searchSent = ""
		v.searchPending = 0
		v.searchProblem = "搜索繁忙"
		if c != nil {
			c.After(100*time.Millisecond, func() {
				if v.searchOpen && strings.TrimSpace(v.searchText) == query && v.searchSent != query {
					v.requestSearch(query)
				}
			})
		}
	}
	v.Sync()
}

func (v *View) searchControl(_ *n.Theme) {
	c := n.Current()
	sig := v.signals()
	openSig := sig.searchOpen
	trackPopupOpen(openSig)

	n.Watch(openSig.Get, func(on, was bool) {
		v.searchOpen = on
		if was && !on {
			v.resetSearchRequest()
			v.searchInput = nil
			v.searchList = nil
			v.Sync()
		}
	})

	trigger := iconButton(searchIcon, "搜索")
	trigger.OnClick(func() {
		v.toggleSearch()
	})

	n.PopoverBase(trigger, openSig, func(panel n.Element) {
		size := c.Size()
		querySig := v.stringSignal("search-query", &v.searchText)
		cursorSig := n.NewSignal(v.searchCursor)
		inputFocused := n.NewSignal(true)

		runQuery := func(raw string) {
			v.searchText = raw
			query := strings.TrimSpace(raw)
			if query == "" {
				if v.searchSent != "" {
					v.resetSearchRequest()
					v.Sync()
				}
			} else if v.searchSent != query && (v.Controller != nil || v.searchResultsQuery != query) {
				v.requestSearch(query)
			}
		}

		// Trigger initial query when popover opens if searchText is non-empty.
		runQuery(querySig.Peek())

		resultsFn := func() []domain.SearchResult {
			sig.searchRev.Get()
			sig.sidebarRev.Get()
			query := strings.TrimSpace(querySig.Get())
			if query == "" {
				var results []domain.SearchResult
				for i := len(v.Model.Snapshot.Sessions) - 1; i >= 0; i-- {
					s := v.Model.Snapshot.Sessions[i]
					archived := s.Archived
					for _, w := range v.Model.Snapshot.Workspaces {
						if w.ID == s.WorkspaceID {
							archived = archived || w.Archived
						}
					}
					results = append(results, domain.SearchResult{
						SessionID:   s.ID,
						WorkspaceID: s.WorkspaceID,
						Title:       s.Title,
						Archived:    archived,
					})
				}
				return results
			}
			if v.searchResultsQuery == query {
				return v.searchResults
			}
			return nil
		}

		targetHeightFn := func() float32 {
			results := resultsFn()
			resultHeight := float32(0)
			for _, result := range results {
				resultHeight += 52
				if result.Snippet != "" {
					resultHeight += 20
				}
			}
			height := size.Get().Height
			return min(resultHeight, 360, max(52, height-mainToolbarHeight-90))
		}
		heightAnim := n.AnimateTo(targetHeightFn, motionAnimation(160*time.Millisecond))

		panel.Key("search-panel").Style(
			style.Width(func() style.Length { return style.Px(min(560, max(240, size.Get().Width-40))) }),
			style.Padding(10),
			style.Gap(6),
			style.Radius(10),
			style.Background(colorRaised),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 5, Blur: 18, Spread: 0, Color: style.RGBA(0, 0, 0, .14)}),
			popupMotionStyle(),
		).Children(func() {
			field := textField(querySig).
				Placeholder("搜索会话与对话内容…").
				OnChange(func() {
					cursorSig.Set("")
					v.searchCursor = ""
					runQuery(querySig.Peek())
				}).
				OnTextKey(func(key n.TextKey) bool {
					query := strings.TrimSpace(querySig.Peek())
					results := n.Untrack(resultsFn)
					if key.Mods != 0 || !v.searchOpen || len(results) == 0 || strings.TrimSpace(key.Text()) != query {
						return false
					}
					index := slices.IndexFunc(results, func(r domain.SearchResult) bool { return r.SessionID == v.searchCursor })
					switch key.Key {
					case n.KeyDown:
						index = min(index+1, len(results)-1)
					case n.KeyUp:
						if index < 0 {
							index = len(results)
						}
						index = max(0, index-1)
					case n.KeyEnter:
						v.openSearchResult(results[max(0, index)])
						return true
					default:
						return false
					}
					v.searchCursor = results[index].SessionID
					cursorSig.Set(v.searchCursor)
					if v.searchList != nil {
						v.searchList.ScrollTo(index, 0)
					}
					return true
				})
			field.Style(style.Width(style.Fill), style.Height(32), style.FontSize(13)).
				Label("搜索会话").
				AutoFocus().
				OnFocus(func(on bool) { inputFocused.Set(on) })
			v.searchInput = field

			statusFn := func() string {
				sig.searchRev.Get()
				results := resultsFn()
				status := v.searchProblem
				if v.searchFailed > 0 && status == "" {
					status = "部分设备搜索失败，结果可能不完整"
				}
				if v.searchPending > 0 {
					if len(results) == 0 {
						status = "正在搜索…"
					} else {
						status = "正在搜索其他设备…"
					}
				}
				if len(results) == 0 && status == "" {
					status = "没有匹配的会话"
				}
				return status
			}

			n.Show(func() bool { return statusFn() != "" }, func() {
				n.Row().Style(style.Width(style.Fill), style.Padding(4, 8), style.Align(style.Center), style.Gap(8)).Children(func() {
					n.Text(statusFn).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1)).Role(n.RoleStatus)
					n.Show(func() bool {
						sig.searchRev.Get()
						return v.searchPending == 0 && (v.searchProblem != "" || v.searchFailed > 0)
					}, func() {
						configurationAction("重试搜索").OnClick(func() {
							v.requestSearch(strings.TrimSpace(querySig.Peek()))
						})
					})
				})
			})

			v.searchList = n.List(resultsFn, func(r domain.SearchResult) string {
				return fmt.Sprintf("%s:%s:%d:%d:%s", r.SessionID, r.ItemID, r.MatchStart, r.MatchEnd, r.Snippet)
			}, func(r domain.SearchResult, _ n.ListRow) {
				workspace, device := "", ""
				for _, w := range v.Model.Snapshot.Workspaces {
					if w.ID == r.WorkspaceID {
						workspace = w.Name
						device = v.Model.DeviceName(w.DeviceID)
						break
					}
				}
				isSelected := func() bool {
					return inputFocused.Get() && cursorSig.Get() == r.SessionID
				}
				row := control().Style(
					style.Width(style.Fill),
					style.Padding(8),
					style.Radius(6),
					style.Background(func() style.Color {
						if isSelected() {
							return style.Palette.Selection
						}
						return style.Transparent
					}),
				).Label("搜索结果：" + r.Title + "，" + workspace).AccessSelected(isSelected)
				row.Children(func() {
					n.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						n.Text(r.Title).Style(style.SingleLine(true), style.FontSize(13))
						metadata := workspace + " · " + device
						if r.Archived {
							metadata += " · 已归档"
						}
						n.Text(metadata).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
						if r.Snippet != "" {
							n.Text(r.Snippet).Style(style.SingleLine(true), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						}
					})
				})
				row.OnClick(func() {
					v.openSearchResult(r)
				})
			}).Style(
				style.Width(style.Fill),
				style.Height(func() style.Length { return style.Px(heightAnim.Get()) }),
			)
		})
	})
}

func (v *View) openSearchResult(r domain.SearchResult) {
	v.workspaceEditor = nil
	v.navigateSession(r.SessionID, r.WorkspaceID)
	v.devices, v.searchOpen, v.branchOpen = false, false, false
	v.signals().searchOpen.Set(false)
	v.signals().branchOpen.Set(false)
	v.splitRoot().prepareSecondary()
	pane := v.focusedView()
	pane.focusComposer = true
	pane.closeConversationFindFor(r.SessionID)
	if r.ItemID != "" {
		s := pane.findState()
		s.mode, s.focus, s.placement = findPassive, false, findAwaitingHistory
		s.query, s.compiled, s.cache = v.searchResultsQuery, "", nil
		s.result, s.target = r, findTarget{}
		pane.bump(pane.signals().findRev)
	}
	v.Sync()
}
