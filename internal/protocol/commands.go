package protocol

import "shioji/internal/domain"

type SubmissionInput struct {
	domain.Submission
	ReceiveBeforePrepare bool `json:"receiveBeforePrepare,omitempty"`
}

type ConversationQuery struct {
	WorkspaceID string `json:"workspaceId"`
	Revision    int64  `json:"revision"`
	HarnessID   string `json:"harnessId"`
	SourceRef   string `json:"sourceRef,omitempty"`
	Directory   string `json:"directory,omitempty"`
	Cursor      string `json:"cursor,omitempty"`
}
type ConversationImportInput struct {
	ConversationQuery
	Config          domain.RunConfig `json:"config"`
	SessionID       string           `json:"sessionId,omitempty"`
	SessionRevision int64            `json:"sessionRevision,omitempty"`
}

type WorkspaceInput struct {
	Name    string   `json:"name"`
	Folders []string `json:"folders"`
}
type SessionChangeInput struct {
	TitleRevision int64  `json:"titleRevision"`
	SessionID     string `json:"sessionId"`
	Revision      int64  `json:"revision"`
	Title         string `json:"title,omitempty"`
	Archived      bool   `json:"archived"`
}
type DisableAutoApprovalInput struct {
	SessionID string `json:"sessionId"`
	ThreadID  string `json:"threadId"`
	GrantID   string `json:"grantId"`
}
type SessionPermissionInput struct {
	SessionID  string `json:"sessionId"`
	ThreadID   string `json:"threadId,omitempty"`
	Previous   string `json:"previous"`
	Permission string `json:"permission"`
}
type WorkspaceArchiveInput struct {
	WorkspaceID string `json:"workspaceId"`
	Revision    int64  `json:"revision"`
	Archived    bool   `json:"archived"`
}
type SessionQuery struct {
	ID    string `json:"id"`
	After int64  `json:"after"`
	Limit int    `json:"limit"`
}
type EventsQuery struct {
	WatchReadiness bool   `json:"watchReadiness,omitempty"`
	AfterReadiness uint64 `json:"afterReadiness,omitempty"`
	After          int64  `json:"after"`
	AfterQuota     int64  `json:"afterQuota,omitempty"`
	Generation     string `json:"generation"`
	WaitMS         int    `json:"waitMs,omitempty"`
	Coalesce       bool   `json:"coalesce,omitempty"`
}
type EventPage struct {
	ReadinessVersion uint64                 `json:"readinessVersion,omitempty"`
	Sequence         int64                  `json:"sequence,omitempty"`
	FromSequence     int64                  `json:"fromSequence,omitempty"`
	Coalesced        bool                   `json:"coalesced,omitempty"`
	QuotaVersion     int64                  `json:"quotaVersion,omitempty"`
	Generation       string                 `json:"generation"`
	Events           []domain.Event         `json:"events"`
	QuotaUpdates     []domain.QuotaSnapshot `json:"quotaUpdates,omitempty"`
}
type AnswerInput struct {
	SessionID string        `json:"sessionId"`
	Answer    domain.Answer `json:"answer"`
}
type QuestionReplyInput struct {
	OperationID string           `json:"operationId"`
	SessionID   string           `json:"sessionId"`
	ItemID      string           `json:"itemId"`
	QuestionID  string           `json:"questionId"`
	Text        string           `json:"text"`
	Config      domain.RunConfig `json:"config"`
}
type RemoteError struct {
	Code    string
	Message string
}

func (e *RemoteError) Error() string { return e.Message }

type GitQuery struct {
	ReviewPath  string                 `json:"reviewPath,omitempty"`
	WorkspaceID string                 `json:"workspaceId"`
	SessionID   string                 `json:"sessionId,omitempty"`
	Comparison  *domain.DiffComparison `json:"comparison,omitempty"`
}
type CheckoutInput struct {
	GitQuery
	Branch string `json:"branch"`
}
type ConfirmCheckoutInput struct {
	CheckoutInput
	Head string `json:"head"`
}
type FileQuery struct {
	GitQuery
	Path string `json:"path"`
}
type DiffCommentInput struct {
	GitQuery
	Snapshot  domain.Attachment      `json:"snapshot"`
	Comment   string                 `json:"comment"`
	Fragments []domain.CodeSelection `json:"fragments"`
}
type DiffSnapshotInput struct {
	GitQuery
	Snapshot domain.Attachment `json:"snapshot"`
}
type SearchQuery struct {
	Query string `json:"query"`
}

type ArchivePolicyInput struct {
	Days     int   `json:"days"`
	Revision int64 `json:"revision"`
}
type ArchiveDeleteInput struct {
	// Explicit deletion may normally retire the session-owned environment.
	// Expiry cleanup and older clients never grant this consent.
	CloseRuntime bool   `json:"closeRuntime,omitempty"`
	Force        bool   `json:"force,omitempty"`
	OperationID  string `json:"operationId,omitempty"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
	Revision     int64  `json:"revision"`
}

// QueueInput applies a revision-checked mutation to the owning worker's queue.
type QueueInput struct {
	ReferencePositions []domain.ReferencePosition `json:"referencePositions"`
	Skills             []domain.SkillReference    `json:"skills"`
	Attachments        []domain.Attachment        `json:"attachments,omitempty"`
	BeforeID           string                     `json:"beforeId,omitempty"`
	TurnID             string                     `json:"turnId,omitempty"`
	SessionID          string                     `json:"sessionId"`
	ID                 string                     `json:"id,omitempty"`
	Revision           int64                      `json:"revision"`
	Text               string                     `json:"text,omitempty"`
}
type AttachmentPut struct {
	WorkspaceID string            `json:"workspaceId"`
	Attachment  domain.Attachment `json:"attachment"`
	Offset      int64             `json:"offset"`
	Data        []byte            `json:"data"`
}
type AttachmentGet struct {
	WorkspaceID string `json:"workspaceId"`
	ID          string `json:"id"`
	Offset      int64  `json:"offset"`
}
type SteerInput struct {
	Input  domain.Submission `json:"input"`
	TurnID string            `json:"turnId"`
}

// RecoveryInput is revision checked on the session's owning device.
type RecoveryInput struct {
	Targets   []string `json:"targets,omitempty"`
	SessionID string   `json:"sessionId"`
	Revision  int64    `json:"revision"`
	Action    string   `json:"action,omitempty"` // check, end, interrupt, stop-runtime, stop-tasks
}
type RecoveryResult struct {
	Tasks        []domain.RecoveryTask `json:"tasks,omitempty"`
	CanStopTasks bool                  `json:"canStopTasks,omitempty"`
	CanContinue  bool                  `json:"canContinue,omitempty"`
	SessionID    string                `json:"sessionId"`
	Status       string                `json:"status"`
	Message      string                `json:"message"`
	CanEnd       bool                  `json:"canEnd,omitempty"`
	NeedsStop    bool                  `json:"needsStop,omitempty"`
	Readiness    domain.Readiness      `json:"readiness"`
}

type HistoryOperationQuery struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
}

type FileSearchQuery struct {
	GitQuery
	Query string `json:"query"`
}
type FileSnapshotQuery struct {
	GitQuery
	Root string `json:"root"`
	Path string `json:"path"`
}

type SkillQuery struct {
	GitQuery
	HarnessID string `json:"harnessId,omitempty"`
}

type SkillManagementInput struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	HarnessID   string `json:"harnessId"`
	domain.SkillChange
}

// WorkQuery addresses accepted work inside one owning-worker session.
type WorkQuery struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
}

// ScheduleCommand targets a task on the connected device.
type ScheduleCommand struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision,omitempty"`
	RunID    string `json:"runId,omitempty"`
}
