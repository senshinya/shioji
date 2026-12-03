package mobileclient

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"shioji/internal/portforward"
	"shioji/internal/transport"
)

func TestEndpointDialRouteClassifiesWorkerExitVsTransportDrop(t *testing.T) {
	clientKey := testSigner(t)
	hostKey := testSigner(t)

	startFixture := func(sendExitStatus bool, exitCode uint32) (Endpoint, func()) {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		cfg := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if ssh.FingerprintSHA256(key) != ssh.FingerprintSHA256(clientKey.PublicKey()) {
				return nil, errors.New("untrusted")
			}
			return nil, nil
		}}
		cfg.AddHostKey(hostKey)
		go func() {
			for {
				raw, err := listener.Accept()
				if err != nil {
					return
				}
				go func(raw net.Conn) {
					defer raw.Close()
					sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
					if err != nil {
						return
					}
					defer sconn.Close()
					go ssh.DiscardRequests(reqs)
					for nc := range chans {
						if nc.ChannelType() != "session" {
							_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
							continue
						}
						ch, creqs, err := nc.Accept()
						if err != nil {
							return
						}
						for req := range creqs {
							if req.Type == "exec" {
								_ = req.Reply(true, nil)
								_, _ = ch.Stderr().Write([]byte("worker socket missing\n"))
								if sendExitStatus {
									payload := make([]byte, 4)
									binary.BigEndian.PutUint32(payload, exitCode)
									_, _ = ch.SendRequest("exit-status", false, payload)
								}
								_ = ch.Close()
								return
							}
							_ = req.Reply(false, nil)
						}
					}
				}(raw)
			}
		}()
		ep := Endpoint{
			Address:         listener.Addr().String(),
			User:            "dev",
			WorkerPath:      DefaultWorkerPath,
			HostFingerprint: ssh.FingerprintSHA256(hostKey.PublicKey()),
		}
		return ep, func() { listener.Close() }
	}

	t.Run("remote worker exit code maps to ErrWorkerUnavailable", func(t *testing.T) {
		ep, cleanup := startFixture(true, 1)
		defer cleanup()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := ep.DialRoute(ctx, clientKey, nil)
		if err != nil {
			t.Fatalf("DialRoute: %v", err)
		}
		defer conn.Close()
		_, err = conn.Read(make([]byte, 16))
		if !transport.IsWorkerUnavailable(err) {
			t.Fatalf("expected ErrWorkerUnavailable, got: %v", err)
		}
		if !errors.Is(err, io.EOF) {
			t.Fatalf("expected io.EOF to remain wrapped, got: %v", err)
		}
	})

	t.Run("missing exit status transport drop stays non-worker-unavailable", func(t *testing.T) {
		ep, cleanup := startFixture(false, 0)
		defer cleanup()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := ep.DialRoute(ctx, clientKey, nil)
		if err != nil {
			t.Fatalf("DialRoute: %v", err)
		}
		defer conn.Close()
		_, err = conn.Read(make([]byte, 16))
		if err == nil {
			t.Fatal("expected read error")
		}
		if transport.IsWorkerUnavailable(err) {
			t.Fatalf("unexpected ErrWorkerUnavailable on transport drop: %v", err)
		}
		if !errors.Is(err, io.EOF) {
			t.Fatalf("expected io.EOF to remain wrapped, got: %v", err)
		}
	})

	t.Run("SSH auth rejection stays non-worker-unavailable", func(t *testing.T) {
		ep, cleanup := startFixture(true, 1)
		defer cleanup()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := ep.DialRoute(ctx, testSigner(t), nil)
		if !errors.Is(err, ErrSSHKeyRejected) {
			t.Fatalf("expected ErrSSHKeyRejected, got: %v", err)
		}
		if transport.IsWorkerUnavailable(err) {
			t.Fatalf("auth rejection must not be ErrWorkerUnavailable: %v", err)
		}
	})
}

func TestEndpointDialTCPValidatesInput(t *testing.T) {
	ep := Endpoint{
		Address:         "127.0.0.1:22",
		User:            "dev",
		WorkerPath:      DefaultWorkerPath,
		HostFingerprint: ssh.FingerprintSHA256(testSigner(t).PublicKey()),
	}
	signer := testSigner(t)
	for _, host := range []string{"", "-oBad", "host/path", "host name"} {
		if _, err := ep.DialTCP(context.Background(), signer, nil, host, 8080); err == nil {
			t.Fatalf("expected invalid host %q to fail", host)
		}
	}
	for _, port := range []int{0, 65536} {
		if _, err := ep.DialTCP(context.Background(), signer, nil, "127.0.0.1", port); err == nil {
			t.Fatalf("expected invalid port %d to fail", port)
		}
	}
}

func TestOpenDeviceTCPFallsBackToSSHDirectTCPIPWhenWorkerUnavailable(t *testing.T) {
	clientKey := testSigner(t)
	hostKey := testSigner(t)

	// Start a local echo target that direct-tcpip will connect to.
	echoListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoListener.Close()
	go func() {
		for {
			c, err := echoListener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	echoPort := echoListener.Addr().(*net.TCPAddr).Port

	// In-process SSH server: worker exec exits with code 1, direct-tcpip works.
	sshListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sshListener.Close()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if ssh.FingerprintSHA256(key) != ssh.FingerprintSHA256(clientKey.PublicKey()) {
			return nil, errors.New("untrusted")
		}
		return nil, nil
	}}
	cfg.AddHostKey(hostKey)
	go func() {
		for {
			raw, err := sshListener.Accept()
			if err != nil {
				return
			}
			go func(raw net.Conn) {
				defer raw.Close()
				sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					switch nc.ChannelType() {
					case "session":
						ch, creqs, err := nc.Accept()
						if err != nil {
							return
						}
						go func() {
							defer ch.Close()
							for req := range creqs {
								if req.Type == "exec" {
									_ = req.Reply(true, nil)
									payload := make([]byte, 4)
									binary.BigEndian.PutUint32(payload, 1)
									_, _ = ch.SendRequest("exit-status", false, payload)
									return
								}
								_ = req.Reply(false, nil)
							}
						}()
					case "direct-tcpip":
						var d struct {
							DestHost string
							DestPort uint32
							OrigHost string
							OrigPort uint32
						}
						if err := ssh.Unmarshal(nc.ExtraData(), &d); err != nil {
							_ = nc.Reject(ssh.Prohibited, "bad payload")
							continue
						}
						targetConn, err := net.Dial("tcp4", net.JoinHostPort(d.DestHost, strconv.Itoa(int(d.DestPort))))
						if err != nil {
							_ = nc.Reject(ssh.ConnectionFailed, err.Error())
							continue
						}
						ch, creqs, err := nc.Accept()
						if err != nil {
							targetConn.Close()
							continue
						}
						go ssh.DiscardRequests(creqs)
						go func() {
							defer ch.Close()
							defer targetConn.Close()
							go io.Copy(targetConn, ch)
							_, _ = io.Copy(ch, targetConn)
						}()
					default:
						_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
					}
				}
			}(raw)
		}
	}()

	ep := Endpoint{
		DeviceID:        "dev-1",
		Address:         sshListener.Addr().String(),
		User:            "dev",
		WorkerPath:      DefaultWorkerPath,
		HostFingerprint: ssh.FingerprintSHA256(hostKey.PublicKey()),
	}
	saved := SavedDevice{Endpoint: ep}
	target := portforward.Target{Host: "127.0.0.1", Port: echoPort}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := OpenDeviceTCP(ctx, saved, ep, clientKey, nil, target)
	if err != nil {
		t.Fatalf("OpenDeviceTCP fallback failed: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Fatalf("echo = %q, want ping", buf)
	}

	// Host key mismatch must fail closed without falling back.
	badEp := ep
	badEp.HostFingerprint = ssh.FingerprintSHA256(testSigner(t).PublicKey())
	if _, err := OpenDeviceTCP(ctx, SavedDevice{Endpoint: badEp}, badEp, clientKey, nil, target); err == nil {
		t.Fatal("expected host key mismatch to fail closed")
	}
}
