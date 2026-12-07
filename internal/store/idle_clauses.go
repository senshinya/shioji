package store

// Shared SQL clause building blocks for session-idle / worker-stop admission
// checks so each caller composes the same core invariants instead of drifting
// across copy-pasted predicates.
const (
	sqlSessionNoExecutionGuard = `COALESCE(json_extract(s.body,'$.executionGuard'),'')=''`
	sqlSessionContextActionOff = `COALESCE(json_extract(s.body,'$.contextAction.state'),'') IN ('','completed','interrupted','failed')`
	sqlSessionNoActiveOps      = `NOT EXISTS(SELECT 1 FROM operations WHERE session_id=s.id AND state IN ('accepted','dispatched','indeterminate'))`
	sqlSessionNoOpenRequests   = `NOT EXISTS(SELECT 1 FROM requests WHERE session_id=s.id AND json_extract(body,'$.state') NOT IN ('answered','resolved','invalidated'))`
	sqlSessionNoActiveTurns    = `NOT EXISTS(SELECT 1 FROM turns WHERE session_id=s.id AND json_extract(body,'$.status') NOT IN ('completed','interrupted','failed','abandoned'))`
	sqlSessionNoActiveWorkIn   = `NOT EXISTS(SELECT 1 FROM work_inputs WHERE session_id=s.id AND json_extract(body,'$.state') IN ('accepted','dispatched','indeterminate') AND COALESCE(json_extract(body,'$.executionStopped'),0)=0)`
	sqlSessionNoPendingHistory = `NOT EXISTS(SELECT 1 FROM history_operations WHERE json_extract(body,'$.state') IN ('prepared','forked') AND json_extract(body,'$.source.id')=?1)` +
		` AND NOT EXISTS(SELECT 1 FROM history_operations WHERE json_extract(body,'$.state') IN ('prepared','forked') AND json_extract(body,'$.session.id')=?1)`
)
