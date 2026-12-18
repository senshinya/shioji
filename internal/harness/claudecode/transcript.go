package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"shioji/internal/domain"
)

// Resume has to fail before the SDK consumes an input. During a harness
// switch the worker can then create a new thread with a full history handoff.
func (r *runtime) checkTranscript(ctx context.Context, s domain.Session) error {
	home := r.sessionConfigDir()
	if !filepath.IsAbs(home) || !nativeUUID.MatchString(s.ThreadID) {
		return errors.New("Claude Code 历史来源无效")
	}
	projects := filepath.Join(home, "projects")
	dirs, err := os.ReadDir(projects)
	unreadable := err != nil && !os.IsNotExist(err)
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !dir.IsDir() {
			continue
		}
		found, err := conversationInFile(filepath.Join(projects, dir.Name(), s.ThreadID+".jsonl"))
		if found {
			return nil
		}
		if err != nil && !os.IsNotExist(err) {
			unreadable = true
		}
	}
	if unreadable {
		if s.Origin != nil {
			return errors.New("无法核对导入的 Claude Code 会话历史")
		}
		// Existing native sessions may be readable to the CLI itself.
		return nil
	}
	return errors.New("当前 Claude Code 账号中没有可恢复的会话历史")
}

func conversationInFile(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false, errors.New("无法读取 Claude Code 会话文件")
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, maxClaudeFrame)
	for scanner.Scan() {
		var line struct{ Type string }
		if json.Unmarshal(scanner.Bytes(), &line) == nil && (line.Type == "user" || line.Type == "assistant") {
			return true, nil
		}
	}
	return false, scanner.Err()
}
