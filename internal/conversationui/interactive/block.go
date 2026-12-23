// Package interactive mounts native controls inside trusted assistant Markdown.
// No action, model, storage or data hooks are registered on global Markdown.
package interactive

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	lang "shioji/internal/intelligentui"
)

// Host is scoped to one mounted assistant item. Source is the unmodified
// Markdown segment, including fences, rather than the syntax highlighter's text.
type Host struct {
	Memory                 *Memory
	Report                 func(segment string, offset int, issue domain.PresentationIssue)
	OnHistoryLayout        func()
	reply                  *conversationui.ContentHeight
	Key, Directory, Target string
	Offset                 int
	Mobile                 bool
	Source                 func() (string, bool)
	Allowed                func(source string, write bool) bool
	Append                 func(string) (undo func() bool, err error)
	Ask                    func(string) error
	Load                   func(alias string) (lang.Table, bool)
}

func Bind(opts *markdown.Options, h Host) {
	if h.Key == "" || h.Source == nil {
		return
	}
	// Markdown may mount the fenced block long after the reply builder exits.
	h.reply = conversationui.CurrentContentHeight()
	opts.Code = maps.Clone(opts.Code)
	if opts.Code == nil {
		opts.Code = map[string]func(*markdown.CodeBlockView){}
	}
	// The reveal cursor can stop at any character of the opening fence.
	// Do not mount a full-height code box for a transient language like
	// "sh" when the source is (or may still become) an interactive block.
	fallback := opts.CodeBlock
	opts.CodeBlock = func(b *markdown.CodeBlockView) {
		show := func() {
			if fallback != nil {
				fallback(b)
			} else {
				markdown.DefaultCodeBlock(b)
			}
		}
		if !strings.HasPrefix("shioji-ui", b.Language) {
			show()
			return
		}
		line := b.SourceLine()
		n.Show(func() bool {
			raw, final := h.Source()
			for i := 1; i < line; i++ {
				_, raw, _ = strings.Cut(raw, "\n")
			}
			head, _, complete := strings.Cut(raw, "\n")
			head = strings.TrimSuffix(head, "\r")
			if complete {
				return head != opening
			}
			return final || !strings.HasPrefix(opening, head)
		}, show)
	}
	opts.Code["shioji-ui"] = func(b *markdown.CodeBlockView) {
		// MyGo keys a code row by language. The row may be created after
		// "shioji-ui" but before the version is visible, so b.Info can be
		// a permanent partial snapshot. Trust the original complete line.
		line := b.SourceLine()
		n.DynamicOn(func() int {
			raw, final := h.Source()
			if off, ok := fenceStart(raw, line); ok {
				return off
			}
			if !final && strings.Count(raw, "\n") < line {
				return -2
			}
			return -1
		}, func(start int) {
			if start == -2 {
				return
			}
			if start < 0 {
				markdown.DefaultCodeBlock(b)
				return
			}
			binding := h
			binding.Key += fmt.Sprintf(":%d:v1", start+h.Offset)
			mount(b, binding, start)
		})
	}
}

const fence = "\x60\x60\x60"
const opening = fence + "shioji-ui v1"

func fenceStart(raw string, line int) (int, bool) {
	offset, count := 0, 0
	for i := 1; i <= line; i++ {
		prefix, rest, ok := strings.Cut(raw, "\n")
		if !ok {
			return 0, false
		}
		if strings.TrimSuffix(prefix, "\r") == opening {
			count++
		} else if i == line {
			return 0, false
		}
		if i == line {
			return offset, count <= 2
		}
		offset += len(raw) - len(rest)
		raw = rest
	}
	return 0, false
}
func body(raw string, start int, final bool) (string, bool, bool) {
	if start > len(raw) {
		return "", false, false
	}
	head, src, ok := strings.Cut(raw[start:], "\n")
	if !ok || strings.TrimSuffix(head, "\r") != opening {
		return "", false, false
	}
	for i := 0; i <= len(src) && i <= lang.MaxBytes; {
		line, _, lf := strings.Cut(src[i:], "\n")
		if (lf || final) && strings.TrimSuffix(line, "\r") == fence {
			return src[:i], true, true
		}
		if !lf {
			break
		}
		i += len(line) + 1
	}
	return src, false, !final && len(src) <= lang.MaxBytes
}

type update struct {
	raw, code            string
	closed, final, valid bool
	state                lang.State
	generation           int
	edited               bool
}
type view struct {
	host             Host
	live, interacted bool
	frame            *n.Signal[*lang.Frame]
	problem, notice  *n.Signal[string]
	pending          *n.Signal[bool]
	confirm          *n.Signal[string]
	key, reset       *n.Signal[int]
	invalid          map[string]bool
	raw              string
	state            lang.State
	send             func()
	undo             func() bool
}

func mount(b *markdown.CodeBlockView, h Host, start int) {
	c := n.Current()
	v := &view{host: h, frame: n.NewSignal((*lang.Frame)(nil)), problem: n.NewSignal(""), notice: n.NewSignal(""), pending: n.NewSignal(false), confirm: n.NewSignal(""), key: n.NewSignal(0), reset: n.NewSignal(0), invalid: map[string]bool{}}
	ch := make(chan update, 1)
	done := make(chan struct{})
	var last, displayed string
	var first, displayedFinal, streamed bool
	var generation int
	var edited bool
	n.OnCleanup(func() { close(done) })
	enqueue := func(raw string, final, force bool) {
		code, closed, valid := body(raw, start, final)
		if valid && !closed {
			code = code[:strings.LastIndexByte(code, '\n')+1]
		}
		if !force && first && valid && !closed && !displayedFinal && code == last && v.problem.Peek() == "" {
			return
		}
		displayed, displayedFinal = raw, final
		first = true
		if !strings.HasPrefix(code, last) {
			v.state = lang.State{}
			v.invalid = map[string]bool{}
			edited = false
			v.key.Set(v.key.Peek() + 1)
			v.frame.Set(nil)
			v.notice.Set("")
			v.undo = nil
		}
		if !edited {
			v.state, edited = h.Memory.recall(h.Key, code)
		}
		last = code
		v.confirm.Set("")
		v.pending.Set(true)
		generation++
		u := update{raw, code, closed, final, valid, v.state.Clone(), generation, edited}
		select {
		case <-ch:
		default:
		}
		ch <- u
	}
	v.send = func() {
		edited = true
		code, closed, _ := body(displayed, start, displayedFinal)
		kept := v.state.Clone()
		if f := v.frame.Peek(); f != nil {
			for key, id := range f.Owners {
				if f.Nodes[id].Op == "TextInput" {
					delete(kept.Values, key)
				}
			}
		}
		h.Memory.store(h.Key, code, closed, kept)
		enqueue(displayed, displayedFinal, true)
	}
	go func() {
		var d lang.Decoder
		var prepared *lang.Prepared
		var priorClosed bool
		var prior string
		attempted := map[string]bool{}
		var loaded bool
		var saved lang.State
		sources := map[string]lang.Table{}
		for {
			var u update
			select {
			case <-done:
				return
			case u = <-ch:
			}
			var f *lang.Frame
			var parsed bool
			if !strings.HasPrefix(u.code, prior) {
				d = lang.Decoder{}
				sources = map[string]lang.Table{}
				attempted = map[string]bool{}
				loaded = false
			}
			if prior != u.code || priorClosed != u.closed || !u.valid || u.final && !loaded {
				prepared = nil
			}
			prior, priorClosed = u.code, u.closed
			if u.valid {
				if p, err := d.Feed(u.code, u.closed); err == nil {
					parsed = true
					if u.closed && u.final && !loaded {
						// A live delta may have reached the view before its worker snapshot.
						// Retry unavailable aliases once on finalization.
						for alias := range attempted {
							if _, ok := sources[alias]; !ok {
								delete(attempted, alias)
							}
						}
						saved = readState(h, u.code)
						loaded = true
					}
					state := u.state
					if !u.edited && loaded && saved.Values != nil {
						state = saved
					}
					if h.Load != nil {
						for _, id := range p.Order {
							node := p.Nodes[id]
							if node.Op != "Snapshot" || len(attempted) >= 2 {
								continue
							}
							alias := node.A[0].S
							if !attempted[alias] {
								attempted[alias] = true
								if t, found := h.Load(alias); found {
									sources[alias] = t
								}
							}
						}
					}
					if prepared == nil {
						prepared, _ = lang.Prepare(*p, sources)
					}
					if prepared != nil {
						f, _ = prepared.Run(state)
					}
				}
			}
			if f != nil {
				f.Ready = f.Ready && u.final
			}
			failed := f != nil && f.Ready && u.edited && writeState(h, u.code, f) != nil
			c.Post(func() {
				select {
				case <-done:
					return
				default:
				}
				if generation != u.generation {
					return
				}
				v.pending.Set(false)
				v.raw = u.raw
				v.live = !u.final
				// The first decoded frame replaces the historical placeholder,
				// including when decoding falls back to an error notice.
				if !streamed && v.frame.Peek() == nil && h.OnHistoryLayout != nil {
					h.OnHistoryLayout()
				}
				if streamed && u.final && !u.edited && h.Report != nil && (f == nil || !f.Ready) {
					h.Report(u.raw, h.Offset, renderIssue(f, parsed))
				}
				if f == nil {
					v.problem.Set("交互内容不完整")
					return
				}
				if failed {
					v.notice.Set("选择仅在本次会话有效")
				}
				v.problem.Set("")
				v.state = f.State.Clone()

				v.frame.Set(f)
			})
		}
	}()
	n.Effect(func() {
		raw, final := h.Source()
		streamed = streamed || !final
		// A signal can run ahead of the Markdown reveal. Never commit an
		// automatically padded last line as a real declaration.
		shown := b.Code()
		open := b.Open()
		code, _, _ := body(raw, start, final)
		// The Markdown cursor can lag the signal or momentarily retreat when
		// wrapping a burst. Never roll back already committed declarations.
		if open && len(shown) < len(code) && strings.HasPrefix(code, shown) {
			if len(shown) < len(last) && strings.HasPrefix(code, last) {
				return
			}
			raw = raw[:start+strings.IndexByte(raw[start:], '\n')+1+len(shown)]
			final = false
		}
		if raw == displayed && final == displayedFinal && first {
			return
		}
		enqueue(raw, final, false)
	})
	n.Column().Key("intelligent").Style(s.Width(s.Fill), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(14), s.Padding(14), s.Gap(8), s.Overflow(s.Clip)).Children(func() {
		n.DynamicOn(v.key.Get, func(int) {
			n.Show(func() bool { return v.problem.Get() == "" }, func() { v.node("root", false, 0) })
		})
		n.Show(func() bool { f := v.frame.Get(); return v.problem.Get() != "" || f != nil && len(f.Errors) > 0 }, func() {
			expanded := n.NewSignal(false)
			btn := button("交互内容不完整 · 查看原文", false, func() { expanded.Set(!expanded.Peek()) })
			if v.live {
				appear(btn, 0)
			}
			v.panel(expanded.Get, func() { markdown.DefaultCodeBlock(b) })
		})
		n.Show(func() bool { return v.notice.Get() != "" }, func() { muted(v.notice.Get) })
		var preview *conversationui.ContentHeight
		preview = v.panel(func() bool { return v.confirm.Get() != "" }, func() {
			n.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				muted(func() string { return "确认追问 · " + h.Target })
				n.Text(v.confirm.Get).Style(s.Width(s.Fill), s.FontSize(13))
				n.Row().Style(s.Gap(8)).Children(func() {
					button("取消", false, func() { v.confirm.Set("") })
					button("确认发送", true, func() {
						msg := v.confirm.Peek()
						if msg == "" || !v.allowed(true) || h.Ask == nil {
							v.notice.Set("会话已变化，请重新确认")
							v.confirm.Set("")
							return
						}
						if err := h.Ask(msg); err != nil {
							v.notice.Set(err.Error())
						} else {
							// The outgoing message replaces this preview. Let the send
							// animation own scrolling, without a competing collapse.
							shown, _, _, _ := preview.CollapseState()
							preview.Sync(0, 0)
							v.host.reply.AddChildDelta(-shown)
							v.notice.Set("")
						}
						v.confirm.Set("")
					})
				})
			})
		})
	})
}
func (v *view) allowed(write bool) bool {
	f := v.frame.Peek()
	if f == nil || !f.Ready || v.pending.Peek() || v.problem.Peek() != "" || len(v.invalid) > 0 {
		return false
	}
	raw, final := v.host.Source()
	return final && raw == v.raw && v.host.Allowed != nil && v.host.Allowed(raw, write)
}

var disk sync.Mutex

func statePath(h Host, code string) string {
	return filepath.Join(h.Directory, "interactive", fmt.Sprintf("%x.json", sha256.Sum256([]byte(h.Key+"\x00"+code))))
}
func readState(h Host, code string) lang.State {
	var s lang.State
	if h.Directory != "" {
		disk.Lock()
		defer disk.Unlock()
		if b, err := os.ReadFile(statePath(h, code)); err == nil && len(b) <= 16<<10 {
			if json.Unmarshal(b, &s) != nil {
				return lang.State{}
			}
		}
	}
	return s
}
func writeState(h Host, code string, f *lang.Frame) error {
	if h.Directory == "" {
		return nil
	}
	state := f.State.Clone()
	for k := range state.Values {
		if owner := f.Nodes[f.Owners[k]]; owner.Op == "" || owner.Op == "TextInput" {
			delete(state.Values, k)
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(data) > 16<<10 {
		return fmt.Errorf("交互状态过大")
	}
	disk.Lock()
	defer disk.Unlock()
	path := statePath(h, code)
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	files, _ := os.ReadDir(dir)
	if len(files) > 512 {
		files = slices.DeleteFunc(files, func(x os.DirEntry) bool { return !strings.HasSuffix(x.Name(), ".json") })
		slices.SortFunc(files, func(a, b os.DirEntry) int {
			x, ex := a.Info()
			y, ey := b.Info()
			if ex != nil || ey != nil {
				return 0
			}
			return x.ModTime().Compare(y.ModTime())
		})
		for len(files) > 512 {
			os.Remove(filepath.Join(dir, files[0].Name()))
			files = files[1:]
		}
	}
	return err
}

func renderIssue(f *lang.Frame, parsed bool) domain.PresentationIssue {
	switch {
	case !parsed || f != nil && len(f.Order) != len(f.Nodes):
		return domain.PresentationSyntax
	case f == nil:
		return domain.PresentationLayout
	case f.ReferenceError():
		return domain.PresentationReference
	default:
		return domain.PresentationData
	}
}
