package markdown

import (
	"container/list"
	"sync"

	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	docCacheMaxEntries  = 128
	docCacheMaxBytes    = 2 << 20 // 2 MiB of source text
	codeCacheMaxEntries = 128
	codeCacheMaxBytes   = 2 << 20 // 2 MiB of code text
)

type docCacheKey struct {
	src string
	ext parser.Extensions
}

type docCacheEntry struct {
	key  docCacheKey
	doc  *parser.Document
	size int
}

var parsedDocCache = struct {
	mu    sync.Mutex
	ll    *list.List
	items map[docCacheKey]*list.Element
	bytes int
}{
	ll:    list.New(),
	items: map[docCacheKey]*list.Element{},
}

func cachedDocument(src string, ext parser.Extensions) *parser.Document {
	if len(src) == 0 || len(src) > docCacheMaxBytes/2 {
		doc := parser.New(ext)
		doc.SetStreaming(false)
		doc.Set(src)
		return doc
	}
	key := docCacheKey{src: src, ext: ext}
	parsedDocCache.mu.Lock()
	if el, ok := parsedDocCache.items[key]; ok {
		parsedDocCache.ll.MoveToFront(el)
		doc := el.Value.(*docCacheEntry).doc
		parsedDocCache.mu.Unlock()
		return doc
	}
	parsedDocCache.mu.Unlock()

	doc := parser.New(ext)
	doc.SetStreaming(false)
	doc.Set(src)
	// Warm inlines before publishing so reads on the cached Document are immutable.
	for i := 0; i < doc.Len(); i++ {
		_ = doc.Inlines(i)
	}

	parsedDocCache.mu.Lock()
	if el, ok := parsedDocCache.items[key]; ok {
		parsedDocCache.ll.MoveToFront(el)
		doc = el.Value.(*docCacheEntry).doc
		parsedDocCache.mu.Unlock()
		return doc
	}
	entry := &docCacheEntry{key: key, doc: doc, size: len(src)}
	el := parsedDocCache.ll.PushFront(entry)
	parsedDocCache.items[key] = el
	parsedDocCache.bytes += entry.size
	for parsedDocCache.ll.Len() > docCacheMaxEntries || parsedDocCache.bytes > docCacheMaxBytes {
		back := parsedDocCache.ll.Back()
		if back == nil {
			break
		}
		ev := parsedDocCache.ll.Remove(back).(*docCacheEntry)
		delete(parsedDocCache.items, ev.key)
		parsedDocCache.bytes -= ev.size
	}
	parsedDocCache.mu.Unlock()
	return doc
}

type codeCacheKey struct {
	lang string
	code string
}

type codeCacheValue struct {
	lines []string
	ends  []uint64
	toks  [][]editor.Token
}

type codeCacheEntry struct {
	key  codeCacheKey
	val  codeCacheValue
	size int
}

var highlightedCodeCache = struct {
	mu    sync.Mutex
	ll    *list.List
	items map[codeCacheKey]*list.Element
	bytes int
}{
	ll:    list.New(),
	items: map[codeCacheKey]*list.Element{},
}

func lookupCachedCode(lang, code string) (codeCacheValue, bool) {
	if lang == "" || len(code) == 0 || len(code) > codeCacheMaxBytes/2 {
		return codeCacheValue{}, false
	}
	key := codeCacheKey{lang: lang, code: code}
	highlightedCodeCache.mu.Lock()
	defer highlightedCodeCache.mu.Unlock()
	if el, ok := highlightedCodeCache.items[key]; ok {
		highlightedCodeCache.ll.MoveToFront(el)
		return el.Value.(*codeCacheEntry).val, true
	}
	return codeCacheValue{}, false
}

func storeCachedCode(lang, code string, val codeCacheValue) {
	if lang == "" || len(code) == 0 || len(code) > codeCacheMaxBytes/2 {
		return
	}
	key := codeCacheKey{lang: lang, code: code}
	highlightedCodeCache.mu.Lock()
	defer highlightedCodeCache.mu.Unlock()
	if el, ok := highlightedCodeCache.items[key]; ok {
		highlightedCodeCache.ll.MoveToFront(el)
		return
	}
	// Copy slices so future streaming mutations to a codeState never alias the cache.
	copied := codeCacheValue{
		lines: append([]string(nil), val.lines...),
		ends:  append([]uint64(nil), val.ends...),
		toks:  append([][]editor.Token(nil), val.toks...),
	}
	entry := &codeCacheEntry{key: key, val: copied, size: len(code)}
	el := highlightedCodeCache.ll.PushFront(entry)
	highlightedCodeCache.items[key] = el
	highlightedCodeCache.bytes += entry.size
	for highlightedCodeCache.ll.Len() > codeCacheMaxEntries || highlightedCodeCache.bytes > codeCacheMaxBytes {
		back := highlightedCodeCache.ll.Back()
		if back == nil {
			break
		}
		ev := highlightedCodeCache.ll.Remove(back).(*codeCacheEntry)
		delete(highlightedCodeCache.items, ev.key)
		highlightedCodeCache.bytes -= ev.size
	}
}
