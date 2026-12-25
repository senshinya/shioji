//go:build ios || android

package main

import (
	"container/list"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
	rev   *ui.Signal[uint64]
}

// Close cancels pending diagram renders when its owner cleans up.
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
	_ = m.Close()
	m.scope = scope
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.entries = make(map[string]*mobileDiagramResult)
}

func (m *mobileDiagramCache) request(source string, rev *ui.Signal[uint64]) mobileDiagramResult {
	c := ui.Current()
	if entry := m.entries[source]; entry != nil {
		if entry.rev == nil {
			entry.rev = rev
		}
		return *entry
	}
	if len(source) > diagram.MaxSource || strings.TrimSpace(source) == "" {
		return mobileDiagramResult{err: "图表内容为空或超出渲染范围"}
	}
	if image, size, ok := lookupGlobalMobileDiagram(source, m.scope.dark); ok {
		if len(m.entries) < 32 && m.bytes+size <= 16<<20 {
			m.entries[source] = &mobileDiagramResult{image: image, rev: rev}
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
		if rev != nil {
			cancel := c.After(50*time.Millisecond, func() {
				rev.Update(func(v uint64) uint64 { return v + 1 })
			})
			ui.OnCleanup(cancel)
		}
		return mobileDiagramResult{rev: rev}
	}
	entry := &mobileDiagramResult{rev: rev}
	m.entries[source] = entry
	ctx, post := m.ctx, c.Post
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
		post(func() {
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
			if entry.rev != nil {
				entry.rev.Update(func(v uint64) uint64 { return v + 1 })
			}
		})
	}()
	return mobileDiagramResult{rev: rev}
}

func (a *mobileApp) bindMobileDiagrams(_ ui.Element, file string, options *markdown.Options, owners ...*float32) {
	c := ui.Current()
	cache := &mobileDiagramCache{}
	cache.reset(mobileDiagramScope{dark: ui.Untrack(c.Theme).Dark})
	ui.OnCleanup(func() { _ = cache.Close() })
	if options.Code == nil {
		options.Code = make(map[string]func(*markdown.CodeBlockView))
	}
	var deltaPtr *float32
	if len(owners) > 0 {
		deltaPtr = owners[0]
	}
	options.Code["mermaid"] = func(block *markdown.CodeBlockView) {
		a.mobileMermaidBlock(block, cache, file == "", deltaPtr)
	}
}

func (a *mobileApp) openMermaidFullscreen(parent *mygo.Window, image *ui.SVG) {
	if parent == nil || image == nil {
		return
	}
	scaleSig := ui.NewSignal(float32(1))
	w := a.page("Mermaid 图表", func() {
		width, height := image.Size()
		scaleAnim := ui.AnimateTo(scaleSig.Get, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
			ui.Row().Key("zoom-bar").Style(s.Width(s.Fill), s.Padding(6, pageInset), s.Gap(8), s.Align(s.Center)).Children(func() {
				oneLineDyn(func() string {
					return fmt.Sprintf("缩放 %.0f%%", scaleSig.Get()*100)
				}, captionTextSize, mobilePalette.secondary)
				ui.Spacer()
				action("缩小", func() {
					scaleSig.Set(max(float32(0.5), scaleSig.Peek()-0.25))
				}).Style(s.Padding(0, 6, 0, 6)).Disabled(func() bool { return scaleSig.Get() <= 0.5 })
				action("100%", func() {
					scaleSig.Set(1)
				}).Style(s.Padding(0, 6, 0, 6)).Disabled(func() bool { return scaleSig.Get() == 1 })
				action("放大", func() {
					scaleSig.Set(min(float32(3), scaleSig.Peek()+0.25))
				}).Style(s.Padding(0, 6, 0, 6)).Disabled(func() bool { return scaleSig.Get() >= 3 })
			})
			ui.ScrollView().Style(s.Overflow(s.ScrollBoth), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(12)).Key("zoom-scroll").Children(func() {
				ui.Image(image).Style(
					s.Width(func() s.Length { return s.Px(width * scaleAnim.Get()) }),
					s.Height(func() s.Length { return s.Px(height * scaleAnim.Get()) }),
				).Label("Mermaid 图表")
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) mobileMermaidBlock(block *markdown.CodeBlockView, cache *mobileDiagramCache, compact bool, deltaPtr *float32) {
	ui.DynamicOn(block.Open, func(open bool) {
		if open {
			markdown.DefaultCodeBlock(block)
			return
		}
		c := ui.Current()
		showSource := ui.NewSignal(false)
		localRev := ui.NewSignal(uint64(0))
		resMemo := ui.NewMemo(func() mobileDiagramResult {
			_ = localRev.Get()
			cache.reset(mobileDiagramScope{dark: c.Theme().Dark})
			res := cache.request(block.Code(), localRev)
			if res.rev != nil && res.rev != localRev {
				_ = res.rev.Get()
			}
			return res
		})
		card := ui.Column().Key("mermaid").Style(
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Radius(cardRadius),
			s.BorderWidth(1),
			s.BorderColor(mobilePalette.line),
			s.Background(mobilePalette.inset),
			s.Overflow(s.Clip),
		).Role(ui.RoleGroup).Label("Mermaid")
		if compact {
			card.Style(
				s.Width(func() s.Length {
					width := float32(224)
					if img := resMemo.Get().image; img != nil {
						naturalWidth, _ := img.Size()
						width = max(width, naturalWidth+26)
					}
					return s.Px(width)
				}),
				s.MaxWidth(s.Percent(100)),
				s.AlignSelf(s.Start),
			)
		}
		card.Children(func() {
			ui.Row().Key("controls").Style(s.Align(s.Center), s.Padding(0, 9, 0, 11), s.Gap(3)).Children(func() {
				oneLine("Mermaid", captionTextSize, mobilePalette.secondary)
				ui.Spacer()
				ui.Dynamic(func() {
					result := resMemo.Get()
					src := showSource.Get()
					if result.err != "" {
						mobileButton("重试渲染 Mermaid", func() {
							delete(cache.entries, block.Code())
							localRev.Update(func(v uint64) uint64 { return v + 1 })
						}).Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 7, 0, 7)).Children(func() {
							oneLine("重试", captionTextSize, mobilePalette.secondary)
						})
					} else {
						if result.image != nil && !src {
							img := result.image
							mobileButton("全屏查看 Mermaid", func() {
								parent := a.chat
								if parent == nil {
									parent = a.detail
								}
								a.openMermaidFullscreen(parent, img)
							}).Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 7, 0, 7)).Children(func() {
								oneLine("放大", captionTextSize, mobilePalette.secondary)
							})
						}
						title, accessible := "源码", "查看 Mermaid 源码"
						if src {
							title, accessible = "预览", "查看 Mermaid 图表"
						}
						mobileButton(accessible, func() { showSource.Set(!showSource.Peek()) }).Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 7, 0, 7)).Children(func() {
							oneLine(title, captionTextSize, mobilePalette.secondary)
						})
					}
				})
				block.CopyButton().Style(s.MinHeight(mobileTapSize()), s.MinWidth(mobileTapSize()), s.Align(s.Center))
			})
			frame := ui.Column().Key("body").Style(s.Width(s.Fill), s.Overflow(s.Clip))
			h := conversationui.AnimatedContentHeight(frame, func() bool { return true }, true, mobileReplyFade, func() {
				ui.Dynamic(func() {
					result := resMemo.Get()
					if result.err != "" {
						label("无法渲染图表，已显示源码", captionTextSize, mobilePalette.warning).Style(s.Padding(1, 11, 2, 11)).Value(result.err)
						label(result.err, captionTextSize, mobilePalette.secondary).Style(s.Padding(0, 11, 4, 11))
					}
					if showSource.Get() || result.err != "" {
						block.Body()
						return
					}
					if result.image == nil {
						ui.Box().Style(s.Width(s.Fill), s.Height(74), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							label("正在渲染…", captionTextSize, mobilePalette.secondary)
						})
						return
					}
					width, height := result.image.Size()
					showImage := func() {
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(4, 12, 12, 12)).Children(func() {
							ui.Image(result.image).Style(s.Width(width), s.MaxWidth(s.Percent(100)), s.AspectRatio(width/height)).Label("Mermaid 图表")
						})
					}
					if height+16 > 440 {
						ui.ScrollView().Key("diagram-scroll").Style(s.Width(s.Fill), s.Height(440)).Label("Mermaid 图表滚动区域").Children(showImage)
					} else {
						showImage()
					}
				})
			})
			if deltaPtr != nil {
				h.OnDelta(func(delta float32) { *deltaPtr += delta })
			}
		})
	})
}
