package protocol_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strings"
	"testing"
)

func TestCodecRejectsOversizedAndTruncatedFrames(t *testing.T) {
	for _, payload := range [][]byte{{0, 16, 0, 1}, {0, 0, 0, 5, '{', '}'}, {0, 0, 0, 0}} {
		var f protocol.Frame
		if err := protocol.NewCodec(bytes.NewReader(payload), &bytes.Buffer{}).Read(&f); err == nil {
			t.Fatalf("accepted malformed frame %v", payload)
		}
	}
	var b bytes.Buffer
	if err := protocol.NewCodec(&b, &b).Write(protocol.Frame{Type: "query", ID: "one", Method: "snapshot"}); err != nil {
		t.Fatal(err)
	}
	if n := binary.BigEndian.Uint32(b.Bytes()[:4]); n != uint32(b.Len()-4) {
		t.Fatal("wrong frame length")
	}
	var f protocol.Frame
	if err := protocol.NewCodec(&b, &b).Read(&f); err != nil || f.ID != "one" {
		t.Fatalf("roundtrip: %+v %v", f, err)
	}
}
func TestHandshakeRejectsWrongVersionDeviceAndNonce(t *testing.T) {
	for _, which := range []string{"major", "device", "nonce"} {
		t.Run(which, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			go func() {
				c := protocol.NewCodec(b, b)
				var f protocol.Frame
				c.Read(&f)
				f.Type = "welcome"
				f.DeviceID = "device-b"
				f.Epoch = "epoch"
				if which == "major" {
					f.Major = 99
				}
				if which == "nonce" {
					f.Nonce = "wrong"
				}
				c.Write(f)
			}()
			target := "device-b"
			if which == "device" {
				target = "device-a"
			}
			if _, err := protocol.Connect(context.Background(), a, target); err == nil {
				t.Fatal("invalid welcome accepted")
			}
		})
	}
}
func TestClientBindsEveryCallToWelcomeEpoch(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	done := make(chan error, 1)
	go func() {
		c := protocol.NewCodec(b, b)
		var hello protocol.Frame
		c.Read(&hello)
		hello.Type = "welcome"
		hello.DeviceID = "device"
		hello.Epoch = "epoch-1"
		c.Write(hello)
		var f protocol.Frame
		err := c.Read(&f)
		if f.Epoch != "epoch-1" || f.DeviceID != "device" || f.Method != "snapshot" {
			err = net.ErrClosed
		}
		f.Type = "result"
		f.Body = []byte(`{"ok":true}`)
		c.Write(f)
		done <- err
	}()
	client, err := protocol.Connect(context.Background(), a, "device")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err = client.Call(context.Background(), "snapshot", nil, &out); err != nil || !out.OK {
		t.Fatalf("call: %v %+v", err, out)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
func TestCodecRejectsOversizedWrites(t *testing.T) {
	var out bytes.Buffer
	err := protocol.NewCodec(&out, &out).Write(protocol.Frame{Type: strings.Repeat("x", protocol.MaxFrame)})
	if err == nil || out.Len() != 0 {
		t.Fatal("oversized write reached transport")
	}
}

func TestWelcomeRetainsActualWorkerBuildWithoutRequiringLegacyMetadata(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			codec := protocol.NewCodec(b, b)
			var hello protocol.Frame
			if codec.Read(&hello) != nil {
				return
			}
			f := map[string]any{"type": "welcome", "major": protocol.Major, "minor": protocol.Minor, "nonce": hello.Nonce, "deviceId": "device", "epoch": "epoch"}
			if metadata {
				f["worker"] = map[string]any{"buildId": "running-build", "revision": "revision", "builtAt": 123, "safeUpdate": true}
			}
			data, _ := json.Marshal(f)
			binary.Write(b, binary.BigEndian, uint32(len(data)))
			b.Write(data)
		}()
		client, err := protocol.Connect(context.Background(), a, "device")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(client)
		var fields map[string]json.RawMessage
		json.Unmarshal(data, &fields)
		if metadata && !bytes.Contains(fields["Worker"], []byte("running-build")) {
			t.Fatal("welcome lost the actual worker build", string(data))
		}
		client.Close()
	}
}

func TestDialReportsLegacyWorkerWithoutSendingCommands(t *testing.T) {
	for _, wrongIdentity := range []bool{false, true} {
		t.Run(fmt.Sprint(wrongIdentity), func(t *testing.T) {
			attempt := 0
			dial := func(context.Context) (net.Conn, error) {
				attempt++
				a, b := net.Pipe()
				go func() {
					defer b.Close()
					codec := protocol.NewCodec(b, b)
					var hello protocol.Frame
					if codec.Read(&hello) != nil || hello.Major != 1 {
						return
					}
					id := "device"
					if wrongIdentity {
						id = "other-device"
					}
					codec.Write(protocol.Frame{Type: "welcome", Major: 1, Minor: 3, Nonce: hello.Nonce, DeviceID: id, Epoch: "old-epoch"})
					var command protocol.Frame
					if codec.Read(&command) == nil {
						t.Error("compatibility probe sent an operation to the legacy worker")
					}
				}()
				return a, nil
			}
			client, err := protocol.Dial(context.Background(), dial, "device")
			if client != nil {
				client.Close()
				t.Fatal("accepted a legacy worker as current")
			}
			var legacy *protocol.LegacyWorkerError
			if wrongIdentity {
				if errors.As(err, &legacy) {
					t.Fatal("accepted another device's legacy identity")
				}
			} else if !errors.As(err, &legacy) || legacy.Minor != 3 || legacy.DeviceID != "device" || strings.Contains(err.Error(), "EOF") {
				t.Fatalf("missing actionable compatibility diagnosis: %v", err)
			}
			if attempt != 2 {
				t.Fatal("unexpected retry count", attempt)
			}
		})
	}
}

type singleWriteRecorder struct {
	writes int
	buf    bytes.Buffer
}

func (r *singleWriteRecorder) Write(p []byte) (int, error) {
	r.writes++
	return r.buf.Write(p)
}

func TestCodecWriteCoalescesHeaderAndBodyIntoSingleWrite(t *testing.T) {
	rec := &singleWriteRecorder{}
	codec := protocol.NewCodec(bytes.NewReader(nil), rec)
	want := protocol.Frame{
		Type:     "call",
		ID:       "req-1",
		Method:   "session.history",
		DeviceID: "dev-1",
		Epoch:    "epoch-1",
		Body:     json.RawMessage(`{"sessionId":"s1","rounds":12}`),
	}
	if err := codec.Write(want); err != nil {
		t.Fatal(err)
	}
	if rec.writes != 1 {
		t.Fatalf("Codec.Write performed %d Write calls, want 1", rec.writes)
	}
	var got protocol.Frame
	if err := protocol.NewCodec(&rec.buf, &bytes.Buffer{}).Read(&got); err != nil {
		t.Fatal(err)
	}
	if got.Type != want.Type || got.ID != want.ID || got.Method != want.Method || string(got.Body) != string(want.Body) {
		t.Fatalf("round-trip mismatch: got %+v want %+v", got, want)
	}
}

func TestZstdCompressionNegotiationAndBackwardCompatibility(t *testing.T) {
	// Case 1: New client + new worker negotiate Zstd and shrink large JSON frames.
	t.Run("negotiated", func(t *testing.T) {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()

		bigPayload := strings.Repeat(`{"kind":"assistant","text":"streaming response chunk with repeated tokens"},`, 200)
		bigBody := json.RawMessage(`[` + strings.TrimSuffix(bigPayload, ",") + `]`)

		done := make(chan error, 1)
		go func() {
			codec, epoch, err := protocol.WelcomeWorkerWithOptions(b, "dev-zstd", "gen-1", domain.WorkerBuild{}, protocol.WelcomeOptions{
				EventStreamVersion:      protocol.EventStreamVersion,
				AttachmentStreamVersion: protocol.AttachmentStreamVersion,
			})
			if err != nil {
				done <- err
				return
			}
			if !codec.ZstdEnabled() {
				done <- errors.New("expected server codec to enable zstd")
				return
			}
			var f protocol.Frame
			if err := codec.Read(&f); err != nil {
				done <- err
				return
			}
			done <- codec.Write(protocol.Frame{
				Type:     "result",
				ID:       f.ID,
				DeviceID: "dev-zstd",
				Epoch:    epoch,
				Body:     bigBody,
			})
		}()

		client, err := protocol.Connect(context.Background(), a, "dev-zstd")
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if client.Compress != protocol.CompressZstd {
			t.Fatalf("client.Compress = %q, want %q", client.Compress, protocol.CompressZstd)
		}
		if client.EventStreamVersion != protocol.EventStreamVersion || client.AttachmentStreamVersion != protocol.AttachmentStreamVersion {
			t.Fatalf("unexpected stream versions: event=%d attachment=%d", client.EventStreamVersion, client.AttachmentStreamVersion)
		}
		var out json.RawMessage
		if err := client.Call(context.Background(), "snapshot", map[string]string{"k": "v"}, &out); err != nil {
			t.Fatal(err)
		}
		if string(out) != string(bigBody) {
			t.Fatalf("decoded payload length = %d, want %d", len(out), len(bigBody))
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})

	// Case 2: Old client (no Compress in hello) connecting to new worker stays uncompressed.
	t.Run("old-client-new-worker", func(t *testing.T) {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()

		done := make(chan error, 1)
		go func() {
			codec, epoch, err := protocol.Welcome(b, "dev-compat")
			if err != nil {
				done <- err
				return
			}
			if codec.ZstdEnabled() {
				done <- errors.New("server enabled zstd for legacy client")
				return
			}
			var f protocol.Frame
			if err := codec.Read(&f); err != nil {
				done <- err
				return
			}
			done <- codec.Write(protocol.Frame{
				Type:     "result",
				ID:       f.ID,
				DeviceID: "dev-compat",
				Epoch:    epoch,
				Body:     json.RawMessage(`{"legacy":true}`),
			})
		}()

		legacyCodec := protocol.NewCodec(a, a)
		if err := legacyCodec.Write(protocol.Frame{Type: "hello", Major: protocol.Major, Nonce: "n1", DeviceID: "dev-compat"}); err != nil {
			t.Fatal(err)
		}
		var welcome protocol.Frame
		if err := legacyCodec.Read(&welcome); err != nil {
			t.Fatal(err)
		}
		if welcome.Compress != "" {
			t.Fatalf("server advertised Compress=%q to legacy client", welcome.Compress)
		}
		if err := legacyCodec.Write(protocol.Frame{Type: "command", ID: "1", Method: "snapshot", DeviceID: "dev-compat", Epoch: welcome.Epoch}); err != nil {
			t.Fatal(err)
		}
		var res protocol.Frame
		if err := legacyCodec.Read(&res); err != nil || string(res.Body) != `{"legacy":true}` {
			t.Fatalf("legacy call result: %+v err=%v", res, err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})

	// Case 3: Unnegotiated codec rejects compressed frames with MSB flag set.
	t.Run("rejects-unexpected-compressed-flag", func(t *testing.T) {
		var wire bytes.Buffer
		enc := protocol.NewCodec(&bytes.Buffer{}, &wire)
		enc.EnableZstd()
		payload := json.RawMessage(`"` + strings.Repeat("compressible-text-", 60) + `"`)
		if err := enc.Write(protocol.Frame{Type: "result", Body: payload}); err != nil {
			t.Fatal(err)
		}
		if wire.Len() >= len(payload) {
			t.Fatalf("expected compressed wire frame (%d) < payload (%d)", wire.Len(), len(payload))
		}
		var f protocol.Frame
		if err := protocol.NewCodec(bytes.NewReader(wire.Bytes()), &bytes.Buffer{}).Read(&f); err == nil {
			t.Fatal("unnegotiated codec accepted compressed frame")
		}
	})
}

func TestWriteTerminalFrameUsesSingleWrite(t *testing.T) {
	rec := &singleWriteRecorder{}
	payload := []byte("hello remote pty")
	if err := protocol.WriteTerminalFrame(rec, protocol.TerminalFrameData, payload); err != nil {
		t.Fatal(err)
	}
	if rec.writes != 1 {
		t.Fatalf("WriteTerminalFrame performed %d writes, want 1", rec.writes)
	}
	kind, got, err := protocol.ReadTerminalFrame(&rec.buf)
	if err != nil {
		t.Fatal(err)
	}
	if kind != protocol.TerminalFrameData || string(got) != string(payload) {
		t.Fatalf("got kind=%d payload=%q, want %d %q", kind, string(got), protocol.TerminalFrameData, string(payload))
	}
}

type closeWriteTrackingConn struct {
	net.Conn
	closedWrite bool
}

func (c *closeWriteTrackingConn) CloseWrite() error {
	c.closedWrite = true
	return nil
}

func TestCodecUnwrapConnPreservesCloseWriteAndBufferedPrefix(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	// Write a JSON frame followed immediately by raw trailing bytes in one write.
	var wire bytes.Buffer
	if err := protocol.NewCodec(&bytes.Buffer{}, &wire).Write(protocol.Frame{Type: "result", ID: "1"}); err != nil {
		t.Fatal(err)
	}
	wire.WriteString("raw-tail")

	go func() {
		_, _ = b.Write(wire.Bytes())
	}()

	tracked := &closeWriteTrackingConn{Conn: a}
	codec := protocol.NewCodec(tracked, tracked)
	var f protocol.Frame
	if err := codec.Read(&f); err != nil {
		t.Fatal(err)
	}
	unwrapped := codec.UnwrapConn(tracked)
	buf := make([]byte, len("raw-tail"))
	if _, err := unwrapped.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "raw-tail" {
		t.Fatalf("got %q, want raw-tail", string(buf))
	}
	cw, ok := unwrapped.(interface{ CloseWrite() error })
	if !ok {
		t.Fatal("UnwrapConn dropped CloseWrite capability")
	}
	if err := cw.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if !tracked.closedWrite {
		t.Fatal("CloseWrite was not forwarded to underlying conn")
	}
}
