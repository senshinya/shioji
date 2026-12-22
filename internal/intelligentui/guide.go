package intelligentui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const Instructions = "When comparing measured data, filtering failures or exploring estimates would benefit from native controls, call shioji_ui_guide for the shioji-ui v1 grammar. Answer in prose first. Skip interactive UI for ordinary replies, code examples, approvals and questions. Never invent measurements."

func Guide() string {
	var b strings.Builder
	b.WriteString(`Put at most two top-level fenced blocks after the answer. Opening line: ` + "```" + `shioji-ui v1
Closing line: ` + "```" + `
Write one declaration per line. Start with root = Column([...]), then visible controls, then formulas and rows. Forward references are allowed. IDs start with a lowercase letter, ASCII letters, digits and underscores only. No inline calls, comments, scripts, commands, links, automatic submission or hidden content. Max 192 declarations, 32 KiB per block. Every declared ID must be used. Use JSON double-quoted nonempty strings and explicit units. Example body:
root = Column([heading,workers,total,follow])
heading = Heading("Estimated memory")
workers = Slider($jobs,1,8,2,"Parallel jobs")
total = Stat("Estimate",used,"GB")
used = Multiply($jobs,3)
follow = AppendDraft([workers,total])

Signatures in argument order: r=ID, R=[IDs], s=string, S=[strings], i=integer, b=boolean, $=state variable, v=scalar literal, ID or state, [=special array described below.
`)
	for _, op := range slices.Sorted(maps.Keys(signatures)) {
		fmt.Fprintf(&b, "%s(%s) ", op, signatures[op])
	}
	b.WriteString(`
Slider and NumberInput: state,min,max,default,label. NumberField mirrors a slider. TextInput: state,label,maxLength,required. Select/Radio: state,choices,default,label. MultiSelect uses an array of defaults. Tabs: state,labels,panel IDs,zero-based default. Format: template using {0}, {1},..., array of scalar arguments. Stat: label,value,unit. Grid: children,columns,minWidth. Meter: capacity,reserved,used,unit.
SegmentedControl: state,2-4 choices,default. LineChart: segmented state,point state,initial index,count,x unit,y unit. Follow with Point(chartID,index,[[before,after],...]) for each zero-based index, one pair per choice. CheckList: selected state,segment state,count. Item: list ID,unique title,group,detail,duration ms,selected. Include "全部" as the all-groups choice.
Data: columns,unique key column,row count. Record: data ID,flat scalar row in column order. Snapshot: only a verified CSV or JSON attachment in this turn, alias = file stem or "data" for a single attachment, columns. No paths. Filter: source,column,state,all choice. MapColumn: source,new column,expression using Field. GroupSum: source,group column,numeric columns. Sort direction asc/desc. Table: source,shown columns,key column. Chart: bar/line/area/scatter/pie/donut,source,x column,y columns,unit. Flow: text node IDs,[[fromID,toID],...]. Drawing: width,height,shape IDs,accessible description.
Actions optional, at most one of each. Reference only visible controls, form, line chart, checklist or numeric stats. Ask requires human confirmation. Reset takes controls. For validation pass the unfenced body as source. Never include private data in a validation request.`)
	return b.String()
}

// Validate uses the same parser as the views. Never fetch data or echo arguments.
func Validate(source string) string {
	var d Decoder
	p, err := d.Feed(source, true)
	if err != nil {
		return "invalid syntax or limit exceeded; check root, IDs and one declaration per line"
	}
	for _, id := range p.Order {
		if p.Errors[id] != "" {
			return "invalid arguments or unknown operation at declaration " + id
		}
	}
	f, err := Evaluate(*p, State{}, nil)
	if err != nil {
		return "invalid layout or resource limit exceeded"
	}
	for _, id := range p.Order {
		if f.Errors[id] != "" {
			return id + ": " + f.Errors[id] + " (external snapshots are unavailable in validation)"
		}
	}
	if !f.Ready {
		return "unresolved reference"
	}
	return "valid"
}
