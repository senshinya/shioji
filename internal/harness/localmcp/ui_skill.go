package localmcp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/intelligentui"
)

// Publish a single immutable in-process bundle. A model-supplied URI is only
// ever looked up in this table, never resolved against disk or the network.
var uiResources, uiManifest, uiTexts = buildUISkill()

func buildUISkill() ([]map[string]any, map[string]any, map[string]string) {
	texts := map[string]string{}
	var resources, files []map[string]any
	add := func(uri, name, text string) {
		texts[uri] = text
		resource := map[string]any{"name": name, "uri": uri, "mimeType": "text/markdown", "size": len(text)}
		if uri == intelligentui.SkillURI {
			resource["description"] = intelligentui.SkillDescription
		}
		resources = append(resources, resource)
		files = append(files, map[string]any{"uri": uri, "digest": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text))), "size": len(text)})
	}
	add(intelligentui.SkillURI, intelligentui.SkillName, intelligentui.Guide())
	base := strings.TrimSuffix(intelligentui.SkillURI, "SKILL.md")
	for _, topic := range intelligentui.GuideTopics() {
		text, ok := intelligentui.Reference(topic)
		if !ok {
			panic("missing embedded UI reference: " + topic)
		}
		path := "references/" + topic + ".md"
		add(base+path, path, text)
	}
	return resources, map[string]any{
		"uri":         intelligentui.SkillURI,
		"frontmatter": map[string]string{"name": intelligentui.SkillName, "description": intelligentui.SkillDescription},
		"resources":   files,
	}, texts
}

func serveUISkill(w http.ResponseWriter, id json.RawMessage, method string, params json.RawMessage) {
	var q struct {
		URI    string
		Cursor *string
	}
	if (len(params) != 0 && json.Unmarshal(params, &q) != nil) || q.Cursor != nil {
		writeRPCError(w, id, -32602, "invalid resource parameters")
		return
	}
	result := map[string]any{"resultType": "complete", "ttlMs": 300000, "cacheScope": "public"}
	switch method {
	case "skills/list":
		result["skills"] = []map[string]any{uiManifest}
	case "skills/get":
		if q.URI != intelligentui.SkillURI {
			writeRPCError(w, id, -32602, "unknown skill")
			return
		}
		result["skill"] = uiManifest
	case "resources/list":
		result["resources"] = uiResources
	case "resources/templates/list":
		result["resourceTemplates"] = []any{}
	case "resources/read":
		text, ok := uiTexts[q.URI]
		if !ok {
			writeRPCError(w, id, -32002, "unknown resource")
			return
		}
		result["contents"] = []map[string]string{{"uri": q.URI, "mimeType": "text/markdown", "text": text}}
	}
	writeRPCResult(w, id, result)
}

// Only fixed application-authored text can enter a privileged context.
func UIFeedback(issue domain.PresentationIssue) string {
	var help string
	switch issue {
	case domain.PresentationSyntax:
		help = "Check the v1 fence, operation signatures and complete declarations."
	case domain.PresentationReference:
		help = "Resolve missing, cyclic or unused declarations."
	case domain.PresentationLayout:
		help = "Check root layout, unique child positions, depth and size limits."
	case domain.PresentationData:
		help = "Check types, data columns, row counts and attachment availability in the current turn."
	default:
		return ""
	}
	return "Shioji renderer: the previous answer had an incomplete UI. " + help + " Apply only if relevant to this request. Do not retry actions or start a new turn."
}
