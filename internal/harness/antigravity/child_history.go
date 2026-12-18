package antigravity

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"shioji/internal/domain"
)

// The regular AGY log contains the public conversation, unlike transcript_full.
// All paths are derived from the checked roster, never from tool result URIs.
type childStep struct {
	Index                                         *int `json:"step_index"`
	Type, Status, Content, Error, Thinking, Model string
	Calls                                         []struct {
		Name string
		Args json.RawMessage
	} `json:"tool_calls"`
}

func readChildHistory(brain *os.Root, obs *childObservation, budget int64) int64 {
	root := brainSession(brain, obs.id)
	if root == nil {
		return 0
	}
	defer root.Close()
	const path = "logs/transcript.jsonl"
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || budget <= 0 {
		return 0
	}
	f, err := root.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return 0
	}
	size := min(actual.Size(), budget, 4<<20)
	offset := actual.Size() - size
	raw, err := io.ReadAll(io.NewSectionReader(f, offset, size))
	if err != nil {
		return 0
	}
	read := int64(len(raw))
	if offset > 0 {
		_, raw, _ = bytes.Cut(raw, []byte{'\n'})
	}
	// Bound event fanout while retaining the newest steps on every scan.
	truncated := offset > 0
	for i, lines := len(raw)-2, 0; i >= 0; i-- {
		if raw[i] == '\n' {
			lines++
			if lines == 1024 {
				raw = raw[i+1:]
				truncated = true
				break
			}
		}
	}
	if truncated {
		obs.items = append(obs.items, domain.Item{ID: "prefix", Kind: "activity", Presentation: "context", Name: "较早的子任务记录已截断", Truncated: true, Final: true, Status: "completed"})
	}
	obs.parseHistory(raw)
	return read
}

func childMessageText(s string) string {
	if at := strings.Index(s, "<SYSTEM_MESSAGE>\n[Message]"); at >= 0 {
		s = s[at+len("<SYSTEM_MESSAGE>\n"):]
	}
	if !strings.HasPrefix(strings.TrimSpace(s), "[Message]") {
		return ""
	}
	header, body, ok := strings.Cut(s, " content=")
	if !ok || strings.Contains(header, " sender=system ") {
		return ""
	}
	body, _, _ = strings.Cut(body, "</SYSTEM_MESSAGE>")
	return strings.TrimSpace(body)
}

func (o *childObservation) parseHistory(raw []byte) {
	// AGY rewrites the last step while streaming. The step index, not its
	// position in a partial file, identifies every item across repeated scans.
	var pending []int
	for line := range bytes.Lines(raw) {
		var s childStep
		if json.Unmarshal(line, &s) != nil || s.Index == nil || *s.Index < 0 {
			pending = nil
			continue
		}
		if s.Type == "CHECKPOINT" {
			continue
		}
		prefix := fmt.Sprintf("step:%d:", *s.Index)
		state := "completed"
		switch s.Status {
		case "RUNNING", "PENDING", "IN_PROGRESS":
			state = "running"
		case "FAILED", "ERROR":
			state = "failed"
		case "CANCELLED", "CANCELED":
			state = "interrupted"
		}
		if state == "running" && (o.state == "completed" || o.state == "stopped") {
			state = "unknown"
		}
		add := func(key, kind, presentation, title, text string) {
			text = strings.TrimSpace(text)
			if text == "" {
				return
			}
			content := clip(text, 24<<10)
			o.items = append(o.items, domain.Item{ID: prefix + key, Kind: kind, Presentation: presentation, Name: title, Text: content, Truncated: len(content) < len(text), Status: state, Final: state != "running"})
		}
		switch s.Type {
		case "SYSTEM_MESSAGE":
			pending = nil
			if text := childMessageText(s.Content); len(o.items) > 0 || text != strings.TrimSpace(o.brief) {
				add("user", "user", "", "", text)
			}
		case "USER_INPUT":
			pending = nil
			text := s.Content
			if _, body, ok := strings.Cut(text, "<USER_REQUEST>"); ok {
				text, _, _ = strings.Cut(body, "</USER_REQUEST>")
			}
			if len(o.items) > 0 || strings.TrimSpace(text) != strings.TrimSpace(o.brief) {
				add("input", "user", "", "", text)
			}
		case "PLANNER_RESPONSE":
			pending = nil
			if s.Model != "" {
				o.model = clip(s.Model, 128)
			}
			add("thinking", "activity", "reasoning", "思考摘要", s.Thinking)
			add("assistant", "assistant", "", "", s.Content)
			for i, call := range s.Calls {
				if i >= 128 {
					o.items[len(o.items)-1].Truncated = true
					break
				}
				item := domain.Item{ID: fmt.Sprintf("%stool:%d", prefix, i), Kind: "tool", Name: clip(call.Name, 256), Status: "running"}
				switch call.Name {
				case "run_command", "bash", "shell":
					item.Presentation = "command"
				case "view_file", "read_file", "list_dir":
					item.Presentation = "file-read"
				case "write_to_file", "replace_file_content", "multi_replace_file_content":
					item.Presentation = "file-edit"
				case "grep_search", "find_by_name":
					item.Presentation = "search"
				case "search_web", "read_url_content":
					item.Presentation = "web"
				}
				if len(call.Args) > 0 {
					args := clip(string(call.Args), 8<<10)
					item.Parts = []domain.ContentPart{{Kind: "code", Label: "参数", Text: args}}
					item.Truncated = len(args) < len(call.Args)
				}
				if o.state == "completed" || o.state == "stopped" {
					item.Final, item.Status = true, "unknown"
				}
				pending = append(pending, len(o.items))
				o.items = append(o.items, item)
			}
		case "ERROR_MESSAGE":
			pending = nil
			state = "failed"
			add("error", "activity", "context", "执行失败", firstNonempty(s.Error, s.Content))
		default:
			if len(pending) == 0 {
				if state == "failed" {
					add("error", "activity", "context", "执行失败", firstNonempty(s.Error, s.Content))
				}
				continue
			}
			item := &o.items[pending[0]]
			pending = pending[1:]
			item.Status, item.Final = state, state != "running"
			body := firstNonempty(s.Error, s.Content)
			for _, header := range []string{"Created At: ", "Completed At: "} {
				if strings.HasPrefix(body, header) {
					_, body, _ = strings.Cut(body, "\n")
				}
			}
			if body != "" {
				text := clip(body, 16<<10)
				item.Truncated = item.Truncated || len(text) < len(body)
				item.Parts = append(item.Parts, domain.ContentPart{Kind: "text", Label: "结果", Text: text})
			}
		}
	}
}

func (r *runtime) publishChildItems(w domain.WorkActivity, items []domain.Item) error {
	if len(items) == 0 {
		return nil
	}
	if r.children.history == nil {
		r.children.history = make(map[string][32]byte)
	}
	echoes := r.children.echoes[w.Reference]
	seen := make(map[[32]byte]int)
	for _, item := range items {
		if item.Kind == "user" && strings.HasSuffix(item.ID, ":input") {
			k := sha256.Sum256([]byte(item.Text))
			if seen[k] < echoes[k] {
				seen[k]++
				continue
			}
		}
		item.ID = "agy:" + w.Reference + ":" + item.ID
		item.TurnID = w.TurnID
		body, err := json.Marshal(item)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(body)
		if r.children.history[item.ID] == digest {
			continue
		}
		if err := r.emit(domain.Event{Type: "work.item", WorkID: w.ID, WorkItem: &item}); err != nil {
			return err
		}
		r.children.history[item.ID] = digest
	}
	return nil
}
