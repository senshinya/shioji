package plugins

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Plugin diagnostics are untrusted display text, including those returned by
// provider APIs. Only a bounded message and optional remediation are public.
type diagnostic struct {
	Message string
	Hint    string
}

type invocationError struct {
	status     int
	retryAfter string
	message    string
}

func (e *invocationError) Error() string { return e.message }

var (
	secretName  = regexp.MustCompile(`(?i)(?:key|token|jwt|secret|password|credential|cookie|authorization)`)
	secretField = regexp.MustCompile(`(?i)\b(?:[a-z0-9]+_)*(?:authorization|(?:set-)?cookie|(?:x-)?(?:api[-_]?key|jwt[-_]?token)|(?:access[-_]?|refresh[-_]?|id[-_]?)?token|jwt|password|credential|(?:client[-_]?)?secret|private[-_]?key|key)["']?\s*[:=].*`)
	secretToken = regexp.MustCompile(`(?i)(?:\b(?:bearer|basic)\s+\S+|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*|sk-[A-Za-z0-9_-]{8,}|--(?:api-key|token|password|secret)\s+.*)`)
	displayURL  = regexp.MustCompile(`(?i)https?://[^\s<>"'\x60]+`)
)

func (m *Manager) displayText(text string) string {
	if text == "" || len(text) > 8192 {
		return ""
	}
	// Drop stack frames, multiline logs, terminal control sequences and raw payloads.
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	text, _, _ = strings.Cut(text, "\r")
	if strings.HasPrefix(text, "at ") || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "<") ||
		strings.Contains(text, "-----BEGIN ") || strings.ContainsRune(text, '\x1b') || strings.Contains(text, "is not valid JSON") {
		return ""
	}
	for _, entry := range m.env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && len(value) >= 4 && secretName.MatchString(name) {
			text = strings.ReplaceAll(text, value, "[已隐藏]")
		}
	}
	text = displayURL.ReplaceAllStringFunc(text, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "[链接已隐藏]"
		}
		u.User = nil
		u.RawQuery, u.Fragment = "", ""
		u.ForceQuery = false
		return u.String()
	})
	text = secretField.ReplaceAllString(text, "[已隐藏]")
	text = secretToken.ReplaceAllString(text, "[已隐藏]")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
	text = strings.TrimSpace(text)
	if text == "[已隐藏]" {
		return ""
	}
	if runes := []rune(text); len(runes) > 512 {
		return string(runes[:511]) + "…"
	}
	return text
}

func (m *Manager) diagnosticText(d diagnostic, fallback string) string {
	message, hint := m.displayText(d.Message), m.displayText(d.Hint)
	if message == "" {
		message = hint
	}
	if message == "" {
		return fallback
	}
	if hint != "" && hint != message {
		return message + " · " + hint
	}
	return message
}
