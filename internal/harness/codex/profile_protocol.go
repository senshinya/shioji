package codex

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

func protocolKey(version string, env []string, shared bool) string {
	sorted := slices.Clone(env)
	if shared {
		sorted = slices.DeleteFunc(sorted, func(s string) bool { return strings.HasPrefix(s, "CODEX_HOME=") })
		version = "shared:" + version
	}
	slices.Sort(sorted)
	return version + fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(sorted, "\x00"))))
}

// The npm entrypoint is a script, so a signature on its payload alone is
// insufficient. Only this reviewed launcher and layout are recognized.
// All other shims retain their original environment and isolated probes.
const npmCodexLauncher = "f9b71b1aa583ce0044f5b064997068db96696706e1922eff0dd071e25d9e6004"

func profilePayload(path string, env []string) string {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || filepath.Base(filepath.Dir(environmentValue(env, "CODEX_HOME"))) != "agent-profiles" {
		return ""
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "DYLD_") || strings.HasPrefix(entry, "NODE_OPTIONS=") || strings.HasPrefix(entry, "NODE_PATH=") {
			return ""
		}
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(real) {
		return ""
	}
	if filepath.Base(real) == "codex" {
		return real
	}
	if !strings.HasSuffix(real, "/@openai/codex/bin/codex.js") {
		return ""
	}
	f, err := os.Open(real)
	if err != nil {
		return ""
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, io.LimitReader(f, 64<<10)); err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != npmCodexLauncher {
		return ""
	}
	return filepath.Join(filepath.Dir(real), "../node_modules/@openai/codex-darwin-arm64/vendor/aarch64-apple-darwin/bin/codex")
}

func payloadIdentity(path string) string {
	var st unix.Stat_t
	if unix.Stat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return ""
	}
	return fmt.Sprintf("%q:%d:%d:%d:%v:%v", path, st.Dev, st.Ino, st.Size, st.Mtim, st.Ctim)
}

// This is an optimization hint for static schema reuse only. It never
// authorizes an executable, a login or a model. A cold image runs isolated
// while codesign verifies the installed CLI, without delaying startup.
var checkingProfileCLI sync.Map

func sharedProfileProtocol(image executableImage, env []string) bool {
	if image.payload == "" {
		return false
	}
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		return false
	}
	dir := filepath.Join(cache, "Shioji", "codex-protocol")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("v1:"+image.version)))
	marker := filepath.Join(dir, digest+".verified")
	if st, e := os.Lstat(marker); e == nil && st.Mode().IsRegular() && st.Size() == 0 {
		return true
	}
	if _, busy := checkingProfileCLI.LoadOrStore(marker, true); !busy {
		env := slices.Clone(env)
		go func() {
			defer checkingProfileCLI.Delete(marker)
			// Skip scripts named codex before spawning codesign.
			f, err := os.OpenFile(image.payload, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
			if err != nil {
				return
			}
			var magic [4]byte
			_, err = io.ReadFull(f, magic[:])
			f.Close()
			if err != nil {
				return
			}
			switch string(magic[:]) {
			case "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf":
			default:
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", `-R=anchor apple generic and identifier "codex" and certificate leaf[subject.OU] = "2DC432GLL2"`, image.payload)
			cmd.Env = []string{"PATH=/usr/bin:/bin"}
			if cmd.Run() != nil {
				return
			}
			after, e := installedExecutable(image.path, env)
			if e != nil || after.version != image.version || os.MkdirAll(dir, 0700) != nil {
				return
			}
			if f, e := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); e == nil {
				f.Close()
				trimProtocolCache(dir, ".verified")
			}
		}()
	}
	return false
}

func neutralProbeEnv(env []string, home string) []string {
	out := slices.Clone(env)
	for i, entry := range out {
		if strings.HasPrefix(entry, "CODEX_HOME=") {
			out[i] = "CODEX_HOME=" + home
		}
	}
	return out
}

// Cache only the static request schema produced in an empty home. Each new
// worker parses it against its own current contract. Runtime state, accounts,
// credentials and model availability never come from this cache.
func schemaCachePath(version string, env []string) string {
	root, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(root) {
		return ""
	}
	key := sha256.Sum256([]byte("v1:" + protocolKey(version, env, true)))
	return filepath.Join(root, "Shioji", "codex-protocol", fmt.Sprintf("%x.schema", key))
}

func cachedSchema(path string) *protocolSupport {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 16<<20 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil {
		return nil
	}
	support, err := protocolFromSchema(raw)
	if err != nil {
		return nil
	}
	return support
}

func saveSchema(path string, raw []byte) {
	if path == "" {
		return
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".writing-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if f.Close() != nil || err != nil || os.Rename(f.Name(), path) != nil {
		return
	}
	trimProtocolCache(dir, ".schema")
}

func trimProtocolCache(dir, suffix string) {
	entries, _ := os.ReadDir(dir)
	var files []os.FileInfo
	for _, entry := range entries {
		name := entry.Name()
		if len(name) != 64+len(suffix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		if fi, err := entry.Info(); err == nil && fi.Mode().IsRegular() {
			files = append(files, fi)
		}
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for _, file := range files[min(16, len(files)):] {
		_ = os.Remove(filepath.Join(dir, file.Name()))
	}
}
