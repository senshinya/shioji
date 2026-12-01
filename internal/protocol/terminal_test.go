package protocol

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestOpenTerminalUpgradesStreamAndRelaysDataResizeExit(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	serverErr := make(chan error, 1)
	go func() {
		codec, epoch, err := Welcome(serverConn, "device-1")
		if err != nil {
			serverErr <- err
			return
		}
		var req Frame
		if err := codec.Read(&req); err != nil {
			serverErr <- err
			return
		}
		if req.Method != TerminalStreamMethod {
			serverErr <- errors.New("unexpected method: " + req.Method)
			return
		}
		if err := codec.Write(Frame{Type: "result", ID: req.ID, Epoch: epoch, DeviceID: "device-1"}); err != nil {
			serverErr <- err
			return
		}

		// Expect resize frame then data frame from client.
		kind, payload, err := ReadTerminalFrame(serverConn)
		if err != nil || kind != TerminalFrameResize {
			serverErr <- errors.New("expected resize frame")
			return
		}
		cols, rows, wpx, hpx, err := DecodeTerminalResize(payload)
		if err != nil || cols != 120 || rows != 40 || wpx != 960 || hpx != 640 {
			serverErr <- errors.New("unexpected resize dimensions")
			return
		}
		kind, payload, err = ReadTerminalFrame(serverConn)
		if err != nil || kind != TerminalFrameData || string(payload) != "echo hi\n" {
			serverErr <- errors.New("expected echo data frame")
			return
		}

		// Reply with chunked output and exit code 42.
		if err := WriteTerminalFrame(serverConn, TerminalFrameData, []byte("hello world\r\n")); err != nil {
			serverErr <- err
			return
		}
		exitPayload := EncodeTerminalExit(42)
		if err := WriteTerminalFrame(serverConn, TerminalFrameExit, exitPayload[:]); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := OpenTerminal(ctx, func(context.Context) (net.Conn, error) {
		return clientConn, nil
	}, "device-1", TerminalOpenRequest{Workdir: "/tmp", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("OpenTerminal failed: %v", err)
	}
	defer stream.Close()

	if err := stream.ResizePixels(120, 40, 8, 16); err != nil {
		t.Fatalf("ResizePixels failed: %v", err)
	}
	if n, err := stream.Write([]byte("echo hi\n")); err != nil || n != 8 {
		t.Fatalf("Write failed: n=%d err=%v", n, err)
	}

	// Read with tiny buffer to verify internal pending buffer handles partial reads cleanly.
	var out bytes.Buffer
	buf := make([]byte, 4)
	for {
		n, err := stream.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Read failed: %v", err)
		}
	}
	if out.String() != "hello world\r\n" {
		t.Fatalf("unexpected output: %q", out.String())
	}
	if code, ok := stream.ExitCode(); !ok || code != 42 {
		t.Fatalf("expected exit code 42, got code=%d ok=%v", code, ok)
	}
	if err := <-serverErr; err != nil {
		t.Fatalf("server error: %v", err)
	}
}

func TestOpenTerminalReportsUnsupportedOnLegacyWelcome(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		codec := NewCodec(serverConn, serverConn)
		var hello Frame
		if codec.Read(&hello) != nil {
			return
		}
		// Welcome without TerminalStreamVersion (simulating Minor <= 65 worker).
		_ = codec.Write(Frame{
			Type:             "welcome",
			Major:            Major,
			Minor:            65,
			Nonce:            hello.Nonce,
			DeviceID:         "device-old",
			Epoch:            "epoch-1",
			TCPStreamVersion: TCPStreamVersion,
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := OpenTerminal(ctx, func(context.Context) (net.Conn, error) {
		return clientConn, nil
	}, "device-old", TerminalOpenRequest{})
	if !errors.Is(err, ErrTerminalStreamUnsupported) {
		t.Fatalf("expected ErrTerminalStreamUnsupported, got %v", err)
	}
}

func TestTerminalOpenRequestRejectsControlChars(t *testing.T) {
	if _, err := (TerminalOpenRequest{Workdir: "/tmp\nrm -rf /"}).Normalize(); err == nil {
		t.Fatal("expected control character in workdir to be rejected")
	}
	if _, err := (TerminalOpenRequest{Term: "xterm\x00bad"}).Normalize(); err == nil {
		t.Fatal("expected control character in term to be rejected")
	}
}
