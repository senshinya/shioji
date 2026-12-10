package worker

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/protocol"
)

func TestArtideckStatusListAndHubEnsure(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	binDir := t.TempDir()

	// Create fake adeck CLI that responds to --version, config --json, start, and preview open.
	fakeAdeck := filepath.Join(binDir, "adeck")
	script := `#!/bin/sh
case "$1" in
  --version)
    echo "1.120.4"
    ;;
  config)
    echo '{"schema":"ryugi.cli/v1","data":{"autoPublish":"off","effective":"off"}}'
    ;;
  doctor)
    echo '{"schema":"ryugi.cli/v1","command":"doctor","data":{"checks":[{"component":"agy","status":"ok"},{"component":"agy hook","status":"ok"},{"component":"codex","status":"attention"},{"component":"codex hook","status":"ok"},{"component":"claude-code hook","status":"ok"}]}}'
    ;;
  start)
    echo "Server: RUNNING · reused"
    echo "Open: http://127.0.0.1:27319/artboard/ABC123?key=secret-key-xyz"
    ;;
  preview)
    echo "Preview: dev"
    ;;
  stop)
    echo "Stopped"
    ;;
  *)
    echo "ok"
    ;;
esac
`
	if err := os.WriteFile(fakeAdeck, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	// Populate fake ~/.artideck/server/server-info with our own PID so liveness check succeeds.
	serverDir := filepath.Join(home, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := json.Marshal(artideckServerInfo{
		Type:        "server-started",
		URL:         "http://127.0.0.1:27319/?key=secret-key-xyz",
		Port:        27319,
		Version:     "1.120.4",
		PID:         os.Getpid(),
		Host:        "127.0.0.1",
		URLHost:     "localhost",
		CloudOrigin: "https://artideck.dev",
	})
	if err := os.WriteFile(filepath.Join(serverDir, "server-info"), infoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "key"), []byte("secret-key-xyz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Populate fake hook binary.
	hookDir := filepath.Join(home, "hook", "1.120.4")
	if err := os.MkdirAll(hookDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hookDir, "adeck-hook"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Populate fake project .artideck/modules.json and artifacts.
	artDir := filepath.Join(project, ".artideck", "artifacts", "artboard", "demo-board")
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(artDir, ".artifact-id"), []byte("ABC123"), 0o644)
	_ = os.WriteFile(filepath.Join(artDir, "canvas.json"), []byte(`{"title":"Demo Artboard","groups":{"q1":{"choose":true}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(artDir, "properties.json"), []byte(`{"modules":["ui"]}`), 0o644)
	_ = os.WriteFile(filepath.Join(artDir, "comments.json"), []byte(`{"threads":[{"status":"open"},{"status":"resolved"}]}`), 0o644)
	_ = os.WriteFile(filepath.Join(project, ".artideck", "modules.json"), []byte(`{"version":1,"modules":[{"id":"ui","name":"UI"}]}`), 0o644)

	t.Setenv("SHIOJI_ARTIDECK_HOME", home)
	t.Setenv("SHIOJI_ARTIDECK_BIN", fakeAdeck)

	srv := &Server{ctx: t.Context()}

	// 1. Status must report installed, running hub, hook harnesses, and never leak key.
	st, err := srv.artideckStatus()
	if err != nil {
		t.Fatalf("artideckStatus failed: %v", err)
	}
	if !st.Installed || st.CLIVersion != "1.120.4" || !st.HubRunning || st.HubPort != 27319 || st.AutoPublish {
		t.Fatalf("unexpected artideckStatus: %+v", st)
	}
	if strings.Join(st.HookHarnesses, ",") != "Antigravity" {
		t.Fatalf("only verified native registration and hook should count, got %v", st.HookHarnesses)
	}

	// 2. List must discover the artboard, modules, pending choice count, and unread comment count.
	listed, err := srv.artideckList(protocol.ArtideckListQuery{ProjectDir: project})
	if err != nil {
		t.Fatalf("artideckList failed: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Title != "Demo Artboard" || listed.Items[0].Path != "/artboard/ABC123" || listed.Items[0].PendingChoices != 1 || listed.Items[0].UnreadComments != 1 {
		t.Fatalf("unexpected listed items: %+v", listed.Items)
	}
	if len(listed.Modules) != 1 || listed.Modules[0].ID != "ui" || listed.Modules[0].Count != 1 {
		t.Fatalf("unexpected modules: %+v", listed.Modules)
	}

	// 3. EnsureHub returns port, key, and artifact path.
	hub, err := srv.artideckEnsureHub(protocol.ArtideckHubInput{ProjectDir: project, Artifact: "artboard/demo-board"})
	if err != nil {
		t.Fatalf("artideckEnsureHub failed: %v", err)
	}
	if hub.Port != 27319 || hub.Key != "secret-key-xyz" || hub.Path != "/artboard/ABC123" || hub.ArtifactID != "ABC123" {
		t.Fatalf("unexpected hub result: %+v", hub)
	}

	// 4. PreviewOpen rejects non-loopback URLs and accepts localhost.
	if _, err := srv.artideckPreviewOpen(protocol.ArtideckPreviewInput{ProjectDir: project, URL: "http://example.com:3000"}); err == nil {
		t.Fatal("expected non-loopback preview URL to be rejected")
	}
	prev, err := srv.artideckPreviewOpen(protocol.ArtideckPreviewInput{ProjectDir: project, URL: "http://127.0.0.1:3000", ID: "web"})
	if err != nil {
		t.Fatalf("artideckPreviewOpen failed: %v", err)
	}
	if prev.Port != 27319 || prev.Key != "secret-key-xyz" || prev.Path != "/preview/web" {
		t.Fatalf("unexpected preview result: %+v", prev)
	}
}

func TestArtideckInstallSelectsAvailableHarnessesAndPreservesExistingPlugin(t *testing.T) {
	for _, tc := range []struct {
		name, want                 string
		codex, claude, agy, preset bool
	}{
		{name: "all present", want: "codex,claude-code,agy", codex: true, claude: true, agy: true},
		{name: "no Codex", want: "claude-code,agy", claude: true, agy: true},
		{name: "no Claude Code", want: "codex,agy", codex: true, agy: true},
		{name: "no Antigravity", want: "codex,claude-code", codex: true, claude: true},
		{name: "only Codex", want: "codex", codex: true},
		{name: "only Claude Code", want: "claude-code", claude: true},
		{name: "only Antigravity", want: "agy", agy: true},
		{name: "no Agent", want: "none"},
		{name: "existing Codex plugin", want: "agy", codex: true, agy: true, preset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
			t.Setenv("PATH", "/usr/bin:/bin")
			bin := filepath.Join(home, ".local", "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			for name, available := range map[string]bool{"codex": tc.codex, "claude": tc.claude, "agy": tc.agy} {
				script := "#!/bin/sh\nexit 127\n"
				if available {
					script = "#!/bin/sh\nexit 0\n"
				}
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for name, script := range map[string]string{
				"adeck": `if [ "$1" = "--version" ]; then echo 'artideck 1.139.1'; fi`,
				"npx": `printf '%s\n' "$*" > "$HOME/install-args"
echo '{"schema":"ryugi.cli/v1","command":"install","outcome":"success","data":{}}'`,
			} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.preset {
				if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[plugins.\"ryugi@ryugi-dev\"]\nenabled = true\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			srv := &Server{ctx: t.Context()}
			if _, err := srv.artideckInstall(protocol.ArtideckInstallInput{Mode: "artifacts"}); err != nil {
				t.Fatal(err)
			}
			args, err := os.ReadFile(filepath.Join(home, "install-args"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(args), "--harness "+tc.want+" ") {
				t.Fatalf("wanted targets %q, got args: %s", tc.want, args)
			}
		})
	}
}

func TestArtideckInstallReportsTargetFailureInsteadOfProgress(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	bin := filepath.Join(h, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
echo 'Detecting installed CLI integrations' >&2
echo '{"schema":"ryugi.cli/v1","command":"install","outcome":"partial","data":{"targets":[{"harness":"agy","status":"failed","error":"Native registration rejected"}]}}'
exit 5
`
	if err := os.WriteFile(filepath.Join(bin, "npx"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	srv := &Server{ctx: t.Context()}
	_, err := srv.artideckInstall(protocol.ArtideckInstallInput{Harnesses: []string{"agy"}})
	if err == nil || !strings.Contains(err.Error(), "Native registration rejected") {
		t.Fatalf("expected the actual target failure, got %v", err)
	}
}

func TestParseNodeVersionOK(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"v22.14.0", true},
		{"v20.12.0", true},
		{"v20.11.9", false},
		{"v18.19.0", false},
		{"", false},
	}
	for _, tc := range cases {
		_, got := parseNodeVersionOK(tc.raw)
		if got != tc.want {
			t.Fatalf("parseNodeVersionOK(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestArtideckThumbnailFetchesAndRasterizesLightAndDarkSVG(t *testing.T) {
	// Fake Artideck Hub serving a real CSS-variable light/dark SVG thumbnail.
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/thumbnail/artboard/ABC123.svg" || r.URL.Query().Get("key") != "thumb-secret" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 360"><style>:root{--bg:#f3f2ee;--paper:#ffffff}@media (prefers-color-scheme: dark){:root{--bg:#191917;--paper:#252522}}</style><rect width="600" height="360" fill="var(--bg)"/><rect x="40" y="40" width="240" height="160" rx="12" fill="var(--paper)"/></svg>`))
	}))
	defer hub.Close()

	home := t.TempDir()
	serverDir := filepath.Join(home, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	port := hub.Listener.Addr().(*net.TCPAddr).Port
	infoBytes, _ := json.Marshal(artideckServerInfo{
		Port:    port,
		PID:     os.Getpid(),
		Version: "1.120.4",
	})
	_ = os.WriteFile(filepath.Join(serverDir, "server-info"), infoBytes, 0o600)
	_ = os.WriteFile(filepath.Join(serverDir, "key"), []byte("thumb-secret"), 0o600)
	t.Setenv("SHIOJI_ARTIDECK_HOME", home)

	// Clear cache before testing.
	artideckThumbCacheMu.Lock()
	clear(artideckThumbCache)
	artideckThumbCacheMu.Unlock()

	srv := &Server{ctx: t.Context()}
	res, err := srv.artideckThumbnail(protocol.ArtideckThumbQuery{Path: "/artboard/ABC123"})
	if err != nil {
		t.Fatalf("artideckThumbnail failed: %v", err)
	}
	if res.LightJPEG == "" || res.DarkJPEG == "" {
		t.Fatalf("expected both LightJPEG and DarkJPEG from Hub SVG thumbnail, got light=%d dark=%d", len(res.LightJPEG), len(res.DarkJPEG))
	}
	if res.LightJPEG == res.DarkJPEG {
		t.Fatal("expected distinct light and dark rasterized thumbnails")
	}
	raw, err := base64.StdEncoding.DecodeString(res.LightJPEG)
	if err != nil || len(raw) < 200 || !strings.HasPrefix(string(raw[:2]), "\xff\xd8") {
		t.Fatalf("expected valid JPEG bytes, err=%v len=%d", err, len(raw))
	}
}
