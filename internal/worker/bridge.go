package worker

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"syscall"
)

// Bridge connects an authenticated SSH user's stdio to that user's private
// worker. It never starts or owns a harness, and stdin EOF preserves the reply.
func Bridge(ctx context.Context, directory string, input io.Reader, output io.Writer, prepare ...func(context.Context, string) error) error {
	return bridgeSocket(ctx, directory, "worker.sock", input, output, prepare...)
}

// RelayBridge reaches only the signed-in user's running Shioji client.
func RelayBridge(ctx context.Context, directory string, input io.Reader, output io.Writer) error {
	return bridgeSocket(ctx, directory, "via.sock", input, output)
}

func bridgeSocket(ctx context.Context, directory, socket string, input io.Reader, output io.Writer, prepare ...func(context.Context, string) error) error {
	dial := func() (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(directory, socket))
	}
	conn, err := dial()
	// Retry only a failed dial, before consuming any input.
	if len(prepare) > 0 && (errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)) {
		if err = prepare[0](ctx, directory); err != nil {
			return err
		}
		conn, err = dial()
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	go func() { io.Copy(conn, input); conn.(*net.UnixConn).CloseWrite() }()
	_, err = io.Copy(output, conn)
	return err
}
