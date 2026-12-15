package androidupdate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func respond(t *testing.T, url, body string, status int) {
	t.Helper()
	old := client.Transport
	t.Cleanup(func() { client.Transport = old })
	client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != url || req.Method != http.MethodGet {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		}
		return &http.Response{Request: req, StatusCode: status, ContentLength: -1, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

func metadata(body string) string {
	return fmt.Sprintf(`{"tag_name":"v0.24.2","assets":[{"name":"Shioji-0.24.2-android-arm64-v8a.apk","size":%d,"digest":"sha256:%x","state":"uploaded","browser_download_url":"https://example.org/not-trusted"}]}`, len(body), sha256.Sum256([]byte(body)))
}

func TestLatestStable(t *testing.T) {
	respond(t, latestURL, metadata("apk"), 200)
	for _, tc := range []struct{ installed, want int64 }{{2401, 2402}, {2402, 0}, {2403, 0}} {
		r, err := Check(t.Context(), tc.installed)
		if err != nil || r.Code != tc.want {
			t.Fatalf("%d: %+v %v", tc.installed, r, err)
		}
	}
}

func TestRejectInvalidRelease(t *testing.T) {
	valid := metadata("apk")
	for name, body := range map[string]string{
		"draft":          strings.Replace(valid, `"assets"`, `"draft":true,"assets"`, 1),
		"prerelease":     strings.Replace(valid, `"assets"`, `"prerelease":true,"assets"`, 1),
		"tag":            strings.Replace(valid, "v0.24.2", "v0.24.2-rc1", 1),
		"wrong arch":     strings.Replace(valid, "arm64-v8a", "x86_64", 1),
		"wrong version":  strings.Replace(valid, "Shioji-0.24.2", "Shioji-0.24.1", 1),
		"missing digest": strings.Replace(valid, "digest", "other", 1),
		"partial upload": strings.Replace(valid, "uploaded", "starter", 1),
		"too large":      strings.Replace(valid, `"size":3`, `"size":268435457`, 1),
		"html":           "<html>",
	} {
		t.Run(name, func(t *testing.T) {
			respond(t, latestURL, body, 200)
			if _, err := Check(t.Context(), 2401); err == nil {
				t.Fatal("invalid release accepted")
			}
		})
	}
}

const downloadURL = "https://github.com/senshinya/shioji/releases/download/v0.24.2/Shioji-0.24.2-android-arm64-v8a.apk"

func TestVerifyAndStage(t *testing.T) {
	body := strings.Repeat("abcd", 100000)
	respond(t, latestURL, metadata(body), 200)
	r, err := Check(t.Context(), 2401)
	if err != nil {
		t.Fatal(err)
	}
	respond(t, downloadURL, body, 200)
	path := filepath.Join(t.TempDir(), "update.apk")
	last := 0
	err = r.Download(t.Context(), path, func(n int) {
		if n <= last || n > 100 {
			t.Fatalf("bad progress %d after %d", n, last)
		}
		last = n
	})
	if err != nil || last != 100 || !r.Cached(path) {
		t.Fatalf("staging: %v, progress %d", err, last)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("e", len(body))), 0600); err != nil {
		t.Fatal(err)
	}
	if r.Cached(path) {
		t.Fatal("accepted modified cache")
	}
}

func TestBrokenDownloadLeavesNoAPK(t *testing.T) {
	body := strings.Repeat("x", 300000)
	respond(t, latestURL, metadata(body), 200)
	r, err := Check(t.Context(), 2401)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"short": body[1:], "large": body + "x", "corrupt": "y" + body[1:], "cancel": body} {
		t.Run(name, func(t *testing.T) {
			respond(t, downloadURL, data, 200)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := filepath.Join(t.TempDir(), "update.apk")
			err := r.Download(ctx, path, func(int) {
				if name == "cancel" {
					cancel()
				}
			})
			if err == nil || name == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("error: %v", err)
			}
			for _, name := range []string{path, path + ".part"} {
				if _, err := os.Stat(name); !os.IsNotExist(err) {
					t.Fatalf("file left behind: %s", name)
				}
			}
		})
	}
}

func TestRejectRedirectAndHTTPFailure(t *testing.T) {
	for _, target := range []string{"http://release-assets.githubusercontent.com/file", "https://example.com/file", "https://release-assets.githubusercontent.com@example.com/file"} {
		req, _ := http.NewRequest("GET", target, nil)
		if client.CheckRedirect(req, nil) == nil {
			t.Fatalf("unsafe redirect: %s", target)
		}
	}
	respond(t, latestURL, "", 429)
	if _, err := Check(t.Context(), 2401); err == nil {
		t.Fatal("rate limit treated as current")
	}
}
