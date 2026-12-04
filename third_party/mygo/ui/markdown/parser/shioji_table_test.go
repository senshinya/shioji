package parser

import (
	"strings"
	"testing"
)

func TestTableCodeKeepsPipeAfterTwoBackslashes(t *testing.T) {
	source := "| Path | Status |\n| --- | --- |\n| `a\\\\|b` | ok |\n"
	got := Parse(source).HTML()
	for _, cell := range []string{`<td><code>a\|b</code></td>`, "<td>ok</td>"} {
		if !strings.Contains(got, cell) {
			t.Fatalf("missing intact table cell %q in %s", cell, got)
		}
	}
}
