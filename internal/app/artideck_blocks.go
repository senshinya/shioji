package app

import (
	"regexp"
	"strings"

	"shioji/internal/protocol"
)

// ArtideckReplyBlock represents an ordered segment of an assistant reply when
// standalone Artideck link lines are promoted in-place to inline cards.
type ArtideckReplyBlock struct {
	Markdown    string
	Link        *ArtideckLinkMatch
	RawLine     string
	StartOffset int // Byte offset of this segment in the original reply text.
}

var (
	standaloneMDLinkPattern = regexp.MustCompile(`^\[([^\]]+)\]\((https?://[^\s)]+)\)$`)
	inlineMDLinkPattern     = regexp.MustCompile(`(!?)\[([^\]]+)\]\((https?://[^\s)]+)\)`)
	inlineURLScanPattern    = regexp.MustCompile(`https?://[^\s<>)\]"']+`)
)

// SplitArtideckReply splits an assistant reply into ordered Markdown segments
// and in-place standalone Artideck card blocks in O(N) time with zero I/O.
//
// A standalone Artideck link line is promoted only once it is complete (ended
// by a newline while streaming, or when final is true), so partial URLs during
// streaming never flicker or block subsequent text. Mid-sentence Artideck links
// remain inline in Markdown and are returned in trailingInline when final.
func SplitArtideckReply(text string, final bool, status protocol.ArtideckStatus) (blocks []ArtideckReplyBlock, trailingInline []ArtideckLinkMatch) {
	if text == "" {
		return nil, nil
	}
	lines := strings.Split(text, "\n")
	var (
		fenceChar   byte
		fenceLen    int
		mdBuf       []string
		mdStart     = -1
		offset      = 0
		seen        = map[string]bool{}
	)

	flushMD := func() {
		if len(mdBuf) == 0 {
			mdStart = -1
			return
		}
		joined := strings.Trim(strings.Join(mdBuf, "\n"), "\n")
		start := mdStart
		mdBuf = mdBuf[:0]
		mdStart = -1
		if strings.TrimSpace(joined) != "" {
			if start < 0 {
				start = 0
			}
			blocks = append(blocks, ArtideckReplyBlock{Markdown: joined, StartOffset: start})
		}
	}

	for i, line := range lines {
		lineOffset := offset
		offset += len(line) + 1

		indentedCode := isIndentedCodeLine(line)
		trimmed := strings.TrimSpace(line)

		if !indentedCode {
			if nextChar, nextLen, handled := updateCodeFence(trimmed, fenceChar, fenceLen); handled {
				fenceChar, fenceLen = nextChar, nextLen
				if mdStart < 0 && strings.TrimSpace(line) != "" {
					mdStart = lineOffset
				}
				mdBuf = append(mdBuf, line)
				continue
			}
		}

		isLastLine := i == len(lines)-1
		lineComplete := !isLastLine || final
		if fenceLen == 0 && !indentedCode && lineComplete {
			if m, ok := matchStandaloneArtideckLine(trimmed, status); ok {
				dedupeKey := ArtideckLinkKey(m)
				if !seen[dedupeKey] {
					seen[dedupeKey] = true
					flushMD()
					mc := m
					blocks = append(blocks, ArtideckReplyBlock{Link: &mc, RawLine: trimmed, StartOffset: lineOffset})
					continue
				}
			}
		}
		if mdStart < 0 && strings.TrimSpace(line) != "" {
			mdStart = lineOffset
		}
		mdBuf = append(mdBuf, line)
	}
	flushMD()

	// Collect any mid-sentence Artideck links not already shown as in-place blocks,
	// skipping fenced/indented code, inline code spans, and image destinations.
	if final {
		for _, blk := range blocks {
			if blk.Markdown == "" {
				continue
			}
			var fChar byte
			var fLen int
			for _, line := range strings.Split(blk.Markdown, "\n") {
				if isIndentedCodeLine(line) {
					continue
				}
				trimmed := strings.TrimSpace(line)
				if nextChar, nextLen, handled := updateCodeFence(trimmed, fChar, fLen); handled {
					fChar, fLen = nextChar, nextLen
					continue
				}
				if fLen > 0 {
					continue
				}
				scanLine := stripInlineCodeSpans(line)
				// First extract Markdown links `[label](url)` (and mask image links `![alt](url)`).
				scanLine = inlineMDLinkPattern.ReplaceAllStringFunc(scanLine, func(full string) string {
					sm := inlineMDLinkPattern.FindStringSubmatch(full)
					if len(sm) != 4 {
						return " "
					}
					if sm[1] == "!" {
						// Image destination, not a clickable Artideck card.
						return " "
					}
					if m, ok := MatchArtideckLink(sm[3], status); ok {
						m.Label = cleanArtideckLinkLabel(sm[2], m.DisplayURL)
						dedupeKey := ArtideckLinkKey(m)
						if !seen[dedupeKey] {
							seen[dedupeKey] = true
							trailingInline = append(trailingInline, m)
						}
					}
					return " "
				})
				for _, raw := range inlineURLScanPattern.FindAllString(scanLine, 8) {
					raw = strings.TrimRight(raw, ".,;:!?。，；：")
					m, ok := MatchArtideckLink(raw, status)
					if !ok {
						continue
					}
					dedupeKey := ArtideckLinkKey(m)
					if seen[dedupeKey] {
						continue
					}
					seen[dedupeKey] = true
					trailingInline = append(trailingInline, m)
				}
			}
		}
	}
	return blocks, trailingInline
}

func isIndentedCodeLine(line string) bool {
	return strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")
}

func updateCodeFence(trimmed string, curChar byte, curLen int) (byte, int, bool) {
	if len(trimmed) < 3 {
		return curChar, curLen, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return curChar, curLen, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return curChar, curLen, false
	}
	rest := trimmed[n:]
	if curLen == 0 {
		// Opening backtick fence cannot contain backticks in its info string.
		if ch == '`' && strings.ContainsRune(rest, '`') {
			return curChar, curLen, false
		}
		return ch, n, true
	}
	if ch == curChar && n >= curLen && strings.TrimSpace(rest) == "" {
		return 0, 0, true
	}
	return curChar, curLen, false
}

func stripInlineCodeSpans(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var out strings.Builder
	out.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			out.WriteByte(line[i])
			i++
			continue
		}
		ticks := 0
		for i+ticks < len(line) && line[i+ticks] == '`' {
			ticks++
		}
		marker := line[i : i+ticks]
		rest := line[i+ticks:]
		closeIdx := strings.Index(rest, marker)
		if closeIdx < 0 {
			out.WriteString(marker)
			i += ticks
			continue
		}
		out.WriteByte(' ')
		i += ticks + closeIdx + ticks
	}
	return out.String()
}

func cleanArtideckLinkLabel(label, displayURL string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return ""
	}
	if strings.HasPrefix(label, "http://") || strings.HasPrefix(label, "https://") || label == displayURL {
		return ""
	}
	return label
}

func matchStandaloneArtideckLine(trimmed string, status protocol.ArtideckStatus) (ArtideckLinkMatch, bool) {
	if trimmed == "" || strings.ContainsAny(trimmed, " \t") {
		// Allow markdown link `[title](url)` where title may contain spaces.
		if sm := standaloneMDLinkPattern.FindStringSubmatch(trimmed); len(sm) == 3 {
			m, ok := MatchArtideckLink(sm[2], status)
			if ok {
				m.Label = cleanArtideckLinkLabel(sm[1], m.DisplayURL)
			}
			return m, ok
		}
		return ArtideckLinkMatch{}, false
	}
	candidate := trimmed
	label := ""
	if strings.HasPrefix(candidate, "<") && strings.HasSuffix(candidate, ">") && len(candidate) > 2 {
		candidate = candidate[1 : len(candidate)-1]
	} else if sm := standaloneMDLinkPattern.FindStringSubmatch(candidate); len(sm) == 3 {
		label = sm[1]
		candidate = sm[2]
	}
	m, ok := MatchArtideckLink(candidate, status)
	if ok && label != "" {
		m.Label = cleanArtideckLinkLabel(label, m.DisplayURL)
	}
	return m, ok
}
