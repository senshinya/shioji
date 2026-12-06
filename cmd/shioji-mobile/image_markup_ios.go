package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/markup"
)

type mobileImageMarkupCache struct {
	baseBytes []byte
	baseName  string
	doc       markup.Document
}

type mobileImageMarkupState struct {
	draftKey       string
	attachmentID   string
	baseBytes      []byte
	baseName       string
	baseSrc        image.Image
	imgWidth       int
	imgHeight      int
	doc            markup.Document
	activeTool     markup.Tool
	activeColor    string
	strokeWidth    float64
	drawing        *markup.Annotation
	pendingTextPos *markup.Point
	pendingText    string
	canvasRect     ui.Rect
	cachedVersion  int
	cachedBitmap   *ui.Bitmap
	saving         bool
	err            string
}

func (s *mobileImageMarkupState) renderBitmap() *ui.Bitmap {
	if s.baseSrc == nil {
		return nil
	}
	// Cache the rasterized committed document; active drags are painted as
	// lightweight vector overlays directly in Draw so moves stay smooth.
	if s.cachedBitmap != nil && s.cachedVersion == len(s.doc.Annotations)+1 {
		return s.cachedBitmap
	}
	s.cachedBitmap = ui.NewBitmap(markup.RenderToImage(s.baseSrc, s.doc))
	s.cachedVersion = len(s.doc.Annotations) + 1
	return s.cachedBitmap
}

func paintMobileMarkupPreview(p *ui.Painter, r ui.Rect, ann markup.Annotation) {
	col := ui.Hex(ann.Color)
	minDim := min(r.W, r.H)
	stroke := max(float32(2), float32(ann.StrokeWidth)*minDim)
	toScreen := func(pt markup.Point) (float32, float32) {
		return r.X + float32(pt.X)*r.W, r.Y + float32(pt.Y)*r.H
	}
	switch ann.Tool {
	case markup.ToolBrush:
		if len(ann.Points) == 1 {
			x, y := toScreen(ann.Points[0])
			p.Fill(ui.Rect{X: x - stroke/2, Y: y - stroke/2, W: stroke, H: stroke}, col, stroke/2)
		} else if len(ann.Points) >= 2 {
			pts := make([][2]float32, len(ann.Points))
			for i, pt := range ann.Points {
				x, y := toScreen(pt)
				pts[i] = [2]float32{x, y}
			}
			p.StrokePolyline(pts, stroke, col)
		}
	case markup.ToolRect:
		if len(ann.Points) >= 2 {
			x0, y0 := toScreen(ann.Points[0])
			x1, y1 := toScreen(ann.Points[1])
			rx, ry := min(x0, x1), min(y0, y1)
			rw, rh := float32(math.Abs(float64(x1-x0))), float32(math.Abs(float64(y1-y0)))
			if rw > 0 || rh > 0 {
				p.Stroke(ui.Rect{X: rx, Y: ry, W: rw, H: rh}, col, 3, stroke)
			}
		}
	case markup.ToolArrow:
		if len(ann.Points) >= 2 {
			x0, y0 := toScreen(ann.Points[0])
			x1, y1 := toScreen(ann.Points[1])
			p.StrokePolyline([][2]float32{{x0, y0}, {x1, y1}}, stroke, col)
			dx, dy := float64(x1-x0), float64(y1-y0)
			dist := math.Hypot(dx, dy)
			if dist > 4 {
				ux, uy := dx/dist, dy/dist
				head := math.Min(dist*0.4, math.Max(12, float64(stroke)*3.2))
				wing := head * 0.52
				bx, by := float64(x1)-ux*head, float64(y1)-uy*head
				p.StrokePolyline([][2]float32{
					{float32(bx - uy*wing), float32(by + ux*wing)},
					{x1, y1},
					{float32(bx + uy*wing), float32(by - ux*wing)},
				}, stroke, col)
			}
		}
	case markup.ToolStep:
		if len(ann.Points) >= 1 {
			cx, cy := toScreen(ann.Points[0])
			rad := max(float32(11), minDim*0.028)
			p.Fill(ui.Rect{X: cx - rad - 1.5, Y: cy - rad - 1.5, W: (rad + 1.5) * 2, H: (rad + 1.5) * 2}, ui.RGB(255, 255, 255), rad+1.5)
			p.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, col, rad)
			num := ann.StepNumber
			if num <= 0 {
				num = 1
			}
			label := strconv.Itoa(num)
			tw, th := p.MeasureText(rad*2, ui.Span{Text: label, Size: 12})
			p.Text(cx-tw/2, cy-th/2, label, 12, ui.RGB(255, 255, 255))
		}
	case markup.ToolText:
		if len(ann.Points) >= 1 {
			paintMobileMarkupTextPin(p, r, ann.Points[0], ann.Color)
		}
	}
}

func paintMobileMarkupTextPin(p *ui.Painter, r ui.Rect, pt markup.Point, hex string) {
	cx := r.X + float32(pt.X)*r.W
	cy := r.Y + float32(pt.Y)*r.H
	p.Fill(ui.Rect{X: cx - 6, Y: cy - 6, W: 12, H: 12}, ui.RGB(255, 255, 255), 6)
	p.Fill(ui.Rect{X: cx - 4.5, Y: cy - 4.5, W: 9, H: 9}, ui.Hex(hex), 4.5)
}

func (s *mobileImageMarkupState) invalidateBitmap() {
	s.cachedVersion = 0
	s.cachedBitmap = nil
}

func mobileFitImageRect(bounds ui.Rect, imgW, imgH int) ui.Rect {
	if bounds.W <= 0 || bounds.H <= 0 || imgW <= 0 || imgH <= 0 {
		return bounds
	}
	scale := min(bounds.W/float32(imgW), bounds.H/float32(imgH))
	w := float32(imgW) * scale
	h := float32(imgH) * scale
	return ui.Rect{
		X: bounds.X + (bounds.W-w)/2,
		Y: bounds.Y + (bounds.H-h)/2,
		W: w,
		H: h,
	}
}

func mobileNormalizeMarkupPoint(r ui.Rect, x, y float32) (markup.Point, bool) {
	if r.W <= 0 || r.H <= 0 {
		return markup.Point{}, false
	}
	nx := float64((x - r.X) / r.W)
	ny := float64((y - r.Y) / r.H)
	if nx < 0 {
		nx = 0
	} else if nx > 1 {
		nx = 1
	}
	if ny < 0 {
		ny = 0
	} else if ny > 1 {
		ny = 1
	}
	return markup.Point{X: nx, Y: ny}, true
}

func (s *mobileImageMarkupState) handleCanvasInput(ev ui.InputEvent) bool {
	if s.saving {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		r := s.canvasRect
		if ev.Button != 0 || ev.X < r.X || ev.X > r.X+r.W || ev.Y < r.Y || ev.Y > r.Y+r.H {
			return false
		}
		pt, ok := mobileNormalizeMarkupPoint(r, ev.X, ev.Y)
		if !ok {
			return false
		}
		s.drawing = &markup.Annotation{
			ID:          domain.NewID(),
			Tool:        s.activeTool,
			Color:       s.activeColor,
			StrokeWidth: s.strokeWidth,
			Points:      []markup.Point{pt},
		}
		if s.activeTool == markup.ToolArrow || s.activeTool == markup.ToolRect {
			s.drawing.Points = append(s.drawing.Points, pt)
		} else if s.activeTool == markup.ToolStep {
			s.drawing.StepNumber = s.doc.NextStepNumber()
		}
		return true
	case ui.InputPointerMove:
		if s.drawing == nil {
			return false
		}
		s.updateCanvasDrawing(ev.X, ev.Y)
		return true
	case ui.InputPointerUp:
		if s.drawing == nil {
			return false
		}
		if ev.Canceled {
			s.drawing = nil
			return true
		}
		s.updateCanvasDrawing(ev.X, ev.Y)
		drawing := *s.drawing
		s.drawing = nil
		switch drawing.Tool {
		case markup.ToolText:
			s.pendingTextPos = &drawing.Points[0]
			s.pendingText = ""
			return true
		case markup.ToolStep:
			drawing.StepNumber = s.doc.NextStepNumber()
		case markup.ToolArrow, markup.ToolRect:
			if drawing.Points[0] == drawing.Points[1] {
				return true
			}
		}
		s.doc.Annotations = append(s.doc.Annotations, drawing)
		s.invalidateBitmap()
		return true
	}
	return false
}

func (s *mobileImageMarkupState) updateCanvasDrawing(x, y float32) {
	pt, ok := mobileNormalizeMarkupPoint(s.canvasRect, x, y)
	if !ok {
		return
	}
	points := s.drawing.Points
	switch s.drawing.Tool {
	case markup.ToolBrush:
		if points[len(points)-1] != pt {
			s.drawing.Points = append(points, pt)
		}
	case markup.ToolArrow, markup.ToolRect:
		points[1] = pt
	case markup.ToolStep, markup.ToolText:
		points[0] = pt
	}
}

func (a *mobileApp) openImageMarkup(parent *mygo.Window, target mobileDraftTarget, editor *mobileDraftEditor, entry app.DraftAttachment) {
	item := entry.Attachment
	if !strings.HasPrefix(item.MIME, "image/") {
		return
	}
	root := a.splitRoot()
	if root.imageMarkups == nil {
		root.imageMarkups = map[string]*mobileImageMarkupCache{}
	}
	openWithBytes := func(raw []byte, baseName string, doc markup.Document) {
		src, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			editor.attachmentError = "无法解析图片：" + err.Error()
			a.refresh()
			return
		}
		b := src.Bounds()
		st := &mobileImageMarkupState{
			draftKey:     target.key,
			attachmentID: item.ID,
			baseBytes:    raw,
			baseName:     baseName,
			baseSrc:      src,
			imgWidth:     b.Dx(),
			imgHeight:    b.Dy(),
			doc:          doc,
			activeTool:   markup.ToolArrow,
			activeColor:  markup.Palette[0],
			strokeWidth:  0.009,
		}
		var w *mygo.Window
		commit := func() {
			if st.saving {
				return
			}
			if st.pendingTextPos != nil && strings.TrimSpace(st.pendingText) != "" {
				st.doc.Annotations = append(st.doc.Annotations, markup.Annotation{
					ID:          domain.NewID(),
					Tool:        markup.ToolText,
					Color:       st.activeColor,
					StrokeWidth: st.strokeWidth,
					Points:      []markup.Point{*st.pendingTextPos},
					Text:        strings.TrimSpace(st.pendingText),
				})
				st.pendingTextPos = nil
				st.pendingText = ""
			}
			st.saving = true
			st.err = ""
			if w != nil {
				w.Invalidate()
			}
			baseCopy := slices.Clone(st.baseBytes)
			docCopy := st.doc.Clone()
			outName := st.baseName
			if !strings.HasSuffix(strings.ToLower(outName), ".png") {
				ext := filepath.Ext(outName)
				outName = strings.TrimSuffix(outName, ext) + ".png"
			}
			go func() {
				pngBytes, err := markup.RenderPNG(baseCopy, docCopy)
				var next domain.Attachment
				if err == nil {
					if a.directory != "" {
						staging := attachments.New(filepath.Join(a.directory, "attachments"))
						next, err = staging.Save(outName, pngBytes)
					} else {
						next, err = attachments.Describe(outName, pngBytes)
					}
				}
				mygo.RunOnMain(func() {
					st.saving = false
					if err != nil {
						st.err = "生成标注图片失败：" + err.Error()
						if w != nil {
							w.Invalidate()
						}
						return
					}
					root.imageMarkups[next.ID] = &mobileImageMarkupCache{
						baseBytes: baseCopy,
						baseName:  st.baseName,
						doc:       docCopy,
					}
					// Replace staged attachment entry with annotated PNG and trigger upload.
					list := slices.Clone(a.model.Attachments[target.key])
					replaced := false
					for i := range list {
						if list[i].Attachment.ID == st.attachmentID {
							list[i].Attachment = next
							list[i].Ready = a.preview
							list[i].Error = ""
							replaced = true
							break
						}
					}
					if replaced {
						a.model.Attachments[target.key] = list
						a.save()
						if !a.preview {
							a.uploadDraftAttachment(target, next)
						}
					}
					if w != nil {
						w.Pop()
					}
					a.refresh()
				})
			}()
		}
		w = a.page("图片标注", func(c *ui.Context) {
			a.mobileImageMarkupView(c, st, commit)
		})
		a.pushWithCommit(parent, w, "完成标注", commit)
	}

	if cached := root.imageMarkups[item.ID]; cached != nil && len(cached.baseBytes) > 0 {
		openWithBytes(cached.baseBytes, cached.baseName, cached.doc.Clone())
		return
	}
	if a.directory == "" {
		return
	}
	staging := attachments.New(filepath.Join(a.directory, "attachments"))
	m := a.model
	controller, connected := a.controller, m.Connected && entry.DeviceID == m.Snapshot.DeviceID
	go func() {
		filePath, err := staging.Path(attachments.StagingWorkspace, item)
		if err != nil && entry.Ready && connected && controller != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			worker := app.RemoteAttachmentTarget(entry.DeviceID, entry.WorkspaceID, controller.DialDeviceStream)
			filePath, err = worker.Download(ctx, staging, item)
		}
		var raw []byte
		if err == nil {
			raw, err = os.ReadFile(filePath)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				editor.attachmentError = "读取待标注图片失败：" + err.Error()
				a.refresh()
				return
			}
			openWithBytes(raw, item.Name, markup.NewDocument(item.ID))
		})
	}()
}

// mobileImageMarkupView renders the native touch-friendly non-destructive
// 5-tool image markup canvas, floating tool/color bar, and inline text callout bar.
func (a *mobileApp) mobileImageMarkupView(c *ui.Context, st *mobileImageMarkupState, onCommit func()) {
	p := palette(c)
	ui.Column(c.Key("mobile-image-markup")).Fill().Background(p.canvas).Children(func() {
		// Top info + undo/clear bar
		ui.Row(c.Key("mk-top")).FillWidth().Padding(8, pageInset, 6, pageInset).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			oneLine(c, fmt.Sprintf("无损标注 · 共 %d 处", len(st.doc.Annotations)), captionTextSize, p.secondary).Grow(1).MinWidth(0)
			iconButton(c.Key("mk-undo"), "撤销上一步", undoSymbol, 16, func() {
				if len(st.doc.Annotations) > 0 {
					st.doc.Annotations = st.doc.Annotations[:len(st.doc.Annotations)-1]
					st.invalidateBitmap()
				}
			}).Disabled(len(st.doc.Annotations) == 0 || st.saving)
			action(c.Key("mk-clear"), "清空", func() {
				st.doc.Annotations = nil
				st.pendingTextPos = nil
				st.invalidateBitmap()
			}).PaddingX(6).Disabled(len(st.doc.Annotations) == 0 || st.saving)
		})

		mobileDisclosureBody(c.Key("mk-text-disclosure"), st.pendingTextPos != nil, func(c *ui.Context) {
			if st.pendingTextPos == nil {
				return
			}
			ui.Row(c.Key("mk-text-bar")).FillWidth().Padding(4, pageInset, 6, pageInset).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				in := ui.TextInputBase(c.Key("mk-text-in"), &st.pendingText).Placeholder("输入标注文字…").FontSize(14 * c.Preferences().TextScale).
					TextColor(p.ink).PlaceholderColor(p.secondary).Background(p.inset).Radius(10).
					Padding(8, 10).Grow(1).MinWidth(0).Label("标注文字")
				addText := func() {
					if trimmed := strings.TrimSpace(st.pendingText); trimmed != "" {
						st.doc.Annotations = append(st.doc.Annotations, markup.Annotation{
							ID:          domain.NewID(),
							Tool:        markup.ToolText,
							Color:       st.activeColor,
							StrokeWidth: st.strokeWidth,
							Points:      []markup.Point{*st.pendingTextPos},
							Text:        trimmed,
						})
						st.invalidateBitmap()
					}
					st.pendingTextPos = nil
					st.pendingText = ""
				}
				if in.Submitted() {
					addText()
				}
				action(c.Key("mk-text-ok"), "添加", addText).PaddingX(8)
			})
		})

		// Interactive touch canvas
		var canvas ui.Element
		ui.Column(c.Key("mk-canvas-wrap")).FillWidth().Grow(1).MinHeight(200).Padding(0, pageInset, 8, pageInset).Children(func() {
			canvas = ui.Column(c.Key("mk-canvas")).Fill().Radius(cardRadius).Clip().
				Background(p.panel).Border(1, p.line).Label("图片标注画布")
		})
		// Keep the canvas fixed while giving it both axes of a touch drag.
		canvas.Draggable(nil, ui.DraggableOptions{Bounds: &ui.Rect{}, Rigid: true})
		canvas.Draw(func(painter *ui.Painter, r ui.Rect) {
			// HandleInput reports positions relative to the canvas, while Draw
			// paints in window coordinates.
			st.canvasRect = mobileFitImageRect(ui.Rect{W: r.W, H: r.H}, st.imgWidth, st.imgHeight)
			imgRect := st.canvasRect
			imgRect.X += r.X
			imgRect.Y += r.Y
			if bmp := st.renderBitmap(); bmp != nil {
				painter.Image(bmp, imgRect, ui.Contain)
			}
			if st.drawing != nil {
				paintMobileMarkupPreview(painter, imgRect, *st.drawing)
			} else if st.pendingTextPos != nil {
				paintMobileMarkupTextPin(painter, imgRect, *st.pendingTextPos, st.activeColor)
			}
		})
		canvas.HandleInput(st.handleCanvasInput)

		if st.err != "" {
			label(c.Key("mk-err"), st.err, captionTextSize, p.warning).Padding(0, pageInset, 6)
		}

		// Bottom floating toolbar: 5 tools + color swatches + commit button
		ui.Column(c.Key("mk-dock")).FillWidth().Padding(4, pageInset, 16, pageInset).Gap(10).Shrink(0).Children(func() {
			// 5 tools segmented pill
			ui.Row(c.Key("mk-tools")).FillWidth().Padding(4).Radius(14).Background(p.floating).Border(1, p.floatingEdge).
				Shadow(0, 2, 10, 0, p.floatingShadow).Gap(2).AlignItems(ui.Center).Children(func() {
				tools := []struct {
					tool  markup.Tool
					label string
					icon  *ui.SVG
				}{
					{markup.ToolArrow, "箭头", markupArrowSymbol},
					{markup.ToolRect, "矩形", markupRectSymbol},
					{markup.ToolBrush, "画笔", pencilSymbol},
					{markup.ToolText, "文字", markupTextSymbol},
					{markup.ToolStep, "序号", markupStepSymbol},
				}
				for _, item := range tools {
					item := item
					active := st.activeTool == item.tool
					bg := ui.Color{}
					fg := p.secondary
					if active {
						bg = p.selected
						fg = p.ink
					}
					mobileButton(c.Key("mk-tool:"+string(item.tool)), item.label, func() {
						st.activeTool = item.tool
						st.pendingTextPos = nil
					}).Grow(1).MinHeight(42).Radius(10).Background(bg).
						AlignItems(ui.Center).Justify(ui.Center).Gap(4).Children(func() {
						ui.Icon(c, item.icon).Size(15, 15).TextColor(fg).PassThrough()
						oneLine(c, item.label, 12, fg).FontWeight(500).PassThrough()
					})
				}
			})

			// Color swatches + primary apply button
			ui.Row(c.Key("mk-bottom-row")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Row(c.Key("mk-colors")).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					for _, hex := range markup.Palette {
						hex := hex
						col := ui.Hex(hex)
						sw := mobileButton(c.Key("mk-col:"+hex), "颜色 "+hex, func() {
							st.activeColor = hex
						}).MinWidth(28).MinHeight(28).Width(28).Height(28).Radius(14).Background(col).Shrink(0)
						if st.activeColor == hex {
							sw.Border(2.5, p.ink)
						} else {
							sw.Border(1, p.line)
						}
					}
				})
				if onCommit != nil {
					applyTitle := "完成标注"
					if st.saving {
						applyTitle = "生成中…"
					}
					mobileButton(c.Key("mk-apply"), applyTitle, onCommit).Disabled(st.saving).
						MinWidth(88).MinHeight(40).PaddingX(16).Radius(20).Background(p.ink).Shrink(0).
						AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						oneLine(c, applyTitle, 14, p.canvas).FontWeight(600).PassThrough()
					})
				}
			})
		})
	})
}
