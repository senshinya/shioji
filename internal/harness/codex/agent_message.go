package codex

import (
	"encoding/json"
	"strings"
	"unicode"

	"shioji/internal/domain"
	"shioji/internal/harness/codex/wire"
)

const browserCompleteDirectivePrefix = "::browser-complete{"

type agentMessageStream struct {
	raw          strings.Builder
	clipped      bool
	hasColon     bool
	lastWasClean bool
}

func messagePhase(source wire.Item) string {
	var phase string
	if raw := source.Fields["phase"]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &phase)
	}
	return phase
}

func sanitizeAgentMessageText(text, phase string, final bool) string {
	if phase == "final_answer" {
		return text
	}
	return sanitizeAgentMessage(text, final)
}

func (n *Normalizer) startAgentStream(key, initial string) {
	if n.agentStreams == nil {
		n.agentStreams = map[string]*agentMessageStream{}
	}
	b := bounded(initial)
	s := &agentMessageStream{
		clipped:      len(b) != len(initial),
		hasColon:     strings.ContainsRune(b, ':'),
		lastWasClean: !strings.ContainsRune(b, ':'),
	}
	s.raw.WriteString(b)
	n.agentStreams[key] = s
}

func (n *Normalizer) clearAgentStreamsWithPrefix(prefix string) {
	for key := range n.agentStreams {
		if strings.HasPrefix(key, prefix) {
			delete(n.agentStreams, key)
		}
	}
}

func (n *Normalizer) appendAgentDelta(key string, item *domain.Item, delta string) bool {
	stream := n.agentStreams[key]
	if stream == nil {
		item.Text = bounded(item.Text + delta)
		return true
	}
	if delta == "" {
		return false
	}
	if stream.clipped {
		return false
	}
	if stream.raw.Len()+len(delta) > 128<<10 {
		combined := bounded(stream.raw.String() + delta)
		stream.raw.Reset()
		stream.raw.WriteString(combined)
		stream.clipped = true
		stream.hasColon = strings.ContainsRune(combined, ':')
	} else {
		stream.raw.WriteString(delta)
		if !stream.hasColon && strings.ContainsRune(delta, ':') {
			stream.hasColon = true
		}
	}
	if !stream.hasColon {
		item.Text = stream.raw.String()
		return true
	}
	// If the stream previously had no directive modifications and the incoming
	// delta introduces neither a directive colon nor a newline that could change
	// line boundaries, we only need a full scan when the trailing line starts
	// with a potential directive prefix.
	raw := stream.raw.String()
	if stream.lastWasClean && !strings.ContainsAny(delta, ":\r\n") {
		lastNL := strings.LastIndexByte(raw, '\n')
		tail := raw[lastNL+1:]
		if !isBrowserCompletePrefix(tail) {
			item.Text = raw
			return true
		}
	}
	next := sanitizeAgentMessage(raw, false)
	stream.lastWasClean = next == raw
	if next == item.Text {
		return false
	}
	item.Text = next
	return true
}

// sanitizeAgentMessage strips standalone unfenced ::browser-complete{...}
// directives emitted by Codex's unified-computer-use plugin. While streaming
// (final == false), an incomplete trailing line that still matches a directive
// prefix is held back so raw directive tokens do not flash in the transcript.
func sanitizeAgentMessage(raw string, final bool) string {
	if raw == "" {
		return ""
	}
	if final && !strings.Contains(raw, browserCompleteDirectivePrefix) {
		return raw
	}
	if !final && !strings.ContainsRune(raw, ':') {
		return raw
	}

	type lineEntry struct {
		raw      string
		content  string
		blank    bool
		suppressed bool
	}
	var entries []lineEntry
	var fenceChar byte
	fenceLen := 0
	modified := false

	for pos := 0; pos < len(raw); {
		nl := strings.IndexByte(raw[pos:], '\n')
		var seg, content string
		hasNewline := nl >= 0
		if hasNewline {
			seg = raw[pos : pos+nl+1]
			content = raw[pos : pos+nl]
			if strings.HasSuffix(content, "\r") {
				content = content[:len(content)-1]
			}
			pos += nl + 1
		} else {
			seg = raw[pos:]
			content = seg
			pos = len(raw)
		}
		isLast := pos == len(raw)

		if fenceChar != 0 {
			entries = append(entries, lineEntry{raw: seg, content: content, blank: strings.TrimSpace(content) == ""})
			if (final || hasNewline) && isClosingFence(content, fenceChar, fenceLen) {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}

		if ch, length, ok := openingFence(content); ok {
			fenceChar, fenceLen = ch, length
			entries = append(entries, lineEntry{raw: seg, content: content})
			continue
		}

		if domain.BrowserCompleteDirective(content) {
			entries = append(entries, lineEntry{suppressed: true})
			modified = true
			continue
		}
		if !final && isLast && !hasNewline && isBrowserCompletePrefix(content) {
			entries = append(entries, lineEntry{suppressed: true})
			modified = true
			continue
		}

		entries = append(entries, lineEntry{raw: seg, content: content, blank: strings.TrimSpace(content) == ""})
	}

	if !modified {
		return raw
	}

	var b strings.Builder
	b.Grow(len(raw))
	emittedAny := false
	gapHadSuppressed := false
	var pendingBlanks []string

	for _, e := range entries {
		if e.suppressed {
			gapHadSuppressed = true
			continue
		}
		if e.blank {
			pendingBlanks = append(pendingBlanks, e.raw)
			continue
		}
		if emittedAny {
			if gapHadSuppressed && len(pendingBlanks) > 1 {
				b.WriteString(pendingBlanks[0])
			} else {
				for _, blank := range pendingBlanks {
					b.WriteString(blank)
				}
			}
		} else if !gapHadSuppressed {
			for _, blank := range pendingBlanks {
				b.WriteString(blank)
			}
		}
		pendingBlanks = pendingBlanks[:0]
		gapHadSuppressed = false
		emittedAny = true
		b.WriteString(e.raw)
	}

	if !emittedAny {
		return ""
	}
	if !gapHadSuppressed {
		for _, blank := range pendingBlanks {
			b.WriteString(blank)
		}
		return b.String()
	}
	// A trailing directive was removed or held; drop separator newlines added
	// only to separate that directive from preceding text.
	return strings.TrimRight(b.String(), "\r\n")
}

func isBrowserCompletePrefix(line string) bool {
	trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
	if trimmed == "" {
		return false
	}
	if len(trimmed) < len(browserCompleteDirectivePrefix) {
		return strings.HasPrefix(browserCompleteDirectivePrefix, trimmed)
	}
	if !strings.HasPrefix(trimmed, browserCompleteDirectivePrefix) {
		return false
	}
	rest := trimmed[len(browserCompleteDirectivePrefix):]
	var quote byte
	escaped := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c == '\n' || c == '\r' {
			return false
		}
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '}' {
			return strings.TrimSpace(rest[i+1:]) == ""
		}
	}
	return true
}

func openingFence(line string) (byte, int, bool) {
	trimmed := trimUpToThreeSpaces(line)
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	ch := trimmed[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.IndexByte(trimmed[n:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, n, true
}

func isClosingFence(line string, ch byte, minLen int) bool {
	trimmed := trimUpToThreeSpaces(line)
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.Trim(trimmed[n:], " \t") == ""
}

func trimUpToThreeSpaces(line string) string {
	spaces := 0
	for spaces < 3 && spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	return line[spaces:]
}
