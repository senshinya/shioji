package chromium

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const BundleName = "Shioji Engine.app"
const Executable = "shioji-chromium"

// Each engine protocol has its own directory. A single atomic pointer selects
// a verified version for the next launch. The running host keeps its path.
func Directory() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Shioji", "Chromium", "v1"), nil
}

func selected(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "current"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(raw))
	if !ValidVersion(v) {
		return "", errors.New("无效的 Chromium 版本")
	}
	return v, nil
}

func Validate(ctx context.Context, bundle, version, team string) error {
	if !regexp.MustCompile(`^[A-Z0-9]{10}$`).MatchString(team) {
		return errors.New("缺少引擎签名身份")
	}
	req := `identifier "dev.shioji.chromium" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "` + team + `"`
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", "-R="+req, bundle).Run(); err != nil {
		return errors.New("Chromium 开发者签名校验失败")
	}
	got, err := BundleVersion(bundle)
	if err != nil || got != version || got == "" {
		return errors.New("Chromium 版本校验失败")
	}
	return nil
}

func Activate(root, bundle, version string) error {
	if !ValidVersion(version) {
		return os.ErrInvalid
	}
	dst := filepath.Join(root, version)
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	if err := os.Rename(bundle, filepath.Join(dst, BundleName)); err != nil {
		os.Remove(dst)
		return err
	}
	f, err := os.CreateTemp(root, ".select-")
	if err == nil {
		defer os.Remove(f.Name())
		_, err = f.WriteString(version)
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Rename(f.Name(), filepath.Join(root, "current"))
		}
	}
	if err != nil {
		os.RemoveAll(dst)
	}
	return err
}

func Uninstall() error {
	root, err := Directory()
	if err != nil {
		return err
	}
	return os.Remove(filepath.Join(root, "current"))
}

// Never remove an engine currently held by another window/process.
func prune(root, keep string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if !e.IsDir() || !ValidVersion(e.Name()) || e.Name() == keep {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if lock := lockVersion(dir, true); lock != nil {
			os.RemoveAll(dir)
			lock.Close()
		}
	}
}
