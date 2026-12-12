package ui

import (
	"container/list"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/conversationui"
	"shioji/internal/diagram"
)

// At most two isolated render jobs, including their converters, across panes.
var mermaidSlots = make(chan struct{}, 2)

const (
	globalMermaidMaxEntries = 48
	globalMermaidMaxBytes   = 16 << 20
)

type globalMermaidKey struct {
	source string
	dark   bool
}

type globalMermaidItem struct {
	key   globalMermaidKey
	image *n.SVG
	bytes int
}

var globalMermaidLRU struct {
	mu    sync.Mutex
	ll    *list.List
	items map[globalMermaidKey]*list.Element
	bytes int
}

func lookupGlobalMermaid(source string, dark bool) (*n.SVG, int, bool) {
	globalMermaidLRU.mu.Lock()
	defer globalMermaidLRU.mu.Unlock()
	if globalMermaidLRU.items == nil {
		return nil, 0, false
	}
	el, ok := globalMermaidLRU.items[globalMermaidKey{source: source, dark: dark}]
	if !ok {
		return nil, 0, false
	}
	globalMermaidLRU.ll.MoveToFront(el)
	item := el.Value.(*globalMermaidItem)
	return item.image, item.bytes, true
}

func storeGlobalMermaid(source string, dark bool, image *n.SVG, size int) {
	if image == nil || size <= 0 || size > globalMermaidMaxBytes {
		return
	}
	globalMermaidLRU.mu.Lock()
	defer globalMermaidLRU.mu.Unlock()
	if globalMermaidLRU.ll == nil {
		globalMermaidLRU.ll = list.New()
		globalMermaidLRU.items = make(map[globalMermaidKey]*list.Element, globalMermaidMaxEntries)
	}
	key := globalMermaidKey{source: source, dark: dark}
	if el, ok := globalMermaidLRU.items[key]; ok {
		item := el.Value.(*globalMermaidItem)
		globalMermaidLRU.bytes += size - item.bytes
		item.image, item.bytes = image, size
		globalMermaidLRU.ll.MoveToFront(el)
	} else {
		item := &globalMermaidItem{key: key, image: image, bytes: size}
		globalMermaidLRU.items[key] = globalMermaidLRU.ll.PushFront(item)
		globalMermaidLRU.bytes += size
	}
	for globalMermaidLRU.ll.Len() > globalMermaidMaxEntries || globalMermaidLRU.bytes > globalMermaidMaxBytes {
		back := globalMermaidLRU.ll.Back()
		if back == nil {
			break
		}
		ev := globalMermaidLRU.ll.Remove(back).(*globalMermaidItem)
		delete(globalMermaidLRU.items, ev.key)
		globalMermaidLRU.bytes -= ev.bytes
	}
}

type mermaidEntry struct {
	image         *n.SVG
	err           string
	running, done bool
	rev           *n.Signal[uint64]
}
type mermaidCache struct {
	mu          sync.Mutex
	client      diagram.Client
	ctx         context.Context
	cancel      context.CancelFunc
	scope       string
	entries     map[string]*mermaidEntry
	bytes         int
	closed        bool
	heightDelta   float32
	onHeightDelta func(float32)
}

func (m *mermaidCache) reset(scope string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetLocked(scope)
}
func (m *mermaidCache) resetLocked(scope string) {
	if m.scope == scope && m.ctx != nil && !m.closed {
		return
	}
	if m.cancel != nil {
		m.cancel()
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.scope, m.entries, m.bytes, m.closed = scope, map[string]*mermaidEntry{}, 0, false
	if m.client.Executable == "" {
		m.client = diagram.DefaultClient()
	}
}
func (m *mermaidCache) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
	m.entries = nil
	m.bytes = 0
	m.closed = true
}
func (m *mermaidCache) request(c *n.Context, source string, dark bool, rev *n.Signal[uint64]) (*n.SVG, string, bool, *n.Signal[uint64]) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, "", false, nil
	}
	if base, ok := strings.CutSuffix(m.scope, fmt.Sprintf("|%t", !dark)); ok {
		m.resetLocked(fmt.Sprintf("%s|%t", base, dark))
	}
	entry := m.entries[source]
	if entry == nil {
		if image, size, ok := lookupGlobalMermaid(source, dark); ok {
			if len(m.entries) < 32 && m.bytes+size <= 16<<20 {
				m.entries[source] = &mermaidEntry{image: image, done: true, rev: rev}
				m.bytes += size
			}
			return image, "", true, nil
		}
		if len(m.entries) >= 32 {
			return nil, "图表数量超出本次预览范围", true, nil
		}
		entry = &mermaidEntry{rev: rev}
		m.entries[source] = entry
	}
	if entry.rev == nil {
		entry.rev = rev
	}
	if entry.done {
		return entry.image, entry.err, true, entry.rev
	}
	if entry.running {
		return nil, "", false, entry.rev
	}
	select {
	case mermaidSlots <- struct{}{}:
	default:
		entryRev := entry.rev
		if entryRev != nil {
			cancel := c.After(50*time.Millisecond, func() {
				entryRev.Update(func(x uint64) uint64 { return x + 1 })
			})
			n.OnCleanup(cancel)
		}
		return nil, "", false, entry.rev
	}
	entry.running = true
	ctx, client, post := m.ctx, m.client, c.Post
	go func() {
		defer func() { <-mermaidSlots }()
		data, err := client.Render(ctx, diagram.Request{Source: source, Dark: dark})
		var image *n.SVG
		if err == nil {
			image, err = n.ParseSVG(data)
		}
		if err == nil && image != nil {
			storeGlobalMermaid(source, dark, image, len(data))
		}
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		if err == nil && m.bytes+len(data) > 16<<20 {
			err = fmt.Errorf("图表缓存超出本次预览范围")
			image = nil
		}
		if err == nil {
			m.bytes += len(data)
		}
		entry.image, entry.done, entry.running = image, true, false
		if err != nil {
			entry.err = err.Error()
		}
		entryRev := entry.rev
		m.mu.Unlock()
		if entryRev != nil {
			post(func() {
				entryRev.Update(func(x uint64) uint64 { return x + 1 })
			})
		}
	}()
	return nil, "", false, entry.rev
}

func bindMermaid(options *markdown.Options, cache **mermaidCache, scope string, compact bool) {
	c := n.Current()
	if *cache == nil {
		*cache = &mermaidCache{}
	}
	renderer := *cache
	renderer.reset(fmt.Sprintf("%s|%t", scope, c.Theme().Dark))
	if options.Code == nil {
		options.Code = map[string]func(*markdown.CodeBlockView){}
	}
	options.Code["mermaid"] = func(b *markdown.CodeBlockView) { mermaidCodeBlock(b, renderer, compact) }
}

func mermaidCodeBlock(b *markdown.CodeBlockView, cache *mermaidCache, compact bool) {
	// The streaming parser may synthesize a complete-looking suffix. Wait for
	// its real closing fence rather than rendering each incomplete delta.
	n.DynamicOn(b.Open, func(open bool) {
		if open {
			markdown.DefaultCodeBlock(b)
			return
		}
		c := n.Current()
		showSource := n.NewSignal(false)
		localRev := n.NewSignal(uint64(0))
		state := n.NewMemo(func() struct {
			image   *n.SVG
			message string
			done    bool
		} {
			source := b.Code()
			image, message, done, rev := cache.request(c, source, c.Theme().Dark, localRev)
			if rev != nil {
				_ = rev.Get()
			}
			return struct {
				image   *n.SVG
				message string
				done    bool
			}{image: image, message: message, done: done}
		})
		root := n.Column().Key("mermaid").Style(
			s.Width(s.Fill),
			s.Background(colorRaised),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Border),
			s.Radius(func() float32 { return c.Theme().Radius + 2 }),
			s.Overflow(s.Clip),
		).Role(n.RoleGroup).Label("Mermaid")
		if compact {
			// Conversation diagrams keep their natural width, with enough room for
			// the header controls, and never exceed the message's available width.
			root.Style(
				s.Width(func() s.Length {
					width := float32(224)
					if img := state.Get().image; img != nil {
						w, _ := img.Size()
						width = max(width, w+26) // Diagram padding and the card's border.
					}
					return s.Px(width)
				}),
				s.MaxWidth(s.Percent(100)),
				s.AlignSelf(s.Start),
			)
		}
		root.Children(func() {
			n.Row().Key("header").Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(3, 6, 3, 10), s.Gap(4)).Children(func() {
				n.Text("Mermaid").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted)).Unselectable()
				n.Spacer()
				toggle := n.ButtonBase().Style(
					s.Height(24),
					s.Padding(0, 7),
					s.Radius(5),
					s.Hover(s.Background(s.Palette.Text.Alpha(0.06))),
				).Label(func() string {
					if showSource.Get() {
						return "查看 Mermaid 图表"
					}
					return "查看 Mermaid 源码"
				}).OnClick(func() {
					showSource.Set(!showSource.Peek())
				})
				toggle.Children(func() {
					n.Text(func() string {
						if showSource.Get() {
							return "预览"
						}
						return "源码"
					}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				})
				b.CopyButton()
			})
			body := n.Column().Key("body").Style(s.Width(s.Fill), s.Overflow(s.Clip))
			conversationui.AnimatedContentHeight(body, func() bool { return true }, true, 180*time.Millisecond, func() {
				n.Dynamic(func() {
					st := state.Get()
					if showSource.Get() || st.message != "" {
						if st.message != "" {
							n.Text("无法渲染图表，已显示源码").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(4, 10)).Tooltip(st.message)
						}
						b.Body()
						return
					}
					if !st.done || st.image == nil {
						n.Row().Style(s.Width(s.Fill), s.Height(96), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							n.Text("正在渲染…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						})
						return
					}
					width, height := st.image.Size()
					// A large graph scrolls within its own bounded viewport; text remains
					// vector-sharp and the conversation's normal scrollport stays independent.
					n.ScrollView().Key("diagram-scroll").Style(s.Width(s.Fill), s.Height(min(height+24, 480))).Label("Mermaid 图表滚动区域").Children(func() {
						n.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(12)).Children(func() {
							n.Image(st.image).Style(s.MaxWidth(s.Percent(100)), s.AspectRatio(width/height)).Label("Mermaid 流程图")
						})
					})
				})
			}).OnDelta(func(delta float32) {
				cache.heightDelta += delta
				if delta != 0 && cache.onHeightDelta != nil {
					cache.onHeightDelta(delta)
				}
			})
		})
	})
}
