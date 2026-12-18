package antigravity

import (
	"context"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

const compactCommand = "/compact"

func (r *runtime) PrepareCompaction(ctx context.Context, s domain.Session) error {
	if !r.Observes(s) || !r.waitForCommands(ctx, s.ThreadID).compact {
		return harness.Unsupported("context-compaction")
	}
	return ctx.Err()
}

func (r *runtime) Compact(ctx context.Context, s domain.Session) error {
	if err := r.PrepareCompaction(ctx, s); err != nil {
		return err
	}
	r.direct.Lock()
	defer r.direct.Unlock()
	now := time.Now().UTC()
	t := &logicalTurn{
		turn:    domain.Turn{ID: "agy:" + domain.NewID(), StartedAt: &now, Status: domain.ExecutionRunning, Presentation: "compaction"},
		primary: make(chan error, 1), tools: make(map[string]domain.Item),
	}
	return r.beginPrompt(ctx, s, t, []contentBlock{{Type: "text", Text: compactCommand}}, nil, nil)
}

// The native protocol provides no durable compaction receipt to query after loss.
func (*runtime) InspectCompaction(context.Context, domain.Session, domain.ContextAction) (domain.ContextObservation, error) {
	return domain.ContextObservation{}, nil
}

func (r *runtime) compactionActivity(t *logicalTurn, status domain.ExecutionState) error {
	name := "正在压缩上下文"
	switch status {
	case domain.ExecutionCompleted:
		name = "压缩命令已结束"
	case domain.ExecutionInterrupted:
		name = "上下文压缩已停止"
	case domain.ExecutionFailed:
		name = "上下文压缩失败"
	}
	item := &domain.Item{ID: t.turn.ID + ":compaction", TurnID: t.turn.ID, Kind: "activity", Presentation: "compaction", Name: name, Status: string(status), Final: !status.Active()}
	return r.emit(domain.Event{Type: "item.upsert", Item: item, ActivityStart: status.Active()})
}
