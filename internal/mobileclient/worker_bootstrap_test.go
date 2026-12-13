//go:build darwin && !ios

// This SSH fixture executes the target Mac shell commands on the test host.
package mobileclient

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

func TestMobileBootstrapRecognizesAuthenticatedLegacyOwner(t *testing.T) {
	home := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	host, user := testSigner(t), testSigner(t)
	server := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if ssh.FingerprintSHA256(key) != ssh.FingerprintSHA256(user.PublicKey()) {
			return nil, errors.New("SSH login not authorized")
		}
		return nil, nil
	}}
	server.AddHostKey(host)
	endpoint := Endpoint{Address: bootstrapFixtureSSH(t, ctx, server, home), User: "fixture",
		HostFingerprint: ssh.FingerprintSHA256(host.PublicKey()), WorkerPath: filepath.Join(home, "shioji-worker"), StateDirectory: home}
	if _, _, err := endpoint.Bootstrap(ctx, user, nil); !errors.Is(err, transport.ErrWorkerMissing) {
		t.Fatalf("missing worker did not report ErrWorkerMissing: %v", err)
	}
	for _, test := range []struct {
		name  string
		reply any
		owner string
	}{
		{"legacy frame", protocol.Frame{Type: "worker-legacy", Major: 1, Minor: 3, DeviceID: "legacy-device"}, ""},
		{"verified info", transport.WorkerInfo{Directory: home, Worker: endpoint.WorkerPath, DeviceID: "legacy-device",
			Legacy: &domain.LegacyWorkerInfo{DeviceID: "legacy-device", Major: 1, Minor: 3, OwnerRef: "old-owner", Supported: true}}, "old-owner"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := json.Marshal(test.reply)
			if err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\n[ \"$1\" = --ensure ] || exit 93\nprintf '%s\\n' " + quote(string(raw)) + "\n"
			if err = os.WriteFile(endpoint.WorkerPath, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", endpoint.WorkerPath).CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			verified, info, err := endpoint.Bootstrap(ctx, user, nil)
			if err != nil || verified.DeviceID != "legacy-device" || info.Legacy == nil || info.Legacy.OwnerRef != test.owner {
				t.Fatalf("old service was not recognized: %+v %v", info, err)
			}
			foreign := endpoint
			foreign.DeviceID = "another-enrolled-device"
			if _, _, err := foreign.Bootstrap(ctx, user, nil); err == nil {
				t.Fatal("known route accepted a different old service")
			}
		})
	}
}

func bootstrapFixtureSSH(t *testing.T, ctx context.Context, config *ssh.ServerConfig, home string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var clients sync.WaitGroup
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			clients.Go(func() {
				defer raw.Close()
				stop := context.AfterFunc(ctx, func() { raw.Close() })
				defer stop()
				conn, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(requests)
				incoming := <-channels
				if incoming == nil {
					return
				}
				channel, reqs, err := incoming.Accept()
				if err != nil {
					return
				}
				defer channel.Close()
				req := <-reqs
				var payload struct{ Command string }
				if req == nil || req.Type != "exec" || ssh.Unmarshal(req.Payload, &payload) != nil {
					return
				}
				req.Reply(true, nil)
				remote := strings.ReplaceAll(payload.Command, "/Applications/Shioji.app", home+"/Applications/Shioji.app")
				cmd := exec.CommandContext(ctx, "/bin/sh", "-c", remote)
				cmd.Env = append(os.Environ(), "HOME="+home)
				cmd.Stdin, cmd.Stdout, cmd.Stderr = channel, channel, channel.Stderr()
				_ = cmd.Run()
				channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(cmd.ProcessState.ExitCode())}))
			})
		}
	}()
	t.Cleanup(func() { listener.Close(); <-closed; clients.Wait() })
	return listener.Addr().String()
}
