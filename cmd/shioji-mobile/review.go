//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

const reviewComparisonMinor = 33

type reviewState struct {
	session      domain.Session
	parent       *mygo.Window
	list         *reviewState
	draftPage    *mygo.Window
	draft        *mobileDraftEditor
	comparison   *domain.DiffComparison
	pendingRange *domain.DiffComparison
	failedRange  *reviewRangeFailure
	versions     domain.FileVersions
	files        []domain.ChangedFile
	filesLoaded  bool
	path         string
	diff         *editor.DiffState
	err          string
	loading      bool
	noWrap       bool
	request      uint64
	showRange    bool
	refs         []domain.DiffEndpoint
	rangeJob     mobileRequest
	refPicker    *reviewRefPicker
	note         *diffCommentDraft
	noteAdded    bool
	linked       *mobileLinkedPreview
	comment      *mobileDiffCommentReview
	previous     *reviewState
	mode         string // ""/"changes" or "files"
	fileBrowser  *mobileReviewFileBrowser
	rev          *ui.Signal[uint64]
}

func (r *reviewState) signal() *ui.Signal[uint64] {
	if r.rev == nil {
		r.rev = ui.NewSignal(uint64(0))
	}
	return r.rev
}

func (r *reviewState) bump() {
	if r != nil && r.rev != nil {
		r.rev.Set(r.rev.Peek() + 1)
	}
}

type reviewRangeFailure struct {
	pair domain.DiffComparison
	path string
	err  string
}

type splitReview struct {
	owner *mobileApp
	state *reviewState
	right bool
}

func (a *mobileApp) currentSplitReview() splitReview {
	left := a.focusDevice()
	if left.review != nil {
		return splitReview{owner: left, state: left.review, right: left.reviewBelongsToParallel(left.review)}
	}
	if pane := a.parallelDevice; pane != nil && pane.review != nil {
		return splitReview{owner: pane, state: pane.review, right: true}
	}
	return splitReview{}
}

func (a *mobileApp) reviewBelongsToParallel(r *reviewState) bool {
	return r != nil && a.parallelDevice == nil && a.parallel != "" && r.session.ID == a.parallel
}

type diffCommentDraft struct {
	selection editor.DiffTextSelection
	versions  domain.FileVersions
	text      string
	request   mobileRequest
}

func (a *mobileApp) openReview(parent *mygo.Window, session domain.Session, draftPage *mygo.Window, draft *mobileDraftEditor) *reviewState {
	if draft != nil && (!draft.current(a, draftPage) || draft.target.session != session.ID || draft.target.workspace != session.WorkspaceID) {
		draft = nil
	}
	if draft != nil && !draft.Doc.Composing() && draft.Publish(a.model, draft.target.key) {
		a.save()
	}
	r := &reviewState{session: session, parent: parent, draftPage: draftPage, draft: draft}
	if a.wide && parent == a.detail {
		a.replaceReview(r)
	} else {
		a.pushReviewPage(parent, r)
	}
	a.loadReview(r)
	a.refresh()
	return r
}

func (a *mobileApp) showReviewFile(r *reviewState, file string) *reviewState {
	if a.wide && r.parent == a.detail {
		a.loadReviewFile(r, file)
		return r
	}
	detail := &reviewState{session: r.session, list: r, comparison: r.comparison, files: r.files, filesLoaded: r.filesLoaded,
		draftPage: r.draftPage, draft: r.draft}
	detail.path = file
	a.pushReviewPage(r.parent, detail)
	a.loadReviewFile(detail, file)
	return detail
}

func (a *mobileApp) pushReviewPage(parent *mygo.Window, r *reviewState) {
	title := "改动"
	if r.path != "" {
		title = path.Base(r.path)
	}
	page := a.page(title, func() { a.reviewContent(r, nil) })
	r.parent = page
	if runtime.GOOS == "android" {
		a.stackReview = r
	}
	page.OnClosed(func() {
		if r.parent != page {
			return // the inspector now owns this request
		}
		if a.stackReview == r {
			a.stackReview = nil
			if r.list != nil && a.pageCurrent(r.list.parent) {
				a.stackReview = r.list
			}
		}
		if r.list != nil {
			r.request++
		}
	})
	mygo.SetBarItems(page,
		mygo.BarItem{Title: "选择比较范围", Icon: toolbarImage(branchSymbol), OnClick: func() { a.openDiffComparison(r) }},
		a.reviewRefreshBarItem(r))
	a.pushNative(parent, page)
}

// Move the live review, including its selected file and diff scroll state.
// A resize must not reload a diff or submit an in-progress comment.
func (a *mobileApp) expandReview() {
	r := a.stackReview
	if r == nil || r.session.ID != a.model.SessionID || !a.pageCurrent(r.parent) {
		return
	}
	a.stackReview = nil
	r.remountDiff()
	r.parent, r.draftPage, r.list = a.detail, a.detail, nil
	a.replaceReview(r)
}

func (a *mobileApp) collapseInspector(chat *mygo.Window) {
	r := a.review
	if runtime.GOOS != "android" || a.wide || r == nil || r.session.ID != a.model.SessionID || r.parent != a.detail {
		return
	}
	a.review = nil
	a.splitRoot().padInspectorOpen = false
	r.remountDiff()
	r.draftPage = chat
	a.pushReviewPage(chat, r)
	a.bump(a.signals().reviewRev, a.signals().padLayoutRev)
}

func (a *mobileApp) reviewRefreshBarItem(r *reviewState) mygo.BarItem {
	return mygo.BarItem{Title: "刷新改动", Icon: toolbarImage(refreshSymbol), OnClick: func() { a.refreshReview(r) }}
}

func (a *mobileApp) reviewContent(r *reviewState, close func()) {
	if r.comment != nil {
		a.savedDiffCommentView(r, close)
		return
	}
	if r.linked != nil {
		a.linkedFileView(r, close)
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Background(mobilePalette.canvas)).Children(func() {
		if close != nil {
			ui.Dynamic(func() {
				_ = r.signal().Get()
				_ = a.signals().reviewRev.Get()
				ui.Row().Style(s.Width(s.Fill), s.MinHeight(mobileHeaderSize()), s.Padding(0, 8, 0, 8), s.Align(s.Center), s.Gap(8)).Children(func() {
					if r.path != "" {
						iconButton("返回文件列表", backSymbol, toolbarIconSize, func() {
							r.path, r.diff, r.err, r.loading = "", nil, "", false
							r.pendingRange, r.note = nil, nil
							r.request++
							r.bump()
						})
						oneLine(path.Base(r.path), 16, mobilePalette.ink).Style(s.Grow(1), s.FontWeight(650))
					} else {
						oneLine("改动", 17, mobilePalette.ink).Style(s.FontWeight(650), s.Grow(1), s.Padding(0, 8, 0, 8))
					}
					iconButton("选择比较范围", compareSymbol, toolbarIconSize, func() { a.openDiffComparison(r) })
					iconButton("刷新改动", refreshSymbol, toolbarIconSize, func() { a.refreshReview(r) }).Disabled(r.loading)
					iconButton("关闭改动", closeSymbol, toolbarIconSize, close)
				})
			})
		}
		mobileDisclosureBody(func() bool {
			_ = r.signal().Get()
			_ = a.signals().reviewRev.Get()
			return r.path == ""
		}, func() {
			ui.Column().Key("review-mode-seg").Style(s.Width(s.Fill), s.Padding(2, pageInset, 8, pageInset), s.NoShrink(true)).Children(func() {
				a.reviewModeSwitcher(func() string {
					_ = r.signal().Get()
					_ = a.signals().reviewRev.Get()
					if r.mode == "" {
						return "改动"
					}
					return r.mode
				}, func(next string) {
					r.mode = next
					if next == "文件" {
						a.loadReviewWorkspaceFiles(r)
					}
					r.bump()
					a.refresh()
				})
			})
		})
		ui.Box().Key("review-mode-stage").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Basis(0), s.Overflow(s.Clip)).Children(func() {
			ui.DynamicOn(func() string {
				_ = r.signal().Get()
				_ = a.signals().reviewRev.Get()
				if r.path == "" && r.mode == "文件" {
					return "文件"
				}
				return "改动"
			}, func(mode string) {
				if mode == "文件" {
					ui.Column().Key("review-pane-files").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas), mobileHorizontalStyle(100)).Children(func() {
						ui.Dynamic(func() {
							_ = r.signal().Get()
							_ = a.signals().reviewRev.Get()
							a.reviewWorkspaceFilesView(r)
						})
					})
					return
				}
				ui.Column().Key("review-pane-changes").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas), mobileHorizontalStyle(-100)).Children(func() {
					mobileDisclosureBody(func() bool {
						_ = r.signal().Get()
						_ = a.signals().reviewRev.Get()
						return r.showRange
					}, func() {
						ui.Dynamic(func() {
							_ = r.signal().Get()
							_ = a.signals().reviewRev.Get()
							_ = r.rangeJob.signal().Get()
							a.reviewRange(r)
						})
					})
					mobileSettingsPanel(func() (string, int) {
						_ = r.signal().Get()
						_ = a.signals().reviewRev.Get()
						if r.showRange && r.refPicker != nil {
							return "ref-picker", 1
						}
						return "changes-body", 0
					}, func(pane string) {
						if pane == "ref-picker" {
							ui.Dynamic(func() {
								_ = r.signal().Get()
								_ = a.signals().reviewRev.Get()
								_ = r.rangeJob.signal().Get()
								if r.showRange && r.refPicker != nil {
									a.reviewRefOptions(r, r.refPicker)
								}
							})
							return
						}
						ui.Dynamic(func() {
							_ = r.signal().Get()
							_ = a.signals().reviewRev.Get()
							_ = r.rangeJob.signal().Get()
							hasContent := r.path == "" && r.filesLoaded || r.path != "" && r.diff != nil
							if failure := r.failedRange; failure != nil && (r.path == "" || r.path == failure.path) {
								ui.Row().Style(s.Width(s.Fill), s.Padding(0, pageInset), s.Gap(8), s.Align(s.Center)).Children(func() {
									label(failure.err, captionTextSize, mobilePalette.warning).Style(s.Grow(1), s.MinWidth(0)).Role(ui.RoleStatus)
									action("重试比较", func() {
										a.compareReview(r, failure.pair)
										r.bump()
										a.refresh()
									}).Style(s.NoShrink(true))
								})
							} else if r.loading && hasContent {
								oneLine("正在刷新…", captionTextSize, mobilePalette.secondary).Style(s.Padding(8, pageInset)).Role(ui.RoleStatus)
							}
							if r.err != "" {
								label(r.err, 13, mobilePalette.warning).Style(s.Padding(12))
								action("重试", func() {
									if r.path != "" {
										a.loadReviewFile(r, r.path)
									} else {
										a.loadReview(r)
									}
								}).Style(s.AlignSelf(s.Start))
							}
						})
						stage := ui.Box().Key("review-stage").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Basis(0), s.Overflow(s.Clip))
						stage.Children(func() {
							// Keep the Changes list mounted underneath so scroll state and pull-to-refresh
							// survive refreshes and the file diff cleanly slides over/away on iPhone and iPad.
							listLayer := ui.Column().Key("review-files-layer").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas))
							hasFilePath := func() bool {
								_ = r.signal().Get()
								_ = a.signals().reviewRev.Get()
								return r.path != ""
							}
							listLayer.IgnoreInput(hasFilePath).AccessHidden(hasFilePath)
							listLayer.Children(func() {
								ui.DynamicOn(func() string {
									_ = r.signal().Get()
									_ = a.signals().reviewRev.Get()
									switch {
									case r.loading && !r.filesLoaded:
										return "loading"
									case r.filesLoaded && len(r.files) == 0:
										return "empty"
									case r.filesLoaded:
										return "list"
									default:
										return "none"
									}
								}, func(kind string) {
									switch kind {
									case "loading":
										oneLine("正在读取…", 13, mobilePalette.secondary).Style(s.Padding(12))
									case "empty":
										oneLine("暂无改动", 13, mobilePalette.secondary).Style(s.Padding(16))
									case "list":
										scroll := ui.ScrollView().Key("review-files-scroll").Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.Padding(pageTopInset, pageInset, 40, pageInset))
										mobilePullToRefresh(scroll, func() bool {
											_ = r.signal().Get()
											_ = a.signals().reviewRev.Get()
											return r.loading
										}, func() { a.refreshReview(r) })
										scroll.Children(func() {
											ui.Dynamic(func() {
												_ = r.signal().Get()
												_ = a.signals().reviewRev.Get()
												ui.Row().Style(s.Gap(10), s.MinHeight(32), s.Align(s.Center)).Children(func() {
													oneLine(fmt.Sprintf("%d 个文件", len(r.files)), 13, mobilePalette.secondary)
													add, del, added, deleted := 0, 0, false, false
													for _, file := range r.files {
														if file.Added != nil {
															add += *file.Added
															added = true
														}
														if file.Removed != nil {
															del += *file.Removed
															deleted = true
														}
													}
													diffCounts(add, del, added, deleted)
												})
												for _, file := range r.files {
													file := file
													subtitle := path.Dir(file.Path)
													if subtitle == "." {
														subtitle = ""
													}
													mobileDetailRow(path.Base(file.Path), subtitle, file.Path, fileCodeSymbol, func() {
														if !r.loading {
															a.showReviewFile(r, file.Path)
														}
													}, func() {
														add, del := 0, 0
														if file.Added != nil {
															add = *file.Added
														}
														if file.Removed != nil {
															del = *file.Removed
														}
														diffCounts(add, del, file.Added != nil, file.Removed != nil)
													}).Key(file.Path).Disabled(r.loading)
												}
											})
										})
									}
								})
							})
							ui.Show(func() bool {
								_ = r.signal().Get()
								_ = a.signals().reviewRev.Get()
								return r.path != ""
							}, func() {
								ui.Column().Key("review-file-overlay").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas), mobileHorizontalStyle(100)).Children(func() {
									mobileSettingsPanel(func() (string, int) {
										_ = r.signal().Get()
										_ = a.signals().reviewRev.Get()
										idx := 0
										for i, f := range r.files {
											if f.Path == r.path {
												idx = i
												break
											}
										}
										return "review-file:" + r.path, idx
									}, func(_ string) {
										ui.Dynamic(func() {
											_ = r.signal().Get()
											_ = a.signals().reviewRev.Get()
											switch {
											case r.diff != nil:
												a.reviewDiff(r)
											case r.loading:
												oneLine("正在读取…", 13, mobilePalette.secondary).Style(s.Padding(12))
											}
										})
									})
								})
							})
						})
					})
				})
			})
		})
	})
}

func diffCounts(add, del int, added, deleted bool) {
	if added {
		oneLine(fmt.Sprintf("+%d", add), 11.5, mobilePalette.active).Style(s.Font("monospace")).PassThrough(true)
	}
	if deleted {
		oneLine(fmt.Sprintf("−%d", del), 11.5, mobilePalette.diffRemoved).Style(s.Font("monospace")).PassThrough(true)
	}
}

func (a *mobileApp) reviewDiff(r *reviewState) {
	if r.versions.Unchanged || r.versions.Old == r.versions.New {
		message := "此文件在当前比较中没有差异"
		if !r.versions.Unchanged {
			message = "此文件没有文本差异"
		}
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(pageInset)).Children(func() {
			label(message, controlTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
		})
		if r.note != nil {
			a.reviewCommentFooter(r)
		}
		return
	}
	folder := path.Dir(r.path)
	if folder == "." {
		folder = r.path
	}
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Gap(6), s.Padding(pageTopInset, pageInset, 8, pageInset)).Children(func() {
		ui.Row().Style(s.Gap(8), s.MinHeight(30), s.Align(s.Center)).Children(func() {
			mobileButton("复制路径 "+r.path, func() {
				copyTextWithFeedback("review-path-copied", r.path, "已复制文件路径")
			}).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(mobileTapSize()), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
				oneLine(folder, 11.5, mobilePalette.secondary).Style(s.Font("monospace"), s.Shrink(1), s.Ellipsis("…")).PassThrough(true)
			})
			for _, file := range r.files {
				if file.Path == r.path {
					add, del := 0, 0
					if file.Added != nil {
						add = *file.Added
					}
					if file.Removed != nil {
						del = *file.Removed
					}
					diffCounts(add, del, file.Added != nil, file.Removed != nil)
					break
				}
			}
			wrapLabel := "不换行"
			if r.noWrap {
				wrapLabel = "自动换行"
			}
			action(wrapLabel, func() {
				r.noWrap = !r.noWrap
				r.bump()
				a.refresh()
			}).Style(s.Padding(0, 4, 0, 4), s.NoShrink(true))
		})
		a.styleMobileDiff(r.diff, !r.noWrap)
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Radius(cardRadius), s.Background(mobilePalette.inset), s.Overflow(s.Clip)).Children(func() {
			oneLine("@@ · "+path.Base(r.path), 11, mobilePalette.secondary).Style(s.Font("monospace"), s.Padding(9, 11))
			editor.DiffView(r.diff).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Label("文件差异：" + r.path)
		})
		if len(r.files) > 1 {
			pos := -1
			for i, f := range r.files {
				if f.Path == r.path {
					pos = i
					break
				}
			}
			if pos >= 0 {
				ui.Row().Key("file-stepper").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					action("上一文件", func() {
						next := r.files[pos-1].Path
						a.loadReviewFile(r, next)
						if r.parent != nil && r.parent != a.detail {
							r.parent.SetTitle(path.Base(next))
						}
					}).Style(s.Padding(0, 4, 0, 4)).Disabled(pos == 0 || r.loading)
					ui.Spacer()
					oneLine(fmt.Sprintf("%d / %d", pos+1, len(r.files)), captionTextSize, mobilePalette.secondary)
					ui.Spacer()
					action("下一文件", func() {
						next := r.files[pos+1].Path
						a.loadReviewFile(r, next)
						if r.parent != nil && r.parent != a.detail {
							r.parent.SetTitle(path.Base(next))
						}
					}).Style(s.Padding(0, 4, 0, 4)).Disabled(pos+1 >= len(r.files) || r.loading)
				})
			}
		}
	})
	if r.note != nil || r.versions.Snapshot.ID != "" && (r.draft != nil || a.preview) {
		a.reviewCommentFooter(r)
	}
}

func (a *mobileApp) styleMobileDiff(diff *editor.DiffState, wrap bool) {
	c := ui.Current()
	p := palette()
	theme := editor.DefaultTheme(c.Theme())
	theme.Background, theme.Text = p.inset, p.ink
	theme.LineNumber, theme.ActiveLineNumber = p.secondary, p.secondary
	theme.Selection, theme.InactiveSelection = p.ink.Alpha(.17), p.ink.Alpha(.12)
	theme.Added, theme.Deleted = p.active, p.diffRemoved
	theme.AddedBackground, theme.DeletedBackground = p.diffAddedFill, p.diffRemovedFill
	diff.Theme = theme
	diff.Wrap = wrap
	const codeFontSize = 12
	const codeRowHeight = 20
	diff.Font = editor.Font{Family: a.codeFont(), Size: codeFontSize * c.Preferences().TextScale}
	diff.LineHeight = float32(codeRowHeight) / codeFontSize
}

func (a *mobileApp) loadReview(r *reviewState) {
	if a.model.WorkerMinor >= reviewComparisonMinor {
		a.compareReview(r, domain.DefaultDiffComparison())
		return
	}
	a.loadLegacyReview(r)
}

func (a *mobileApp) refreshReview(r *reviewState) {
	if r.loading {
		return
	}
	if a.preview || a.model.WorkerMinor >= reviewComparisonMinor {
		a.compareReview(r, unpinReviewRange(r.confirmedRange()))
	} else {
		a.loadLegacyReview(r)
	}
	a.refresh()
}

func (a *mobileApp) loadLegacyReview(r *reviewState) {
	query := protocol.GitQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID}
	a.reviewCommand(r, "git.changes", query, func(data json.RawMessage, err error) error {
		if err != nil {
			return err
		}
		var files []domain.ChangedFile
		if err := json.Unmarshal(data, &files); err != nil {
			return err
		}
		r.acceptReviewFiles(nil, files)
		if r.path != "" {
			a.loadReviewFile(r, r.path)
		}
		return nil
	})
}

func (r *reviewState) acceptReviewFiles(comparison *domain.DiffComparison, files []domain.ChangedFile) {
	r.comparison, r.files, r.filesLoaded = comparison, files, true
	if r.list != nil {
		r.list.comparison, r.list.files, r.list.filesLoaded = comparison, files, true
		r.list.bump()
	}
}

func (a *mobileApp) compareReview(r *reviewState, pair domain.DiffComparison) {
	r.pendingRange, r.failedRange = &pair, nil
	query := protocol.GitQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID, Comparison: &pair, ReviewPath: r.path}
	a.reviewCommand(r, "git.compare", query, func(data json.RawMessage, err error) error {
		r.pendingRange = nil
		var result domain.ComparisonResult
		if err == nil {
			err = json.Unmarshal(data, &result)
		}
		if err == nil && query.ReviewPath != "" && (result.Versions == nil || result.Versions.Path != query.ReviewPath) {
			err = errors.New("未收到当前文件的差异")
		}
		if err != nil {
			var remote *protocol.RemoteError
			if !r.filesLoaded && pair == domain.DefaultDiffComparison() &&
				errors.As(err, &remote) && remote.Code == "notGitRepository" {
				r.filesLoaded = true
			} else {
				r.failedRange = &reviewRangeFailure{pair: pair, path: query.ReviewPath, err: err.Error()}
			}
			return nil
		}
		r.acceptReviewFiles(&result.Comparison, result.Files)
		if result.Versions != nil {
			r.installReviewFile(*result.Versions)
		}
		return nil
	})
}

func (a *mobileApp) loadReviewFile(r *reviewState, file string) {
	if r.path != file {
		r.path, r.diff, r.note, r.noteAdded = file, nil, nil, false
	}
	q := protocol.FileQuery{GitQuery: protocol.GitQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID}, Path: file}
	if a.model.WorkerMinor >= reviewComparisonMinor {
		q.Comparison = r.comparison
		if q.Comparison == nil {
			defaultRange := domain.DefaultDiffComparison()
			q.Comparison = &defaultRange
		}
	}
	a.reviewCommand(r, "git.file", q, func(data json.RawMessage, err error) error {
		if err != nil {
			return err
		}
		var versions domain.FileVersions
		if err := json.Unmarshal(data, &versions); err != nil {
			return err
		}
		r.installReviewFile(versions)
		return nil
	})
}

// A DiffState owns editor mounts in one MyGo window. On a window change
// keep the exact snapshot and selection but detach the old view's callbacks.
func (r *reviewState) remountDiff() {
	if r.diff == nil {
		return
	}
	y := r.diff.ScrollY()
	selection, selected := r.diff.SelectedText()
	r.installReviewFile(r.versions)
	if selected {
		r.diff.SetTextSelectionFragments(selection.Fragments)
	}
	r.diff.SetScrollY(y)
}

func (r *reviewState) installReviewFile(versions domain.FileVersions) {
	r.versions = versions
	r.diff = &editor.DiffState{
		Old: editor.NewBuffer(versions.Old), New: editor.NewBuffer(versions.New),
		Layout: editor.DiffUnified, FitContent: false, Indicators: editor.DiffClassic,
	}
	if versions.Snapshot.ID == "" {
		return
	}
	d := r.diff
	d.TextSelection, d.LineSelection = true, true
	d.OnTextSelection = func(_ editor.DiffTextSelection) {
		r.bump()
	}
	d.OnLineSelection = func(lines editor.DiffLineRange) {
		buffer := d.New
		if lines.Side == editor.DiffOld {
			buffer = d.Old
		}
		view := buffer.Snapshot()
		d.SetTextSelection(editor.DiffTextPoint{Side: lines.Side, Offset: view.LineStart(lines.Start)},
			editor.DiffTextPoint{Side: lines.Side, Offset: view.LineEnd(lines.End)})
		r.bump()
	}
}

func (a *mobileApp) reviewCommand(r *reviewState, method string, input any, apply func(json.RawMessage, error) error) {
	epoch := a.model.ConnectionEpoch
	r.request++
	request := r.request
	r.loading, r.err = true, ""
	r.bump()
	finish := func(data json.RawMessage, err error) {
		r.loading = false
		if err := apply(data, err); err != nil {
			r.err = err.Error()
		}
		r.bump()
		a.bump(a.signals().reviewRev)
	}
	if a.preview {
		files := []domain.ChangedFile{{Path: "internal/ui/composer.go", Kind: "modified"}}
		if a.previewReviewBoard {
			files = []domain.ChangedFile{
				{Path: "internal/transport/connection.go", Kind: "modified", Added: countPointer(29), Removed: countPointer(8)},
				{Path: "internal/transport/reconnect_test.go", Kind: "modified", Added: countPointer(18), Removed: countPointer(2)},
				{Path: "internal/ui/device_state.go", Kind: "modified", Added: countPointer(6), Removed: countPointer(2)},
			}
		}
		var fixture any
		switch method {
		case "git.changes":
			fixture = files
		case "git.compare":
			query := input.(protocol.GitQuery)
			result := domain.ComparisonResult{Comparison: *query.Comparison, Files: files}
			if query.ReviewPath != "" {
				versions := previewReviewFile(query.ReviewPath)
				versions.Comparison = result.Comparison
				result.Versions = &versions
			}
			fixture = result
		case "git.file":
			fixture = previewReviewFile(input.(protocol.FileQuery).Path)
		default:
			finish(nil, errors.New("没有此操作的预览数据"))
			return
		}
		payload, err := json.Marshal(fixture)
		finish(payload, err)
		return
	}

	if !a.model.Connected || a.controller == nil {
		finish(nil, errors.New("连接执行设备后读取改动"))
		return
	}
	controller, model := a.controller, a.model
	if !a.controller.Do(app.Job{Method: method, Input: input, ConnectionEpoch: epoch, Apply: func(_ *app.Model, data json.RawMessage, err error) {
		if r.request != request || !a.pageCurrent(r.parent) {
			return
		}
		if a.closed || epoch != a.model.ConnectionEpoch || controller != a.controller || model != a.model {
			err = errors.New("连接已改变，请重试")
		}
		finish(data, err)
	}}) {
		finish(nil, errors.New("请求繁忙，请稍后重试"))
	}
}

func previewReviewFile(file string) domain.FileVersions {
	old, newText := "func send() {\n    submit()\n}\n", "func send() {\n    if ready() { submit() }\n}\n"
	if file == "internal/transport/connection.go" {
		prefix := "func (c *Client) reconnect(ctx context.Context) error {\n    state := c.store.Snapshot()\n"
		suffix := "    return c.follow(ctx, state.Cursor)\n}\n"
		old = prefix + "    c.resetSession()\n" + suffix
		newText = prefix + "    if err := c.resume(ctx, state.SessionID); err != nil {\n        return err\n    }\n" + suffix
	}
	return domain.FileVersions{Path: file, Old: old, New: newText}
}

func unpinReviewRange(pair domain.DiffComparison) domain.DiffComparison {
	pair.Repository = ""
	for _, endpoint := range []*domain.DiffEndpoint{&pair.Base, &pair.Target} {
		endpoint.Commit, endpoint.Branch = "", ""
		if endpoint.Kind == "empty" && endpoint.Name == "HEAD" {
			endpoint.Kind = "head"
		}
	}
	return pair
}

func countPointer(value int) *int { return &value }

func comparisonEndpointName(ep domain.DiffEndpoint) string {
	if ep.Name != "" {
		return ep.Name
	}
	switch ep.Kind {
	case "head":
		return "HEAD"
	case "worktree":
		return "工作目录"
	case "empty":
		return "空版本"
	default:
		return ep.Kind
	}
}

func (a *mobileApp) openDiffComparison(r *reviewState) {
	r.showRange = !r.showRange
	r.refPicker = nil
	r.bump()
	a.refresh()
}

func (r *reviewState) confirmedRange() domain.DiffComparison {
	if r.comparison != nil {
		return *r.comparison
	}
	return domain.DefaultDiffComparison()
}

func (r *reviewState) requestedRange() domain.DiffComparison {
	if r.pendingRange != nil {
		return *r.pendingRange
	}
	return r.confirmedRange()
}

func (a *mobileApp) reviewRange(r *reviewState) {
	comparison := r.confirmedRange()
	ui.Column().Style(s.Padding(4, 16)).Children(func() {
		rowDivider(ui.Row().Style(s.MinHeight(65), s.Align(s.Center), s.Gap(6)), mobilePalette.line).
			Label("比较范围").Children(func() {
			choice := func(labelText string, base bool, endpoint domain.DiffEndpoint) {
				ui.Column().Key(labelText).Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
					oneLine(labelText, 12, mobilePalette.secondary)
					name := comparisonEndpointName(endpoint)
					iconAction(name, labelText, nil, 0, pickerSymbol, 12, 14, 500, func() {
						a.toggleReviewRefPicker(r, base)
						r.bump()
					}).Style(s.Padding(0, 0, 0, 0)).Value(name).AccessSelected(r.refPicker != nil && r.refPicker.base == base)
				})
			}
			choice("基准", true, comparison.Base)
			iconButton("交换基准与目标", swapSymbol, 17, func() {
				r.refPicker = nil
				next := r.requestedRange()
				next.Base, next.Target = next.Target, next.Base
				a.compareReview(r, next)
				r.bump()
				a.refresh()
			})
			choice("目标", false, comparison.Target)
		})
		if r.pendingRange != nil || r.rangeJob.busy {
			ui.Row().Key("range-loading").Style(s.Gap(6), s.Padding(4, 0), s.Align(s.Center), mobileLiftFadeStyle(160*time.Millisecond, 4)).Children(func() {
				ui.Spinner().Style(s.Width(13), s.Height(13), s.TextColor(mobilePalette.secondary)).PassThrough(true)
				oneLine("正在更新比较范围…", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
			})
		}
	})
}

func (a *mobileApp) reviewDraftCurrent(r *reviewState) bool {
	b := r.draft
	return b != nil && b.current(a, r.draftPage) && !b.pending() && !b.Doc.Composing() &&
		(r.parent != a.detail || a.review == r) && !a.sessionByID(r.session.ID).Archived && !a.workspace(r.session.WorkspaceID).Archived
}

func (a *mobileApp) reviewCommentFooter(r *reviewState) {
	if r.diff == nil {
		return
	}
	selection, selected := r.diff.SelectedText()
	if r.note == nil {
		ui.Column().Key("review-comment-prompt").Style(s.Width(s.Fill), s.Padding(6, pageInset, 4, pageInset), s.Gap(4), s.NoShrink(true), mobilePanelStyle).Children(func() {
			title := "点按行号选择代码"
			if r.noteAdded {
				title = "已加入当前会话草稿"
			}
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				oneLine(title, 12, mobilePalette.secondary).Style(s.Grow(1))
				action("评论选区", func() {
					r.note = &diffCommentDraft{selection: selection, versions: r.versions}
					r.bump()
				}).Disabled(!selected || selection.Dragging)
			})
		})
		return
	}
	note := r.note
	versions := note.versions
	badge := "代码选区"
	subtitle := ""
	if len(note.selection.Fragments) > 0 {
		part := note.selection.Fragments[0]
		side := "目标"
		if part.Side == editor.DiffOld {
			side = "基准"
		}
		badge = fmt.Sprintf("%s · L%d", side, part.StartLine)
		if part.EndLine > part.StartLine {
			badge = fmt.Sprintf("%s · L%d–L%d", side, part.StartLine, part.EndLine)
		}
	}
	if r.path != "" {
		subtitle = "· " + path.Base(r.path)
	}
	if versions.Snapshot.ID != r.versions.Snapshot.ID && versions.Snapshot.SHA256 != r.versions.Snapshot.SHA256 {
		if subtitle != "" {
			subtitle += " · 刷新前"
		} else {
			subtitle = "· 刷新前"
		}
	}
	a.mobileCodeCommentCard(mobileCodeCommentConfig{
		key:         "diff-comment",
		badge:       badge,
		subtitle:    subtitle,
		draft:       &note.text,
		placeholder: "写下对所选代码的评论…",
		fieldLabel:  "代码选区评论",
		closeLabel:  "取消代码评论",
		submitLabel: "加入当前草稿",
		canSubmit: func(text string) bool {
			return strings.TrimSpace(text) != "" && len(note.selection.Fragments) > 0
		},
		busy:        func() bool { note.request.signal().Get(); return note.request.busy },
		extraStatus: func() { note.request.status() },
		onClose: func() {
			r.note = nil
			r.bump()
		},
		onSubmit: func() {
			if a.preview {
				r.note, r.noteAdded = nil, true
				r.bump()
				return
			}
			if !a.reviewDraftCurrent(r) {
				note.request.err = "会话草稿或比较范围已改变"
				note.request.bump()
				return
			}
			draft, target := r.draft, r.draft.target
			var comments int
			for _, ref := range a.model.Attachments[target.key] {
				if ref.Attachment.Kind == domain.DiffCommentResource {
					comments++
				}
			}
			if comments >= 8 {
				note.request.err = "最多添加 8 条代码评论"
				note.request.bump()
				return
			}
			chip := draft.chipMaker()
			epoch := a.model.ConnectionEpoch
			in := protocol.DiffCommentInput{GitQuery: protocol.GitQuery{WorkspaceID: r.session.WorkspaceID,
				SessionID: r.session.ID, Comparison: &versions.Comparison}, Snapshot: versions.Snapshot, Comment: strings.TrimSpace(note.text)}
			for _, part := range note.selection.Fragments {
				side := "target"
				if part.Side == editor.DiffOld {
					side = "base"
				}
				in.Fragments = append(in.Fragments, domain.CodeSelection{Side: side, Start: part.Start, End: part.End})
			}
			a.pageJob(r.parent, &note.request, "diff.comment", in, decodePage(func(item domain.Attachment) error {
				if r.note != note || epoch != a.model.ConnectionEpoch || !a.reviewDraftCurrent(r) || item.Kind != domain.DiffCommentResource {
					return fmt.Errorf("无法将评论加入当前草稿")
				}
				ref := mobileclient.DraftReference{File: app.DraftAttachment{
					Attachment: item, DeviceID: target.device, WorkspaceID: target.workspace, Ready: true,
				}}
				if !draft.InsertAttachment(a.model, target.key, ref, chip) {
					return fmt.Errorf("评论已在草稿中，或草稿已改变")
				}
				a.save()
				r.note, r.noteAdded = nil, true
				r.bump()
				return nil
			}))
		},
	})
}
