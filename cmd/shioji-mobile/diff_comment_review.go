//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileDiffCommentReview struct {
	reference domain.Attachment
	content   domain.CodeCommentContent
	fragments []editor.DiffTextFragment
	rendered  [][]editor.DiffTextFragment
	active    int
	reveal    bool
	viewport  float64
	cancel    context.CancelFunc
	draft     *mobileDraftEditor
	draftPage *mygo.Window
	edit      *mobileDiffCommentEdit
	rev       *ui.Signal[uint64]
}

func (d *mobileDiffCommentReview) signal() *ui.Signal[uint64] {
	if d.rev == nil {
		d.rev = ui.NewSignal(uint64(0))
	}
	return d.rev
}

func (d *mobileDiffCommentReview) bump() {
	if d != nil && d.rev != nil {
		d.rev.Set(d.rev.Peek() + 1)
	}
}

type mobileDiffCommentEdit struct {
	text    string
	request mobileRequest
}

func (d *mobileDiffCommentReview) stop() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}

func (a *mobileApp) openSavedDiffComment(parent *mygo.Window, source domain.Session, item domain.Attachment, draft *mobileDraftEditor) {
	if !a.visibleLinkSource(parent, source) {
		return
	}
	if a.review != nil && a.review.comment != nil && a.review.comment.edit != nil {
		return
	}
	comment := &mobileDiffCommentReview{reference: item, draft: draft, draftPage: parent}
	r := &reviewState{session: source, parent: parent, comment: comment}
	if a.wide && parent == a.detail {
		a.replaceReview(r)
	} else {
		r.parent = a.page("代码评论", func() { a.reviewContent(r, nil) })
		r.parent.OnClosed(comment.stop)
		a.pushNative(parent, r.parent)
	}
	a.loadSavedDiffComment(r)
	a.refresh()
}

func (a *mobileApp) loadSavedDiffComment(r *reviewState) {
	comment := r.comment
	m, owner := a.model, a.controller
	device := m.Snapshot.DeviceID
	if !m.Connected || owner == nil || a.directory == "" || device == "" ||
		r.session.Context.DeviceID != "" && r.session.Context.DeviceID != device {
		r.loading, r.err = false, "连接会话所属设备后再读取代码评论"
		a.refresh()
		return
	}
	if r.loading {
		return
	}
	epoch, generation := m.ConnectionEpoch, m.Snapshot.Generation
	target := app.RemoteAttachmentTarget(device, r.session.WorkspaceID, owner.DialDeviceStream)
	staging := attachments.New(filepath.Join(a.directory, "attachments"))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	comment.cancel = cancel
	r.loading, r.err = true, ""
	go func() {
		defer cancel()
		record, versions, parts, err := downloadDiffComment(ctx, target, staging, comment.reference)
		mygo.RunOnMain(func() {
			if comment.cancel == nil || !a.pageCurrent(r.parent) || r.parent == a.detail && a.review != r {
				return
			}
			comment.cancel = nil
			r.loading = false
			switch {
			case a.model != m || a.controller != owner || m.ConnectionEpoch != epoch || m.Snapshot.Generation != generation:
				r.err = "设备连接已改变，请重试"
			case err != nil:
				r.err = err.Error()
			default:
				versions.Snapshot = record.Snapshot
				r.versions = versions
				r.diff = &editor.DiffState{
					Old: editor.NewBuffer(versions.Old), New: editor.NewBuffer(versions.New),
					Layout: editor.DiffUnified, Indicators: editor.DiffClassic,
					Wrap: true, ExpandUnchanged: true, TextSelection: true,
				}
				comment.content, comment.fragments, comment.reveal = record.Content, parts, true
			}
			comment.bump()
			r.bump()
			a.refresh()
		})
	}()
}

func downloadDiffComment(ctx context.Context, target app.AttachmentTarget, staging *attachments.Repository, ref domain.Attachment) (
	record domain.DiffCommentRecord, versions domain.FileVersions, parts []editor.DiffTextFragment, err error,
) {
	read := func(a domain.Attachment, value any) error {
		path, err := target.Download(ctx, staging, a)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, value)
	}
	if err = read(ref, &record); err != nil {
		return
	}
	unavailable := errors.New("无法核对评论的原始代码快照")
	if record.Snapshot.Kind != domain.DiffSnapshotResource ||
		record.Content.FileSnapshot != "" && record.Content.FileSnapshot != record.Snapshot.SHA256 {
		err = unavailable
		return
	}
	if err = read(record.Snapshot, &versions); err != nil {
		return
	}
	if versions.Path == "" || record.Content.Path != versions.Path || record.Content.Comparison != versions.Comparison ||
		len(record.Content.Fragments) == 0 {
		err = unavailable
		return
	}
	for _, part := range record.Content.Fragments {
		side, text := editor.DiffNew, versions.New
		switch part.Side {
		case "base":
			side, text = editor.DiffOld, versions.Old
		case "target":
		default:
			err = unavailable
			return
		}
		if part.Start < 0 || part.End <= part.Start || part.End > len(text) || text[part.Start:part.End] != part.Text {
			err = unavailable
			return
		}
		parts = append(parts, editor.DiffTextFragment{Side: side, Start: part.Start, End: part.End})
	}
	return
}

func (a *mobileApp) savedDiffCommentView(r *reviewState, close func()) {
	saved := r.comment
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Background(mobilePalette.canvas)).Children(func() {
		ui.Dynamic(func() {
			_ = saved.signal().Get()
			_ = r.signal().Get()
			_ = a.signals().reviewRev.Get()
			if saved.edit != nil {
				_ = saved.edit.request.signal().Get()
			}
			p := palette()
			if close != nil {
				ui.Row().Style(s.MinHeight(55), s.Align(s.Center), s.Padding(2, 8, 4, 8)).Children(func() {
					oneLine("代码评论", conversationTitle, mobilePalette.ink).Style(s.Grow(1), s.Padding(0, 8, 0, 8), s.FontWeight(650))
					iconButton("关闭代码评论", closeSymbol, toolbarIconSize, close).Disabled(saved.edit != nil && saved.edit.request.busy)
				})
			}
			if r.diff == nil {
				ui.Column().Style(s.Padding(8, pageInset)).Children(func() {
					if r.err != "" {
						mobileMessage(r.err)
						action("重试", func() { a.loadSavedDiffComment(r) }).Style(s.AlignSelf(s.Start))
					} else {
						mobileMessage("正在读取代码评论…")
					}
				})
				return
			}
			ui.Column().Style(s.Padding(pageTopInset, pageInset, 6, pageInset), s.Gap(4), s.NoShrink(true)).Children(func() {
				oneLine(r.versions.Path, controlTextSize, mobilePalette.ink).Style(s.FontWeight(650))
				comparison := r.versions.Comparison
				label(savedDiffEndpointName(comparison.Base)+" → "+savedDiffEndpointName(comparison.Target), captionTextSize, mobilePalette.secondary).
					Style(s.Wrap(true), s.MaxLines(3), s.Ellipsis("…"))
				if saved.edit != nil {
					ui.Column().Key("saved-comment-edit").Style(s.Width(s.Fill), s.Gap(4), mobileLiftFadeStyle(160*time.Millisecond, 4)).Children(func() {
						a.savedDiffCommentEditor(r)
					})
				} else {
					ui.Column().Key("saved-comment-read").Style(s.Width(s.Fill), s.Gap(4), mobileLiftFadeStyle(160*time.Millisecond, 4)).Children(func() {
						ui.ScrollView().Key("comment-text").Style(s.MaxHeight(112), s.Width(s.Fill)).Children(func() {
							label(saved.content.Comment, controlTextSize, mobilePalette.ink).Selectable().Style(s.Wrap(true))
						})
						if saved.draft != nil {
							action("编辑评论", func() {
								saved.edit = &mobileDiffCommentEdit{text: saved.content.Comment}
								saved.bump()
							}).Style(s.AlignSelf(s.Start))
						}
					})
				}
				first := saved.content.Fragments[saved.active]
				title := savedDiffRangeName(first)
				pick := func(index int) {
					saved.active, saved.reveal = index, true
					saved.bump()
				}
				if len(saved.fragments) == 1 {
					secondaryAction(title, func() { pick(0) }).Label("评论选区").Value(title).Style(s.AlignSelf(s.Start)).
						ContextMenu(func(m *ui.Menu) {
							m.Item("复制当前选区").OnClick(func() {
								copyTextWithFeedback("copy-diff-selection", first.Text, "已复制当前选区")
							})
						})
				} else {
					iconAction(title, "评论选区", nil, 0, pickerSymbol, pickerIconSize, captionTextSize, 550, nil).
						Value(title).Style(s.AlignSelf(s.Start)).Menu(func(m *ui.Menu) {
						for i, part := range saved.content.Fragments {
							idx := i
							menuChoice(m, savedDiffRangeName(part), saved.active == idx, func() { pick(idx) })
						}
						m.Separator()
						m.Item("复制当前选区").OnClick(func() {
							copyTextWithFeedback("copy-diff-selection", first.Text, "已复制当前选区")
						})
					})
				}
			})
			a.styleMobileDiff(r.diff, true)
			r.diff.Theme.Modified = p.secondary
			if saved.rendered == nil && !r.diff.Comparing() {
				saved.rendered = make([][]editor.DiffTextFragment, len(saved.fragments))
				for i, part := range saved.fragments {
					saved.rendered[i] = r.diff.UnifiedTextFragments(part)
				}
			}
			r.diff.TextHighlights = r.diff.TextHighlights[:0]
			for _, fragments := range saved.rendered {
				for _, part := range fragments {
					r.diff.TextHighlights = append(r.diff.TextHighlights, editor.DiffTextHighlight{
						Side: part.Side, Start: part.Start, End: part.End, Color: p.ink.Alpha(.19),
					})
				}
			}
			revealScroll := func() bool {
				if !saved.reveal || r.diff == nil {
					return false
				}
				if saved.rendered == nil && !r.diff.Comparing() {
					saved.rendered = make([][]editor.DiffTextFragment, len(saved.fragments))
					for i, part := range saved.fragments {
						saved.rendered[i] = r.diff.UnifiedTextFragments(part)
					}
				}
				height := r.diff.ViewportHeight()
				if height <= 0 || saved.rendered == nil {
					return true
				}
				if saved.edit != nil && saved.viewport-height > 1 {
					saved.reveal = true
				}
				saved.viewport = height
				part := saved.fragments[saved.active]
				onScreen := part
				if projected := saved.rendered[saved.active]; len(projected) != 0 {
					onScreen = projected[0]
				}
				y, ok := r.diff.TextFragmentScrollTarget(onScreen)
				if !ok {
					line := saved.content.Fragments[saved.active].StartLine
					y = r.diff.LineTop(part.Side, line-1) - height*.35
				}
				r.diff.SetScrollY(y)
				saved.reveal = false
				return false
			}
			if revealScroll() {
				ui.OnFrame(func(ui.Frame) bool {
					return revealScroll()
				})
			}
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Radius(cardRadius), s.Overflow(s.Clip), s.Margin(0, pageInset, 12, pageInset)).Children(func() {
				editor.DiffView(r.diff).Style(s.Width(s.Fill), s.Height(s.Fill)).Label("历史差异：" + r.versions.Path)
			})
		})
	})
}

func (a *mobileApp) savedDiffCommentEditor(r *reviewState) {
	saved, edit := r.comment, r.comment.edit
	textSig := ui.NewSignal(edit.text)
	ui.Watch(textSig.Get, func(next, _ string) { edit.text = next })
	mobileTextArea(textSig, "评论内容").Key("saved-comment-input").
		Style(s.Height(76), s.Radius(8), s.Background(mobilePalette.inset)).Disabled(edit.request.busy)
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		secondaryAction("取消", func() { saved.edit = nil; saved.bump() }).
			Label("取消编辑评论").Disabled(edit.request.busy)
		primaryAction("保存评论", func() { a.saveDraftDiffComment(r) }).
			Disabled(func() bool {
				edit.request.signal().Get()
				t := textSig.Get()
				return edit.request.busy || strings.TrimSpace(t) == "" || t == saved.content.Comment
			})
	})
	edit.request.status()
}

func (a *mobileApp) saveDraftDiffComment(r *reviewState) {
	saved, edit := r.comment, r.comment.edit
	draft := saved.draft
	if !draft.current(a, saved.draftPage) || draft.pending() {
		edit.request.err = "原草稿已改变，请返回草稿后重试"
		return
	}
	original, chip := saved.reference, draft.chipMaker()
	epoch, generation := a.model.ConnectionEpoch, a.model.Snapshot.Generation
	in := protocol.DiffCommentInput{
		GitQuery: protocol.GitQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID},
		Snapshot: r.versions.Snapshot, Comment: edit.text, Fragments: saved.content.Fragments,
	}
	a.pageJob(r.parent, &edit.request, "diff.comment", in, decodePage(func(updated domain.Attachment) error {
		if saved.edit != edit || r.parent == a.detail && a.review != r || !draft.current(a, saved.draftPage) ||
			draft.pending() || a.model.ConnectionEpoch != epoch || a.model.Snapshot.Generation != generation {
			return errors.New("原草稿已改变，请返回草稿后重试")
		}
		if updated.Kind != domain.DiffCommentResource || updated.ID == "" {
			return errors.New("设备未返回有效的评论")
		}
		if !draft.ReplaceAttachment(a.model, draft.target.key, original, updated, chip) {
			return errors.New("原草稿中已找不到这条评论")
		}
		saved.reference, saved.content.Comment, saved.edit = updated, in.Comment, nil
		saved.bump()
		a.save()
		a.refresh()
		return nil
	}))
}

func savedDiffEndpointName(endpoint domain.DiffEndpoint) string {
	if endpoint.Kind == "worktree" {
		return "保存时的工作目录"
	}
	name := comparisonEndpointName(endpoint)
	if endpoint.Commit != "" {
		name += " " + endpoint.Commit[:min(7, len(endpoint.Commit))]
	}
	return name
}

func savedDiffRangeName(part domain.CodeSelection) string {
	side := "目标"
	if part.Side == "base" {
		side = "基准"
	}
	if part.StartLine == part.EndLine {
		return fmt.Sprintf("%s · 第 %d 行 · %d–%d", side, part.StartLine, part.StartColumn, part.EndColumn)
	}
	return fmt.Sprintf("%s · 第 %d–%d 行", side, part.StartLine, part.EndLine)
}
