package antigravity

import (
	"bytes"
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"shioji/internal/domain"
)

// A local, read-only corroboration of ACP, never a source of replayed inputs.
// Unknown schema, replaced databases and unrelated steps give no verdict.
type promptLog struct {
	path  string
	file  os.FileInfo
	after int64
	input string
}

func openSteps(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(60)"}
	return sql.Open("sqlite", u.String())
}

func (r *runtime) markPrompt(blocks []contentBlock) *promptLog {
	if !filepath.IsAbs(r.skillProfile) || !historyID.MatchString(r.session.ThreadID) || len(blocks) == 0 || blocks[0].Type != "text" || blocks[0].Text == "" {
		return nil
	}
	path := filepath.Join(r.skillProfile, nativeHistoryDirectory, r.session.ThreadID+".db")
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || dir != filepath.Dir(path) {
		return nil
	}
	mark := &promptLog{path: path, after: -1, input: blocks[0].Text}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return mark
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	mark.file = info
	db, err := openSteps(path)
	if err != nil {
		return nil
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if db.QueryRowContext(ctx, "SELECT coalesce(max(idx),-1) FROM steps").Scan(&mark.after) != nil {
		return nil
	}
	return mark
}

// AGY 1.5.30 stores protobuf user input (19.2) and planner responses
// (20.1 text, 20.7 tool invocations). Validate the entire message.
func stepField(data []byte, field protowire.Number) ([]byte, bool) {
	var value []byte
	for len(data) > 0 {
		n, typ, size := protowire.ConsumeField(data)
		if size < 0 {
			return nil, false
		}
		if n == field {
			if typ != protowire.BytesType {
				return nil, false
			}
			_, _, tag := protowire.ConsumeTag(data)
			value, _ = protowire.ConsumeBytes(data[tag:size])
		}
		data = data[size:]
	}
	return value, true
}

func (m *promptLog) outcome(answer string) (domain.ExecutionState, string) {
	if m == nil {
		return "", ""
	}
	info, err := os.Lstat(m.path)
	if err != nil || !info.Mode().IsRegular() || m.file != nil && !os.SameFile(info, m.file) {
		return "", ""
	}
	db, err := openSteps(m.path)
	if err != nil {
		return "", ""
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	// Take both observations in a single snapshot. A steer needs its own
	// consumed user input, even when the earlier prompt has already answered.
	var kind int
	var input, payload []byte
	err = db.QueryRowContext(ctx, `SELECT last.step_type, user.step_payload, last.step_payload
 FROM steps last JOIN steps user ON user.idx=(SELECT max(idx) FROM steps WHERE step_type=14)
 WHERE last.idx=(SELECT max(idx) FROM steps) AND last.idx>user.idx AND user.idx>?
 AND user.status=3 AND last.status=3 AND user.step_format=0 AND last.step_format=0
 AND length(user.step_payload)<=2097152 AND length(last.step_payload)<=2097152`, m.after).Scan(&kind, &input, &payload)
	if err != nil {
		return "", ""
	}
	user, ok := stepField(input, 19)
	text, valid := stepField(user, 2)
	if !ok || !valid || string(text) != m.input {
		return "", ""
	}
	switch kind {
	case 17:
		message := "Antigravity 记录了本轮执行错误"
		switch {
		case bytes.Contains(payload, []byte("QUOTA_EXHAUSTED")):
			message = "Antigravity 额度已用尽"
		case bytes.Contains(payload, []byte("Invalid `signature` in `thinking` block")), bytes.Contains(payload, []byte("thinking.signature: Field required")):
			message = "Antigravity 历史思考签名无效"
		case bytes.Contains(payload, []byte("request inline media budget exceeded")):
			message = "Antigravity 会话中的媒体超过请求上限"
		}
		return domain.ExecutionFailed, message
	case 15:
		planner, ok := stepField(payload, 20)
		tools, valid := stepField(planner, 7)
		reply, _ := stepField(planner, 1)
		// ACP joins adjacent assistant messages with a blank line when a
		// steer arrives mid-response. The DB keeps one row per answer.
		last := string(reply)
		if ok && valid && tools == nil && strings.TrimSpace(last) != "" && (answer == last || strings.HasSuffix(answer, "\n\n"+last)) {
			return domain.ExecutionCompleted, ""
		}
	}
	return "", ""
}

func (t *logicalTurn) stopProbe() {
	if t != nil && t.probe != nil {
		t.probe.Stop()
		t.probe = nil
	}
}

// Called under r.mu. Only the latest outstanding prompt can be reconciled.
// Fresh activity invalidates callbacks that have already entered the timer queue.
func (r *runtime) armProbe(t *logicalTurn, usage bool) {
	t.stopProbe()
	if t == nil || t.interrupted || t.log == nil || len(t.prompts) == 0 || t.turn.Presentation == "compaction" {
		return
	}
	delay := 15 * time.Minute
	if usage && t.steered {
		delay = 10 * time.Second
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.active != t || t.probe != timer || r.process.unavailable() {
			return
		}
		if !r.reconcilePrompt(t) {
			r.armProbe(t, false)
		}
	})
	t.probe = timer
}

func (r *runtime) reconcilePrompt(t *logicalTurn) bool {
	if t.interrupted || len(t.prompts) != 1 || t.prompts[0].id != t.latestPromptID || len(r.requests) > 0 || t.outcome == domain.ExecutionFailed || t.outcome == domain.ExecutionInterrupted {
		return false
	}
	for _, work := range r.children.works {
		if work.Active() {
			return false
		}
	}
	for _, item := range t.tools {
		if !item.Final || item.Presentation == "command" && item.ExitCode == nil || item.Presentation == "" {
			return false
		}
	}
	var answer string
	if t.stream != nil && t.stream.Kind == "assistant" && !t.stream.Truncated {
		answer = t.streamBuf.String()
	}
	state, message := t.log.outcome(answer)
	// During /goal, even a final-looking reply may start another iteration.
	if state == "" || state == domain.ExecutionCompleted && t.nativeGoal() {
		return false
	}
	p := t.prompts[0]
	if _, pending := r.process.pending.LoadAndDelete(p.id); !pending {
		return false
	}
	r.confirm(t, nil)
	if p.receipt != nil {
		p.confirm(nil)
	}
	t.outcome, t.message = state, message
	t.prompts = nil
	if err := r.finishStream(t); err != nil || r.finishIfSettled(t) != nil {
		_ = r.process.in.Close()
	}
	return true
}
