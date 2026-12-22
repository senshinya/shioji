package codex

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness/codex/wire"
	"shioji/internal/harness/modelapi"
)

var (
	usageRetrySuffix = regexp.MustCompile(`[Tt]ry again at (.+)$`)
	usageRetryDate   = regexp.MustCompile(`^([A-Z][a-z]{2} [0-9]{1,2})(?:st|nd|rd|th)(, [0-9]{4} [0-9]{1,2}:[0-9]{2} [AP]M)$`)
)

func isUsageLimit(err *wire.TurnError) bool {
	return err != nil && string(err.CodexErrorInfo) == `"usageLimitExceeded"`
}

func applyTurnError(turn *domain.Turn, err *wire.TurnError) {
	message := err.Message
	if strings.HasPrefix(message, "{") {
		if detail := modelapi.PluginErrorMessage([]byte(message)); detail != "" {
			message = detail
		}
	}
	turn.Error = boundedJSONText(message, turnErrorJSONLimit)
	turn.UsageLimit = nil
	turn.Failure = parseCodexTurnFailure(err)
	if isUsageLimit(err) {
		turn.UsageLimit = &domain.UsageLimit{ResetAt: usageResetTime(err.Message, turn.CompletedAt)}
	}
}

func parseCodexTurnFailure(err *wire.TurnError) *domain.TurnFailure {
	if err == nil {
		return nil
	}
	f := &domain.TurnFailure{
		Detail: boundedTo(strings.TrimSpace(err.AdditionalDetails), 2048),
	}
	if len(err.CodexErrorInfo) > 0 && string(err.CodexErrorInfo) != "null" {
		var tag string
		if json.Unmarshal(err.CodexErrorInfo, &tag) == nil && tag != "" {
			f.Class = codexFailureClass(tag)
			f.Code = boundedTo(tag, 128)
		} else {
			var wrapped map[string]json.RawMessage
			if json.Unmarshal(err.CodexErrorInfo, &wrapped) == nil {
				for k, v := range wrapped {
					f.Class = codexFailureClass(k)
					f.Code = boundedTo(k, 128)
					var meta struct {
						HTTPStatusCode  int    `json:"httpStatusCode"`
						VerificationURL string `json:"verificationUrl"`
						Verification    string `json:"verification_url"`
					}
					if json.Unmarshal(v, &meta) == nil {
						if meta.HTTPStatusCode > 0 {
							f.Code = strconv.Itoa(meta.HTTPStatusCode)
						}
						f.VerificationURL = boundedTo(firstNonempty(meta.VerificationURL, meta.Verification), 1024)
					}
					break
				}
			}
		}
	}
	if f.Class == "" && f.Code == "" && f.Detail == "" && f.VerificationURL == "" {
		return nil
	}
	return f
}

func codexFailureClass(tag string) string {
	switch tag {
	case "usageLimitExceeded":
		return "quota_exhausted"
	case "contextWindowExceeded":
		return "context_window"
	case "unauthorized", "authenticationError":
		return "auth"
	case "httpConnectionFailed", "connectionFailed":
		return "network"
	case "validationRequired":
		return "validation_required"
	default:
		return "error"
	}
}

// Codex renders the retry suffix in the execution device's local time. A
// time-only suffix refers to the local date of that failure, never today
// on the controlling client or the next matching clock time.
func usageResetTime(message string, completed *time.Time) *time.Time {
	match := usageRetrySuffix.FindStringSubmatch(strings.TrimSpace(message))
	if match == nil {
		return nil
	}
	value := strings.TrimSuffix(match[1], ".")
	layout := "Jan 2, 2006 3:04 PM"
	if parts := usageRetryDate.FindStringSubmatch(value); parts != nil {
		value = parts[1] + parts[2]
	} else {
		if completed == nil || completed.IsZero() {
			return nil
		}
		layout = "2006-01-02 3:04 PM"
		value = completed.In(time.Local).Format("2006-01-02") + " " + value
	}
	reset, err := time.ParseInLocation(layout, value, time.Local)
	if err != nil || completed != nil && !reset.After(*completed) {
		return nil
	}
	utc := reset.UTC()
	return &utc
}
