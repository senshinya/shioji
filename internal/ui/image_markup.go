package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/markup"
)

var (
	markupAnnotateIcon = svg("M4 16l3.5-1 8-8-2.5-2.5-8 8L4 16Zm8-10.5 2.5 2.5")
	markupArrowIcon    = svg("M5 15L15 5M8.5 5H15v6.5")
	markupRectIcon     = svg("M4 5.5A1.5 1.5 0 0 1 5.5 4h9A1.5 1.5 0 0 1 16 5.5v9A1.5 1.5 0 0 1 14.5 16h-9A1.5 1.5 0 0 1 4 14.5v-9Z")
	markupBrushIcon    = svg("M4 14c2-4 4-4 6 0s4 4 6-2")
	markupTextIcon     = svg("M5 5h10M10 5v10")
	markupStepIcon     = svg("M10 3.5a6.5 6.5 0 1 1 0 13 6.5 6.5 0 0 1 0-13ZM10 7v6")
	markupUndoIcon     = svg("M6.5 8.5H13a3.5 3.5 0 1 1 0 7H9M8.5 6L5.5 8.5 8.5 11")
)

// imageMarkupSidecar keeps the untouched original base image bytes alongside
// the editable vector markup.Document so every subsequent edit re-renders
// non-destructively from the original pixels.
type imageMarkupSidecar struct {
	BaseBytes []byte
	BaseName  string
	Doc       markup.Document
}

type imageMarkupEditorState struct {
	DraftKey       string
	AttachmentID   string
	BaseBytes      []byte
	BaseName       string
	BaseImage      n.ImageSource
	ImgWidth       int
	ImgHeight      int
	Doc            markup.Document
	ActiveTool     markup.Tool
	ActiveColor    string
	StrokeWidth    float64
	Drawing        *markup.Annotation
	PendingTextPos *markup.Point
	PendingText    string
	Loading        bool
	Saving         bool
	Error          string
	CanvasRect     n.Rect
}

func (v *View) isDraftImageAttachment(attID string) (string, bool) {
	key := v.Model.DraftKey()
	for _, d := range v.Model.Attachments[key] {
		if d.Attachment.ID == attID && strings.HasPrefix(d.Attachment.MIME, "image/") {
			return key, true
		}
	}
	return "", false
}

func (v *View) openImageMarkupEditor(draftKey string, a domain.Attachment) {
	if !strings.HasPrefix(a.MIME, "image/") {
		return
	}
	var baseBytes []byte
	var baseName string
	var doc markup.Document
	if v.imageMarkups != nil {
		if sc, ok := v.imageMarkups[a.ID]; ok && len(sc.BaseBytes) > 0 {
			baseBytes = sc.BaseBytes
			baseName = sc.BaseName
			doc = sc.Doc.Clone()
		}
	}
	var readPath string
	if len(baseBytes) == 0 {
		if v.StatePath == "" {
			return
		}
		path, err := v.staging().Path(attachments.StagingWorkspace, a)
		if err != nil {
			v.Model.Error = "无法读取本地待发图片进行标注"
			return
		}
		readPath = path
		baseName = a.Name
		doc = markup.NewDocument(a.ID)
	}
	ed := &imageMarkupEditorState{
		DraftKey:     draftKey,
		AttachmentID: a.ID,
		BaseBytes:    baseBytes,
		BaseName:     baseName,
		Doc:          doc,
		ActiveTool:   markup.ToolArrow,
		ActiveColor:  markup.Palette[0],
		StrokeWidth:  0.008,
	}
	decodeImage := func(raw []byte) (n.ImageSource, int, int, error) {
		src, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, fmt.Errorf("解析图片失败：%w", err)
		}
		b := src.Bounds()
		nrgba := markup.RenderToImage(src, markup.NewDocument(a.ID))
		return n.NewBitmap(nrgba), b.Dx(), b.Dy(), nil
	}
	if v.Controller != nil {
		ed.Loading = true
		v.imageMarkupModal = ed
		v.Controller.AttachmentTask(func() app.Update {
			raw := baseBytes
			var err error
			if len(raw) == 0 {
				raw, err = os.ReadFile(readPath)
				if err != nil {
					err = fmt.Errorf("读取图片失败：%w", err)
				}
			}
			var bmp n.ImageSource
			var w, h int
			if err == nil {
				bmp, w, h, err = decodeImage(raw)
			}
			return func(*app.Model) {
				if v.imageMarkupModal != ed {
					return
				}
				ed.Loading = false
				if err != nil {
					v.imageMarkupModal = nil
					v.Model.Error = err.Error()
					return
				}
				ed.BaseBytes = raw
				ed.BaseImage = bmp
				ed.ImgWidth = w
				ed.ImgHeight = h
			}
		})
		return
	}
	if len(baseBytes) == 0 {
		raw, err := os.ReadFile(readPath)
		if err != nil {
			v.Model.Error = "读取图片失败：" + err.Error()
			return
		}
		baseBytes = raw
	}
	bmp, w, h, err := decodeImage(baseBytes)
	if err != nil {
		v.Model.Error = err.Error()
		return
	}
	ed.BaseBytes = baseBytes
	ed.BaseImage = bmp
	ed.ImgWidth = w
	ed.ImgHeight = h
	v.imageMarkupModal = ed
}

func (v *View) commitImageMarkup(ed *imageMarkupEditorState) {
	if ed == nil || ed.Saving {
		return
	}
	// If user has an unconfirmed text callout, commit it before rasterizing.
	if ed.PendingTextPos != nil && strings.TrimSpace(ed.PendingText) != "" {
		ed.Doc.Annotations = append(ed.Doc.Annotations, markup.Annotation{
			ID:          domain.NewID(),
			Tool:        markup.ToolText,
			Color:       ed.ActiveColor,
			StrokeWidth: ed.StrokeWidth,
			Points:      []markup.Point{*ed.PendingTextPos},
			Text:        strings.TrimSpace(ed.PendingText),
		})
		ed.PendingTextPos = nil
		ed.PendingText = ""
	}
	ed.Saving = true
	ed.Error = ""
	docCopy := ed.Doc.Clone()
	baseCopy := append([]byte(nil), ed.BaseBytes...)
	baseName := ed.BaseName
	oldID := ed.AttachmentID
	draftKey := ed.DraftKey

	applyResult := func(newAtt domain.Attachment, err error) {
		ed.Saving = false
		if v.imageMarkupModal != ed {
			return
		}
		if err != nil {
			ed.Error = err.Error()
			return
		}
		if v.imageMarkups == nil {
			v.imageMarkups = map[string]*imageMarkupSidecar{}
		}
		delete(v.imageMarkups, oldID)
		v.imageMarkups[newAtt.ID] = &imageMarkupSidecar{
			BaseBytes: baseCopy,
			BaseName:  baseName,
			Doc:       docCopy,
		}
		if v.attachmentImages != nil {
			delete(v.attachmentImages, oldID)
			delete(v.attachmentImages, newAtt.ID)
		}
		drafts := v.Model.Attachments[draftKey]
		for i := range drafts {
			if drafts[i].Attachment.ID == oldID {
				drafts[i] = app.DraftAttachment{
					Attachment:  newAtt,
					WorkspaceID: v.Model.WorkspaceID,
					DeviceID:    v.referenceDeviceID(),
					Ready:       false,
				}
				break
			}
		}
		v.Model.Attachments[draftKey] = drafts
		v.imageMarkupModal = nil
	}

	if v.Controller != nil && v.StatePath != "" {
		store := v.staging()
		v.Controller.AttachmentTask(func() app.Update {
			pngBytes, err := markup.RenderPNG(baseCopy, docCopy)
			var a domain.Attachment
			if err == nil {
				name := baseName
				if !strings.HasSuffix(strings.ToLower(name), ".png") {
					name = strings.TrimSuffix(name, "."+strings.TrimPrefix(strings.ToLower(fileExt(name)), ".")) + ".png"
				}
				a, err = store.Save(name, pngBytes)
			}
			return func(*app.Model) {
				applyResult(a, err)
			}
		})
		return
	}
	// Synchronous fallback for unit tests without Controller.
	pngBytes, err := markup.RenderPNG(baseCopy, docCopy)
	if err != nil {
		applyResult(domain.Attachment{}, err)
		return
	}
	a, err := attachments.Describe("annotated.png", pngBytes)
	applyResult(a, err)
}

func fileExt(name string) string {
	idx := strings.LastIndex(name, ".")
	if idx < 0 {
		return ""
	}
	return name[idx:]
}

func (v *View) imageMarkupDialog(c *n.Context, t *n.Theme) {
	n.Overlay(c.Key("image-markup-host"), func() {
		ed := v.imageMarkupModal
		if ed == nil {
			return
		}
		w, h := c.Size()
		panelW := min(float32(900), w-48)
		panelH := min(float32(680), h-64)
		backdrop := n.ButtonBase(c.Key("image-markup-backdrop:" + ed.AttachmentID)).
			Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
			Background(n.RGBA(0, 0, 0, dialogBackdropOpacity)).
			Transition(fadeMotion(c, 180*time.Millisecond))
		dismissed := backdrop.Clicked() || backdrop.OverlayShortcut(0, n.KeyEscape)
		panel := n.Column(c.Key("image-markup-panel:" + ed.AttachmentID)).
			Absolute().Left((w - panelW) / 2).Top((h - panelH) / 2).
			Role(n.RoleDialog)
		dialogSurface(panel, t).Width(panelW).Height(panelH).Padding(14).Gap(10).Clip().Label("图片标注").
			Transition(popupMotion(c)).Children(func() {
			// Top toolbar: 5 tools + colors + Undo + Clear + Cancel/Apply.
			n.Row(c).FillWidth().Height(32).Shrink(0).Gap(8).AlignItems(n.Center).Children(func() {
				tools := []struct {
					tool  markup.Tool
					label string
					icon  *n.SVG
				}{
					{markup.ToolArrow, "箭头", markupArrowIcon},
					{markup.ToolRect, "矩形", markupRectIcon},
					{markup.ToolBrush, "画笔", markupBrushIcon},
					{markup.ToolText, "文字", markupTextIcon},
					{markup.ToolStep, "序号", markupStepIcon},
				}
				for _, item := range tools {
					btn := control(c.Key("markup-tool:"+string(item.tool)), 6).Height(28).Padding(0, 8).Gap(4).AlignItems(n.Center).Label(item.label).Tooltip(item.label)
					if ed.ActiveTool == item.tool {
						btn.Background(t.SurfacePressed)
					}
					btn.Children(func() {
						n.Icon(c, item.icon).Size(14, 14).TextColor(t.Text)
						n.Text(c, item.label).FontSize(12).TextColor(t.Text).SingleLine()
					})
					if btn.Clicked() {
						ed.ActiveTool = item.tool
						ed.PendingTextPos = nil
					}
				}

				n.Box(c).Width(1).Height(18).Background(t.Border)

				for _, hex := range markup.Palette {
					col := parseUIColor(hex)
					sw := n.ButtonBase(c.Key("markup-color:"+hex)).Size(20, 20).Radius(10).Background(col).Label("标注颜色 " + hex)
					if ed.ActiveColor == hex {
						sw.Border(2, t.Text)
					} else {
						sw.Border(1, t.Border)
					}
					if sw.Clicked() {
						ed.ActiveColor = hex
					}
				}

				n.Spacer(c).Grow(1)

				if iconButton(c.Key("markup-undo"), markupUndoIcon, "撤销上一步").Disabled(ed.Loading || ed.Saving || len(ed.Doc.Annotations) == 0).Clicked() {
					ed.Doc.Annotations = ed.Doc.Annotations[:len(ed.Doc.Annotations)-1]
				}
				if ghost(c.Key("markup-clear"), "清空").Height(26).FontSize(12).Disabled(ed.Loading || ed.Saving || len(ed.Doc.Annotations) == 0).Clicked() {
					ed.Doc.Annotations = nil
				}
			})

			if ed.PendingTextPos != nil {
				n.Row(c.Key("markup-text-bar")).FillWidth().Height(30).Shrink(0).Gap(6).AlignItems(n.Center).Clip().
					Transition(disclosureMotion(c, 160*time.Millisecond)).Children(func() {
					inp := n.TextInput(c.Key("markup-text-input"), &ed.PendingText).Grow(1).MinWidth(0).Height(28).Padding(0, 8).FontSize(12).Radius(6).
						Background(t.Surface).Border(1, t.Border).Placeholder("输入标注文字…").Label("标注文字")
					fieldFeedback(c, inp)
					if control(c.Key("markup-text-confirm"), 5).Height(28).PaddingX(10).Background(t.SurfacePressed).Label("添加文字标注").Children(func() {
						n.Text(c, "添加").FontSize(12).TextColor(t.Text)
					}).Clicked() {
						if trimmed := strings.TrimSpace(ed.PendingText); trimmed != "" {
							ed.Doc.Annotations = append(ed.Doc.Annotations, markup.Annotation{
								ID:          domain.NewID(),
								Tool:        markup.ToolText,
								Color:       ed.ActiveColor,
								StrokeWidth: ed.StrokeWidth,
								Points:      []markup.Point{*ed.PendingTextPos},
								Text:        trimmed,
							})
						}
						ed.PendingTextPos = nil
						ed.PendingText = ""
					}
				})
			}

			if ed.Error != "" {
				n.Text(c, ed.Error).FontSize(12).TextColor(t.Danger)
			}

			// Interactive canvas with live vector preview over original base image.
			canvas := n.Column(c.Key("markup-canvas")).FillWidth().Grow(1).MinHeight(240).Radius(8).Clip().Background(t.Surface).Border(1, t.Border).Cursor(n.CursorCrosshair).Label("图片标注画布")
			canvas.Draw(func(p *n.Painter, r n.Rect) {
				imgRect := fitImageRect(r, ed.ImgWidth, ed.ImgHeight)
				ed.CanvasRect = imgRect
				if ed.BaseImage != nil {
					p.Image(ed.BaseImage, imgRect, n.Contain)
				}
				for _, ann := range ed.Doc.Annotations {
					paintMarkupAnnotation(p, imgRect, ann)
				}
				if ed.Drawing != nil {
					paintMarkupAnnotation(p, imgRect, *ed.Drawing)
				}
			})
			canvas.HandleInput(func(ev n.InputEvent) bool {
				if ed.Loading || ed.Saving || ed.BaseImage == nil {
					return false
				}
				switch ev.Kind {
				case n.InputPointerDown:
					pt, ok := normalizeMarkupPoint(ed.CanvasRect, ev.X, ev.Y)
					if !ok {
						return false
					}
					switch ed.ActiveTool {
					case markup.ToolStep:
						ed.Doc.Annotations = append(ed.Doc.Annotations, markup.Annotation{
							ID:          domain.NewID(),
							Tool:        markup.ToolStep,
							Color:       ed.ActiveColor,
							StrokeWidth: ed.StrokeWidth,
							Points:      []markup.Point{pt},
							StepNumber:  ed.Doc.NextStepNumber(),
						})
						return true
					case markup.ToolText:
						p := pt
						ed.PendingTextPos = &p
						ed.PendingText = ""
						return true
					case markup.ToolBrush:
						ed.Drawing = &markup.Annotation{
							ID:          domain.NewID(),
							Tool:        markup.ToolBrush,
							Color:       ed.ActiveColor,
							StrokeWidth: ed.StrokeWidth,
							Points:      []markup.Point{pt},
						}
						return true
					default:
						ed.Drawing = &markup.Annotation{
							ID:          domain.NewID(),
							Tool:        ed.ActiveTool,
							Color:       ed.ActiveColor,
							StrokeWidth: ed.StrokeWidth,
							Points:      []markup.Point{pt, pt},
						}
						return true
					}
				case n.InputPointerMove:
					if ed.Drawing == nil {
						return false
					}
					pt, ok := normalizeMarkupPoint(ed.CanvasRect, ev.X, ev.Y)
					if !ok {
						return true
					}
					if ed.Drawing.Tool == markup.ToolBrush {
						ed.Drawing.Points = append(ed.Drawing.Points, pt)
					} else if len(ed.Drawing.Points) >= 2 {
						ed.Drawing.Points[1] = pt
					}
					return true
				case n.InputPointerUp:
					if ed.Drawing == nil {
						return false
					}
					if pt, ok := normalizeMarkupPoint(ed.CanvasRect, ev.X, ev.Y); ok {
						if ed.Drawing.Tool == markup.ToolBrush {
							ed.Drawing.Points = append(ed.Drawing.Points, pt)
						} else if len(ed.Drawing.Points) >= 2 {
							ed.Drawing.Points[1] = pt
						}
					}
					ed.Doc.Annotations = append(ed.Doc.Annotations, *ed.Drawing)
					ed.Drawing = nil
					return true
				}
				return false
			})

			// Footer actions.
			n.Row(c).FillWidth().Height(30).Shrink(0).AlignItems(n.Center).Gap(8).Children(func() {
				n.Text(c, fmt.Sprintf("无损标注 · 共 %d 处（可随时重新编辑）", len(ed.Doc.Annotations))).FontSize(11).TextColor(t.TextMuted).Grow(1)
				if ghost(c.Key("markup-cancel"), "取消").Height(28).FontSize(12).Clicked() {
					v.imageMarkupModal = nil
				}
				applyLabel := "完成标注"
				if ed.Loading {
					applyLabel = "正在载入…"
				} else if ed.Saving {
					applyLabel = "正在生成…"
				}
				if control(c.Key("markup-apply"), 6).Height(28).PaddingX(14).Background(t.SurfacePressed).Disabled(ed.Loading || ed.Saving).Label("完成标注").Children(func() {
					n.Text(c, applyLabel).FontSize(12).FontWeight(500).TextColor(t.Text)
				}).Clicked() {
					v.commitImageMarkup(ed)
				}
			})
		})
		if dismissed {
			v.imageMarkupModal = nil
		}
	})
}

func fitImageRect(container n.Rect, imgW, imgH int) n.Rect {
	if container.W <= 0 || container.H <= 0 || imgW <= 0 || imgH <= 0 {
		return container
	}
	scale := min(container.W/float32(imgW), container.H/float32(imgH))
	w := float32(imgW) * scale
	h := float32(imgH) * scale
	return n.Rect{
		X: container.X + (container.W-w)/2,
		Y: container.Y + (container.H-h)/2,
		W: w,
		H: h,
	}
}

func normalizeMarkupPoint(rect n.Rect, x, y float32) (markup.Point, bool) {
	if rect.W <= 0 || rect.H <= 0 {
		return markup.Point{}, false
	}
	nx := float64(x-rect.X) / float64(rect.W)
	ny := float64(y-rect.Y) / float64(rect.H)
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

func parseUIColor(hex string) n.Color {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return n.RGB(229, 72, 77)
	}
	val, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return n.RGB(229, 72, 77)
	}
	return n.RGB(uint8(val>>16), uint8(val>>8), uint8(val))
}

func paintMarkupAnnotation(p *n.Painter, r n.Rect, ann markup.Annotation) {
	col := parseUIColor(ann.Color)
	minDim := min(r.W, r.H)
	stroke := max(float32(2), float32(ann.StrokeWidth)*minDim)
	toScreen := func(pt markup.Point) (float32, float32) {
		return r.X + float32(pt.X)*r.W, r.Y + float32(pt.Y)*r.H
	}
	switch ann.Tool {
	case markup.ToolBrush:
		if len(ann.Points) >= 2 {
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
			p.Stroke(n.Rect{X: rx, Y: ry, W: rw, H: rh}, col, 3, stroke)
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
			rad := max(float32(11), minDim*0.025)
			p.Fill(n.Rect{X: cx - rad - 1.5, Y: cy - rad - 1.5, W: (rad + 1.5) * 2, H: (rad + 1.5) * 2}, n.RGB(255, 255, 255), rad+1.5)
			p.Fill(n.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, col, rad)
			p.Text(cx-4, cy-6, strconv.Itoa(ann.StepNumber), 12, n.RGB(255, 255, 255))
		}
	case markup.ToolText:
		if len(ann.Points) >= 1 && ann.Text != "" {
			px, py := toScreen(ann.Points[0])
			tw, th := p.MeasureText(240, n.Span{Text: ann.Text, Size: 12})
			box := n.Rect{X: px, Y: py, W: tw + 12, H: th + 8}
			p.Fill(box, n.RGBA(20, 20, 24, .88), 5)
			p.Stroke(box, col, 5, 1.5)
			p.Text(px+6, py+4, ann.Text, 12, n.RGB(255, 255, 255))
		}
	}
}
