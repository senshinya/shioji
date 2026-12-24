package diagnostics

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	operationBearer        = regexp.MustCompile(`(?i)\b(bearer[ \t]+)[a-z0-9._~+/=-]+`)
	operationKey           = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)
	operationURL           = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)
	operationAuthorization = regexp.MustCompile(`(?i)((?:"|')?authorization(?:"|')?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\r\n]+)`)
	operationCredential    = regexp.MustCompile(`(?i)((?:"|')?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|password|(?:client[_-]?)?secret)(?:"|')?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;}]+)`)
)

// Redact removes credentials and private URL components before a diagnostic
// is persisted in an operation receipt or displayed by a client.
func Redact(text string) string {
	text = operationURL.ReplaceAllStringFunc(text, func(value string) string {
		address, err := url.Parse(value)
		if err != nil || address.Host == "" {
			return "[链接已隐藏]"
		}
		return address.Scheme + "://" + address.Host
	})
	text = operationAuthorization.ReplaceAllString(text, "${1}[已隐藏]")
	text = operationCredential.ReplaceAllString(text, "${1}[已隐藏]")
	text = operationBearer.ReplaceAllString(text, "${1}[已隐藏]")
	text = operationKey.ReplaceAllString(text, "[已隐藏]")
	return strings.TrimSpace(text)
}
