package worker

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/store"
)

func newArtideckTestServer(t *testing.T, folders ...string) (*Server, domain.Workspace) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := &Server{ctx: t.Context(), store: db}
	if len(folders) == 0 {
		return srv, domain.Workspace{}
	}
	resolved := make([]string, len(folders))
	for i, f := range folders {
		if r, err := filepath.EvalSymlinks(f); err == nil {
			resolved[i] = r
		} else {
			resolved[i] = filepath.Clean(f)
		}
	}
	ws, err := db.CreateWorkspace("ArtideckTest", resolved)
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	return srv, ws
}

func startFakeArtideckListener(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestArtideckStatusListAndHubEnsure(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	binDir := t.TempDir()
	hubPort := startFakeArtideckListener(t)

	// Create fake adeck CLI that responds to --version, config --json, start, and preview open.
	fakeAdeck := filepath.Join(binDir, "adeck")
	script := fmt.Sprintf(`#!/bin/sh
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
    case " $* " in
      *" --artifact artboard/demo-board "*) ;;
      *) echo "unexpected --artifact" >&2; exit 1 ;;
    esac
    echo "Server: RUNNING · reused"
    echo "Open: http://127.0.0.1:%d/artboard/ABC123?key=secret-key-xyz"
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
`, hubPort)
	if err := os.WriteFile(fakeAdeck, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	serverDir := filepath.Join(home, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := json.Marshal(artideckServerInfo{
		Type:        "server-started",
		URL:         fmt.Sprintf("http://127.0.0.1:%d/?key=secret-key-xyz", hubPort),
		Port:        hubPort,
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

	srv, ws := newArtideckTestServer(t, project)

	// 1. Status must report installed, running hub, and never leak key.
	st, err := srv.artideckStatus(protocol.ArtideckStatusQuery{})
	if err != nil {
		t.Fatalf("artideckStatus failed: %v", err)
	}
	if !st.Installed || st.CLIVersion != "1.120.4" || !st.HubRunning || st.HubPort != hubPort || st.AutoPublish {
		t.Fatalf("unexpected artideckStatus: %+v", st)
	}

	// 2. List must discover the artboard, modules, pending choice count, and unread comment count.
	listed, err := srv.artideckList(protocol.ArtideckListQuery{WorkspaceID: ws.ID})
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
	hub, err := srv.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID, Artifact: "artboard/demo-board"})
	if err != nil {
		t.Fatalf("artideckEnsureHub failed: %v", err)
	}
	if hub.Port != hubPort || hub.Key != "secret-key-xyz" || hub.Path != "/artboard/ABC123" || hub.ArtifactID != "ABC123" {
		t.Fatalf("unexpected hub result: %+v", hub)
	}
	// Older desktop clients sent the opaque viewer ID as the project slug.
	legacy, err := srv.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID, Artifact: "artboard/ABC123"})
	if err != nil || legacy.Path != hub.Path {
		t.Fatalf("resolving legacy link failed: path=%q err=%v", legacy.Path, err)
	}
	if _, err := srv.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID, Artifact: "artboard/UNKNOWN_ID"}); err == nil || strings.Contains(err.Error(), "unexpected --artifact") {
		t.Fatalf("unknown ID should be rejected before invoking the CLI: %v", err)
	}

	// 4. PreviewOpen rejects non-loopback URLs and invalid IDs, and accepts localhost.
	if _, err := srv.artideckPreviewOpen(protocol.ArtideckPreviewInput{WorkspaceID: ws.ID, URL: "http://example.com:3000"}); err == nil {
		t.Fatal("expected non-loopback preview URL to be rejected")
	}
	if _, err := srv.artideckPreviewOpen(protocol.ArtideckPreviewInput{WorkspaceID: ws.ID, URL: "http://127.0.0.1:3000", ID: "--evil"}); err == nil {
		t.Fatal("expected flag-like preview ID to be rejected")
	}
	prev, err := srv.artideckPreviewOpen(protocol.ArtideckPreviewInput{WorkspaceID: ws.ID, URL: "http://127.0.0.1:3000", ID: "web"})
	if err != nil {
		t.Fatalf("artideckPreviewOpen failed: %v", err)
	}
	if prev.Port != hubPort || prev.Key != "secret-key-xyz" || prev.Path != "/preview/web" {
		t.Fatalf("unexpected preview result: %+v", prev)
	}
}

func TestArtideckSecurityBoundariesAndWorktreeScope(t *testing.T) {
	mainDir := t.TempDir()
	worktreeDir := t.TempDir()
	outsideDir := t.TempDir()

	// Write a secret file and secret PNG outside the workspace.
	secretText := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretText, []byte("TOP-SECRET-KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	secretPNG := filepath.Join(outsideDir, "secret.png")
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretPNG, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// Malicious artifact inside workspace with symlinked .artifact-id and traversal src in canvas.json.
	artDir := filepath.Join(mainDir, ".artideck", "artifacts", "artboard", "malicious")
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretText, filepath.Join(artDir, ".artifact-id")); err != nil {
		t.Fatal(err)
	}
	relToSecret, err := filepath.Rel(artDir, secretPNG)
	if err != nil {
		t.Fatal(err)
	}
	canvasJSON := fmt.Sprintf(`{"title":"Evil","boards":{"b1":{"type":"image","src":%q}}}`, filepath.ToSlash(relToSecret))
	if err := os.WriteFile(filepath.Join(artDir, "canvas.json"), []byte(canvasJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// Worktree artifact in worktreeDir.
	wtArtDir := filepath.Join(worktreeDir, ".artideck", "artifacts", "document", "wt-doc")
	if err := os.MkdirAll(wtArtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(wtArtDir, ".artifact-id"), []byte("WTID99"), 0o644)
	_ = os.WriteFile(filepath.Join(wtArtDir, "doc.xml"), []byte("<doc><title>Worktree Spec</title></doc>"), 0o644)

	srv, ws := newArtideckTestServer(t, mainDir)
	resolvedWT := worktreeDir
	if r, err := filepath.EvalSymlinks(worktreeDir); err == nil {
		resolvedWT = r
	}
	op, err := srv.store.Accept(domain.Submission{
		OperationID: "wt-session-op",
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		Text:        "Worktree session",
	}, domain.LaunchContext{
		CWD: resolvedWT,
	})
	if err != nil {
		t.Fatalf("accept worktree session: %v", err)
	}

	// 1. Out-of-workspace ProjectDir must be rejected.
	if _, err := srv.artideckList(protocol.ArtideckListQuery{ProjectDir: outsideDir}); err == nil {
		t.Fatal("expected unregistered ProjectDir to be rejected")
	}
	if _, err := srv.artideckList(protocol.ArtideckListQuery{WorkspaceID: ws.ID, ProjectDir: outsideDir}); err == nil {
		t.Fatal("expected mismatched WorkspaceID+ProjectDir to be rejected")
	}

	// 2. Symlink .artifact-id and traversal image src must not leak outside data.
	listed, err := srv.artideckList(protocol.ArtideckListQuery{WorkspaceID: ws.ID})
	if err != nil {
		t.Fatalf("artideckList: %v", err)
	}
	if len(listed.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(listed.Items))
	}
	if listed.Items[0].ArtifactID != "" || strings.Contains(listed.Items[0].Path, "TOP-SECRET") {
		t.Fatalf("symlinked .artifact-id leaked content: %+v", listed.Items[0])
	}
	if listed.Items[0].PreviewJPEG != "" {
		t.Fatalf("traversal canvas.json src leaked external image: len=%d", len(listed.Items[0].PreviewJPEG))
	}

	// 3. Worktree SessionID resolves worktreeDir rather than ws.Folders[0].
	wtList, err := srv.artideckList(protocol.ArtideckListQuery{WorkspaceID: ws.ID, SessionID: op.SessionID})
	if err != nil {
		t.Fatalf("worktree artideckList: %v", err)
	}
	if len(wtList.Items) != 1 || wtList.Items[0].Title != "Worktree Spec" || wtList.Items[0].Path != "/document/WTID99" {
		t.Fatalf("expected worktree artifact, got %+v", wtList.Items)
	}

	// 4. Thumbnail q.Path injection and invalid Artifact refs must be rejected.
	for _, badPath := range []string{"/../../api/secret?x=1#", "/unknown/ABC", "/artboard/a/b", "/artboard/.."} {
		if _, err := srv.artideckThumbnail(protocol.ArtideckThumbQuery{WorkspaceID: ws.ID, Path: badPath}); err == nil {
			t.Fatalf("expected bad thumbnail path %q to be rejected", badPath)
		}
	}
	for _, badArt := range []string{"../etc/passwd", "unknown/foo", "artboard/--flag", "artboard/a/b"} {
		if _, err := srv.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID, Artifact: badArt}); err == nil {
			t.Fatalf("expected bad artifact ref %q to be rejected", badArt)
		}
	}

	// 5. Dead port with live PID must not be treated as alive.
	home := t.TempDir()
	serverDir := filepath.Join(home, "server")
	_ = os.MkdirAll(serverDir, 0o700)
	deadLn, _ := net.Listen("tcp", "127.0.0.1:0")
	deadPort := deadLn.Addr().(*net.TCPAddr).Port
	_ = deadLn.Close()
	infoBytes, _ := json.Marshal(artideckServerInfo{Port: deadPort, PID: os.Getpid()})
	_ = os.WriteFile(filepath.Join(serverDir, "server-info"), infoBytes, 0o600)
	t.Setenv("SHIOJI_ARTIDECK_HOME", home)
	if _, _, alive := readArtideckServerInfo(); alive {
		t.Fatal("expected dead port with live PID not to be reported alive")
	}
}

func TestArtideckHubEnsurePreservesRunningListener(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	port := startFakeArtideckListener(t)
	serverDir := filepath.Join(home, "server")
	if err := os.Mkdir(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := json.Marshal(artideckServerInfo{PID: os.Getpid(), Port: port, Host: "0.0.0.0", URLHost: "192.168.1.8"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "server-info"), info, 0o600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
  stop) touch "$SHIOJI_ARTIDECK_HOME/restarted"; exit 0 ;;
  start)
    if echo " $* " | grep -q -- ' --host 127.0.0.1 ' ||
       { [ -e "$SHIOJI_ARTIDECK_HOME/restarted" ] &&
         ! echo " $* " | grep -q -- ' --host 0.0.0.0 --url-host 192.168.1.8 '; }; then
      printf '%%s\n' 'Start · failed' 'E_COMMAND_FAILED: opening the board replaced the LAN listener' >&2
      exit 1
    fi
    printf '%%s\n' '{"schema":"ryugi.cli/v1","command":"start","outcome":"success","data":{"url":"http://192.168.1.8:%d/artboard/ABC123"}}'
    ;;
esac
`, port)
	cli := filepath.Join(t.TempDir(), "adeck")
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHIOJI_ARTIDECK_BIN", cli)
	t.Setenv("SHIOJI_ARTIDECK_HOME", home)
	worker, ws := newArtideckTestServer(t, project)
	for _, restart := range []bool{false, true} {
		res, err := worker.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID, Artifact: "artboard/example", Restart: restart})
		if err != nil || res.HubHost != "0.0.0.0" || res.HubURLHost != "192.168.1.8" || res.Path != "/artboard/ABC123" {
			t.Fatalf("restart=%t: got %+v, %v", restart, res, err)
		}
	}
}

func TestArtideckHubSpecificListener(t *testing.T) {
	// A listener on a single interface need not be reachable on 127.0.0.1.
	// Use IPv6 loopback so this also runs on hosts without a LAN connection.
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/thumbnail/artboard/ABC123.svg":
			if r.URL.Query().Get("key") != "test-key" {
				http.Error(w, "missing key", http.StatusForbidden)
				return
			}
			fmt.Fprint(w, "<svg/>")
		case "/artboard/ABC123":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	hub.Listener.Close()
	hub.Listener = ln
	hub.Start()
	defer hub.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	home := t.TempDir()
	serverDir := filepath.Join(home, "server")
	if err := os.Mkdir(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	info := artideckServerInfo{PID: os.Getpid(), Host: "::1", Port: port, URLHost: "192.0.2.1", URL: hub.URL + "/?key=test-key"}
	writeInfo := func() {
		t.Helper()
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(serverDir, "server-info"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeInfo()
	t.Setenv("SHIOJI_ARTIDECK_HOME", home)
	cli := filepath.Join(t.TempDir(), "adeck")
	if err := os.WriteFile(cli, []byte(`#!/bin/sh
case " $* " in *" --host "*) exit 1 ;; esac
echo 'Open: http://[::1]/artboard/ABC123'
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHIOJI_ARTIDECK_BIN", cli)
	s, ws := newArtideckTestServer(t, t.TempDir())
	if _, _, alive := readArtideckServerInfo(); !alive {
		t.Fatal("specific listener incorrectly reported offline")
	}
	if svg := fetchArtideckHubSVG(t.Context(), "artboard", "ABC123", time.Second); svg != "<svg/>" {
		t.Fatalf("specific listener thumbnail: %q", svg)
	}
	var firstPort int
	for range 2 {
		res, err := s.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID, Artifact: "artboard/example"})
		if err != nil {
			t.Fatal(err)
		}
		if res.ListenerPort != port {
			t.Fatalf("lost original Hub port: %d", res.ListenerPort)
		}
		if firstPort != 0 && firstPort != res.Port {
			t.Fatal("second open did not reuse the loopback listener")
		}
		firstPort = res.Port
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", res.Port, res.Path))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("board status: %d", resp.StatusCode)
		}
	}

	// A stale nonlocal binding must never redirect a key to another machine,
	// or cause an unrelated loopback listener on the same port to look alive.
	info.Host = "192.0.2.1"
	info.Port = firstPort
	writeInfo()
	if _, _, alive := readArtideckServerInfo(); alive {
		t.Fatal("accepted a foreign listener")
	}

	info.Host = "127.0.0.1"
	info.Port = startFakeArtideckListener(t)
	writeInfo()
	res, err := s.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID})
	if err != nil || res.Port != info.Port {
		t.Fatalf("return to loopback: port=%d err=%v", res.Port, err)
	}
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", firstPort), time.Second); err == nil {
		conn.Close()
		t.Fatal("old relay is still accepting connections")
	}
}

func TestArtideckHubEnsureReturnsCLIErrorDetails(t *testing.T) {
	cli := filepath.Join(t.TempDir(), "adeck")
	script := `#!/bin/sh
case " $* " in
  *" --json "*) printf '%s\n' '{"schema":"ryugi.cli/v1","command":"start","outcome":"error","error":{"code":"E_COMMAND_FAILED","message":"Project cannot be registered"}}' ;;
  *) printf '%s\n' 'Start · failed' 'E_COMMAND_FAILED: Project cannot be registered' ;;
esac
exit 1
`
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHIOJI_ARTIDECK_HOME", t.TempDir())
	t.Setenv("SHIOJI_ARTIDECK_BIN", cli)
	worker, ws := newArtideckTestServer(t, t.TempDir())
	_, err := worker.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: ws.ID})
	if err == nil || !strings.Contains(err.Error(), "Project cannot be registered") {
		t.Fatalf("missing CLI cause: %v", err)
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
			res, err := srv.artideckInstall(protocol.ArtideckInstallInput{Mode: "artifacts"})
			if err != nil || res.Error != "" {
				t.Fatalf("install failed: err=%v res.Error=%q", err, res.Error)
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

func TestArtideckInstallReportsTargetFailureWithLogOverWireAndRejectsInvalidHarnesses(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("PATH", "/usr/bin:/bin")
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

	// Invalid harness / mode must be rejected before running npx.
	if _, err := srv.artideckInstall(protocol.ArtideckInstallInput{Harnesses: []string{"--evil"}}); err == nil {
		t.Fatal("expected invalid harness to be rejected")
	}
	if _, err := srv.artideckInstall(protocol.ArtideckInstallInput{Mode: "bogus"}); err == nil {
		t.Fatal("expected invalid mode to be rejected")
	}

	// Failure returns structured ArtideckInstallResult with Error + Log + Command so wire serialization keeps it.
	res, err := srv.artideckInstall(protocol.ArtideckInstallInput{Harnesses: []string{"agy"}})
	if err != nil {
		t.Fatalf("expected structured failure result, got transport error: %v", err)
	}
	if !strings.Contains(res.Error, "Native registration rejected") {
		t.Fatalf("expected target failure in res.Error, got %+v", res)
	}
	if !strings.Contains(res.Log, "Detecting installed CLI integrations") {
		t.Fatalf("expected install log preserved in res.Log, got %q", res.Log)
	}
	if res.Command == "" {
		t.Fatal("expected command preserved in res.Command")
	}
}

func TestArtideckUpdateUsesRegisteredProjectAndReportsPartialFailure(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	artideckHome := filepath.Join(home, ".artideck")
	serverDir := filepath.Join(artideckHome, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	registry := fmt.Sprintf(`{"projects":[{"dir":"/","lastUsedAt":3},{"dir":%q,"lastUsedAt":2},{"dir":%q,"lastUsedAt":1}]}`,
		filepath.Join(home, "removed"), project)
	if err := os.WriteFile(filepath.Join(serverDir, "projects.json"), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(home, "adeck")
	script := `#!/bin/sh
case "$1" in
  update)
    printf '%s\n' "$@" >&2
    echo '{"schema":"ryugi.cli/v1","command":"update","outcome":"partial","data":{"status":"updated","plugins":[{"harness":"agy","status":"failed","error":"Native registration rejected"}],"daemon":{"status":"failed","error":"Download timed out"},"hub":{"status":"failed","error":"Server restart failed"}}}'
    exit 5
    ;;
  --version) echo "artideck 1.146.1" ;;
esac
`
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SHIOJI_ARTIDECK_HOME", artideckHome)
	t.Setenv("SHIOJI_ARTIDECK_BIN", cli)
	t.Setenv("RYUGI_SERVER_HOME", "")

	srv := &Server{ctx: t.Context()}
	res, err := srv.artideckInstall(protocol.ArtideckInstallInput{Update: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Log, "--project-dir\n"+project+"\n") {
		t.Errorf("expected the registered project in CLI arguments, got %q", res.Log)
	}
	for _, reason := range []string{"Native registration rejected", "Download timed out", "Server restart failed"} {
		if !strings.Contains(res.Error, reason) {
			t.Errorf("expected %q in update diagnostic, got %q", reason, res.Error)
		}
	}
	if res.Status.CLIVersion != "1.146.1" {
		t.Errorf("expected installed CLI version after a partial update, got %q", res.Status.CLIVersion)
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

func TestNVMNodeBinDirResolution(t *testing.T) {
	writeFakeNode := func(t *testing.T, nvmDir, version string) string {
		t.Helper()
		binDir := filepath.Join(nvmDir, "versions", "node", version, "bin")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, "node"), []byte("#!/bin/sh\necho "+version+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return binDir
	}

	writeAlias := func(t *testing.T, nvmDir, rel, value string) {
		t.Helper()
		p := filepath.Join(nvmDir, "alias", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name             string
		aliases          map[string]string
		wantVersion      string
		wantPreferSystem bool
	}{
		{
			name:        "default node resolves highest semver",
			aliases:     map[string]string{"default": "node"},
			wantVersion: "v26.7.0",
		},
		{
			name:        "default major prefix picks highest matching major",
			aliases:     map[string]string{"default": "22"},
			wantVersion: "v22.14.0",
		},
		{
			name:        "default chained lts alias resolves through lts/*",
			aliases:     map[string]string{"default": "lts/*", "lts/*": "lts/jod", "lts/jod": "v22.14.0"},
			wantVersion: "v22.14.0",
		},
		{
			name:        "default exact version",
			aliases:     map[string]string{"default": "v20.12.0"},
			wantVersion: "v20.12.0",
		},
		{
			name:             "default system prefers system PATH with nvm fallback",
			aliases:          map[string]string{"default": "system"},
			wantVersion:      "v26.7.0",
			wantPreferSystem: true,
		},
		{
			name:        "missing default falls back to highest installed",
			aliases:     nil,
			wantVersion: "v26.7.0",
		},
		{
			name:        "cyclic alias falls back safely to highest installed",
			aliases:     map[string]string{"default": "loop-a", "loop-a": "loop-b", "loop-b": "loop-a"},
			wantVersion: "v26.7.0",
		},
		{
			name:        "traversal alias is ignored and falls back safely",
			aliases:     map[string]string{"default": "../outside"},
			wantVersion: "v26.7.0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nvmDir := t.TempDir()
			bins := map[string]string{
				"v18.20.8": writeFakeNode(t, nvmDir, "v18.20.8"),
				"v20.12.0": writeFakeNode(t, nvmDir, "v20.12.0"),
				"v22.11.0": writeFakeNode(t, nvmDir, "v22.11.0"),
				"v22.14.0": writeFakeNode(t, nvmDir, "v22.14.0"),
				"v26.7.0":  writeFakeNode(t, nvmDir, "v26.7.0"),
			}
			// Incomplete version without bin/node must be ignored.
			if err := os.MkdirAll(filepath.Join(nvmDir, "versions", "node", "v99.0.0", "bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			for rel, val := range tc.aliases {
				writeAlias(t, nvmDir, rel, val)
			}
			gotBin, gotPreferSystem := nvmNodeBinDir(nvmDir)
			if gotBin != bins[tc.wantVersion] || gotPreferSystem != tc.wantPreferSystem {
				t.Fatalf("nvmNodeBinDir() = (%q, %v), want (%q, %v)", gotBin, gotPreferSystem, bins[tc.wantVersion], tc.wantPreferSystem)
			}
		})
	}
}

func TestArtideckStatusAndUpdateResolveNodeFromNVM(t *testing.T) {
	home := t.TempDir()
	// Use a clean fake login shell that does not export nvm into PATH
	// (simulating lazy-loaded nvm or a minimal LaunchAgent environment).
	fakeShell := filepath.Join(home, "clean-shell")
	if err := os.WriteFile(fakeShell, []byte("#!/bin/sh\nexport PATH=/usr/bin:/bin\nexec /bin/sh -c \"$2\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Install an older and newer Node under $HOME/.nvm with alias/default=node.
	for _, ver := range []string{"v18.20.8", "v22.14.0"} {
		nodeBinDir := filepath.Join(home, ".nvm", "versions", "node", ver, "bin")
		if err := os.MkdirAll(nodeBinDir, 0o700); err != nil {
			t.Fatal(err)
		}
		nodeScript := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "%s"
  exit 0
fi
script="$1"
shift
exec /bin/sh "$script" "$@"
`, ver)
		if err := os.WriteFile(filepath.Join(nodeBinDir, "node"), []byte(nodeScript), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, ".nvm", "alias"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "default"), []byte("node\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Install adeck in $HOME/.local/bin with #!/usr/bin/env node just like the real launcher.
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o700); err != nil {
		t.Fatal(err)
	}
	adeckScript := `#!/usr/bin/env node
case "$1" in
  --version)
    echo "1.140.0"
    ;;
  config)
    echo '{"schema":"ryugi.cli/v1","data":{"autoPublish":"off","effective":"off"}}'
    ;;
  doctor)
    echo '{"schema":"ryugi.cli/v1","command":"doctor","data":{"checks":[{"component":"codex","status":"ok"},{"component":"codex hook","status":"ok"}]}}'
    ;;
  update)
    echo '{"schema":"ryugi.cli/v1","command":"update","outcome":"success","data":{}}'
    ;;
  *)
    echo "ok"
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(localBin, "adeck"), []byte(adeckScript), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", fakeShell)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("NVM_DIR", "")
	t.Setenv("NVM_BIN", "")
	t.Setenv("SHIOJI_ARTIDECK_HOME", filepath.Join(home, ".artideck"))
	t.Setenv("SHIOJI_ARTIDECK_BIN", "")

	srv := &Server{ctx: t.Context()}

	st, err := srv.artideckStatus(protocol.ArtideckStatusQuery{})
	if err != nil {
		t.Fatalf("artideckStatus failed: %v", err)
	}
	if !st.NodeOK || st.NodeVersion != "v22.14.0" {
		t.Fatalf("expected nvm default Node v22.14.0, got NodeVersion=%q NodeOK=%v", st.NodeVersion, st.NodeOK)
	}
	if !st.Installed || st.CLIVersion != "1.140.0" {
		t.Fatalf("expected adeck launched via #!/usr/bin/env node, got %+v", st)
	}

	res, err := srv.artideckInstall(protocol.ArtideckInstallInput{Update: true})
	if err != nil || res.Error != "" {
		t.Fatalf("artideck update failed: err=%v res=%+v", err, res)
	}
	if !res.Status.NodeOK || res.Status.CLIVersion != "1.140.0" {
		t.Fatalf("unexpected post-update status: %+v", res.Status)
	}
}

func TestArtideckEnvInheritsLoginShellPath(t *testing.T) {
	home := t.TempDir()
	customNodeDir := filepath.Join(home, "custom-fnm-node", "bin")
	if err := os.MkdirAll(customNodeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customNodeDir, "node"), []byte("#!/bin/sh\necho v24.1.0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeShell := filepath.Join(home, "login-shell")
	shellScript := fmt.Sprintf("#!/bin/sh\nexport PATH=%q:/usr/bin:/bin\nexec /bin/sh -c \"$2\"\n", customNodeDir)
	if err := os.WriteFile(fakeShell, []byte(shellScript), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", fakeShell)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("NVM_DIR", "")
	t.Setenv("NVM_BIN", "")

	env := artideckEnv(t.Context())
	gotNode := artideckLookPath(env, "node")
	wantNode := filepath.Join(customNodeDir, "node")
	if gotNode != wantNode {
		t.Fatalf("artideckLookPath(node) = %q, want %q", gotNode, wantNode)
	}
}

func TestArtideckStatusSkipsSlowDoctorProbe(t *testing.T) {
	home := t.TempDir()
	binDir := t.TempDir()
	hubPort := startFakeArtideckListener(t)

	fakeAdeck := filepath.Join(binDir, "adeck")
	script := `#!/bin/sh
case "$1" in
  --version)
    echo "artideck 1.120.4"
    ;;
  config)
    echo '{"schema":"ryugi.cli/v1","data":{"autoPublish":"off","effective":"off"}}'
    ;;
  doctor)
    sleep 30
    ;;
  *)
    echo "ok"
    ;;
esac
`
	if err := os.WriteFile(fakeAdeck, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	serverDir := filepath.Join(home, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := json.Marshal(artideckServerInfo{
		Type:        "server-started",
		URL:         fmt.Sprintf("http://127.0.0.1:%d/?key=secret-key-xyz", hubPort),
		Port:        hubPort,
		Version:     "1.144.0",
		PID:         os.Getpid(),
		Host:        "0.0.0.0",
		URLHost:     "10.0.0.2",
		CloudOrigin: "https://artideck.dev",
	})
	if err := os.WriteFile(filepath.Join(serverDir, "server-info"), infoBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SHIOJI_ARTIDECK_HOME", home)
	t.Setenv("SHIOJI_ARTIDECK_BIN", fakeAdeck)

	srv := &Server{ctx: t.Context()}
	start := time.Now()
	st, err := srv.artideckStatus(protocol.ArtideckStatusQuery{})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("artideckStatus failed: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("artideckStatus took %s; must not invoke slow doctor probe", elapsed)
	}
	if !st.Installed || st.CLIVersion != "1.120.4" || !st.HubRunning || st.HubPort != hubPort {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestArtideckQuickStatusChecksBinaryWithoutSubprocesses(t *testing.T) {
	home := t.TempDir()
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o700); err != nil {
		t.Fatal(err)
	}
	// Put a hanging `artideck` binary AND a hanging `node` binary in ~/.local/bin.
	// Quick status must only inspect command presence + server-info without executing either.
	hanging := "#!/bin/sh\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(localBin, "artideck"), []byte(hanging), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localBin, "node"), []byte(hanging), 0o700); err != nil {
		t.Fatal(err)
	}
	hubPort := startFakeArtideckListener(t)
	serverDir := filepath.Join(home, ".artideck", "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := json.Marshal(artideckServerInfo{
		Type:    "server-started",
		Port:    hubPort,
		Version: "1.144.0",
		PID:     os.Getpid(),
		Host:    "127.0.0.1",
	})
	if err := os.WriteFile(filepath.Join(serverDir, "server-info"), infoBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SHIOJI_ARTIDECK_HOME", filepath.Join(home, ".artideck"))
	t.Setenv("SHIOJI_ARTIDECK_BIN", "")

	srv := &Server{ctx: t.Context()}
	start := time.Now()
	st, err := srv.artideckStatus(protocol.ArtideckStatusQuery{Quick: true})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("quick artideckStatus failed: %v", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("quick artideckStatus took %s, expected near-instant non-subprocess check", elapsed)
	}
	if !st.Installed || filepath.Base(st.CLIPath) != "artideck" || !st.HubRunning || st.HubPort != hubPort {
		t.Fatalf("unexpected quick status: %+v", st)
	}
}

func TestArtideckCardSessionScopeSingleArtifactAndSingleThemePreview(t *testing.T) {
	mainDir := t.TempDir()
	otherWorktree := t.TempDir()

	// Main workspace has an artboard and a document.
	boardDir := filepath.Join(mainDir, ".artideck", "artifacts", "artboard", "home-board")
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(boardDir, ".artifact-id"), []byte("BOARD1"), 0o644)
	_ = os.WriteFile(filepath.Join(boardDir, "canvas.json"), []byte(`{"title":"Home Artboard","pages":[{"id":"p1","name":"Main"}],"boards":{"b1":{"type":"html"}},"groups":{"g1":{"choose":true}}}`), 0o644)

	docDir := filepath.Join(mainDir, ".artideck", "artifacts", "document", "spec-doc")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(docDir, ".artifact-id"), []byte("DOC1"), 0o644)
	_ = os.WriteFile(filepath.Join(docDir, "doc.xml"), []byte(`<doc><h1>Android Plan</h1><p>Summary body</p></doc>`), 0o644)

	// Another worktree has a separate artboard ID that must NOT be leaked through mainDir's workspace query.
	otherDir := filepath.Join(otherWorktree, ".artideck", "artifacts", "artboard", "secret-board")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(otherDir, ".artifact-id"), []byte("OTHER99"), 0o644)
	_ = os.WriteFile(filepath.Join(otherDir, "canvas.json"), []byte(`{"title":"Other Worktree Board"}`), 0o644)

	var hubHits []string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hubHits = append(hubHits, r.URL.Path)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 360"><style>:root{--bg:#f3f2ee;--paper:#ffffff}@media (prefers-color-scheme: dark){:root{--bg:#191917;--paper:#252522}}</style><rect width="600" height="360" fill="var(--bg)"/><rect x="40" y="40" width="240" height="160" rx="12" fill="var(--paper)"/></svg>`))
	}))
	defer hub.Close()

	artHome := t.TempDir()
	serverDir := filepath.Join(artHome, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := json.Marshal(artideckServerInfo{
		Port:    hub.Listener.Addr().(*net.TCPAddr).Port,
		PID:     os.Getpid(),
		Version: "1.144.0",
	})
	_ = os.WriteFile(filepath.Join(serverDir, "server-info"), infoBytes, 0o600)
	_ = os.WriteFile(filepath.Join(serverDir, "key"), []byte("card-secret"), 0o600)
	t.Setenv("SHIOJI_ARTIDECK_HOME", artHome)

	srv, ws := newArtideckTestServer(t, mainDir)

	// 1. Out-of-scope artifact ID must NOT return metadata AND must NOT hit the device-wide Hub.
	outOfScope, err := srv.artideckCard(protocol.ArtideckCardQuery{
		WorkspaceID:    ws.ID,
		Path:           "/artboard/OTHER99",
		Theme:          "dark",
		IncludePreview: true,
	})
	if err != nil {
		t.Fatalf("unexpected error for out-of-scope lookup: %v", err)
	}
	if outOfScope.Meta != nil || outOfScope.PreviewJPEG != "" || len(hubHits) != 0 {
		t.Fatalf("out-of-scope artifact leaked or hit Hub: res=%+v hubHits=%v", outOfScope, hubHits)
	}

	// 2. Document card with IncludePreview=false returns fresh metadata without hitting Hub.
	docCard, err := srv.artideckCard(protocol.ArtideckCardQuery{
		WorkspaceID:    ws.ID,
		Path:           "/document/DOC1",
		IncludePreview: false,
	})
	if err != nil {
		t.Fatalf("doc artideckCard failed: %v", err)
	}
	if docCard.Meta == nil || docCard.Meta.Title != "Android Plan" || docCard.PreviewJPEG != "" || len(hubHits) != 0 {
		t.Fatalf("unexpected docCard=%+v hubHits=%v", docCard, hubHits)
	}

	// 3. Visual artboard card with IncludePreview=true returns metadata + single active-theme preview.
	darkCard, err := srv.artideckCard(protocol.ArtideckCardQuery{
		WorkspaceID:    ws.ID,
		Path:           "/artboard/BOARD1",
		Theme:          "dark",
		IncludePreview: true,
	})
	if err != nil {
		t.Fatalf("dark artideckCard failed: %v", err)
	}
	if darkCard.Meta == nil || darkCard.Meta.Title != "Home Artboard" || darkCard.Meta.PendingChoices != 1 || darkCard.PreviewJPEG == "" || darkCard.Theme != "dark" {
		t.Fatalf("unexpected darkCard: meta=%+v theme=%q jpegLen=%d", darkCard.Meta, darkCard.Theme, len(darkCard.PreviewJPEG))
	}
	lightCard, err := srv.artideckCard(protocol.ArtideckCardQuery{
		WorkspaceID:    ws.ID,
		Path:           "/artboard/BOARD1",
		Theme:          "light",
		IncludePreview: true,
	})
	if err != nil {
		t.Fatalf("light artideckCard failed: %v", err)
	}
	if lightCard.PreviewJPEG == "" || lightCard.PreviewJPEG == darkCard.PreviewJPEG {
		t.Fatalf("expected distinct light and dark card previews")
	}

	// 4. Mismatched slug and path ID must be rejected as unresolved inside the validated root.
	mismatch, err := srv.artideckCard(protocol.ArtideckCardQuery{
		WorkspaceID: ws.ID,
		Artifact:    "artboard/home-board",
		Path:        "/artboard/OTHER99",
	})
	if err != nil || mismatch.Meta != nil {
		t.Fatalf("expected mismatched slug/id to resolve empty, got res=%+v err=%v", mismatch, err)
	}

	// 5. ID->slug cache hits after lookup and recovers cleanly if the artifact directory is renamed.
	resolvedProjectDir, err := srv.resolveArtideckProjectDir(ws.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if cached := srv.lookupArtideckSlugCache(resolvedProjectDir, "artboard", "BOARD1"); cached != "home-board" {
		t.Fatalf("expected cached slug home-board for BOARD1, got %q", cached)
	}
	if err := os.Rename(filepath.Join(mainDir, ".artideck", "artifacts", "artboard", "home-board"),
		filepath.Join(mainDir, ".artideck", "artifacts", "artboard", "home-board-renamed")); err != nil {
		t.Fatal(err)
	}
	renamedCard, err := srv.artideckCard(protocol.ArtideckCardQuery{
		WorkspaceID:    ws.ID,
		Path:           "/artboard/BOARD1",
		IncludePreview: false,
	})
	if err != nil || renamedCard.Meta == nil || renamedCard.Meta.Slug != "home-board-renamed" {
		t.Fatalf("expected stale ID cache to fall back and update slug after rename, got res=%+v err=%v", renamedCard, err)
	}
	if cached := srv.lookupArtideckSlugCache(resolvedProjectDir, "artboard", "BOARD1"); cached != "home-board-renamed" {
		t.Fatalf("expected refreshed cached slug home-board-renamed, got %q", cached)
	}
}
