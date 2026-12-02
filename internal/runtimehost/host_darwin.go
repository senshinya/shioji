// Package runtimehost implements the headless execution and Tailnet network
// service host modes shared by Shioji.app (Contents/MacOS/shioji) and the
// standalone Shioji Runtime.app (Contents/MacOS/shioji-runtime).
package runtimehost

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"shioji/internal/background"
	"shioji/internal/supervisor"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
	"shioji/internal/worker"
	"syscall"
	"time"
)

// IsHelper reports whether args invoke one of the embedded execution or
// Tailnet network host modes. Must be checked after background.IsHelper and
// before GUI initialization so background services never touch AppKit or Dock.
func IsHelper(args []string) bool {
	return background.IsRuntimeHostArgs(args)
}

// Run executes the requested runtime or network host command for args.
func Run(args []string) error {
	fs := flag.NewFlagSet("shioji-runtime", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	action := fs.String("action", "status", "status, register or unregister")
	serve := fs.Bool("serve", false, "Run the user-owned execution service")
	onDemand := fs.Bool("on-demand", false, "Run without enabling login startup")
	executionDescribe := fs.Bool("execution-describe", false, "Describe the execution host without opening state")
	stateDir := fs.String("state-dir", "", "Private worker directory (defaults to the current user)")
	plist := fs.String("plist", background.PlistName, "Bundled launch agent plist name")
	networkServe := fs.Bool("network-serve", false, "Run the independent local network service")
	networkDescribe := fs.Bool("network-describe", false, "Describe the network service without opening state")
	networkPreflight := fs.Bool("network-preflight", false, "Read-only check of an existing network identity")
	networkAuthorize := fs.Bool("network-authorize", false, "Allow the native Keychain access prompt during explicit preflight")
	networkDirectory := fs.String("network-dir", "", "Private network identity directory")
	networkPrepare := fs.Bool("network-prepare", false, "Complete a network host handoff independently of the GUI")
	networkSilent := fs.Bool("network-silent", false, "Perform non-interactive host handoff without prompting Keychain")
	networkCandidate := fs.String("network-candidate", "", "Verified candidate network host")
	networkWorker := fs.String("network-worker", "", "Bundled worker locating the signed runtime")
	networkOperation := fs.String("network-operation", "", "Network preparation operation identifier")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *executionDescribe {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Version int
			Role    string
		}{1, "execution"})
	}
	if *networkDescribe {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Version int
			Role    string
		}{1, "network"})
	}
	if *networkServe || *networkPreflight || *networkPrepare {
		dir := *networkDirectory
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			dir = filepath.Join(home, "Library", "Application Support", "Shioji", "client", "tailnet")
		}
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("网络身份目录必须是绝对路径")
		}
		if *networkPrepare {
			if len(*networkOperation) != 32 {
				return fmt.Errorf("网络准备操作标识无效")
			}
			if _, err := hex.DecodeString(*networkOperation); err != nil {
				return fmt.Errorf("网络准备操作标识无效")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			var err error
			if *networkSilent {
				err = transport.PrepareNetworkHostSilent(ctx, dir, *networkWorker, *networkCandidate)
			} else {
				err = transport.PrepareNetworkHost(ctx, dir, *networkWorker, *networkCandidate)
			}
			if written := transport.CompleteNetworkPreparation(dir, *networkOperation, err); written != nil {
				return written
			}
			return err
		}
		if err := transport.CheckLegacyNetworkOwners(dir); err != nil {
			return err
		}
		if !*networkAuthorize || *networkServe {
			if err := tailnet.DisableKeychainInteraction(); err != nil {
				return err
			}
		}
		if *networkPreflight {
			if err := tailnet.CheckIdentity(dir, func() ([]byte, error) { return tailnet.IdentityKey(dir, false) }); err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(struct {
				Version int
				Ready   bool
			}{1, true})
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return tailnet.Serve(ctx, tailnet.New(dir, func() ([]byte, error) { return tailnet.IdentityKey(dir, true) }))
	}
	if filepath.Base(*plist) != *plist {
		return fmt.Errorf("无效的后台服务标识")
	}
	if !*serve {
		state, err := background.Manage(*action, *plist)
		if err != nil && state.Message == "" {
			state.Message = err.Error()
		}
		_ = json.NewEncoder(os.Stdout).Encode(state)
		return err
	}
	directory, err := worker.DefaultDirectory()
	if *stateDir != "" {
		directory = *stateDir
		if !filepath.IsAbs(directory) {
			return fmt.Errorf("worker directory must be absolute")
		}
	}
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(executable), "shioji-worker")
	build, err := transport.ActiveWorkerBuild(directory)
	if err != nil {
		return err
	}
	if pending, ok, e := supervisor.PendingInstallation(directory); e != nil {
		return e
	} else if ok {
		build = pending.Input.BuildID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if build != "" {
		if _, err = transport.VerifyStagedWorker(ctx, directory, build); err != nil {
			return err
		}
		path, err = transport.StagedWorkerPath(directory, build)
	} else {
		_, err = transport.InspectWorker(ctx, path)
	}
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Keep the host app as the macOS responsible application while executing the
	// selected worker's supervisor implementation rather than frozen host code.
	cmdArgs := []string{"--state-dir", directory, "--codex", transport.ExistingCodex()}
	if !*onDemand {
		cmdArgs = append(cmdArgs, "--managed-service")
	}
	command := exec.Command(path, cmdArgs...)
	command.Env = append(os.Environ(), "SHIOJI_RUNTIME_HOSTED=true")
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = command.Process.Signal(syscall.SIGTERM)
		return <-done
	}
}
