//go:build ios || android

package main

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileSessionEntryImageLoadKeepsReadingPosition(t *testing.T) {
	for _, kind := range []string{"markdown", "part", "attachment", "mixed"} {
		for _, mode := range []string{"opening", "following", "reading", "reduced", "dark"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				const marker = "连接恢复后，延迟已稳定。"
				session := domain.Session{ID: "s", WorkspaceID: "w", ThreadID: "thread", Status: domain.ExecutionCompleted}
				att := domain.Attachment{ID: "chart", Name: "延迟对比", Size: 100, MIME: "image/png"}
				key := mobileImageKey{workspace: "w", session: "s", target: "docs/chart.png", scope: "\x00"}
				picture := domain.Item{ID: "chart", Order: 2, Kind: "assistant", Final: true, Text: "![延迟对比](docs/chart.png)"}
				if kind == "attachment" || kind == "part" {
					key = mobileImageKey{workspace: "w", attachment: att}
					picture.Text = ""
					if kind == "part" {
						picture.Parts = []domain.ContentPart{{Kind: "image", Attachment: &att}}
					} else {
						picture.Attachments = []domain.Attachment{att}
					}
				} else if kind == "mixed" {
					att.Name = "采样记录"
					picture.Attachments = []domain.Attachment{att}
				}
				detail := domain.SessionDetail{Session: session, HistoryLoaded: true, Sequence: 4, Items: []domain.Item{
					{ID: "older", Order: 1, Kind: "assistant", Text: strings.Repeat("较早的记录。\n\n", 22) + "图表生成完毕。", Final: true},
					picture,
					{ID: "user", Order: 3, Kind: "user", Text: "重连后的延迟怎么样？", Final: true},
					{ID: "answer", Order: 4, Kind: "assistant", Text: marker, Final: true},
				}}
				a := newAlignmentTestApp(session, detail)
				a.preview = true // The attachment action needs a window, without marking a real session read.
				a.directory = t.TempDir()
				a.controller = app.NewController("")
				pending := func(key mobileImageKey) *mobileImageEntry {
					entry := &mobileImageEntry{changed: ui.NewSignal(struct{}{}), cancel: func() {}, epoch: a.model.ConnectionEpoch}
					a.imageCache().entries[key] = entry
					return entry
				}
				entry := pending(key)
				var second *mobileImageEntry
				if kind == "mixed" {
					second = pending(mobileImageKey{workspace: "w", attachment: att})
				}
				parent := &mygo.Window{}
				tester := ui.NewTesterWith(func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
						a.renderTranscript(parent, session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
					})
				}, 393, 530, ui.TesterOptions{Dark: mode == "dark", ReduceMotion: mode == "reduced"})
				defer tester.Close()
				if mode == "opening" {
					tester.Frame()
				} else {
					tester.Advance(time.Second)
				}
				list := a.history[session.ID]
				wantFollow := mode != "reading"
				anchor := marker
				if mode == "reading" {
					tester.Scroll(ui.Point{X: 180, Y: 260}, 0, -90)
					tester.Frame()
					anchor = "图表生成完毕。"
				}
				before, ok := tester.Find(anchor)
				card, found := tester.AccessByRole(ui.RoleButton, "预览 延迟对比")
				if !ok || before.Y < 0 || !found || list.FollowingEnd() != wantFollow {
					t.Fatal("missing initial position or loading card", before, card, list.FollowingEnd(), tester.Texts())
				}
				// Complete the mounted request without a model sync or a row rebuild.
				complete := func(e *mobileImageEntry) {
					e.cancel, e.image = nil, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 224, 128)))
					e.changed.Notify()
				}
				var secondHeight float32
				if second != nil {
					r, found := tester.AccessByRole(ui.RoleButton, "预览 采样记录")
					if !found {
						t.Fatal("missing second placeholder")
					}
					secondHeight = r.Bounds.H
				}
				complete(entry)
				var worst float64
				var intermediate bool
				for i := range 45 {
					if second != nil && i == 4 {
						// A second completion overlaps the first animation and a model refresh.
						complete(second)
						a.Sync()
					}
					tester.Frame()
					pos, visible := tester.Find(anchor)
					if !visible || list.FollowingEnd() != wantFollow {
						t.Fatal("lost anchor", i)
					}
					worst = max(worst, math.Abs(float64(pos.Y-before.Y)))
					r, found := tester.AccessByRole(ui.RoleButton, "预览 延迟对比")
					if !found {
						t.Fatal("lost thumbnail", i)
					}
					if h := r.Bounds.H - card.Bounds.H; h > 1 && h < 47 {
						intermediate = true
					}
				}
				loaded, ok := tester.AccessByRole(ui.RoleButton, "预览 延迟对比")
				if !ok || math.Abs(float64(loaded.Bounds.H-card.Bounds.H-48)) > 0.5 || intermediate == (mode == "reduced") {
					t.Errorf("unexpected transition %v -> %v intermediate=%t", card.Bounds, loaded.Bounds, intermediate)
				}
				if second != nil {
					r, found := tester.AccessByRole(ui.RoleButton, "预览 采样记录")
					if !found || math.Abs(float64(r.Bounds.H-secondHeight-48)) > .5 {
						t.Fatal("second thumbnail failed to expand", secondHeight, r.Bounds)
					}
				}
				t.Logf("peak displacement %.3f DIP", worst)
				if mode == "following" && list.FollowAnimation() == nil {
					t.Error("image completion disabled subsequent output animation")
				}
				if worst > 1 || (wantFollow && !list.AtEnd()) {
					t.Errorf("image displaced anchor by %.2f DIP, following=%t", worst, list.FollowingEnd())
				}
			})
		}
	}
}
