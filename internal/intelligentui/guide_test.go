package intelligentui

import (
	"strings"
	"testing"
)

func TestGuideExamples(t *testing.T) {
	for _, topic := range append([]string{""}, GuideTopics()...) {
		text := Guide()
		if topic != "" {
			var ok bool
			text, ok = Reference(topic)
			if !ok || text == "" || !strings.Contains(Guide(), "references/"+topic+".md") {
				t.Fatal("missing reference", topic)
			}
		}
		examples := strings.Split(text, "```shioji-ui v1\n")[1:]
		if len(examples) == 0 && topic != "streaming" {
			t.Fatal("missing example", topic)
		}
		for _, example := range examples {
			source, _, closed := strings.Cut(example, "```")
			if got := Validate(source); !closed || got != "valid" {
				t.Errorf("%s: %s\n%s", topic, got, source)
				continue
			}
			var d Decoder
			var prefix string
			for i, line := range strings.SplitAfter(source, "\n") {
				prefix += line
				p, err := d.Feed(prefix, false)
				if err != nil {
					t.Fatal(topic, i, err)
				}
				if _, err := Evaluate(*p, State{}, nil); err != nil {
					t.Fatalf("%s line %d: %v", topic, i, err)
				}
			}
		}
	}
}

func TestGuideRepairHints(t *testing.T) {
	for source, want := range map[string]string{
		"bad = Text(\"private\")":                                      "syntax at line 1",
		"root = Column([a])\n\na = Stat(\"private\", 1)":               "line 3: invalid arguments; expected Stat(svs)",
		"root = Column([a])\na = private(42)":                          "operation at line 2",
		"root = Column([private])":                                     "reference at line 1",
		"root = Column([a])\na = Stat(\"private\", $absent, \"GB\")":   "reference at line 2",
		"root = Column([a])\na = Stat(\"private\", \"wrong\", \"GB\")": "result at line 2",
		fixture(t, "build.ui"):                                         "external snapshots",
	} {
		if hint := Validate(source); !strings.Contains(hint, want) || strings.Contains(hint, "private") {
			t.Errorf("want %q got %q", want, hint)
		}
	}
}
