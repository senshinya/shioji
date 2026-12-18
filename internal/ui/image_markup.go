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

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/markup"
)

var (
	markupAnnotateIcon = svg("M4 16l3.5-1 8-8-2.5-2.5-8 8L4 16Zm8-10.5 2.5 2.5")
	markupArrowIcon    = svg("M3.25 16.75L15.25 4.75M9.25 4.75H15.25v6")
	markupRectIcon     = svg("M4 5.5A1.5 1.5 0 0 1 5.5 4h9A1.5 1.5 0 0 1 16 5.5v9A1.5 1.5 0 0 1 14.5 16h-9A1.5 1.5 0 0 1 4 14.5v-9Z")
	markupBrushIcon    = svg("M4 10.5c2-6 4-6 6 0s4 4 6-3.5")
	markupTextIcon     = svg("M4 7V5h12v2M10 5v12M7.5 17h5")
	markupStepIcon     = svg("M10 3.5a6.5 6.5 0 1 1 0 13 6.5 6.5 0 0 1 0-13ZM10 7v6")
	markupUndoIcon     = svg("M5.5 7.75H12a3.5 3.5 0 1 1 0 7H8M7.5 5.25L4.5 7.75 7.5 10.25")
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
		v.bump(v.signals().overlayRev)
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
	v.bump(v.signals().overlayRev)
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
		v.bump(v.signals().overlayRev, v.signals().composerRev)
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

func (v *View) imageMarkupDialog(t *n.Theme) {
	c := n.Current()
	sig := v.signals()

	n.DynamicOn(func() *imageMarkupEditorState {
		_ = sig.overlayRev.Get()
		return v.imageMarkupModal
	}, func(ed *imageMarkupEditorState) {
		if ed == nil {
			return
		}
		n.Overlay(func() {
			edRev := n.NewSignal(uint64(0))
			bumpEd := func() { edRev.Set(edRev.Peek() + 1) }
			dismiss := func() {
				v.imageMarkupModal = nil
				v.bump(sig.overlayRev)
			}

			panelWOf := func() float32 { return min(float32(900), c.Size().Get().Width-48) }
			panelHOf := func() float32 { return min(float32(680), c.Size().Get().Height-64) }

			n.ButtonBase().Key("image-markup-backdrop:"+ed.AttachmentID).
				Style(
					style.Position(style.Absolute),
					style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
					style.Background(style.RGBA(0, 0, 0, dialogBackdropOpacity)),
					fadeStyle(180*time.Millisecond),
				).Modal().
				OverlayShortcut(0, n.KeyEscape, dismiss).
				OnClick(dismiss)

			panel := n.Column().Key("image-markup-panel:"+ed.AttachmentID).
				Style(
					style.Position(style.Absolute),
					style.Left(func() style.Length { return style.Px((c.Size().Get().Width - panelWOf()) / 2) }),
					style.Top(func() style.Length { return style.Px((c.Size().Get().Height - panelHOf()) / 2) }),
				).Role(n.RoleDialog)

			dialogSurface(panel, t).Style(
				style.Width(func() style.Length { return style.Px(panelWOf()) }),
				style.Height(func() style.Length { return style.Px(panelHOf()) }),
				style.Padding(14),
				style.Gap(10),
				style.Overflow(style.Clip),
				popupMotionStyle(),
			).Label("图片标注").Children(func() {
				var canvas n.Element
				// Top toolbar: 5 tools + colors + Undo + Clear + Cancel/Apply.
				n.Row().Style(style.Width(style.Fill), style.Height(32), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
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
						item := item
						btn := control(6).Style(
							style.Height(28),
							style.Padding(0, 8),
							style.Gap(4),
							style.Align(style.Center),
							style.Background(func() style.Color {
								_ = edRev.Get()
								if ed.ActiveTool == item.tool {
									return style.Palette.SurfacePressed
								}
								return style.Transparent
							}),
						).Label(item.label).Tooltip(item.label)
						btn.Children(func() {
							n.Icon(item.icon).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Text))
							n.Text(item.label).Style(style.FontSize(12), style.TextColor(style.Palette.Text), style.SingleLine(true))
						})
						btn.OnClick(func() {
							ed.ActiveTool = item.tool
							ed.PendingTextPos = nil
							bumpEd()
						})
					}

					n.Box().Style(style.Width(1), style.Height(18), style.Background(style.Palette.Border))

					for _, hex := range markup.Palette {
						hex := hex
						col := parseUIColor(hex)
						sw := n.ButtonBase().Key("markup-color:"+hex).Style(
							style.Width(20),
							style.Height(20),
							style.Radius(10),
							style.Background(col),
							style.BorderWidth(func() float32 {
								_ = edRev.Get()
								if ed.ActiveColor == hex {
									return 2
								}
								return 1
							}),
							style.BorderColor(func() style.Color {
								_ = edRev.Get()
								if ed.ActiveColor == hex {
									return style.Palette.Text
								}
								return style.Palette.Border
							}),
						).Label("标注颜色 " + hex)
						sw.OnClick(func() {
							ed.ActiveColor = hex
							bumpEd()
						})
					}

					n.Spacer().Style(style.Grow(1))

					iconButton(markupUndoIcon, "撤销上一步").
						Disabled(func() bool {
							_ = edRev.Get()
							_ = sig.overlayRev.Get()
							return ed.Loading || ed.Saving || len(ed.Doc.Annotations) == 0
						}).
						OnClick(func() {
							if len(ed.Doc.Annotations) > 0 {
								ed.Doc.Annotations = ed.Doc.Annotations[:len(ed.Doc.Annotations)-1]
								bumpEd()
								if canvas.Valid() {
									canvas.Repaint()
								}
							}
						})
					ghost("清空").Style(style.Height(26), style.FontSize(12)).
						Disabled(func() bool {
							_ = edRev.Get()
							_ = sig.overlayRev.Get()
							return ed.Loading || ed.Saving || len(ed.Doc.Annotations) == 0
						}).
						OnClick(func() {
							ed.Doc.Annotations = nil
							bumpEd()
							if canvas.Valid() {
								canvas.Repaint()
							}
						})
				})

				n.Show(func() bool {
					_ = edRev.Get()
					return ed.PendingTextPos != nil
				}, func() {
					n.Row().Key("markup-text-bar").Style(
						style.Width(style.Fill),
						style.Height(30),
						style.NoShrink(true),
						style.Gap(6),
						style.Align(style.Center),
						style.Overflow(style.Clip),
						disclosureStyle(160*time.Millisecond),
					).Children(func() {
						textSig := v.stringSignal("image-markup-text:"+ed.AttachmentID, &ed.PendingText)
						inp := n.TextInput(textSig).Placeholder("输入标注文字…").Key("markup-text-input").
							Style(style.Grow(1), style.MinWidth(0), style.Height(28), style.Padding(0, 8), style.FontSize(12), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).
							Label("标注文字")
						fieldFeedback(inp)
						control(5).Style(style.Height(28), style.Padding(0, 10, 0, 10), style.Background(style.Palette.SurfacePressed)).Label("添加文字标注").Children(func() {
							n.Text("添加").Style(style.FontSize(12), style.TextColor(style.Palette.Text))
						}).OnClick(func() {
							if trimmed := strings.TrimSpace(ed.PendingText); trimmed != "" && ed.PendingTextPos != nil {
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
							textSig.Set("")
							bumpEd()
						})
					})
				})

				n.Show(func() bool {
					_ = edRev.Get()
					_ = sig.overlayRev.Get()
					return ed.Error != ""
				}, func() {
					n.Text(func() string {
						_ = edRev.Get()
						_ = sig.overlayRev.Get()
						return ed.Error
					}).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
				})

				// Interactive canvas with live vector preview over original base image.
				canvas = n.Column().Ref(&canvas).Key("markup-canvas").Style(
					style.Width(style.Fill),
					style.Grow(1),
					style.MinHeight(240),
					style.Radius(8),
					style.Overflow(style.Clip),
					style.Background(style.Palette.Surface),
					style.BorderWidth(1),
					style.BorderColor(style.Palette.Border),
					style.Cursor(style.CursorCrosshair),
				).Label("图片标注画布")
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
				n.Watch(func() uint64 { return edRev.Get() + sig.overlayRev.Get() }, func(_, _ uint64) {
					if canvas.Valid() {
						canvas.Repaint()
					}
				})
				canvas.OnPointer(func(ev n.PointerEvent) {
					if ed.Loading || ed.Saving || ed.BaseImage == nil {
						return
					}
					switch ev.Kind {
					case n.PointerPress:
						pt, ok := normalizeMarkupPoint(ed.CanvasRect, ev.Window.X, ev.Window.Y)
						if !ok {
							return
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
							bumpEd()
						case markup.ToolText:
							p := pt
							ed.PendingTextPos = &p
							ed.PendingText = ""
							bumpEd()
						case markup.ToolBrush:
							ed.Drawing = &markup.Annotation{
								ID:          domain.NewID(),
								Tool:        markup.ToolBrush,
								Color:       ed.ActiveColor,
								StrokeWidth: ed.StrokeWidth,
								Points:      []markup.Point{pt},
							}
							canvas.Repaint()
						default:
							ed.Drawing = &markup.Annotation{
								ID:          domain.NewID(),
								Tool:        ed.ActiveTool,
								Color:       ed.ActiveColor,
								StrokeWidth: ed.StrokeWidth,
								Points:      []markup.Point{pt, pt},
							}
							canvas.Repaint()
						}
					case n.PointerMove:
						if ed.Drawing == nil {
							return
						}
						pt, ok := normalizeMarkupPoint(ed.CanvasRect, ev.Window.X, ev.Window.Y)
						if !ok {
							return
						}
						if ed.Drawing.Tool == markup.ToolBrush {
							ed.Drawing.Points = append(ed.Drawing.Points, pt)
						} else if len(ed.Drawing.Points) >= 2 {
							ed.Drawing.Points[1] = pt
						}
						canvas.Repaint()
					case n.PointerRelease:
						if ed.Drawing == nil {
							return
						}
						if pt, ok := normalizeMarkupPoint(ed.CanvasRect, ev.Window.X, ev.Window.Y); ok {
							if ed.Drawing.Tool == markup.ToolBrush {
								ed.Drawing.Points = append(ed.Drawing.Points, pt)
							} else if len(ed.Drawing.Points) >= 2 {
								ed.Drawing.Points[1] = pt
							}
						}
						ed.Doc.Annotations = append(ed.Doc.Annotations, *ed.Drawing)
						ed.Drawing = nil
						bumpEd()
					}
				})

				// Footer actions.
				n.Row().Style(style.Width(style.Fill), style.Height(30), style.NoShrink(true), style.Align(style.Center), style.Gap(8)).Children(func() {
					n.Text(func() string {
						_ = edRev.Get()
						return fmt.Sprintf("无损标注 · 共 %d 处（可随时重新编辑）", len(ed.Doc.Annotations))
					}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Grow(1))
					ghost("取消").Style(style.Height(28), style.FontSize(12)).OnClick(dismiss)
					control(6).Style(style.Height(28), style.Padding(0, 14, 0, 14), style.Background(style.Palette.SurfacePressed)).
						Disabled(func() bool {
							_ = sig.overlayRev.Get()
							_ = edRev.Get()
							return ed.Loading || ed.Saving
						}).
						Label("完成标注").
						Children(func() {
							n.Text(func() string {
								_ = sig.overlayRev.Get()
								_ = edRev.Get()
								if ed.Loading {
									return "正在载入…"
								}
								if ed.Saving {
									return "正在生成…"
								}
								return "完成标注"
							}).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(style.Palette.Text))
						}).OnClick(func() {
						v.commitImageMarkup(ed)
						bumpEd()
						v.bump(sig.overlayRev)
					})
				})
			})
		})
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

func parseUIColor(hex string) style.Color {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return style.RGB(229, 72, 77)
	}
	val, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return style.RGB(229, 72, 77)
	}
	return style.RGB(uint8(val>>16), uint8(val>>8), uint8(val))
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
			p.Border(n.Rect{X: rx, Y: ry, W: rw, H: rh}, col, stroke, 3)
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
			p.Fill(n.Rect{X: cx - rad - 1.5, Y: cy - rad - 1.5, W: (rad + 1.5) * 2, H: (rad + 1.5) * 2}, style.RGB(255, 255, 255), rad+1.5)
			p.Fill(n.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, col, rad)
			layout := p.ShapeText(strconv.Itoa(ann.StepNumber), style.FontSize(12), 0)
			p.Text(layout, cx-layout.Width/2, cy-layout.Height/2, style.RGB(255, 255, 255))
		}
	case markup.ToolText:
		if len(ann.Points) >= 1 && ann.Text != "" {
			px, py := toScreen(ann.Points[0])
			layout := p.ShapeText(ann.Text, style.FontSize(12), 240)
			box := n.Rect{X: px, Y: py, W: layout.Width + 12, H: layout.Height + 8}
			p.Fill(box, style.RGBA(20, 20, 24, .88), 5)
			p.Border(box, col, 1.5, 5)
			p.Text(layout, px+6, py+4, style.RGB(255, 255, 255))
		}
	}
}
