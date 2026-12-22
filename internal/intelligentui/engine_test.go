package intelligentui

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, e := os.ReadFile("../../docs/intelligent-ui-v1/" + name)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func buildSource(t *testing.T) map[string]Table {
	var data struct {
		Columns []string
		Rows    [][]any
	}
	if err := json.Unmarshal([]byte(fixture(t, "build.snapshot.json")), &data); err != nil {
		t.Fatal(err)
	}
	table := Table{Columns: data.Columns}
	for _, a := range data.Rows {
		r := Row{}
		for i, x := range a {
			c := data.Columns[i]
			switch v := x.(type) {
			case float64:
				r[c] = Number(v)
			case bool:
				r[c] = Bool(v)
			case string:
				r[c] = Text(v)
			}
		}
		table.Rows = append(table.Rows, r)
	}
	return map[string]Table{"build": table}
}
func TestPrograms(t *testing.T) {
	for _, name := range []string{"build", "review", "comparison", "checklist", "budget", "charts", "drawing", "release"} {
		t.Run(name, func(t *testing.T) {
			src := fixture(t, name+".ui")
			var d Decoder
			for i := range src {
				p, e := d.Feed(src[:i], false)
				if e != nil {
					t.Fatal(i, e)
				}
				if len(p.Order) != strings.Count(src[:i], "\n") {
					t.Fatal(i, p.Order)
				}
			}
			p, e := d.Feed(src, true)
			if e != nil {
				t.Fatal(e)
			}
			f, e := Evaluate(*p, State{}, buildSource(t))
			if e != nil || !f.Ready {
				t.Fatal(e, f.Errors)
			}
			for _, n := range f.Nodes {
				if n.Action() && n.Op != "Reset" {
					if _, ok := f.Summary(n); !ok {
						t.Fatal(n.ID)
					}
				}
			}
			switch name {
			case "charts":
				panels := f.Nodes["selector"].Layout()
				if len(panels) != 6 || f.ValuesByID["total"].N != 2520 || f.ValuesByID["median"].N != 400 {
					t.Fatal(panels, f.ValuesByID)
				}
				for i, kind := range []string{"line", "area", "bar", "scatter", "pie", "donut"} {
					chart := f.Nodes[panels[i].S]
					if chart.Op != "Chart" || chart.A[0].S != kind || len(f.Tables[chart.A[1].S].Rows) != 6 {
						t.Fatal(i, kind, chart)
					}
				}
			case "drawing":
				f.Values["distance"] = Number(10)
				g, err := Evaluate(*p, f.State, nil)
				if err != nil || !g.Ready || g.ValuesByID["top"].N != 8 || g.ValuesByID["bottom"].N != 208 || g.ValuesByID["width"].N != 200.0/52 {
					t.Fatal(err, g)
				}
			case "release":
				f.Values["date"] = Text("2026-12-31")
				g, err := Evaluate(*p, f.State, nil)
				if err != nil || !g.Ready || g.ValuesByID["end"].S != "2027-01-02" {
					t.Fatal(err, g)
				}
			case "comparison":
				pts, i := f.Pairs(f.Nodes["plot"])
				if i != 6 || pts[i][1] != 148 {
					t.Fatal(pts)
				}
			case "review":
				if f.ValuesByID["result"].N != 30 {
					t.Fatal(f.ValuesByID)
				}
			case "budget":
				if f.ValuesByID["freeStat"].N != 3 {
					t.Fatal(f.ValuesByID)
				}
			case "build":
				for mod, v := range map[string][2]int{"全部": {36, 84}, "客户端": {20, 40}, "执行服务": {10, 30}, "通信层": {6, 14}} {
					for jobs := 1; jobs <= 12; jobs++ {
						f.Values["module"] = Text(mod)
						f.Values["jobs"] = Number(float64(jobs))
						g, err := Evaluate(*p, f.State, buildSource(t))
						if err != nil || !g.Ready || math.Abs(g.ValuesByID["forecast"].N-(float64(v[0])+float64(4*v[1])/float64(jobs))) > 1e-7 || len(g.Tables["top"].Rows) != 4 {
							t.Fatal(err, mod, jobs, g)
						}
					}
				}
			}
		})
	}
}
func TestLateDefaults(t *testing.T) {
	src := fixture(t, "checklist.ui")
	var d Decoder
	p, _ := d.Feed(src[:strings.Index(src, "t2 =")], false)
	f, _ := Evaluate(*p, State{}, nil)
	if len(f.Values["picked"].List) != 2 || f.Ready {
		t.Fatal(f)
	}
	f.Values["picked"] = Value{Kind: '['}
	f.Cleared["picked"] = true
	p, _ = d.Feed(src, true)
	g, _ := Evaluate(*p, f.State, nil)
	if len(g.Values["picked"].List) != 0 || !g.Ready {
		t.Fatal(g)
	}
}
func TestRejected(t *testing.T) {
	for _, s := range []string{"root = Column([root])", "root = Column([a])\na = Send(\"secret\")", "root = Column([a])\na = Stat(\"v\", a, \"s\")", "root = Column([a])\na = Text(\"one\")\na = Text(\"two\")", "root = Column([a])\na = Stat(\"a\", v, \"ms\")\nv = Divide(1, 0)", "root = Column([a])\na = Text(\"unterminated)", "root = Column([a])\na = Text(\"a\") garbage"} {
		var d Decoder
		p, err := d.Feed(s, true)
		if err == nil {
			if f, e := Evaluate(*p, State{}, nil); e == nil && f.Ready {
				t.Errorf("accepted %q", s)
			}
		}
	}
}

func TestCatalogArity(t *testing.T) {
	var spec struct {
		Properties struct {
			Statements struct {
				Items struct {
					OneOf []struct {
						Properties struct {
							Op   struct{ Const string }
							Args struct{ PrefixItems []json.RawMessage }
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(fixture(t, "schema.json")), &spec); err != nil {
		t.Fatal(err)
	}
	ops := spec.Properties.Statements.Items.OneOf
	if len(ops) != len(signatures) {
		t.Fatalf("spec %d, catalog %d", len(ops), len(signatures))
	}
	for _, op := range ops {
		name := op.Properties.Op.Const
		if s, ok := signatures[name]; !ok || len(s) != len(op.Properties.Args.PrefixItems) {
			t.Errorf("%s arity mismatch", name)
		}
	}
}

func TestByteSplitsAndCorrection(t *testing.T) {
	src := strings.ReplaceAll(fixture(t, "budget.ui"), "\n", "\r\n")
	var d Decoder
	for i := 0; i < len(src); i++ {
		p, err := d.Feed(src[:i], false)
		if err != nil || len(p.Order) != strings.Count(src[:i], "\n") {
			t.Fatal(i, err)
		}
	}
	if _, err := d.Feed(src+"oops\n", true); err == nil {
		t.Fatal("bad final accepted")
	}
	p, err := d.Feed(src, true)
	if err != nil || !p.Closed {
		t.Fatal(err)
	}
}
func TestHiddenActionAndIsolation(t *testing.T) {
	for _, src := range []string{
		`root = Column([more,ask])
more = Disclosure("More",x,false)
x = NumberInput($n,1,4,2,"n")
ask = Ask([x])`,
		`root = Column([x])
x = Text("visible")
extra = Text("unused")`,
		`root = Column([a,action])
a = Text("ok")
action = Ask([other])
other = Toggle($t,true,"hidden")`,
	} {
		if Validate(src) == "valid" {
			t.Errorf("accepted %q", src)
		}
	}
	var d Decoder
	p, err := d.Feed("root = Column([x,y])\nx = Text(\"ok\")\ny = Unknown(1)", true)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Evaluate(*p, State{}, nil)
	if err != nil || f.Ready || f.Errors["root"] != "" || f.Errors["x"] != "" || f.Errors["y"] == "" {
		t.Fatalf("failure not isolated %+v", f)
	}
}
func TestSnapshotTypes(t *testing.T) {
	for _, input := range []string{`[{"x":1,"x":2}]`, `[{"x":1},{"x":false}]`, `[{"x":{"url":"a"}}]`, `[{"x":1},{"y":2}]`, `[{"x":null}]`} {
		if _, err := DecodeTable([]byte(input), false); err == nil {
			t.Fatal(input)
		}
	}
	for _, csv := range []bool{true, false} {
		b := []byte(`[{"id":"a","cost":2,"flag":true}]`)
		if csv {
			b = []byte("id,cost,flag\r\na,2,true\r\n")
		}
		table, err := DecodeTable(b, csv)
		if err != nil || table.Rows[0]["cost"].N != 2 || !table.Rows[0]["flag"].Truth() {
			t.Fatal(table, err)
		}
	}
}

func TestPreparedOnlyInvalidatesAffectedResults(t *testing.T) {
	var d Decoder
	p, err := d.Feed(fixture(t, "build.ui"), true)
	if err != nil {
		t.Fatal(err)
	}
	src := buildSource(t)
	program, err := Prepare(*p, src)
	if err != nil {
		t.Fatal(err)
	}
	first, err := program.Run(State{})
	if err != nil || !first.Ready {
		t.Fatal(err)
	}
	state := first.State.Clone()
	state.Values["jobs"] = Number(12)
	next, err := program.Run(state)
	if err != nil || !next.Ready {
		t.Fatal(err)
	}
	if &first.Tables["subset"].Rows[0] != &next.Tables["subset"].Rows[0] || &first.Tables["data"].Rows[0] == &next.Tables["data"].Rows[0] {
		t.Fatal("unrelated filter rebuilt or stale map reused")
	}
	for _, module := range []string{"通信层", "执行服务", "客户端", "全部"} {
		state.Values["module"] = Text(module)
		for j := 1; j <= 12; j++ {
			state.Values["jobs"] = Number(float64(j))
			got, e := program.Run(state)
			want, werr := Evaluate(*p, state, src)
			if e != nil || werr != nil || !reflect.DeepEqual(want, got) {
				t.Fatalf("stale chart or table at %s %d, %v %v", module, j, e, werr)
			}
		}
	}
}
