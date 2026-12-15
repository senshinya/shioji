// Package androidupdate checks the public Shioji release and stages its APK.
// Android verifies the package identity and signer before handing it to the installer.
package androidupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"
)

const latestURL = "https://api.github.com/repos/senshinya/shioji/releases/latest"
const maxAPK = 256 << 20

var client = http.Client{
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.Host != "release-assets.githubusercontent.com" || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Shioji-Android")
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接 GitHub，请检查网络后重试")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if res.StatusCode == 429 || res.StatusCode == 403 {
			return nil, errors.New("GitHub 限制了请求，请稍后重试")
		}
		return nil, fmt.Errorf("无法获取更新 (HTTP %d)", res.StatusCode)
	}
	return res, nil
}

type Release struct {
	Version string
	Code    int64
	Size    int64
	digest  string
}

// Same versionCode as MyGo and scripts/android_signing.py.
var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]?)\.(0|[1-9][0-9]?)$`)
var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func apkName(version string) string { return "Shioji-" + version + "-android-arm64-v8a.apk" }

// Check returns an empty Release if the installed version is already current.
func Check(ctx context.Context, installed int64) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := get(ctx, latestURL)
	if err != nil {
		return Release{}, err
	}
	defer res.Body.Close()
	var meta struct {
		Tag               string `json:"tag_name"`
		Prerelease, Draft bool
		Assets            []struct {
			Name, State, Digest string
			Size                int64
		}
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, &meta) != nil || meta.Prerelease || meta.Draft {
		return Release{}, errors.New("无法读取正式版发布信息")
	}
	parts := stableTag.FindStringSubmatch(meta.Tag)
	if parts == nil || installed <= 0 {
		return Release{}, errors.New("无法确认应用版本")
	}
	major, _ := strconv.ParseInt(parts[1], 10, 64)
	minor, _ := strconv.ParseInt(parts[2], 10, 64)
	patch, _ := strconv.ParseInt(parts[3], 10, 64)
	code := max(1, major*10000+minor*100+patch)
	if code <= installed {
		return Release{}, nil
	}
	version := meta.Tag[1:]
	for _, asset := range meta.Assets {
		if asset.Name == apkName(version) && asset.State == "uploaded" && asset.Size > 0 && asset.Size <= maxAPK && digestPattern.MatchString(asset.Digest) {
			return Release{Version: version, Code: code, Size: asset.Size, digest: asset.Digest}, nil
		}
	}
	return Release{}, errors.New("新版 Android 安装包尚未就绪，请稍后重试")
}

// Cached allows a user returning from Android settings after process death
// to reuse the download. Never trust a previous process's verification.
func (r Release) Cached(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, r.Size+1))
	return err == nil && n == r.Size && "sha256:"+hex.EncodeToString(hash.Sum(nil)) == r.digest
}

// Download never exposes a partial or corrupt APK at the installer path.
func (r Release) Download(ctx context.Context, path string, progress func(int)) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	url := "https://github.com/senshinya/shioji/releases/download/v" + r.Version + "/" + apkName(r.Version)
	res, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != r.Size {
		return errors.New("安装包大小与发布信息不符")
	}
	diskErr := errors.New("无法保存更新，请检查可用空间")
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return diskErr
	}
	defer os.Remove(tmp)
	defer f.Close()
	hash := sha256.New()
	buf := make([]byte, 128<<10)
	var total int64
	last := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := res.Body.Read(buf)
		total += int64(n)
		if total > r.Size {
			return errors.New("安装包超过预期大小")
		}
		if _, err := f.Write(buf[:n]); err != nil {
			return diskErr
		}
		hash.Write(buf[:n])
		if percent := int(total * 100 / r.Size); percent > last {
			last = percent
			progress(percent)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.New("下载中断，请重试")
		}
	}
	if total != r.Size || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != r.digest {
		return errors.New("安装包校验失败，请重新检查更新")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.Close() != nil || os.Rename(tmp, path) != nil {
		return diskErr
	}
	return nil
}
