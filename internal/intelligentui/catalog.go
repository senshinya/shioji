package intelligentui

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// r node, $ state owner/reader, R references, S string list, v scalar or
// expression, n number, i integer, b boolean, s text, [ specialized array.
var signatures = map[string]string{
	"Column": "R", "Row": "R", "Stack": "R", "Card": "R", "Grid": "Rii", "Heading": "s", "Text": "s", "Badge": "v", "Divider": "", "Format": "s[",
	"Tabs": "$SRi", "Popover": "sr", "Disclosure": "srb", "SegmentedControl": "$Ss",
	"LineChart": "$$iiss", "Point": "ri[", "CheckList": "$$i", "Item": "rsssib",
	"Slider": "$iiis", "Stat": "svs", "Meter": "iivs", "Form": "R", "TextInput": "$sib", "NumberInput": "$iiis", "NumberField": "$s", "Select": "$Sss", "Radio": "$Sss", "MultiSelect": "$S[s", "Toggle": "$bs", "DateInput": "$ss",
	"Data": "Ssi", "Record": "r[", "Snapshot": "sS", "Filter": "rsvv", "FilterIn": "rs$", "Field": "s", "MapColumn": "rsv", "GroupSum": "rsS", "Sort": "rss", "Take": "ri", "Count": "r", "Table": "rSs", "Chart": "srsSs",
	"Flow": "R[", "Drawing": "iiRs", "Circle": "vvv", "Line": "vvvv", "Rect": "vvvv", "Label": "vvv",
	"If": "vvv", "Not": "v", "And": "vv", "Or": "vv", "Equal": "vv", "Less": "vv", "Clamp": "vvv", "Round": "vi", "Contains": "vv", "Join": "vs", "Split": "vs", "Replace": "vss", "AddDays": "vv", "DaysBetween": "vv", "FormatDate": "vs",
	"Add": "vv", "Subtract": "vv", "Multiply": "vv", "Divide": "vv", "Min": "vv", "Max": "vv", "Power": "vv", "Sum": "rs", "Mean": "rs", "Median": "rs", "MinOf": "rs", "MaxOf": "rs", "Percentile": "rsi",
	"Copy": "R", "Reset": "R", "Ask": "R", "AppendDraft": "R",
}

func (n Node) State() string {
	switch n.Op {
	case "LineChart":
		return n.A[1].S
	case "SegmentedControl", "CheckList", "Slider", "Tabs", "TextInput", "NumberInput", "Select", "Radio", "MultiSelect", "Toggle", "DateInput":
		return n.A[0].S
	}
	return ""
}
func (n Node) Default() Value {
	a := n.A
	switch n.Op {
	case "LineChart", "SegmentedControl", "Select", "Radio", "MultiSelect":
		return a[2]
	case "Tabs", "Slider", "NumberInput":
		return a[3]
	case "CheckList":
		return Value{Kind: '['}
	case "Toggle", "DateInput":
		return a[1]
	case "TextInput":
		return Text("")
	}
	return Value{}
}
func (n Node) Accept(v Value) bool {
	a := n.A
	switch n.Op {
	case "Tabs":
		return v.integer(0, len(a[1].List)-1)
	case "LineChart":
		return v.integer(0, a[3].Int()-1)
	case "Slider", "NumberInput":
		return v.integer(a[1].Int(), a[2].Int())
	case "SegmentedControl", "Select", "Radio":
		return v.Kind == 's' && a[1].Has(v.S)
	case "MultiSelect", "CheckList":
		if v.Kind != '[' || len(v.List) > 24 {
			return false
		}
		for _, x := range v.List {
			if x.Kind != 's' || (n.Op == "MultiSelect" && !a[1].Has(x.S)) {
				return false
			}
		}
		return true
	case "Toggle":
		return v.Kind == 'b'
	case "DateInput":
		_, e := time.Parse(time.DateOnly, v.S)
		return v.Kind == 's' && e == nil
	case "TextInput":
		return v.Kind == 's' && utf8.RuneCountInString(v.S) <= a[2].Int() && (safe(v.S) || !a[3].Truth() && v.S == "")
	}
	return false
}
func (n Node) valid() bool {
	a := n.A
	sig, ok := signatures[n.Op]
	if !ok || len(sig) != len(a) {
		return false
	}
	for i, x := range a {
		switch sig[i] {
		case 'v':
			if x.Kind == '[' {
				return false
			}
		case 'i':
			if !x.integer(-1000000, 1000000) && !(n.Op == "Item" && i == 4 && x.integer(0, 86400000)) {
				return false
			}
		case 'S', 'R':
			if x.Kind != '[' || len(x.List) == 0 || len(x.List) > 24 {
				return false
			}
			seen := map[string]bool{}
			for _, part := range x.List {
				if sig[i] == 'S' && part.Kind != 's' || sig[i] == 'R' && part.Kind != 'r' || seen[part.S] {
					return false
				}
				seen[part.S] = true
			}
		default:
			if x.Kind != sig[i] {
				return false
			}
		}
	}
	if n.State() != "" && n.Op != "TextInput" && !n.Accept(n.Default()) {
		return false
	}
	switch n.Op {
	case "Format":
		for _, v := range a[1].List {
			if v.Kind == '[' {
				return false
			}
		}
	case "Grid":
		return a[1].integer(1, 6) && a[2].integer(64, 640)
	case "Row":
		return len(a[0].List) <= 6
	case "Column", "Stack", "Card", "Form":
		return len(a[0].List) <= 16
	case "Tabs":
		return len(a[1].List) == len(a[2].List)
	case "Heading":
		return utf8.RuneCountInString(a[0].S) <= 36
	case "Slider", "NumberInput":
		return a[1].N < a[2].N
	case "TextInput":
		return a[2].integer(1, 512)
	case "Meter":
		return a[0].N > 0 && a[1].integer(0, a[0].Int())
	case "SegmentedControl":
		return len(a[1].List) >= 2 && len(a[1].List) <= 4
	case "CheckList":
		return a[2].integer(1, 12)
	case "Item":
		return a[4].integer(0, 86400000)
	case "LineChart":
		return a[3].integer(2, 120)
	case "Point":
		if !a[1].integer(0, 119) || len(a[2].List) < 2 || len(a[2].List) > 4 {
			return false
		}
		for _, pair := range a[2].List {
			if len(pair.List) != 2 {
				return false
			}
			for _, v := range pair.List {
				if v.Kind != 'n' || v.N < 0 || v.N > 1e9 {
					return false
				}
			}
		}
	case "Data":
		return len(a[0].List) <= 16 && a[0].Has(a[1].S) && a[2].integer(1, MaxRows)
	case "Record":
		for _, v := range a[1].List {
			if !strings.ContainsRune("snb", rune(v.Kind)) {
				return false
			}
		}
	case "Snapshot":
		return idPattern.MatchString(a[0].S) && len(a[1].List) <= 16
	case "Chart":
		return slices.Contains([]string{"bar", "line", "area", "pie", "donut", "scatter"}, a[0].S) && len(a[3].List) <= 16
	case "Round":
		return a[1].integer(0, 4)
	case "Sort":
		return a[2].S == "desc" || a[2].S == "asc"
	case "Take":
		return a[1].integer(1, MaxRows)
	case "Percentile":
		return a[2].integer(0, 100)
	case "Drawing":
		return a[0].integer(1, 2048) && a[1].integer(1, 2048)
	case "Flow":
		for _, v := range a[1].List {
			if len(v.List) != 2 || v.List[0].Kind != 'r' || v.List[1].Kind != 'r' || !a[0].Has(v.List[0].S) || !a[0].Has(v.List[1].S) {
				return false
			}
		}
	}
	return true
}
