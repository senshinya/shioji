package ui

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"math"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
	"time"
)

var diffSwapIcon = svg("M3 6h14m-3-3 3 3-3 3M17 14H3m3-3-3 3 3 3")

func diffEndpointName(endpoint domain.DiffEndpoint) string {
	if endpoint.Kind == "worktree" {
		return "工作目录"
	}
	if endpoint.Kind == "empty" {
		return "空版本"
	}
	if endpoint.Name != "" {
		return endpoint.Name
	}
	return "HEAD"
}
func diffEndpointDescription(endpoint domain.DiffEndpoint) string {
	name := diffEndpointName(endpoint)
	if endpoint.Kind == "worktree" {
		return name + " · " + endpoint.Branch + "，基于 " + endpoint.Commit
	}
	if endpoint.Commit != "" {
		name += " @ " + endpoint.Commit
	}
	return name
}
func unpinDiffComparison(pair domain.DiffComparison) domain.DiffComparison {
	pair.Repository = ""
	for _, endpoint := range []*domain.DiffEndpoint{&pair.Base, &pair.Target} {
		endpoint.Commit = ""
		if endpoint.Kind == "empty" {
			endpoint.Kind = "head"
		}
	}
	return pair
}
func (s *changesState) installDiff(versions domain.FileVersions) {
	previous := s.Versions
	s.receiveFile(versions)
	if s.Diff == nil || s.Diff.Old == nil || previous.Path != versions.Path || previous.Comparison != versions.Comparison || versions.Unchanged || versions.Old == versions.New {
		s.Diff = &editor.DiffState{Old: editor.NewBuffer(versions.Old), New: editor.NewBuffer(versions.New), Layout: editor.DiffUnified, Wrap: true}
	} else {
		if previous.Old != versions.Old {
			s.Diff.Old.Set(versions.Old)
		}
		if previous.New != versions.New {
			s.Diff.New.Set(versions.New)
		}
	}
}

func (s *changesState) finishComparison() {
	s.PendingComparison = nil
	s.endLoad(false)
}

func (v *View) requestComparison(state *changesState, pair domain.DiffComparison) {
	if v.Controller == nil || !v.Model.Connected {
		return
	}
	state.ComparisonSequence++
	sequence, epoch := state.ComparisonSequence, v.Model.ConnectionEpoch
	state.FileSequence++
	state.PendingComparison = &pair
	state.comparisonEpoch = epoch
	state.beginLoad()
	v.bumpChanges(state)
	_, q := v.gitQuery()
	q.Comparison = &pair
	q.ReviewPath = state.Path
	if !v.do(app.Job{Method: "git.compare", Input: q, Apply: func(m *app.Model, data json.RawMessage, err error) {
		if sequence != state.ComparisonSequence {
			return
		}
		state.finishComparison()
		if epoch != m.ConnectionEpoch {
			v.bumpChanges(state)
			return
		}
		state.Updated = time.Now()
		if err != nil {
			state.failChanges(err)
			state.FailedComparison = &pair
			v.bumpChanges(state)
			return
		}
		var result domain.ComparisonResult
		if err = json.Unmarshal(data, &result); err != nil {
			state.failChanges(err)
			state.FailedComparison = &pair
			v.bumpChanges(state)
			return
		}
		state.Error = ""
		state.FailedComparison = nil
		state.Comparison = result.Comparison
		state.Files = result.Files
		state.endLoad(true)
		state.PinnedSnapshot = false
		// Returning to the list still leaves this comparison's file list valid.
		if result.Versions != nil && state.Path == q.ReviewPath {
			state.acceptComparedFile(*result.Versions)
		}
		v.bumpChanges(state)
	}}) {
		state.finishComparison()
		state.Error = "操作繁忙，请重试"
		state.FailedComparison = &pair
		v.bumpChanges(state)
	}
}
func (v *View) requestDiffRefs(state *changesState) {
	if v.Controller == nil || !v.Model.Connected || state.refsLoading {
		return
	}
	epoch := v.Model.ConnectionEpoch
	state.refsLoading = true
	v.bumpChanges(state)
	_, q := v.gitQuery()
	if !v.do(app.Job{Method: "git.refs", Input: q, Apply: func(m *app.Model, data json.RawMessage, err error) {
		state.refsLoading = false
		if epoch != m.ConnectionEpoch {
			v.bumpChanges(state)
			return
		}
		if err != nil {
			state.Error = err.Error()
			v.bumpChanges(state)
			return
		}
		var catalog domain.DiffRefCatalog
		if err = json.Unmarshal(data, &catalog); err != nil {
			state.Error = err.Error()
			v.bumpChanges(state)
			return
		}
		state.Refs = catalog.Refs
		state.refsEpoch = epoch
		v.bumpChanges(state)
	}}) {
		state.refsLoading = false
		v.bumpChanges(state)
	}
}
func (v *View) chooseDiffEndpoint(state *changesState, base bool, endpoint domain.DiffEndpoint) {
	pair := state.Comparison
	if state.PendingComparison != nil {
		pair = *state.PendingComparison
	}
	if base {
		pair.Base = endpoint
	} else {
		pair.Target = endpoint
	}
	state.BaseOpen, state.TargetOpen = false, false
	state.syncPickerSignals()
	v.requestComparison(state, unpinDiffComparison(pair))
}

type diffEndpointLabelItem struct {
	identity string
	endpoint domain.DiffEndpoint
}

func (v *View) diffComparisonBar(t *n.Theme, state *changesState, width float32) {
	c := n.Current()
	if state.Comparison.Base.Kind == "" {
		state.Comparison = domain.DefaultDiffComparison()
	}
	baseOpenSig := state.baseOpenSignal()
	targetOpenSig := state.targetOpenSignal()
	n.Watch(baseOpenSig.Get, func(open, _ bool) { state.BaseOpen = open })
	n.Watch(targetOpenSig.Get, func(open, _ bool) { state.TargetOpen = open })

	row := n.Row().Key("diff-comparison").Style(style.Width(style.Fill), style.Height(38), style.NoShrink(true), style.Padding(0, 12, 0, 12), style.Gap(4), style.Align(style.Center))
	slot := max(float32(40), (width-24-28-16-12)/2)
	row.Children(func() {
		n.Column().Style(style.Position(style.Absolute), style.Bottom(0), style.Left(0), style.Right(0), style.Height(1), style.Background(style.Palette.Border)).PassThrough(true)
		for i := 0; i < 2; i++ {
			base := i == 0
			label := "选择比较目标"
			openSig := targetOpenSig
			otherOpenSig := baseOpenSig
			if base {
				label = "选择比较基准"
				openSig = baseOpenSig
				otherOpenSig = targetOpenSig
			}
			button := control(5).Key(fmt.Sprintf("diff-endpoint-%d", i)).Style(style.Width(slot), style.Height(28), style.Radius(5)).Label(label).Tooltip(func() string {
				state.signal().Get()
				if base {
					return diffEndpointDescription(state.Comparison.Base)
				}
				return diffEndpointDescription(state.Comparison.Target)
			}).Children(func() {
				n.Icon(disclosureDown).Style(style.Width(10), style.Height(10), style.TextColor(style.Palette.TextMuted), style.Position(style.Absolute), style.Right(6), style.Top(9))
			})
			button.OnClick(func() {
				next := !openSig.Peek()
				openSig.Set(next)
				otherOpenSig.Set(false)
				state.RefSearch = ""
				state.refSearchSignal().Set("")
				if base {
					state.BaseOpen = next
					state.TargetOpen = false
				} else {
					state.TargetOpen = next
					state.BaseOpen = false
				}
				v.requestDiffRefs(state)
				v.bumpChanges(state)
			})
			v.diffEndpointMenu(t, button, state, base, openSig)
			if base {
				n.Dynamic(func() {
					state.signal().Get()
					if state.loading() {
						n.Column().Key("compare-loading").Style(style.Width(16), style.Height(20)).Children(func() { serviceSpinner("", n.Font{Family: t.Font, Size: 12}, t.TextMuted) })
					} else if state.Error != "" {
						retry := control(3).Key("compare-retry").Style(style.Width(16), style.Height(20)).Label("重试比较").Tooltip(state.Error).
							Disabled(!v.Model.Connected || v.Controller == nil).Children(func() {
							n.Text("!").Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
						})
						retry.OnClick(func() {
							pair := state.Comparison
							if state.FailedComparison != nil {
								pair = *state.FailedComparison
							}
							v.requestComparison(state, pair)
						})
					} else {
						n.Text("→").Style(style.Width(16), style.FontSize(12), style.TextAlign(style.Center), style.TextColor(style.Palette.TextMuted))
					}
				})
			}
		}
		iconButton(diffSwapIcon, "交换比较方向").Key("diff-swap").Style(style.Width(28), style.Height(28)).OnClick(func() {
			pair := state.Comparison
			if state.PendingComparison != nil {
				pair = *state.PendingComparison
			}
			pair.Base, pair.Target = pair.Target, pair.Base
			v.requestComparison(state, pair)
		})
		// Both names share this parent. Stable endpoint identities survive moving
		// between slots, so rapid reversal continues from the current position.
		n.For(func() []diffEndpointLabelItem {
			state.signal().Get()
			baseEp, targetEp := state.Comparison.Base, state.Comparison.Target
			same := baseEp.Kind == targetEp.Kind && baseEp.Name == targetEp.Name
			id0 := baseEp.Kind + ":" + baseEp.Name
			id1 := targetEp.Kind + ":" + targetEp.Name
			if same {
				id0 += "0"
				id1 += "1"
			}
			return []diffEndpointLabelItem{
				{identity: id0, endpoint: baseEp},
				{identity: id1, endpoint: targetEp},
			}
		}, func(it diffEndpointLabelItem) string {
			return it.identity
		}, func(it diffEndpointLabelItem) {
			slotIndex := func() float32 {
				state.signal().Get()
				baseEp, targetEp := state.Comparison.Base, state.Comparison.Target
				same := baseEp.Kind == targetEp.Kind && baseEp.Name == targetEp.Name
				id0 := baseEp.Kind + ":" + baseEp.Name
				if same {
					id0 += "0"
				}
				if it.identity == id0 {
					return 0
				}
				return 1
			}
			origin := int(slotIndex())
			position := n.AnimateTo(slotIndex, motionAnimation(260*time.Millisecond))
			label := n.Row().Key("endpoint-name:"+it.identity).Style(
				style.Position(style.Absolute),
				style.Width(max(0, slot-24)),
				style.Height(20),
				style.Gap(6),
				style.Align(style.Baseline),
				style.Left(func() style.Length {
					return style.Px(18 + position.Get()*(slot+24))
				}),
				style.Top(func() style.Length {
					arc := float32(0)
					if !c.Preferences().ReduceMotion {
						arc = float32(math.Sin(math.Pi*float64(position.Get()))) * 5
					}
					if origin == 0 {
						arc = -arc
					}
					return style.Px(9 + arc)
				}),
			).PassThrough(true).Label("比较名称:" + diffEndpointName(it.endpoint))
			label.Children(func() {
				icon := branchIcon
				if it.endpoint.Kind == "worktree" {
					icon = workspaceIcon
				}
				font := n.Font{Family: t.Font, Size: 12, Weight: 400}
				inlineSymbol(icon, diffEndpointName(it.endpoint), font, 14, style.Palette.TextMuted)
				n.Text(diffEndpointName(it.endpoint)).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.FixedLineHeight(20))
			})
		})
	})
}

type diffPickerRow struct {
	key   string
	group string
	ref   domain.DiffEndpoint
}

func (v *View) diffEndpointMenu(t *n.Theme, trigger n.Element, state *changesState, base bool, open *n.Signal[bool]) {
	searchSig := state.refSearchSignal()
	popover(trigger, open, func(panel n.Element) {
		panel.Style(
			style.Width(280), style.Padding(3), style.Gap(4), style.Radius(7),
			style.Background(colorRaised), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 16, Spread: 0, Color: style.RGBA(0, 0, 0, .12)}),
		).Children(func() {
			filteredChoices := func() []domain.DiffEndpoint {
				state.signal().Get()
				q := strings.ToLower(searchSig.Get())
				choices := []domain.DiffEndpoint{}
				for _, ref := range state.Refs {
					if strings.Contains(strings.ToLower(diffEndpointName(ref)+" "+ref.Branch), q) {
						choices = append(choices, ref)
					}
				}
				return choices
			}
			pickerRows := func() []diffPickerRow {
				choices := filteredChoices()
				rows := make([]diffPickerRow, 0, len(choices)+3)
				lastGroup := ""
				for _, ref := range choices {
					group := "当前仓库"
					if ref.Kind == "branch" {
						group = "本地分支"
					}
					if ref.Kind == "remote" {
						group = "远程分支"
					}
					if group != lastGroup {
						rows = append(rows, diffPickerRow{key: "group:" + group, group: group})
						lastGroup = group
					}
					rows = append(rows, diffPickerRow{key: "ref:" + ref.Kind + ":" + ref.Name, ref: ref})
				}
				return rows
			}

			var firstItemEl n.Element
			search := textField(searchSig).Placeholder("搜索分支…")
			search.OnChange(func() {
				state.RefSearch = searchSig.Peek()
			}).OnTextKey(func(key n.TextKey) bool {
				if key.Key == n.KeyDown {
					if firstItemEl != (n.Element{}) {
						firstItemEl.Focus()
					}
					return true
				}
				if key.Key == n.KeyEscape {
					open.Set(false)
					return true
				}
				if key.Key == n.KeyEnter {
					choices := filteredChoices()
					if len(choices) > 0 {
						v.chooseDiffEndpoint(state, base, choices[0])
						return true
					}
				}
				return false
			})
			search.AutoFocus().Style(style.Width(style.Fill), style.Height(28), style.FontSize(12)).Label("搜索比较分支")

			n.Show(func() bool {
				return len(filteredChoices()) == 0
			}, func() {
				n.Text(func() string {
					state.signal().Get()
					if state.refsLoading {
						return "读取分支…"
					}
					return "没有匹配的分支"
				}).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(6, 7))
			})

			refListHeight := n.AnimateTo(func() float32 {
				return min(272, float32(len(pickerRows()))*26)
			}, motionAnimation(160*time.Millisecond))

			n.Show(func() bool {
				return len(filteredChoices()) > 0
			}, func() {
				n.List(pickerRows, func(r diffPickerRow) string {
					return r.key
				}, func(row diffPickerRow, lr n.ListRow) {
					if row.group != "" {
						n.Text(row.group).Style(style.Height(24), style.Width(style.Fill), style.Padding(4, 7), style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted))
						return
					}
					ref := row.ref
					button := control(4).Style(style.Width(style.Fill), style.Height(26), style.Padding(0, 7, 0, 7)).Label("比较版本:" + ref.Kind + ":" + ref.Name).Tooltip(diffEndpointDescription(ref))
					if lr.Index() == 1 {
						firstItemEl = button
					}
					button.Children(func() {
						n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
							icon := branchIcon
							if ref.Kind == "worktree" {
								icon = workspaceIcon
							}
							inlineSymbol(icon, diffEndpointName(ref), n.Font{Family: t.Font, Size: 13}, 14, style.Palette.TextMuted)
							n.Text(diffEndpointName(ref)).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(13), style.FixedLineHeight(20))
							hash := ref.Commit
							if len(hash) > 7 {
								hash = hash[:7]
							}
							n.Text(hash).Style(style.Font("Menlo"), style.FontSize(10), style.TextColor(style.Palette.TextMuted))
							inlineSymbol(check, diffEndpointName(ref), n.Font{Family: t.Font, Size: 13}, 14, style.Palette.TextMuted).Style(style.Opacity(func() float32 {
								state.signal().Get()
								selected := state.Comparison.Target
								if base {
									selected = state.Comparison.Base
								}
								if selected.Kind == ref.Kind && selected.Name == ref.Name {
									return 1
								}
								return 0
							}))
						})
					})
					button.OnClick(func() {
						v.chooseDiffEndpoint(state, base, ref)
					})
				}).Style(
					style.Width(style.Fill),
					style.Height(func() style.Length {
						return style.Px(refListHeight.Get())
					}),
				).FocusGroup(n.Vertical)
			})
		})
	})
}

func diffEndpointShortDescription(endpoint domain.DiffEndpoint) string {
	if len(endpoint.Commit) > 7 {
		endpoint.Commit = endpoint.Commit[:7]
	}
	return diffEndpointDescription(endpoint)
}

func (s *changesState) acceptComparedFile(versions domain.FileVersions) {
	draft := s.CommentDrafts[diffCommentKey{versions.Comparison, versions.Path}]
	if draft != nil && (draft.Open || draft.Closing) && draft.Versions.Snapshot.ID != "" && draft.Snapshot.SHA256 != versions.Snapshot.SHA256 {
		versions = draft.Versions
		s.PinnedSnapshot = true
	}
	s.installDiff(versions)
}
