package intelligentui

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (e *evaluator) eval(v Value, row Row) Value {
	e.budget--
	if e.budget < 0 || e.depth > 24 {
		return Value{}
	}
	if v.Kind == '$' {
		return e.f.Values[v.S]
	}
	if v.Kind != 'r' {
		return v
	}
	id := v.S
	if row == nil {
		if result, ok := e.f.ValuesByID[id]; ok {
			return result
		}
	}
	n, ok := e.f.Nodes[id]
	if !ok || e.f.Errors[id] != "" || e.active[id] {
		return Value{}
	}
	e.active[id] = true
	e.depth++
	result := e.compute(n, row)
	e.depth--
	delete(e.active, id)
	if row == nil {
		e.f.ValuesByID[id] = result
	}
	return result
}
func (e *evaluator) compute(n Node, row Row) Value {
	a := n.A
	arg := func(i int) Value { return e.eval(a[i], row) }
	switch n.Op {
	case "Field":
		return row[a[0].S]
	case "Text", "Heading":
		return a[0]
	case "Stat":
		if v := arg(1); v.Kind == 'n' {
			return v
		}
		return Value{}
	case "Meter":
		if v := arg(2); v.Kind == 'n' && v.N >= 0 {
			return v
		}
		return Value{}
	case "Badge":
		return arg(0)
	case "Format":
		s := a[0].S
		for i, x := range a[1].List {
			v := e.eval(x, row)
			if !v.OK() {
				return Value{}
			}
			key := "{" + strconv.Itoa(i) + "}"
			if strings.Count(s, key)*len(v.String()) > 2048 {
				return Value{}
			}
			s = strings.ReplaceAll(s, key, v.String())
			if len(s) > 2048 {
				return Value{}
			}
		}
		return Text(s)
	case "If":
		v := arg(0)
		if v.Kind != 'b' {
			return Value{}
		}
		if v.Truth() {
			return arg(1)
		}
		return arg(2)
	case "Not", "And", "Or":
		x := arg(0)
		if x.Kind != 'b' {
			return Value{}
		}
		if n.Op == "Not" {
			return Bool(!x.Truth())
		}
		if n.Op == "And" && !x.Truth() || n.Op == "Or" && x.Truth() {
			return x
		}
		if y := arg(1); y.Kind == 'b' {
			return y
		}
		return Value{}
	case "Count", "Sum", "Mean", "Median", "MinOf", "MaxOf", "Percentile":
		t, ok := e.table(a[0].S)
		if !ok {
			return Value{}
		}
		if n.Op == "Count" {
			return Number(float64(len(t.Rows)))
		}
		if len(t.Rows) == 0 {
			return Value{}
		}
		var vals []float64
		sum := 0.
		for _, r := range t.Rows {
			v := r[a[1].S]
			if v.Kind != 'n' {
				return Value{}
			}
			vals = append(vals, v.N)
			sum += v.N
		}
		e.budget -= len(vals)
		switch n.Op {
		case "Sum":
			return Number(sum)
		case "Mean":
			return Number(sum / float64(len(vals)))
		case "MinOf":
			return Number(slices.Min(vals))
		case "MaxOf":
			return Number(slices.Max(vals))
		}
		slices.Sort(vals)
		pct := 50.
		if n.Op == "Percentile" {
			pct = a[2].N
		}
		pos := float64(len(vals)-1) * pct / 100
		lo := int(pos)
		hi := int(math.Ceil(pos))
		return Number(vals[lo] + (pos-float64(lo))*(vals[hi]-vals[lo]))
	}
	if len(a) < 2 {
		return Value{}
	}
	x, y := arg(0), arg(1)
	if !x.OK() || !y.OK() {
		return Value{}
	}
	switch n.Op {
	case "Equal":
		return Bool(x.Kind == y.Kind && x.String() == y.String())
	case "Contains":
		if y.Kind != 's' {
			return Value{}
		}
		if x.Kind == '[' {
			return Bool(x.Has(y.S))
		}
		if x.Kind == 's' {
			return Bool(strings.Contains(x.S, y.S))
		}
	case "Join":
		if x.Kind == '[' {
			s := strings.Join(x.Strings(), y.S)
			if len(s) <= 2048 {
				return Text(s)
			}
		}
	case "Split":
		if x.Kind == 's' {
			v := Value{Kind: '['}
			for _, s := range strings.SplitN(x.S, y.S, 33) {
				if len(v.List) >= 32 {
					return Value{}
				}
				v.List = append(v.List, Text(s))
			}
			return v
		}
	case "Replace":
		if x.Kind == 's' && strings.Count(x.S, y.S)*len(a[2].S) <= 2048 {
			s := strings.ReplaceAll(x.S, y.S, a[2].S)
			if len(s) <= 2048 {
				return Text(s)
			}
		}
	case "AddDays", "DaysBetween", "FormatDate":
		t, err := time.Parse(time.DateOnly, x.S)
		if err != nil {
			return Value{}
		}
		switch n.Op {
		case "AddDays":
			if y.integer(-365000, 365000) {
				return Text(t.AddDate(0, 0, y.Int()).Format(time.DateOnly))
			}
		case "DaysBetween":
			if end, err := time.Parse(time.DateOnly, y.S); err == nil {
				return Number(float64(end.Unix()-t.Unix()) / 86400)
			}
		case "FormatDate":
			if layout := map[string]string{"YMD": time.DateOnly, "MD": "01-02", "YM": "2006-01"}[y.S]; layout != "" {
				return Text(t.Format(layout))
			}
		}
	}
	if x.Kind != 'n' || y.Kind != 'n' {
		return Value{}
	}
	u, w := x.N, y.N
	switch n.Op {
	case "Add":
		return Number(u + w)
	case "Subtract":
		return Number(u - w)
	case "Multiply":
		return Number(u * w)
	case "Divide":
		if w != 0 {
			return Number(u / w)
		}
	case "Power":
		if y.integer(0, 8) {
			return Number(math.Pow(u, w))
		}
	case "Min":
		return Number(min(u, w))
	case "Max":
		return Number(max(u, w))
	case "Less":
		return Bool(u < w)
	case "Round":
		k := math.Pow10(y.Int())
		return Number(math.RoundToEven(u*k) / k)
	case "Clamp":
		if hi := arg(2); hi.Kind == 'n' && hi.N >= w {
			return Number(max(w, min(u, hi.N)))
		}
	}
	return Value{}
}

type Row map[string]Value
type Table struct {
	Columns []string
	Rows    []Row
}

func (t Table) has(s string) bool { return slices.Contains(t.Columns, s) }
func (t Table) usable(n Node) bool {
	a := n.A
	if n.Op == "Chart" {
		if a[0].S == "scatter" {
			for _, r := range t.Rows {
				if r[a[2].S].Kind != 'n' {
					return false
				}
			}
		}
		if !t.has(a[2].S) {
			return false
		}
		single := a[0].S == "pie" || a[0].S == "donut"
		if single && len(a[3].List) != 1 {
			return false
		}
		for _, c := range a[3].List {
			if !t.has(c.S) {
				return false
			}
			for _, row := range t.Rows {
				v := row[c.S]
				if v.Kind != 'n' || single && v.N < 0 {
					return false
				}
			}
		}
		return true
	}
	for _, v := range a[1].List {
		if !t.has(v.S) {
			return false
		}
	}
	return t.keys(a[2].S)
}
func (t Table) keys(col string) bool {
	if !t.has(col) {
		return false
	}
	ids := map[string]bool{}
	for _, row := range t.Rows {
		v := row[col]
		if !v.OK() || ids[v.String()] {
			return false
		}
		ids[v.String()] = true
	}
	return true
}
func (e *evaluator) table(id string) (Table, bool) {
	if t, ok := e.f.Tables[id]; ok {
		return t, true
	}
	if e.depth >= 24 || e.active[id] || e.budget <= 0 || e.f.Errors[id] != "" {
		return Table{}, false
	}
	node, ok := e.f.Nodes[id]
	if !ok {
		return Table{}, false
	}
	e.active[id] = true
	e.depth++
	t, ok := e.transform(node)
	e.depth--
	delete(e.active, id)
	e.budget -= len(t.Rows)*max(1, len(t.Columns)) + 1
	if !ok || len(t.Rows) > MaxRows || len(t.Columns) > 16 || e.budget < 0 {
		return Table{}, false
	}
	e.f.Tables[id] = t
	return t, true
}
func (e *evaluator) transform(n Node) (Table, bool) {
	a := n.A
	var t Table
	switch n.Op {
	case "Snapshot":
		src, ok := e.sources[a[0].S]
		if !ok || len(src.Rows) > MaxRows {
			return t, false
		}
		t.Columns = a[1].Strings()
		for _, c := range t.Columns {
			if !src.has(c) {
				return t, false
			}
		}
		for _, r := range src.Rows {
			x := Row{}
			for _, k := range t.Columns {
				if !r[k].OK() {
					return t, false
				}
				x[k] = r[k]
			}
			t.Rows = append(t.Rows, x)
		}
		return t, true
	case "Data":
		t.Columns = a[0].Strings()
		for _, child := range e.f.Children[n.ID] {
			if child.Op != "Record" || len(child.A[1].List) != len(t.Columns) {
				return t, false
			}
			r := Row{}
			for i, c := range t.Columns {
				v := child.A[1].List[i]
				if len(t.Rows) > 0 && v.Kind != t.Rows[0][c].Kind {
					return t, false
				}
				r[c] = v
			}
			t.Rows = append(t.Rows, r)
		}
		return t, len(t.Rows) == a[2].Int() && t.keys(a[1].S)
	case "Filter", "FilterIn", "MapColumn", "GroupSum", "Sort", "Take":
	default:
		return t, false
	}
	source, ok := e.table(a[0].S)
	if !ok {
		return t, false
	}
	t.Columns = source.Columns
	key := a[1].S
	if n.Op != "Take" && n.Op != "MapColumn" && !source.has(key) {
		return t, false
	}
	switch n.Op {
	case "Take":
		t.Rows = source.Rows[:min(len(source.Rows), a[1].Int())]
	case "Sort":
		t.Rows = slices.Clone(source.Rows)
		slices.SortStableFunc(t.Rows, func(a, b Row) int {
			e.budget--
			if n.A[2].S == "desc" {
				a, b = b, a
			}
			x, y := a[key], b[key]
			if x.Kind == 'n' {
				if x.N < y.N {
					return -1
				}
				if x.N > y.N {
					return 1
				}
				return 0
			}
			return strings.Compare(x.S, y.S)
		})
	case "Filter", "FilterIn":
		v := e.eval(a[2], nil)
		if !v.OK() {
			return t, false
		}
		any := n.Op == "Filter" && v.String() == e.eval(a[3], nil).String()
		for _, r := range source.Rows {
			if any || n.Op == "Filter" && r[key].String() == v.String() || n.Op == "FilterIn" && v.Has(r[key].String()) {
				t.Rows = append(t.Rows, r)
			}
		}
	case "MapColumn":
		if source.has(key) {
			return t, false
		}
		t.Columns = append(slices.Clone(source.Columns), key)
		for _, r := range source.Rows {
			v := e.eval(a[2], r)
			if !v.OK() || v.Kind == '[' || len(t.Rows) > 0 && v.Kind != t.Rows[0][key].Kind {
				return t, false
			}
			row := Row{}
			for k, x := range r {
				row[k] = x
			}
			row[key] = v
			t.Rows = append(t.Rows, row)
		}
	case "GroupSum":
		cols := a[2].Strings()
		if slices.Contains(cols, key) {
			return t, false
		}
		t.Columns = append([]string{key}, cols...)
		groups := map[string]Row{}
		for _, r := range source.Rows {
			group := r[key].String()
			g := groups[group]
			if g == nil {
				g = Row{key: r[key]}
				groups[group] = g
				t.Rows = append(t.Rows, g)
			}
			for _, col := range cols {
				if r[col].Kind != 'n' {
					return t, false
				}
				g[col] = Number(g[col].N + r[col].N)
				if !g[col].OK() {
					return t, false
				}
			}
		}
	}
	return t, true
}
