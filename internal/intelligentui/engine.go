package intelligentui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

type State struct {
	Values  map[string]Value
	Seen    map[string]bool
	Cleared map[string]bool
}

func (s State) Clone() State {
	return State{maps.Clone(s.Values), maps.Clone(s.Seen), maps.Clone(s.Cleared)}
}
func (s *State) Merge(p *Program) {
	if s.Values == nil {
		s.Values = map[string]Value{}
	}
	if s.Seen == nil {
		s.Seen = map[string]bool{}
	}
	if s.Cleared == nil {
		s.Cleared = map[string]bool{}
	}
	for k, id := range p.Owners {
		n := p.Nodes[id]
		v, ok := s.Values[k]
		if !ok || !n.Accept(v) {
			v = n.Default()
		}
		if n.Op == "CheckList" {
			rows := p.Children[id]
			chosen := Value{Kind: '['}
			for _, r := range rows {
				if r.Op != "Item" {
					continue
				}
				if v.Has(r.ID) || !s.Seen[r.ID] && !s.Cleared[k] && r.A[5].Truth() {
					chosen.List = append(chosen.List, Text(r.ID))
				}
				s.Seen[r.ID] = true
			}
			v = chosen
		}
		s.Values[k] = v
	}
}
func Toggle(v Value, key string) Value {
	items := slices.Clone(v.List)
	for i, x := range items {
		if x.S == key {
			return Value{Kind: '[', List: slices.Delete(items, i, i+1)}
		}
	}
	return Value{Kind: '[', List: append(items, Text(key))}
}

type Frame struct {
	Program
	State
	ValuesByID map[string]Value
	Tables     map[string]Table
	Ready      bool
}

// Invalid declarations occur in Order but have no parsed node. A missing
// forward reference, in contrast, never appeared as a declaration.
func (p Program) ReferenceError() bool {
	for _, reason := range p.Errors {
		switch reason {
		case "缺少声明", "引用缺失或循环", "声明未使用":
			return true
		}
	}
	return false
}

func (p Program) Snapshot() Program {
	p.Nodes = maps.Clone(p.Nodes)
	p.Order = slices.Clone(p.Order)
	p.Owners = maps.Clone(p.Owners)
	p.Children = maps.Clone(p.Children)
	p.Errors = maps.Clone(p.Errors)
	return p
}

func (n Node) Layout() []Value {
	switch n.Op {
	case "Column", "Row", "Stack", "Grid", "Card", "Form", "Flow":
		return n.A[0].List
	case "Tabs", "Drawing":
		return n.A[2].List
	case "Popover", "Disclosure":
		return n.A[1:2]
	}
	return nil
}
func (n Node) Action() bool {
	return n.Op == "Copy" || n.Op == "Reset" || n.Op == "Ask" || n.Op == "AppendDraft"
}
func walk(a []Value, fn func(Value)) {
	for _, v := range a {
		if v.Kind == '[' {
			walk(v.List, fn)
		} else {
			fn(v)
		}
	}
}
func (p Program) check(users map[string][]string) error {
	seen := map[string]bool{}
	active := map[string]bool{}
	edges := map[string][]string{}
	actions := map[string]bool{}
	for _, id := range p.Order {
		n, ok := p.Nodes[id]
		if !ok {
			continue
		}
		if n.Action() {
			if actions[n.Op] {
				return invalid
			}
			actions[n.Op] = true
		}
		walk(n.A, func(v Value) {
			if v.Kind == 'r' {
				edges[id] = append(edges[id], v.S)
				users[v.S] = append(users[v.S], id)
			}
			if v.Kind == '$' {
				users["$"+v.S] = append(users["$"+v.S], id)
				owner := p.Owners[v.S]
				if owner != id {
					edges[id] = append(edges[id], owner)
				}
			}
		})
	}
	var visit func(string, int) bool
	visit = func(id string, depth int) bool {
		if depth > 24 || active[id] {
			p.Errors[id] = "引用缺失或循环"
			return false
		}
		if seen[id] {
			return p.Errors[id] == ""
		}
		if _, ok := p.Nodes[id]; !ok {
			if p.Closed && id != "" && p.Errors[id] == "" {
				p.Errors[id] = "缺少声明"
			}
			return !p.Closed
		}
		active[id] = true
		for _, dep := range edges[id] {
			if !visit(dep, depth+1) {
				if len(p.Nodes[id].Layout()) == 0 {
					p.Errors[id] = "引用缺失或循环"
				}
			}
		}
		delete(active, id)
		seen[id] = true
		return p.Errors[id] == ""
	}
	visit("root", 0)
	if p.Closed {
		// Attached rows point to their parent rather than the reverse.
		for _, id := range p.Order {
			node := p.Nodes[id]
			if !seen[id] && !((node.Op == "Item" || node.Op == "Point" || node.Op == "Record") && seen[node.A[0].S]) {
				p.Errors[id] = "声明未使用"
			}
		}
	}
	// Bound actual expansion separately. A DAG with shared layout children can
	// otherwise build exponentially many views even with very few declarations.
	visible := map[string]bool{}
	exportable := map[string]bool{}
	var layout func(string, int, bool) bool
	layout = func(id string, depth int, shown bool) bool {
		if depth > 8 || visible[id] {
			return false
		}
		visible[id] = true
		exportable[id] = shown
		switch p.Nodes[id].Op {
		case "Tabs", "Disclosure", "Popover", "Flow", "Drawing":
			shown = false
		}
		for _, ref := range p.Nodes[id].Layout() {
			if !layout(ref.S, depth+1, shown) {
				return false
			}
		}
		return true
	}
	if !layout("root", 1, true) {
		return invalid
	}
	snapshots := map[string]bool{}
	for _, id := range p.Order {
		n, ok := p.Nodes[id]
		if !ok {
			continue
		}
		a := n.A
		bad := p.Closed && (n.State() != "" || n.Action()) && !visible[id]
		if bad {
			p.Errors[id] = "控件未展示"
			continue
		}
		switch n.Op {
		case "Snapshot":
			bad = snapshots[a[0].S] || len(snapshots) >= 2
			snapshots[a[0].S] = true
		case "Point", "Record", "Item":
			if parent, ok := p.Nodes[a[0].S]; ok {
				bad = parent.Op != map[string]string{"Point": "LineChart", "Record": "Data", "Item": "CheckList"}[n.Op]
			}
		case "LineChart", "CheckList":
			rows := p.Children[id]
			selector := a[0].S
			count := a[2].Int()
			if n.Op == "LineChart" {
				count = a[3].Int()
			} else {
				selector = a[1].S
			}
			owner, found := p.Nodes[p.Owners[selector]]
			if !found && !p.Closed {
				continue
			}
			if owner.Op != "SegmentedControl" || len(rows) > count || p.Closed && len(rows) != count {
				bad = true
				break
			}
			names := map[string]bool{}
			for i, row := range rows {
				if n.Op == "LineChart" {
					bad = row.Op != "Point" || row.A[1].Int() != i || len(row.A[2].List) != len(owner.A[1].List)
				} else {
					bad = row.Op != "Item" || names[row.A[1].S] || row.A[2].S == "全部" || !owner.A[1].Has(row.A[2].S)
					names[row.A[1].S] = true
				}
				if bad {
					break
				}
			}
		case "Form":
			for _, ref := range n.Layout() {
				field, ok := p.Nodes[ref.S]
				if ok && field.State() == "" {
					bad = true
				}
			}
		case "NumberField":
			o := p.Nodes[p.Owners[a[0].S]].Op
			bad = o != "" && o != "Slider" && o != "NumberInput"
		case "Copy", "AppendDraft", "Ask", "Reset":
			if p.Closed {
				for _, ref := range a[0].List {
					if !exportable[ref.S] {
						bad = true
					}
				}
			}
		}
		if bad {
			p.Errors[id] = "数据与声明不符"
		}
	}
	return nil
}

type evaluator struct {
	f       *Frame
	sources map[string]Table
	budget  int
	active  map[string]bool
	depth   int
}

func Evaluate(p Program, state State, sources map[string]Table) (*Frame, error) {
	prepared, err := Prepare(p, sources)
	if err != nil {
		return nil, err
	}
	return prepared.Run(state)
}

// Prepared is confined to one decoder goroutine and one immutable program
// and data revision. Appending a declaration or rebinding data replaces it.
type Prepared struct {
	program Program
	sources map[string]Table
	users   map[string][]string
	prior   *Frame
}

func Prepare(p Program, sources map[string]Table) (*Prepared, error) {
	p = p.Snapshot()
	users := map[string][]string{}
	if err := p.check(users); err != nil {
		return nil, err
	}
	return &Prepared{program: p, sources: maps.Clone(sources), users: users}, nil
}
func sameValue(a, b Value) bool {
	return a.Kind == b.Kind && a.N == b.N && a.S == b.S && slices.EqualFunc(a.List, b.List, sameValue)
}

// Reuse only immutable, row-independent results and whole derived tables.
// Field and row-dependent expressions are always scoped to a single row.
func (b *Prepared) reuse(f *Frame) {
	prev := b.prior
	if prev == nil {
		return
	}
	changed := map[string]bool{}
	var invalidate func(string)
	invalidate = func(key string) {
		if changed[key] {
			return
		}
		changed[key] = true
		for _, id := range b.users[key] {
			invalidate(id)
		}
	}
	for key, value := range f.Values {
		if !sameValue(value, prev.Values[key]) {
			invalidate("$" + key)
		}
	}
	for id, t := range prev.Tables {
		if !changed[id] {
			f.Tables[id] = t
		}
	}
	for id, v := range prev.ValuesByID {
		if !changed[id] && v.OK() {
			f.ValuesByID[id] = v
		}
	}
}
func (b *Prepared) Run(state State) (*Frame, error) {
	p := b.program
	p.Errors = maps.Clone(p.Errors)
	state = state.Clone()
	state.Merge(&p)
	f := &Frame{Program: p, State: state, ValuesByID: map[string]Value{}, Tables: map[string]Table{}}
	b.reuse(f)
	e := evaluator{f: f, sources: b.sources, budget: 50000, active: map[string]bool{}}
	for _, id := range p.Order {
		n, ok := p.Nodes[id]
		if !ok || p.Errors[id] != "" {
			continue
		}
		switch n.Op {
		case "Stat", "Meter", "Badge", "Format":
			if !e.eval(Value{Kind: 'r', S: id}, nil).OK() && p.Closed {
				p.Errors[id] = "数值不可用"
			}
		case "Chart", "Table":
			a := n.A
			idx := 0
			if n.Op == "Chart" {
				idx = 1
			}
			t, valid := e.table(a[idx].S)
			if valid {
				valid = t.usable(n)
			}
			if !valid && p.Closed {
				p.Errors[id] = "数据不可用"
			}
		case "Drawing":
			for _, ref := range n.Layout() {
				v := p.Nodes[ref.S]
				switch v.Op {
				case "Label", "Circle", "Line", "Rect":
					for _, a := range v.A {
						e.eval(a, nil)
					}
				default:
					if p.Closed {
						p.Errors[id] = "图元不可用"
					}
				}
			}
		}
	}
	if e.budget < 0 {
		return nil, invalid
	}
	f.Ready = p.Closed && len(p.Errors) == 0
	b.prior = nil
	if len(p.Errors) == 0 {
		snapshot := *f
		snapshot.State = f.State.Clone()
		b.prior = &snapshot
	}
	return f, nil
}

func (f *Frame) Resolve(v Value) Value {
	switch v.Kind {
	case '$':
		return f.Values[v.S]
	case 'r':
		return f.ValuesByID[v.S]
	}
	return v
}
func (f *Frame) Pairs(n Node) ([][2]float64, int) {
	if n.Op != "LineChart" || f.Errors[n.ID] != "" {
		return nil, 0
	}
	owner := f.Nodes[f.Owners[n.A[0].S]]
	if owner.Op != "SegmentedControl" {
		return nil, 0
	}
	k := slices.Index(owner.A[1].Strings(), f.Resolve(n.A[0]).S)
	if k < 0 {
		return nil, 0
	}
	var out [][2]float64
	for _, x := range f.Children[n.ID] {
		if x.Op != "Point" || k >= len(x.A[2].List) {
			break
		}
		v := x.A[2].List[k].List
		out = append(out, [2]float64{v[0].N, v[1].N})
	}
	return out, max(0, min(len(out)-1, f.Resolve(n.A[1]).Int()))
}
func Display(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
func (f *Frame) Summary(action Node) (string, bool) {
	if !f.Ready || !action.Action() {
		return "", false
	}
	var lines []string
	var add func(Node) bool
	add = func(n Node) bool {
		a := n.A
		var text string
		switch n.Op {
		case "Form":
			for _, v := range n.Layout() {
				if !add(f.Nodes[v.S]) {
					return false
				}
			}
			return true
		case "Stat":
			text = a[0].S + " " + f.ValuesByID[n.ID].String() + " " + a[2].S
		case "CheckList":
			var selected []string
			for _, row := range f.Children[n.ID] {
				if f.Values[n.State()].Has(row.ID) {
					selected = append(selected, row.A[1].S)
				}
			}
			if len(selected) == 0 {
				return false
			}
			text = strings.Join(selected, "、")
		case "LineChart":
			pts, i := f.Pairs(n)
			if len(pts) == 0 {
				return false
			}
			text = fmt.Sprintf("%s · %d %s · %g → %g %s", f.Resolve(a[0]).S, i, a[4].S, pts[i][0], pts[i][1], a[5].S)
		case "Slider", "NumberInput", "Select", "MultiSelect", "Toggle", "DateInput", "Radio", "TextInput", "SegmentedControl":
			v := f.Values[n.State()]
			if !n.Accept(v) {
				return false
			}
			label := a[len(a)-1].S
			if n.Op == "TextInput" {
				label = a[1].S
			}
			if n.Op == "SegmentedControl" {
				label = ""
			}
			if v.String() == "" {
				return true
			}
			text = strings.TrimSpace(label + " " + v.String())
		default:
			return false
		}
		if !safe(text) {
			return false
		}
		lines = append(lines, text)
		return true
	}
	for _, arg := range action.A[0].List {
		if !add(f.Nodes[arg.S]) {
			return "", false
		}
	}
	out := strings.Join(lines, "\n")
	if action.Op != "Copy" {
		out = "请根据以下选择继续分析：\n" + out
	}
	return out, len(lines) > 0 && len([]rune(out)) <= 2048
}
