package app

import (
	"regexp"
	"strings"

	"shioji/internal/protocol"
)

// ArtideckReplyBlock represents an ordered segment of an assistant reply when
// standalone Artideck link lines are promoted in-place to inline cards.
type ArtideckReplyBlock struct {
	Markdown string
	Link     *ArtideckLinkMatch
	RawLine  string
}

var (
	standaloneMDLinkPattern = regexp.MustCompile(`^\[([^\]]+)\]\((https?://[^\s)]+)\)$`)
	inlineURLScanPattern    = regexp.MustCompile(`https?://[^\s<>)\]"']+`)
)

// SplitArtideckReply splits an assistant reply into ordered Markdown segments
// and in-place standalone Artideck card blocks in O(N) time with zero I/O.
//
// A standalone Artideck link line is promoted only once it is complete (ended
// by a newline while streaming, or when final is true), so partial URLs during
// streaming never flicker or block subsequent text. Mid-sentence Artideck links
// remain inline in Markdown and are returned in trailingInline for optional
// summary cards at the end of the reply.
func SplitArtideckReply(text string, final bool, status protocol.ArtideckStatus) (blocks []ArtideckReplyBlock, trailingInline []ArtideckLinkMatch) {
	if text == "" {
		return nil, nil
	}
	lines := strings.Split(text, "\n")
	inFence := false
	var mdBuf []string
	seen := map[string]bool{}

	flushMD := func() {
		joined := strings.Trim(strings.Join(mdBuf, "\n"), "\n")
		mdBuf = mdBuf[:0]
		if strings.TrimSpace(joined) != "" {
			blocks = append(blocks, ArtideckReplyBlock{Markdown: joined})
		}
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			mdBuf = append(mdBuf, line)
			continue
		}
		isLastLine := i == len(lines)-1
		lineComplete := !isLastLine || final
		if !inFence && lineComplete {
			if m, ok := matchStandaloneArtideckLine(trimmed, status); ok {
				dedupeKey := m.Kind + ":" + m.ArtifactID
				if !seen[dedupeKey] {
					seen[dedupeKey] = true
					flushMD()
					mc := m
					blocks = append(blocks, ArtideckReplyBlock{Link: &mc, RawLine: trimmed})
					continue
				}
			}
		}
		mdBuf = append(mdBuf, line)
	}
	flushMD()

	// Collect any mid-sentence Artideck links not already shown as in-place blocks,
	// skipping fenced code blocks so code examples never become clickable cards.
	if final {
		for _, blk := range blocks {
			if blk.Markdown == "" {
				continue
			}
			fence := false
			for _, line := range strings.Split(blk.Markdown, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
					fence = !fence
					continue
				}
				if fence {
					continue
				}
				for _, raw := range inlineURLScanPattern.FindAllString(line, 8) {
					raw = strings.TrimRight(raw, ".,;:!?。，；：")
					m, ok := MatchArtideckLink(raw, status)
					if !ok {
						continue
					}
					dedupeKey := m.Kind + ":" + m.ArtifactID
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

func matchStandaloneArtideckLine(trimmed string, status protocol.ArtideckStatus) (ArtideckLinkMatch, bool) {
	if trimmed == "" || strings.ContainsAny(trimmed, " \t") {
		// Allow markdown link `[title](url)` where title may contain spaces.
		if sm := standaloneMDLinkPattern.FindStringSubmatch(trimmed); len(sm) == 3 {
			return MatchArtideckLink(sm[2], status)
		}
		return ArtideckLinkMatch{}, false
	}
	candidate := trimmed
	if strings.HasPrefix(candidate, "<") && strings.HasSuffix(candidate, ">") && len(candidate) > 2 {
		candidate = candidate[1 : len(candidate)-1]
	} else if sm := standaloneMDLinkPattern.FindStringSubmatch(candidate); len(sm) == 3 {
		candidate = sm[2]
	}
	return MatchArtideckLink(candidate, status)
}
