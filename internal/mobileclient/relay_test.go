package mobileclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"shioji/internal/protocol"
)

func TestRelayThroughAuthenticatedSSH(t *testing.T) {
	for _, pooled := range []bool{false, true} {
		t.Run(fmt.Sprint(pooled), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			key, host := testSigner(t), testSigner(t)
			config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
				if meta.User() != "work" || ssh.FingerprintSHA256(k) != ssh.FingerprintSHA256(key.PublicKey()) {
					return nil, errors.New("unexpected client")
				}
				return nil, nil
			}}
			config.AddHostKey(host)
			gateway := Endpoint{User: "work", Address: listener.Addr().String(), DeviceID: "mac", HostFingerprint: ssh.FingerprintSHA256(host.PublicKey()), WorkerPath: DefaultWorkerPath, StateDirectory: "/test state"}
			target := protocol.RelayTarget{DeviceID: "box", Name: "Devbox"}
			done := make(chan error, 1)
			go func() {
				done <- serveBridgeFixture(listener, config, quote(DefaultWorkerPath)+" --relay-bridge --state-dir '/test state'", func(ch ssh.Channel) error {
					a, b := net.Pipe()
					defer b.Close()
					go func() { io.Copy(a, ch); a.Close() }()
					go func() { io.Copy(ch, a); a.Close() }()
					codec, epoch, err := protocol.Welcome(b, gateway.DeviceID)
					if err != nil {
						return err
					}
					var req protocol.Frame
					if err = codec.Read(&req); err != nil {
						return err
					}
					var id string
					if req.Method != protocol.RelayOpen || req.Epoch != epoch || req.DeviceID != "mac" || json.Unmarshal(req.Body, &id) != nil || id != "box" {
						return errors.New("wrong relay request")
					}
					if err = codec.Write(protocol.Frame{Type: "result", DeviceID: "mac", ID: req.ID, Epoch: epoch}); err != nil {
						return err
					}
					_, _, err = protocol.Welcome(codec.UnwrapConn(b), "box")
					return err
				})
			}()
			var pool *SSHPool
			if pooled {
				pool = NewSSHPool()
				defer pool.CloseAll()
			}
			ep, err := pool.CheckRelay(ctx, gateway, "Work", target, key, nil)
			if err != nil {
				t.Fatal(err)
			}
			if ep.DeviceID != "box" || ep.RelayID != "mac" || ep.TargetName != "Devbox" || ep.RouteID() == gateway.RouteID() {
				t.Fatal(ep)
			}
			if _, err = pool.DialTCP(ctx, ep, key, nil, "localhost", 80); err == nil {
				t.Fatal("opened TCP on gateway")
			}
			if _, err = pool.RelayTargets(ctx, ep, key, nil); err == nil {
				t.Fatal("chained relay accepted")
			}
			if pooled {
				pool.CloseAll()
			}
			select {
			case err = <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
