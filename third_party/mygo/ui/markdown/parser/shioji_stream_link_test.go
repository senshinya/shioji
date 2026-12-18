package parser

import (
	"strings"
	"testing"
)

func TestStreamingLinkShowsOnlyLabelUntilDestinationCloses(t *testing.T) {
	const table = "| A | B | C |\n|---|---|---|\n"
	for _, tc := range []struct{ prefix, tail, dest string }{
		{"", "https://example.test/a(b)/c?q=文档", "https://example.test/a(b)/c?q=文档"},
		{"- ", " https://example.test/a", "https://example.test/a"},
		{"", "<https://example.test/a b>", "https://example.test/a b"},
		{"", "https://example.test/a \"打开报告\"", "https://example.test/a"},
		{"", "/Users/guest/a.go#L3 'file'", "/Users/guest/a.go#L3"},
		{"", "https://example.test/a (read more)", "https://example.test/a"},
		{"", "\n  https://example.test/a", "https://example.test/a"},
		{table + "| ", "https://example.test/a", "https://example.test/a"},
		{table + "| ok | ", "https://example.test/b", "https://example.test/b"},
		{table + "| ok | ok | ", "https://example.test/c", "https://example.test/c"},
	} {
		t.Run(tc.prefix+tc.tail, func(t *testing.T) {
			d := New(Default)
			d.SetStreaming(true)
			d.Set(tc.prefix + "[报告](")
			check := func(pending bool) {
				t.Helper()
				for i := 1; i < d.Len(); i++ {
					in := d.Inlines(i)
					if !strings.Contains(PlainText(in), "报告") {
						continue
					}
					wantDest := tc.dest
					if pending {
						wantDest = ""
					}
					end := len(strings.TrimRight(d.Source(), " \t\n"))
					if PlainText(in) != "报告" || in[0].Kind != Link ||
						in[0].Pending != pending || in[0].Dest != wantDest || in[0].End != end {
						t.Fatalf("source %q: unexpected inlines %+v", d.Source(), in)
					}
					return
				}
				t.Fatalf("label missing in %q", d.Source())
			}
			check(true)
			for _, r := range tc.tail {
				d.Append(string(r))
				check(true)
			}
			d.Append(")")
			check(false)
			d.SetStreaming(false)
			check(false)
		})
	}
}

func TestStreamingLinkDoesNotSwallowLiteralText(t *testing.T) {
	for _, s := range []string{
		"[报告](https://example.test/a",
		"前缀 [说明](not a valid URL",
		"示例 `[x](https://example.test`",
		"\\[x](https://example.test",
		"[报告](<url> \"title",
		"![img](https://example.test/a",
		"<https://example.test",
		"https://",
	} {
		d := New(Default)
		d.SetStreaming(true)
		d.Set(s)
		for i := 1; i < d.Len(); i++ {
			d.Inlines(i)
		}
		d.SetStreaming(false)
		if got, want := d.HTML(), Parse(s).HTML(); got != want {
			t.Errorf("%q: got %q, want %q", s, got, want)
		}
	}
}

func TestStreamAutolinkRecognizedAtPrefix(t *testing.T) {
	const url = "https://example.test/p?q=1"
	for _, tc := range []struct{ left, right string }{{"", " "}, {"", "。"}, {"", ""}, {"<", ">"}} {
		d := New(Default)
		d.SetStreaming(true)
		d.Set(tc.left + "https://")
		check := func() {
			t.Helper()
			in := d.Inlines(1)
			if len(in) < 2 || in[0].Kind != Link || !in[0].Auto || !in[0].Pending || in[0].Dest != "" || PlainText(in) != strings.TrimPrefix(d.Source(), tc.left) {
				t.Fatalf("prefix %q: %+v", d.Source(), in)
			}
		}
		check()
		for _, r := range strings.TrimPrefix(url, "https://") {
			d.Append(string(r))
			check()
		}
		if tc.right == "" {
			d.SetStreaming(false)
		} else {
			d.Append(tc.right)
		}
		if in := d.Inlines(1); len(in) < 2 || in[0].Pending || in[0].Dest != url {
			t.Fatalf("terminated %q: %+v", d.Source(), in)
		}
	}
}

func TestStreamLinkHonorsInlineContext(t *testing.T) {
	for _, src := range []string{
		"[报告] ",
		"[报告](wrong extra",
		"`[链接](https://example.test`",
		"\\[链接](https://example.test",
		"[链接][id]\n\n[id]: https://example.test",
		"![图](https://example.test)",
	} {
		d := New(Default)
		d.SetStreaming(true)
		d.Set(src)
		if got, want := d.HTML(), Parse(src).HTML(); got != want {
			t.Errorf("%q: got %q, want %q", src, got, want)
		}
	}
	for _, src := range []string{
		"**[报告](https://example.test \"提示\"",
		"[**报告**](https://example.test",
		"[报告](https://example.test/a\\)",
		"[`报告`](https://example.test",
	} {
		d := New(Default)
		d.SetStreaming(true)
		d.Set(src)
		if in := d.Inlines(1); PlainText(in) != "报告" {
			t.Errorf("%q: %+v", src, in)
		}
	}
}
