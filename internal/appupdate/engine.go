package appupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"shioji/internal/chromium"
)

const chromiumFeed = "https://github.com/senshinya/shioji/releases/latest/download/update-chromium-darwin-arm64.json"

var archiveURL = regexp.MustCompile(`^https://github\.com/senshinya/shioji/releases/download/v[0-9]+\.[0-9]+\.[0-9]+/Shioji-Chromium-([0-9.]+)-darwin-arm64-[0-9a-f]{64}\.tar\.gz$`)

type EngineUpdate struct {
	Version   string `json:"version"`
	API       int    `json:"api"`
	URL       string `json:"url"`
	Signature string `json:"signature2"`
	Size      int64  `json:"size"`
}

func newerEngine(version, current string) bool {
	if !chromium.ValidVersion(version) {
		return false
	}
	if current == "" {
		return true
	}
	parts := strings.Split(current, ".")
	for i, part := range strings.Split(version, ".") {
		a, _ := strconv.ParseUint(part, 10, 32)
		b, _ := strconv.ParseUint(parts[i], 10, 32)
		if a != b {
			return a > b
		}
	}
	return false
}

func parseEngine(body io.Reader, current string) (*EngineUpdate, error) {
	var u EngineUpdate
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil || json.Unmarshal(data, &u) != nil {
		return nil, errors.New("无法读取 Chromium 更新清单")
	}
	match := archiveURL.FindStringSubmatch(u.URL)
	if u.API != 1 || !chromium.ValidVersion(u.Version) || match == nil || match[1] != u.Version || u.Signature == "" || u.Size <= 0 || u.Size > 512<<20 {
		return nil, errors.New("Chromium 更新清单无效或不兼容")
	}
	if !newerEngine(u.Version, current) {
		return nil, nil
	}
	return &u, nil
}

func CheckEngine(ctx context.Context) (*EngineUpdate, error) {
	if !mygo.ComponentUpdatesEnabled() {
		return nil, errors.New("此版本不支持在线安装，请使用正式版 Shioji")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := mygo.ComponentFeed(ctx, chromiumFeed)
	if err != nil {
		return nil, errors.New("无法获取 Chromium 更新，请稍后重试")
	}
	defer body.Close()
	return parseEngine(body, chromium.Version)
}

func (u *EngineUpdate) Install(ctx context.Context, progress func(int64, int64)) error {
	dir, err := chromium.Directory()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err = mygo.DownloadComponent(ctx, "chromium-v1", u.Version, u.URL, u.Signature, u.Size, work, progress); err != nil {
		return err
	}
	bundle := filepath.Join(work, "unpacked", chromium.BundleName)
	if err = chromium.Validate(ctx, bundle, u.Version, TeamID); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return chromium.Activate(dir, bundle, u.Version)
}
