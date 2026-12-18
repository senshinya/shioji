package antigravity

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"shioji/internal/systemexec"
)

const (
	oauthFile     = "antigravity-oauth-token"
	unifiedFile   = oauthFile + "-unified"
	unifiedMarker = unifiedFile + "-session"
	legacyLogin   = "acp_token.json"
)

// A unified token may coexist with a different terminal login. Only the
// session marker selects it. Never fall back when that selection is broken.
func selectedLogin(home string, env []string) string {
	dir := filepath.Join(home, "antigravity-cli")
	switch strings.ToLower(systemexec.EnvironmentValue(env, "AGY_UNIFIED_LOGIN")) {
	case "", "1", "on", "true":
		if info, err := os.Lstat(filepath.Join(dir, unifiedMarker)); !os.IsNotExist(err) {
			if err != nil || !info.Mode().IsRegular() {
				return ""
			}
			return unifiedFile
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, oauthFile)); !os.IsNotExist(err) {
		return oauthFile
	}
	return legacyLogin
}

func readLogin(home string, env []string) (string, []byte, error) {
	const limit = 1 << 20
	invalid := errors.New("无法读取所属 Antigravity Profile 的登录状态")
	name := selectedLogin(home, env)
	if name == "" || !filepath.IsAbs(home) {
		return "", nil, invalid
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", nil, invalid
	}
	defer root.Close()
	info, err := root.Lstat("antigravity-cli")
	if err != nil || !info.IsDir() {
		return "", nil, invalid
	}
	path := filepath.Join("antigravity-cli", name)
	info, err = root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", nil, invalid
	}
	f, err := root.Open(path)
	if err != nil {
		return "", nil, invalid
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return "", nil, invalid
	}
	token, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(token) == 0 || len(token) > limit {
		return "", nil, invalid
	}
	return name, token, nil
}

func writeLogin(home, name string, token []byte) error {
	dir := filepath.Join(home, "antigravity-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, name), token, 0600); err != nil {
		return err
	}
	if name == unifiedFile {
		return os.WriteFile(filepath.Join(dir, unifiedMarker), nil, 0600)
	}
	return nil
}
