package intelligentui

import (
	"embed"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const SkillName = "shioji-ui"
const SkillURI = "skill://" + SkillName + "/SKILL.md"
const SkillDescription = "Write native shioji-ui v1 answers for trends, comparisons, metrics, filtered records, diagrams and interactive estimates. Load only the references needed for the task."

// Keep the always-visible guidance short. Both MCP and the adapter-specific
// context point at the same grammar. This string contains no session data.
const Instructions = "Shioji can render native interactive answers. Choose the clearest form without waiting for a request to visualize. " +
	"Use charts for meaningful numerical trends and comparisons, metrics for measured outcomes, filters for structured records, and flows or drawings for processes and geometry. " +
	"Offer controls only when changing a value reveals a useful result or configures a human-confirmed follow-up. " +
	"Use ordinary Markdown for simple answers, code, routine progress, questions and approvals. " +
	"Before writing a shioji-ui v1 block, read " + SkillURI + " or call shioji_ui_guide with {} for syntax and examples. " +
	"Lead with the conclusion, avoid repeating the visual, identify estimates and never invent measurements. " +
	"Emit the root layout first, then visible components, dependencies and data rows. Append complete declarations without rewriting earlier ones. " +
	"Use only supported native components. No scripts, automatic submission or execution."

//go:embed guide/*.md guide/references/*.md
var authoring embed.FS

var topics = []string{"layout", "charts", "metrics", "tables", "controls", "expressions", "drawing", "actions", "streaming", "examples"}

func GuideTopics() []string { return slices.Clone(topics) }

func Guide() string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\nname: %s\ndescription: %s\n---\n\n", SkillName, SkillDescription)
	entry, _ := authoring.ReadFile("guide/SKILL.md")
	b.Write(entry)
	b.WriteString("\n## References\n\n")
	for _, topic := range topics {
		fmt.Fprintf(&b, "- [%s](references/%s.md)\n", topic, topic)
	}
	b.WriteString("\n## Available signatures\n\nr=ID, R=[IDs], s=string, S=[strings], i=integer, b=boolean, $=state, v=scalar literal, ID or state, [=special array.\n\n")
	for _, op := range slices.Sorted(maps.Keys(signatures)) {
		fmt.Fprintf(&b, "%s(%s) ", op, signatures[op])
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// The file path is built exclusively from the bundled topic allowlist.
func Reference(topic string) (string, bool) {
	if !slices.Contains(topics, topic) {
		return "", false
	}
	data, err := authoring.ReadFile("guide/references/" + topic + ".md")
	return string(data), err == nil
}

// Validate runs the renderer's decoder, with no access to files or user state.
// Only line numbers, known catalog names and fixed hints leave the validator.
func Validate(source string) string {
	if len(source) > MaxBytes {
		return "limit: maximum block size is 32768 bytes"
	}
	var d Decoder
	var lines []int
	offset := 0
	rawLines := strings.SplitAfter(source, "\n")
	for n, line := range rawLines {
		if strings.TrimSpace(line) == "" {
			offset += len(line)
			continue
		}
		lines = append(lines, n+1)
		offset += len(line)
		// Incremental decoding consumes only the new line. The closing pass
		// below also accepts a final declaration with no newline.
		if _, err := d.Feed(source[:offset], false); err != nil {
			return syntaxHint(n + 1)
		}
	}
	p, err := d.Feed(source, true)
	if err != nil || len(p.Order) != len(lines) {
		return syntaxHint(strings.Count(source, "\n") + 1)
	}
	for i, id := range p.Order {
		if p.Errors[id] != "" {
			_, rhs, _ := strings.Cut(rawLines[lines[i]-1], "=")
			op, _, _ := strings.Cut(rhs, "(")
			op = strings.TrimSpace(op)
			if sig, ok := signatures[op]; ok {
				return fmt.Sprintf("arguments at line %d: invalid arguments; expected %s(%s). Check argument types, allowed ranges and defaults in the guide", lines[i], op, sig)
			}
			return fmt.Sprintf("operation at line %d: invalid arguments or unknown operation; use only names in the guide", lines[i])
		}
	}
	prepared, err := Prepare(*p, nil)
	if err != nil {
		return "layout: check one parent per visible node, depth <= 8 and one of each action"
	}
	snapshot := false
	for i, id := range p.Order {
		node := p.Nodes[id]
		if node.Op == "Snapshot" {
			snapshot = true
		}
		missing := false
		walk(node.A, func(v Value) {
			if v.Kind == 'r' && p.Nodes[v.S].ID == "" || v.Kind == '$' && p.Owners[v.S] == "" {
				missing = true
			}
		})
		if missing {
			return fmt.Sprintf("reference at line %d: declare each referenced node and state owner", lines[i])
		}
		if prepared.program.Errors[id] != "" {
			return fmt.Sprintf("structure at line %d: check unused IDs, cycles, control bindings, visible action targets and row counts", lines[i])
		}
	}
	if snapshot {
		return "incomplete validation: external snapshots are not loaded; test with non-sensitive Data and Record samples"
	}
	f, err := prepared.Run(State{})
	if err != nil {
		return "evaluation: reduce the number of operations and records"
	}
	for i, id := range p.Order {
		if f.Errors[id] != "" {
			return fmt.Sprintf("result at line %d: check numeric types, column names, control bindings and row counts", lines[i])
		}
	}
	if !f.Ready {
		return "unresolved reference; check state owners and node IDs"
	}
	return "valid"
}

func syntaxHint(line int) string {
	return fmt.Sprintf("syntax at line %d: start with root = Column([...]); use unique IDs, one declaration per line and no fence", line)
}
