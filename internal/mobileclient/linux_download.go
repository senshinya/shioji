package mobileclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"shioji/internal/domain"
	"shioji/internal/linuxworker"
	"shioji/internal/transport"
)

// Set by build-mobile.sh. Mobile never loads or runs the Linux executable.
var LinuxWorkerVersion string

func downloadLinuxWorker(ctx context.Context, arch string) (*os.File, error) {
	if LinuxWorkerVersion == "" || linuxworker.PublicKey == "" || !linuxworker.Supported(arch) {
		return nil, errors.New("当前客户端缺少 Linux 执行服务发布配置")
	}
	cache, e := os.UserCacheDir()
	if e != nil {
		return nil, e
	}
	dir := filepath.Join(cache, "shioji", "linux-workers", LinuxWorkerVersion)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, linuxworker.Name(arch))
	if f, e := os.Open(path); e == nil {
		if _, err := linuxworker.VerifyVersion(f, arch, LinuxWorkerVersion); err == nil {
			return f, nil
		}
		f.Close()
	}
	url := "https://github.com/senshinya/shioji/releases/download/v" + LinuxWorkerVersion + "/" + linuxworker.Name(arch)
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if e != nil {
		return nil, e
	}
	client := http.Client{Timeout: 90 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || r.URL.Scheme != "https" || r.URL.Host != "release-assets.githubusercontent.com" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, e := client.Do(req)
	if e != nil {
		return nil, errors.New("下载 Linux 执行服务失败，请检查网络")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载 Linux 执行服务失败 (HTTP %d)", res.StatusCode)
	}
	f, e := os.CreateTemp(dir, ".download-*")
	if e != nil {
		return nil, e
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(res.Body, (96<<20)+1))
	if err != nil || n > 96<<20 {
		f.Close()
		return nil, errors.New("Linux 执行服务下载不完整")
	}
	if _, err = linuxworker.VerifyVersion(f, arch, LinuxWorkerVersion); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return nil, err
	}
	return os.Open(path)
}

// LinuxCandidate runs only on explicit update checks. Reopen and verify the
// cache again when the user confirms a particular target build.
func LinuxCandidate(ctx context.Context, arch string) (domain.WorkerBuild, error) {
	f, err := downloadLinuxWorker(ctx, arch)
	if err != nil {
		return domain.WorkerBuild{}, err
	}
	defer f.Close()
	return linuxworker.VerifyVersion(f, arch, LinuxWorkerVersion)
}

func LinuxWorkerArtifact(arch string) transport.WorkerArtifact {
	return func(ctx context.Context) (io.ReadCloser, string, error) {
		f, err := downloadLinuxWorker(ctx, arch)
		if err != nil {
			return nil, "", err
		}
		b, err := linuxworker.VerifyVersion(f, arch, LinuxWorkerVersion)
		if err != nil {
			f.Close()
			return nil, "", err
		}
		return f, b.BuildID, nil
	}
}
