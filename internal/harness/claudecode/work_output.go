package claudecode

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"shioji/internal/domain"
)

// Keep one selectable output block per task. Its recent text fits the
// worker's work-item size limit even after JSON escaping.
const backgroundOutputLimit = 24 << 10

type backgroundOutputReceipt struct {
	toolUseID string
	path      string
}

type backgroundOutput struct {
	path string
	item domain.Item
	size int64
	mod  time.Time
}

func (r *runtime) observeBackgroundOutputReceipt(t *activeTurn, in frame, result content, sidecar json.RawMessage) error {
	var receipt struct {
		TaskID string `json:"backgroundTaskId"`
	}
	if json.Unmarshal(sidecar, &receipt) != nil || receipt.TaskID == "" {
		return nil
	}
	work, active := r.work[receipt.TaskID]
	if active {
		if work.Kind != "background" || r.workCalls[result.ToolUseID] != receipt.TaskID {
			return nil
		}
	} else if t == nil || !t.ownsFrame(in) || t.items[t.tools[result.ToolUseID]].Name != "Bash" {
		return nil
	}
	var message string
	if json.Unmarshal(result.Content, &message) != nil {
		return nil
	}
	_, suffix, ok := strings.Cut(message, "Output is being written to: ")
	name := string(filepath.Separator) + receipt.TaskID + ".output"
	prefix, _, found := strings.Cut(suffix, name)
	if !ok || !found {
		return nil
	}
	path := nativeBackgroundOutputPath(prefix+name, r.session.ThreadID, receipt.TaskID)
	if path == "" {
		return nil
	}
	if active {
		return r.startBackgroundOutput(work, path)
	}
	if t.backgroundPaths == nil {
		t.backgroundPaths = make(map[string]backgroundOutputReceipt)
	}
	t.backgroundPaths[receipt.TaskID] = backgroundOutputReceipt{toolUseID: result.ToolUseID, path: path}
	return nil
}

func nativeBackgroundOutputPath(path, thread, task string) string {
	// Only accept the SDK's per-user, per-session task file. The suffix
	// in the Bash receipt is descriptive text, never a workspace path.
	if !nativeUUID.MatchString(thread) || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		strings.ContainsAny(path, "\x00\r\n") || !filepath.IsLocal(task) || strings.ContainsAny(task, "/\\\x00\r\n") {
		return ""
	}
	dir := filepath.Dir(path)
	project := filepath.Dir(filepath.Dir(dir))
	root := filepath.Dir(project)
	if filepath.Base(dir) != "tasks" || filepath.Base(filepath.Dir(dir)) != thread ||
		filepath.Base(root) != fmt.Sprintf("claude-%d", os.Getuid()) || filepath.Base(path) != task+".output" {
		return ""
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(root))
	if err != nil {
		return ""
	}
	for _, temp := range []string{"/tmp", os.TempDir()} {
		if resolved, err := filepath.EvalSymlinks(temp); err == nil && resolved == parent {
			return filepath.Join(parent, filepath.Base(root), filepath.Base(project), thread, "tasks", task+".output")
		}
	}
	return ""
}

func openBackgroundOutput(path string) (*os.File, error) {
	// Walk through directory descriptors so a task file or ancestor
	// cannot redirect the reader into another workspace or session.
	dir := path
	var names [5]string
	for i := len(names) - 1; i >= 0; i-- {
		names[i], dir = filepath.Base(dir), filepath.Dir(dir)
	}
	const directory = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open(dir, directory, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range names[:len(names)-1] {
		child, err := unix.Openat(fd, name, directory, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = child
	}
	child, err := unix.Openat(fd, names[len(names)-1], unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	_ = unix.Close(fd)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(child), path), nil
}

func (r *runtime) startBackgroundOutput(work domain.WorkActivity, path string) error {
	if r.workOutputs[work.ID] != nil {
		return nil
	}
	output := &backgroundOutput{path: path, size: -1}
	if r.workOutputs == nil {
		r.workOutputs = make(map[string]*backgroundOutput)
	}
	r.workOutputs[work.ID] = output
	if err := r.readBackgroundOutput(work, output); err != nil {
		return err
	}
	if !r.pollingWorkOutput {
		r.pollingWorkOutput = true
		go r.pollBackgroundOutputs()
	}
	return nil
}

func (r *runtime) pollBackgroundOutputs() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.done:
			r.mu.Lock()
			r.pollingWorkOutput = false
			r.mu.Unlock()
			return
		case <-ticker.C:
		}
		r.mu.Lock()
		if len(r.workOutputs) == 0 {
			r.pollingWorkOutput = false
			r.mu.Unlock()
			return
		}
		for _, work := range r.work {
			if output := r.workOutputs[work.ID]; output != nil {
				if err := r.readBackgroundOutput(work, output); err != nil {
					if r.input != nil {
						r.workOutputFailed = true
						r.closing = true
						_ = r.input.Close()
					}
					r.pollingWorkOutput = false
					r.mu.Unlock()
					return
				}
			}
		}
		r.mu.Unlock()
	}
}

func (r *runtime) finishBackgroundOutput(work domain.WorkActivity) error {
	output := r.workOutputs[work.ID]
	if output == nil {
		return nil
	}
	delete(r.workOutputs, work.ID)
	return r.readBackgroundOutput(work, output)
}

func (r *runtime) readBackgroundOutput(work domain.WorkActivity, output *backgroundOutput) error {
	item := output.item
	file, err := openBackgroundOutput(output.path)
	if err == nil {
		defer file.Close()
		info, err := file.Stat()
		if err == nil && info.Mode().IsRegular() && (info.Size() != output.size || !info.ModTime().Equal(output.mod)) {
			start := max(0, info.Size()-backgroundOutputLimit)
			data := make([]byte, info.Size()-start)
			n, err := file.ReadAt(data, start)
			if err == nil || err == io.EOF {
				data = data[:n]
				for start > 0 && len(data) > 0 && !utf8.RuneStart(data[0]) {
					data = data[1:]
				}
				item.Text = r.redact(strings.ToValidUTF8(string(data), "\uFFFD"))
				item.Truncated = start > 0
				output.size, output.mod = start+int64(n), info.ModTime()
			}
		}
	}
	final := !work.Active()
	if item.Text == output.item.Text && item.Truncated == output.item.Truncated &&
		(item.ID == "" || output.item.Final == final) {
		return nil
	}
	item.ID, item.TurnID = "background-output:"+work.ID, work.TurnID
	item.Kind, item.Presentation = "tool", "command"
	item.Status, item.Final = work.State, final
	if err := r.emit(domain.Event{Type: "work.item", WorkID: work.ID, WorkItem: &item}); err != nil {
		return err
	}
	output.item = item
	return nil
}
