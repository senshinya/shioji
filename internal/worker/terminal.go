package worker

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"shioji/internal/protocol"
)

const (
	maxActiveWorkerTerminals = 16
	ptyCoalesceMaxBuffer     = 256 << 10 // 256 KiB backpressure cap before throttling PTY reads
	ptyCoalesceChunkLimit    = 64 << 10  // up to 64 KiB per coalesced outbound terminal frame
)

func (s *Server) serveTerminal(conn net.Conn, codec *protocol.Codec, f protocol.Frame) {
	var req protocol.TerminalOpenRequest
	err := json.Unmarshal(f.Body, &req)
	if err == nil {
		req, err = req.Normalize()
	}

	acquired := false
	if err == nil {
		if s.activeTerminals.Add(1) > maxActiveWorkerTerminals {
			s.activeTerminals.Add(-1)
			err = errors.New("当前设备打开的远程终端数量已达上限，请关闭部分会话后重试")
		} else {
			acquired = true
		}
	}

	var pty *workerPTY
	if err == nil {
		pty, err = startWorkerPTY(req)
	}
	if err != nil && acquired {
		s.activeTerminals.Add(-1)
		acquired = false
	}

	result := protocol.Frame{Type: "result", ID: f.ID, Epoch: f.Epoch, DeviceID: s.store.DeviceID()}
	if err != nil {
		result.Error = "无法启动远程终端：" + err.Error()
		result.ErrorCode = "terminalStartFailed"
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if codec.Write(result) != nil || err != nil {
		if pty != nil {
			pty.Hangup()
			pty.Kill()
		}
		if acquired {
			s.activeTerminals.Add(-1)
		}
		return
	}
	defer s.activeTerminals.Add(-1)
	conn.SetDeadline(time.Time{})
	streamConn := codec.UnwrapConn(conn)
	streamReader := bufio.NewReaderSize(streamConn, 32<<10)

	var writeMu sync.Mutex
	writeFrame := func(kind byte, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return protocol.WriteTerminalFrame(streamConn, kind, payload)
	}

	done := make(chan struct{})
	exitCh := make(chan int, 1)
	go func() {
		exitCh <- pty.Wait()
	}()

	// Tear down PTY if worker shuts down or client disconnects.
	var stopOnce sync.Once
	stopPTY := func() {
		stopOnce.Do(func() {
			pty.Hangup()
			go func() {
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					pty.Kill()
				}
			}()
		})
	}

	go func() {
		select {
		case <-s.ctx.Done():
			stopPTY()
			_ = conn.Close()
		case <-done:
		}
	}()

	// Client -> PTY loop (data, resize, close).
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		for {
			kind, payload, rerr := protocol.ReadTerminalFrame(streamReader)
			if rerr != nil {
				stopPTY()
				_ = conn.Close()
				return
			}
			switch kind {
			case protocol.TerminalFrameData:
				if len(payload) > 0 {
					if _, werr := pty.Write(payload); werr != nil {
						return
					}
				}
			case protocol.TerminalFrameResize:
				if cols, rows, wpx, hpx, derr := protocol.DecodeTerminalResize(payload); derr == nil {
					_ = pty.Resize(cols, rows, wpx, hpx)
				}
			case protocol.TerminalFrameClose:
				_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
				stopPTY()
				return
			}
		}
	}()

	// Zero-latency-when-idle, RTT-adaptive burst-coalescing PTY -> Client queue
	// with bounded 256 KiB backpressure so slow networks naturally throttle PTY output.
	var outMu sync.Mutex
	outCond := sync.NewCond(&outMu)
	var outBuf []byte
	var outClosed bool
	var outFailed bool

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		chunk := make([]byte, 0, ptyCoalesceChunkLimit)
		for {
			outMu.Lock()
			for len(outBuf) == 0 && !outClosed {
				outCond.Wait()
			}
			if len(outBuf) == 0 && outClosed {
				outMu.Unlock()
				return
			}
			take := len(outBuf)
			if take > ptyCoalesceChunkLimit {
				take = ptyCoalesceChunkLimit
			}
			chunk = append(chunk[:0], outBuf[:take]...)
			remaining := copy(outBuf, outBuf[take:])
			outBuf = outBuf[:remaining]
			outCond.Signal()
			outMu.Unlock()

			if werr := writeFrame(protocol.TerminalFrameData, chunk); werr != nil {
				outMu.Lock()
				outFailed = true
				outClosed = true
				outCond.Broadcast()
				outMu.Unlock()
				stopPTY()
				return
			}
		}
	}()

	buf := make([]byte, 32*1024)
	for {
		n, rerr := pty.Read(buf)
		if n > 0 {
			outMu.Lock()
			for len(outBuf) >= ptyCoalesceMaxBuffer && !outFailed {
				outCond.Wait()
			}
			if outFailed {
				outMu.Unlock()
				break
			}
			outBuf = append(outBuf, buf[:n]...)
			outCond.Signal()
			outMu.Unlock()
		}
		if rerr != nil {
			break
		}
	}

	outMu.Lock()
	outClosed = true
	outCond.Broadcast()
	outMu.Unlock()
	<-writerDone

	stopPTY()
	exitCode := <-exitCh
	close(done)

	exitPayload := protocol.EncodeTerminalExit(exitCode)
	_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	_ = writeFrame(protocol.TerminalFrameExit, exitPayload[:])
	_ = conn.Close()
	<-clientDone
}
