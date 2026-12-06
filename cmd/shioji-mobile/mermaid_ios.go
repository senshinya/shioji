package main

import (
	"container/list"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/conversationui"

	"shioji/internal/diagram"
)

var mobileDiagramSlots = make(chan struct{}, 2)

const (
	globalMobileDiagramMaxEntries = 48
	globalMobileDiagramMaxBytes   = 16 << 20
)

type globalMobileDiagramKey struct {
	source string
	dark   bool
}

type globalMobileDiagramItem struct {
	key   globalMobileDiagramKey
	image *ui.SVG
	bytes int
}

var globalMobileDiagramLRU struct {
	mu    sync.Mutex
	ll    *list.List
	items map[globalMobileDiagramKey]*list.Element
	bytes int
}

func lookupGlobalMobileDiagram(source string, dark bool) (*ui.SVG, int, bool) {
	globalMobileDiagramLRU.mu.Lock()
	defer globalMobileDiagramLRU.mu.Unlock()
	if globalMobileDiagramLRU.items == nil {
		return nil, 0, false
	}
	el, ok := globalMobileDiagramLRU.items[globalMobileDiagramKey{source: source, dark: dark}]
	if !ok {
		return nil, 0, false
	}
	globalMobileDiagramLRU.ll.MoveToFront(el)
	item := el.Value.(*globalMobileDiagramItem)
	return item.image, item.bytes, true
}

func storeGlobalMobileDiagram(source string, dark bool, image *ui.SVG, size int) {
	if image == nil || size <= 0 || size > globalMobileDiagramMaxBytes {
		return
	}
	globalMobileDiagramLRU.mu.Lock()
	defer globalMobileDiagramLRU.mu.Unlock()
	if globalMobileDiagramLRU.ll == nil {
		globalMobileDiagramLRU.ll = list.New()
		globalMobileDiagramLRU.items = make(map[globalMobileDiagramKey]*list.Element, globalMobileDiagramMaxEntries)
	}
	key := globalMobileDiagramKey{source: source, dark: dark}
	if el, ok := globalMobileDiagramLRU.items[key]; ok {
		item := el.Value.(*globalMobileDiagramItem)
		globalMobileDiagramLRU.bytes += size - item.bytes
		item.image, item.bytes = image, size
		globalMobileDiagramLRU.ll.MoveToFront(el)
	} else {
		item := &globalMobileDiagramItem{key: key, image: image, bytes: size}
		globalMobileDiagramLRU.items[key] = globalMobileDiagramLRU.ll.PushFront(item)
		globalMobileDiagramLRU.bytes += size
	}
	for globalMobileDiagramLRU.ll.Len() > globalMobileDiagramMaxEntries || globalMobileDiagramLRU.bytes > globalMobileDiagramMaxBytes {
		back := globalMobileDiagramLRU.ll.Back()
		if back == nil {
			break
		}
		ev := globalMobileDiagramLRU.ll.Remove(back).(*globalMobileDiagramItem)
		delete(globalMobileDiagramLRU.items, ev.key)
		globalMobileDiagramLRU.bytes -= ev.bytes
	}
}

type mobileDiagramScope struct {
	device                         uint64
	epoch, session, parallel, file string
	dark                           bool
}

type mobileDiagramCache struct {
	scope   mobileDiagramScope
	ctx     context.Context
	cancel  context.CancelFunc
	entries map[string]*mobileDiagramResult
	bytes   int
}

type mobileDiagramResult struct {
	image *ui.SVG
	err   string
}

// MyGo closes this local when its window or file inspector goes away.
func (m *mobileDiagramCache) Close() error {
	if m.cancel != nil {
		m.cancel()
		m.ctx, m.cancel = nil, nil
	}
	m.entries, m.bytes = nil, 0
	return nil
}

func (m *mobileDiagramCache) reset(scope mobileDiagramScope) {
	if m.ctx != nil && m.scope == scope {
		return
	}
	m.Close()
	m.scope = scope
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.entries = make(map[string]*mobileDiagramResult)
}

func (m *mobileDiagramCache) request(c *ui.Context, source string) mobileDiagramResult {
	if entry := m.entries[source]; entry != nil {
		return *entry
	}
	if len(source) > diagram.MaxSource || strings.TrimSpace(source) == "" {
		return mobileDiagramResult{err: "图表内容为空或超出渲染范围"}
	}
	if image, size, ok := lookupGlobalMobileDiagram(source, m.scope.dark); ok {
		if len(m.entries) < 32 && m.bytes+size <= 16<<20 {
			m.entries[source] = &mobileDiagramResult{image: image}
			m.bytes += size
		}
		return mobileDiagramResult{image: image}
	}
	if len(m.entries) >= 32 {
		return mobileDiagramResult{err: "图表数量超出本次预览范围"}
	}
	select {
	case mobileDiagramSlots <- struct{}{}:
	default:
		c.After(50 * time.Millisecond)
		return mobileDiagramResult{}
	}
	entry := &mobileDiagramResult{}
	m.entries[source] = entry
	ctx, services := m.ctx, c.Services()
	dark := m.scope.dark
	request := diagram.Request{Source: source, Dark: dark}
	go func() {
		defer func() { <-mobileDiagramSlots }()
		data, err := diagram.RenderEmbedded(ctx, request)
		var image *ui.SVG
		if err == nil {
			image, err = ui.ParseSVG(data)
			if err == nil && len(image.Unsupported()) != 0 {
				err = fmt.Errorf("当前图表包含不支持的 SVG 样式：%s", strings.Join(image.Unsupported(), "、"))
			}
		}
		if err == nil && image != nil {
			storeGlobalMobileDiagram(source, dark, image, len(data))
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			if err == nil && m.bytes+len(data) > 16<<20 {
				err = fmt.Errorf("图表缓存超出本次预览范围")
			}
			if err != nil {
				entry.err = err.Error()
			} else {
				entry.image = image
				m.bytes += len(data)
			}
			services.Invalidate()
		})
	}()
	return mobileDiagramResult{}
}

func (a *mobileApp) bindMobileDiagrams(c *ui.Context, owner ui.Element, file string, options *markdown.Options, owners ...*float32) {
	cache := ui.Local(owner, "mermaid-cache", func() mobileDiagramCache { return mobileDiagramCache{} })
	cache.reset(mobileDiagramScope{dark: c.Theme().Dark})
	if options.Code == nil {
		options.Code = make(map[string]func(*ui.Context, *markdown.CodeBlockView))
	}
	options.Code["mermaid"] = func(c *ui.Context, block *markdown.CodeBlockView) {
		delta := a.mobileMermaidBlock(c, block, cache, file == "")
		if len(owners) > 0 && owners[0] != nil {
			*owners[0] += delta
		}
	}
}

func (a *mobileApp) openMermaidFullscreen(parent *mygo.Window, image *ui.SVG) {
	if parent == nil || image == nil {
		return
	}
	scale := float32(1)
	w := a.page("Mermaid 图表", func(c *ui.Context) {
		p := palette(c)
		width, height := image.Size()
		ui.Column(c).Fill().Background(p.canvas).Children(func() {
			ui.Row(c.Key("zoom-bar")).FillWidth().Padding(6, pageInset).Gap(8).AlignItems(ui.Center).Children(func() {
				oneLine(c, fmt.Sprintf("缩放 %.0f%%", scale*100), captionTextSize, p.secondary)
				ui.Spacer(c)
				action(c.Key("zoom-out"), "缩小", func() {
					scale = max(float32(0.5), scale-0.25)
				}).PaddingX(6).Disabled(scale <= 0.5)
				action(c.Key("zoom-reset"), "100%", func() {
					scale = 1
				}).PaddingX(6).Disabled(scale == 1)
				action(c.Key("zoom-in"), "放大", func() {
					scale = min(float32(3), scale+0.25)
				}).PaddingX(6).Disabled(scale >= 3)
			})
			ui.ScrollBoth(c.Key("zoom-scroll")).Grow(1).Basis(0).MinHeight(0).Padding(12).Children(func() {
				ui.Image(c, image).Width(width * scale).Height(height * scale).Label("Mermaid 图表")
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) mobileMermaidBlock(c *ui.Context, block *markdown.CodeBlockView, cache *mobileDiagramCache, compact bool) float32 {
	if block.Open {
		markdown.DefaultCodeBlock(c, block)
		return 0
	}
	code := block.Code()
	result := cache.request(c, code)
	p := palette(c)
	card := ui.Column(c.Key("mermaid")).FillWidth().MinWidth(0).Radius(cardRadius).
		Border(1, p.line).Background(p.inset).Clip().Role(ui.RoleGroup).Label("Mermaid")
	if compact {
		width := float32(224)
		if result.image != nil {
			naturalWidth, _ := result.image.Size()
			width = max(width, naturalWidth+26)
		}
		card.Width(width).MaxWidthPercent(100).AlignSelf(ui.Start)
	}
	source := ui.Local(card, "source", func() bool { return false })
	delta := float32(0)
	card.Children(func() {
		ui.Row(c.Key("controls")).AlignItems(ui.Center).Padding(0, 9, 0, 11).Gap(3).Children(func() {
			oneLine(c, "Mermaid", captionTextSize, p.secondary)
			ui.Spacer(c)
			if result.err != "" {
				mobileButton(c.Key("retry"), "重试渲染 Mermaid", func() {
					delete(cache.entries, code)
					c.Services().Invalidate()
				}).AlignItems(ui.Center).Justify(ui.Center).PaddingX(7).Children(func() {
					oneLine(c, "重试", captionTextSize, p.secondary)
				})
			} else {
				if result.image != nil && !*source {
					mobileButton(c.Key("zoom"), "全屏查看 Mermaid", func() {
						parent := a.chat
						if parent == nil {
							parent = a.detail
						}
						a.openMermaidFullscreen(parent, result.image)
					}).AlignItems(ui.Center).Justify(ui.Center).PaddingX(7).Children(func() {
						oneLine(c, "放大", captionTextSize, p.secondary)
					})
				}
				title, accessible := "源码", "查看 Mermaid 源码"
				if *source {
					title, accessible = "预览", "查看 Mermaid 图表"
				}
				mobileButton(c, accessible, func() { *source = !*source }).AlignItems(ui.Center).Justify(ui.Center).
					PaddingX(7).Children(func() { oneLine(c, title, captionTextSize, p.secondary) })
			}
			block.CopyButton(c).MinHeight(mobileTapSize(c)).MinWidth(mobileTapSize(c)).AlignItems(ui.Center)
		})
		body := c.Key("body")
		frame := ui.Column(body).FillWidth().Clip()
		delta = conversationui.AnimatedContentHeight(body, frame, true, true, mobileReplyFade, func() float32 {
			if result.err != "" {
				label(c, "无法渲染图表，已显示源码", captionTextSize, p.warning).Padding(1, 11, 2).Value(result.err)
				label(c, result.err, captionTextSize, p.secondary).Padding(0, 11, 4)
			}
			if *source || result.err != "" {
				block.Body(c)
				return 0
			}
			if result.image == nil {
				ui.Box(c).FillWidth().Height(74).Center().Children(func() {
					label(c, "正在渲染…", captionTextSize, p.secondary)
				})
				return 0
			}
			width, height := result.image.Size()
			showImage := func() {
				ui.Column(c).FillWidth().Padding(4, 12, 12).AlignItems(ui.Center).Children(func() {
					ui.Image(c, result.image).Width(width).MaxWidthPercent(100).AspectRatio(width / height).Label("Mermaid 图表")
				})
			}
			if height+16 > 440 {
				ui.Scroll(c.Key("diagram-scroll")).FillWidth().Height(440).Label("Mermaid 图表滚动区域").Children(showImage)
			} else {
				showImage()
			}
			return 0
		})
	})
	return delta
}
