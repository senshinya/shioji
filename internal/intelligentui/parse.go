// Package intelligentui interprets the bounded shioji-ui v1 language. It has
// no dependencies on the runtime, transport, filesystem or UI toolkit.
package intelligentui

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxBytes = 32 << 10
const MaxRows = 512

var invalid = errors.New("无效的交互内容")

// Values are immutable after publication. A reference is never coerced from text.
type Value struct {
	Kind byte
	S    string
	N    float64
	List []Value
}

func Text(s string) Value { return Value{Kind: 's', S: s} }
func Number(x float64) Value {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 9007199254740991 {
		return Value{}
	}
	return Value{Kind: 'n', N: x}
}
func Bool(b bool) Value {
	if b {
		return Value{Kind: 'b', N: 1}
	}
	return Value{Kind: 'b'}
}
func (v Value) String() string {
	switch v.Kind {
	case 'n':
		return strconv.FormatFloat(v.N, 'f', -1, 64)
	case 'b':
		return strconv.FormatBool(v.N != 0)
	case '[':
		return strings.Join(v.Strings(), "、")
	case 0:
		return "—"
	}
	return v.S
}
func (v Value) Strings() []string {
	a := make([]string, len(v.List))
	for i, x := range v.List {
		a[i] = x.String()
	}
	return a
}
func (v Value) Has(s string) bool {
	for _, x := range v.List {
		if x.S == s {
			return true
		}
	}
	return false
}
func (v Value) Int() int    { return int(v.N) }
func (v Value) Truth() bool { return v.Kind == 'b' && v.N != 0 }
func (v Value) OK() bool    { return v.Kind != 0 }
func (v Value) integer(lo, hi int) bool {
	return v.Kind == 'n' && v.N >= float64(lo) && v.N <= float64(hi) && math.Trunc(v.N) == v.N
}

type Node struct {
	ID, Op string
	A      []Value
}
type Program struct {
	Nodes    map[string]Node
	Order    []string
	Owners   map[string]string
	Children map[string][]Node // attached points, records and checklist rows
	Errors   map[string]string
	Closed   bool
}
type Decoder struct {
	prefix  string
	program Program
	edges   int
	seen    map[string]bool
}

var idPattern = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,31}$`)
var numberPattern = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func safe(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsRune(s, utf8.RuneError) && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) < 0
}

type parser struct {
	line  string
	edges int
}

func (p *parser) trim() { p.line = strings.TrimLeft(p.line, " \t") }
func (p *parser) take(c byte) bool {
	p.trim()
	if len(p.line) > 0 && p.line[0] == c {
		p.line = p.line[1:]
		return true
	}
	return false
}
func (p *parser) word() string {
	p.trim()
	i := strings.IndexAny(p.line, " \t[](),=")
	if i < 0 {
		i = len(p.line)
	}
	s := p.line[:i]
	p.line = p.line[i:]
	return s
}
func (p *parser) sequence(end byte, depth int) ([]Value, error) {
	if depth > 8 {
		return nil, invalid
	}
	var list []Value
	if p.take(end) {
		return list, nil
	}
	for {
		var v Value
		switch {
		case p.take('['):
			a, e := p.sequence(']', depth+1)
			if e != nil {
				return nil, e
			}
			v = Value{Kind: '[', List: a}
		case strings.HasPrefix(p.line, "\""):
			var s string
			d := json.NewDecoder(strings.NewReader(p.line))
			if d.Decode(&s) != nil || !safe(s) || utf8.RuneCountInString(s) > 512 {
				return nil, invalid
			}
			p.line = p.line[d.InputOffset():]
			v = Text(s)
		default:
			w := p.word()
			switch {
			case w == "true" || w == "false":
				v = Bool(w == "true")
			case idPattern.MatchString(w):
				v = Value{Kind: 'r', S: w}
				p.edges++
			case strings.HasPrefix(w, "$") && idPattern.MatchString(w[1:]):
				v = Value{Kind: '$', S: w[1:]}
				p.edges++
			case numberPattern.MatchString(w):
				x, e := strconv.ParseFloat(w, 64)
				v = Number(x)
				if e != nil || !v.OK() {
					return nil, invalid
				}
			default:
				return nil, invalid
			}
		}
		list = append(list, v)
		if len(list) > 32 {
			return nil, invalid
		}
		if p.take(end) {
			return list, nil
		}
		if !p.take(',') {
			return nil, invalid
		}
	}
}

// Feed receives cumulative source, never MyGo's synthetic trailing newline.
// A corrected prefix is a new generation. The result belongs to the decoder;
// a renderer publishes an independent snapshot, never this mutable map.
func (d *Decoder) Feed(source string, closed bool) (result *Program, err error) {
	defer func() {
		if err != nil {
			*d = Decoder{}
		}
	}()
	if len(source) > MaxBytes {
		return nil, invalid
	}
	if !closed {
		source = source[:strings.LastIndexByte(source, '\n')+1]
	}
	if !utf8.ValidString(source) {
		return nil, invalid
	}
	if d.seen != nil && d.program.Closed && closed && source == d.prefix && len(d.program.Order) > 0 {
		return &d.program, nil
	}
	if d.seen == nil || !strings.HasPrefix(source, d.prefix) || d.program.Closed {
		*d = Decoder{seen: map[string]bool{}, program: Program{Nodes: map[string]Node{}, Owners: map[string]string{}, Children: map[string][]Node{}, Errors: map[string]string{}}}
	}
	p := &d.program
	rest := source[len(d.prefix):]
	for rest != "" {
		raw, next, ok := strings.Cut(rest, "\n")
		if !ok && !closed {
			break
		}
		rest = next
		raw = strings.TrimSuffix(raw, "\r")
		if strings.Trim(raw, " \t") == "" {
			continue
		}
		q := parser{line: raw}
		id := q.word()
		if len(p.Order) >= 192 || !idPattern.MatchString(id) || id == "true" || id == "false" || d.seen[id] || !q.take('=') || len(p.Order) == 0 && id != "root" {
			return nil, invalid
		}
		d.seen[id] = true
		p.Order = append(p.Order, id)
		op := q.word()
		if !q.take('(') {
			return nil, invalid
		}
		args, e := q.sequence(')', 0)
		q.trim()
		n := Node{id, op, args}
		d.edges += q.edges
		if d.edges > 256 || id == "root" && op != "Column" {
			return nil, invalid
		}
		if e != nil || q.line != "" || !n.valid() {
			if id == "root" {
				return nil, invalid
			}
			p.Errors[id] = "声明格式错误"
			continue
		}
		if state := n.State(); state != "" {
			if _, dup := p.Owners[state]; dup {
				return nil, invalid
			}
			p.Owners[state] = id
		}
		p.Nodes[id] = n
		switch op {
		case "Record", "Item", "Point":
			key := args[0].S
			p.Children[key] = append(p.Children[key], n)
		}
	}
	d.prefix = source[:len(source)-len(rest)]
	p.Closed = closed
	if closed && len(p.Order) == 0 {
		return nil, invalid
	}
	return p, nil
}
