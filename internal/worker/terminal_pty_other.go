//go:build !((darwin && !ios) || (linux && !android))

package worker

import (
	"errors"

	"shioji/internal/protocol"
)

type workerPTY struct{}

func startWorkerPTY(protocol.TerminalOpenRequest) (*workerPTY, error) {
	return nil, errors.New("当前平台暂不支持 Worker 交互式 PTY 终端")
}

func (p *workerPTY) Read([]byte) (int, error)          { return 0, errors.New("unsupported") }
func (p *workerPTY) Write([]byte) (int, error)         { return 0, errors.New("unsupported") }
func (p *workerPTY) Resize(int, int, int, int) error   { return errors.New("unsupported") }
func (p *workerPTY) Wait() int                         { return 1 }
func (p *workerPTY) Hangup()                           {}
func (p *workerPTY) Kill()                             {}
