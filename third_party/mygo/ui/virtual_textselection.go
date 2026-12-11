package ui

import (
	"strings"

	"github.com/egoist/mygo/transfer"
)

// VirtualTextSelection lets a virtual list retain a message's native selection
// while its rows are unmounted. source resolves stable SelectionItem keys to
// current source text; removal or replacement invalidates the selection. Only
// the selected paragraphs and offsets are retained, never the offscreen UI.
func (el Element) VirtualTextSelection(source func(key string) (string, bool)) Element {
	if id := el.node(); id != 0 {
		e := el.c.e
		e.x(id).virtualTextSource = source
		if e.virtualText == nil {
			e.virtualText = &virtualTextSupport{e: e}
		}
		e.takeCommands()
	}
	return el
}

// SelectionItem identifies selectable content by its model identity rather
// than its current position in a virtual list.
func (el Element) SelectionItem(key string) Element {
	if id := el.node(); id != 0 {
		el.c.e.x(id).logicalTextKey = key
	}
	return el
}

type virtualTextSupport struct {
	e        *engine
	retained retainedTextSelection
}

type retainedTextPart struct {
	textIdx int
	text    string
	start   int
	end     int
}

type retainedTextSelection struct {
	owner     nodeID
	ownerGen  uint32
	scope     nodeID
	scopeGen  uint32
	key       string
	source    string
	anchorIdx int
	anchorAt  int
	caretIdx  int
	caretAt   int
	parts     []retainedTextPart
	plainText string
	data      transfer.Data
	hasData   bool
}

func (s *virtualTextSupport) clear() {
	s.retained = retainedTextSelection{}
}

func (s *virtualTextSupport) scopeAlive() bool {
	r := &s.retained
	return r.scope != 0 && s.e.alive(r.scope, r.scopeGen)
}

func (s *virtualTextSupport) valid() bool {
	e := s.e
	r := &s.retained
	if r.owner == 0 || !e.alive(r.owner, r.ownerGen) {
		return false
	}
	x := e.ext[r.owner]
	if x == nil || x.virtualTextSource == nil {
		return false
	}
	source, ok := x.virtualTextSource(r.key)
	if !ok || !strings.HasPrefix(source, r.source) {
		return false
	}
	return true
}

func (s *virtualTextSupport) remember(sc *selScope) {
	e := s.e
	if sc == nil || len(sc.shown) == 0 {
		if sc != nil && s.retained.scope == sc.id && s.retained.scopeGen == e.n(sc.id).gen {
			s.clear()
		}
		return
	}
	key := ""
	var owner nodeID
	for id := sc.id; id != 0; id = e.n(id).parent {
		if x := e.ext[id]; x != nil {
			if key == "" && x.logicalTextKey != "" {
				key = x.logicalTextKey
			}
			if x.virtualTextSource != nil {
				owner = id
				break
			}
		}
	}
	if key == "" || owner == 0 {
		if s.retained.scope == sc.id {
			s.clear()
		}
		return
	}
	source, ok := e.ext[owner].virtualTextSource(key)
	if !ok {
		s.clear()
		return
	}
	anchorIdx := sc.index(sc.anchor.id)
	caretIdx := sc.index(sc.caret.id)
	if anchorIdx < 0 || caretIdx < 0 {
		s.clear()
		return
	}
	parts := make([]retainedTextPart, 0, len(sc.shown))
	for _, p := range sc.shown {
		idx := sc.index(p.Element.id)
		if idx < 0 {
			s.clear()
			return
		}
		parts = append(parts, retainedTextPart{
			textIdx: idx,
			text:    p.Text,
			start:   p.Start,
			end:     p.End,
		})
	}
	var data transfer.Data
	hasData := false
	var plain strings.Builder
	if sc.copyData != nil {
		data = sc.copyData(sc.shown)
		hasData = true
	} else {
		for i, p := range sc.shown {
			if i > 0 {
				plain.WriteByte('\n')
			}
			if e.inline != nil && e.n(p.Element.id).first != 0 {
				plain.WriteString(e.inline.plain(p.Element.id, p.Start, p.End))
				continue
			}
			runes := []rune(p.Text)
			plain.WriteString(string(runes[min(p.Start, len(runes)):min(p.End, len(runes))]))
		}
	}
	s.retained = retainedTextSelection{
		owner:     owner,
		ownerGen:  e.n(owner).gen,
		scope:     sc.id,
		scopeGen:  e.n(sc.id).gen,
		key:       key,
		source:    source,
		anchorIdx: anchorIdx,
		anchorAt:  sc.anchor.at,
		caretIdx:  caretIdx,
		caretAt:   sc.caret.at,
		parts:     parts,
		plainText: plain.String(),
		data:      data,
		hasData:   hasData,
	}
}

func (s *virtualTextSupport) releaseFocusRow(listID, rowNode nodeID) bool {
	e := s.e
	r := &s.retained
	if r.owner != listID || r.ownerGen != e.n(listID).gen || len(r.parts) == 0 {
		return false
	}
	// Never unmount a row while the pointer is pressing inside it.
	if e.pressed != 0 && e.within(e.pressed, rowNode) {
		return false
	}
	// Only release if focus is exclusively on the retained selection scope (or
	// one of its selectable texts), NOT on another focused editor/control.
	if !s.scopeAlive() || !e.within(r.scope, rowNode) {
		return false
	}
	sc := e.ext[r.scope].scoped()
	if sc == nil || !sc.inScope(e.focused) {
		return false
	}
	if !s.valid() {
		s.clear()
		return false
	}
	// Move focus to the virtual list owner so keyboard Copy and Edit->Copy stay
	// attached while the row unmounts, without keeping offscreen row nodes alive.
	sc.dragging = false
	e.focused = listID
	e.scopeFocus = 0
	return true
}

func (s *virtualTextSupport) restore(listID nodeID) {
	e := s.e
	r := &s.retained
	if r.owner != listID || r.ownerGen != e.n(listID).gen || len(r.parts) == 0 {
		return
	}
	if s.scopeAlive() {
		// Scope is still mounted; check that source hasn't been invalidated.
		if !s.valid() {
			sc := e.ext[r.scope].scoped()
			s.clear()
			if sc != nil {
				sc.anchor, sc.caret, sc.dragging = textPoint{}, textPoint{}, false
				sc.listed = -1
				sc.sync()
			}
		}
		return
	}
	if !s.valid() {
		s.clear()
		return
	}
	// Look for a remounted SelectionItem matching r.key inside listID.
	itemNode := s.findKeyNode(listID, r.key)
	if itemNode == 0 {
		return
	}
	sc := s.findScope(itemNode)
	if sc == nil {
		return
	}
	sc.listed = -1
	texts := sc.list()
	if r.anchorIdx >= len(texts) || r.caretIdx >= len(texts) {
		s.clear()
		return
	}
	for _, part := range r.parts {
		if part.textIdx >= len(texts) || !strings.HasPrefix(e.texts[texts[part.textIdx]], part.text) {
			s.clear()
			return
		}
	}
	r.scope, r.scopeGen = sc.id, e.n(sc.id).gen
	sc.anchor = textPoint{id: texts[r.anchorIdx], at: r.anchorAt}
	sc.caret = textPoint{id: texts[r.caretIdx], at: r.caretAt}
	sc.sync()
	if e.focused == r.owner {
		e.focused = sc.caret.id
		e.scopeFocus, e.scopeFocusGen = sc.id, e.n(sc.id).gen
		sc.focus(true)
	}
}

func (s *virtualTextSupport) findKeyNode(root nodeID, key string) nodeID {
	e := s.e
	for c := e.n(root).first; c != 0; c = e.n(c).next {
		if e.n(c).flags&(flagRemoved|flagExiting) != 0 {
			continue
		}
		if x := e.ext[c]; x != nil && x.logicalTextKey == key {
			return c
		}
		if found := s.findKeyNode(c, key); found != 0 {
			return found
		}
	}
	return 0
}

func (s *virtualTextSupport) findScope(id nodeID) *selScope {
	e := s.e
	if x := e.ext[id]; x != nil {
		if sc := x.scoped(); sc != nil && sc.made && !sc.off {
			return sc
		}
	}
	for c := e.n(id).first; c != 0; c = e.n(c).next {
		if e.n(c).flags&(flagRemoved|flagExiting) != 0 {
			continue
		}
		if sc := s.findScope(c); sc != nil {
			return sc
		}
	}
	return nil
}

func (s *virtualTextSupport) copyAllowed() bool {
	e := s.e
	r := &s.retained
	if e.unfocused || e.topModal() >= 0 || r.owner == 0 || e.focused != r.owner {
		return false
	}
	if !s.valid() {
		s.clear()
		return false
	}
	return len(r.parts) > 0
}

func (s *virtualTextSupport) copy() bool {
	if !s.copyAllowed() {
		return false
	}
	r := &s.retained
	if r.hasData {
		if cb, ok := s.e.host.clipboard().(dataClipboard); ok {
			cb.WriteData(r.data, false, nil)
			return true
		}
	}
	if cb := s.e.host.clipboard(); cb != nil {
		cb.WriteText(r.plainText)
	}
	return true
}
