package app

import (
	"encoding/binary"
	"hash"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// This hint returns immediately. The regular readiness subscription merges
// the result along with the correct live session capabilities.
func ModelRefreshJob(connection, id string) Job {
	return Job{ConnectionID: connection, Method: "readiness", Input: protocol.ReadinessQuery{RefreshModels: id}}
}

func ModelRefreshStatus(f *domain.ModelRefreshFailure) (string, string) {
	label := "刷新失败"
	if f.LastSuccess != 0 {
		label = "上次成功 " + time.Unix(f.LastSuccess, 0).Format("15:04")
	}
	tip := f.Message
	if f.RetryAt != 0 {
		tip += "，" + time.Unix(f.RetryAt, 0).Format("15:04") + " 重试"
	}
	return label, tip
}

// Invalidate the native menus even when a replacement has the same row count.
func WriteModelCatalog(h hash.Hash64, models []domain.Model, f *domain.ModelRefreshFailure) {
	var buf [8]byte
	number := func(n int64) { binary.LittleEndian.PutUint64(buf[:], uint64(n)); h.Write(buf[:]) }
	text := func(s string) { number(int64(len(s))); h.Write([]byte(s)) }
	number(int64(len(models)))
	for _, m := range models {
		text(m.ID)
		text(m.Name)
		text(m.DefaultEffort)
		number(m.ContextWindow)
		number(m.MaxInputTokens)
		number(m.MaxOutputTokens)
		for _, flag := range []*bool{m.ImageInput, m.ToolCalls} {
			switch {
			case flag == nil:
				number(0)
			case *flag:
				number(1)
			default:
				number(2)
			}
		}
		var flags int64
		if m.Default {
			flags |= 1
		}
		if m.Fast {
			flags |= 2
		}
		number(flags)
		number(int64(len(m.Efforts)))
		for _, level := range m.Efforts {
			text(level)
		}
	}
	if f != nil {
		text(f.Message)
		number(f.LastSuccess)
		number(f.RetryAt)
	}
}
